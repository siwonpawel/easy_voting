// Command escimport loads the Eurovision Song Contest reference data into the
// ESC tables of migration 000002 from two sources:
//
//   - the esc_data CSV export (-data), which covers 1956-2023, and
//   - the EurovisionAPI dataset (-escapi, senior.json), which covers 1956-2026
//     and is authoritative from 2023 on.
//
// Either flag may be given alone; with both, the CSV import runs first and the
// JSON refresh replaces the 2023+ editions afterwards. It is a one-shot
// maintenance tool, not part of the server: it applies the pending migrations
// itself, writes the dataset in one transaction through batched pgx pipelines,
// then reads the result back and verifies it against the sources' own point
// totals. Every CSV write is an upsert and the refresh deletes the editions it
// owns before inserting them, so re-running it against the same sources is
// safe.
package main

import (
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	db "easy-voting/backend/internal/db"
	"easy-voting/backend/internal/store"
)

// Expected size of the CSV-only import. The importer fails when the export
// drifts outside these bounds, because a changed export needs a human look
// before it lands in the reference tables (1719 = the export's 1734 rows with
// the 15 split 2023 rows merged). With -escapi the counts are not hard-coded:
// they are the rows the refresh leaves alone plus the rows the JSON carries.
const (
	wantCountries  = 53
	wantContests   = 68
	wantEntriesMin = 1700
	wantEntriesMax = 1734
	wantVotes      = 51354
)

// batchSize is how many statements one pgx pipeline carries: large enough to
// make the round trips irrelevant, small enough to keep the transaction's
// message buffers sane.
const batchSize = 512

var (
	yearPattern = regexp.MustCompile(`^\d{4}$`)
	codePattern = regexp.MustCompile(`^[a-z]{2}$`)
)

// validRounds mirrors the CHECK constraint on esc_votes.round.
var validRounds = map[string]bool{
	"final":        true,
	"semi-final":   true,
	"semi-final-1": true,
	"semi-final-2": true,
}

// countryAliases folds dataset ids that are not part of the 2-letter code list
// onto the country they denote: "deu" is the export's legacy row for West
// Germany, which is Germany's "de" in the modern list.
var countryAliases = map[string]string{"deu": "de"}

func main() {
	dsn := flag.String("db", os.Getenv("DATABASE_URL"), "PostgreSQL DSN (defaults to $DATABASE_URL)")
	dataDir := flag.String("data", "", "directory holding the esc_data CSV export (1956-2023)")
	escapiPath := flag.String("escapi", "", "path to the EurovisionAPI senior.json (1956-2026, authoritative from 2023)")
	flag.Parse()
	if *dsn == "" {
		log.Fatal(`-db is required (or set DATABASE_URL), e.g. -db "$DATABASE_URL"`)
	}
	if *dataDir == "" && *escapiPath == "" {
		log.Fatal(`nothing to import: give -data <esc_data dir> (CSV, 1956-2023), -escapi <senior.json> (1956-2026), or both`)
	}
	if err := run(context.Background(), *dsn, *dataDir, *escapiPath); err != nil {
		log.Fatalf("escimport: %v", err)
	}
}

func run(ctx context.Context, dsn, dataDir, escapiPath string) error {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping: %w", err)
	}

	// The import drives the generated queries, so the schema has to be current
	// first; store.Migrate treats "already up to date" as success.
	if err := store.Migrate(dsn); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	// Documented order: the CSV export, which owns every edition before
	// minRefreshYear and carries the hosts, then the JSON, which replaces the
	// editions from minRefreshYear on.
	var data *dataset
	var hosts map[int]db.UpsertESCContestParams
	if dataDir != "" {
		data, err = loadDataset(dataDir)
		if err != nil {
			return err
		}
		hosts = data.hosts
		log.Printf("escimport: importing %d countries, %d contests, %d entries, %d votes from %s",
			len(data.countries), len(data.contests), len(data.entries), len(data.votes), dataDir)
		if err := importAll(ctx, pool, data); err != nil {
			return err
		}
	}

	var refresh *escapiRefresh
	var pre preRefreshState
	if escapiPath != "" {
		if refresh, err = loadESCAPI(escapiPath, hosts); err != nil {
			return err
		}
		if pre, err = snapshotPreRefresh(ctx, pool); err != nil {
			return err
		}
		refresh.prepareCountries(pre.countryCodes)
		if err := refreshAll(ctx, pool, refresh); err != nil {
			return err
		}
	}
	return verifyImport(ctx, pool, verifyInput{data: data, refresh: refresh, pre: pre})
}

// dataset is everything to write, in the order it has to be written.
type dataset struct {
	countries []db.UpsertESCCountryParams
	contests  []db.UpsertESCContestParams
	entries   []db.UpsertESCEntryParams
	votes     []db.UpsertESCVoteParams

	// hosts is esc_hosts.csv read as contest rows; the -escapi refresh takes the
	// host of a refreshed edition from it.
	hosts map[int]db.UpsertESCContestParams

	skippedVotes []string // one description per dropped vote row
}

