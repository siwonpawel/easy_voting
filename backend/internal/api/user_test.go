package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// --- A. voter history --------------------------------------------------------

func TestVoterHistoryHappyPath(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	key := testKey
	// Legacy duplicates: a database written before the "newest wins" rule may
	// already hold several rows for one voter, and the history still lists
	// them all (newest first) rather than hiding them.
	bobID := seedSubmission(t, st, key, "Bob", "aaaaaaaaaaa")
	alaOldest := seedSubmission(t, st, key, "Ala", "aaaaaaaaaaa")
	alaMiddle := seedSubmission(t, st, key, "Ala", "ccccccccccc")
	alaNewest := seedSubmission(t, st, key, "Ala", "aaaaaaaaaaa")

	code, body, hdr := get(t, ts, "/api/votings/"+key+"/voters/Ala")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	if got := hdr.Get("Content-Type"); !strings.Contains(got, "application/json") {
		t.Errorf("Content-Type = %q", got)
	}
	var hist struct {
		Voter       string `json:"voter"`
		Count       int    `json:"count"`
		Submissions []struct {
			ID        int64  `json:"id"`
			CreatedAt string `json:"createdAt"`
			Ranked    []struct {
				ID     string `json:"id"`
				Points int    `json:"points"`
			} `json:"ranked"`
			Unranked []map[string]any `json:"unranked"`
		} `json:"submissions"`
	}
	if err := json.Unmarshal([]byte(body), &hist); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, body)
	}
	if hist.Voter != "Ala" || hist.Count != 3 {
		t.Errorf("voter=%q count=%d, want Ala/3", hist.Voter, hist.Count)
	}
	if len(hist.Submissions) != 3 {
		t.Fatalf("returned %d submissions, want 3", len(hist.Submissions))
	}
	// Newest first.
	if hist.Submissions[0].ID != alaNewest || hist.Submissions[1].ID != alaMiddle || hist.Submissions[2].ID != alaOldest {
		t.Errorf("order = %d,%d,%d, want %d,%d,%d",
			hist.Submissions[0].ID, hist.Submissions[1].ID, hist.Submissions[2].ID,
			alaNewest, alaMiddle, alaOldest)
	}
	_ = bobID
	// RFC3339 dates, points from the stored payload.
	if _, err := time.Parse(time.RFC3339, hist.Submissions[0].CreatedAt); err != nil {
		t.Errorf("createdAt not RFC3339: %q", hist.Submissions[0].CreatedAt)
	}
	if got := hist.Submissions[0].Ranked[0].ID; got != "aaaaaaaaaaa" {
		t.Errorf("newest ranked[0].id = %q, want aaaaaaaaaaa", got)
	}
	if len(hist.Submissions[0].Ranked) != 1 || len(hist.Submissions[0].Unranked) != 1 {
		t.Errorf("ranked/unranked shape wrong: %+v", hist.Submissions[0])
	}
	_ = st
}

func TestVoterHistoryTruncationAtFifty(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	// Seeded straight into the store: with "newest wins" the API cannot create
	// 55 rows for one voter anymore, but legacy data can still hold them and
	// the history keeps capping what it returns.
	for i := 0; i < 55; i++ {
		seedSubmission(t, st, "aaaaaaaaaaa", "Maraton", "aaaaaaaaaaa")
	}
	code, body, _ := get(t, ts, "/api/votings/aaaaaaaaaaa/voters/Maraton")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	var hist struct {
		Count       int `json:"count"`
		Submissions []struct {
			ID int64 `json:"id"`
		} `json:"submissions"`
	}
	if err := json.Unmarshal([]byte(body), &hist); err != nil {
		t.Fatal(err)
	}
	if hist.Count != 55 {
		t.Errorf("count = %d, want 55 (total, not truncated)", hist.Count)
	}
	if len(hist.Submissions) != 50 {
		t.Errorf("returned %d submissions, want 50", len(hist.Submissions))
	}
	if hist.Submissions[0].ID != 55 {
		t.Errorf("first = id %d, want 55 (newest)", hist.Submissions[0].ID)
	}
}

