package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"easy-voting/backend/internal/store"
)

// wizardVideos is a mixed bulk paste: structured, bare, garbage and no-link.
const wizardVideos = "1. Armenia 2014 - Aram MP3 \"Not Alone\" https://www.youtube.com/watch?v=ChkJpnOgIwQ\n" +
	"Polska 2025 - Justyna Steczkowska - GAJA eg5RtEX1zJ0\n" +
	"cokolwiek dziwnego https://youtu.be/c0kP074Mw0k\n" +
	"tekst bez linku\n"

// postWizard posts a form-encoded body to the wizard (public, no auth).
func postWizard(t *testing.T, ts *httptest.Server, path string, vals url.Values) (int, string) {
	t.Helper()
	code, body, _ := postFormAuth(t, ts, path, "", "", vals)
	return code, body
}

func wizardValues(title, videos, pin string) url.Values {
	return url.Values{
		"title":  {title},
		"videos": {videos},
		"pin":    {pin},
		"pin2":   {pin},
	}
}

// createVotingWithPIN creates a voting in the fake store with a stats PIN.
func createVotingWithPIN(t *testing.T, st *memStore, title, videos, pin string) store.Voting {
	t.Helper()
	songs := []store.NewSong{}
	for _, id := range strings.Split(videos, ",") {
		songs = append(songs, store.NewSong{VideoID: id})
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pin), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	v, err := st.CreateVotingWithSongs(context.Background(), title, songs, string(hash), nil)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestWizardStep1AndPreview(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	// Step 1 renders the guided form.
	code, body, _ := get(t, ts, "/create")
	if code != http.StatusOK {
		t.Fatalf("GET /create status = %d", code)
	}
	for _, want := range []string{"Nowe głosowanie", "Filmy", "Powtórz PIN", "Armenia 2014"} {
		if !strings.Contains(body, want) {
			t.Errorf("step 1 missing %q", want)
		}
	}

	// Step 2 renders the parsed rows as editable inputs, warnings and the
	// dropped lines, with both buttons and the original textarea carried.
	code, body = postWizard(t, ts, "/create/preview", wizardValues("Test", wizardVideos, "1234"))
	if code != http.StatusOK {
		t.Fatalf("preview status = %d", code)
	}
	for _, want := range []string{
		"Sprawdź utwory",
		`name="song_0_id" value="ChkJpnOgIwQ"`,
		`name="song_0_country" value="Armenia"`,
		`name="song_0_year" value="2014"`,
		`name="song_0_artist" value="Aram MP3"`,
		`name="song_0_title" value="Not Alone"`,
		`name="song_1_country" value="Polska"`,
		"nie rozpoznano opisu", // per-line warning for the garbage line
		"tekst bez linku",      // dropped line shown
		`formaction="/create"`,
		`formaction="/create/persist"`,
		`name="videos"`, // original textarea carried back
		`name="pin"`,    // PIN carried (hidden)
		`name="pin2"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview missing %q", want)
		}
	}
}

func TestWizardPersistWithEdits(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()

	_, _ = postWizard(t, ts, "/create/preview", wizardValues("Półfinał 1", wizardVideos, "2468"))

	vals := wizardValues("Półfinał 1", wizardVideos, "2468")
	vals.Set("songcount", "3")
	// The organizer fixes the misparsed garbage line's metadata by hand.
	vals.Set("song_0_id", "ChkJpnOgIwQ")
	vals.Set("song_0_country", "Armenia") // unchanged
	vals.Set("song_0_year", "2014")
	vals.Set("song_0_artist", "Aram MP3")
	vals.Set("song_0_title", "Not Alone")
	vals.Set("song_1_id", "eg5RtEX1zJ0")
	vals.Set("song_1_country", "Polska")
	vals.Set("song_1_year", "2025")
	vals.Set("song_1_artist", "Justyna Steczkowska")
	vals.Set("song_1_title", "GAJA")
	vals.Set("song_2_id", "c0kP074Mw0k")
	vals.Set("song_2_country", "Wielka Brytania") // fixed by hand
	vals.Set("song_2_year", "2024")
	vals.Set("song_2_artist", "Example")
	vals.Set("song_2_title", "Fixed Title")

	code, body := postWizard(t, ts, "/create/persist", vals)
	if code != http.StatusOK {
		t.Fatalf("persist status = %d, body = %s", code, body)
	}
	// The success page shows the code and both links.
	if !strings.Contains(body, "Głosowanie utworzone") {
		t.Errorf("success page missing")
	}
	votings, _ := st.ListAllVotings(ctx)
	if len(votings) != 1 {
		t.Fatalf("votings = %d", len(votings))
	}
	v := votings[0]
	if !strings.Contains(body, v.Code) || !strings.Contains(body, "/stats/"+v.Code) || !strings.Contains(body, "/v/"+v.Code) {
		t.Errorf("success page missing code/links")
	}
	if v.PinHash == "" || bcrypt.CompareHashAndPassword([]byte(v.PinHash), []byte("2468")) != nil {
		t.Errorf("pin hash not stored or does not verify")
	}
	catalog, _ := st.ListSongs(ctx, v.Code)
	if len(catalog) != 3 {
		t.Fatalf("catalog = %d, want 3", len(catalog))
	}
	if catalog[2].Country != "Wielka Brytania" || catalog[2].Year == nil || *catalog[2].Year != 2024 ||
		catalog[2].Artist != "Example" || catalog[2].Title != "Fixed Title" {
		t.Errorf("edited row not persisted: %+v", catalog[2])
	}
	// The original garbage-line warning values did not leak in.
	if catalog[0].Country != "Armenia" || catalog[1].Title != "GAJA" {
		t.Errorf("parsed rows changed: %+v", catalog)
	}
}

func TestWizardValidation(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	tests := []struct {
		name    string
		vals    url.Values
		wantErr string
	}{
		{"missing title", url.Values{"videos": {"https://youtu.be/eg5RtEX1zJ0"}, "pin": {"1234"}, "pin2": {"1234"}}, "Podaj tytuł głosowania."},
		{"pin too short", wizardValues("T", "https://youtu.be/eg5RtEX1zJ0", "12"), "PIN musi mieć od 4 do 8 cyfr."},
		{"pin mismatch", func() url.Values {
			v := wizardValues("T", "https://youtu.be/eg5RtEX1zJ0", "1234")
			v.Set("pin2", "9999")
			return v
		}(), "PIN-y nie są identyczne."},
		{"no valid lines", wizardValues("T", "sam tekst bez linku", "1234"), "Żaden wiersz nie zawiera linku do YouTube."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, body := postWizard(t, ts, "/create/preview", tt.vals)
			if code != http.StatusBadRequest {
				t.Fatalf("status = %d", code)
			}
			if !strings.Contains(body, tt.wantErr) {
				t.Errorf("body missing %q", tt.wantErr)
			}
			// Step 1 re-rendered with the entered values kept.
			if !strings.Contains(body, `name="title"`) || !strings.Contains(body, "Nowe głosowanie") {
				t.Errorf("not re-rendered as step 1")
			}
		})
	}
}

func TestWizardPersistDuplicateRejected(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	vals := wizardValues("T", "https://youtu.be/eg5RtEX1zJ0", "1234")
	vals.Set("songcount", "2")
	for i, id := range []string{"eg5RtEX1zJ0", "eg5RtEX1zJ0"} {
		vals.Set("song_"+itoa2(i)+"_id", id)
		vals.Set("song_"+itoa2(i)+"_country", "")
		vals.Set("song_"+itoa2(i)+"_year", "")
		vals.Set("song_"+itoa2(i)+"_artist", "")
		vals.Set("song_"+itoa2(i)+"_title", "")
	}
	code, body := postWizard(t, ts, "/create/persist", vals)
	if code != http.StatusBadRequest {
		t.Fatalf("status = %d", code)
	}
	if !strings.Contains(body, "Duplikat utworu") {
		t.Errorf("body = %s", body)
	}
	if votings, _ := st.ListAllVotings(context.Background()); len(votings) != 0 {
		t.Errorf("voting persisted anyway")
	}
}

func itoa2(n int) string { return string(rune('0' + n)) }

func TestDashboardRemoved(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()
	for _, path := range []string{"/dashboard", "/dashboard/votings"} {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+path, nil)
		if path == "/dashboard" {
			req.Method = http.MethodGet
		}
		code, _, _ := doRequest(t, ts, req)
		if code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", path, code)
		}
	}
}

func TestStatsPanelAuth(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	v := createVotingWithPIN(t, st, "Półfinał 1", "aaaaaaaaaaa,bbbbbbbbbbb", "1234")

	// No PIN -> 401 with the stats realm.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/stats/"+v.Code, nil)
	code, _, hdr := doRequest(t, ts, req)
	if code != http.StatusUnauthorized {
		t.Errorf("no creds: status = %d", code)
	}
	if got := hdr.Get("WWW-Authenticate"); got != `Basic realm="easy-voting-stats"` {
		t.Errorf("WWW-Authenticate = %q", got)
	}
	// Wrong PIN -> 401 (the username part is ignored: "anything:wrong").
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/stats/"+v.Code, nil)
	req.SetBasicAuth("anything", "0000")
	code, _, _ = doRequest(t, ts, req)
	if code != http.StatusUnauthorized {
		t.Errorf("wrong pin: status = %d", code)
	}
	// Right PIN -> 200 (any username).
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/stats/"+v.Code, nil)
	req.SetBasicAuth("x", "1234")
	if code, _, _ = doRequest(t, ts, req); code != http.StatusOK {
		t.Errorf("right pin: status = %d", code)
	}
	// Unknown code -> 404.
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/stats/nope1234", nil)
	req.SetBasicAuth("x", "1234")
	if code, _, _ = doRequest(t, ts, req); code != http.StatusNotFound {
		t.Errorf("unknown code: status = %d", code)
	}
	// Legacy voting without a PIN -> 404.
	legacy, _ := st.CreateVoting(context.Background(), "Stare", "ccccccccccc", nil)
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/stats/"+legacy.Code, nil)
	req.SetBasicAuth("x", "1234")
	if code, _, _ = doRequest(t, ts, req); code != http.StatusNotFound {
		t.Errorf("no-pin voting: status = %d, want 404", code)
	}
}

func TestStatsPanelRenders(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	songs := []store.NewSong{
		{VideoID: "ChkJpnOgIwQ", Country: "Armenia", Year: 2014, Artist: "Aram MP3", Title: "Not Alone"},
		{VideoID: "eg5RtEX1zJ0", Country: "Polska", Year: 2025, Artist: "Justyna Steczkowska", Title: "GAJA"},
	}
	hash, _ := bcrypt.GenerateFromPassword([]byte("1234"), bcrypt.MinCost)
	v, err := st.CreateVotingWithSongs(context.Background(), "Półfinał 1", songs, string(hash), nil)
	if err != nil {
		t.Fatal(err)
	}

	// A vote with an account so the "(user: …)" marker shows up.
	submitWithAccount(t, ts, "ChkJpnOgIwQ,eg5RtEX1zJ0", "ola.n", "1234", "Ola", "ChkJpnOgIwQ")

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/stats/"+v.Code, nil)
	req.SetBasicAuth("x", "1234")
	code, body, _ := doRequest(t, ts, req)
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	for _, want := range []string{
		"Półfinał 1",
		"Liczba głosów: 1",
		"Top 3",
		"Wyniki",
		"Statystyki utworów",
		"Rozkład punktów",
		"Głosy",
		"Armenia 2014 — Aram MP3 – Not Alone",
		"Polska 2025 — Justyna Steczkowska – GAJA",
		"(user: ola.n)",
		`action="/stats/` + v.Code + `/delete"`,
		"Usuń głosowanie",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("panel missing %q", want)
		}
	}
}

func TestStatsPanelDeleteFlow(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()
	v := createVotingWithPIN(t, st, "Do usunięcia", "aaaaaaaaaaa,bbbbbbbbbbb", "1234")
	key := "aaaaaaaaaaa,bbbbbbbbbbb"

	// A submission survives the delete (its voting_code goes NULL).
	postJSON(t, ts, "/api/votings/"+key+"/submissions",
		`{"voter":"Ala","code":"`+v.Code+`","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`)

	// The delete ask requires the PIN.
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/stats/"+v.Code+"/delete", nil)
	code, _, hdr := doRequest(t, ts, req)
	if code != http.StatusUnauthorized || hdr.Get("WWW-Authenticate") != `Basic realm="easy-voting-stats"` {
		t.Fatalf("unauthenticated delete: code=%d hdr=%q", code, hdr.Get("WWW-Authenticate"))
	}

	// With the PIN it renders the confirmation page (nothing deleted yet).
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/stats/"+v.Code+"/delete", nil)
	req.SetBasicAuth("x", "1234")
	code, body, _ := doRequest(t, ts, req)
	if code != http.StatusOK || !strings.Contains(body, "Czy na pewno usunąć") ||
		!strings.Contains(body, "TAK, usuń") || !strings.Contains(body, "Anuluj") {
		t.Fatalf("confirm page wrong: code=%d body=%s", code, body)
	}
	if votings, _ := st.ListAllVotings(ctx); len(votings) != 1 {
		t.Fatalf("deleted before confirmation")
	}

	// Confirm performs the deletion.
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/stats/"+v.Code+"/delete/confirm", nil)
	req.SetBasicAuth("x", "1234")
	code, body, _ = doRequest(t, ts, req)
	if code != http.StatusOK || !strings.Contains(body, "Głosowanie usunięte") {
		t.Fatalf("confirm failed: code=%d body=%s", code, body)
	}
	if votings, _ := st.ListAllVotings(ctx); len(votings) != 0 {
		t.Errorf("voting still present")
	}
	if subs, _ := st.ListSubmissions(ctx, key); len(subs) != 1 {
		t.Errorf("submissions were removed by the voting delete: %d left", len(subs))
	}
	if _, err := st.GetVoting(ctx, v.Code); err == nil {
		t.Errorf("voting still resolvable")
	}
}

func TestStatsAndCreateWorkAlongsideStaticDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>SPA</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	ts, st := newTestServer(Config{StaticDir: dir})
	defer ts.Close()
	v := createVotingWithPIN(t, st, "P", "aaaaaaaaaaa", "1234")

	// The wizard and the panel win over the static file server.
	if code, _, _ := get(t, ts, "/create"); code != http.StatusOK {
		t.Errorf("/create with STATIC_DIR: %d", code)
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/stats/"+v.Code, nil)
	req.SetBasicAuth("x", "1234")
	if code, _, _ := doRequest(t, ts, req); code != http.StatusOK {
		t.Errorf("/stats with STATIC_DIR: %d", code)
	}
	// The static SPA still works at /.
	code, body, _ := get(t, ts, "/")
	if code != http.StatusOK || !strings.Contains(body, "SPA") {
		t.Errorf("static / status = %d body = %q", code, body)
	}
}

// A rejected save re-renders the review step: the country suggestions and the
// YouTube titles shown beside the thumbnails survive the round trip.
func TestWizardPersistErrorKeepsVideoTitles(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	vals := wizardValues("Dup", "unused", "1234")
	vals.Set("songcount", "2")
	for i := 0; i < 2; i++ {
		prefix := "song_" + strconv.Itoa(i) + "_"
		vals.Set(prefix+"id", "aaaaaaaaaaa") // duplicated on purpose
		vals.Set(prefix+"country", "")
		vals.Set(prefix+"artist", "Artist")
		vals.Set(prefix+"title", "Title")
	}
	vals.Set("song_0_videotitle", "Artist - Title (LIVE) | Austria | Grand Final")
	code, body := postWizard(t, ts, "/create/persist", vals)
	if code != http.StatusBadRequest {
		t.Fatalf("persist status = %d, want 400", code)
	}
	for _, want := range []string{
		"Duplikat utworu",
		`name="song_0_videotitle" value="Artist - Title (LIVE) | Austria | Grand Final"`,
		`<datalist id="country-options">`,
		`<option value="Austria"></option>`,
		`src="https://i.ytimg.com/vi/aaaaaaaaaaa/hqdefault.jpg"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("re-rendered review missing %q", want)
		}
	}
}