// loadDataset parses the four CSV files and maps them onto the four tables,
// handling every quirk the export carries.
func loadDataset(dataDir string) (*dataset, error) {
	cc, err := readCSV(filepath.Join(dataDir, "esc_hosts_cc.csv"))
	if err != nil {
		return nil, err
	}
	contestants, err := readCSV(filepath.Join(dataDir, "contestants.csv"))
	if err != nil {
		return nil, err
	}
	votesCSV, err := readCSV(filepath.Join(dataDir, "votes.csv"))
	if err != nil {
		return nil, err
	}
	hosts, err := readCSV(filepath.Join(dataDir, "esc_hosts.csv"))
	if err != nil {
		return nil, err
	}

	ccNames, nameToCode, err := readCountryCodes(cc)
	if err != nil {
		return nil, err
	}
	entries, entryCodes, codeNames, years, err := readContestants(contestants, nameToCode)
	if err != nil {
		return nil, err
	}
	rawVotes, rawSkipped, voteCodes, voteYears, err := readVoteRows(votesCSV)
	if err != nil {
		return nil, err
	}
	for year := range voteYears {
		years[year] = true
	}

	data := &dataset{entries: entries}
	data.countries = buildCountries(entryCodes, voteCodes, ccNames, codeNames)
	countrySet := make(map[string]bool, len(data.countries))
	for _, country := range data.countries {
		countrySet[country.Code] = true
	}
	data.votes, data.skippedVotes = buildVotes(rawVotes, rawSkipped, countrySet)
	var hostYears []int
	data.hosts, hostYears, err = loadHosts(hosts, nameToCode)
	if err != nil {
		return nil, err
	}
	data.contests = buildContests(data.hosts, hostYears, years)
	return data, nil
}

// readCountryCodes reads esc_hosts_cc.csv: the code list with English names,
// which also maps the country names the export sometimes uses instead of ids.
func readCountryCodes(table *csvTable) (ccNames, nameToCode map[string]string, err error) {
	col, err := table.columnIndex("country_code", "full_name")
	if err != nil {
		return nil, nil, err
	}
	raw := make(map[string]string, len(table.rows))
	nameToCode = make(map[string]string, len(table.rows))
	for _, row := range table.rows {
		code := aliasCountry(strings.TrimSpace(row.get(col, "country_code")))
		name := strings.TrimSpace(row.get(col, "full_name"))
		if code == "" || name == "" {
			continue
		}
		raw[code] = name
		nameToCode[name] = code
	}

	// "de" is listed twice ("deu" = West Germany before "de" = Germany), so pick
	// its name in a stable order instead of trusting map iteration.
	codes := make([]string, 0, len(raw))
	for code := range raw {
		if isCountryCode(code) {
			codes = append(codes, code)
		}
	}
	sort.Strings(codes)
	ccNames = make(map[string]string, len(codes))
	for _, code := range codes {
		if _, ok := ccNames[code]; !ok {
			ccNames[code] = raw[code]
		}
	}
	return ccNames, nameToCode, nil
}

// readContestants parses contestants.csv into entries. It returns the entries,
// the country codes and years they cover, and the English country names taken
// from the rows that carry a 2-letter id.
func readContestants(table *csvTable, nameToCode map[string]string) (entries []db.UpsertESCEntryParams, codes map[string]bool, codeNames map[string]string, years map[int]bool, err error) {
	col, err := table.columnIndex(
		"year", "to_country_id", "to_country", "performer", "song",
		"place_contest", "place_final", "points_final", "points_tele_final", "points_jury_final",
		"sf_num", "place_sf", "points_sf", "points_tele_sf", "points_jury_sf",
		"running_final", "running_sf",
		"composers", "lyricists", "lyrics", "youtube_url",
	)
	if err != nil {
		return nil, nil, nil, nil, err
	}

	merged := make(map[entryKey]*mergedEntry, len(table.rows))
	codes = make(map[string]bool, 60)
	codeNames = make(map[string]string, 60)
	years = make(map[int]bool, 70)
	split := 0 // rows that merged into an existing entry

	for i, row := range table.rows {
		yearText := row.get(col, "year")
		// The export ends with commented-out notebook debug lines such as
		// "(Lys Assia, 'pl', ''),", which parse as records whose first cell is
		// not a year.
		if !yearPattern.MatchString(yearText) {
			continue
		}
		year, convErr := strconv.Atoi(yearText)
		if convErr != nil {
			return nil, nil, nil, nil, fmt.Errorf("contestants.csv line %d: year %q: %w", i+2, yearText, convErr)
		}
		id := strings.TrimSpace(row.get(col, "to_country_id"))
		authoritative := codePattern.MatchString(id)
		code := id
		if !authoritative {
			// A few hundred rows carry the full country name instead of the id;
			// the name → code map covers both spellings used by the export.
			code = nameToCode[normalizeCountryName(id)]
			if code == "" {
				code = nameToCode[normalizeCountryName(row.get(col, "to_country"))]
			}
			if code == "" {
				return nil, nil, nil, nil, fmt.Errorf("contestants.csv line %d: unmapped country id %q (name %q)", i+2, id, row.get(col, "to_country"))
			}
		} else if _, ok := codeNames[code]; !ok {
			codeNames[code] = normalizeCountryName(row.get(col, "to_country"))
		}

		codes[code] = true
		years[year] = true

		key := entryKey{year: year, countryCode: code, performer: row.get(col, "performer"), song: row.get(col, "song")}
		entry := merged[key]
		if entry == nil {
			entry = newMergedEntry(col)
			merged[key] = entry
		} else {
			split++
		}
		entry.add(row, authoritative)
	}

	keys := make([]entryKey, 0, len(merged))
	for key := range merged {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].less(keys[j]) })

	entries = make([]db.UpsertESCEntryParams, 0, len(keys))
	for _, key := range keys {
		entry, convErr := merged[key].params(key)
		if convErr != nil {
			return nil, nil, nil, nil, convErr
		}
		entries = append(entries, entry)
	}
	log.Printf("escimport: contestants.csv: %d entries after merging %d split rows", len(entries), split)
	return entries, codes, codeNames, years, nil
}

