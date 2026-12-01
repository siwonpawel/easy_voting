// The EurovisionAPI dataset (senior.json, release 2026.6) is the second source
// escimport can read. It covers 1956-2026 in one JSON file, including what the
// esc_data CSV export never had: the 2023 semi-final votes, the 2023 SF2
// entry results and every edition from 2024 on. From 2023 onwards it is
// treated as authoritative and replaces the CSV rows of those years.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"easy-voting/backend/internal/db"
	"easy-voting/backend/internal/store"
)

// minRefreshYear is the first edition the JSON owns. Before it the CSV export
// stays in charge, so the refresh never deletes anything older.
const minRefreshYear = 2023

// escapiRoundNames maps the dataset's round names onto esc_votes.round.
var escapiRoundNames = map[string]string{
	"final":      "final",
	"semifinal":  "semi-final",
	"semifinal1": "semi-final-1",
	"semifinal2": "semi-final-2",
}

// escapiSfNumbers maps a semi-final round name onto esc_entries.sf_num (0 is
// the single semi-final of 2004-2007, the convention the CSV import follows).
var escapiSfNumbers = map[string]int{
	"semifinal":  0,
	"semifinal1": 1,
	"semifinal2": 2,
}

// The JSON structs mirror senior.json. Nullable values are pointers, because a
// performance without a place or with no scores at all is not a zero.
type escapiEdition struct {
	Year        int                `json:"Year"`
	Contestants []escapiContestant `json:"Contestants"`
	Rounds      []escapiRound      `json:"Rounds"`
}

type escapiContestant struct {
	Id        int           `json:"Id"`
	Country   string        `json:"Country"`
	Artist    string        `json:"Artist"`
	Song      string        `json:"Song"`
	Composers []string      `json:"Composers"`
	Lyricists []string      `json:"Lyricists"`
	Lyrics    []escapiLyric `json:"Lyrics"`
	VideoUrls []string      `json:"VideoUrls"`
}

type escapiLyric struct {
	Type    int    `json:"Type"` // 0 = as performed, 1 = translation
	Content string `json:"Content"`
}

type escapiRound struct {
	Name         string              `json:"Name"`
	Performances []escapiPerformance `json:"Performances"`
}

type escapiPerformance struct {
	ContestantId int           `json:"ContestantId"`
	Running      *int          `json:"Running"`
	Place        *int          `json:"Place"`
	Scores       []escapiScore `json:"Scores"`
}

type escapiScore struct {
	Name   string         `json:"Name"`
	Points int            `json:"Points"`
	Votes  map[string]int `json:"Votes"`
}

// escapiRefresh is everything the JSON contributes: the editions it owns, the
// countries it needs, and the rows that replace those editions.
type escapiRefresh struct {
	editions []int // refreshed years, ascending
	entries  []db.UpsertESCEntryParams
	votes    []db.UpsertESCVoteParams
	contests []db.UpsertESCContestParams

	entryCount map[int]int            // year → entries, for the summary
	roundVotes map[int]map[string]int // year → esc_votes.round → rows

	// countryNames is the dataset's English names (countries.json, id → name);
	// countryCodes is every code the refreshed editions mention, and
	// newCountries the upserts for the ones the database did not know yet,
	// filled in by prepareCountries.
	countryNames map[string]string
	countryCodes map[string]bool
	newCountries []db.UpsertESCCountryParams
}

// loadESCAPI parses senior.json and builds the rows of every edition from
// minRefreshYear on. hosts is the esc_hosts.csv table when -data was given, so
// refreshed editions keep the host the CSV knows about.
func loadESCAPI(path string, hosts map[int]db.UpsertESCContestParams) (*escapiRefresh, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	var editions []escapiEdition
	if err := json.Unmarshal(raw, &editions); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	refresh := &escapiRefresh{
		entryCount:   make(map[int]int, len(editions)),
		roundVotes:   make(map[int]map[string]int, len(editions)),
		countryNames: readESCapiCountryNames(filepath.Join(filepath.Dir(path), "countries.json")),
		countryCodes: make(map[string]bool, len(polishNames)),
	}
	for _, edition := range editions {
		if edition.Year < minRefreshYear {
			continue
		}
		if err := refresh.addEdition(edition, hosts); err != nil {
			return nil, err
		}
	}
	if len(refresh.editions) == 0 {
		return nil, fmt.Errorf("%s carries no edition from %d on", path, minRefreshYear)
	}
	log.Printf("escimport: %s: editions %d-%d, %d entries, %d votes",
		filepath.Base(path), refresh.editions[0], refresh.editions[len(refresh.editions)-1],
		len(refresh.entries), len(refresh.votes))
	return refresh, nil
}

