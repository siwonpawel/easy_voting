package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"easy-voting/backend/internal/store"
)

// --- fake ESC store ----------------------------------------------------------

// escFake is a small fixed Eurovision dataset implementing store.ESCStore. It
// mirrors the real queries: token matching over the folded names/performer/
// song, the year filter, and the "year desc, final place, contest place,
// performer" ordering.
type escFake struct {
	mu        sync.Mutex
	entries   []store.ESCEntry
	years     []store.ESCContestYear
	countries []store.ESCCountry
	averages  []store.ESCCountryAverage
	votes     map[string][]store.ESCCountryVote // "year:country" → votes in query order
	// The country page's vote averages: "code" → the rows the real GROUP BY
	// queries return for it.
	received map[string][]store.ESCVoteAverage
	given    map[string][]store.ESCVoteAverage
	// The dashboard's two all-countries rankings, in the order their queries
	// return them (wins desc / average desc, the country code breaking ties).
	winners    []store.ESCWinner
	favourites []store.ESCVoteAverage
	// The jury half of the favourites, same ordering rules. Its rows count
	// published jury scores only, so a country whose jury_points are NULL
	// arrives here with fewer votes than it has received overall.
	juryFavourites []store.ESCVoteAverage
	err            error
	// fuzzyHits counts how often the stub fallback actually produced rows, so a
	// test can tell the strict path from the fuzzy one.
	fuzzyHits int
	// last call, for the limit/token assertions
	lastYear   *int
	lastTokens []string
	lastLimit  int
	// last year and window the averages were asked for
	avgYear   int
	avgWindow int
	// last year and country the votes were asked for
	voteYear    int
	voteCountry string
	// last country code the country page's three queries were asked for
	countryEntries  string
	countryReceived string
	countryGiven    string
}

func intPtr(v int) *int { return &v }

// newESCFake builds the fixture: full 2023 final + one semi-finalist, 1969's
// four shared first places, 1956 and 2020 without results, and a 2022 entry so
// the index has three editions to order.
func newESCFake() *escFake {
	return &escFake{
		averages: []store.ESCCountryAverage{
			{CountryCode: "se", AvgPoints: 214, Finals: 49},
			{CountryCode: "fi", AvgPoints: 150, Finals: 40},
			{CountryCode: "pl", AvgPoints: 60, Finals: 17},
		},
		// The dashboard's win table: two seven-time winners, one with five and
		// eighteen smaller ones, so the chart's top-15 + "Pozostałe (6)" path
		// is exercised (fifteen bars plus the merged bar).
		winners: []store.ESCWinner{
			{CountryCode: "ie", Wins: 7},
			{CountryCode: "se", Wins: 7},
			{CountryCode: "gb", Wins: 5},
			{CountryCode: "fr", Wins: 3},
			{CountryCode: "nl", Wins: 3},
			{CountryCode: "at", Wins: 2},
			{CountryCode: "de", Wins: 2},
			{CountryCode: "dk", Wins: 2},
			{CountryCode: "es", Wins: 2},
			{CountryCode: "it", Wins: 2},
			{CountryCode: "no", Wins: 2},
			{CountryCode: "ua", Wins: 2},
			{CountryCode: "aa", Wins: 1},
			{CountryCode: "bb", Wins: 1},
			{CountryCode: "cc", Wins: 1},
			{CountryCode: "ch", Wins: 1},
			{CountryCode: "dd", Wins: 1},
			{CountryCode: "ee", Wins: 1},
			{CountryCode: "ff", Wins: 1},
			{CountryCode: "fi", Wins: 1},
			{CountryCode: "pl", Wins: 1},
		},
		// The dashboard's favourites, in the query's order (average desc, code
		// breaking ties). 'zz' averages 12 points but over 29 votes only, so
		// the 30-vote threshold must drop it; 'cc' has exactly 30 and stays.
		// Eighteen countries pass the threshold, so their chart also merges a
		// weighted "Pozostałe (3)" bar.
		favourites: []store.ESCVoteAverage{
			{CountryCode: "zz", AvgPoints: 12, VoteCount: 29},
			{CountryCode: "yy", AvgPoints: 10, VoteCount: 7},
			{CountryCode: "se", AvgPoints: 9.41, VoteCount: 1234},
			{CountryCode: "ie", AvgPoints: 8.25, VoteCount: 900},
			{CountryCode: "gb", AvgPoints: 7, VoteCount: 500},
			{CountryCode: "fr", AvgPoints: 6.8, VoteCount: 480},
			{CountryCode: "it", AvgPoints: 6.5, VoteCount: 460},
			{CountryCode: "nl", AvgPoints: 6.4, VoteCount: 440},
			{CountryCode: "es", AvgPoints: 6.3, VoteCount: 420},
			{CountryCode: "de", AvgPoints: 6.2, VoteCount: 400},
			{CountryCode: "no", AvgPoints: 6.1, VoteCount: 380},
			{CountryCode: "dk", AvgPoints: 6, VoteCount: 360},
			{CountryCode: "ua", AvgPoints: 5.9, VoteCount: 340},
			{CountryCode: "at", AvgPoints: 5.8, VoteCount: 320},
			{CountryCode: "pl", AvgPoints: 5.7, VoteCount: 300},
			{CountryCode: "fi", AvgPoints: 5.6, VoteCount: 280},
			{CountryCode: "ch", AvgPoints: 5.5, VoteCount: 260},
			{CountryCode: "aa", AvgPoints: 5.4, VoteCount: 240},
			{CountryCode: "bb", AvgPoints: 5.3, VoteCount: 100},
			{CountryCode: "cc", AvgPoints: 5.2, VoteCount: 30},
		},
		// The jury ranking: same order rule. 'zz' averages 11.5 over 29 jury
		// votes, one short of the threshold, and 'yy' has the best average of
		// all but only 12 of its many received votes carry a jury score (the
		// pre-2016 editions publish none), so neither may be ranked. 'cc' has
		// exactly 30 and stays. Eighteen countries qualify, so the jury chart
		// also merges a weighted "Pozostałe (3)" bar.
		juryFavourites: []store.ESCVoteAverage{
			{CountryCode: "zz", AvgPoints: 11.5, VoteCount: 29},
			{CountryCode: "se", AvgPoints: 9.4, VoteCount: 400},
			{CountryCode: "yy", AvgPoints: 9, VoteCount: 12},
			{CountryCode: "ie", AvgPoints: 8.2, VoteCount: 380},
			{CountryCode: "gb", AvgPoints: 7.6, VoteCount: 360},
			{CountryCode: "fr", AvgPoints: 7, VoteCount: 340},
			{CountryCode: "nl", AvgPoints: 6.4, VoteCount: 320},
			{CountryCode: "it", AvgPoints: 6, VoteCount: 300},
			{CountryCode: "es", AvgPoints: 5.6, VoteCount: 280},
			{CountryCode: "de", AvgPoints: 5, VoteCount: 260},
			{CountryCode: "no", AvgPoints: 4.4, VoteCount: 240},
			{CountryCode: "dk", AvgPoints: 4, VoteCount: 220},
			{CountryCode: "ua", AvgPoints: 3.6, VoteCount: 200},
			{CountryCode: "at", AvgPoints: 3, VoteCount: 180},
			{CountryCode: "pl", AvgPoints: 2.6, VoteCount: 160},
			{CountryCode: "fi", AvgPoints: 2, VoteCount: 140},
			{CountryCode: "ch", AvgPoints: 1.6, VoteCount: 120},
			{CountryCode: "aa", AvgPoints: 1, VoteCount: 100},
			{CountryCode: "bb", AvgPoints: 0.9, VoteCount: 60},
			{CountryCode: "cc", AvgPoints: 0.8, VoteCount: 30},
		},
		// The country page's vote averages. Poland's received votes: Sweden
		// gives it 8.5 points per vote over four votes, Germany 2 over two.
		// Poland's own votes go to Sweden only (10 points per vote, twice).
		// 'wld' never received a point but does vote, so its page must render.
		received: map[string][]store.ESCVoteAverage{
			"pl":  {{CountryCode: "se", AvgPoints: 8.5, VoteCount: 4}, {CountryCode: "de", AvgPoints: 2, VoteCount: 2}},
			"wld": {},
		},
		given: map[string][]store.ESCVoteAverage{
			"pl":  {{CountryCode: "se", AvgPoints: 10, VoteCount: 2}},
			"wld": {{CountryCode: "se", AvgPoints: 5, VoteCount: 3}},
		},
		// Sweden's 2023 votes: a full final (with published tele/jury for two
		// voters) plus one semi-final-1 vote, in the query's order (round,
		// then points desc).
		votes: map[string][]store.ESCCountryVote{
			"2023:se": {
				{Round: "final", FromCode: "pl", FromNamePl: "Polska", Points: 12, TelePoints: 8, JuryPoints: 4},
				{Round: "final", FromCode: "fi", FromNamePl: "Finlandia", Points: 8, TelePoints: -1, JuryPoints: -1},
				{Round: "final", FromCode: "gb", FromNamePl: "Wielka Brytania", Points: 6, TelePoints: 2, JuryPoints: 4},
				{Round: "semi-final-1", FromCode: "nl", FromNamePl: "Holandia", Points: 10, TelePoints: -1, JuryPoints: -1},
			},
		},
		countries: []store.ESCCountry{
			{Code: "ch", NameEN: "Switzerland", NamePL: "Szwajcaria"},
			{Code: "de", NameEN: "Germany", NamePL: "Niemcy"},
			{Code: "es", NameEN: "Spain", NamePL: "Hiszpania"},
			{Code: "fi", NameEN: "Finland", NamePL: "Finlandia"},
			{Code: "fr", NameEN: "France", NamePL: "Francja"},
			{Code: "gb", NameEN: "United Kingdom", NamePL: "Wielka Brytania"},
			{Code: "ie", NameEN: "Ireland", NamePL: "Irlandia"},
			{Code: "it", NameEN: "Italy", NamePL: "Włochy"},
			{Code: "nl", NameEN: "Netherlands", NamePL: "Holandia"},
			{Code: "pl", NameEN: "Poland", NamePL: "Polska"},
			{Code: "se", NameEN: "Sweden", NamePL: "Szwecja"},
			{Code: "wld", NameEN: "Rest of the World", NamePL: "Reszta świata"},
		},
		years: []store.ESCContestYear{
			{Year: 2023, HostCountry: "gb", HostCity: "Liverpool", EntryCount: 4},
			{Year: 2022, HostCountry: "it", HostCity: "Turin", EntryCount: 1},
			{Year: 2021, HostCountry: "nl", HostCity: "Rotterdam", EntryCount: 1},
			{Year: 2020, HostCountry: "", HostCity: "", EntryCount: 2},
			{Year: 1969, HostCountry: "es", HostCity: "Madrid", EntryCount: 4},
			{Year: 1956, HostCountry: "ch", HostCity: "Lugano", EntryCount: 2},
		},
		entries: []store.ESCEntry{
			{Year: 2023, CountryCode: "se", NameEN: "Sweden", NamePL: "Szwecja", Performer: "Loreen",
				Song: "Tattoo", PlaceContest: intPtr(1), PlaceFinal: intPtr(1), PointsFinal: intPtr(583),
				PointsTeleFinal: intPtr(243), PointsJuryFinal: intPtr(340), RunningFinal: intPtr(9),
				SFNum: intPtr(1), PlaceSF: intPtr(2), PointsSF: intPtr(135),
				YouTubeURL: "https://youtube.com/watch?v=P00HMxdsVZI", HasYouTube: true},
			{Year: 2023, CountryCode: "fi", NameEN: "Finland", NamePL: "Finlandia", Performer: "Käärijä",
				Song: "Cha Cha Cha", PlaceContest: intPtr(2), PlaceFinal: intPtr(2), PointsFinal: intPtr(526),
				PointsTeleFinal: intPtr(376), PointsJuryFinal: intPtr(150), RunningFinal: intPtr(13),
				YouTubeURL: "https://youtube.com/watch?v=l6rS8KtAV7Y", HasYouTube: true},
			{Year: 2023, CountryCode: "pl", NameEN: "Poland", NamePL: "Polska", Performer: "Blanka",
				Song: "Solo", PlaceContest: intPtr(19), PlaceFinal: intPtr(19), PointsFinal: intPtr(93),
				PointsTeleFinal: intPtr(81), PointsJuryFinal: intPtr(12), RunningFinal: intPtr(4),
				YouTubeURL: "https://youtube.com/watch?v=9FpRMgm3jKU", HasYouTube: true},
			{Year: 2023, CountryCode: "nl", NameEN: "Netherlands", NamePL: "Holandia", Performer: "Mia Nicolai & Dion Cooper",
				Song: "Burning Daylight", SFNum: intPtr(1), PlaceSF: intPtr(13), PointsSF: intPtr(7),
				YouTubeURL: "", HasYouTube: false},
			{Year: 2022, CountryCode: "se", NameEN: "Sweden", NamePL: "Szwecja", Performer: "Cornelia Jakobs",
				Song: "Hold Me Closer", PlaceContest: intPtr(4), PlaceFinal: intPtr(4), PointsFinal: intPtr(438),
				YouTubeURL: "https://youtube.com/watch?v=5f6Z9n0C1mE", HasYouTube: true},
			// The cancelled 2020 edition: a semi-final draw but no places,
			// so it must land in the plain line-up, not in a Półfinał table.
			{Year: 2020, CountryCode: "nl", NameEN: "Netherlands", NamePL: "Holandia", Performer: "Jeangu Macrooy",
				Song: "Grow", SFNum: intPtr(1), YouTubeURL: "https://youtube.com/watch?v=4F0t9B4mQ5I", HasYouTube: true},
			// Poland's win: the country page needs one (the result is invented;
			// the real 2021 winner was Italy). It also gives the year charts a
			// populated edition between the 2020 blank and the 2023 final.
			{Year: 2021, CountryCode: "pl", NameEN: "Poland", NamePL: "Polska", Performer: "Rafał",
				Song: "The Ride", PlaceContest: intPtr(1), PlaceFinal: intPtr(1), PointsFinal: intPtr(300),
				YouTubeURL: "https://youtube.com/watch?v=example2021", HasYouTube: true},
			// The fuzzy-search fixture: "Alicja" matches strictly, and the typo
			// "alcja" in TestESCSearchFuzzyFallback reaches it through the
			// stub fallback only.
			{Year: 2020, CountryCode: "pl", NameEN: "Poland", NamePL: "Polska", Performer: "Alicja Szemplińska",
				Song: "Empires", SFNum: intPtr(1), YouTubeURL: "", HasYouTube: false},
			{Year: 1969, CountryCode: "es", NameEN: "Spain", NamePL: "Hiszpania", Performer: "Salomé",
				Song: "Vivo cantando", PlaceContest: intPtr(1), PlaceFinal: intPtr(1), PointsFinal: intPtr(18),
				RunningFinal: intPtr(1),
				YouTubeURL:   "", HasYouTube: false},
			{Year: 1969, CountryCode: "fr", NameEN: "France", NamePL: "Francja", Performer: "Frida Boccara",
				Song: "Un jour, un enfant", PlaceContest: intPtr(1), PlaceFinal: intPtr(1), PointsFinal: intPtr(18),
				RunningFinal: intPtr(2),
				YouTubeURL:   "", HasYouTube: false},
			{Year: 1969, CountryCode: "gb", NameEN: "United Kingdom", NamePL: "Wielka Brytania", Performer: "Lulu",
				Song: "Boom Bang-a-Bang", PlaceContest: intPtr(1), PlaceFinal: intPtr(1), PointsFinal: intPtr(18),
				RunningFinal: intPtr(3),
				YouTubeURL:   "", HasYouTube: false},
			{Year: 1969, CountryCode: "nl", NameEN: "Netherlands", NamePL: "Holandia", Performer: "Lenny Kuhr",
				Song: "De troubadour", PlaceContest: intPtr(1), PlaceFinal: intPtr(1), PointsFinal: intPtr(18),
				RunningFinal: intPtr(4),
				YouTubeURL:   "", HasYouTube: false},
			{Year: 1956, CountryCode: "ch", NameEN: "Switzerland", NamePL: "Szwajcaria", Performer: "Lys Assia",
				Song: "Refrain", PlaceContest: intPtr(2),
				YouTubeURL: "https://youtube.com/watch?v=IyqIPvOkiRk", HasYouTube: true},
			{Year: 1956, CountryCode: "nl", NameEN: "Netherlands", NamePL: "Holandia", Performer: "Jetty Paerl",
				Song: "De vogels van Holland", PlaceContest: intPtr(2),
				YouTubeURL: "https://youtube.com/watch?v=u45UQVGRVPA", HasYouTube: true},
		},
	}
}