// entryIntColumns are the nullable integer columns of esc_entries.
var entryIntColumns = []string{
	"place_contest", "place_final", "points_final", "points_tele_final", "points_jury_final",
	"sf_num", "place_sf", "points_sf", "points_tele_sf", "points_jury_sf",
	"running_final", "running_sf",
}

// buildCountries assembles the esc_countries rows for every code the dataset
// mentions. English names come from the contestants' code rows (the dataset's
// own spelling), falling back to esc_hosts_cc.csv; Polish names come from
// polishNames.
func buildCountries(entryCodes, voteCodes map[string]bool, ccNames, codeNames map[string]string) []db.UpsertESCCountryParams {
	all := make(map[string]bool, len(entryCodes)+len(voteCodes)+len(ccNames))
	for code := range entryCodes {
		all[code] = true
	}
	for code := range voteCodes {
		all[code] = true
	}
	for code := range ccNames {
		all[code] = true
	}
	codes := make([]string, 0, len(all))
	for code := range all {
		if isCountryCode(code) {
			codes = append(codes, code)
		}
	}
	sort.Strings(codes)

	countries := make([]db.UpsertESCCountryParams, 0, len(codes))
	for _, code := range codes {
		nameEN := codeNames[code]
		if nameEN == "" {
			nameEN = ccNames[code]
		}
		if nameEN == "" {
			log.Printf("escimport: warning: no English name for %q, using the code", code)
			nameEN = code
		}
		namePL, ok := polishNames[code]
		if !ok {
			log.Printf("escimport: warning: no Polish name for %q, using the English one", code)
			namePL = nameEN
		}
		countries = append(countries, db.UpsertESCCountryParams{
			Code:       code,
			NameEn:     nameEN,
			NamePl:     namePL,
			NameEnNorm: store.FoldSearchToken(nameEN),
			NamePlNorm: store.FoldSearchToken(namePL),
		})
	}
	return countries
}

// rawVote is one votes.csv record before the country set is known.
type rawVote struct {
	line              int
	year              int
	round             string
	from, to          string
	total, tele, jury string
}

// readVoteRows parses votes.csv, dropping the junk rows (year not a year). The
// country checks happen in buildVotes, once the country set exists.
func readVoteRows(table *csvTable) (rows []rawVote, skipped []string, codes map[string]bool, years map[int]bool, err error) {
	codes = make(map[string]bool, 60)
	years = make(map[int]bool, 70)
	col, err := table.columnIndex("year", "round", "from_country_id", "to_country_id", "total_points", "tele_points", "jury_points")
	if err != nil {
		return nil, nil, nil, nil, err
	}
	rows = make([]rawVote, 0, len(table.rows))
	for i, row := range table.rows {
		yearText := row.get(col, "year")
		if !yearPattern.MatchString(yearText) {
			skipped = append(skipped, fmt.Sprintf("line %d: year %q is not a year", i+2, yearText))
			continue
		}
		year, convErr := strconv.Atoi(yearText)
		if convErr != nil {
			skipped = append(skipped, fmt.Sprintf("line %d: year %q: %v", i+2, yearText, convErr))
			continue
		}
		from := strings.TrimSpace(row.get(col, "from_country_id"))
		to := strings.TrimSpace(row.get(col, "to_country_id"))
		codes[from] = true
		codes[to] = true
		years[year] = true
		rows = append(rows, rawVote{
			line:  i + 2,
			year:  year,
			round: strings.TrimSpace(row.get(col, "round")),
			from:  from,
			to:    to,
			total: row.get(col, "total_points"),
			tele:  row.get(col, "tele_points"),
			jury:  row.get(col, "jury_points"),
		})
	}
	return rows, skipped, codes, years, nil
}

// buildVotes turns the parsed vote rows into upserts, dropping (and reporting)
// anything that would violate the esc_votes constraints.
func buildVotes(rows []rawVote, skipped []string, countrySet map[string]bool) ([]db.UpsertESCVoteParams, []string) {
	votes := make([]db.UpsertESCVoteParams, 0, len(rows))
	for _, row := range rows {
		switch {
		case !validRounds[row.round]:
			skipped = append(skipped, fmt.Sprintf("line %d: unknown round %q", row.line, row.round))
			continue
		case !countrySet[row.from]:
			skipped = append(skipped, fmt.Sprintf("line %d: unknown from_country %q", row.line, row.from))
			continue
		case !countrySet[row.to]:
			skipped = append(skipped, fmt.Sprintf("line %d: unknown to_country %q", row.line, row.to))
			continue
		}
		total, err := parseNullInt(row.total)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("line %d: total_points: %v", row.line, err))
			continue
		}
		tele, err := parseInt32Ptr(row.tele)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("line %d: tele_points: %v", row.line, err))
			continue
		}
		jury, err := parseInt32Ptr(row.jury)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("line %d: jury_points: %v", row.line, err))
			continue
		}
		vote := db.UpsertESCVoteParams{
			Year:        int32(row.year),
			Round:       row.round,
			FromCountry: row.from,
			ToCountry:   row.to,
			TelePoints:  tele,
			JuryPoints:  jury,
		}
		// total_points is NOT NULL: a missing cell means "no points recorded".
		if total != nil {
			vote.TotalPoints = int32(*total)
		}
		votes = append(votes, vote)
	}
	return votes, skipped
}