// addEdition builds the contest, entry and vote rows of one edition. An entry
// that only the semi-finals list gets no final result: 2024 Netherlands was
// disqualified between SF2 and the final, so it stays a semi-finalist here
// rather than being completed with invented points.
func (r *escapiRefresh) addEdition(edition escapiEdition, hosts map[int]db.UpsertESCContestParams) error {
	contest := db.UpsertESCContestParams{Year: int32(edition.Year)}
	if host, ok := hosts[edition.Year]; ok {
		contest.HostCountry, contest.HostCity = host.HostCountry, host.HostCity
	} else {
		log.Printf("escimport: warning: no host row for %d, host country and city left unchanged", edition.Year)
	}
	r.editions = append(r.editions, edition.Year)
	r.contests = append(r.contests, contest)
	r.roundVotes[edition.Year] = make(map[string]int)

	byId := make(map[int]escapiContestant, len(edition.Contestants))
	for _, contestant := range edition.Contestants {
		if _, dup := byId[contestant.Id]; dup {
			return fmt.Errorf("%d: duplicate contestant id %d", edition.Year, contestant.Id)
		}
		byId[contestant.Id] = contestant
	}

	final := make(map[int]escapiPerformance, len(byId))
	semis := make(map[int]escapiPerformance, len(byId))
	sfNum := make(map[int]int, len(byId))
	for _, round := range edition.Rounds {
		if _, ok := escapiRoundNames[round.Name]; !ok {
			return fmt.Errorf("%d: unknown round %q", edition.Year, round.Name)
		}
		done := make(map[int]bool, len(round.Performances))
		for _, performance := range round.Performances {
			contestant, ok := byId[performance.ContestantId]
			if !ok {
				return fmt.Errorf("%d round %s: unknown contestant id %d", edition.Year, round.Name, performance.ContestantId)
			}
			if done[performance.ContestantId] {
				return fmt.Errorf("%d round %s: contestant %d performs twice", edition.Year, round.Name, performance.ContestantId)
			}
			done[performance.ContestantId] = true
			if err := r.addVotes(edition.Year, round.Name, contestant.Country, performance); err != nil {
				return err
			}
			if round.Name == "final" {
				final[performance.ContestantId] = performance
				continue
			}
			semis[performance.ContestantId] = performance
			sfNum[performance.ContestantId] = escapiSfNumbers[round.Name]
		}
	}

	contestants := make([]escapiContestant, 0, len(edition.Contestants))
	for _, contestant := range edition.Contestants {
		contestants = append(contestants, contestant)
	}
	sort.Slice(contestants, func(i, j int) bool { return contestants[i].Country < contestants[j].Country })
	for _, contestant := range contestants {
		var finalPerformance, semiPerformance *escapiPerformance
		if performance, ok := final[contestant.Id]; ok {
			finalPerformance = &performance
		}
		if performance, ok := semis[contestant.Id]; ok {
			semiPerformance = &performance
		}
		entry, err := r.entry(edition.Year, contestant, finalPerformance, semiPerformance, sfNum[contestant.Id])
		if err != nil {
			return err
		}
		r.entries = append(r.entries, entry)
		r.entryCount[edition.Year]++
	}
	return nil
}

