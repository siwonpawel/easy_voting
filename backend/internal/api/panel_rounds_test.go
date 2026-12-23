package api

import (
	"strings"
	"testing"

	"easy-voting/backend/internal/store"
)

// roundTestData has a four-song starting order A, B, C, D and two votes whose
// places are easy to follow: C wins the first vote, A the cumulative result.
func roundTestData() ([]store.VotingSong, []store.Submission) {
	pos := func(p int) *int { return &p }
	year := func(y int) *int { return &y }
	// Deliberately out of order: the helper must sort by Position.
	catalog := []store.VotingSong{
		{VideoID: "C", Position: 3, Country: "Polska", Year: year(2025), Artist: "Art", Title: "C"},
		{VideoID: "A", Position: 1, Country: "Armenia", Year: year(2014), Artist: "Art", Title: "A"},
		{VideoID: "D", Position: 4},
		{VideoID: "B", Position: 2},
	}
	subs := []store.Submission{
		{ID: 1, Voter: "Ala", Votes: []store.SongVote{
			{VideoID: "C", Position: pos(1), Points: 12},
			{VideoID: "A", Position: pos(2), Points: 10},
			{VideoID: "B", Position: nil, Points: 0},
			{VideoID: "D", Position: nil, Points: 0},
		}},
		{ID: 2, Voter: "Bob", Votes: []store.SongVote{
			{VideoID: "A", Position: pos(1), Points: 12},
			{VideoID: "B", Position: pos(2), Points: 10},
			{VideoID: "C", Position: nil, Points: 0},
			{VideoID: "D", Position: nil, Points: 0},
		}},
	}
	return catalog, subs
}

// TestRoundStandingsCatalogOrderAndMovement pins the replay: the first
// snapshot moves songs relative to the voting's catalog order, later snapshots
// relative to the previous snapshot.
func TestRoundStandingsCatalogOrderAndMovement(t *testing.T) {
	catalog, subs := roundTestData()
	songs, rounds := roundStandings(catalog, subs)
	if len(rounds) != 2 {
		t.Fatalf("rounds = %d, want 2", len(rounds))
	}
	if len(songs) != 4 || songs[0].VideoID != "A" || songs[2].VideoID != "C" {
		t.Fatalf("starting order = %+v", songs)
	}

	type wantRow struct {
		id     string
		place  int
		move   int
		points int
	}
	check := func(label string, got []roundStanding, want []wantRow) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: rows = %d, want %d", label, len(got), len(want))
		}
		for i, w := range want {
			g := got[i]
			if g.VideoID != w.id || g.Place != w.place || g.Move != w.move || g.Points != w.points {
				t.Errorf("%s row %d = %+v, want %+v", label, i, g, w)
			}
		}
	}

	// After vote 1: C climbs 3→1 (+2), A drops 1→2 (-1), B drops 2→3 (-1)
	// and D stays 4th.
	check("round 1", rounds[0], []wantRow{
		{"C", 1, 2, 12},
		{"A", 2, -1, 10},
		{"B", 3, -1, 0},
		{"D", 4, 0, 0},
	})
	// After vote 2: A 22, C 12, B 10, D 0; A climbs 2→1 (+1), C drops 1→2.
	check("round 2", rounds[1], []wantRow{
		{"A", 1, 1, 22},
		{"C", 2, -1, 12},
		{"B", 3, 0, 10},
		{"D", 4, 0, 0},
	})
	if got := rounds[0][0].Label; got != "Polska 2025 — Art – C" {
		t.Errorf("first label = %q, want the catalog label", got)
	}
	if got := songs[2].CompactLabel; got != "Polska 2025" {
		t.Errorf("compact label = %q, want Polska 2025", got)
	}
}

// TestRoundStandingsTieBreak pins the cumulative standings' tie-break to the
// same rules as the final standings: points, then scoring voters, then best
// single score, then video id.
func TestRoundStandingsTieBreak(t *testing.T) {
	pos := func(p int) *int { return &p }
	catalog := []store.VotingSong{
		{VideoID: "A", Position: 1},
		{VideoID: "B", Position: 2},
		{VideoID: "C", Position: 3},
		{VideoID: "D", Position: 4},
		{VideoID: "E", Position: 5},
	}
	subs := []store.Submission{
		{ID: 1, Votes: []store.SongVote{
			{VideoID: "D", Position: pos(1), Points: 12},
			{VideoID: "C", Position: pos(3), Points: 8},
			{VideoID: "B", Position: pos(5), Points: 7},
		}},
		{ID: 2, Votes: []store.SongVote{
			{VideoID: "A", Position: pos(1), Points: 12},
			{VideoID: "B", Position: pos(7), Points: 5},
			{VideoID: "C", Position: pos(8), Points: 4},
		}},
	}

	_, rounds := roundStandings(catalog, subs)
	got := rounds[1]
	want := []string{"C", "B", "A", "D", "E"}
	if len(got) != len(want) {
		t.Fatalf("rows = %d, want %d", len(got), len(want))
	}
	for i, id := range want {
		if got[i].VideoID != id {
			t.Fatalf("standings[%d] = %s, want %s (order %v)", i, got[i].VideoID, id, standingsIDs(got))
		}
	}
}

