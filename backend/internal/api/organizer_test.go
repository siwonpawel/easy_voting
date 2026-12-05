package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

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
	v, err := st.CreateVotingWithSongs(context.Background(), title, songs, string(hash), nil, nil, "")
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
	for _, want := range []string{"Nowe głosowanie", "Filmy", "Powtórz PIN", "Armenia 2014",
		`<header class="site-header">`, "← Easy Voting"} {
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

// statsLogin posts the PIN to the panel form and returns the session cookie.
func statsLogin(t *testing.T, ts *httptest.Server, code, pin string) *http.Cookie {
	t.Helper()
	status, body, hdr := postFormAuth(t, ts, "/stats/"+code, "", "", url.Values{"pin": {pin}})
	if status != http.StatusSeeOther {
		t.Fatalf("login status = %d, want 303 (body: %s)", status, body)
	}
	for _, c := range (&http.Response{Header: hdr}).Cookies() {
		if c.Name == statsCookieName {
			return c
		}
	}
	t.Fatalf("login set no %q cookie (Set-Cookie: %v)", statsCookieName, hdr.Values("Set-Cookie"))
	return nil
}

// getWithCookie performs a GET carrying the given panel cookie, if any.
func getWithCookie(t *testing.T, ts *httptest.Server, path string, cookie *http.Cookie) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, ts.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	return doRequest(t, ts, req)
}