// entry turns one contestant plus its round results into an esc_entries row.
func (r *escapiRefresh) entry(year int, contestant escapiContestant, final, semi *escapiPerformance, semiNum int) (db.UpsertESCEntryParams, error) {
	code, ok := escapiCountryCode(contestant.Country)
	if !ok {
		return db.UpsertESCEntryParams{}, fmt.Errorf("%d: unmapped country %q (entry %q)", year, contestant.Country, contestant.Song)
	}
	r.noteCountry(code)

	entry := db.UpsertESCEntryParams{
		Year:          int32(year),
		CountryCode:   code,
		Performer:     contestant.Artist,
		Song:          contestant.Song,
		Composers:     nilIfEmpty(strings.Join(contestant.Composers, ";")),
		Lyricists:     nilIfEmpty(strings.Join(contestant.Lyricists, ";")),
		Lyrics:        nilIfEmpty(escapiLyrics(contestant.Lyrics)),
		YoutubeUrl:    nilIfEmpty(escapiYoutubeURL(contestant.VideoUrls)),
		PerformerNorm: store.FoldSearchToken(contestant.Artist),
		SongNorm:      store.FoldSearchToken(contestant.Song),
	}
	// place_contest is the overall place in the edition: the final result for a
	// finalist, unknown (NULL) for an entry that only ever performed in a semi.
	if final != nil {
		entry.PlaceFinal = toInt32Ptr(final.Place)
		entry.PlaceContest = entry.PlaceFinal
		entry.PointsFinal = escapiPoints(final, "total")
		entry.PointsTeleFinal = escapiPoints(final, "public")
		entry.PointsJuryFinal = escapiPoints(final, "jury")
		entry.RunningFinal = toInt32Ptr(final.Running)
	}
	if semi != nil {
		entry.SfNum = toInt32Ptr(&semiNum)
		entry.PlaceSf = toInt32Ptr(semi.Place)
		entry.PointsSf = escapiPoints(semi, "total")
		entry.PointsTeleSf = escapiPoints(semi, "public")
		entry.PointsJurySf = escapiPoints(semi, "jury")
		entry.RunningSf = toInt32Ptr(semi.Running)
	}
	return entry, nil
}

// addVotes writes the voter → recipient rows of one performance. The dataset
// lists each voter once per score (`total`, and for 2016+ finals `public` and
// `jury`), including the zeros it recorded; the rows mirror that.
func (r *escapiRefresh) addVotes(year int, roundName, toCountry string, performance escapiPerformance) error {
	round := escapiRoundNames[roundName]
	to, ok := escapiCountryCode(toCountry)
	if !ok {
		return fmt.Errorf("%d round %s: unmapped country %q", year, round, toCountry)
	}
	r.noteCountry(to)

	scores := make(map[string]escapiScore, len(performance.Scores))
	for _, score := range performance.Scores {
		scores[score.Name] = score
	}
	total, ok := scores["total"]
	if !ok || total.Votes == nil {
		// Editions without a vote breakdown (1956, and the cancelled 2020)
		// carry no scores at all; there is nothing to insert.
		return nil
	}
	tele, hasTele := scores["public"]
	jury, hasJury := scores["jury"]

	voters := make([]string, 0, len(total.Votes))
	for voter := range total.Votes {
		voters = append(voters, voter)
	}
	sort.Strings(voters)
	for _, voter := range voters {
		from, ok := escapiCountryCode(voter)
		if !ok {
			return fmt.Errorf("%d round %s: unmapped voter %q", year, round, voter)
		}
		r.noteCountry(from)
		vote := db.UpsertESCVoteParams{
			Year:        int32(year),
			Round:       round,
			FromCountry: from,
			ToCountry:   to,
			TotalPoints: int32(total.Votes[voter]),
		}
		if hasTele {
			points := int32(tele.Votes[voter])
			vote.TelePoints = &points
		}
		if hasJury {
			points := int32(jury.Votes[voter])
			vote.JuryPoints = &points
		}
		r.votes = append(r.votes, vote)
		r.roundVotes[year][round]++
	}
	// A voter the split scores know but the total does not would be dropped by
	// iterating the total only; the dataset never does it, so report it rather
	// than lose a row.
	for name, score := range map[string]escapiScore{"public": tele, "jury": jury} {
		for voter := range score.Votes {
			if _, ok := total.Votes[voter]; !ok {
				return fmt.Errorf("%d round %s: %s vote of %q has no total", year, round, name, voter)
			}
		}
	}
	return nil
}

// noteCountry remembers that the refreshed editions mention code.
func (r *escapiRefresh) noteCountry(code string) {
	r.countryCodes[code] = true
}

// escapiFallbackNames names the ids countries.json does not list. Only "wld"
// is in use: the dataset writes "WLD" as a voter but has no country entry for
// the Rest of the World.
var escapiFallbackNames = map[string]string{"wld": "Rest of the World"}