// loadHosts reads esc_hosts.csv into the contest row of every edition it lists.
// Both the CSV import and the -escapi refresh take host information from here,
// so a refreshed edition keeps the host the export knows about.
func loadHosts(hosts *csvTable, nameToCode map[string]string) (map[int]db.UpsertESCContestParams, []int, error) {
	col, err := hosts.columnIndex("Year", "Host Country", "Host City")
	if err != nil {
		return nil, nil, err
	}
	byYear := make(map[int]db.UpsertESCContestParams, len(hosts.rows))
	years := make([]int, 0, len(hosts.rows))
	for _, row := range hosts.rows {
		yearText := strings.TrimSpace(row.get(col, "Year"))
		if !yearPattern.MatchString(yearText) {
			continue
		}
		year, convErr := strconv.Atoi(yearText)
		if convErr != nil {
			return nil, nil, fmt.Errorf("esc_hosts.csv: year %q: %w", yearText, convErr)
		}
		contest := db.UpsertESCContestParams{Year: int32(year)}
		if city := strings.TrimSpace(row.get(col, "Host City")); city != "" {
			contest.HostCity = &city
		}
		if name := strings.TrimSpace(row.get(col, "Host Country")); name != "" {
			if code, ok := nameToCode[name]; ok {
				contest.HostCountry = &code
			} else {
				log.Printf("escimport: warning: %d: unmapped host country %q, left NULL", year, name)
			}
		}
		byYear[year] = contest
		years = append(years, year)
	}
	sort.Ints(years)
	return byYear, years, nil
}

// buildContests pairs every edition the dataset covers with its host row.
func buildContests(hosts map[int]db.UpsertESCContestParams, hostYears []int, years map[int]bool) []db.UpsertESCContestParams {
	editionYears := make([]int, 0, len(years))
	for year := range years {
		editionYears = append(editionYears, year)
	}
	sort.Ints(editionYears)

	contests := make([]db.UpsertESCContestParams, 0, len(editionYears))
	for _, year := range editionYears {
		contest, ok := hosts[year]
		if !ok {
			log.Printf("escimport: warning: no host row for %d, host country and city left NULL", year)
			contest = db.UpsertESCContestParams{Year: int32(year)}
		}
		contests = append(contests, contest)
	}

	for _, year := range hostYears {
		if !years[year] {
			log.Printf("escimport: warning: esc_hosts.csv lists %d, which the dataset has no entries or votes for; skipped", year)
		}
	}
	return contests
}

// importAll writes the whole dataset in one transaction, in foreign-key order,
// through batched pipelines. Any error rolls everything back, so a failed
// import leaves the previous data untouched.
func importAll(ctx context.Context, pool *pgxpool.Pool, data *dataset) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	b := &batcher{tx: tx, batch: &pgx.Batch{}}
	q := db.New(b)

	for _, country := range data.countries {
		if err := q.UpsertESCCountry(ctx, country); err != nil {
			return fmt.Errorf("upsert country %s: %w", country.Code, err)
		}
	}
	for _, contest := range data.contests {
		if err := q.UpsertESCContest(ctx, contest); err != nil {
			return fmt.Errorf("upsert contest %d: %w", contest.Year, err)
		}
	}
	for _, entry := range data.entries {
		if err := q.UpsertESCEntry(ctx, entry); err != nil {
			return fmt.Errorf("upsert entry %d %s: %w", entry.Year, entry.CountryCode, err)
		}
	}
	for _, vote := range data.votes {
		if err := q.UpsertESCVote(ctx, vote); err != nil {
			return fmt.Errorf("upsert vote %d %s→%s: %w", vote.Year, vote.FromCountry, vote.ToCountry, err)
		}
	}
	if err := b.flush(ctx); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	log.Printf("escimport: committed %d statements", b.queued)
	return nil
}