func TestStatsPanelPINPage(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	v := createVotingWithPIN(t, st, "Półfinał 1", "aaaaaaaaaaa,bbbbbbbbbbb", "1234")

	// No cookie -> 200 with the in-page PIN form, never a Basic challenge.
	code, body, hdr := getWithCookie(t, ts, "/stats/"+v.Code, nil)
	if code != http.StatusOK {
		t.Errorf("no cookie: status = %d, want 200 PIN page", code)
	}
	if got := hdr.Get("WWW-Authenticate"); got != "" {
		t.Errorf("WWW-Authenticate = %q, want none", got)
	}
	for _, want := range []string{
		`<header class="site-header">`,
		"Panel organizatora — podaj PIN głosowania",
		"Półfinał 1",
		`<form method="post" action="/stats/` + v.Code + `">`,
		`type="password"`,
		`name="pin"`,
		`inputmode="numeric"`,
		`autocomplete="off"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("PIN page missing %q", want)
		}
	}
	if !strings.Contains(body, ">Wejdź</button>") {
		t.Errorf("PIN page has no submit button: %s", body)
	}
	// The panel itself is not rendered before the PIN.
	if strings.Contains(body, "Top 3") || strings.Contains(body, "Usuń głosowanie") {
		t.Errorf("PIN page leaked panel content")
	}
	if got := hdr.Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("PIN page set cookies: %v", got)
	}

	// Basic auth is gone: a Basic header without the cookie gets the PIN page
	// (200, no challenge), never the panel.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/stats/"+v.Code, nil)
	req.SetBasicAuth("x", "1234")
	if code, body, hdr := doRequest(t, ts, req); code != http.StatusOK ||
		!strings.Contains(body, `name="pin"`) || hdr.Get("WWW-Authenticate") != "" {
		t.Errorf("basic auth: status = %d, WWW-Authenticate = %q", code, hdr.Get("WWW-Authenticate"))
	}
}

func TestStatsPanelWrongPIN(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	v := createVotingWithPIN(t, st, "Półfinał 1", "aaaaaaaaaaa,bbbbbbbbbbb", "1234")

	code, body, hdr := postFormAuth(t, ts, "/stats/"+v.Code, "", "", url.Values{"pin": {"0000"}})
	if code != http.StatusUnauthorized {
		t.Errorf("wrong PIN: status = %d, want 401", code)
	}
	if !strings.Contains(body, "Nieprawidłowy PIN.") {
		t.Errorf("wrong PIN page missing the error: %s", body)
	}
	if !strings.Contains(body, `name="pin"`) {
		t.Errorf("wrong PIN page is not the PIN form: %s", body)
	}
	if got := hdr.Get("WWW-Authenticate"); got != "" {
		t.Errorf("WWW-Authenticate = %q, want none", got)
	}
	if got := hdr.Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("wrong PIN set a cookie: %v", got)
	}
	// The same cookie-less POST to the panel still asks for the PIN.
	if code, body, _ = postFormAuth(t, ts, "/stats/"+v.Code, "", "", url.Values{}); code != http.StatusUnauthorized ||
		!strings.Contains(body, `name="pin"`) {
		t.Errorf("empty PIN: status = %d body = %s", code, body)
	}
}

func TestStatsPanelCookieFlow(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	v := createVotingWithPIN(t, st, "Półfinał 1", "aaaaaaaaaaa,bbbbbbbbbbb", "1234")

	cookie := statsLogin(t, ts, v.Code, "1234")
	// Documented attributes: HttpOnly, SameSite=Lax, Path=/stats/<code>,
	// 30-day Max-Age, not Secure (the app runs on plain http on localhost).
	if cookie.Value != v.Code+"."+statsToken(mustVoting(t, st, v.Code).PinHash, v.Code) {
		t.Errorf("cookie value = %q, want code.hmac", cookie.Value)
	}
	if cookie.Path != "/stats/"+v.Code {
		t.Errorf("cookie Path = %q", cookie.Path)
	}
	if !cookie.HttpOnly {
		t.Errorf("cookie is not HttpOnly")
	}
	if cookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie SameSite = %v, want Lax", cookie.SameSite)
	}
	if cookie.MaxAge != authCookieMaxAge {
		t.Errorf("cookie MaxAge = %d, want %d", cookie.MaxAge, authCookieMaxAge)
	}
	if cookie.Secure {
		t.Errorf("cookie is Secure; the app also runs on http://localhost")
	}

	// GET with the cookie renders the panel.
	code, body, hdr := getWithCookie(t, ts, "/stats/"+v.Code, cookie)
	if code != http.StatusOK {
		t.Fatalf("panel with cookie: status = %d", code)
	}
	if hdr.Get("WWW-Authenticate") != "" {
		t.Errorf("panel sent a WWW-Authenticate header")
	}
	for _, want := range []string{"Półfinał 1", "Usuń głosowanie", "Kod: <code>" + v.Code + "</code>"} {
		if !strings.Contains(body, want) {
			t.Errorf("panel missing %q", want)
		}
	}
}

// mustVoting reloads a voting (the helper's return value carries no PinHash).
func mustVoting(t *testing.T, st *memStore, code string) store.Voting {
	t.Helper()
	v, err := st.GetVoting(context.Background(), code)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestStatsPanelRejectsForgedCookies(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	v := createVotingWithPIN(t, st, "Półfinał 1", "aaaaaaaaaaa,bbbbbbbbbbb", "1234")
	other := createVotingWithPIN(t, st, "Inne", "ccccccccccc,ddddddddddd", "1234")

	cases := []struct {
		name  string
		value string
	}{
		{"wrong hmac", v.Code + "." + strings.Repeat("0", 64)},
		{"truncated hmac", v.Code + "." + statsToken(mustVoting(t, st, v.Code).PinHash, v.Code)[:32]},
		{"no separator", v.Code},
		{"empty", ""},
		{"other voting's code", other.Code + "." + statsToken(mustVoting(t, st, other.Code).PinHash, other.Code)},
		{"code swapped, hmac kept", other.Code + "." + statsToken(mustVoting(t, st, v.Code).PinHash, v.Code)},
	}
	for _, tc := range cases {
		code, body, _ := getWithCookie(t, ts, "/stats/"+v.Code, &http.Cookie{Name: statsCookieName, Value: tc.value})
		if code != http.StatusOK || !strings.Contains(body, "Panel organizatora — podaj PIN głosowania") {
			t.Errorf("%s: status = %d, want the PIN page again", tc.name, code)
		}
		if strings.Contains(body, "Usuń głosowanie") {
			t.Errorf("%s: forged cookie opened the panel", tc.name)
		}
	}

	// Another voting's real cookie does open its own panel, and only that one.
	cookie := statsLogin(t, ts, other.Code, "1234")
	if code, body, _ := getWithCookie(t, ts, "/stats/"+other.Code, cookie); code != http.StatusOK ||
		!strings.Contains(body, "Inne") {
		t.Errorf("own cookie: status = %d", code)
	}
}

func TestStatsPanelUnknownAndPINLess(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	// Unknown code -> 404, with and without a cookie.
	if code, _, hdr := getWithCookie(t, ts, "/stats/nope1234", nil); code != http.StatusNotFound {
		t.Errorf("unknown code: status = %d, want 404", code)
	} else if hdr.Get("WWW-Authenticate") != "" {
		t.Errorf("unknown code sent a challenge")
	}
	if code, _, _ := getWithCookie(t, ts, "/stats/nope1234",
		&http.Cookie{Name: statsCookieName, Value: "nope1234.deadbeef"}); code != http.StatusNotFound {
		t.Errorf("unknown code with cookie: status = %d, want 404", code)
	}

	// Legacy voting without a PIN -> 404 (its panel stays disabled).
	legacy, _ := st.CreateVoting(context.Background(), "Stare", "ccccccccccc", nil)
	if code, _, _ := getWithCookie(t, ts, "/stats/"+legacy.Code, nil); code != http.StatusNotFound {
		t.Errorf("no-pin voting: status = %d, want 404", code)
	}
	// And its PIN form cannot be used to set a cookie either.
	if code, _, hdr := postFormAuth(t, ts, "/stats/"+legacy.Code, "", "", url.Values{"pin": {"1234"}}); code != http.StatusNotFound {
		t.Errorf("no-pin POST: status = %d, want 404", code)
	} else if len(hdr.Values("Set-Cookie")) != 0 {
		t.Errorf("no-pin POST set a cookie")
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
	v, err := st.CreateVotingWithSongs(context.Background(), "Półfinał 1", songs, string(hash), nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}

	// A vote with an account so the "(user: …)" marker shows up.
	submitWithAccount(t, ts, "ChkJpnOgIwQ,eg5RtEX1zJ0", "ola.n", "1234", "Ola", "ChkJpnOgIwQ")

	cookie := statsLogin(t, ts, v.Code, "1234")
	code, body, _ := getWithCookie(t, ts, "/stats/"+v.Code, cookie)
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	for _, want := range []string{
		`<header class="site-header">`,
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

	// The delete ask requires the PIN: without the cookie it answers the PIN
	// page (401, no challenge header), never a Basic popup.
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/stats/"+v.Code+"/delete", nil)
	code, body, hdr := doRequest(t, ts, req)
	if code != http.StatusUnauthorized || hdr.Get("WWW-Authenticate") != "" {
		t.Fatalf("unauthenticated delete: code=%d hdr=%q", code, hdr.Get("WWW-Authenticate"))
	}
	if !strings.Contains(body, `name="pin"`) {
		t.Fatalf("unauthenticated delete did not render the PIN page: %s", body)
	}
	if votings, _ := st.ListAllVotings(ctx); len(votings) != 1 {
		t.Fatalf("deleted without the PIN")
	}

	// The PIN POST sets the cookie; the delete forms then work with it alone.
	cookie := statsLogin(t, ts, v.Code, "1234")
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/stats/"+v.Code+"/delete", nil)
	req.AddCookie(cookie)
	code, body, _ = doRequest(t, ts, req)
	if code != http.StatusOK || !strings.Contains(body, "Czy na pewno usunąć") ||
		!strings.Contains(body, "TAK, usuń") || !strings.Contains(body, "Anuluj") {
		t.Fatalf("confirm page wrong: code=%d body=%s", code, body)
	}
	if votings, _ := st.ListAllVotings(ctx); len(votings) != 1 {
		t.Fatalf("deleted before confirmation")
	}

	// Confirm performs the deletion.
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/stats/"+v.Code+"/delete/confirm", nil)
	req.AddCookie(cookie)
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
	req.AddCookie(statsLogin(t, ts, v.Code, "1234"))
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

// createVotingWithPINAndDeadline is createVotingWithPIN plus a deadline.
func createVotingWithPINAndDeadline(t *testing.T, st *memStore, title, videos, pin string, deadline *time.Time) store.Voting {
	t.Helper()
	songs := []store.NewSong{}
	for _, id := range strings.Split(videos, ",") {
		songs = append(songs, store.NewSong{VideoID: id})
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pin), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	v, err := st.CreateVotingWithSongs(context.Background(), title, songs, string(hash), deadline, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestStatsPanelOpenAfterDeadline covers the public-results rule: once the
// voting's deadline passed, GET /stats/{code} renders the panel without the
// PIN, while the organizer-only delete flow stays locked.
func TestStatsPanelOpenAfterDeadline(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()

	past := time.Now().Add(-2 * time.Hour).Truncate(time.Minute)
	expired := createVotingWithPINAndDeadline(t, st, "Zakończone", "aaaaaaaaaaa,bbbbbbbbbbb", "1234", &past)

	// No cookie needed: the panel renders straight away.
	code, body, hdr := getWithCookie(t, ts, "/stats/"+expired.Code, nil)
	if code != http.StatusOK {
		t.Fatalf("expired voting: status = %d, want 200 panel", code)
	}
	if hdr.Get("WWW-Authenticate") != "" {
		t.Errorf("expired voting sent a WWW-Authenticate header")
	}
	for _, want := range []string{
		"Zakończone",
		"Usuń głosowanie",
		"Głosowanie zakończone " + past.Format("2006-01-02 15:04"),
	} {
		if !strings.Contains(body, want) {
			t.Errorf("public panel missing %q", want)
		}
	}
	if strings.Contains(body, `name="pin"`) {
		t.Errorf("expired voting still shows the PIN form")
	}

	// The delete flow still requires the PIN (or its cookie).
	if code, body, hdr := postFormAuth(t, ts, "/stats/"+expired.Code+"/delete", "", "", url.Values{}); code != http.StatusUnauthorized ||
		!strings.Contains(body, `name="pin"`) || hdr.Get("WWW-Authenticate") != "" {
		t.Errorf("delete on expired voting: status = %d, want 401 PIN page", code)
	}
	if votings, _ := st.ListAllVotings(ctx); len(votings) != 1 {
		t.Errorf("voting deleted without the PIN, %d left", len(votings))
	}
	// A forged cookie does not help either.
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/stats/"+expired.Code+"/delete", nil)
	req.AddCookie(&http.Cookie{Name: statsCookieName, Value: expired.Code + "." + strings.Repeat("0", 64)})
	if code, _, _ := doRequest(t, ts, req); code != http.StatusUnauthorized {
		t.Errorf("delete with a forged cookie: status = %d, want 401", code)
	}
	// With the cookie it works as before.
	cookie := statsLogin(t, ts, expired.Code, "1234")
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/stats/"+expired.Code+"/delete", nil)
	req.AddCookie(cookie)
	if code, body, _ := doRequest(t, ts, req); code != http.StatusOK || !strings.Contains(body, "Czy na pewno usunąć") {
		t.Errorf("delete confirm with cookie: status = %d", code)
	}

	// A deadline in the future keeps the PIN lock.
	future := time.Now().Add(48 * time.Hour)
	open := createVotingWithPINAndDeadline(t, st, "Trwa", "ccccccccccc,ddddddddddd", "1234", &future)
	if code, body, _ := getWithCookie(t, ts, "/stats/"+open.Code, nil); code != http.StatusOK ||
		!strings.Contains(body, `name="pin"`) || strings.Contains(body, "Usuń głosowanie") {
		t.Errorf("future deadline: status = %d, want the PIN page", code)
	}
	// No deadline at all keeps it too.
	none := createVotingWithPIN(t, st, "Bez terminu", "eeeeeeeeeee", "1234")
	if code, body, _ := getWithCookie(t, ts, "/stats/"+none.Code, nil); code != http.StatusOK ||
		!strings.Contains(body, `name="pin"`) || strings.Contains(body, "Usuń głosowanie") {
		t.Errorf("no deadline: status = %d, want the PIN page", code)
	}
}

// postWithCookie performs a form POST carrying the given panel cookie, if any.
func postWithCookie(t *testing.T, ts *httptest.Server, path string, cookie *http.Cookie, vals url.Values) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(vals.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	return doRequest(t, ts, req)
}

// submissionIDsByVoter maps a voting's voters onto their submission ids.
func submissionIDsByVoter(t *testing.T, st *memStore, votingKey string) map[string]int64 {
	t.Helper()
	subs, err := st.ListSubmissions(context.Background(), votingKey)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, sub := range subs {
		ids[sub.Voter] = sub.ID
	}
	return ids
}

func voteDeleteForm(submissionID int64) url.Values {
	return url.Values{"submission_id": {strconv.FormatInt(submissionID, 10)}}
}

// TestStatsPanelVoteDeleteFlow covers the organizer's per-submission delete:
// the ask page behind the panel cookie, the id scoped to the voting, the
// confirm that removes exactly that voter's rows and returns to the panel
// with a note.
func TestStatsPanelVoteDeleteFlow(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	key := "aaaaaaaaaaa,bbbbbbbbbbb"
	v := createVotingWithPIN(t, st, "Półfinał 1", key, "1234")

	// Two voters: one anonymous, one linked to an account.
	postJSON(t, ts, "/api/votings/"+key+"/submissions",
		`{"voter":"Ala","code":"`+v.Code+`","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""},{"id":"bbbbbbbbbbb","artist":"","title":""}],"unranked":[]}`)
	submitWithAccount(t, ts, key, "ola.n", "1234", "Ola", "bbbbbbbbbbb")
	ids := submissionIDsByVoter(t, st, key)
	if len(ids) != 2 || ids["Ala"] == 0 || ids["Ola"] == 0 {
		t.Fatalf("seeded submissions = %v", ids)
	}

	// A second voting whose submission must stay untouched.
	otherKey := "ccccccccccc"
	other := createVotingWithPIN(t, st, "Inne", otherKey, "1234")
	postJSON(t, ts, "/api/votings/"+otherKey+"/submissions",
		`{"voter":"Ala","code":"`+other.Code+`","ranked":[{"id":"ccccccccccc","artist":"","title":""}],"unranked":[]}`)
	foreignID := submissionIDsByVoter(t, st, otherKey)["Ala"]
	if foreignID == 0 {
		t.Fatalf("no foreign submission seeded")
	}

	// The ask page is an organizer page: without the cookie it is the PIN
	// page with 401 and nothing happens.
	code, body, hdr := postWithCookie(t, ts, "/stats/"+v.Code+"/votes/delete", nil, voteDeleteForm(ids["Ala"]))
	if code != http.StatusUnauthorized || hdr.Get("WWW-Authenticate") != "" {
		t.Fatalf("unauthenticated ask: code=%d hdr=%q", code, hdr.Get("WWW-Authenticate"))
	}
	if !strings.Contains(body, `name="pin"`) {
		t.Fatalf("unauthenticated ask did not render the PIN page: %s", body)
	}
	if subs := submissionIDsByVoter(t, st, key); len(subs) != 2 {
		t.Fatalf("a submission disappeared without the PIN: %v", subs)
	}

	cookie := statsLogin(t, ts, v.Code, "1234")

	// The confirmation page names the voter, their ballot and both buttons.
	code, body, _ = postWithCookie(t, ts, "/stats/"+v.Code+"/votes/delete", cookie, voteDeleteForm(ids["Ala"]))
	if code != http.StatusOK {
		t.Fatalf("ask status = %d, want 200 (body: %s)", code, body)
	}
	for _, want := range []string{
		`<header class="site-header">`,
		"Czy na pewno usunąć ten głos?",
		"Półfinał 1",
		"Głosujący",
		"Ala",
		"22 pkt",
		"2 (2 w rankingu, 0 poza rankingiem)",
		`name="submission_id" value="` + strconv.FormatInt(ids["Ala"], 10) + `"`,
		`formaction="/stats/` + v.Code + `/votes/delete/confirm"`,
		"Usuń głos",
		`href="/stats/` + v.Code + `">Wróć`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("ask page missing %q", want)
		}
	}
	if subs := submissionIDsByVoter(t, st, key); len(subs) != 2 {
		t.Fatalf("the ask page deleted something: %v", subs)
	}

	// An id of another voting, a malformed one and a missing one: 404, and
	// nothing is removed.
	for _, vals := range []url.Values{
		voteDeleteForm(foreignID),
		{"submission_id": {"abc"}},
		{"submission_id": {"0"}},
		{},
	} {
		if code, body, _ := postWithCookie(t, ts, "/stats/"+v.Code+"/votes/delete", cookie, vals); code != http.StatusNotFound {
			t.Errorf("ask %v: status = %d, want 404 (body: %s)", vals, code, body)
		}
	}
	if subs := submissionIDsByVoter(t, st, otherKey); len(subs) != 1 {
		t.Fatalf("foreign voting lost its submission: %v", subs)
	}

	// The confirm is behind the same lock.
	code, body, _ = postWithCookie(t, ts, "/stats/"+v.Code+"/votes/delete/confirm", nil, voteDeleteForm(ids["Ala"]))
	if code != http.StatusUnauthorized || !strings.Contains(body, `name="pin"`) {
		t.Fatalf("unauthenticated confirm: status = %d (body: %s)", code, body)
	}
	if subs := submissionIDsByVoter(t, st, key); len(subs) != 2 {
		t.Fatalf("the confirm deleted without the PIN: %v", subs)
	}
	if code, _, _ := postWithCookie(t, ts, "/stats/"+v.Code+"/votes/delete/confirm", cookie, voteDeleteForm(foreignID)); code != http.StatusNotFound {
		t.Errorf("confirm of a foreign id: status = %d, want 404", code)
	}

	// The confirm removes exactly that voter's submission and returns to the
	// panel with a note.
	code, _, hdr = postWithCookie(t, ts, "/stats/"+v.Code+"/votes/delete/confirm", cookie, voteDeleteForm(ids["Ala"]))
	if code != http.StatusSeeOther {
		t.Fatalf("confirm status = %d, want 303", code)
	}
	wantLocation := "/stats/" + v.Code + "?note=glos-usuniety"
	if got := hdr.Get("Location"); got != wantLocation {
		t.Errorf("Location = %q, want %q", got, wantLocation)
	}
	subs := submissionIDsByVoter(t, st, key)
	if len(subs) != 1 || subs["Ola"] != ids["Ola"] {
		t.Fatalf("submissions after the delete = %v, want only Ola's", subs)
	}
	if got := submissionIDsByVoter(t, st, otherKey); len(got) != 1 {
		t.Errorf("the foreign voting lost its submission: %v", got)
	}

	// The panel the redirect points at shows the note and the remaining
	// voter's delete button, and the ballot stats are down to one vote.
	code, body, _ = getWithCookie(t, ts, wantLocation, cookie)
	if code != http.StatusOK {
		t.Fatalf("panel after the delete: status = %d", code)
	}
	for _, want := range []string{
		"Głos usunięty.",
		"Liczba głosów: 1",
		"(user: ola.n)",
		`action="/stats/` + v.Code + `/votes/delete"`,
		`name="submission_id" value="` + strconv.FormatInt(ids["Ola"], 10) + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("panel missing %q", want)
		}
	}
	if strings.Contains(body, "Głosujący: Ala") {
		t.Errorf("the deleted voter is still listed")
	}

	// The same id twice is a 404 now (and a note the page does not know is
	// simply ignored).
	if code, _, _ := postWithCookie(t, ts, "/stats/"+v.Code+"/votes/delete/confirm", cookie, voteDeleteForm(ids["Ala"])); code != http.StatusNotFound {
		t.Errorf("repeated confirm: status = %d, want 404", code)
	}
	if _, body, _ := getWithCookie(t, ts, "/stats/"+v.Code+"?note=cokolwiek", cookie); strings.Contains(body, "cokolwiek") {
		t.Errorf("an unknown note key reached the page")
	}
}