// prepareCountries builds the esc_countries upserts for the codes the database
// does not know yet. Existing rows are left alone: the CSV import owns the
// English and Polish names of the countries it covers.
func (r *escapiRefresh) prepareCountries(existing map[string]bool) {
	codes := make([]string, 0, len(r.countryCodes))
	for code := range r.countryCodes {
		if !existing[code] {
			codes = append(codes, code)
		}
	}
	sort.Strings(codes)
	for _, code := range codes {
		nameEN := r.countryNames[code]
		if nameEN == "" {
			nameEN = escapiFallbackNames[code]
		}
		if nameEN == "" {
			log.Printf("escimport: warning: no English name for new country %q, using the code", code)
			nameEN = code
		}
		namePL, ok := polishNames[code]
		if !ok {
			log.Printf("escimport: warning: no Polish name for new country %q, using the English one", code)
			namePL = nameEN
		}
		r.newCountries = append(r.newCountries, db.UpsertESCCountryParams{
			Code:       code,
			NameEn:     nameEN,
			NamePl:     namePL,
			NameEnNorm: store.FoldSearchToken(nameEN),
			NamePlNorm: store.FoldSearchToken(namePL),
		})
	}
	for _, country := range r.newCountries {
		log.Printf("escimport: new esc_countries row %q (%s)", country.Code, country.NameEn)
	}
	if len(r.newCountries) > 0 {
		log.Printf("escimport: warning: %d country code(s) were not in esc_countries; review their Polish names", len(r.newCountries))
	}
}

// escapiCountryCode maps one of the dataset's country ids ("SE", "WLD",
// "GB-WLS") onto our esc_countries code. The second result is false when the id
// is no 2-letter code at all, so the caller can fail instead of dropping it.
func escapiCountryCode(id string) (string, bool) {
	code := aliasCountry(strings.ToLower(strings.TrimSpace(id)))
	if !isCountryCode(code) {
		return "", false
	}
	return code, true
}

// escapiPoints reads one score's point total, NULL when the performance has no
// such score (semi-finals before 2026 carry no televote/jury split).
func escapiPoints(performance *escapiPerformance, name string) *int32 {
	if performance == nil {
		return nil
	}
	for _, score := range performance.Scores {
		if score.Name == name {
			points := int32(score.Points)
			return &points
		}
	}
	return nil
}

// escapiLyrics picks the original-language text (Type 0), the one the export
// keeps, falling back to whatever version the dataset has.
func escapiLyrics(versions []escapiLyric) string {
	for _, version := range versions {
		if version.Type == 0 && strings.TrimSpace(version.Content) != "" {
			return version.Content
		}
	}
	for _, version := range versions {
		if strings.TrimSpace(version.Content) != "" {
			return version.Content
		}
	}
	return ""
}

// escapiYoutubeURL turns the dataset's first video embed URL into the watch
// URL the export stores ("https://youtube.com/watch?v=…").
func escapiYoutubeURL(urls []string) string {
	const embed = "https://www.youtube-nocookie.com/embed/"
	for _, url := range urls {
		url = strings.TrimSpace(url)
		if url == "" {
			continue
		}
		if id, ok := strings.CutPrefix(url, embed); ok && id != "" {
			return "https://youtube.com/watch?v=" + id
		}
		return url
	}
	return ""
}

// readESCapiCountryNames reads countries.json, the dataset's id → English name
// table, from the directory senior.json sits in. It is only needed for a
// country the database does not know yet, so a missing file is not an error.
func readESCapiCountryNames(path string) map[string]string {
	raw, err := os.ReadFile(path)
	if err != nil {
		log.Printf("escimport: warning: %s not readable (%v); a new country would fall back to its code", path, err)
		return map[string]string{}
	}
	var names map[string]string
	if err := json.Unmarshal(raw, &names); err != nil {
		log.Printf("escimport: warning: %s is not an id → name map (%v); a new country would fall back to its code", path, err)
		return map[string]string{}
	}
	byCode := make(map[string]string, len(names))
	for id, name := range names {
		if code, ok := escapiCountryCode(id); ok {
			byCode[code] = name
		}
	}
	return byCode
}
