package api

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"easy-voting/backend/internal/store"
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
	ts, st := newTestServer(Config{})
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
	byID := map[string]store.VotingSong{}
	for _, r := range st.catalogs[code] {
		byID[r.VideoID] = st.resolveCatalogRow(r)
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

	// Two voters with different song sets make the totals distinct (one voter
	// voting twice would replace the earlier ranking).
	submit(t, ts, statsKey, code,
		`{"voter":"Ala","ranked":[{"id":"`+idB+`","artist":"","title":""},{"id":"`+idA+`","artist":"","title":""}],`+
			`"unranked":[{"id":"`+idC+`","artist":"","title":""}],"code":"`+code+`"}`)
	submit(t, ts, statsKey, code,
		`{"voter":"Bob","ranked":[{"id":"`+idB+`","artist":"","title":""},{"id":"`+idC+`","artist":"","title":""}],`+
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

// TestVotingStatsTieBreakByVoters pins the standings' tie-break: on equal
// points the song more voters scored comes first, whatever the video ids say.
// A single first place (12 points from one voter) must lose to a song that
// reached 12 from two voters — the bug that put a song "voted by three people"
// behind one voted by a single person.
func TestVotingStatsTieBreakByVoters(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	t.Cleanup(ts.Close)

	// Ten songs, so one submission can hand out single points at positions 9
	// and 10 — needed to build a 12 out of several voters.
	ids := []string{
		"AAAAAAAAAAA", "BBBBBBBBBBB", "CCCCCCCCCCC", "DDDDDDDDDDD", "EEEEEEEEEEE",
		"FFFFFFFFFFF", "GGGGGGGGGGG", "HHHHHHHHHHH", "IIIIIIIIIII", "JJJJJJJJJJJ",
	}
	key := strings.Join(ids, ",")
	created, err := st.CreateVoting(ctx, "Test", key, nil)
	if err != nil {
		t.Fatal(err)
	}
	code := created.Code
	song := func(id string) string {
		return `{"id":"` + id + `","artist":"","title":""}`
	}

	// Ala: A first (12) and nothing else — A has one voter.
	submit(t, ts, key, code,
		`{"voter":"Ala","code":"`+code+`","ranked":[`+song(ids[0])+`],"unranked":[]}`)
	// Bob: B first (12), C second (10).
	submit(t, ts, key, code,
		`{"voter":"Bob","code":"`+code+`","ranked":[`+song(ids[1])+`,`+song(ids[2])+`],"unranked":[]}`)
	// Cy: D..J then B and C last, so C takes 12 from two voters (10 + 2).
	submit(t, ts, key, code,
		`{"voter":"Cy","code":"`+code+`","ranked":[`+
			song(ids[3])+`,`+song(ids[4])+`,`+song(ids[5])+`,`+song(ids[6])+`,`+song(ids[7])+`,`+
			song(ids[8])+`,`+song(ids[9])+`,`+song(ids[1])+`,`+song(ids[2])+`],"unranked":[]}`)

	stats, err := st.VotingStats(ctx, code)
	if err != nil {
		t.Fatal(err)
	}
	// B: 15 (12 + 3). C and A both 12, but C came from two voters, so C leads;
	// A and D then tie at 12 with one voter each and fall back to the id.
	want := []string{ids[1], ids[2], ids[0], ids[3], ids[4], ids[5], ids[6], ids[7], ids[8], ids[9]}
	for i, w := range want {
		if stats[i].VideoID != w {
			t.Fatalf("standings[%d] = %s, want %s (order %v)", i, stats[i].VideoID, w, want)
		}
	}
	if got := stats[1].PointsFromVoters; got != 2 {
		t.Errorf("C points from voters = %d, want 2", got)
	}
	if got := stats[2].PointsFromVoters; got != 1 {
		t.Errorf("A points from voters = %d, want 1", got)
	}
	if stats[1].TotalPoints != stats[2].TotalPoints {
		t.Fatalf("the tie this test is about vanished: C %d, A %d",
			stats[1].TotalPoints, stats[2].TotalPoints)
	}
}

// TestVotingStatsTieBreakByBestScore pins the tie-break under the voters one:
// two songs on the same total from the same number of voters are split by the
// highest single score each received, so 8+5 beats 7+6 — and the id, which
// would put the lower-scoring song first here, only breaks a full tie.
func TestVotingStatsTieBreakByBestScore(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	t.Cleanup(ts.Close)

	ids := []string{
		"AAAAAAAAAAA", "BBBBBBBBBBB", "CCCCCCCCCCC", "DDDDDDDDDDD", "EEEEEEEEEEE",
		"FFFFFFFFFFF", "GGGGGGGGGGG", "HHHHHHHHHHH", "IIIIIIIIIII", "JJJJJJJJJJJ",
	}
	key := strings.Join(ids, ",")
	created, err := st.CreateVoting(ctx, "Test", key, nil)
	if err != nil {
		t.Fatal(err)
	}
	code := created.Code
	song := func(id string) string {
		return `{"id":"` + id + `","artist":"","title":""}`
	}
	// The higher-peaking song gets the larger id, so only the best-score rule
	// can put it first.
	high, low := ids[2], ids[0]

	// Ala: C third (8) and A fourth (7).
	submit(t, ts, key, code,
		`{"voter":"Ala","code":"`+code+`","ranked":[`+
			song(ids[3])+`,`+song(ids[4])+`,`+song(high)+`,`+song(low)+`],"unranked":[]}`)
	// Bob: A sixth (5) and C seventh (4) — A 7+5 and C 8+4, both 12 from two.
	submit(t, ts, key, code,
		`{"voter":"Bob","code":"`+code+`","ranked":[`+
			song(ids[5])+`,`+song(ids[6])+`,`+song(ids[7])+`,`+song(ids[8])+`,`+song(ids[9])+`,`+
			song(low)+`,`+song(high)+`],"unranked":[]}`)

	stats, err := st.VotingStats(ctx, code)
	if err != nil {
		t.Fatal(err)
	}
	if stats[0].VideoID != high || stats[1].VideoID != low {
		t.Fatalf("standings start %s, %s; want %s, %s (order %v)",
			stats[0].VideoID, stats[1].VideoID, high, low, describeStats(stats))
	}
	if stats[0].TotalPoints != stats[1].TotalPoints ||
		stats[0].PointsFromVoters != stats[1].PointsFromVoters {
		t.Fatalf("the tie this test is about vanished: %+v vs %+v", stats[0], stats[1])
	}
	if stats[0].MaxPoints.Int64 != 8 || stats[1].MaxPoints.Int64 != 7 {
		t.Errorf("best scores = %v, %v; want 8, 7", stats[0].MaxPoints, stats[1].MaxPoints)
	}
}

// describeStats renders the standings order for a failure message.
func describeStats(stats []store.SongStats) []string {
	out := make([]string, 0, len(stats))
	for _, s := range stats {
		out = append(out, fmt.Sprintf("%s(%d pkt, %d gł., max %d)", s.VideoID, s.TotalPoints, s.PointsFromVoters, s.MaxPoints.Int64))
	}
	return out
}
