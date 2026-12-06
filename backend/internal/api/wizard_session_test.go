package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"easy-voting/backend/internal/store"
)

// Creating a voting no longer needs a creator pair once the browser is logged
// in. The session is the same stateless cookie /me uses: the SPA's login and the
// wizard's own "Zaloguj" / "Utwórz konto" set it, "Wyloguj" clears it, and the
// wizard names that account as the creator by itself.

// sessionCookie is the account cookie /api/login and /api/register set.
func sessionCookie(t *testing.T, hdr http.Header) *http.Cookie {
	t.Helper()
	for _, c := range (&http.Response{Header: hdr}).Cookies() {
		if c.Name == userCookieName && c.Value != "" {
			return c
		}
	}
	return nil
}

// wizardPost posts the wizard's step-1 form, with or without the account
// cookie, and reports the response.
func wizardPost(t *testing.T, ts *httptest.Server, path string, cookie *http.Cookie, vals url.Values) (int, string, http.Header) {
	t.Helper()
	if cookie != nil {
		return postFormAuthCookie(t, ts, path, cookie, vals)
	}
	req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(vals.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return doRequest(t, ts, req)
}

// step1Form is a minimal valid step 1: a title, one YouTube link and the stats
// PIN pair.
func step1Form() url.Values {
	return url.Values{
		"title":  {"Finał testowy"},
		"videos": {"https://www.youtube.com/watch?v=aaaaaaaaaaa"},
		"pin":    {"1234"},
		"pin2":   {"1234"},
	}
}

func TestAPILoginSetsTheBrowserSession(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	if err := st.EnsureUser(context.Background(), store.Account{Username: "ola.n", Pin: "1234", DisplayName: "Ola"}); err != nil {
		t.Fatalf("ensure user: %v", err)
	}

	code, body, hdr := postJSON(t, ts, "/api/login", `{"username":"ola.n","pin":"1234"}`)
	if code != http.StatusOK {
		t.Fatalf("login: status = %d, body = %s", code, body)
	}
	cookie := sessionCookie(t, hdr)
	if cookie == nil {
		t.Fatalf("login set no %q cookie: %v", userCookieName, hdr.Values("Set-Cookie"))
	}
	if !cookie.HttpOnly || cookie.Path != userCookiePath {
		t.Errorf("cookie = %+v, want HttpOnly on %q", cookie, userCookiePath)
	}

	// The dashboard answers with the votes, not with its login form.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/me", nil)
	req.AddCookie(cookie)
	if code, page, _ := doRequest(t, ts, req); code != http.StatusOK ||
		!strings.Contains(page, "Twoje głosowania — Ola") {
		t.Errorf("/me with the login's cookie: status = %d, page starts %q", code, firstLine(page))
	}

	// And /api/logout drops it again: the same cookie no longer opens /me.
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/logout", nil)
	req.AddCookie(cookie)
	code, _, logoutHdr := doRequest(t, ts, req)
	if code != http.StatusNoContent {
		t.Fatalf("logout: status = %d, want 204", code)
	}
	cleared := (&http.Response{Header: logoutHdr}).Cookies()
	if len(cleared) == 0 || cleared[0].Name != userCookieName || cleared[0].MaxAge >= 0 {
		t.Fatalf("logout did not clear %q: %v", userCookieName, logoutHdr.Values("Set-Cookie"))
	}
}

func TestWizardCreatorComesFromTheSession(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	if err := st.EnsureUser(context.Background(), store.Account{Username: "ola.n", Pin: "1234", DisplayName: "Ola"}); err != nil {
		t.Fatalf("ensure user: %v", err)
	}
	cookie := meLogin(t, ts, "ola.n", "1234")

	// Step 1 names the account and asks for no creator pair at all.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/create", nil)
	req.AddCookie(cookie)
	code, page, _ := doRequest(t, ts, req)
	if code != http.StatusOK {
		t.Fatalf("GET /create: status = %d", code)
	}
	if !strings.Contains(page, "To głosowanie zapisze się na koncie") || !strings.Contains(page, "ola.n") {
		t.Errorf("step 1 does not name the session's creator: %s", firstLine(page))
	}
	if strings.Contains(page, `name="creator"`) || strings.Contains(page, `name="creator_pin"`) {
		t.Error("step 1 still asks for a creator username + PIN while logged in")
	}
	// Not even the fieldset: logged in, the account block is gone and only the
	// line naming the account is left — the rule the send dialog follows too.
	if strings.Contains(page, "<legend>Twórca") {
		t.Error("step 1 still renders the creator fieldset while logged in")
	}
	if !strings.Contains(page, `class="creator-session"`) {
		t.Error("step 1 has no line naming the session's account")
	}
	if !strings.Contains(page, `name="action" value="logout"`) {
		t.Error("step 1 offers no way out of the session")
	}

	// The review step and the save both take the creator from the cookie: the
	// form carries no creator fields at all.
	code, review, _ := wizardPost(t, ts, "/create/preview", cookie, step1Form())
	if code != http.StatusOK {
		t.Fatalf("preview: status = %d, body starts %q", code, firstLine(review))
	}
	if !strings.Contains(review, "Twórca: <b>ola.n</b>") {
		t.Errorf("review step does not name the creator: %s", firstLine(review))
	}

	vals := step1Form()
	vals.Set("song_0_id", "aaaaaaaaaaa")
	vals.Set("song_0_artist", "A")
	vals.Set("song_0_title", "T")
	vals.Set("songcount", "1")
	code, done, _ := wizardPost(t, ts, "/create/persist", cookie, vals)
	if code != http.StatusOK {
		t.Fatalf("persist: status = %d, body starts %q", code, firstLine(done))
	}
	created, err := st.ListUserCreatedVotings(context.Background(), "ola.n")
	if err != nil {
		t.Fatalf("list created votings: %v", err)
	}
	if len(created) != 1 || created[0].Title != "Finał testowy" {
		t.Fatalf("created votings = %+v, want the new one owned by ola.n", created)
	}
}

func TestWizardLoginAndRegisterDuringCreation(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	if err := st.EnsureUser(context.Background(), store.Account{Username: "ola.n", Pin: "1234", DisplayName: "Ola"}); err != nil {
		t.Fatalf("ensure user: %v", err)
	}

	// Anonymous step 1 offers both actions next to the pair of fields, and they
	// post to the wizard's POST entry (/create) rather than to the preview step,
	// skipping the page's required fields so an empty form can be signed in.
	_, anon, _ := get(t, ts, "/create")
	if !strings.Contains(anon, `formaction="/create" name="action" value="login" formnovalidate`) ||
		!strings.Contains(anon, `formaction="/create" name="action" value="register" formnovalidate`) {
		t.Error("anonymous step 1 offers no Zaloguj / Utwórz konto buttons posting to /create")
	}

	// "Zaloguj" checks the pair, opens the session and keeps the typed form.
	vals := step1Form()
	vals.Set("creator", "ola.n")
	vals.Set("creator_pin", "1234")
	vals.Set("action", "login")
	code, page, hdr := wizardPost(t, ts, "/create", nil, vals)
	if code != http.StatusOK {
		t.Fatalf("wizard login: status = %d, body starts %q", code, firstLine(page))
	}
	cookie := sessionCookie(t, hdr)
	if cookie == nil {
		t.Fatalf("wizard login set no cookie: %v", hdr.Values("Set-Cookie"))
	}
	if !strings.Contains(page, "Zalogowano jako Ola") {
		t.Errorf("wizard login shows no confirmation: %s", firstLine(page))
	}
	if !strings.Contains(page, `value="Finał testowy"`) {
		t.Error("wizard login dropped the typed title")
	}
	if strings.Contains(page, `name="creator"`) {
		t.Error("step 1 still shows the creator fields after the login")
	}

	// A wrong PIN is refused and sets nothing.
	bad := step1Form()
	bad.Set("creator", "ola.n")
	bad.Set("creator_pin", "9999")
	bad.Set("action", "login")
	code, page, hdr = wizardPost(t, ts, "/create", nil, bad)
	if code != http.StatusUnauthorized {
		t.Fatalf("wrong PIN: status = %d, want 401", code)
	}
	if !strings.Contains(page, invalidLoginMsg) || sessionCookie(t, hdr) != nil {
		t.Error("a wrong PIN either said nothing or opened a session")
	}

	// "Utwórz konto" makes the account, signs in and keeps the form.
	fresh := step1Form()
	fresh.Set("creator", "nowa.ola")
	fresh.Set("creator_pin", "4321")
	fresh.Set("action", "register")
	code, page, hdr = wizardPost(t, ts, "/create", nil, fresh)
	if code != http.StatusOK {
		t.Fatalf("wizard register: status = %d, body starts %q", code, firstLine(page))
	}
	if sessionCookie(t, hdr) == nil {
		t.Error("wizard register set no session cookie")
	}
	if !strings.Contains(page, "Konto utworzone i zalogowane") {
		t.Errorf("wizard register shows no confirmation: %s", firstLine(page))
	}
	if _, err := st.GetUserAuth(context.Background(), "nowa.ola"); err != nil {
		t.Errorf("the account was not created: %v", err)
	}

	// A taken name is a conflict, never a silent login.
	dup := step1Form()
	dup.Set("creator", "ola.n")
	dup.Set("creator_pin", "9999")
	dup.Set("action", "register")
	code, page, _ = wizardPost(t, ts, "/create", nil, dup)
	if code != http.StatusConflict || !strings.Contains(page, wizardAccountExistsMsg) {
		t.Errorf("duplicate registration: status = %d, page %q", code, firstLine(page))
	}

	// "Wyloguj" ends the session and brings the fields back.
	loggedIn := meLogin(t, ts, "ola.n", "1234")
	out := step1Form()
	out.Set("action", "logout")
	code, page, hdr = wizardPost(t, ts, "/create", loggedIn, out)
	if code != http.StatusOK {
		t.Fatalf("wizard logout: status = %d", code)
	}
	if !strings.Contains(page, wizardLoggedOutNote) || !strings.Contains(page, `name="creator"`) {
		t.Errorf("wizard logout left the page logged in: %s", firstLine(page))
	}
	if cleared := (&http.Response{Header: hdr}).Cookies(); len(cleared) == 0 || cleared[0].MaxAge >= 0 {
		t.Errorf("wizard logout does not clear the cookie: %v", hdr.Values("Set-Cookie"))
	}
}

// An organizer who signs up the moment the wizard opens has typed nothing but
// the account pair: the account actions check those two fields, never the
// voting being built, so the page keeps its empty title, songs and pins.
func TestWizardAccountActionNeedsOnlyTheCreatorFields(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	vals := url.Values{
		"creator":     {"puste.pola"},
		"creator_pin": {"2468"},
		"action":      {"register"},
	}
	code, page, hdr := wizardPost(t, ts, "/create", nil, vals)
	if code != http.StatusOK {
		t.Fatalf("register on an empty step 1: status = %d, body starts %q", code, firstLine(page))
	}
	if sessionCookie(t, hdr) == nil {
		t.Error("registering on an empty step 1 set no session cookie")
	}
	if !strings.Contains(page, "Konto utworzone i zalogowane") {
		t.Errorf("registering on an empty step 1 shows no confirmation: %s", firstLine(page))
	}
	if _, err := st.GetUserAuth(context.Background(), "puste.pola"); err != nil {
		t.Errorf("the account was not created: %v", err)
	}
	// Logging in from the same half-filled page works too.
	login := url.Values{
		"creator":     {"puste.pola"},
		"creator_pin": {"2468"},
		"action":      {"login"},
	}
	if code, page, _ := wizardPost(t, ts, "/create", nil, login); code != http.StatusOK ||
		!strings.Contains(page, "Zalogowano jako") {
		t.Errorf("login on an empty step 1: status = %d, page %q", code, firstLine(page))
	}
}

// firstLine keeps a failing assertion readable: pages are whole documents.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	if len(s) > 120 {
		return s[:120]
	}
	return s
}