// fakeHaystack is the folded text a token is matched against: the country
// names, performer and song of one entry.
func fakeHaystack(e store.ESCEntry) string {
	return store.FoldSearchToken(strings.Join([]string{e.NameEN, e.NamePL, e.Performer, e.Song}, " "))
}

// searchRows applies the fake's matching and ordering to its dataset.
func (f *escFake) searchRows(year *int, tokens []string) []store.ESCEntry {
	matched := make([]store.ESCEntry, 0, len(f.entries))
	for _, e := range f.entries {
		if year != nil && e.Year != *year {
			continue
		}
		haystack := fakeHaystack(e)
		ok := true
		for _, token := range tokens {
			if !strings.Contains(haystack, token) {
				ok = false
				break
			}
		}
		if ok {
			matched = append(matched, e)
		}
	}
	sortSearchRows(matched)
	return matched
}

// fuzzyMinTokenLen mirrors the store's trigram rule: a shorter token is noise
// for a similarity scan.
const fuzzyMinTokenLen = 4

// fuzzyRows stands in for the store's trigram fallback (the SQL
// SearchESCEntriesFuzzy query). Once the strict search came back empty and
// every token is long enough, an entry also matches a token that is one
// character away from a word of its folded text ("alcja" for "alicja"), which
// is the typo class word_similarity() is there for. The real similarity is far
// looser and threshold-driven; this stub stays deterministic so the endpoint
// test can assert exactly which fixture it finds.
func (f *escFake) fuzzyRows(year *int, tokens []string) []store.ESCEntry {
	if len(tokens) == 0 {
		return nil
	}
	for _, token := range tokens {
		if utf8.RuneCountInString(token) < fuzzyMinTokenLen {
			return nil
		}
	}
	matched := make([]store.ESCEntry, 0, len(f.entries))
	for _, e := range f.entries {
		if year != nil && e.Year != *year {
			continue
		}
		haystack := fakeHaystack(e)
		ok := true
		for _, token := range tokens {
			if !strings.Contains(haystack, token) && !oneDeletionMatch(haystack, token) {
				ok = false
				break
			}
		}
		if ok {
			matched = append(matched, e)
		}
	}
	sortSearchRows(matched)
	return matched
}

// oneDeletionMatch reports whether token is a word of haystack with one
// character missing (the "alcja"/"alicja" direction of a typo).
func oneDeletionMatch(haystack, token string) bool {
	for _, word := range strings.Fields(haystack) {
		if len(word) != len(token)+1 {
			continue
		}
		for i := range len(word) {
			if word[:i]+word[i+1:] == token {
				return true
			}
		}
	}
	return false
}

// sortSearchRows applies the query's ordering: year desc, final place, contest
// place, performer.
func sortSearchRows(matched []store.ESCEntry) {
	sort.SliceStable(matched, func(i, j int) bool {
		a, b := matched[i], matched[j]
		if a.Year != b.Year {
			return a.Year > b.Year
		}
		if pa, pb := a.PlaceFinal, b.PlaceFinal; pa != nil || pb != nil {
			if pa == nil {
				return false
			}
			if pb == nil {
				return true
			}
			if *pa != *pb {
				return *pa < *pb
			}
		}
		if pa, pb := a.PlaceContest, b.PlaceContest; pa != nil && pb != nil && *pa != *pb {
			return *pa < *pb
		}
		return a.Performer < b.Performer
	})
}

func (f *escFake) ESCSearch(_ context.Context, year *int, tokens []string, limit int) ([]store.ESCEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastYear, f.lastTokens, f.lastLimit = year, tokens, limit
	if f.err != nil {
		return nil, f.err
	}
	rows := f.searchRows(year, tokens)
	// Same shape as the real store: strict first, the trigram pass only when
	// nothing matched (and the tokens are long enough to mean something).
	if len(rows) == 0 {
		if fuzzy := f.fuzzyRows(year, tokens); len(fuzzy) > 0 {
			f.fuzzyHits++
			rows = fuzzy
		}
	}
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, nil
}

// ListESCEntriesWithoutYouTube mirrors the store's to-do query: the entries
// whose link is NULL, empty or blank, ordered by year desc, Polish country name
// and performer.
func (f *escFake) ListESCEntriesWithoutYouTube(_ context.Context) ([]store.ESCEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	rows := make([]store.ESCEntry, 0, len(f.entries))
	for _, e := range f.entries {
		if strings.TrimSpace(e.YouTubeURL) == "" {
			rows = append(rows, e)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Year != rows[j].Year {
			return rows[i].Year > rows[j].Year
		}
		if rows[i].NamePL != rows[j].NamePL {
			return rows[i].NamePL < rows[j].NamePL
		}
		return rows[i].Performer < rows[j].Performer
	})
	return rows, nil
}

// UpdateESCEntry mirrors the store's one write, including both failure modes of
// the real UPDATE: no row matching the identity (ErrNotFound) and a rename that
// would collide with another entry's unique identity key (ErrESCDuplicate).
func (f *escFake) UpdateESCEntry(_ context.Context, upd store.ESCEntryUpdate) (store.ESCEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return store.ESCEntry{}, f.err
	}
	index := -1
	for i, e := range f.entries {
		if e.Year == upd.Year && e.CountryCode == upd.CountryCode &&
			e.Performer == upd.OldPerformer && e.Song == upd.OldSong {
			index = i
			break
		}
	}
	if index < 0 {
		return store.ESCEntry{}, store.ErrNotFound
	}
	for i, e := range f.entries {
		if i != index && e.Year == upd.Year && e.CountryCode == upd.CountryCode &&
			e.Performer == upd.Performer && e.Song == upd.Song {
			return store.ESCEntry{}, store.ErrESCDuplicate
		}
	}
	entry := &f.entries[index]
	entry.Performer, entry.Song = upd.Performer, upd.Song
	entry.YouTubeURL = strings.TrimSpace(upd.YouTubeURL)
	entry.HasYouTube = entry.YouTubeURL != ""
	return *entry, nil
}

func (f *escFake) ESCContestYears(_ context.Context) ([]store.ESCContestYear, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return append([]store.ESCContestYear(nil), f.years...), nil
}

func (f *escFake) ESCYear(_ context.Context, year int) ([]store.ESCEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return f.searchRows(&year, nil), nil
}

func (f *escFake) ESCCountries(_ context.Context) ([]store.ESCCountry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return append([]store.ESCCountry(nil), f.countries...), nil
}