// TestStatsPanelVoteDeleteDropsVotelessAccount covers the account side of the
// removal: an account exists only to own its votes, so removing the vote that
// was its last one anywhere deletes the account too and the panel's note names
// it. An account that still has a submission in another voting survives, and
// its removal keeps the plain note.
func TestStatsPanelVoteDeleteDropsVotelessAccount(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()
	key := "aaaaaaaaaaa,bbbbbbbbbbb"
	v := createVotingWithPIN(t, st, "Półfinał 1", key, "1234")
	otherKey := "ccccccccccc"
	createVotingWithPIN(t, st, "Inne", otherKey, "1234")

	// Ola votes in both votings, Ewa only in this one.
	submitWithAccount(t, ts, key, "ola.n", "1234", "Ola", "aaaaaaaaaaa")
	submitWithAccount(t, ts, otherKey, "ola.n", "1234", "Ola", "ccccccccccc")
	submitWithAccount(t, ts, key, "ewa.k", "1234", "Ewa", "bbbbbbbbbbb")
	ids := submissionIDsByVoter(t, st, key)
	if len(ids) != 2 || ids["Ola"] == 0 || ids["Ewa"] == 0 {
		t.Fatalf("seeded submissions = %v", ids)
	}
	cookie := statsLogin(t, ts, v.Code, "1234")

	// Ola still votes elsewhere: her account stays and the note is plain.
	code, _, hdr := postWithCookie(t, ts, "/stats/"+v.Code+"/votes/delete/confirm", cookie, voteDeleteForm(ids["Ola"]))
	if code != http.StatusSeeOther {
		t.Fatalf("confirm status = %d, want 303", code)
	}
	if got, want := hdr.Get("Location"), "/stats/"+v.Code+"?note=glos-usuniety"; got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}
	if _, err := st.GetUserAuth(ctx, "ola.n"); err != nil {
		t.Errorf("ola.n was deleted although she still has a vote in another voting: %v", err)
	}
	if _, body, _ := getWithCookie(t, ts, hdr.Get("Location"), cookie); !strings.Contains(body, "Głos usunięty.") ||
		strings.Contains(body, "też usunięte") {
		t.Errorf("the plain note after a removal that kept the account: %s", body)
	}

	// Ewa's only vote: the account goes with it, and the note names it.
	code, _, hdr = postWithCookie(t, ts, "/stats/"+v.Code+"/votes/delete/confirm", cookie, voteDeleteForm(ids["Ewa"]))
	if code != http.StatusSeeOther {
		t.Fatalf("confirm status = %d, want 303", code)
	}
	wantLocation := "/stats/" + v.Code + "?note=glos-usuniety-konto&konto=ewa.k"
	if got := hdr.Get("Location"); got != wantLocation {
		t.Fatalf("Location = %q, want %q", got, wantLocation)
	}
	if _, err := st.GetUserAuth(ctx, "ewa.k"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("ewa.k survived the removal of its last vote: err = %v", err)
	}
	if got := submissionIDsByVoter(t, st, key); len(got) != 0 {
		t.Errorf("submissions left in the voting: %v", got)
	}
	if got := submissionIDsByVoter(t, st, otherKey); len(got) != 1 {
		t.Errorf("the other voting lost Ola's vote: %v", got)
	}

	// The panel the redirect points at tells the organizer about the account.
	code, body, _ := getWithCookie(t, ts, wantLocation, cookie)
	if code != http.StatusOK {
		t.Fatalf("panel after the delete: status = %d", code)
	}
	want := "Głos usunięty. Konto ewa.k też usunięte — nie miało już żadnych głosów."
	if !strings.Contains(body, want) {
		t.Errorf("panel missing the account note %q", want)
	}

	// The account name is data, not message text: without a name that looks
	// like a username the note falls back to the plain one, and no crafted
	// string reaches the page.
	for _, bad := range []string{"", "x", "<b>ewa</b>", "ewa%20k", "ewa.k%3Cscript%3E"} {
		path := "/stats/" + v.Code + "?note=glos-usuniety-konto&konto=" + bad
		if _, body, _ := getWithCookie(t, ts, path, cookie); strings.Contains(body, "też usunięte") ||
			strings.Contains(body, "<b>") || strings.Contains(body, "script") {
			t.Errorf("konto=%q put text into the note: %s", bad, body)
		}
	}
}

