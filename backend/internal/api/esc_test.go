package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"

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
	err       error
	// last call, for the limit/token assertions
	lastYear   *int
	lastTokens []string
	lastLimit  int
	// last year the averages were asked for
	avgYear int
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
		countries: []store.ESCCountry{
			{Code: "ch", NameEN: "Switzerland", NamePL: "Szwajcaria"},
			{Code: "es", NameEN: "Spain", NamePL: "Hiszpania"},
			{Code: "fi", NameEN: "Finland", NamePL: "Finlandia"},
			{Code: "fr", NameEN: "France", NamePL: "Francja"},
			{Code: "gb", NameEN: "United Kingdom", NamePL: "Wielka Brytania"},
			{Code: "it", NameEN: "Italy", NamePL: "Włochy"},
			{Code: "nl", NameEN: "Netherlands", NamePL: "Holandia"},
			{Code: "pl", NameEN: "Poland", NamePL: "Polska"},
			{Code: "se", NameEN: "Sweden", NamePL: "Szwecja"},
		},
		years: []store.ESCContestYear{
			{Year: 2023, HostCountry: "gb", HostCity: "Liverpool", EntryCount: 4},
			{Year: 2022, HostCountry: "it", HostCity: "Turin", EntryCount: 1},
			{Year: 2020, HostCountry: "", HostCity: "", EntryCount: 1},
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

// searchRows applies the fake's matching and ordering to its dataset.
func (f *escFake) searchRows(year *int, tokens []string) []store.ESCEntry {
	matched := make([]store.ESCEntry, 0, len(f.entries))
	for _, e := range f.entries {
		if year != nil && e.Year != *year {
			continue
		}
		haystack := store.FoldSearchToken(strings.Join([]string{
			e.NameEN, e.NamePL, e.Performer, e.Song,
		}, " "))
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
	return matched
}

func (f *escFake) ESCSearch(_ context.Context, year *int, tokens []string, limit int) ([]store.ESCEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastYear, f.lastTokens, f.lastLimit = year, tokens, limit
	if f.err != nil {
		return nil, f.err
	}
	rows := f.searchRows(year, tokens)
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, nil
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

func (f *escFake) ESCCountryAverages(_ context.Context, year int) ([]store.ESCCountryAverage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.avgYear = year
	return append([]store.ESCCountryAverage(nil), f.averages...), nil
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
	// + its cards (135 = Loreen's semi-final points total).
	if got := strings.Count(body, "Tattoo"); got != 4 {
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
	// The chart block: datasets for the points chart (with the averages of
	// the last 15 editions), and — because the fake's 2023 final has televote/jury
	// points and running slots — the split, diff, running-order and
	// jury×televote scatter charts too.
	for _, want := range []string{
		`id="esc-chart-points"`, `id="esc-chart-split"`,
		`id="esc-chart-diff"`, `id="esc-chart-running"`, `id="esc-chart-scatter"`,
		`"points":[583,526,93]`, `"averages":[214,150,60]`, `"running":[9,13,4]`,
		"Teległosy − jury", "Punkty wg kolejności występów",
		`label: "Średnia z ostatnich 15 lat"`,
		"na tle średniej z ostatnich 15 lat",
		"chart.umd.js",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("charts missing %q", want)
		}
	}
	if strings.Contains(body, "Średnia historyczna") || strings.Contains(body, "historycznej średniej") {
		t.Error("charts still label the baseline as the historical average")
	}
	// The averages are the ones of the last 15 editions, not all-time: the
	// page must ask for them with the edition's own year.
	if fake.avgYear != 2023 {
		t.Errorf("averages asked for year %d, want 2023", fake.avgYear)
	}
	// 1969 has no televote/jury split: points and running-order charts only.
	_, body69, _ := get(t, ts, "/esc/1969")
	for _, want := range []string{`id="esc-chart-points"`, `id="esc-chart-running"`, `"running":[`} {
		if !strings.Contains(body69, want) {
			t.Errorf("1969 page missing %q", want)
		}
	}
	for _, unwanted := range []string{`id="esc-chart-split"`, `id="esc-chart-diff"`, `id="esc-chart-scatter"`} {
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
		if !strings.Contains(body, `<header class="esc-site-header">`) {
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
	// Table row plus the phone card: two mentions, both marked as winner.
	if got := strings.Count(body, "Boom Bang-a-Bang"); got != 2 {
		t.Fatalf("1969 page should contain the four winners in table and cards, got %d mentions of one", got)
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
