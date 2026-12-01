// Command escimport loads the Eurovision Song Contest reference dataset (the
// esc_data CSV export) into the ESC tables of migration 000002.
//
// It is a one-shot maintenance tool, not part of the server: it applies the
// pending migrations itself, upserts countries, contests, entries and votes in
// one transaction through batched pgx pipelines, then reads the result back and
// verifies it against the dataset's own point totals. Every write is an upsert,
// so re-running it against the same export is safe.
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

// defaultDataDir is the working copy of the esc_data export on the maintainer's
// machine; -data overrides it.
const defaultDataDir = "/Users/pawelsiwon/Documents/git/python/esc_data"

// Expected size of a full import. The importer fails when the dataset drifts
// outside these bounds, because a changed export needs a human look before it
// lands in the reference tables (1719 = the export's 1734 rows with the 15
// split 2023 rows merged).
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
	dataDir := flag.String("data", defaultDataDir, "directory holding the esc_data CSV export")
	flag.Parse()
	if *dsn == "" {
		log.Fatal(`-db is required (or set DATABASE_URL), e.g. -db "$DATABASE_URL"`)
	}
	if err := run(context.Background(), *dsn, *dataDir); err != nil {
		log.Fatalf("escimport: %v", err)
	}
}

func run(ctx context.Context, dsn, dataDir string) error {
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

	data, err := loadDataset(dataDir)
	if err != nil {
		return err
	}
	log.Printf("escimport: importing %d countries, %d contests, %d entries, %d votes from %s",
		len(data.countries), len(data.contests), len(data.entries), len(data.votes), dataDir)

	if err := importAll(ctx, pool, data); err != nil {
		return err
	}
	return verifyImport(ctx, pool, data)
}

// dataset is everything to write, in the order it has to be written.
type dataset struct {
	countries []db.UpsertESCCountryParams
	contests  []db.UpsertESCContestParams
	entries   []db.UpsertESCEntryParams
	votes     []db.UpsertESCVoteParams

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
	data.contests, err = buildContests(hosts, nameToCode, years)
	if err != nil {
		return nil, err
	}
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

// buildContests pairs every edition the dataset covers with the host
// information of esc_hosts.csv.
func buildContests(hosts *csvTable, nameToCode map[string]string, years map[int]bool) ([]db.UpsertESCContestParams, error) {
	col, err := hosts.columnIndex("Year", "Host Country", "Host City")
	if err != nil {
		return nil, err
	}
	hostByYear := make(map[int]csvRow, len(hosts.rows))
	hostYears := make([]int, 0, len(hosts.rows))
	for _, row := range hosts.rows {
		yearText := strings.TrimSpace(row.get(col, "Year"))
		if !yearPattern.MatchString(yearText) {
			continue
		}
		year, convErr := strconv.Atoi(yearText)
		if convErr != nil {
			return nil, fmt.Errorf("esc_hosts.csv: year %q: %w", yearText, convErr)
		}
		hostByYear[year] = row
		hostYears = append(hostYears, year)
	}
	sort.Ints(hostYears)

	editionYears := make([]int, 0, len(years))
	for year := range years {
		editionYears = append(editionYears, year)
	}
	sort.Ints(editionYears)

	contests := make([]db.UpsertESCContestParams, 0, len(editionYears))
	for _, year := range editionYears {
		contest := db.UpsertESCContestParams{Year: int32(year)}
		row, ok := hostByYear[year]
		if !ok {
			log.Printf("escimport: warning: no host row for %d, host country and city left NULL", year)
			contests = append(contests, contest)
			continue
		}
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
		contests = append(contests, contest)
	}

	for _, year := range hostYears {
		if !years[year] {
			log.Printf("escimport: warning: esc_hosts.csv lists %d, which the dataset has no entries or votes for; skipped", year)
		}
	}
	return contests, nil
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

// verifyImport reads the imported data back: the row counts and the point
// totals of every entry that has a final result. It returns an error (so the
// process exits non-zero) when a count is off, a vote row was skipped or an
// entry's points disagree with its final-round votes.
func verifyImport(ctx context.Context, pool *pgxpool.Pool, data *dataset) error {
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

	checks := []struct {
		label  string
		query  string
		expect string
		ok     func(int) bool
	}{
		{"esc_countries", "SELECT count(*) FROM esc_countries", fmt.Sprint(wantCountries),
			func(n int) bool { return n == wantCountries }},
		{"esc_contests", "SELECT count(*) FROM esc_contests", fmt.Sprint(wantContests),
			func(n int) bool { return n == wantContests }},
		{"esc_entries", "SELECT count(*) FROM esc_entries", fmt.Sprintf("%d-%d", wantEntriesMin, wantEntriesMax),
			func(n int) bool { return n >= wantEntriesMin && n <= wantEntriesMax }},
		{"esc_votes", "SELECT count(*) FROM esc_votes", fmt.Sprint(wantVotes),
			func(n int) bool { return n == wantVotes }},
	}

	var problems []string
	fmt.Printf("\nESC reference import summary\n")
	fmt.Printf("%-22s %8s  %-10s %s\n", "count", "rows", "expected", "status")
	for _, check := range checks {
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
	fmt.Printf("%-22s %8d  %-10s %s\n", "votes skipped", len(data.skippedVotes), "0", "invalid rows")

	for _, detail := range data.skippedVotes {
		log.Printf("escimport: warning: votes.csv %s", detail)
	}
	for _, detail := range mismatches {
		log.Printf("escimport: points mismatch: %s", detail)
	}
	if len(mismatches) > 0 {
		problems = append(problems, fmt.Sprintf("%d entries disagree with their final-round votes", len(mismatches)))
	}
	if len(data.skippedVotes) > 0 {
		problems = append(problems, fmt.Sprintf("%d vote rows were skipped", len(data.skippedVotes)))
	}
	if len(problems) > 0 {
		return fmt.Errorf("verification failed:\n  - %s", strings.Join(problems, "\n  - "))
	}
	fmt.Println("\nimport verified")
	return nil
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