// TestStatsPanelVoteDeleteAfterDeadline covers the split of the two rules: a
// closed voting's panel is public and shows the votes (without their delete
// buttons), while removing a vote still needs the PIN cookie.
func TestStatsPanelVoteDeleteAfterDeadline(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	past := time.Now().Add(-2 * time.Hour).Truncate(time.Minute)
	future := time.Now().Add(2 * time.Hour).Truncate(time.Minute)
	key := "aaaaaaaaaaa,bbbbbbbbbbb"
	v := createVotingWithPINAndDeadline(t, st, "Zakończone", key, "1234", &future)
	// The vote is cast while voting is open, then the deadline is moved into
	// the past (the API refuses votes to a closed voting, 410).
	postJSON(t, ts, "/api/votings/"+key+"/submissions",
		`{"voter":"Ala","code":"`+v.Code+`","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`)
	id := submissionIDsByVoter(t, st, key)["Ala"]
	if id == 0 {
		t.Fatalf("no submission seeded")
	}
	if err := st.SetVotingDeadline(context.Background(), v.Code, &past); err != nil {
		t.Fatalf("close the voting: %v", err)
	}

	// Public panel: the votes are listed, the organizer's button is not.
	code, body, _ := getWithCookie(t, ts, "/stats/"+v.Code, nil)
	if code != http.StatusOK || !strings.Contains(body, "Głosujący: Ala") {
		t.Fatalf("public panel: status = %d (body: %s)", code, body)
	}
	if strings.Contains(body, "/votes/delete") {
		t.Errorf("the public panel offers the vote-delete form")
	}
	// A forged cookie does not unlock it either.
	forged := &http.Cookie{Name: statsCookieName, Value: v.Code + "." + strings.Repeat("0", 64)}
	if code, _, _ := postWithCookie(t, ts, "/stats/"+v.Code+"/votes/delete", forged, voteDeleteForm(id)); code != http.StatusUnauthorized {
		t.Errorf("ask with a forged cookie: status = %d, want 401", code)
	}

	// With the PIN cookie both the button and the flow appear.
	cookie := statsLogin(t, ts, v.Code, "1234")
	if _, body, _ := getWithCookie(t, ts, "/stats/"+v.Code, cookie); !strings.Contains(body, "/votes/delete") {
		t.Errorf("the organizer's panel has no vote-delete form")
	}
	if code, body, _ := postWithCookie(t, ts, "/stats/"+v.Code+"/votes/delete", cookie, voteDeleteForm(id)); code != http.StatusOK ||
		!strings.Contains(body, "Usuń głos") {
		t.Errorf("closed-voting ask: status = %d (body: %s)", code, body)
	}
	if code, _, _ := postWithCookie(t, ts, "/stats/"+v.Code+"/votes/delete/confirm", cookie, voteDeleteForm(id)); code != http.StatusSeeOther {
		t.Errorf("closed-voting confirm: status = %d, want 303", code)
	}
	if subs := submissionIDsByVoter(t, st, key); len(subs) != 0 {
		t.Errorf("submissions left after the delete: %v", subs)
	}
}