func TestVoterHistoryEmptyAndInvalid(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	// No submissions at all: empty list and count 0.
	code, body, _ := get(t, ts, "/api/votings/"+testKey+"/voders/Nobody")
	_ = body
	code, body, _ = get(t, ts, "/api/votings/"+testKey+"/voters/Nobody")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	if !strings.Contains(body, `"count":0`) || !strings.Contains(body, `"submissions":[]`) {
		t.Errorf("empty history = %s", body)
	}

	// Invalid voting key -> 400.
	code, _, _ = get(t, ts, "/api/votings/not-a-key/voters/Nobody")
	if code != http.StatusBadRequest {
		t.Errorf("invalid key status = %d, want 400", code)
	}

	// The name is trimmed and matched case-sensitively.
	postJSON(t, ts, "/api/votings/aaaaaaaaaaa/submissions",
		`{"voter":"Ola","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`)
	code, body, _ = get(t, ts, "/api/votings/aaaaaaaaaaa/voters/%20%20Ola%20")
	if code != http.StatusOK || !strings.Contains(body, `"count":1`) {
		t.Errorf("trimmed name status=%d body=%s", code, body)
	}
	code, body, _ = get(t, ts, "/api/votings/aaaaaaaaaaa/voters/ola")
	if code != http.StatusOK || !strings.Contains(body, `"count":0`) {
		t.Errorf("case-sensitive match failed: %s", body)
	}
}

func TestVoterHistoryCORS(t *testing.T) {
	ts, _ := newTestServer(Config{AllowedOrigins: []string{"*"}})
	defer ts.Close()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/votings/"+testKey+"/voters/Ala", nil)
	req.Header.Set("Origin", "https://example.com")
	_, _, hdr := doRequest(t, ts, req)
	if got := hdr.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q", got)
	}
}

// --- B. user accounts --------------------------------------------------------

func submitWithAccount(t *testing.T, ts *httptest.Server, key, username, pin, voter, top string) (int, string) {
	t.Helper()
	body := `{"voter":` + jsonString(voter) +
		`,"username":` + jsonString(username) +
		`,"pin":` + jsonString(pin) +
		`,"ranked":[{"id":"` + top + `","artist":"A","title":"T"}],"unranked":[]}`
	code, respBody, _ := postJSON(t, ts, "/api/votings/"+key+"/submissions", body)
	return code, respBody
}

// jsonString is a tiny helper for building request bodies.
func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestAccountCreateOnFirstVote(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()

	code, body := submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola Nowak", "aaaaaaaaaaa")
	if code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	auth, err := st.GetUserAuth(ctx, "ola.n")
	if err != nil {
		t.Fatalf("user not created: %v", err)
	}
	if auth.DisplayName != "Ola Nowak" {
		t.Errorf("display name = %q, want Ola Nowak", auth.DisplayName)
	}
	if bcrypt.CompareHashAndPassword([]byte(auth.PinHash), []byte("1234")) != nil {
		t.Error("pin hash does not verify against 1234")
	}
	// The submission is linked.
	subs, err := st.ListUserSubmissions(ctx, "ola.n")
	if err != nil || len(subs) != 1 {
		t.Fatalf("user submissions = %d (err %v), want 1", len(subs), err)
	}
	if subs[0].Voter != "Ola Nowak" {
		t.Errorf("linked submission voter = %q", subs[0].Voter)
	}
	if len(subs[0].Votes) != 1 || subs[0].Votes[0].VideoID != "aaaaaaaaaaa" {
		t.Errorf("linked submission votes = %+v", subs[0].Votes)
	}
}

func TestAccountWrongPin(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola", "aaaaaaaaaaa")
	code, body := submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "9999", "Ola", "aaaaaaaaaaa")
	if code != http.StatusUnauthorized {
		t.Fatalf("status = %d", code)
	}
	if !strings.Contains(body, "invalid pin") {
		t.Errorf("body = %s", body)
	}
	// The rejected vote was not stored.
	_, listBody, _ := get(t, ts, "/api/votings/aaaaaaaaaaa/submissions")
	if strings.Count(listBody, `"voter":"Ola"`) != 1 {
		t.Errorf("rejected submission stored anyway: %s", listBody)
	}
}

func TestAccountRightPinSecondVote(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()

	// First vote creates the account with an empty voter name.
	postJSON(t, ts, "/api/votings/aaaaaaaaaaa/submissions",
		`{"voter":"","username":"ola.n","pin":"1234","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`)
	// Second vote with the right pin fills the empty display name.
	code, _ := submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola Nowak", "aaaaaaaaaaa")
	if code != http.StatusCreated {
		t.Fatalf("second vote status = %d", code)
	}
	auth, _ := st.GetUserAuth(ctx, "ola.n")
	if auth.DisplayName != "Ola Nowak" {
		t.Errorf("display name not filled: %q", auth.DisplayName)
	}
	// A third vote does NOT overwrite the non-empty display name.
	submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ktoś Inny", "aaaaaaaaaaa")
	auth, _ = st.GetUserAuth(ctx, "ola.n")
	if auth.DisplayName != "Ola Nowak" {
		t.Errorf("display name overwritten: %q", auth.DisplayName)
	}
	// All three votes carried the same account, so each replaced the previous
	// one: the account keeps a single submission per voting ("newest wins"),
	// which is what stops a logged-in voter from multiplying their votes.
	subs, _ := st.ListUserSubmissions(ctx, "ola.n")
	if len(subs) != 1 {
		t.Errorf("user has %d submissions, want 1 (the account's votes replace each other)", len(subs))
	}
}

