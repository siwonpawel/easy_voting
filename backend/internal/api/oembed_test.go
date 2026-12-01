package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"

	"sync/atomic"
	"testing"
	"time"

	"easy-voting/backend/internal/voting"
)

// newOEmbedMock returns an oEmbed endpoint that reports a Eurovision-marked
// {"author_name": "Artist <id>", "title": "Artist <id> - Title <id> | Eurovision"}
// for any video id, so the wizard's verification keeps the rows.
func newOEmbedMock(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/oembed", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		id := r.URL.Query().Get("url")
		if i := strings.LastIndex(id, "v="); i >= 0 {
			id = id[i+2:]
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"author_name": "Artist ` + id + `", "title": "Artist ` + id + ` - Title ` + id + ` | Eurovision"}`))
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, &hits
}

func TestPreviewPrefillsBareLink(t *testing.T) {
	mock, hits := newOEmbedMock(t)
	ts, _ := newTestServer(Config{OEmbedBaseURL: mock.URL})
	defer ts.Close()

	code, body := postWizard(t, ts, "/create/preview", wizardValues("Test", "https://www.youtube.com/watch?v=ChkJpnOgIwQ", "1234"))
	if code != http.StatusOK {
		t.Fatalf("preview status = %d, body = %s", code, body)
	}
	for _, want := range []string{
		`name="song_0_artist" value="Artist ChkJpnOgIwQ"`,
		`name="song_0_title" value="Title ChkJpnOgIwQ"`,
		`name="song_0_country" value=""`, // oEmbed cannot supply country/year
		`name="song_0_year" value=""`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview missing %q", want)
		}
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("oEmbed hits = %d, want 1", got)
	}
}

func TestPreviewDoesNotOverwriteParsedValues(t *testing.T) {
	mock, hits := newOEmbedMock(t)
	ts, _ := newTestServer(Config{OEmbedBaseURL: mock.URL})
	defer ts.Close()

	line := `1. Armenia 2014 - Aram MP3 "Not Alone" https://www.youtube.com/watch?v=ChkJpnOgIwQ`
	code, body := postWizard(t, ts, "/create/preview", wizardValues("Test", line, "1234"))
	if code != http.StatusOK {
		t.Fatalf("preview status = %d", code)
	}
	for _, want := range []string{
		`name="song_0_artist" value="Aram MP3"`,
		`name="song_0_title" value="Not Alone"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview missing %q (parsed values must survive)", want)
		}
	}
	if strings.Contains(body, "Nie udało się pobrać szczegółów z YouTube") {
		t.Error("fully parsed row must not carry an oEmbed warning")
	}
	// Verification looks up every pasted video, even fully parsed rows.
	if got := hits.Load(); got != 1 {
		t.Errorf("oEmbed hits = %d, want 1 (verification lookup)", got)
	}
}

func TestPreviewPrefillsOnlyEmptyField(t *testing.T) {
	mock, _ := newOEmbedMock(t)
	ts, _ := newTestServer(Config{OEmbedBaseURL: mock.URL})
	defer ts.Close()

	// Only a quoted title was parsed: artist must come from oEmbed, the
	// parsed title must survive untouched.
	line := `"Mój tytuł" https://youtu.be/c0kP074Mw0k`
	code, body := postWizard(t, ts, "/create/preview", wizardValues("Test", line, "1234"))
	if code != http.StatusOK {
		t.Fatalf("preview status = %d", code)
	}
	for _, want := range []string{
		`name="song_0_artist" value="Artist c0kP074Mw0k"`,
		`name="song_0_title" value="Mój tytuł"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview missing %q", want)
		}
	}
}

func TestPreviewOEmbedFailureIsGraceful(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(mock.Close)
	ts, _ := newTestServer(Config{OEmbedBaseURL: mock.URL})
	defer ts.Close()

	code, body := postWizard(t, ts, "/create/preview", wizardValues("Test", "https://www.youtube.com/watch?v=ChkJpnOgIwQ", "1234"))
	if code != http.StatusOK {
		t.Fatalf("preview status = %d", code)
	}
	// The lookup failed, so the song could not be verified: the row stays
	// (graceful, like the prefill) but carries an explicit warning.
	if !strings.Contains(body, "Nie udało się pobrać szczegółów z YouTube — utwór nie został zweryfikowany") {
		t.Error("preview missing the unverified-song warning")
	}
	for _, want := range []string{
		`name="song_0_artist" value=""`,
		`name="song_0_title" value=""`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview missing %q (fields should stay empty)", want)
		}
	}
}

func TestPreviewPrefillConcurrencyBound(t *testing.T) {
	var inflight, maxInflight atomic.Int64
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inflight.Add(1)
		for {
			old := maxInflight.Load()
			if cur <= old || maxInflight.CompareAndSwap(old, cur) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		inflight.Add(-1)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"author_name": "A", "title": "T | Eurovision"}`))
	}))
	t.Cleanup(mock.Close)
	ts, _ := newTestServer(Config{OEmbedBaseURL: mock.URL})
	defer ts.Close()

	var lines strings.Builder
	for i := 0; i < 20; i++ {
		id := strings.Repeat("a", 10) + string(rune('a'+i))
		lines.WriteString("https://youtu.be/" + id + "\n")
	}
	code, body := postWizard(t, ts, "/create/preview", wizardValues("Test", lines.String(), "1234"))
	if code != http.StatusOK {
		t.Fatalf("preview status = %d", code)
	}
	if got := maxInflight.Load(); got > 8 {
		t.Errorf("max concurrent oEmbed requests = %d, want <= 8", got)
	}
	if n := strings.Count(body, `name="song_`); n < 20*5 {
		t.Errorf("expected all 20 song rows in the preview, got %d field mentions", n)
	}
}