// refreshAll replaces the editions the JSON owns in one transaction: the new
// countries it needs, the contest rows, then the delete + insert of every
// refreshed year. Any error rolls everything back, so a failed refresh leaves
// the previous data untouched.
func refreshAll(ctx context.Context, pool *pgxpool.Pool, refresh *escapiRefresh) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	b := &batcher{tx: tx, batch: &pgx.Batch{}}
	q := db.New(b)

	for _, country := range refresh.newCountries {
		if err := q.UpsertESCCountry(ctx, country); err != nil {
			return fmt.Errorf("upsert country %s: %w", country.Code, err)
		}
	}
	for _, contest := range refresh.contests {
		if err := q.UpsertESCContest(ctx, contest); err != nil {
			return fmt.Errorf("upsert contest %d: %w", contest.Year, err)
		}
	}
	for _, year := range refresh.editions {
		if err := q.DeleteESCYearVotes(ctx, int32(year)); err != nil {
			return fmt.Errorf("delete votes %d: %w", year, err)
		}
		if err := q.DeleteESCYearEntries(ctx, int32(year)); err != nil {
			return fmt.Errorf("delete entries %d: %w", year, err)
		}
	}
	for _, entry := range refresh.entries {
		if err := q.UpsertESCEntry(ctx, entry); err != nil {
			return fmt.Errorf("insert entry %d %s: %w", entry.Year, entry.CountryCode, err)
		}
	}
	for _, vote := range refresh.votes {
		if err := q.UpsertESCVote(ctx, vote); err != nil {
			return fmt.Errorf("insert vote %d %s→%s: %w", vote.Year, vote.FromCountry, vote.ToCountry, err)
		}
	}
	if err := b.flush(ctx); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	log.Printf("escimport: replaced editions %d-%d with %d entries and %d votes through %d statements",
		refresh.editions[0], refresh.editions[len(refresh.editions)-1],
		len(refresh.entries), len(refresh.votes), b.queued)
	return nil
}

// preRefreshState is what the database holds outside the editions the JSON
// owns, read before the refresh deletes them. The refresh leaves those rows
// untouched, so the verification's expected totals are this plus the JSON.
type preRefreshState struct {
	countryCodes map[string]bool // esc_countries codes before the refresh
	contests     int             // esc_contests rows of the editions before minRefreshYear
	entries      int             // esc_entries rows of the editions before minRefreshYear
	votes        int             // esc_votes rows of the editions before minRefreshYear
}

// snapshotPreRefresh reads the counts above, so a refresh onto an empty
// database and one onto a full CSV import are both checked exactly.
func snapshotPreRefresh(ctx context.Context, pool *pgxpool.Pool) (preRefreshState, error) {
	state := preRefreshState{countryCodes: make(map[string]bool)}
	rows, err := pool.Query(ctx, "SELECT code FROM esc_countries")
	if err != nil {
		return state, fmt.Errorf("read esc_countries: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return state, fmt.Errorf("read esc_countries: %w", err)
		}
		state.countryCodes[code] = true
	}
	if err := rows.Err(); err != nil {
		return state, fmt.Errorf("read esc_countries: %w", err)
	}
	counts := []struct {
		label string
		query string
		dest  *int
	}{
		{"esc_contests", "SELECT count(*) FROM esc_contests WHERE year < $1", &state.contests},
		{"esc_entries", "SELECT count(*) FROM esc_entries WHERE year < $1", &state.entries},
		{"esc_votes", "SELECT count(*) FROM esc_votes WHERE year < $1", &state.votes},
	}
	for _, count := range counts {
		if err := pool.QueryRow(ctx, count.query, int32(minRefreshYear)).Scan(count.dest); err != nil {
			return state, fmt.Errorf("count %s: %w", count.label, err)
		}
	}
	return state, nil
}

// batcher is a db.DBTX that queues the generated statements into a pgx batch
// instead of sending them one by one, so the importer keeps using the sqlc
// queries while writing tens of thousands of rows through few round trips.
type batcher struct {
	tx     pgx.Tx
	batch  *pgx.Batch
	queued int
}

var errBatchRead = errors.New("escimport: the batched querier does not run reads")

func (b *batcher) Exec(ctx context.Context, sql string, args ...interface{}) (pgconn.CommandTag, error) {
	b.batch.Queue(sql, args...)
	b.queued++
	if b.batch.Len() >= batchSize {
		return pgconn.CommandTag{}, b.flush(ctx)
	}
	return pgconn.CommandTag{}, nil
}

// Query, QueryRow and CopyFrom are never used on this path; the ESC queries
// driven here are all :exec.
func (b *batcher) Query(context.Context, string, ...interface{}) (pgx.Rows, error) {
	return nil, errBatchRead
}

func (b *batcher) QueryRow(context.Context, string, ...interface{}) pgx.Row {
	return errRow{}
}

func (b *batcher) CopyFrom(context.Context, pgx.Identifier, []string, pgx.CopyFromSource) (int64, error) {
	return 0, errBatchRead
}

// flush sends the queued statements and reports the first failure.
func (b *batcher) flush(ctx context.Context) error {
	if b.batch.Len() == 0 {
		return nil
	}
	results := b.tx.SendBatch(ctx, b.batch)
	err := results.Close()
	b.batch = &pgx.Batch{}
	return err
}

type errRow struct{}

func (errRow) Scan(...interface{}) error { return errBatchRead }

// verifyInput is what this run wrote: a nil data or refresh means that source
// was not used.
type verifyInput struct {
	data    *dataset
	refresh *escapiRefresh
	pre     preRefreshState
}

// countCheck is one row of the summary table: a count query, the size it is
// expected to have, and how to tell whether the two agree.
type countCheck struct {
	label  string
	query  string
	expect string
	ok     func(int) bool
}

// exactCheck expects exactly want rows.
func exactCheck(label, query string, want int) countCheck {
	return countCheck{
		label:  label,
		query:  query,
		expect: strconv.Itoa(want),
		ok:     func(n int) bool { return n == want },
	}
}