func (f *escFake) ESCCountryAverages(_ context.Context, year, window int) ([]store.ESCCountryAverage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.avgYear, f.avgWindow = year, window
	return append([]store.ESCCountryAverage(nil), f.averages...), nil
}

func (f *escFake) ESCCountryVotes(_ context.Context, year int, countryCode string) ([]store.ESCCountryVote, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.voteYear, f.voteCountry = year, countryCode
	return append([]store.ESCCountryVote(nil), f.votes[strconv.Itoa(year)+":"+countryCode]...), nil
}

// ESCCountryEntries mirrors the real query: one country's entries, oldest
// edition first.
func (f *escFake) ESCCountryEntries(_ context.Context, countryCode string) ([]store.ESCEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.countryEntries = countryCode
	out := make([]store.ESCEntry, 0, len(f.entries))
	for _, e := range f.entries {
		if e.CountryCode == countryCode {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Year < out[j].Year })
	return out, nil
}

func (f *escFake) ESCCountryReceived(_ context.Context, countryCode string) ([]store.ESCVoteAverage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.countryReceived = countryCode
	return append([]store.ESCVoteAverage(nil), f.received[countryCode]...), nil
}

func (f *escFake) ESCCountryGiven(_ context.Context, countryCode string) ([]store.ESCVoteAverage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.countryGiven = countryCode
	return append([]store.ESCVoteAverage(nil), f.given[countryCode]...), nil
}

// ESCWinnerCountries returns the fake's win table as stored: the query already
// ordered it (wins desc, code asc) and the page trusts that order.
func (f *escFake) ESCWinnerCountries(_ context.Context) ([]store.ESCWinner, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return append([]store.ESCWinner(nil), f.winners...), nil
}

// ESCVoterFavourites returns every country that ever received a vote, best
// average first — the dashboard's 30-vote threshold is its own business.
func (f *escFake) ESCVoterFavourites(_ context.Context) ([]store.ESCVoteAverage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return append([]store.ESCVoteAverage(nil), f.favourites...), nil
}

// ESCJuryFavourites returns the jury half, best average first. The real query
// drops the rows without a jury score, which is why the fake's counts are
// already the published-jury-score counts.
func (f *escFake) ESCJuryFavourites(_ context.Context) ([]store.ESCVoteAverage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	return append([]store.ESCVoteAverage(f.juryFavourites[:0:0]), f.juryFavourites...), nil
}

// --- search endpoint ---------------------------------------------------------

func TestESCSearchPoland2023(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()
	status, body, hdr := get(t, ts, "/api/esc/search?q=Polska%202023")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if ct := hdr.Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type = %q", ct)
	}
	var hits []escSearchEntry
	if err := json.Unmarshal([]byte(body), &hits); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if len(hits) != 1 {
		t.Fatalf("hits = %+v", hits)
	}
	got := hits[0]
	if got.Year != 2023 || got.CountryCode != "pl" || got.Country != "Polska" || got.CountryEN != "Poland" {
		t.Errorf("entry identity = %+v", got)
	}
	if got.Performer != "Blanka" || got.Song != "Solo" {
		t.Errorf("performer/song = %q/%q", got.Performer, got.Song)
	}
	if got.PlaceFinal == nil || *got.PlaceFinal != 19 {
		t.Errorf("place_final = %v", got.PlaceFinal)
	}
	if got.PointsFinal == nil || *got.PointsFinal != 93 {
		t.Errorf("points_final = %v", got.PointsFinal)
	}
	if got.PointsTeleFinal == nil || *got.PointsTeleFinal != 81 {
		t.Errorf("points_tele_final = %v", got.PointsTeleFinal)
	}
	if got.PointsJuryFinal == nil || *got.PointsJuryFinal != 12 {
		t.Errorf("points_jury_final = %v", got.PointsJuryFinal)
	}
	if got.SFNum != nil || got.PlaceSF != nil || got.PointsSF != nil {
		t.Errorf("semi-finals should be null: %+v", got)
	}
	if !got.HasYouTube || !strings.HasPrefix(got.YouTubeURL, "https://youtube.com/watch?v=") {
		t.Errorf("youtube = %q / %v", got.YouTubeURL, got.HasYouTube)
	}
	// Absent ints must encode as JSON null, not 0.
	if !strings.Contains(body, `"sf_num":null`) || !strings.Contains(body, `"place_sf":null`) {
		t.Errorf("null fields not encoded as null: %s", body)
	}
}

func TestESCSearchPerformerTokenAndNulls(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	// Folded performer token ("kaarrija" for "Käärijä") matches the entry.
	status, body, _ := get(t, ts, "/api/esc/search?q=K%C3%A4%C3%A4rij%C3%A4")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if !strings.Contains(body, "Cha Cha Cha") {
		t.Fatalf("performer search body = %s", body)
	}

	// 1956: a contest place but no final place, no points — all null.
	status, body, _ = get(t, ts, "/api/esc/search?q=Lys%20Assia")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	for _, want := range []string{`"year":1956`, `"place_final":null`, `"points_final":null`,
		`"place_contest":2`, `"country":"Szwajcaria"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body %s missing %s", body, want)
		}
	}

	// Year-only query: every entry of that edition, no text filter needed.
	status, body, _ = get(t, ts, "/api/esc/search?q=2020")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if !strings.Contains(body, "Grow") || !strings.Contains(body, `"place_final":null`) {
		t.Errorf("year-only body = %s", body)
	}
}

// The search falls back to the trigram pass only when the strict substring
// match found nothing: q=alcja reaches the "Alicja Szemplińska" fixture through
// the fallback, q=Alicja finds it strictly without the fallback ever running,
// and a token too short for trigrams stays empty.
func TestESCSearchFuzzyFallback(t *testing.T) {
	fake := newESCFake()
	ts, _ := newTestServer(Config{ESCStore: fake})
	defer ts.Close()

	status, body, _ := get(t, ts, "/api/esc/search?q=alcja")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	var hits []escSearchEntry
	if err := json.Unmarshal([]byte(body), &hits); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if len(hits) != 1 {
		t.Fatalf("typo search hits = %+v, want the one fuzzy fixture", hits)
	}
	got := hits[0]
	if got.Year != 2020 || got.CountryCode != "pl" || got.Performer != "Alicja Szemplińska" || got.Song != "Empires" {
		t.Errorf("fuzzy hit = %+v", got)
	}
	fake.mu.Lock()
	if fake.fuzzyHits != 1 {
		t.Errorf("fuzzy pass ran %d times for q=alcja, want 1", fake.fuzzyHits)
	}
	fake.mu.Unlock()

	// A strict hit never reaches the fallback.
	status, body, _ = get(t, ts, "/api/esc/search?q=Alicja")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if !strings.Contains(body, "Empires") || !strings.Contains(body, `"year":2020`) {
		t.Errorf("strict search body = %s", body)
	}
	fake.mu.Lock()
	if fake.fuzzyHits != 1 {
		t.Errorf("fuzzy pass ran %d times, want it to stay at 1 (strict hit first)", fake.fuzzyHits)
	}
	fake.mu.Unlock()

	// Three characters are noise for trigrams: the empty result is final.
	status, body, _ = get(t, ts, "/api/esc/search?q=acz")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if strings.TrimSpace(body) != "[]" {
		t.Errorf("short-token body = %s, want []", body)
	}
	fake.mu.Lock()
	if fake.fuzzyHits != 1 {
		t.Errorf("fuzzy pass ran %d times for a 3-char token, want it to stay at 1", fake.fuzzyHits)
	}
	fake.mu.Unlock()
}

func TestESCSearchRequiresQuery(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	for _, url := range []string{"/api/esc/search", "/api/esc/search?q=", "/api/esc/search?q=%20%20"} {
		status, body, _ := get(t, ts, url)
		if status != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, body = %s", url, status, body)
		}
		if !strings.Contains(body, `"error":"missing query"`) {
			t.Errorf("%s: body = %s", url, body)
		}
	}
}

func TestESCSearchLimitClamp(t *testing.T) {
	fake := newESCFake()
	ts, _ := newTestServer(Config{ESCStore: fake})
	defer ts.Close()

	if status, body, _ := get(t, ts, "/api/esc/search?q=2023&limit=999"); status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	fake.mu.Lock()
	if fake.lastLimit != escSearchMaxLimit {
		t.Errorf("limit 999 sent as %d, want %d", fake.lastLimit, escSearchMaxLimit)
	}
	fake.mu.Unlock()

	if status, _, _ := get(t, ts, "/api/esc/search?q=2023"); status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	fake.mu.Lock()
	if fake.lastLimit != escSearchDefaultLimit {
		t.Errorf("default limit = %d, want %d", fake.lastLimit, escSearchDefaultLimit)
	}
	fake.mu.Unlock()

	if status, _, _ := get(t, ts, "/api/esc/search?q=2023&limit=0"); status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	fake.mu.Lock()
	if fake.lastLimit != 1 {
		t.Errorf("limit 0 = %d, want 1", fake.lastLimit)
	}
	fake.mu.Unlock()

	if status, _, _ := get(t, ts, "/api/esc/search?q=2023&limit=abc"); status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	fake.mu.Lock()
	if fake.lastLimit != escSearchDefaultLimit {
		t.Errorf("limit abc = %d, want %d", fake.lastLimit, escSearchDefaultLimit)
	}
	fake.mu.Unlock()
}

func TestESCSearchYearFilterTokens(t *testing.T) {
	fake := newESCFake()
	ts, _ := newTestServer(Config{ESCStore: fake})
	defer ts.Close()

	if status, body, _ := get(t, ts, "/api/esc/search?q=Sweden%202015%20Heroes"); status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.lastYear == nil || *fake.lastYear != 2015 {
		t.Fatalf("year filter = %v", fake.lastYear)
	}
	want := []string{"sweden", "heroes"}
	if len(fake.lastTokens) != len(want) || fake.lastTokens[0] != want[0] || fake.lastTokens[1] != want[1] {
		t.Errorf("tokens = %v, want %v", fake.lastTokens, want)
	}
}

func TestESCSearchNilStore(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	status, body, _ := get(t, ts, "/api/esc/search?q=polska")
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if !strings.Contains(body, `"error":"esc data unavailable"`) {
		t.Errorf("body = %s", body)
	}

	// The browse pages degrade to a notice instead of failing.
	status, body, _ = get(t, ts, "/esc")
	if status != http.StatusOK || !strings.Contains(body, "Dane Eurowizji niedostępne") {
		t.Fatalf("index status = %d, body = %s", status, body)
	}
}

func TestESCSearchStoreError(t *testing.T) {
	fake := newESCFake()
	fake.err = errors.New("boom")
	ts, _ := newTestServer(Config{ESCStore: fake})
	defer ts.Close()

	status, body, _ := get(t, ts, "/api/esc/search?q=polska")
	if status != http.StatusInternalServerError {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if !strings.Contains(body, `"error"`) {
		t.Errorf("body = %s", body)
	}
}

func TestESCSearchCORS(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake(), AllowedOrigins: []string{"https://example.com"}})
	defer ts.Close()

	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/esc/search?q=polska", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "https://example.com")
	status, body, hdr := doRequest(t, ts, req)
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if got := hdr.Get("Access-Control-Allow-Origin"); got != "https://example.com" {
		t.Errorf("allow origin = %q", got)
	}
}

// --- votes endpoint ----------------------------------------------------------

// escVotesBody mirrors GET /api/esc/votes for decoding in the tests.
type escVotesBody struct {
	Year      int    `json:"year"`
	Country   string `json:"country"`
	CountryPL string `json:"country_pl"`
	Rounds    map[string][]struct {
		From   string `json:"from"`
		Name   string `json:"name"`
		Points int    `json:"points"`
		Tele   *int   `json:"tele"`
		Jury   *int   `json:"jury"`
	} `json:"rounds"`
}

func TestESCVotesEndpoint(t *testing.T) {
	fake := newESCFake()
	ts, _ := newTestServer(Config{ESCStore: fake})
	defer ts.Close()

	status, body, hdr := get(t, ts, "/api/esc/votes?year=2023&country=se")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if ct := hdr.Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type = %q", ct)
	}
	var got escVotesBody
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	if got.Year != 2023 || got.Country != "se" || got.CountryPL != "Szwecja" {
		t.Errorf("identity = %+v", got)
	}
	final := got.Rounds["final"]
	if len(final) != 3 {
		t.Fatalf("final votes = %+v", final)
	}
	// Query order: points desc.
	if final[0].From != "pl" || final[0].Name != "Polska" || final[0].Points != 12 {
		t.Errorf("first final vote = %+v", final[0])
	}
	if final[0].Tele == nil || *final[0].Tele != 8 || final[0].Jury == nil || *final[0].Jury != 4 {
		t.Errorf("Poland's split = %v/%v", final[0].Tele, final[0].Jury)
	}
	if final[1].From != "fi" || final[1].Points != 8 {
		t.Errorf("second final vote = %+v", final[1])
	}
	// Finland's split is unpublished: -1 in the store, null in JSON.
	if final[1].Tele != nil || final[1].Jury != nil {
		t.Errorf("unpublished split = %v/%v, want null/null", final[1].Tele, final[1].Jury)
	}
	if final[2].From != "gb" || final[2].Points != 6 || final[2].Jury == nil || *final[2].Jury != 4 {
		t.Errorf("third final vote = %+v", final[2])
	}
	semi := got.Rounds["semi-final-1"]
	if len(semi) != 1 || semi[0].From != "nl" || semi[0].Points != 10 {
		t.Errorf("semi-final-1 votes = %+v", semi)
	}
	if !strings.Contains(body, `"tele":null`) {
		t.Errorf("unpublished split not encoded as null: %s", body)
	}
	fake.mu.Lock()
	if fake.voteYear != 2023 || fake.voteCountry != "se" {
		t.Errorf("store asked for %d/%q", fake.voteYear, fake.voteCountry)
	}
	fake.mu.Unlock()
}

func TestESCVotesValidation(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	cases := []struct{ url, want string }{
		{"/api/esc/votes", "missing year"},
		{"/api/esc/votes?year=&country=se", "missing year"},
		{"/api/esc/votes?year=23&country=se", "invalid year"},
		{"/api/esc/votes?year=abcd&country=se", "invalid year"},
		{"/api/esc/votes?year=1900&country=se", "invalid year"},
		{"/api/esc/votes?year=2031&country=se", "invalid year"},
		{"/api/esc/votes?year=2023", "missing country"},
		{"/api/esc/votes?year=2023&country=", "missing country"},
		{"/api/esc/votes?year=2023&country=SE", "invalid country"},
		{"/api/esc/votes?year=2023&country=s", "invalid country"},
		{"/api/esc/votes?year=2023&country=swe", "invalid country"},
		{"/api/esc/votes?year=2023&country=s1", "invalid country"},
	}
	for _, c := range cases {
		status, body, _ := get(t, ts, c.url)
		if status != http.StatusBadRequest {
			t.Errorf("%s: status = %d, body = %s", c.url, status, body)
			continue
		}
		if !strings.Contains(body, `"error":"`+c.want+`"`) {
			t.Errorf("%s: body = %s, want error %q", c.url, body, c.want)
		}
	}
}

func TestESCVotesEmptyRounds(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	// Poland received no vote in the fixture: still a 200, with no rounds.
	status, body, _ := get(t, ts, "/api/esc/votes?year=2023&country=pl")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	for _, want := range []string{`"country":"pl"`, `"rounds":{}`, `"country_pl":"Polska"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body %s missing %s", body, want)
		}
	}
}