func TestOEmbedClientTimeout(t *testing.T) {
	// The mock never answers; it is released before the server closes so
	// httptest's Close (which waits for handlers) does not deadlock.
	release := make(chan struct{})
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	t.Cleanup(mock.Close)                // runs last (LIFO)
	t.Cleanup(func() { close(release) }) // runs first

	client := voting.NewOEmbedClient(mock.URL)
	client.Timeout = 50 * time.Millisecond

	start := time.Now()
	_, _, err := client.SongDetails(context.Background(), "ChkJpnOgIwQ")
	if err == nil {
		t.Fatal("expected a timeout error")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("timeout took %s, want a hard ~50ms cutoff", elapsed)
	}
}

// newOEmbedFixedMock returns an oEmbed endpoint answering a fixed
// author/title pair.
func newOEmbedFixedMock(t *testing.T, author, title string) *httptest.Server {
	t.Helper()
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"author_name": "` + author + `", "title": "` + title + `"}`))
	}))
	t.Cleanup(mock.Close)
	return mock
}

func TestPreviewPrefillsFromOEmbedTitleShape(t *testing.T) {
	mock := newOEmbedFixedMock(t,
		"Eurovision Song Contest",
		"Aram MP3 - Not Alone (Armenia) 2014 Eurovision Song Contest")
	ts, _ := newTestServer(Config{OEmbedBaseURL: mock.URL})
	defer ts.Close()

	code, body := postWizard(t, ts, "/create/preview", wizardValues("Test", "https://www.youtube.com/watch?v=ChkJpnOgIwQ", "1234"))
	if code != http.StatusOK {
		t.Fatalf("preview status = %d, body = %s", code, body)
	}
	for _, want := range []string{
		`name="song_0_artist" value="Aram MP3"`, // from the title shape, not the channel
		`name="song_0_title" value="Not Alone"`, // from the title shape
		`name="song_0_country" value="Armenia"`, // parsed from the parenthetical
		`name="song_0_year" value="2014"`,       // parsed from the title
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview missing %q", want)
		}
	}
}

func TestPreviewPrefillFallsBackWhenTitleUnparsable(t *testing.T) {
	// The title truncates to nothing (only a parenthetical + year), so the
	// heuristic gives up and the raw oEmbed values are used. The Eurovision
	// marker lives in the channel name, so verification still passes.
	mock := newOEmbedFixedMock(t, "Some Eurovision Channel", "(2014)")
	ts, _ := newTestServer(Config{OEmbedBaseURL: mock.URL})
	defer ts.Close()

	code, body := postWizard(t, ts, "/create/preview", wizardValues("Test", "https://youtu.be/c0kP074Mw0k", "1234"))
	if code != http.StatusOK {
		t.Fatalf("preview status = %d", code)
	}
	for _, want := range []string{
		`name="song_0_artist" value="Some Eurovision Channel"`,
		`name="song_0_title" value="(2014)"`,
		`name="song_0_country" value=""`,
		`name="song_0_year" value=""`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview missing %q", want)
		}
	}
}

func TestPreviewPrefillKeepsParsedCountryYear(t *testing.T) {
	// A line whose country/year/title were parsed (artist missing): oEmbed
	// fills only the artist; the parsed country/year/title must survive.
	mock := newOEmbedFixedMock(t,
		"Eurovision Song Contest",
		"Someone Else - Other Song (Serbia) 2015 Eurovision")
	ts, _ := newTestServer(Config{OEmbedBaseURL: mock.URL})
	defer ts.Close()

	line := `Polska 2025 - "GAJA" https://youtu.be/c0kP074Mw0k`
	code, body := postWizard(t, ts, "/create/preview", wizardValues("Test", line, "1234"))
	if code != http.StatusOK {
		t.Fatalf("preview status = %d, body = %s", code, body)
	}
	for _, want := range []string{
		`name="song_0_artist" value="Someone Else"`, // the only empty field, filled
		`name="song_0_title" value="GAJA"`,          // parsed line value kept
		`name="song_0_country" value="Polska"`,      // parsed line value kept
		`name="song_0_year" value="2025"`,           // parsed line value kept
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview missing %q", want)
		}
	}
}