// countChecks builds the expected sizes of the four tables. Without -escapi
// they are the known size of the export; with it they are the rows the refresh
// leaves alone plus the rows the JSON carries, so a growing edition cannot make
// the check silently stale.
func countChecks(in verifyInput) []countCheck {
	if in.refresh == nil {
		return []countCheck{
			exactCheck("esc_countries", "SELECT count(*) FROM esc_countries", wantCountries),
			exactCheck("esc_contests", "SELECT count(*) FROM esc_contests", wantContests),
			{
				label:  "esc_entries",
				query:  "SELECT count(*) FROM esc_entries",
				expect: fmt.Sprintf("%d-%d", wantEntriesMin, wantEntriesMax),
				ok:     func(n int) bool { return n >= wantEntriesMin && n <= wantEntriesMax },
			},
			exactCheck("esc_votes", "SELECT count(*) FROM esc_votes", wantVotes),
		}
	}
	return []countCheck{
		exactCheck("esc_countries", "SELECT count(*) FROM esc_countries", len(in.pre.countryCodes)+len(in.refresh.newCountries)),
		exactCheck("esc_contests", "SELECT count(*) FROM esc_contests", in.pre.contests+len(in.refresh.editions)),
		exactCheck("esc_entries", "SELECT count(*) FROM esc_entries", in.pre.entries+len(in.refresh.entries)),
		exactCheck("esc_votes", "SELECT count(*) FROM esc_votes", in.pre.votes+len(in.refresh.votes)),
	}
}

// verifyImport reads the data back: the row counts and the point totals of
// every entry that has a final result. It returns an error (so the process
// exits non-zero) when a count is off, a vote row was skipped or an entry's
// points disagree with its final-round votes.
func verifyImport(ctx context.Context, pool *pgxpool.Pool, in verifyInput) error {
	q := db.New(pool)
	rows, err := q.ESCPointsVerification(ctx)
	if err != nil {
		return fmt.Errorf("verify points: %w", err)
	}
	var mismatches []string
	for _, row := range rows {
		if row.EntryPoints != row.VotePoints {
			mismatches = append(mismatches, fmt.Sprintf("%d %s %q (%q): entry has %d points, final votes sum to %d",
				row.Year, row.CountryCode, row.Performer, row.Song, row.EntryPoints, row.VotePoints))
		}
	}

	var problems []string
	fmt.Printf("\nESC reference import summary\n")
	fmt.Printf("%-22s %8s  %-10s %s\n", "count", "rows", "expected", "status")
	for _, check := range countChecks(in) {
		var n int
		if err := pool.QueryRow(ctx, check.query).Scan(&n); err != nil {
			return fmt.Errorf("count %s: %w", check.label, err)
		}
		status := "ok"
		if !check.ok(n) {
			status = "OUT OF RANGE"
			problems = append(problems, fmt.Sprintf("%s has %d rows, expected %s", check.label, n, check.expect))
		}
		fmt.Printf("%-22s %8d  %-10s %s\n", check.label, n, check.expect, status)
	}
	fmt.Printf("%-22s %8d  %-10s %s\n", "entries verified", len(rows), "—", "points_final non-NULL")
	fmt.Printf("%-22s %8d  %-10s %s\n", "point mismatches", len(mismatches), "0", "entry vs final votes")
	if in.data != nil {
		fmt.Printf("%-22s %8d  %-10s %s\n", "votes skipped", len(in.data.skippedVotes), "0", "invalid CSV rows")
	}
	if in.refresh != nil {
		refreshProblems, err := verifyRefresh(ctx, pool, in.refresh)
		if err != nil {
			return err
		}
		problems = append(problems, refreshProblems...)
	}

	if in.data != nil {
		for _, detail := range in.data.skippedVotes {
			log.Printf("escimport: warning: votes.csv %s", detail)
		}
	}
	for _, detail := range mismatches {
		log.Printf("escimport: points mismatch: %s", detail)
	}
	if len(mismatches) > 0 {
		problems = append(problems, fmt.Sprintf("%d entries disagree with their final-round votes", len(mismatches)))
	}
	if in.data != nil && len(in.data.skippedVotes) > 0 {
		problems = append(problems, fmt.Sprintf("%d vote rows were skipped", len(in.data.skippedVotes)))
	}
	if len(problems) > 0 {
		return fmt.Errorf("verification failed:\n  - %s", strings.Join(problems, "\n  - "))
	}
	fmt.Println("\nimport verified")
	return nil
}

// verifyRefresh prints the per-edition summary of the refreshed years and
// checks every one of them against the JSON it came from.
func verifyRefresh(ctx context.Context, pool *pgxpool.Pool, refresh *escapiRefresh) ([]string, error) {
	entriesPerYear, err := countByKey(ctx, pool, "SELECT year, count(*) FROM esc_entries WHERE year >= $1 GROUP BY year")
	if err != nil {
		return nil, err
	}
	votesPerRound, err := countByRound(ctx, pool, "SELECT year, round, count(*) FROM esc_votes WHERE year >= $1 GROUP BY year, round")
	if err != nil {
		return nil, err
	}

	var problems []string
	fmt.Printf("\nrefreshed editions (-escapi)\n")
	fmt.Printf("%-6s %8s %10s %13s %13s\n", "year", "entries", "final", "semi-final-1", "semi-final-2")
	for _, year := range refresh.editions {
		if got, want := entriesPerYear[year], refresh.entryCount[year]; got != want {
			problems = append(problems, fmt.Sprintf("%d has %d entries, the JSON has %d", year, got, want))
		}
		for _, round := range []string{"final", "semi-final-1", "semi-final-2"} {
			if got, want := votesPerRound[year][round], refresh.roundVotes[year][round]; got != want {
				problems = append(problems, fmt.Sprintf("%d %s has %d votes, the JSON has %d", year, round, got, want))
			}
		}
		fmt.Printf("%-6d %8d %10d %13d %13d\n", year, entriesPerYear[year],
			votesPerRound[year]["final"], votesPerRound[year]["semi-final-1"], votesPerRound[year]["semi-final-2"])
	}
	return problems, nil
}