func TestAccountFieldValidation(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	tests := []struct {
		name string
		body string
	}{
		{"username only", `{"voter":"X","username":"ola","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
		{"pin only", `{"voter":"X","pin":"1234","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
		{"username too short", `{"voter":"X","username":"ol","pin":"1234","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
		{"username too long", `{"voter":"X","username":"` + strings.Repeat("a", 65) + `","pin":"1234","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
		{"username bad chars", `{"voter":"X","username":"olą!","pin":"1234","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
		{"pin too short", `{"voter":"X","username":"ola","pin":"123","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
		{"pin too long", `{"voter":"X","username":"ola","pin":"123456789","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
		{"pin not digits", `{"voter":"X","username":"ola","pin":"12a4","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, body, _ := postJSON(t, ts, "/api/votings/aaaaaaaaaaa/submissions", tt.body)
			if code != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s", code, body)
			}
			if !strings.Contains(body, "username and pin must be provided together") {
				t.Errorf("body = %s", body)
			}
		})
	}
}

// --- GET /me -------------------------------------------------------------------

// meLogin posts the dashboard's own login form (POST /me) and returns the
// cookie it sets. It fails the test on anything but the expected 303, which
// lands on the dashboard (mePath) — never on the cookie's own scope ("/"), and
// never on a "next" page, because this helper sends none.
func meLogin(t *testing.T, ts *httptest.Server, username, pin string) *http.Cookie {
	t.Helper()
	status, body, hdr := postFormAuth(t, ts, "/me", "", "",
		url.Values{"username": {username}, "pin": {pin}})
	if status != http.StatusSeeOther {
		t.Fatalf("dashboard login: status = %d, want 303 (body: %s)", status, body)
	}
	if got := hdr.Get("Location"); got != mePath {
		t.Errorf("login redirects to %q, want %q", got, mePath)
	}
	for _, c := range (&http.Response{Header: hdr}).Cookies() {
		if c.Name == userCookieName {
			return c
		}
	}
	t.Fatalf("login set no %q cookie (Set-Cookie: %v)", userCookieName, hdr.Values("Set-Cookie"))
	return nil
}

// userPinHash is the stored bcrypt hash of a fake account, the MAC key of its
// dashboard cookie.
func userPinHash(t *testing.T, st *memStore, username string) string {
	t.Helper()
	st.mu.Lock()
	defer st.mu.Unlock()
	u, ok := st.users[username]
	if !ok {
		t.Fatalf("the fake store has no account %q", username)
	}
	return u.PinHash
}

// TestMeLoginPage covers the lock itself: /me without a cookie answers the
// in-page login form (200), never a browser-native Basic auth challenge.
func TestMeLoginPage(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	code, body, hdr := getWithCookie(t, ts, "/me", nil)
	if code != http.StatusOK {
		t.Errorf("no cookie: status = %d, want 200 login page", code)
	}
	if got := hdr.Get("WWW-Authenticate"); got != "" {
		t.Errorf("WWW-Authenticate = %q, want none", got)
	}
	if got := hdr.Get("Content-Type"); !strings.Contains(got, "text/html") {
		t.Errorf("Content-Type = %q", got)
	}
	for _, want := range []string{
		`<header class="site-header">`,
		"← Easy Voting",
		"Twoje głosowania — zaloguj się",
		`<form method="post" action="/me">`,
		`name="username"`,
		`type="password" name="pin"`,
		`>Zaloguj się</button>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("login page missing %q", want)
		}
	}
	// Nothing of the dashboard leaks into the lock.
	if strings.Contains(body, "Nie masz jeszcze żadnych głosów.") {
		t.Errorf("login page renders the dashboard:\n%s", body)
	}
	if !strings.Contains(body, `<meta name="robots" content="noindex">`) {
		t.Errorf("login page is indexable:\n%s", body)
	}
}

// TestMeLoginRejectsBadCredentials: an unknown username, a wrong PIN and a
// malformed pair all re-render the form with a Polish error, set no cookie and
// answer 401 — the same answer for an unknown account, so /me cannot be used
// to enumerate usernames.
func TestMeLoginRejectsBadCredentials(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola", "aaaaaaaaaaa")

	check := func(name, username, pin, wantError string) {
		t.Helper()
		code, body, hdr := postFormAuth(t, ts, "/me", "", "",
			url.Values{"username": {username}, "pin": {pin}})
		if code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, code)
		}
		if !strings.Contains(body, wantError) {
			t.Errorf("%s: page missing %q:\n%s", name, wantError, body)
		}
		if !strings.Contains(body, `<form method="post" action="/me">`) {
			t.Errorf("%s: the answer is not the login form:\n%s", name, body)
		}
		if got := hdr.Values("Set-Cookie"); len(got) != 0 {
			t.Errorf("%s: set a cookie on failure: %v", name, got)
		}
		if got := hdr.Get("WWW-Authenticate"); got != "" {
			t.Errorf("%s: WWW-Authenticate = %q, want none", name, got)
		}
	}
	check("wrong pin", "ola.n", "0000", invalidLoginMsg)
	check("unknown user", "ghost", "1234", invalidLoginMsg)
	check("short username", "ab", "1234", "Podaj nazwę użytkownika")
	check("bad pin shape", "ola.n", "12ab", "Podaj nazwę użytkownika")
	check("empty form", "", "", "Podaj nazwę użytkownika")

	// The typed username survives the error so the form can be retried.
	_, body, _ := postFormAuth(t, ts, "/me", "", "", url.Values{"username": {"ghost"}, "pin": {"1234"}})
	if !strings.Contains(body, `value="ghost"`) {
		t.Errorf("the retried form does not keep the username:\n%s", body)
	}
}

// TestMeCookieFlow covers the documented cookie and the dashboard it opens:
// "username.hmac" (HMAC-SHA256 keyed by the stored bcrypt hash, message
// "user-panel:"+username), Path=/me, 30 days, HttpOnly, SameSite=Lax, not
// Secure.
func TestMeCookieFlow(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola", "aaaaaaaaaaa")

	cookie := meLogin(t, ts, "ola.n", "1234")
	if want := "ola.n." + userToken(userPinHash(t, st, "ola.n"), "ola.n"); cookie.Value != want {
		t.Errorf("cookie value = %q, want %q", cookie.Value, want)
	}
	for _, c := range []struct {
		name string
		ok   bool
		why  string
	}{
		{"Path", cookie.Path == userCookiePath, "Path = " + cookie.Path},
		{"HttpOnly", cookie.HttpOnly, "cookie is not HttpOnly"},
		{"SameSite", cookie.SameSite == http.SameSiteLaxMode, "cookie SameSite is not Lax"},
		{"MaxAge", cookie.MaxAge == authCookieMaxAge, "cookie is not a 30-day cookie"},
		{"Secure", !cookie.Secure, "cookie is Secure; the app also runs on http://localhost"},
	} {
		if !c.ok {
			t.Errorf("%s: %s", c.name, c.why)
		}
	}

	code, body, hdr := getWithCookie(t, ts, "/me", cookie)
	if code != http.StatusOK {
		t.Fatalf("dashboard with cookie: status = %d", code)
	}
	if got := hdr.Get("WWW-Authenticate"); got != "" {
		t.Errorf("dashboard sent WWW-Authenticate = %q", got)
	}
	for _, want := range []string{"Twoje głosowania", "Ola", "12 pkt", "Poza rankingiem: 0"} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
	if strings.Contains(body, `action="/me"`) {
		t.Errorf("the dashboard still shows the login form:\n%s", body)
	}
}

// TestMePinChangeInvalidatesCookie: the cookie is keyed by the stored hash, so
// a new PIN (a new hash) ends every session opened with the old one.
func TestMePinChangeInvalidatesCookie(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola", "aaaaaaaaaaa")
	cookie := meLogin(t, ts, "ola.n", "1234")

	hash, err := bcrypt.GenerateFromPassword([]byte("5678"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	st.users["ola.n"].PinHash = string(hash)
	st.mu.Unlock()

	code, body, _ := getWithCookie(t, ts, "/me", cookie)
	if code != http.StatusOK || !strings.Contains(body, "Twoje głosowania — zaloguj się") {
		t.Errorf("stale cookie: status = %d, want the login page again", code)
	}
	if strings.Contains(body, "12 pkt") {
		t.Errorf("a stale cookie still opened the dashboard:\n%s", body)
	}
}

// TestMeRejectsForgedCookies covers the MAC: no value, no MAC, a truncated or
// wrong MAC, another account's MAC and a swapped username all answer the login
// page instead of the dashboard.
func TestMeRejectsForgedCookies(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola", "aaaaaaaaaaa")
	submitWithAccount(t, ts, "ccccccccccc,ddddddddddd", "ola.two", "1234", "Ola", "ccccccccccc")

	olaHash := userPinHash(t, st, "ola.n")
	twoHash := userPinHash(t, st, "ola.two")
	cases := []struct {
		name  string
		value string
	}{
		{"empty", ""},
		{"username only", "ola.n"},
		{"trailing dot", "ola.n."},
		{"wrong hmac", "ola.n." + strings.Repeat("0", 64)},
		{"truncated hmac", "ola.n." + userToken(olaHash, "ola.n")[:32]},
		{"another account's hmac", "ola.n." + userToken(twoHash, "ola.two")},
		{"username swapped, hmac kept", "ola.two." + userToken(olaHash, "ola.n")},
		{"unknown account", "ghost." + userToken(olaHash, "ola.n")},
	}
	for _, tc := range cases {
		code, body, _ := getWithCookie(t, ts, "/me", &http.Cookie{Name: userCookieName, Value: tc.value})
		if code != http.StatusOK || !strings.Contains(body, "Twoje głosowania — zaloguj się") {
			t.Errorf("%s: status = %d, want the login page", tc.name, code)
		}
		if strings.Contains(body, "12 pkt") {
			t.Errorf("%s: a forged cookie opened the dashboard:\n%s", tc.name, body)
		}
	}
}

// TestMeRendersSubmissionsAcrossVotings: every voting section links its title
// to that voting's public short link /v/{code}; a submission without a managed
// voting keeps its heading but has no link.
func TestMeRendersSubmissionsAcrossVotings(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	// Two managed votings plus one codeless voting; the user votes in all.
	created1, _ := st.CreateVoting(context.Background(), "Ćwierćfinał 1", "aaaaaaaaaaa,bbbbbbbbbbb", nil)
	created2, _ := st.CreateVoting(context.Background(), "Ćwierćfinał 2", "ccccccccccc,ddddddddddd", nil)
	submitWithAccount(t, ts, "aaaaaaaaaaa,bbbbbbbbbbb", "ola.n", "1234", "Ola", "aaaaaaaaaaa")
	submitWithAccount(t, ts, "ccccccccccc,ddddddddddd", "ola.n", "1234", "Ola", "ccccccccccc")
	postJSON(t, ts, "/api/votings/eeeeeeeeeee,ffffffffffg/submissions",
		`{"voter":"Ola","username":"ola.n","pin":"1234","ranked":[{"id":"eeeeeeeeeee","artist":"E","title":"EE"}],"unranked":[{"id":"ffffffffffg","artist":"","title":""}]}`)

	code, body, _ := getWithCookie(t, ts, "/me", meLogin(t, ts, "ola.n", "1234"))
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	// The page carries the shared header linking back to the SPA at /.
	if !strings.Contains(body, `<header class="site-header">`) || !strings.Contains(body, "← Easy Voting") {
		t.Errorf("/me has no site header")
	}
	// Titles resolved from the managed votings link to their short link; the
	// codeless one falls back to its voting key, without a link.
	if want := `<h2><a href="/v/` + created1.Code + `">Ćwierćfinał 1</a></h2>`; !strings.Contains(body, want) {
		t.Errorf("/me missing %q:\n%s", want, body)
	}
	if want := `<h2><a href="/v/` + created2.Code + `">Ćwierćfinał 2</a></h2>`; !strings.Contains(body, want) {
		t.Errorf("/me missing %q:\n%s", want, body)
	}
	if want := "Głosowanie: <code>eeeeeeeeeee,ffffffffffg</code>"; !strings.Contains(body, want) {
		t.Errorf("/me missing %q", want)
	}
	// Sections are newest first.
	idx1 := strings.Index(body, "Ćwierćfinał 1")
	idx2 := strings.Index(body, "Ćwierćfinał 2")
	idx3 := strings.Index(body, "eeeeeeeeeee")
	if !(idx3 < idx2 && idx2 < idx1) {
		t.Errorf("submissions not newest first: idx codeless=%d, qf2=%d, qf1=%d", idx3, idx2, idx1)
	}
	if !strings.Contains(body, "Poza rankingiem: 1") {
		t.Errorf("unranked count missing")
	}
}

func TestMeEmptyState(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	// An account that never voted (created directly in the fake): the empty
	// state is about submissions, not about the login.
	st.mu.Lock()
	hash, err := bcrypt.GenerateFromPassword([]byte("9911"), bcrypt.MinCost)
	if err != nil {
		st.mu.Unlock()
		t.Fatal(err)
	}
	st.users["pusto"] = &fakeUser{Username: "pusto", PinHash: string(hash), DisplayName: "Pusto"}
	st.mu.Unlock()

	code, body, _ := getWithCookie(t, ts, "/me", meLogin(t, ts, "pusto", "9911"))
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if !strings.Contains(body, "Nie masz jeszcze żadnych głosów.") {
		t.Errorf("empty state missing:\n%s", body)
	}
}

func TestMeWorksAlongsideStaticDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>SPA</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	ts, _ := newTestServer(Config{StaticDir: dir})
	defer ts.Close()

	submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola", "aaaaaaaaaaa")

	code, _, _ := getWithCookie(t, ts, "/me", meLogin(t, ts, "ola.n", "1234"))
	if code != http.StatusOK {
		t.Errorf("/me with STATIC_DIR set: status = %d, want 200", code)
	}
	// The static SPA still works at /.
	code, body, _ := get(t, ts, "/")
	if code != http.StatusOK || !strings.Contains(body, "SPA") {
		t.Errorf("static / status = %d body = %q", code, body)
	}
	// History endpoint unaffected.
	code, _, _ = get(t, ts, "/api/votings/aaaaaaaaaaa/voters/Ola")
	if code != http.StatusOK {
		t.Errorf("history with STATIC_DIR: %d", code)
	}
}

// TestLoginEndpoint covers the SPA's "Zaloguj się" panel: a known username
// with its PIN answers the account, everything else answers 400/401 without
// leaking whether the account exists or anything about the stored hash.
func TestLoginEndpoint(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	// The account is created by a first vote, exactly like a real voter.
	if code, body := submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola Nowak", "aaaaaaaaaaa"); code != http.StatusCreated {
		t.Fatalf("seed status = %d, body = %s", code, body)
	}

	login := func(body string) (int, string) {
		t.Helper()
		code, respBody, _ := postJSON(t, ts, "/api/login", body)
		return code, respBody
	}

	// Correct credentials: the account, with its display name.
	code, body := login(`{"username":"ola.n","pin":"1234"}`)
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	var account struct {
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
	}
	if err := json.Unmarshal([]byte(body), &account); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, body)
	}
	if account.Username != "ola.n" || account.DisplayName != "Ola Nowak" {
		t.Errorf("account = %+v", account)
	}
	// Nothing about the PIN or its hash may come back.
	for _, leak := range []string{"pin", "1234", "$2a$", "$2b$"} {
		if strings.Contains(body, leak) {
			t.Errorf("login response leaks %q: %s", leak, body)
		}
	}

	// Wrong PIN and unknown username answer the same 401 (no enumeration).
	wrongPin := `{"username":"ola.n","pin":"9999"}`
	unknown := `{"username":"nobody.here","pin":"1234"}`
	codeWrong, bodyWrong := login(wrongPin)
	codeUnknown, bodyUnknown := login(unknown)
	if codeWrong != http.StatusUnauthorized || codeUnknown != http.StatusUnauthorized {
		t.Errorf("statuses = %d/%d, want 401/401", codeWrong, codeUnknown)
	}
	if bodyWrong != bodyUnknown {
		t.Errorf("different answers leak account existence: %q vs %q", bodyWrong, bodyUnknown)
	}

	// Malformed bodies and out-of-shape credentials are 400s.
	for _, bad := range []string{
		`{"username":`,
		`{}`,
		`{"username":"ab","pin":"1234"}`,
		`{"username":"ola.n","pin":"12"}`,
		`{"username":"ola n","pin":"1234"}`,
		`{"username":"ola.n","pin":"abcd"}`,
	} {
		if code, body := login(bad); code != http.StatusBadRequest {
			t.Errorf("body %s: status = %d (%s), want 400", bad, code, body)
		}
	}
}

// TestLoginOnlyTransportsJSON: a GET (or any non-POST) must not reach the
// handler, and CORS stays limited to POST/GET + Content-Type (the login body
// carries the credentials, so no custom headers are needed cross-origin).
func TestLoginMethodAndCORS(t *testing.T) {
	ts, _ := newTestServer(Config{AllowedOrigins: []string{"*"}})
	defer ts.Close()

	code, _, _ := get(t, ts, "/api/login")
	if code != http.StatusMethodNotAllowed && code != http.StatusNotFound {
		t.Errorf("GET /api/login = %d, want 405/404", code)
	}

	req, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/login", nil)
	req.Header.Set("Origin", "https://example.com")
	code, _, hdr := doRequest(t, ts, req)
	if code != http.StatusNoContent {
		t.Fatalf("preflight = %d", code)
	}
	if got := hdr.Get("Access-Control-Allow-Headers"); !strings.Contains(got, "Content-Type") {
		t.Errorf("Allow-Headers = %q, want Content-Type", got)
	}
	if got := hdr.Get("Access-Control-Allow-Methods"); !strings.Contains(got, "POST") {
		t.Errorf("Allow-Methods = %q, want POST", got)
	}
}

// storedSubmissionResponse is the answer of POST .../submissions.
type storedSubmissionResponse struct {
	ID       int64 `json:"id"`
	Received int   `json:"received"`
	Updated  bool  `json:"updated"`
}

// TestResubmissionReplacesTheVotersVote covers the "tylko najnowszy głos"
// rule: sending again with the same voter name replaces that voter's earlier
// submission (votes, points and all) instead of appending a second one that
// would double-count in totals and statistics.
func TestResubmissionReplacesTheVotersVote(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()

	post := func(body string) (int, string) {
		t.Helper()
		code, respBody, _ := postJSON(t, ts, vKeyURL, body)
		return code, respBody
	}

	// First vote: a > b, c unranked.
	if code, body := post(`{"voter":"Ala","ranked":[{"id":"aaaaaaaaaaa","artist":"A","title":"T"},{"id":"bbbbbbbbbbb","artist":"B","title":"U"}],"unranked":[{"id":"ccccccccccc","artist":"C","title":"V"}]}`); code != http.StatusCreated {
		t.Fatalf("first vote: status = %d, body = %s", code, body)
	}
	var created storedSubmissionResponse
	// Second vote from the same name: b > c only.
	code, body := post(`{"voter":"Ala","ranked":[{"id":"bbbbbbbbbbb","artist":"B","title":"U"},{"id":"ccccccccccc","artist":"C","title":"V"}],"unranked":[]}`)
	if code != http.StatusCreated {
		t.Fatalf("second vote: status = %d, body = %s", code, body)
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, body)
	}
	if !created.Updated {
		t.Errorf("second vote answered updated=false, want true (it replaced the first)")
	}

	// Exactly one submission, holding the newest points and nothing stale.
	subs, err := st.ListSubmissions(ctx, testKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 1 {
		t.Fatalf("stored %d submissions, want 1 (the second vote replaces the first): %+v", len(subs), subs)
	}
	if subs[0].ID != created.ID {
		t.Errorf("kept submission %d, want the newest (%d)", subs[0].ID, created.ID)
	}
	votes := subs[0].Votes
	if len(votes) != 2 {
		t.Fatalf("kept %d votes, want the 2 of the newest ranking: %+v", len(votes), votes)
	}
	if votes[0].VideoID != "bbbbbbbbbbb" || votes[0].Position == nil || *votes[0].Position != 1 || votes[0].Points != 12 {
		t.Errorf("votes[0] = %+v, want b first with 12", votes[0])
	}
	if votes[1].VideoID != "ccccccccccc" || votes[1].Points != 10 {
		t.Errorf("votes[1] = %+v, want c second with 10", votes[1])
	}

	// Totals count the newest vote only: no double counting.
	_, totalsBody, _ := get(t, ts, "/api/votings/"+testKey+"/totals")
	var totals struct {
		Totals []struct {
			ID     string `json:"id"`
			Points int    `json:"points"`
		} `json:"totals"`
	}
	if err := json.Unmarshal([]byte(totalsBody), &totals); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, totalsBody)
	}
	want := map[string]int{"bbbbbbbbbbb": 12, "ccccccccccc": 10}
	if len(totals.Totals) != len(want) {
		t.Fatalf("totals = %+v, want only the newest ranking's songs", totals.Totals)
	}
	for _, entry := range totals.Totals {
		if entry.Points != want[entry.ID] {
			t.Errorf("%s = %d points, want %d", entry.ID, entry.Points, want[entry.ID])
		}
	}
	if _, stale := want["aaaaaaaaaaa"]; stale {
		t.Error("test bug: a must not be in the newest ranking")
	}
	for _, entry := range totals.Totals {
		if entry.ID == "aaaaaaaaaaa" {
			t.Errorf("totals still count the replaced vote for a: %+v", entry)
		}
	}

	// The voter history shows the single current submission.
	_, histBody, _ := get(t, ts, "/api/votings/"+testKey+"/voters/Ala")
	var hist struct {
		Count       int `json:"count"`
		Submissions []struct {
			ID int64 `json:"id"`
		} `json:"submissions"`
	}
	if err := json.Unmarshal([]byte(histBody), &hist); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, histBody)
	}
	if hist.Count != 1 || len(hist.Submissions) != 1 || hist.Submissions[0].ID != created.ID {
		t.Errorf("history = %+v, want the one current submission %d", hist, created.ID)
	}

	// A different voter appends a second submission: two rows, two counts.
	bobCode, bobBody := post(`{"voter":"Bob","ranked":[{"id":"aaaaaaaaaaa","artist":"A","title":"T"}],"unranked":[]}`)
	if bobCode != http.StatusCreated {
		t.Fatalf("other voter: status = %d, body = %s", bobCode, bobBody)
	}
	var bob storedSubmissionResponse
	if err := json.Unmarshal([]byte(bobBody), &bob); err != nil {
		t.Fatal(err)
	}
	if bob.Updated {
		t.Errorf("a new voter's first vote answered updated=true")
	}
	subs, _ = st.ListSubmissions(ctx, testKey)
	if len(subs) != 2 {
		t.Errorf("stored %d submissions, want 2 (one per voter)", len(subs))
	}
}

// TestResubmissionAccountRule covers the account half of "newest wins": an
// account replaces its own earlier rows whatever voter name it used, and never
// touches another voter's rows — while an anonymous submission cannot delete a
// registered voter's row by typing their display name.
func TestResubmissionAccountRule(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()

	// A registered voter votes, then votes again under another display name.
	if code, body := submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola", "aaaaaaaaaaa"); code != http.StatusCreated {
		t.Fatalf("first account vote: %d %s", code, body)
	}
	if code, body := submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola Nowak", "aaaaaaaaaaa"); code != http.StatusCreated {
		t.Fatalf("second account vote: %d %s", code, body)
	}
	subs, err := st.ListSubmissions(ctx, "aaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 1 {
		t.Fatalf("stored %d submissions, want 1 (the account replaced its own row): %+v", len(subs), subs)
	}
	if subs[0].Voter != "Ola Nowak" {
		t.Errorf("kept voter = %q, want the newest display name", subs[0].Voter)
	}

	// An anonymous voter typing that account's display name must not delete it.
	if anonCode, anonBody, _ := postJSON(t, ts, "/api/votings/aaaaaaaaaaa/submissions",
		`{"voter":"Ola Nowak","ranked":[{"id":"aaaaaaaaaaa","artist":"A","title":"T"}],"unranked":[]}`); anonCode != http.StatusCreated {
		t.Fatalf("anonymous vote: %d %s", anonCode, anonBody)
	}
	subs, _ = st.ListSubmissions(ctx, "aaaaaaaaaaa")
	if len(subs) != 2 {
		t.Fatalf("stored %d submissions, want 2 (the account's row survives): %+v", len(subs), subs)
	}
	if subs[0].UserID != "ola.n" {
		t.Errorf("account row = %+v, want it kept and unchanged", subs[0])
	}

	// The account then votes once more: it replaces its own row plus the
	// anonymous row of the same name (the same person before logging in), and
	// leaves the other voter's row alone.
	if code, body := submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola Nowak", "aaaaaaaaaaa"); code != http.StatusCreated {
		t.Fatalf("third account vote: %d %s", code, body)
	}
	subs, _ = st.ListSubmissions(ctx, "aaaaaaaaaaa")
	if len(subs) != 1 {
		t.Fatalf("stored %d submissions, want 1 after the account voted again: %+v", len(subs), subs)
	}
	if subs[0].UserID != "ola.n" || subs[0].Voter != "Ola Nowak" {
		t.Errorf("kept = %+v, want the account's newest row", subs[0])
	}

	// A different account with the same display name is never deleted by it.
	if code, body := submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.two", "1234", "Ola Nowak", "aaaaaaaaaaa"); code != http.StatusCreated {
		t.Fatalf("other account vote: %d %s", code, body)
	}
	if code, body := submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola Nowak", "aaaaaaaaaaa"); code != http.StatusCreated {
		t.Fatalf("fourth account vote: %d %s", code, body)
	}
	subs, _ = st.ListSubmissions(ctx, "aaaaaaaaaaa")
	var accounts []string
	for _, sub := range subs {
		accounts = append(accounts, sub.UserID)
	}
	if len(subs) != 2 || accounts[0] != "ola.two" && accounts[1] != "ola.two" {
		t.Errorf("submissions = %+v, want one row per account (ola.n and ola.two)", subs)
	}
}
