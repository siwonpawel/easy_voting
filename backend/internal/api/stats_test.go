package api

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"eurovision-voting/backend/internal/store"
)

// statsIDs are four valid, sorted YouTube-shaped ids.
const (
	idA = "AAAAAAAAAAA"
	idB = "BBBBBBBBBBB"
	idC = "CCCCCCCCCCC"
	idD = "DDDDDDDDDDD"
)

var statsKey = strings.Join([]string{idA, idB, idC, idD}, ",")

// newStatsServer returns a test server plus a managed voting (code) over the
// four-song key above. Song D is intentionally left out of the submissions.
func newStatsServer(t *testing.T) (*httptest.Server, *memStore, string) {
	t.Helper()
	ts, st := newTestServer(dashCredsCfg)
	t.Cleanup(ts.Close)
	created, err := st.CreateVoting(context.Background(), "Test", statsKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	return ts, st, created.Code
}

// submit posts a submission and fails the test unless it returns 201.
func submit(t *testing.T, ts *httptest.Server, key, code, body string) {
	t.Helper()
	code1, respBody, _ := postJSON(t, ts, "/api/votings/"+key+"/submissions", body)
	if code1 != http.StatusCreated {
		t.Fatalf("submit status = %d, body = %s", code1, respBody)
	}
}

func TestVotingStatsMath(t *testing.T) {
	ctx := context.Background()
	ts, st, code := newStatsServer(t)

	// Ala: C 1st (12), A 2nd (10); B unranked.
	submit(t, ts, statsKey, code,
		`{"voter":"Ala","code":"`+code+`","ranked":[`+
			`{"id":"`+idC+`","artist":"AC","title":"TC"},{"id":"`+idA+`","artist":"AA","title":"TA"}],`+
			`"unranked":[{"id":"`+idB+`","artist":"AB","title":"TB"}]}`)
	// Bob: A 1st (12), B 2nd (10); C unranked.
	submit(t, ts, statsKey, code,
		`{"voter":"Bob","code":"`+code+`","ranked":[`+
			`{"id":"`+idA+`","artist":"AA","title":"TA"},{"id":"`+idB+`","artist":"AB","title":"TB"}],`+
			`"unranked":[{"id":"`+idC+`","artist":"AC","title":"TC"}]}`)

	stats, err := st.VotingStats(ctx, code)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 4 {
		t.Fatalf("stats for %d songs, want 4 (catalog must include never-voted D)", len(stats))
	}
	// Order: total desc, then id asc -> A(22), C(12), B(10), D(0).
	wantOrder := []string{idA, idC, idB, idD}
	for i, w := range wantOrder {
		if stats[i].VideoID != w {
			t.Fatalf("stats[%d] = %s, want %s", i, stats[i].VideoID, w)
		}
	}
	a, c, b, d := stats[0], stats[1], stats[2], stats[3]

	// A: 10 + 12 = 22; ranked twice; avg 11; max 12 min 10; pos 2 then 1.
	assertSong(t, "A", a, store.SongStats{
		VideoID: idA, Artist: "AA", Title: "TA",
		TotalPoints: 22, TimesRanked: 2, TimesUnranked: 0, VotesTotal: 2,
		AvgPointsAll: 11, AvgPointsRanked: 11,
		MaxPoints: nullI(12), MinPoints: nullI(10),
		AvgPosition: nullF(1.5), BestPosition: nullI(1), WorstPosition: nullI(2),
		FirstPlaces: 1, Distribution: [11]int{1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	})
	// C: 12 + 0 = 12; ranked once, unranked once; avgAll 6, avgRanked 12.
	assertSong(t, "C", c, store.SongStats{
		VideoID: idC, Artist: "AC", Title: "TC",
		TotalPoints: 12, TimesRanked: 1, TimesUnranked: 1, VotesTotal: 2,
		AvgPointsAll: 6, AvgPointsRanked: 12,
		MaxPoints: nullI(12), MinPoints: nullI(12),
		AvgPosition: nullF(1), BestPosition: nullI(1), WorstPosition: nullI(1),
		FirstPlaces: 1, Distribution: [11]int{1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1},
	})
	// B: 0 (unranked) + 10 = 10; avgAll 5, avgRanked 10.
	assertSong(t, "B", b, store.SongStats{
		VideoID: idB, Artist: "AB", Title: "TB",
		TotalPoints: 10, TimesRanked: 1, TimesUnranked: 1, VotesTotal: 2,
		AvgPointsAll: 5, AvgPointsRanked: 10,
		MaxPoints: nullI(10), MinPoints: nullI(10),
		AvgPosition: nullF(2), BestPosition: nullI(2), WorstPosition: nullI(2),
		FirstPlaces: 0, Distribution: [11]int{0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 1},
	})
	// D: never voted -> all zeros and NULL ranked-only fields.
	assertSong(t, "D", d, store.SongStats{VideoID: idD})
	if d.MaxPoints.Valid || d.MinPoints.Valid || d.AvgPosition.Valid || d.BestPosition.Valid {
		t.Errorf("D: ranked-only fields must be NULL, got %+v", d)
	}
}

func assertSong(t *testing.T, name string, got, want store.SongStats) {
	t.Helper()
	if got.VideoID != want.VideoID || got.Artist != want.Artist || got.Title != want.Title ||
		got.TotalPoints != want.TotalPoints || got.TimesRanked != want.TimesRanked ||
		got.TimesUnranked != want.TimesUnranked || got.VotesTotal != want.VotesTotal ||
		got.AvgPointsAll != want.AvgPointsAll || got.AvgPointsRanked != want.AvgPointsRanked ||
		got.FirstPlaces != want.FirstPlaces || got.Distribution != want.Distribution {
		t.Errorf("%s stats mismatch:\n got %+v\nwant %+v", name, got, want)
	}
	if got.MaxPoints != want.MaxPoints || got.MinPoints != want.MinPoints ||
		got.AvgPosition != want.AvgPosition || got.BestPosition != want.BestPosition ||
		got.WorstPosition != want.WorstPosition {
		t.Errorf("%s ranked-only mismatch:\n got %+v\nwant %+v", name, got, want)
	}
}

func nullI(v int64) sql.NullInt64     { return sql.NullInt64{Int64: v, Valid: true} }
func nullF(v float64) sql.NullFloat64 { return sql.NullFloat64{Float64: v, Valid: true} }

func TestPostWritesSongVoteRows(t *testing.T) {
	// The POST path must produce song_votes-shaped data: ranked entries
	// carry their 1-based position and points, unranked carry NULL + 0.
	ts, st, code := newStatsServer(t)

	submit(t, ts, statsKey, code,
		`{"voter":"Ala","code":"`+code+`","ranked":[`+
			`{"id":"`+idA+`","artist":"AA","title":"TA"},{"id":"`+idC+`","artist":"AC","title":"TC"}],`+
			`"unranked":[{"id":"`+idB+`","artist":"AB","title":"TB"}]}`)

	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.songVotes) != 1 {
		t.Fatalf("song_votes written for %d submissions, want 1", len(st.songVotes))
	}
	for id, votes := range st.songVotes {
		if len(votes) != 3 {
			t.Fatalf("submission %d has %d song votes, want 3", id, len(votes))
		}
		byID := map[string]fakeSongVote{}
		for _, v := range votes {
			byID[v.VideoID] = v
		}
		if v := byID[idA]; v.Position == nil || *v.Position != 1 || v.Points != 12 {
			t.Errorf("A vote = %+v, want position 1 points 12", v)
		}
		if v := byID[idC]; v.Position == nil || *v.Position != 2 || v.Points != 10 {
			t.Errorf("C vote = %+v, want position 2 points 10", v)
		}
		if v := byID[idB]; v.Position != nil || v.Points != 0 {
			t.Errorf("B vote = %+v, want unranked (nil position) with 0 points", v)
		}
	}

	// The catalog names were filled from the payload (first submission wins).
	catalog := st.catalogs[code]
	byID := map[string]store.VotingSong{}
	for _, s := range catalog {
		byID[s.VideoID] = s
	}
	if s := byID[idA]; s.Artist != "AA" || s.Title != "TA" {
		t.Errorf("catalog name for A = %+v, want AA/TA", s)
	}
	if s := byID[idD]; s.Artist != "" || s.Title != "" || s.Position != 4 {
		t.Errorf("untouched catalog row for D changed: %+v", s)
	}
}

func TestVotingStatsTop3Ordering(t *testing.T) {
	ctx := context.Background()
	ts, st, code := newStatsServer(t)

	// Two submissions with different song sets make the totals distinct.
	submit(t, ts, statsKey, code,
		`{"ranked":[{"id":"`+idB+`","artist":"","title":""},{"id":"`+idA+`","artist":"","title":""}],`+
			`"unranked":[{"id":"`+idC+`","artist":"","title":""}],"code":"`+code+`"}`)
	submit(t, ts, statsKey, code,
		`{"ranked":[{"id":"`+idB+`","artist":"","title":""},{"id":"`+idC+`","artist":"","title":""}],`+
			`"unranked":[],"code":"`+code+`"}`)

	stats, err := st.VotingStats(ctx, code)
	if err != nil {
		t.Fatal(err)
	}
	// B: 24; A and C tie at 10, so id asc puts A before C; D never voted.
	want := []string{idB, idA, idC, idD}
	for i, w := range want {
		if stats[i].VideoID != w {
			t.Errorf("stats[%d] = %s, want %s", i, stats[i].VideoID, w)
		}
	}
}

func TestDashboardStatsSections(t *testing.T) {
	ctx := context.Background()
	ts, st, code := newStatsServer(t)

	// No votes yet: the voting's section shows the friendly empty state.
	_, body, _ := getWithAuth(t, ts, "/dashboard", "admin", "secret")
	if !strings.Contains(body, "Brak głosów") {
		t.Errorf("empty voting section missing 'Brak głosów'")
	}

	submit(t, ts, statsKey, code,
		`{"voter":"Ala","code":"`+code+`","ranked":[`+
			`{"id":"`+idA+`","artist":"AA","title":"TA"},{"id":"`+idB+`","artist":"AB","title":"TB"}],`+
			`"unranked":[{"id":"`+idC+`","artist":"AC","title":"TC"}]}`)

	status, body, _ := getWithAuth(t, ts, "/dashboard", "admin", "secret")
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	for _, want := range []string{
		"Top 3",
		"1. miejsce",
		"Statystyki utworów",
		"Rozkład punktów",
		"https://youtu.be/" + idA,
		"AA – TA",
		"<th class=\"num\">12</th>", // distribution column header
		"width: 100%",               // histogram bar at column max
		`class="top3"`,              // top-3 row highlight
		idD,                         // never-voted song still listed with zeros
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
	// The top total is rendered as the podium points.
	stats, _ := st.VotingStats(ctx, code)
	if len(stats) == 0 || !strings.Contains(body, strconv.Itoa(stats[0].TotalPoints)+" pkt") {
		t.Errorf("top total %d not rendered on the podium", stats[0].TotalPoints)
	}
}

func TestLegacySectionsSkipManagedKeys(t *testing.T) {
	// A managed voting with a submission plus a codeless submission on
	// another key: only the codeless key keeps a legacy per-key section.
	ts, _, code := newStatsServer(t)

	submit(t, ts, statsKey, code,
		`{"ranked":[{"id":"`+idA+`","artist":"","title":""}],"unranked":[],"code":"`+code+`"}`)
	postJSON(t, ts, "/api/votings/aaaaaaaaaaa,bbbbbbbbbbb/submissions",
		`{"voter":"Carol","ranked":[{"id":"aaaaaaaaaaa","artist":"X","title":"Y"}],"unranked":[{"id":"bbbbbbbbbbb","artist":"","title":""}]}`)

	_, body, _ := getWithAuth(t, ts, "/dashboard", "admin", "secret")
	if !strings.Contains(body, "Głosowanie: <code>aaaaaaaaaaa,bbbbbbbbbbb") {
		t.Errorf("legacy section for the codeless key missing")
	}
	if strings.Contains(body, "Głosowanie: <code>"+statsKey) {
		t.Errorf("managed key duplicated in the legacy sections")
	}
}