// newOEmbedPerIDMock answers per video id: ids mapped to true get a
// Eurovision-marked title, the rest a plain music-video title.
func newOEmbedPerIDMock(t *testing.T, eurovision map[string]bool) *httptest.Server {
	t.Helper()
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("url")
		if i := strings.LastIndex(id, "v="); i >= 0 {
			id = id[i+2:]
		}
		title := "Artist - Song (Official Video)"
		if eurovision[id] {
			title = "Artist - Song (Eurovision 2025)"
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"author_name": "Artist", "title": "` + title + `"}`))
	}))
	t.Cleanup(mock.Close)
	return mock
}

func TestPreviewDropsNonEurovisionSongs(t *testing.T) {
	// aaaaaaaaaaa is a Eurovision upload, bbbbbbbbbbb is not.
	mock := newOEmbedPerIDMock(t, map[string]bool{"aaaaaaaaaaa": true, "bbbbbbbbbbb": false})
	ts, _ := newTestServer(Config{OEmbedBaseURL: mock.URL})
	defer ts.Close()

	videos := "https://youtu.be/aaaaaaaaaaa\nKotek https://youtu.be/bbbbbbbbbbb\n"
	code, body := postWizard(t, ts, "/create/preview", wizardValues("Test", videos, "1234"))
	if code != http.StatusOK {
		t.Fatalf("preview status = %d, body = %s", code, body)
	}
	for _, want := range []string{
		`name="song_0_id" value="aaaaaaaaaaa"`,
		"Pominięte wiersze",
		"Kotek https://youtu.be/bbbbbbbbbbb", // the original line shown
		"to nie wygląda na utwór z Eurowizji",
		"Pominięto 1 wiersz",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview missing %q", want)
		}
	}
	if strings.Contains(body, "song_1_id") {
		t.Error("the non-Eurovision song must not appear as a review row")
	}
}

func TestPreviewAllNonEurovisionIsRejected(t *testing.T) {
	mock := newOEmbedFixedMock(t, "Artist", "Artist - Song (Official Video)")
	ts, _ := newTestServer(Config{OEmbedBaseURL: mock.URL})
	defer ts.Close()

	code, body := postWizard(t, ts, "/create/preview", wizardValues("Test", "https://youtu.be/bbbbbbbbbbb", "1234"))
	if code != http.StatusBadRequest {
		t.Fatalf("preview status = %d, body = %s", code, body)
	}
	if !strings.Contains(body, "Żaden wiersz nie jest potwierdzonym utworem z Eurowizji.") {
		t.Error("preview missing the all-dropped error")
	}
}

func TestPersistRejectsNonEurovisionSong(t *testing.T) {
	ctx := context.Background()
	mock := newOEmbedFixedMock(t, "Artist", "Artist - Song (Official Video)")
	ts, st := newTestServer(Config{OEmbedBaseURL: mock.URL})
	defer ts.Close()

	vals := wizardValues("Test", "https://youtu.be/bbbbbbbbbbb", "1234")
	vals.Set("songcount", "1")
	vals.Set("song_0_id", "bbbbbbbbbbb")
	vals.Set("song_0_country", "Polska")
	vals.Set("song_0_year", "2025")
	vals.Set("song_0_artist", "Artist")
	vals.Set("song_0_title", "Song")

	code, body := postWizard(t, ts, "/create/persist", vals)
	if code != http.StatusBadRequest {
		t.Fatalf("persist status = %d, body = %s", code, body)
	}
	if !strings.Contains(body, "nie wygląda na utwór z Eurowizji") {
		t.Error("persist missing the non-Eurovision rejection")
	}
	votings, _ := st.ListAllVotings(ctx)
	if len(votings) != 0 {
		t.Errorf("votings = %d, want 0", len(votings))
	}
}

func TestPersistAcceptsVerifiedEurovisionSong(t *testing.T) {
	mock := newOEmbedFixedMock(t,
		"Eurovision Song Contest",
		"Justyna Steczkowska - GAJA (Polska) Eurowizja 2025")
	ts, st := newTestServer(Config{OEmbedBaseURL: mock.URL})
	defer ts.Close()

	vals := wizardValues("Test", "https://youtu.be/eg5RtEX1zJ0", "1234")
	vals.Set("songcount", "1")
	vals.Set("song_0_id", "eg5RtEX1zJ0")
	vals.Set("song_0_country", "Polska")
	vals.Set("song_0_year", "2025")
	vals.Set("song_0_artist", "Justyna Steczkowska")
	vals.Set("song_0_title", "GAJA")

	code, body := postWizard(t, ts, "/create/persist", vals)
	if code != http.StatusOK {
		t.Fatalf("persist status = %d, body = %s", code, body)
	}
	if !strings.Contains(body, "Głosowanie utworzone") {
		t.Error("success page missing")
	}
	ctx := context.Background()
	votings, _ := st.ListAllVotings(ctx)
	if len(votings) != 1 {
		t.Fatalf("votings = %d, want 1", len(votings))
	}
	if votings[0].VideoIDs != "eg5RtEX1zJ0" {
		t.Errorf("created voting songs = %q, want eg5RtEX1zJ0", votings[0].VideoIDs)
	}
}

// A bare link whose video title has no country annotation: the review step
// shows the thumbnail and the raw YouTube title so the organizer recognises
// the video without opening YouTube, and asks for the country to be picked.
func TestPreviewShowsVideoTitleAndThumbnail(t *testing.T) {
	// The real title of https://www.youtube.com/watch?v=8uk64V9h0Ko.
	title := "Teya & Salena - Who The Hell Is Edgar? (LIVE) | Austria | Grand Final | Eurovision 2023"
	mock := newOEmbedFixedMock(t, "Eurovision Song Contest", title)
	ts, _ := newTestServer(Config{OEmbedBaseURL: mock.URL})
	defer ts.Close()

	code, body := postWizard(t, ts, "/create/preview",
		wizardValues("Test", "https://www.youtube.com/watch?v=8uk64V9h0Ko", "1234"))
	if code != http.StatusOK {
		t.Fatalf("preview status = %d, body = %s", code, body)
	}
	for _, want := range []string{
		`src="https://i.ytimg.com/vi/8uk64V9h0Ko/hqdefault.jpg"`,
		`name="song_0_videotitle" value="Teya &amp; Salena - Who The Hell Is Edgar? (LIVE) | Austria | Grand Final | Eurovision 2023"`,
		`name="song_0_artist" value="Teya &amp; Salena"`,
		`name="song_0_title" value="Who The Hell Is Edgar?"`,
		`name="song_0_year" value="2023"`,
		"Nie rozpoznano kraju",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview missing %q", want)
		}
	}
	if strings.Contains(body, "utwór nie został zweryfikowany") {
		t.Error("a successful lookup must not be reported as unverified")
	}
}

// The country field offers the contest country list as suggestions, and a
// country recognised from the line is neither warned about nor lost.
func TestPreviewOffersCountrySuggestions(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	line := "Polska 2025 - Justyna Steczkowska - GAJA eg5RtEX1zJ0\nhttps://youtu.be/c0kP074Mw0k"
	code, body := postWizard(t, ts, "/create/preview", wizardValues("Test", line, "1234"))
	if code != http.StatusOK {
		t.Fatalf("preview status = %d, body = %s", code, body)
	}
	for _, want := range []string{
		`list="country-options"`,
		`<datalist id="country-options">`,
		`<option value="Polska"></option>`,
		`name="song_0_country" value="Polska"`,
		`name="song_1_country" value=""`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview missing %q", want)
		}
	}
	// Only the row without a country asks for a pick.
	if got := strings.Count(body, "Nie rozpoznano kraju"); got != 1 {
		t.Errorf("missing-country hints = %d, want 1", got)
	}
}

// A country and year that came from the video title take part in the
// one-song-per-(country, year) check, so the paste is flagged at review.
func TestPreviewWarnsDuplicateFromVideoTitle(t *testing.T) {
	mock := newOEmbedFixedMock(t, "Eurovision Song Contest",
		"Justyna Steczkowska - GAJA (Polska) 2025 | Eurovision")
	ts, _ := newTestServer(Config{OEmbedBaseURL: mock.URL})
	defer ts.Close()

	line := "https://youtu.be/aaaaaaaaaaa\nhttps://youtu.be/bbbbbbbbbbb"
	code, body := postWizard(t, ts, "/create/preview", wizardValues("Test", line, "1234"))
	if code != http.StatusOK {
		t.Fatalf("preview status = %d, body = %s", code, body)
	}
	if !strings.Contains(body, "drugi utwór z krajem Polska (2025)") {
		t.Errorf("preview missing the duplicate country/year warning: %s", body)
	}
	for _, want := range []string{
		`name="song_0_country" value="Polska"`,
		`name="song_1_country" value="Polska"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview missing %q", want)
		}
	}
	if strings.Contains(body, "Nie rozpoznano kraju") {
		t.Error("a country derived from the video title must not be reported as missing")
	}
}