// countByKey runs a "SELECT <int>, count(*)" query into a map.
func countByKey(ctx context.Context, pool *pgxpool.Pool, query string) (map[int]int, error) {
	rows, err := pool.Query(ctx, query, int32(minRefreshYear))
	if err != nil {
		return nil, fmt.Errorf("count refreshed editions: %w", err)
	}
	defer rows.Close()
	counts := make(map[int]int)
	for rows.Next() {
		var key, n int
		if err := rows.Scan(&key, &n); err != nil {
			return nil, fmt.Errorf("count refreshed editions: %w", err)
		}
		counts[key] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count refreshed editions: %w", err)
	}
	return counts, nil
}

// countByRound runs a "SELECT <year>, <round>, count(*)" query into a nested map.
func countByRound(ctx context.Context, pool *pgxpool.Pool, query string) (map[int]map[string]int, error) {
	rows, err := pool.Query(ctx, query, int32(minRefreshYear))
	if err != nil {
		return nil, fmt.Errorf("count refreshed votes: %w", err)
	}
	defer rows.Close()
	counts := make(map[int]map[string]int)
	for rows.Next() {
		var year, n int
		var round string
		if err := rows.Scan(&year, &round, &n); err != nil {
			return nil, fmt.Errorf("count refreshed votes: %w", err)
		}
		if counts[year] == nil {
			counts[year] = make(map[string]int, 3)
		}
		counts[year][round] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count refreshed votes: %w", err)
	}
	return counts, nil
}

// entryKey identifies one esc_entries row: the table's unique key.
type entryKey struct {
	year        int
	countryCode string
	performer   string
	song        string
}

func (k entryKey) less(other entryKey) bool {
	if k.year != other.year {
		return k.year < other.year
	}
	if k.countryCode != other.countryCode {
		return k.countryCode < other.countryCode
	}
	if k.performer != other.performer {
		return k.performer < other.performer
	}
	return k.song < other.song
}

// mergedEntry collects the rows the export sometimes splits one entry across:
// the row with a 2-letter country id carries the final result, the row that
// names the country carries the semi-final. The code row is authoritative, so
// each column takes its value when it has one and the other row fills the
// blanks (the pairs are complementary, never contradictory).
type mergedEntry struct {
	col  map[string]int
	code []string
	name []string
}

func newMergedEntry(col map[string]int) *mergedEntry {
	return &mergedEntry{col: col, code: make([]string, len(col)), name: make([]string, len(col))}
}

func (m *mergedEntry) add(row csvRow, authoritative bool) {
	target := m.name
	if authoritative {
		target = m.code
	}
	for i := range target {
		if target[i] == "" && strings.TrimSpace(row.at(i)) != "" {
			target[i] = row.at(i)
		}
	}
}

func (m *mergedEntry) get(column string) string {
	i, ok := m.col[column]
	if !ok {
		return ""
	}
	if value := m.code[i]; value != "" {
		return value
	}
	return m.name[i]
}

// params converts the merged cells into the upsert argument.
func (m *mergedEntry) params(key entryKey) (db.UpsertESCEntryParams, error) {
	entry := db.UpsertESCEntryParams{
		Year:          int32(key.year),
		CountryCode:   key.countryCode,
		Performer:     key.performer,
		Song:          key.song,
		Composers:     nilIfEmpty(m.get("composers")),
		Lyricists:     nilIfEmpty(m.get("lyricists")),
		Lyrics:        nilIfEmpty(m.get("lyrics")),
		YoutubeUrl:    nilIfEmpty(m.get("youtube_url")),
		PerformerNorm: store.FoldSearchToken(key.performer),
		SongNorm:      store.FoldSearchToken(key.song),
	}
	numbers := make(map[string]*int, len(entryIntColumns))
	for _, column := range entryIntColumns {
		value, err := parseNullInt(m.get(column))
		if err != nil {
			return db.UpsertESCEntryParams{}, fmt.Errorf("entry %d %s %q: %s: %w", key.year, key.countryCode, key.performer, column, err)
		}
		numbers[column] = value
	}
	num := func(column string) *int32 { return toInt32Ptr(numbers[column]) }
	entry.PlaceContest = num("place_contest")
	entry.PlaceFinal = num("place_final")
	entry.PointsFinal = num("points_final")
	entry.PointsTeleFinal = num("points_tele_final")
	entry.PointsJuryFinal = num("points_jury_final")
	entry.SfNum = num("sf_num")
	entry.PlaceSf = num("place_sf")
	entry.PointsSf = num("points_sf")
	entry.PointsTeleSf = num("points_tele_sf")
	entry.PointsJurySf = num("points_jury_sf")
	entry.RunningFinal = num("running_final")
	entry.RunningSf = num("running_sf")
	return entry, nil
}