func standingsIDs(rows []roundStanding) []string {
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.VideoID)
	}
	return out
}

// TestRoundsChartGeometryAndTooltips checks the bump chart itself: the Start
// column, one point per vote, final-order labels and exact tooltips.
func TestRoundsChartGeometryAndTooltips(t *testing.T) {
	catalog, subs := roundTestData()
	songs, rounds := roundStandings(catalog, subs)
	chart := buildRoundsChart(songs, rounds)
	if chart == nil {
		t.Fatal("no chart")
	}
	if chart.Width != 484 || chart.Height != 154 {
		t.Errorf("chart size = %dx%d, want 484x154", chart.Width, chart.Height)
	}
	if len(chart.Axis) != 3 || chart.Axis[0].Label != "Start" ||
		chart.Axis[1].Label != "1" || chart.Axis[2].Label != "2" {
		t.Errorf("axis = %+v", chart.Axis)
	}
	if len(chart.Grid) != 4 {
		t.Errorf("grid lines = %d, want 4", len(chart.Grid))
	}
	if len(chart.Songs) != 4 {
		t.Fatalf("songs = %d, want 4", len(chart.Songs))
	}

	a := chart.Songs[0]
	if a.VideoID != "A" || a.Label != "Armenia 2014" {
		t.Fatalf("first final song = %+v", a)
	}
	if a.Path != "42,32 138,58 234,32" {
		t.Errorf("A path = %q", a.Path)
	}
	if a.LabelX != 246 || a.LabelY != 36 {
		t.Errorf("A label position = (%d,%d), want (246,36)", a.LabelX, a.LabelY)
	}
	wantTooltips := []string{
		"Armenia 2014 — Art – A — Start: 1. miejsce",
		"Armenia 2014 — Art – A — Po głosie 1: 2. miejsce, 10 pkt",
		"Armenia 2014 — Art – A — Po głosie 2: 1. miejsce, 22 pkt",
	}
	for i, want := range wantTooltips {
		if a.Points[i].Tooltip != want {
			t.Errorf("A point %d tooltip = %q, want %q", i, a.Points[i].Tooltip, want)
		}
	}
	if c := chart.Songs[1]; c.VideoID != "C" || c.Path != "42,84 138,32 234,58" {
		t.Errorf("C line = %+v", c)
	}
}

// TestStatsPanelShowsRoundsChart checks the rendered panel: ballots stay in
// "Głosy", while their standings are replaced by one interactive bump chart.
func TestStatsPanelShowsRoundsChart(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	v := createVotingWithPIN(t, st, "Rundy", statsKey, "1234")

	submit(t, ts, statsKey, v.Code,
		`{"voter":"Ala","code":"`+v.Code+`","ranked":[`+
			`{"id":"`+idC+`","artist":"","title":""},{"id":"`+idA+`","artist":"","title":""}],`+
			`"unranked":[{"id":"`+idB+`","artist":"","title":""},{"id":"`+idD+`","artist":"","title":""}]}`)
	submit(t, ts, statsKey, v.Code,
		`{"voter":"Bob","code":"`+v.Code+`","ranked":[`+
			`{"id":"`+idA+`","artist":"","title":""},{"id":"`+idB+`","artist":"","title":""}],`+
			`"unranked":[{"id":"`+idC+`","artist":"","title":""},{"id":"`+idD+`","artist":"","title":""}]}`)

	cookie := statsLogin(t, ts, v.Code, "1234")
	code, body, _ := getWithCookie(t, ts, "/stats/"+v.Code, cookie)
	if code != 200 {
		t.Fatalf("panel status = %d", code)
	}
	for _, want := range []string{
		"Głos 1/2",
		"Głos 2/2",
		"Zmiany miejsc",
		`class="rounds-chart"`,
		`class="song" tabindex="0"`,
		"<polyline",
		idC + " — Start: 3. miejsce",
		idA + " — Po głosie 2: 1. miejsce, 22 pkt",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("panel missing %q", want)
		}
	}
	for _, unwanted := range []string{"Stan po tym głosie", "round-standings", "[+2]"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("panel still has per-vote table marker %q", unwanted)
		}
	}
}