func TestESCVotesNilStore(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	status, body, _ := get(t, ts, "/api/esc/votes?year=2023&country=se")
	if status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if !strings.Contains(body, `"error":"esc data unavailable"`) {
		t.Errorf("body = %s", body)
	}
}

func TestESCVotesStoreError(t *testing.T) {
	fake := newESCFake()
	fake.err = errors.New("boom")
	ts, _ := newTestServer(Config{ESCStore: fake})
	defer ts.Close()

	status, body, _ := get(t, ts, "/api/esc/votes?year=2023&country=se")
	if status != http.StatusInternalServerError {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if !strings.Contains(body, `"error"`) {
		t.Errorf("body = %s", body)
	}
}

// --- query folding -----------------------------------------------------------

func TestFoldSearchToken(t *testing.T) {
	cases := map[string]string{
		"Käärijä":            "kaarija",
		"żeljko":             "zeljko",
		"Željko Joksimović":  "zeljko joksimovic",
		"Polska 2023":        "polska 2023",
		"ŁOTWA":              "lotwa",
		"Blanka":             "blanka",
		"Ｗhat":               "ｗhat",
		"Œuvre":              "oeuvre",
		"Straße":             "strasse",
		"東京":                 "東京",
		"Już nie ma":         "juz nie ma",
		"Duncan Laurence":    "duncan laurence",
		"  Måns Zelmerlöw  ": "  mans zelmerlow  ",
	}
	for in, want := range cases {
		if got := store.FoldSearchToken(in); got != want {
			t.Errorf("FoldSearchToken(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseESCSearchQuery(t *testing.T) {
	cases := []struct {
		query      string
		wantYear   *int
		wantTokens []string
	}{
		{"Polska 2023", intPtr(2023), []string{"polska"}},
		{"blanka", nil, []string{"blanka"}},
		{"Käärijä", nil, []string{"kaarija"}},
		{"żeljko", nil, []string{"zeljko"}},
		{"Sweden 2015 Heroes", intPtr(2015), []string{"sweden", "heroes"}},
		// Out-of-range and non-4-digit numbers stay text tokens; the first
		// year-like token wins and the rest are dropped.
		{"2031 2023 polska", intPtr(2023), []string{"2031", "polska"}},
		{"2023 rock 2015", intPtr(2023), []string{"rock"}},
		{"   ", nil, []string{}},
	}
	for _, c := range cases {
		year, tokens := parseESCSearchQuery(c.query)
		if c.wantYear == nil {
			if year != nil {
				t.Errorf("%q: year = %d, want nil", c.query, *year)
			}
		} else if year == nil || *year != *c.wantYear {
			t.Errorf("%q: year = %v, want %d", c.query, year, *c.wantYear)
		}
		if len(tokens) != len(c.wantTokens) {
			t.Errorf("%q: tokens = %v, want %v", c.query, tokens, c.wantTokens)
			continue
		}
		for i := range tokens {
			if tokens[i] != c.wantTokens[i] {
				t.Errorf("%q: tokens = %v, want %v", c.query, tokens, c.wantTokens)
				break
			}
		}
	}
}

func TestESCSongCountLabel(t *testing.T) {
	cases := map[int]string{
		0:  "0 utworów",
		1:  "1 utwór",
		2:  "2 utwory",
		4:  "4 utwory",
		5:  "5 utworów",
		12: "12 utworów",
		13: "13 utworów",
		22: "22 utwory",
		37: "37 utworów",
	}
	for n, want := range cases {
		if got := escSongCountLabel(n); got != want {
			t.Errorf("escSongCountLabel(%d) = %q, want %q", n, got, want)
		}
	}
}

// --- browse pages ------------------------------------------------------------

func TestESCIndexPage(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	status, body, hdr := get(t, ts, "/esc")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if ct := hdr.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content type = %q", ct)
	}
	for _, want := range []string{
		"Eurowizja",
		`href="/esc/2023"`, `href="/esc/1956"`,
		"Liverpool, Wielka Brytania", // host city + Polish country name
		"Lugano, Szwajcaria",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	if !strings.Contains(body, "4 utwory") {
		t.Errorf("entry count label missing: %s", body)
	}
	if !strings.Contains(body, `href="/create"`) {
		t.Error("index has no link to /create")
	}
	// Newest first: 2023 before 1956.
	if strings.Index(body, `href="/esc/2023"`) > strings.Index(body, `href="/esc/1956"`) {
		t.Error("editions are not newest first")
	}
}

func TestESCYearPage(t *testing.T) {
	fake := newESCFake()
	ts, _ := newTestServer(Config{ESCStore: fake})
	defer ts.Close()

	status, body, _ := get(t, ts, "/esc/2023")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	for _, want := range []string{
		"Eurowizja 2023", "Liverpool, Wielka Brytania",
		"Finał",
		"Teległosy", "Głosy jury",
		"Tattoo", "Loreen", "583", "243", "340",
		"Solo", "Blanka", "93", "81", "12",
		"Burning Daylight", "Półfinał 1", "13", // semi-finalist, rów without final place
		"135", // Loreen's semi-final points, next to her final row data
		`href="https://youtube.com/watch?v=P00HMxdsVZI"`, "YouTube",
		`href="/esc"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q", want)
		}
	}
	// Qualifiers appear in BOTH tables and (on phones, via the esc-cards
	// lists) both card lists: final table + final cards + Półfinał 1 table
	// + its cards (135 = Loreen's semi-final points total), plus the
	// vote-split select's pick label.
	if got := strings.Count(body, "Tattoo"); got != 5 {
		t.Errorf("Loreen should be in the final and semi tables and cards, got %d mentions of \"Tattoo\"", got)
	}
	// The semi table is ordered by its own places: Loreen (2nd in SF1)
	// before Mia Nicolai & Dion Cooper (13th in SF1).
	semiAt := strings.Index(body, "<h3>Półfinał 1</h3>")
	if semiAt < 0 {
		t.Fatalf("no Półfinał 1 section")
	}
	lorenSF := strings.Index(body[semiAt:], "Loreen")
	nlSF := strings.Index(body[semiAt:], "Burning Daylight")
	if lorenSF < 0 || nlSF < 0 || lorenSF > nlSF {
		t.Errorf("semi-final table not ordered by semi place (Loreen at %d, Burning Daylight at %d)", lorenSF, nlSF)
	}
	// The edition pager: 2023 is the fake's newest edition, so it links to
	// the previous (2022) but not to a non-existent next one.
	if !strings.Contains(body, `href="/esc/2022"`) {
		t.Error("year page missing a link to the previous edition")
	}
	if strings.Contains(body, "/esc/2024") {
		t.Error("year page must not link to a non-existent next edition")
	}
	// The chart block: one merged points chart (with the averages of the last
	// 10 editions) whose datasets — because the fake's 2023 final has
	// televote/jury points — are the stacked televote and jury halves plus the
	// average markers, then the diff, running-order and jury×televote scatter
	// charts.
	for _, want := range []string{
		`id="esc-chart-points"`,
		`aria-label="Punkty finalistów (teległosy i jury) na tle średniej z ostatnich 15 lat"`,
		`id="esc-chart-diff"`, `id="esc-chart-running"`, `id="esc-chart-scatter"`,
		`"points":[583,526,93]`, `"averages":[214,150,60]`, `"running":[9,13,4]`,
		`label: "Teległosy"`, `label: "Głosy jury"`, `stack: "bars"`, `stack: "marker"`,
		"Teległosy − jury", "Punkty wg kolejności występów",
		`label: "Średnia z ostatnich 15 lat"`,
		"na tle średniej z ich ostatnich 15 lat",
		"teległosy i jury jako składowe wyniku",
		`<select id="esc-chart-avg">`,
		`<option value="15" selected>`,
		"chart.umd.js",
		// The total of each bar is written past its end by an inline plugin,
		// registered on the points chart only.
		"escTotalLabels", "afterDatasetsDraw", "plugins: [escTotalLabels]",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("charts missing %q", want)
		}
	}
	// The televote/jury halves are no longer a chart of their own: they are
	// stacked into the points chart, so its canvas is the only place for them.
	if strings.Contains(body, `id="esc-chart-split"`) {
		t.Error("2023 page still has a separate split chart canvas")
	}
	if strings.Contains(body, "Średnia historyczna") || strings.Contains(body, "historycznej średniej") {
		t.Error("charts still label the baseline as the historical average")
	}
	// The averages are the ones of the last 15 editions, not all-time: the
	// page must ask for them with the edition's own year and that window.
	if fake.avgYear != 2023 || fake.avgWindow != 15 {
		t.Errorf("averages asked for year %d window %d, want 2023/15", fake.avgYear, fake.avgWindow)
	}
	// 1969 has no televote/jury split: the merged points chart falls back to the
	// single total bar, and only the running-order chart joins it.
	_, body69, _ := get(t, ts, "/esc/1969")
	for _, want := range []string{`id="esc-chart-points"`, `id="esc-chart-running"`, `"running":[`,
		`label: "Punkty w finale"`} {
		if !strings.Contains(body69, want) {
			t.Errorf("1969 page missing %q", want)
		}
	}
	// The script is shared, so the chart data is what tells the two cases
	// apart: without the televote/jury points the merged chart has no halves
	// to stack.
	for _, unwanted := range []string{`id="esc-chart-split"`, `id="esc-chart-diff"`, `id="esc-chart-scatter"`,
		`"tele":[`, `"jury":[`} {
		if strings.Contains(body69, unwanted) {
			t.Errorf("1969 page must not show %q", unwanted)
		}
	}
	// The final table is ordered by place: Loreen (1) before Blanka (19).
	if strings.Index(body, "Loreen") > strings.Index(body, "Blanka") {
		t.Error("final table is not ordered by place")
	}
}

// Every browse page carries the shared header linking back to the SPA at /,
// and it sits above the page heading.
func TestESCPagesLinkHome(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	for _, url := range []string{"/esc", "/esc/2023"} {
		status, body, _ := get(t, ts, url)
		if status != http.StatusOK {
			t.Fatalf("%s: status = %d, body = %s", url, status, body)
		}
		homeAt := strings.Index(body, `href="/"`)
		if homeAt < 0 {
			t.Fatalf("%s: no link back to the main page", url)
		}
		if !strings.Contains(body, "← Easy Voting") {
			t.Errorf("%s: home link has no label", url)
		}
		if !strings.Contains(body, `<header class="site-header">`) {
			t.Errorf("%s: no site header", url)
		}
		// The header link must come before the page's <h1> heading, in a
		// position of its own (not inside the document <head>).
		h1At := strings.Index(body, "<h1>")
		if h1At < 0 || homeAt > h1At {
			t.Errorf("%s: home link at %d is not before the <h1> at %d", url, homeAt, h1At)
		}
		bodyAt := strings.Index(body, "<body>")
		if bodyAt < 0 || homeAt < bodyAt {
			t.Errorf("%s: home link at %d is not inside the page body (%d)", url, homeAt, bodyAt)
		}
	}
}

// The points chart's baseline is adjustable: ?avg= picks how many editions the
// country averages cover, and the control and the dataset label follow it.
func TestESCYearPageAvgWindow(t *testing.T) {
	fake := newESCFake()
	ts, _ := newTestServer(Config{ESCStore: fake})
	defer ts.Close()

	status, body, _ := get(t, ts, "/esc/2023?avg=4")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	for _, want := range []string{
		`label: "Średnia z ostatnich 4 lat"`,
		"na tle średniej z ich ostatnich 4 lat",
		`<option value="4" selected>`,
		`"averages":[214,150,60]`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("4-edition window missing %q", want)
		}
	}
	if fake.avgYear != 2023 || fake.avgWindow != 4 {
		t.Errorf("averages asked for year %d window %d, want 2023/4", fake.avgYear, fake.avgWindow)
	}
	// Out-of-range windows clamp instead of failing the page.
	_, body, _ = get(t, ts, "/esc/2023?avg=99")
	if !strings.Contains(body, `label: "Średnia z ostatnich 20 lat"`) || fake.avgWindow != 20 {
		t.Errorf("avg=99 not clamped to 20 (window %d)", fake.avgWindow)
	}
	_, body, _ = get(t, ts, "/esc/2023?avg=0")
	if !strings.Contains(body, `label: "Średnia z ostatnich 2 lat"`) || fake.avgWindow != 2 {
		t.Errorf("avg=0 not clamped to 2 (window %d)", fake.avgWindow)
	}
}

// The vote-split section offers the edition's countries, its rounds and the
// vote group, and feeds a pie of the points one country received.
func TestESCYearPageVotesSection(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	status, body, _ := get(t, ts, "/esc/2023")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	for _, want := range []string{
		"<h3>Rozkład głosów</h3>",
		"Wymaga JavaScriptu",
		`id="esc-votes-country"`, `id="esc-votes-round"`, `id="esc-votes-group"`,
		`id="esc-chart-votes"`, `id="esc-votes-empty"`,
		`"/api/esc/votes?year="`,
		`"year":2023`,
		// Picks carry the winner first (store order), then the finalists and
		// the semi-finalists that never reached the final table.
		`"picks":[{"code":"se","label":"Szwecja — Loreen – Tattoo"},` +
			`{"code":"fi","label":"Finlandia — Käärijä – Cha Cha Cha"},` +
			`{"code":"pl","label":"Polska — Blanka – Solo"},` +
			// html/template escapes the ampersand of the label as \u0026.
			`{"code":"nl","label":"Holandia — Mia Nicolai \u0026 Dion Cooper – Burning Daylight"}]`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("votes section missing %q", want)
		}
	}
	// The section sits between the charts and the script that drives them:
	// the inline script runs at parse time, so it needs the markup first.
	chartsAt := strings.Index(body, "<h3>Wykresy</h3>")
	votesAt := strings.Index(body, "<h3>Rozkład głosów</h3>")
	scriptAt := strings.Index(body, `src="/js/vendor/chart.umd.js"`)
	if chartsAt < 0 || votesAt < 0 || scriptAt < 0 || chartsAt > votesAt || votesAt > scriptAt {
		t.Errorf("section order: charts %d, votes %d, script %d", chartsAt, votesAt, scriptAt)
	}
	// An edition without results has no picks and so no vote section.
	_, body56, _ := get(t, ts, "/esc/1956")
	if strings.Contains(body56, "<h3>Rozkład głosów</h3>") {
		t.Error("1956 has no votes but shows the vote section")
	}
}

func TestParseESCAvgWindow(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{"", 15}, {"abc", 15}, {" 7 ", 7}, {"2", 2}, {"10", 10}, {"20", 20},
		{"1", 2}, {"0", 2}, {"-3", 2}, {"21", 20}, {"999", 20},
	} {
		if got := parseESCAvgWindow(tc.raw); got != tc.want {
			t.Errorf("parseESCAvgWindow(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}
	if choices := escAvgWindowChoices(); len(choices) != 19 || choices[0] != 2 || choices[len(choices)-1] != 20 {
		t.Errorf("choices = %v, want 2..20", choices)
	}
}

func TestESCYearChartsRunningDegrades(t *testing.T) {
	entries := []store.ESCEntry{
		{Year: 2020, CountryCode: "nl", NamePL: "Holandia", Performer: "Jeangu Macrooy",
			Song: "Grow", PlaceFinal: intPtr(1), PointsFinal: intPtr(100)},
	}
	charts := escYearCharts(entries, nil)
	if charts.JSON == "" || charts.Height == 0 {
		t.Fatalf("charts = %+v", charts)
	}
	// No running slots and no tele/jury points: neither chart is offered.
	if charts.Running || charts.Split {
		t.Errorf("charts = %+v, want no running and no split chart", charts)
	}
	if strings.Contains(string(charts.JSON), `"running"`) || strings.Contains(string(charts.JSON), `"tele"`) {
		t.Errorf("chart JSON should omit the absent datasets: %s", charts.JSON)
	}

	// One known slot is enough for the chart, and unknown slots stay null.
	entries[0].RunningFinal = intPtr(6)
	entries = append(entries, store.ESCEntry{Year: 2020, CountryCode: "es", NamePL: "Hiszpania",
		PlaceFinal: intPtr(2), PointsFinal: intPtr(80)})
	charts = escYearCharts(entries, nil)
	if !charts.Running {
		t.Fatalf("charts = %+v, want a running chart", charts)
	}
	if !strings.Contains(string(charts.JSON), `"running":[6,null]`) {
		t.Errorf("chart JSON running = %s", charts.JSON)
	}
}

// 1956 shares second place across entries that carry no points at all: they
// have nothing to plot and must neither panic nor appear in the datasets.
func TestESCYearChartsSkipsEntriesWithoutPoints(t *testing.T) {
	entries := []store.ESCEntry{
		{Year: 1956, CountryCode: "ch", NamePL: "Szwajcaria", PlaceFinal: intPtr(2),
			RunningFinal: intPtr(2)},
		{Year: 1956, CountryCode: "nl", NamePL: "Holandia", PlaceFinal: intPtr(2),
			RunningFinal: intPtr(1)},
	}
	charts := escYearCharts(entries, nil)
	if charts.JSON != "" || charts.Height != 0 || charts.Running {
		t.Fatalf("charts = %+v, want nothing to draw", charts)
	}
}

func TestESCYearPageSharedFirstPlaces(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	status, body, _ := get(t, ts, "/esc/1969")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	// A middle edition links to both neighbours.
	for _, want := range []string{`href="/esc/2020"`, `href="/esc/1956"`} {
		if !strings.Contains(body, want) {
			t.Errorf("pager missing %q", want)
		}
	}
	// Table row, phone card and the vote-split pick label.
	if got := strings.Count(body, "Boom Bang-a-Bang"); got != 3 {
		t.Fatalf("1969 page should contain the four winners in table and cards, got %d mentions of one", got)
	}
	// The merged points chart and the running-order chart still draw, but the
	// split/diff/scatter charts need televote/jury points this edition lacks.
	for _, want := range []string{`id="esc-chart-points"`, `id="esc-chart-running"`} {
		if !strings.Contains(body, want) {
			t.Errorf("1969 page missing %q", want)
		}
	}
	for _, unwanted := range []string{`id="esc-chart-split"`, `id="esc-chart-diff"`, `id="esc-chart-scatter"`} {
		if strings.Contains(body, unwanted) {
			t.Errorf("1969 page must not show %q", unwanted)
		}
	}
	if got := strings.Count(body, `<tr class="top3">`); got != 4 {
		t.Errorf("winner rows = %d, want 4", got)
	}
	if got := strings.Count(body, `class="ecard top"`); got != 4 {
		t.Errorf("winner cards = %d, want 4", got)
	}
}

func TestESCYearPageWithoutResults(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	for _, year := range []string{"/esc/1956", "/esc/2020"} {
		status, body, _ := get(t, ts, year)
		if status != http.StatusOK {
			t.Fatalf("%s: status = %d, body = %s", year, status, body)
		}
		if !strings.Contains(body, "Utwory") {
			t.Errorf("%s: no plain line-up section", year)
		}
		if strings.Contains(body, "<h3>Finał</h3>") {
			t.Errorf("%s: unexpected final table", year)
		}
		// A semi-final draw without places is not a semi-final result table.
		if strings.Contains(body, "<h3>Półfinał") {
			t.Errorf("%s: unexpected semi-final table", year)
		}
		// No finalists, so no chart datasets and no "Wykresy" section at all.
		if strings.Contains(body, "<h3>Wykresy</h3>") {
			t.Errorf("%s: unexpected charts section", year)
		}
		for _, unwanted := range []string{`id="esc-chart-points"`, `id="esc-chart-running"`} {
			if strings.Contains(body, unwanted) {
				t.Errorf("%s: unexpected chart canvas %q", year, unwanted)
			}
		}
	}
	_, body, _ := get(t, ts, "/esc/1956")
	for _, want := range []string{"Refrain", "Lys Assia", "Szwajcaria"} {
		if !strings.Contains(body, want) {
			t.Errorf("1956 page missing %q", want)
		}
	}
}

func TestESCYearPageNotFound(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	for _, url := range []string{"/esc/1900", "/esc/abcd"} {
		if status, _, _ := get(t, ts, url); status != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", url, status)
		}
	}
}

// --- country statistics page -------------------------------------------------

// The country page: the jump form, the summary row, the four canvases and the
// datasets behind them (the full edition axis with nulls where Poland missed).
func TestESCCountryPage(t *testing.T) {
	fake := newESCFake()
	ts, _ := newTestServer(Config{ESCStore: fake})
	defer ts.Close()

	status, body, hdr := get(t, ts, "/esc/country/pl")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if ct := hdr.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content type = %q", ct)
	}
	for _, want := range []string{
		"<h1>Polska</h1>",
		"← wszystkie edycje",
		`<form class="esc-jump" method="get" action="/esc/country">`,
		`<select name="country" onchange="this.form.submit()">`,
		`<option value="pl" selected>Polska</option>`,
		`<option value="de">Niemcy</option>`,
		`<button type="submit">Pokaż</button>`,
		// The summary row: Poland's 2020 semi-final, 2021 win and 2023 final.
		`<span class="esc-stat-label">Udziały</span><span class="esc-stat-value">3</span>`,
		`<span class="esc-stat-label">Finały</span><span class="esc-stat-value">2</span>`,
		`<span class="esc-stat-label">Zwycięstwa</span><span class="esc-stat-value">1</span>`,
		`<span class="esc-stat-label">Najlepsze miejsce w finale</span><span class="esc-stat-value">1</span>`,
		`<span class="esc-stat-label">Średnie miejsce w finale</span><span class="esc-stat-value">10,0</span>`,
		`<span class="esc-stat-label">Punkty w finale (razem)</span><span class="esc-stat-value">393</span>`,
		`<span class="esc-stat-label">Średnia punktów na finał</span><span class="esc-stat-value">196,5</span>`,
		// Three canvases with aria-labels and fixed heights: one merged
		// per-year chart plus the two average-vote charts.
		`id="esc-country-results"`,
		`id="esc-country-received"`, `id="esc-country-given"`,
		`role="img" aria-label="Wyniki w finale według roku — Polska"`,
		`role="img" aria-label="Średnia punktów otrzymanych od krajów — Polska"`,
		`style="height: 360px"`,
		"Wyniki w finale według roku",
		"Średnia punktów otrzymanych od krajów (cała historia)",
		"Średnia punktów przyznanych krajom (cała historia)",
		`src="/js/vendor/chart.umd.js"`,
		// The merged chart runs over every edition, null where Poland was not
		// in the final (1956, 1969, the cancelled 2020, 2022).
		`"labels":["1956","1969","2020","2021","2022","2023"]`,
		`"points":[null,null,null,300,null,93]`,
		`"places":[null,null,null,1,null,19]`,
		// Tooltips name the entry and its place.
		`"Rafał – The Ride · 1. miejsce"`,
		`"Blanka – Solo · 19. miejsce"`,
		// The average-vote charts, Polish labels first.
		`"labels":["Szwecja","Niemcy"],"averages":[8.5,2],"votes":[4,2]`,
		`"labels":["Szwecja"],"averages":[10],"votes":[2]`,
		// One Chart instance, two datasets on two axes: the points bars on the
		// left axis and the place line on the reversed right one.
		`label: "Punkty w finale"`, `label: "Miejsce w finale"`,
		`yAxisID: "y"`, `yAxisID: "y2"`, `type: "line"`,
		`y2: { position: "right", reverse: true, min: 1`,
		`interaction: { mode: "index", intersect: false }`,
		// Winning editions are painted gold in both series, derived from the
		// places array in the script (no extra payload), and the hint says so.
		"Złote słupki i złote punkty to zwycięskie edycje (miejsce 1)",
		`var wonFinal = function (i) { return results.places[i] === 1; };`,
		`backgroundColor: barColour`, `pointBackgroundColor: pointColour`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("country page missing %q", want)
		}
	}
	// The 2020 line-up had no final: its note says so instead of a place.
	if !strings.Contains(body, `"Alicja Szemplińska – Empires · brak finału"`) {
		t.Errorf("2020 note missing: %s", body)
	}
	// The code reaches the store unchanged for all three queries.
	if fake.countryEntries != "pl" || fake.countryReceived != "pl" || fake.countryGiven != "pl" {
		t.Errorf("store asked for %q/%q/%q, want pl/pl/pl",
			fake.countryEntries, fake.countryReceived, fake.countryGiven)
	}
	// The jump form's plain GET redirects to the canonical page.
	status, _, hdr = get(t, ts, "/esc/country?country=pl")
	if status != http.StatusSeeOther {
		t.Errorf("jump status = %d, want 303", status)
	}
	if loc := hdr.Get("Location"); loc != "/esc/country/pl" {
		t.Errorf("jump location = %q, want /esc/country/pl", loc)
	}
	// An unknown or missing code is a 404, on both URLs.
	for _, url := range []string{"/esc/country/xx", "/esc/country/", "/esc/country", "/esc/country?country=xx"} {
		if status, _, _ := get(t, ts, url); status != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", url, status)
		}
	}
}

// A country that never competed ('wld') still gets a valid page: no summary
// row, no received votes, but the votes it gave are charted.
func TestESCCountryPageWithoutEntries(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	status, body, _ := get(t, ts, "/esc/country/wld")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	for _, want := range []string{
		"<h1>Reszta świata</h1>",
		"nie brał udziału w żadnej edycji",
		"Brak głosów oddanych na ten kraj w bazie.",
		`id="esc-country-given"`,
		`"labels":["Szwecja"],"averages":[5],"votes":[3]`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("wld page missing %q", want)
		}
	}
	// No entries: no summary values and no per-year canvas at all.
	for _, unwanted := range []string{
		`class="esc-stat-value"`, `id="esc-country-results"`,
		`id="esc-country-received"`,
	} {
		if strings.Contains(body, unwanted) {
			t.Errorf("wld page must not show %q", unwanted)
		}
	}
}

// Without an ESC store the country page falls back to the shared notice page,
// like every other browse page.
func TestESCCountryPageNilStore(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	for _, url := range []string{"/esc/country/pl", "/esc/country?country=pl"} {
		status, body, _ := get(t, ts, url)
		if status != http.StatusOK {
			t.Errorf("%s: status = %d", url, status)
		}
		if !strings.Contains(body, "Dane Eurowizji niedostępne.") {
			t.Errorf("%s: no notice page: %s", url, body)
		}
	}
}

// The navigation to the new page: the /esc index lists every country, and the
// year page's country cells (tables, phone cards) link to it.
func TestESCCountryLinks(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	status, index, _ := get(t, ts, "/esc")
	if status != http.StatusOK {
		t.Fatalf("index status = %d", status)
	}
	for _, want := range []string{
		"Statystyki według kraju",
		`href="/esc/country/pl">Polska</a>`,
		`href="/esc/country/se">Szwecja</a>`,
		`href="/esc/country/wld">Reszta świata</a>`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index missing %q", want)
		}
	}
	// The year page links from the final table, the semi-final table and the
	// phone cards.
	status, year, _ := get(t, ts, "/esc/2023")
	if status != http.StatusOK {
		t.Fatalf("year status = %d", status)
	}
	for _, want := range []string{
		`<td><a class="esc-country-link" href="/esc/country/pl">Polska</a></td>`,
		`<span class="ecard-country"><a class="esc-country-link" href="/esc/country/nl">Holandia</a></span>`,
	} {
		if !strings.Contains(year, want) {
			t.Errorf("year page missing %q", want)
		}
	}
	// A finalist appears in the final table and in its semi-final table, and
	// both rows link to the same page.
	if got := strings.Count(year, `href="/esc/country/se"`); got < 2 {
		t.Errorf("Sweden links = %d, want the final and semi tables", got)
	}
}

// The merged per-year chart only exists for countries with a final result, and
// it carries points and places separately: a place-only or a points-only entry
// still plots the half it has.
func TestESCCountryResultsGating(t *testing.T) {
	years := []store.ESCContestYear{{Year: 2023}, {Year: 2022}, {Year: 2021}, {Year: 2020}}

	// No entries, and entries without any final result: nothing to draw.
	if raw := escCountryResults(nil, years); raw != "" {
		t.Errorf("no entries: %q, want no chart", raw)
	}
	semiOnly := []store.ESCEntry{
		{Year: 2021, CountryCode: "pl", NamePL: "Polska", Performer: "Rafał", Song: "The Ride",
			SFNum: intPtr(2), PlaceSF: intPtr(14)},
	}
	if raw := escCountryResults(semiOnly, years); raw != "" {
		t.Errorf("semi-final only: %q, want no chart", raw)
	}

	// A finalist: the points and the place of its edition, nulls elsewhere, and
	// the full edition axis oldest first (the store returns it newest first).
	var got escCountryResultsData
	raw := escCountryResults([]store.ESCEntry{{
		Year: 2022, CountryCode: "pl", NamePL: "Polska", Performer: "Ochman", Song: "River",
		PlaceFinal: intPtr(12), PointsFinal: intPtr(151),
	}}, []store.ESCContestYear{{Year: 2023}, {Year: 2022}, {Year: 2021}, {Year: 2020}})
	if raw == "" {
		t.Fatal("no chart data for a finalist")
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("chart json %s: %v", raw, err)
	}
	if strings.Join(got.Labels, ",") != "2020,2021,2022,2023" {
		t.Errorf("labels = %v, want the editions oldest first", got.Labels)
	}
	if len(got.Points) != 4 || len(got.Places) != 4 || len(got.Notes) != 4 {
		t.Fatalf("datasets = %d/%d/%d, want one slot per edition", len(got.Points), len(got.Places), len(got.Notes))
	}
	if got.Points[2] == nil || *got.Points[2] != 151 || got.Places[2] == nil || *got.Places[2] != 12 {
		t.Errorf("2022 = points %v place %v, want 151/12", got.Points[2], got.Places[2])
	}
	if got.Points[0] != nil || got.Places[0] != nil || got.Notes[0] != nil {
		t.Errorf("2020 must stay empty, got points %v place %v note %v", got.Points[0], got.Places[0], got.Notes[0])
	}
	if got.Notes[2] == nil || *got.Notes[2] != "Ochman – River · 12. miejsce" {
		t.Errorf("2022 note = %v", got.Notes[2])
	}
}

// A country that competed but never reached a final gets the short notice where
// the merged chart would be, not an empty canvas.
func TestESCCountryResultsNotice(t *testing.T) {
	entries := []store.ESCEntry{
		{Year: 2021, CountryCode: "pl", NamePL: "Polska", Performer: "Rafał", Song: "The Ride",
			SFNum: intPtr(2), PlaceSF: intPtr(14)},
	}
	var buf bytes.Buffer
	if err := escCountryTemplate.Execute(&buf, escCountryData{
		Code:       "pl",
		Name:       "Polska",
		HasEntries: true,
		Stats:      escCountryStats(entries),
		ResultsH:   escCountryResultsH,
		HasCharts:  true,
	}); err != nil {
		t.Fatalf("render: %v", err)
	}
	body := buf.String()
	if !strings.Contains(body, "Wyniki w finale według roku") {
		t.Error("results section missing")
	}
	if !strings.Contains(body, "Ten kraj nie ma żadnego wyniku w finale w bazie") {
		t.Error("no notice for a country without final results")
	}
	if strings.Contains(body, `id="esc-country-results"`) {
		t.Error("an empty canvas is rendered instead of the notice")
	}
}

// The average-vote chart keeps the top escCountryVoteTop bars and merges the
// tail into one weighted "Pozostałe (n)" bar.
func TestESCCountryVoteChartTopBars(t *testing.T) {
	avgs := make([]store.ESCVoteAverage, 0, 20)
	for i := 0; i < 20; i++ {
		avgs = append(avgs, store.ESCVoteAverage{
			CountryCode: "c" + strconv.Itoa(i),
			AvgPoints:   float64(20 - i), // the query sorts best first
			VoteCount:   2,
		})
	}
	raw, height := escCountryVoteChart(avgs, map[string]string{"c0": "Kraj pierwszy"})
	if raw == "" {
		t.Fatal("no chart data")
	}
	var got escCountryVoteChartData
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("chart json %s: %v", raw, err)
	}
	if len(got.Labels) != escCountryVoteTop+1 {
		t.Fatalf("labels = %d, want %d", len(got.Labels), escCountryVoteTop+1)
	}
	if got.Labels[0] != "Kraj pierwszy" || got.Labels[1] != "C1" {
		t.Errorf("labels[0:2] = %v, want the Polish name then the code fallback", got.Labels[:2])
	}
	if last := got.Labels[len(got.Labels)-1]; last != "Pozostałe (5)" {
		t.Errorf("last label = %q, want \"Pozostałe (5)\"", last)
	}
	// The tail averages 5,4,3,2,1 over ten votes: 3.
	if avg := got.Averages[len(got.Averages)-1]; avg != 3 {
		t.Errorf("tail average = %v, want 3", avg)
	}
	if votes := got.Votes[len(got.Votes)-1]; votes != 10 {
		t.Errorf("tail votes = %d, want 10", votes)
	}
	if want := (escCountryVoteTop+1)*24 + 70; height != want {
		t.Errorf("height = %d, want %d", height, want)
	}
	// Nothing to draw: no JSON, and the page shows its notice instead.
	if raw, height := escCountryVoteChart(nil, nil); raw != "" || height != 0 {
		t.Errorf("empty chart = %q/%d", raw, height)
	}
}

// --- overall statistics dashboard --------------------------------------------

// statsPayload extracts one inline chart payload ("var wins = {...};") from a
// rendered dashboard, so a test can assert on that chart alone instead of on the
// whole page (the two sections share their label/value shapes).
func statsPayload(t *testing.T, body, variable string) string {
	t.Helper()
	start := strings.Index(body, "var "+variable+" = ")
	if start < 0 {
		t.Fatalf("no %q payload in the page", variable)
	}
	end := strings.Index(body[start:], "};")
	if end < 0 {
		t.Fatalf("%q payload is not closed", variable)
	}
	return body[start+len("var "+variable+" = ") : start+end+1]
}

// The dashboard: the summary row, the two rankings with every country linked,
// the two horizontal bar charts and the merged tail bars.
func TestESCStatsPage(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	status, body, hdr := get(t, ts, "/esc/stats")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body = %s", status, body)
	}
	if ct := hdr.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content type = %q", ct)
	}
	for _, want := range []string{
		"<h1>Eurowizja — statystyki ogólne</h1>",
		`<header class="site-header">`, "← Easy Voting",
		`href="/esc">← wszystkie edycje</a>`,
		// The summary row: six editions, twenty-one winning countries and
		// Sweden topping the favourites (linked to its page).
		`<span class="esc-stat-label">Edycje</span><span class="esc-stat-value">6</span>`,
		`<span class="esc-stat-label">Kraje ze zwycięstwem</span><span class="esc-stat-value">21</span>`,
		`<span class="esc-stat-label">Ulubieniec głosujących</span><span class="esc-stat-value"><a href="/esc/country/se">Szwecja (9,4 pkt)</a></span>`,
		// Every canvas, every section and one vendored Chart.js.
		"<h3>Najwięcej zwycięstw</h3>", "<h3>Ulubieńcy głosujących</h3>", "<h3>Ulubieńcy jury</h3>",
		`id="esc-stats-winners"`, `id="esc-stats-favourites"`, `id="esc-stats-jury"`,
		`role="img" aria-label="Najwięcej zwycięstw w Eurowizji"`,
		`role="img" aria-label="Ulubieńcy głosujących — średnia punktów na głos"`,
		`role="img" aria-label="Ulubieńcy jury — średnia punktów jury na głos"`,
		`src="/js/vendor/chart.umd.js"`, `indexAxis: "y"`,
		`type: "bar"`,
		// The win chart: one bar per winning country — all twenty-one of the
		// fixture, no 15-bar cap and no "Pozostałe" aggregate (Polish names
		// first, unknown codes uppercase) — in a canvas that grows with the
		// table (21 rows * 24px + 70px chrome).
		`"labels":["Irlandia","Szwecja","Wielka Brytania","Francja","Holandia","AT","Niemcy","DK","Hiszpania","Włochy","NO","UA","AA","BB","CC","Szwajcaria","DD","EE","FF","Finlandia","Polska"]`,
		`"wins":[7,7,5,3,3,2,2,2,2,2,2,2,1,1,1,1,1,1,1,1,1]`,
		`id="esc-stats-winners"`, `style="height: 574px"`,
		// The favourites chart: the eighteen countries above the threshold, the
		// tail weighted by votes (240+100+30 = 370 votes) into "Pozostałe (3)".
		`"labels":["Szwecja","Irlandia","Wielka Brytania","Francja","Włochy","Holandia","Hiszpania","Niemcy","NO","DK","UA","AT","Polska","Finlandia","Szwajcaria","Pozostałe (3)"]`,
		`"averages":[9.41,8.25,7,6.8,6.5,6.4,6.3,6.2,6.1,6,5.9,5.8,5.7,5.6,5.5,`,
		`"votes":[1234,900,500,480,460,440,420,400,380,360,340,320,300,280,260,370]`,
		// The jury ranking: same shape, jury averages only, same plain wording
		// as the combined hint, plus the note that jury scores exist for part
		// of the editions only.
		`"labels":["Szwecja","Irlandia","Wielka Brytania","Francja","Holandia","Włochy","Hiszpania","Niemcy","NO","DK","UA","AT","Polska","Finlandia","Szwajcaria","Pozostałe (3)"]`,
		`"averages":[9.4,8.2,7.6,7,6.4,6,5.6,5,4.4,4,3.6,3,2.6,2,1.6,`,
		`"votes":[400,380,360,340,320,300,280,260,240,220,200,180,160,140,120,190]`,
		`<li>1. <a href="/esc/country/se">Szwecja</a> — <span class="esc-rank-detail">średnio 9,4 pkt na głos (400 głosów)</span></li>`,
		`<li>18. <a href="/esc/country/cc">CC</a> — <span class="esc-rank-detail">średnio 0,8 pkt na głos (30 głosów)</span></li>`,
		// Both hints explain the average in the same plain words, and both spell
		// out the threshold the query leaves to Go.
		"co najmniej 30 głosów jury",
		"Ile punktów kraj średnio dostawał od jury w jednym głosowaniu",
		"suma punktów jury podzielona przez liczbę głosów jury oddanych na ten kraj",
		"Głosy jury publikowano tylko w części edycji (głównie 2016 i późniejsze)",
		"Ile punktów kraj średnio dostawał w jednym głosowaniu",
		"suma punktów podzielona przez liczbę głosów oddanych na ten kraj",
		"co najmniej 30 głosów",
		// Ranked lists: every row a link, with the figure of the ranking.
		`<li>1. <a href="/esc/country/ie">Irlandia</a> — <span class="esc-rank-detail">7 zwycięstw</span></li>`,
		`<li>2. <a href="/esc/country/se">Szwecja</a> — <span class="esc-rank-detail">7 zwycięstw</span></li>`,
		`<li>3. <a href="/esc/country/gb">Wielka Brytania</a> — <span class="esc-rank-detail">5 zwycięstw</span></li>`,
		`<li>4. <a href="/esc/country/fr">Francja</a> — <span class="esc-rank-detail">3 zwycięstwa</span></li>`,
		`<a href="/esc/country/aa">AA</a> — <span class="esc-rank-detail">1 zwycięstwo</span>`,
		`<li>1. <a href="/esc/country/se">Szwecja</a> — <span class="esc-rank-detail">średnio 9,4 pkt na głos (1 234 głosy)</span></li>`,
		`<li>18. <a href="/esc/country/cc">CC</a> — <span class="esc-rank-detail">średnio 5,2 pkt na głos (30 głosów)</span></li>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
	// The win chart has no cutoff: every winning country is a bar of its own.
	var winChart escStatsWinnerChartData
	if err := json.Unmarshal([]byte(statsPayload(t, body, "wins")), &winChart); err != nil {
		t.Fatalf("wins payload: %v", err)
	}
	if got, want := len(winChart.Labels), len(newESCFake().winners); got != want {
		t.Errorf("win chart bars = %d, want one per winning country (%d)", got, want)
	}
	if got := len(winChart.Wins); got != len(winChart.Labels) {
		t.Errorf("win chart has %d values for %d labels", got, len(winChart.Labels))
	}
	for i := 1; i < len(winChart.Wins); i++ {
		if winChart.Wins[i] > winChart.Wins[i-1] {
			t.Errorf("win chart is not sorted by wins: %v", winChart.Wins)
			break
		}
	}
	if strings.Contains(statsPayload(t, body, "wins"), "Pozostałe") {
		t.Error("the win chart still merges a Pozostałe tail")
	}
	// The 16th winner would be swallowed by a 15-bar cap: it must be its own bar.
	if winChart.Labels[15] != "Szwajcaria" || winChart.Wins[15] != 1 {
		t.Errorf("16th bar = %q %d, want Szwajcaria 1", winChart.Labels[15], winChart.Wins[15])
	}
	// The favourites charts keep their 15 bars plus the weighted tail, so the
	// sections read differently from the all-bars win chart.
	for _, variable := range []string{"favourites", "jury"} {
		payload := statsPayload(t, body, variable)
		if !strings.Contains(payload, `"Pozostałe (3)"`) {
			t.Errorf("the %s chart lost its merged tail", variable)
		}
		for _, excluded := range []string{"/esc/country/zz", "/esc/country/yy", `"ZZ"`, `"YY"`} {
			if strings.Contains(payload, excluded) {
				t.Errorf("the %s chart ranks a sub-threshold country (%s)", variable, excluded)
			}
		}
	}
	// The jury ranking is its own list: 'yy' has the best jury average of the
	// fixture but only 12 published jury scores, and 'zz' 29, so neither
	// appears there either (the top 20 of the 18 qualifying countries).
	var juryChart escCountryVoteChartData
	if err := json.Unmarshal([]byte(statsPayload(t, body, "jury")), &juryChart); err != nil {
		t.Fatalf("jury payload: %v", err)
	}
	if len(juryChart.Labels) != 16 || len(juryChart.Votes) != 16 {
		t.Errorf("jury chart = %d labels / %d votes, want 15 bars plus the tail", len(juryChart.Labels), len(juryChart.Votes))
	}
	if juryChart.Averages[0] != 9.4 || juryChart.Votes[0] != 400 {
		t.Errorf("jury #1 = %v pkt over %d votes, want 9.4/400", juryChart.Averages[0], juryChart.Votes[0])
	}
	// A count of one never takes the 5+ form (21 zwycięstw is fine, 1 is not).
	if strings.Contains(body, ">1 zwycięstw<") {
		t.Error("a single win is spelled with the genitive plural")
	}
	// Every winner and both eighteen-row favourites rankings are listed.
	if got, want := strings.Count(body, `class="esc-rank-detail"`), len(newESCFake().winners)+18+18; got != want {
		t.Errorf("ranked rows = %d, want the %d winning countries and 18 favourites twice", got, want)
	}
	// Every country name of the page is a link: the three rankings plus the
	// summary cell of the all-time favourite.
	if got, want := strings.Count(body, `href="/esc/country/`), 21+18+18+1; got != want {
		t.Errorf("country links = %d, want %d", got, want)
	}
	// Countries under the 30-vote threshold are ranked nowhere: not as a bar
	// label, not as a list row.
	for _, unwanted := range []string{"/esc/country/zz", "/esc/country/yy", `"ZZ"`, "12,0 pkt"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("dashboard must not rank the sub-threshold country, found %q", unwanted)
		}
	}
}

// The win chart draws every winning country as its own bar and sizes its canvas
// from that count: no top-15 cutoff and no aggregated tail, unlike the
// favourites chart.
func TestESCStatsWinnerChartAllBars(t *testing.T) {
	winners := newESCFake().winners
	names := map[string]string{"se": "Szwecja", "ch": "Szwajcaria"}

	raw, height := escStatsWinnerChart(winners, names)
	if raw == "" {
		t.Fatal("no chart data")
	}
	var got escStatsWinnerChartData
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("chart json %s: %v", raw, err)
	}
	if len(got.Labels) != len(winners) || len(got.Wins) != len(winners) {
		t.Fatalf("bars = %d/%d, want one per winning country (%d)",
			len(got.Labels), len(got.Wins), len(winners))
	}
	for i, w := range winners {
		if got.Wins[i] != w.Wins {
			t.Errorf("bar %d = %d wins, want %d (query order)", i, got.Wins[i], w.Wins)
		}
	}
	if strings.Contains(string(raw), "Pozostałe") {
		t.Errorf("the win chart merges a tail: %s", raw)
	}
	// The 16th winner is beyond the old cutoff, so it proves there is none.
	if got.Labels[1] != "Szwecja" || got.Labels[15] != "Szwajcaria" {
		t.Errorf("labels[1] and labels[15] = %q/%q, want Szwecja/Szwajcaria", got.Labels[1], got.Labels[15])
	}
	if want := len(winners)*escStatsWinnerBarH + escStatsWinnerChromeH; height != want {
		t.Errorf("height = %d, want %d (24px per bar plus chrome)", height, want)
	}
	// A young dataset's two or three bars keep the floor height instead.
	if _, height := escStatsWinnerChart(winners[:2], names); height != escStatsWinnerMinH {
		t.Errorf("two winners: height = %d, want the %d floor", height, escStatsWinnerMinH)
	}
	// Nothing to draw: no payload, no canvas.
	if raw, height := escStatsWinnerChart(nil, nil); raw != "" || height != 0 {
		t.Errorf("empty chart = %q/%d", raw, height)
	}
}

// "/esc/stats" and "/esc/{year}" share a prefix: the literal route is more
// specific and must win, while a numeric path still reaches the edition page.
func TestESCStatsRoutePrecedence(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	status, body, _ := get(t, ts, "/esc/stats")
	if status != http.StatusOK {
		t.Fatalf("/esc/stats status = %d, body = %s", status, body)
	}
	if !strings.Contains(body, "<h1>Eurowizja — statystyki ogólne</h1>") {
		t.Errorf("/esc/stats is not the dashboard: %s", body)
	}
	status, body, _ = get(t, ts, "/esc/2023")
	if status != http.StatusOK {
		t.Fatalf("/esc/2023 status = %d, body = %s", status, body)
	}
	if !strings.Contains(body, "<h1>Eurowizja 2023</h1>") || strings.Contains(body, "statystyki ogólne</h1>") {
		t.Errorf("/esc/2023 is not the edition page: %s", body)
	}
	// A year the dataset does not have stays the edition route's 404.
	if status, _, _ := get(t, ts, "/esc/1999"); status != http.StatusNotFound {
		t.Errorf("/esc/1999 status = %d, want 404", status)
	}
}

// The dashboard falls back to the shared notice page without an ESC store and
// reports a failing store as a 500, like the other browse pages.
func TestESCStatsPageNilStore(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	status, body, _ := get(t, ts, "/esc/stats")
	if status != http.StatusOK {
		t.Errorf("status = %d", status)
	}
	if !strings.Contains(body, "Dane Eurowizji niedostępne.") {
		t.Errorf("no notice page: %s", body)
	}
}

func TestESCStatsPageStoreError(t *testing.T) {
	fake := newESCFake()
	fake.err = errors.New("boom")
	ts, _ := newTestServer(Config{ESCStore: fake})
	defer ts.Close()

	if status, _, _ := get(t, ts, "/esc/stats"); status != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", status)
	}
}

// The dashboard is hidden for now: /esc/stats still answers, but no page links
// to it — the SPA header, /esc and the country pages all stop offering it, and
// the flags that bring it back are the ones this test pins.
func TestESCStatsHiddenFromEveryPage(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	// The route itself is intact: hiding is not deleting.
	if status, body, _ := get(t, ts, "/esc/stats"); status != http.StatusOK ||
		!strings.Contains(body, "statystyki") {
		t.Fatalf("/esc/stats status = %d", status)
	}

	status, index, _ := get(t, ts, "/esc")
	if status != http.StatusOK {
		t.Fatalf("/esc status = %d", status)
	}
	if strings.Contains(index, `href="/esc/stats"`) {
		t.Error("/esc still links the hidden dashboard")
	}
	if strings.Contains(index, "Statystyki ogólne") {
		t.Error("/esc still offers the hidden dashboard's label")
	}

	status, country, _ := get(t, ts, "/esc/country/pl")
	if status != http.StatusOK {
		t.Fatalf("/esc/country/pl status = %d", status)
	}
	if strings.Contains(country, `href="/esc/stats"`) {
		t.Error("country page still links the hidden dashboard")
	}
	// Its back link stays, without a dangling separator.
	if !strings.Contains(country, `<a href="/esc">← wszystkie edycje</a></p>`) {
		t.Error("country page lost its back link, or kept a dangling separator")
	}

	// The SPA keeps the header button in the markup — hidden — and js/app.js
	// reveals it only through ESC_STATS_VISIBLE, which mirrors the Go flag.
	page, err := os.ReadFile("../../../index.html")
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	for _, want := range []string{
		`id="esc-results-link" href="/esc"`,
		`id="esc-stats-link" href="/esc/stats"`,
		"Statystyki Eurowizji",
		"Hidden for now",
	} {
		if !strings.Contains(string(page), want) {
			t.Errorf("index.html missing %q", want)
		}
	}
	app, err := os.ReadFile("../../../js/app.js")
	if err != nil {
		t.Fatalf("read js/app.js: %v", err)
	}
	for _, want := range []string{
		`escStatsLink: $('#esc-stats-link'),`,
		"const ESC_STATS_VISIBLE = false;",
		"stats.hidden = !ESC_STATS_VISIBLE;",
	} {
		if !strings.Contains(string(app), want) {
			t.Errorf("js/app.js missing %q", want)
		}
	}

	// One switch per surface, and the docs say where they are.
	if strings.Contains(string(app), "stats.hidden = false;") {
		t.Error("js/app.js still unhides the dashboard button unconditionally")
	}
	if escStatsVisible {
		t.Error("escStatsVisible is on: this test describes the hidden state")
	}
	docs, err := os.ReadFile("../../../docs/BACKEND.md")
	if err != nil {
		t.Fatalf("read docs/BACKEND.md: %v", err)
	}
	for _, want := range []string{"Hidden for now", "escStatsVisible", "ESC_STATS_VISIBLE", "/esc/stats"} {
		if !strings.Contains(string(docs), want) {
			t.Errorf("docs/BACKEND.md does not record %q", want)
		}
	}
}

// The two count labels of the dashboard follow the Polish plural rules: the
// singular for one, the 2-4 form otherwise (except the teens), the genitive
// plural from five up.
func TestESCWinCountLabel(t *testing.T) {
	cases := map[int]string{
		1:  "1 zwycięstwo",
		2:  "2 zwycięstwa",
		5:  "5 zwycięstw",
		7:  "7 zwycięstw",
		22: "22 zwycięstwa",
		25: "25 zwycięstw",
	}
	for n, want := range cases {
		if got := escWinCountLabel(n); got != want {
			t.Errorf("escWinCountLabel(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestESCVoteCountLabel(t *testing.T) {
	cases := map[int]string{
		1:     "1 głos",
		2:     "2 głosy",
		5:     "5 głosów",
		7:     "7 głosów",
		22:    "22 głosy",
		25:    "25 głosów",
		30:    "30 głosów",
		1234:  "1 234 głosy",
		1230:  "1 230 głosów",
		30000: "30 000 głosów",
	}
	for n, want := range cases {
		if got := escVoteCountLabel(n); got != want {
			t.Errorf("escVoteCountLabel(%d) = %q, want %q", n, got, want)
		}
	}
}

// --- create wizard picker ----------------------------------------------------

func TestCreatePageHasESCPicker(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	status, body, _ := get(t, ts, "/create")
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	for _, want := range []string{
		`id="esc-query"`,
		`id="esc-results"`,
		"Dodaj utwory z Eurowizji",
		"Wpisz np. Polska 2023",
		"/api/esc/search",
		`role="listbox"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("create page missing %q", want)
		}
	}
	// The picker input must never be submitted with the form.
	if strings.Contains(body, `name="esc-query"`) {
		t.Error("esc-query input should have no name attribute")
	}
}

// TestCreatePageModes checks the second creation mode: the mode radios, the
// esc list-builder markup and the no-JavaScript hint. Both modes post the same
// videos field, so the radios must never be submitted themselves.
func TestCreatePageModes(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	status, body, _ := get(t, ts, "/create")
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	for _, want := range []string{
		"Zwykłe",
		"Eurowizja",
		`id="mode-custom"`,
		`id="mode-esc"`,
		`id="custom-fields"`,
		`<div id="esc-builder" class="mode-panel esc-builder" hidden>`,
		`id="esc-mode-query"`,
		`id="esc-mode-results"`,
		`id="esc-mode-list"`,
		`id="esc-mode-count"`,
		`id="esc-mode-error"`,
		"Dodaj co najmniej jeden utwór",
		"Przeciągnij wiersz w górę lub w dół",
		"'dragstart'",
		"Tryb Eurowizja wymaga JavaScriptu — użyj trybu zwykłego.",
		`name="videos"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("create page missing %q", want)
		}
	}
	// The mode radios and the builder input add nothing to the posted form.
	for _, unwanted := range []string{`name="mode"`, `name="esc-mode-query"`} {
		if strings.Contains(body, unwanted) {
			t.Errorf("create page must not contain %q", unwanted)
		}
	}
}
