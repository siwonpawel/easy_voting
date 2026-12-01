package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"easy-voting/backend/internal/store"
	"easy-voting/backend/internal/voting"
)

// createViaForm posts the dashboard create form and returns the response.
func createViaForm(t *testing.T, ts *httptest.Server, title, videos, deadline string) (int, string) {
	t.Helper()
	code, body, _ := postFormAuth(t, ts, "/dashboard/votings", "admin", "secret", url.Values{
		"title":    {title},
		"videos":   {videos},
		"deadline": {deadline},
	})
	return code, body
}

// TestCreateVotingStructuredLines covers the Google-Form-style "Filmy"
// textarea: one line per song with metadata, parsed before creation.

func ptr(y int) *int { return &y }

func sameYear(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// TestCreateVotingWarningsAndErrors covers per-line outcomes.

// TestDashboardRendersLabels verifies the normalized label in the stats
// tables, podium and distribution rows, with the video id still linked.

// TestTotalsAndHistoryIncludeCountryYear verifies the additive JSON fields.
func TestTotalsAndHistoryIncludeCountryYear(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	videos := "1. Armenia 2014 - Aram MP3 \"Not Alone\" https://www.youtube.com/watch?v=ChkJpnOgIwQ\n" +
		"Polska 2025 - Justyna Steczkowska - GAJA eg5RtEX1zJ0\n"
	// Create via the fake store with the same parsing as the form.
	lines := strings.Split(strings.TrimSpace(videos), "\n")
	songs := []store.NewSong{}
	for _, line := range lines {
		parsed := voting.ParseSongLine(line)
		songs = append(songs, store.NewSong{
			VideoID: parsed.VideoID, Country: parsed.Country, Year: parsed.Year,
			Artist: parsed.Artist, Title: parsed.Title,
		})
	}
	created, err := st.CreateVotingWithSongs(context.Background(), "Półfinał", songs, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	key := "ChkJpnOgIwQ,eg5RtEX1zJ0"
	postJSON(t, ts, "/api/votings/"+key+"/submissions",
		`{"voter":"Ala","code":"`+created.Code+`","ranked":[{"id":"ChkJpnOgIwQ","artist":"A","title":"T"},{"id":"eg5RtEX1zJ0","artist":"B","title":"U"}],"unranked":[]}`)

	// Totals carry country/year per song (additive; existing fields intact).
	_, body, _ := get(t, ts, "/api/votings/"+key+"/totals")
	var totals struct {
		Totals []struct {
			ID      string `json:"id"`
			Artist  string `json:"artist"`
			Title   string `json:"title"`
			Country string `json:"country"`
			Year    *int   `json:"year"`
			Points  int    `json:"points"`
		} `json:"totals"`
	}
	if err := json.Unmarshal([]byte(body), &totals); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, body)
	}
	if len(totals.Totals) != 2 {
		t.Fatalf("totals = %s", body)
	}
	if totals.Totals[0].Country != "Armenia" || totals.Totals[0].Year == nil || *totals.Totals[0].Year != 2014 {
		t.Errorf("totals[0] country/year = %+v", totals.Totals[0])
	}
	// The names come from the voting's catalog, never from the submission:
	// the voter's own artist/title ("A"/"T") are not stored anymore.
	if totals.Totals[0].Artist != "Aram MP3" || totals.Totals[0].Title != "Not Alone" || totals.Totals[0].Points != 12 {
		t.Errorf("totals[0] names wrong: %+v", totals.Totals[0])
	}

	// Voter history carries country/year per ranked/unranked entry.
	_, body, _ = get(t, ts, "/api/votings/"+key+"/voters/Ala")
	var hist struct {
		Submissions []struct {
			Ranked []struct {
				ID      string `json:"id"`
				Artist  string `json:"artist"`
				Title   string `json:"title"`
				Country string `json:"country"`
				Year    *int   `json:"year"`
				Points  int    `json:"points"`
			} `json:"ranked"`
		} `json:"submissions"`
	}
	if err := json.Unmarshal([]byte(body), &hist); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, body)
	}
	if len(hist.Submissions) != 1 || len(hist.Submissions[0].Ranked) != 2 {
		t.Fatalf("history = %s", body)
	}
	if hist.Submissions[0].Ranked[0].Country != "Armenia" ||
		hist.Submissions[0].Ranked[1].Country != "Polska" || *hist.Submissions[0].Ranked[1].Year != 2025 {
		t.Errorf("history country/year wrong: %s", body)
	}
	if hist.Submissions[0].Ranked[0].Artist != "Aram MP3" || hist.Submissions[0].Ranked[0].Title != "Not Alone" {
		t.Errorf("history artist/title not from the catalog: %s", body)
	}
}

// TestMeRendersNormalizedLabels verifies /me uses the catalog labels.
func TestMeRendersNormalizedLabels(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	lines := strings.Split(strings.TrimSpace(
		"1. Armenia 2014 - Aram MP3 \"Not Alone\" https://www.youtube.com/watch?v=ChkJpnOgIwQ\n"+
			"Polska 2025 - Justyna Steczkowska - GAJA eg5RtEX1zJ0"), "\n")
	songs := []store.NewSong{}
	for _, line := range lines {
		parsed := voting.ParseSongLine(line)
		songs = append(songs, store.NewSong{
			VideoID: parsed.VideoID, Country: parsed.Country, Year: parsed.Year,
			Artist: parsed.Artist, Title: parsed.Title,
		})
	}
	created, err := st.CreateVotingWithSongs(context.Background(), "Półfinał", songs, "", nil)
	if err != nil {
		t.Fatal(err)
	}

	submitWithAccount(t, ts, "ChkJpnOgIwQ,eg5RtEX1zJ0", "ola.n", "1234", "Ola", "ChkJpnOgIwQ")

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/me", nil)
	req.SetBasicAuth("ola.n", "1234")
	code, body, _ := doRequest(t, ts, req)
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if !strings.Contains(body, "Armenia 2014 — Aram MP3 – Not Alone") {
		t.Errorf("/me missing the normalized label:\n%s", body)
	}
	if !strings.Contains(body, "12 pkt") {
		t.Errorf("/me missing the points line")
	}
	_ = created
}

// TestFallbackLabelForBareSongs: songs without metadata render as the id.