// csvTable is a parsed CSV file: its header and records, each padded to the
// header width so ragged records read as empty cells.
type csvTable struct {
	name    string
	columns []string
	rows    []csvRow
}

type csvRow []string

func (r csvRow) at(i int) string {
	if i < 0 || i >= len(r) {
		return ""
	}
	return r[i]
}

func (r csvRow) get(col map[string]int, name string) string {
	i, ok := col[name]
	if !ok {
		return ""
	}
	return r.at(i)
}

// columnIndex maps the requested column names to their cells, failing when the
// export lost a column.
func (t *csvTable) columnIndex(names ...string) (map[string]int, error) {
	index := make(map[string]int, len(t.columns))
	for i, column := range t.columns {
		if _, ok := index[column]; !ok {
			index[column] = i
		}
	}
	for _, name := range names {
		if _, ok := index[name]; !ok {
			return nil, fmt.Errorf("%s: missing column %q", t.name, name)
		}
	}
	return index, nil
}

// readCSV parses one export file. The files are not strictly quoted (notebook
// debug lines, stray quotes inside unquoted fields, records shorter than the
// header), so the reader tolerates lazy quotes and ragged records.
func readCSV(path string) (*csvTable, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = file.Close() }()

	reader := csv.NewReader(file)
	reader.LazyQuotes = true
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("read %s: no header row", path)
	}

	table := &csvTable{name: filepath.Base(path), columns: records[0], rows: make([]csvRow, 0, len(records)-1)}
	for _, record := range records[1:] {
		row := make(csvRow, len(table.columns))
		copy(row, record)
		table.rows = append(table.rows, row)
	}
	return table, nil
}

// isCountryCode reports whether code is one of the dataset's country ids: the
// 2-letter codes plus "wld", the Rest of the World jury that voted in 2023.
func isCountryCode(code string) bool {
	return code == "wld" || codePattern.MatchString(code)
}

// aliasCountry folds a legacy dataset id onto its modern country code.
func aliasCountry(code string) string {
	if alias, ok := countryAliases[code]; ok {
		return alias
	}
	return code
}

// normalizeCountryName fixes the one mangled country name in the export:
// Croatia's neighbours appear as "North MacedoniaN.Macedonia" in the 2021 and
// 2022 rows.
func normalizeCountryName(name string) string {
	name = strings.TrimSpace(name)
	if strings.HasPrefix(name, "North Macedonia") {
		return "North Macedonia"
	}
	return name
}

// parseNullInt parses one integer cell. The export writes numbers both as
// integers ("19") and as floats ("19.0"), and leaves cells empty (or "nan")
// when it has no value.
func parseNullInt(s string) (*int, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "nan") {
		return nil, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil, fmt.Errorf("parse %q as a number", s)
	}
	n := int(math.Round(f))
	return &n, nil
}

func parseInt32Ptr(s string) (*int32, error) {
	n, err := parseNullInt(s)
	if err != nil {
		return nil, err
	}
	return toInt32Ptr(n), nil
}

func toInt32Ptr(n *int) *int32 {
	if n == nil {
		return nil
	}
	value := int32(*n)
	return &value
}

func nilIfEmpty(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

// polishNames are the Polish country names, keyed by dataset code.
var polishNames = map[string]string{
	"al":  "Albania",
	"ad":  "Andora",
	"am":  "Armenia",
	"au":  "Australia",
	"at":  "Austria",
	"az":  "Azerbejdżan",
	"by":  "Białoruś",
	"be":  "Belgia",
	"ba":  "Bośnia i Hercegowina",
	"bg":  "Bułgaria",
	"ch":  "Szwajcaria",
	"cy":  "Cypr",
	"cz":  "Czechy",
	"de":  "Niemcy",
	"dk":  "Dania",
	"ee":  "Estonia",
	"es":  "Hiszpania",
	"fi":  "Finlandia",
	"fr":  "Francja",
	"gb":  "Wielka Brytania",
	"ge":  "Gruzja",
	"gr":  "Grecja",
	"hr":  "Chorwacja",
	"hu":  "Węgry",
	"ie":  "Irlandia",
	"il":  "Izrael",
	"is":  "Islandia",
	"it":  "Włochy",
	"lt":  "Litwa",
	"lu":  "Luksemburg",
	"lv":  "Łotwa",
	"ma":  "Maroko",
	"mc":  "Monako",
	"md":  "Mołdawia",
	"me":  "Czarnogóra",
	"mk":  "Macedonia Północna",
	"mt":  "Malta",
	"nl":  "Holandia",
	"no":  "Norwegia",
	"pl":  "Polska",
	"pt":  "Portugalia",
	"ro":  "Rumunia",
	"rs":  "Serbia",
	"ru":  "Rosja",
	"se":  "Szwecja",
	"si":  "Słowenia",
	"sk":  "Słowacja",
	"sm":  "San Marino",
	"tr":  "Turcja",
	"ua":  "Ukraina",
	"cs":  "Serbia i Czarnogóra",
	"yu":  "Jugosławia",
	"wld": "Reszta świata",
}
