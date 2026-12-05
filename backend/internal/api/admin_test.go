package api

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"easy-voting/backend/internal/store"
)

// --- admin panel ------------------------------------------------------------

const (
	// adminUser/adminPin are the account ADMIN_USERS lists in these tests.
	adminUser = "ola.admin"
	adminPin  = "4321"
	// plainUser/plainPin are a perfectly valid login that is not an admin.
	plainUser = "ola.voter"
	plainPin  = "1234"
)

// seedUser puts an account into the fake store, the way a stored submission
// would have created it.
func seedUser(t *testing.T, st *memStore, username, pin, displayName string) {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(pin), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.users[username] = &fakeUser{Username: username, PinHash: string(hash), DisplayName: displayName}
}

// newAdminServer builds a test server over the ESC fixture with the given
// ADMIN_USERS, holding one admin account and one ordinary account.
func newAdminServer(t *testing.T, admins ...string) (*httptest.Server, *memStore, *escFake) {
	t.Helper()
	esc := newESCFake()
	ts, st := newTestServer(Config{ESCStore: esc, AdminUsers: admins})
	t.Cleanup(ts.Close)
	seedUser(t, st, adminUser, adminPin, "Ola Admin")
	seedUser(t, st, plainUser, plainPin, "Ola")
	return ts, st, esc
}

// getWithCookie is declared in user_test.go; adminGet logs in as username and
// fetches path with the resulting cookie.
func adminGet(t *testing.T, ts *httptest.Server, path, username, pin string) (int, string, http.Header) {
	t.Helper()
	cookie := meLogin(t, ts, username, pin)
	return getWithCookie(t, ts, path, cookie)
}

// adminPost posts one entry edit as username.
func adminPost(t *testing.T, ts *httptest.Server, username, pin string, vals url.Values) (int, string, http.Header) {
	t.Helper()
	cookie := meLogin(t, ts, username, pin)
	return postFormAuthCookie(t, ts, adminEntryPath, cookie, vals)
}

// postFormAuthCookie is postFormAuth plus a cookie: the admin forms POST with
// the dashboard cookie, never with Basic auth.
func postFormAuthCookie(t *testing.T, ts *httptest.Server, path string, cookie *http.Cookie, vals url.Values) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(vals.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	return doRequest(t, ts, req)
}

// entryForm is one edit submission as the panel's form sends it.
func entryForm(year, country, oldPerformer, oldSong, performer, song, youtube string) url.Values {
	return url.Values{
		"year":          {year},
		"country_code":  {country},
		"old_performer": {oldPerformer},
		"old_song":      {oldSong},
		"performer":     {performer},
		"song":          {song},
		"youtube_url":   {youtube},
	}
}

// TestAdminPanelAccess pins the guard: the panel answers 404 to everybody it is
// not configured for — anonymous visitors without ADMIN_USERS, logged-in
// accounts that are not listed, and every request on a deployment that lists
// nobody — and only redirects an anonymous visitor to the login form when an
// admin could actually get in.
func TestAdminPanelAccess(t *testing.T) {
	t.Run("anonymous visitor is sent to the login form", func(t *testing.T) {
		ts, _, _ := newAdminServer(t, adminUser)

		code, body, hdr := get(t, ts, adminPath)
		if code != http.StatusSeeOther {
			t.Fatalf("status = %d, want 303 to the login form (body: %s)", code, body)
		}
		if got, want := hdr.Get("Location"), mePath+"?next=%2Fadmin"; got != want {
			t.Errorf("Location = %q, want %q", got, want)
		}
		if strings.Contains(body, "Panel administratora") {
			t.Errorf("the redirect leaks the panel:\n%s", body)
		}
	})

	t.Run("forged cookie counts as anonymous", func(t *testing.T) {
		ts, _, _ := newAdminServer(t, adminUser)

		code, _, hdr := getWithCookie(t, ts, adminPath,
			&http.Cookie{Name: userCookieName, Value: adminUser + "." + strings.Repeat("0", 64)})
		if code != http.StatusSeeOther || hdr.Get("Location") != mePath+"?next=%2Fadmin" {
			t.Errorf("status = %d, Location = %q, want the login redirect", code, hdr.Get("Location"))
		}
	})

	t.Run("logged-in non-admin gets 404", func(t *testing.T) {
		ts, _, _ := newAdminServer(t, adminUser)

		code, body, _ := adminGet(t, ts, adminPath, plainUser, plainPin)
		if code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body: %s)", code, body)
		}
		if strings.Contains(body, "Panel administratora") || strings.Contains(body, "Wpisy bez linku") {
			t.Errorf("the 404 leaks the panel:\n%s", body)
		}
	})

	t.Run("no ADMIN_USERS gets 404 even for a would-be admin", func(t *testing.T) {
		ts, _, _ := newAdminServer(t)

		if code, _, _ := get(t, ts, adminPath); code != http.StatusNotFound {
			t.Errorf("anonymous: status = %d, want 404 without ADMIN_USERS", code)
		}
		if code, body, _ := adminGet(t, ts, adminPath, adminUser, adminPin); code != http.StatusNotFound {
			t.Errorf("logged in: status = %d, want 404 without ADMIN_USERS (body: %s)", code, body)
		}
	})

	t.Run("non-admin POST gets 404 and writes nothing", func(t *testing.T) {
		ts, _, esc := newAdminServer(t, adminUser)

		code, _, _ := adminPost(t, ts, plainUser, plainPin,
			entryForm("2023", "nl", "Mia Nicolai & Dion Cooper", "Burning Daylight",
				"Renamed", "Renamed Song", "https://youtube.com/watch?v=AAAAAAAAAAA"))
		if code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", code)
		}
		for _, e := range esc.entries {
			if e.Performer == "Renamed" || e.Song == "Renamed Song" {
				t.Errorf("a non-admin write reached the store: %+v", e)
			}
		}
	})

	t.Run("admin user match is case-insensitive and trimmed", func(t *testing.T) {
		ts, _, _ := newAdminServer(t, "  OLA.Admin  ")

		if code, body, _ := adminGet(t, ts, adminPath, adminUser, adminPin); code != http.StatusOK {
			t.Errorf("status = %d, want 200 for a differently cased ADMIN_USERS entry (body: %s)", code, body)
		}
	})

	t.Run("without an ESC store the panel answers 503 to an admin", func(t *testing.T) {
		ts, st := newTestServer(Config{AdminUsers: []string{adminUser}})
		defer ts.Close()
		seedUser(t, st, adminUser, adminPin, "Ola Admin")

		if code, body, _ := adminGet(t, ts, adminPath, adminUser, adminPin); code != http.StatusServiceUnavailable {
			t.Errorf("status = %d, want 503 (body: %s)", code, body)
		}
	})
}

// TestAdminPanelRenders covers the page itself: the shared header, the private
// metadata, the missing-link list and a search box — all server-rendered, no
// JavaScript involved.
func TestAdminPanelRenders(t *testing.T) {
	ts, _, _ := newAdminServer(t, adminUser)

	code, body, hdr := adminGet(t, ts, adminPath, adminUser, adminPin)
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", code, body)
	}
	if got := hdr.Get("Content-Type"); !strings.Contains(got, "text/html") {
		t.Errorf("Content-Type = %q", got)
	}
	for _, want := range []string{
		`<header class="site-header">`,
		"← Easy Voting",
		"<h1>Panel administratora — " + adminUser + "</h1>",
		`<meta name="robots" content="noindex">`,
		"<h2>Wpisy bez linku YouTube</h2>",
		"6 wpisów",
		`<form class="admin-search" method="get" action="/admin">`,
		`<input type="text" name="q" value=""`,
		">Szukaj</button>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("panel missing %q", want)
		}
	}
	// No edit form before a search: the panel shows the to-do list only.
	if strings.Contains(body, `action="`+adminEntryPath+`"`) {
		t.Errorf("the panel renders edit forms without a search:\n%s", body)
	}
}

// TestAdminMissingLinkList pins the motivating list: every entry without a
// YouTube link, with its year, country, performer and song — and no entry that
// already has one.
func TestAdminMissingLinkList(t *testing.T) {
	ts, _, esc := newAdminServer(t, adminUser)

	_, body, _ := adminGet(t, ts, adminPath, adminUser, adminPin)

	without := make([]string, 0, len(esc.entries))
	for _, e := range esc.entries {
		if strings.TrimSpace(e.YouTubeURL) == "" {
			without = append(without, e.Performer)
		}
	}
	if len(without) == 0 {
		t.Fatal("fixture has no entry without a YouTube link")
	}
	for _, performer := range without {
		// Only the missing-link section is rendered on a bare /admin, so a
		// performer with a link must appear zero times: check the rows.
		if !strings.Contains(body, "<td>"+html.EscapeString(performer)+"</td>") {
			t.Errorf("missing-link list lacks %q", performer)
		}
	}
	// "Loreen" has a link, so the list must not show her at all.
	if strings.Contains(body, "Loreen") {
		t.Errorf("the missing-link list shows an entry that has a link:\n%s", body)
	}
	// The list is a table of the four identity columns.
	for _, want := range []string{"<th>Rok</th>", "<th>Kraj</th>", "<th>Wykonawca</th>", "<th>Tytuł</th>"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing-link table lacks %q", want)
		}
	}
}

// TestAdminSearchRendersPrefilledForm covers the search: it reuses the public
// trigram search, and each hit arrives as one POST form per entry with the
// current values already filled in, plus its identity in hidden fields.
func TestAdminSearchRendersPrefilledForm(t *testing.T) {
	ts, _, _ := newAdminServer(t, adminUser)

	code, body, _ := adminGet(t, ts, adminPath+"?q=loreen", adminUser, adminPin)
	if code != http.StatusOK {
		t.Fatalf("status = %d (body: %s)", code, body)
	}
	for _, want := range []string{
		`<form class="entry-form" method="post" action="/admin/esc/entry">`,
		`<input type="hidden" name="year" value="2023">`,
		`<input type="hidden" name="country_code" value="se">`,
		`<input type="hidden" name="old_performer" value="Loreen">`,
		`<input type="hidden" name="old_song" value="Tattoo">`,
		`<input type="hidden" name="q" value="loreen">`,
		`<input type="text" name="performer" value="Loreen" maxlength="300" required>`,
		`<input type="text" name="song" value="Tattoo" maxlength="300" required>`,
		`name="youtube_url" value="https://youtube.com/watch?v=P00HMxdsVZI"`,
		">Zapisz</button>",
		"1 — pokazano najwyżej",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("search result missing %q", want)
		}
	}

	// A query with no hits says so, in Polish, instead of an empty page.
	_, body, _ = adminGet(t, ts, adminPath+"?q=nikt%20taki", adminUser, adminPin)
	if !strings.Contains(body, "Brak wyników") {
		t.Errorf("an empty search does not say so:\n%s", body)
	}
}

// TestAdminEditSavesEntry is the edit flow: prefill, save, and the panel (and
// the store) carrying the new values — including the link, which leaves the
// missing-link list.
func TestAdminEditSavesEntry(t *testing.T) {
	ts, _, esc := newAdminServer(t, adminUser)

	code, body, _ := adminPost(t, ts, adminUser, adminPin,
		entryForm("2023", "nl", "Mia Nicolai & Dion Cooper", "Burning Daylight",
			"Mia Nicolai & Dion Cooper", "Burning Daylight",
			"https://www.youtube.com/watch?v=aq1CMLD6HmU"))
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", code, body)
	}
	if !strings.Contains(body, `<p class="ok">`+adminSavedNotice+`</p>`) {
		t.Errorf("the saved panel does not say %q:\n%s", adminSavedNotice, body)
	}

	var saved []string
	for _, e := range esc.entries {
		if e.Year == 2023 && e.CountryCode == "nl" {
			saved = append(saved, e.Performer+"|"+e.Song+"|"+e.YouTubeURL)
			if !e.HasYouTube {
				t.Errorf("HasYouTube = false after a save with a link")
			}
		}
	}
	if len(saved) != 1 || saved[0] != "Mia Nicolai & Dion Cooper|Burning Daylight|https://www.youtube.com/watch?v=aq1CMLD6HmU" {
		t.Errorf("stored entry = %v, want the edited values", saved)
	}

	// The entry left the missing-link list; the notice survives on the page.
	_, body, _ = adminGet(t, ts, adminPath, adminUser, adminPin)
	if strings.Contains(body, "Mia Nicolai & Dion Cooper") {
		t.Errorf("the fixed entry is still listed as missing a link:\n%s", body)
	}
	if !strings.Contains(body, "5 wpisów") {
		t.Errorf("the missing-link count did not drop:\n%s", body)
	}
}

// TestAdminEditRenamesEntry: performer and song are editable too, and the
// unique identity key follows them (a rename is not a new row).
func TestAdminEditRenamesEntry(t *testing.T) {
	ts, _, esc := newAdminServer(t, adminUser)

	code, body, _ := adminPost(t, ts, adminUser, adminPin,
		entryForm("1969", "es", "Salomé", "Vivo cantando",
			"Salomé (Spain)", "Vivo Cantando", "https://youtube.com/watch?v=AAAAAAAAAAA"))
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", code, body)
	}
	found := false
	for _, e := range esc.entries {
		if e.Year == 1969 && e.CountryCode == "es" {
			found = true
			if e.Performer != "Salomé (Spain)" || e.Song != "Vivo Cantando" {
				t.Errorf("renamed entry = %q / %q", e.Performer, e.Song)
			}
		}
	}
	if !found {
		t.Fatal("the 1969 Spain entry vanished from the store")
	}
}

// TestAdminEditClearsLink: an empty link field clears the link (the column goes
// back to "missing"), which is how a fan upload gets dropped.
func TestAdminEditClearsLink(t *testing.T) {
	ts, _, esc := newAdminServer(t, adminUser)

	code, body, _ := adminPost(t, ts, adminUser, adminPin,
		entryForm("2023", "se", "Loreen", "Tattoo", "Loreen", "Tattoo", ""))
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", code, body)
	}
	for _, e := range esc.entries {
		if e.Year == 2023 && e.CountryCode == "se" {
			if e.YouTubeURL != "" || e.HasYouTube {
				t.Errorf("link not cleared: %q (has=%v)", e.YouTubeURL, e.HasYouTube)
			}
		}
	}
}

// TestAdminEditValidation covers the refusals that leave the store untouched:
// an unusable link, empty names, a broken identity and a path that is not a
// YouTube watch page at all.
func TestAdminEditValidation(t *testing.T) {
	ts, _, esc := newAdminServer(t, adminUser)

	cases := []struct {
		name string
		vals url.Values
		want string
	}{
		{"vimeo link", entryForm("2023", "nl", "Mia Nicolai & Dion Cooper", "Burning Daylight",
			"Mia Nicolai & Dion Cooper", "Burning Daylight", "https://vimeo.com/12345"), adminInvalidURLMsg},
		{"plain http", entryForm("2023", "nl", "Mia Nicolai & Dion Cooper", "Burning Daylight",
			"Mia Nicolai & Dion Cooper", "Burning Daylight", "http://youtube.com/watch?v=aq1CMLD6HmU"), adminInvalidURLMsg},
		{"short link", entryForm("2023", "nl", "Mia Nicolai & Dion Cooper", "Burning Daylight",
			"Mia Nicolai & Dion Cooper", "Burning Daylight", "https://youtu.be/aq1CMLD6HmU"), adminInvalidURLMsg},
		{"playlist link", entryForm("2023", "nl", "Mia Nicolai & Dion Cooper", "Burning Daylight",
			"Mia Nicolai & Dion Cooper", "Burning Daylight",
			"https://www.youtube.com/playlist?list=PL123"), adminInvalidURLMsg},
		{"empty performer", entryForm("2023", "nl", "Mia Nicolai & Dion Cooper", "Burning Daylight",
			"", "Burning Daylight", ""), adminInvalidNamesMsg},
		{"empty song", entryForm("2023", "nl", "Mia Nicolai & Dion Cooper", "Burning Daylight",
			"Mia Nicolai & Dion Cooper", "", ""), adminInvalidNamesMsg},
		{"no identity", entryForm("2023", "nl", "", "Burning Daylight",
			"Mia Nicolai & Dion Cooper", "Burning Daylight", ""), adminInvalidEntryMsg},
		{"bad year", entryForm("abcd", "nl", "Mia Nicolai & Dion Cooper", "Burning Daylight",
			"Mia Nicolai & Dion Cooper", "Burning Daylight", ""), adminInvalidEntryMsg},
		{"bad country", entryForm("2023", "POLSKA", "Mia Nicolai & Dion Cooper", "Burning Daylight",
			"Mia Nicolai & Dion Cooper", "Burning Daylight", ""), adminInvalidEntryMsg},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, body, _ := adminPost(t, ts, adminUser, adminPin, tc.vals)
			if code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", code)
			}
			// The messages travel through html/template, so "<id>" arrives escaped.
			if !strings.Contains(body, html.EscapeString(tc.want)) {
				t.Errorf("page missing %q:\n%s", tc.want, body)
			}
			// The rejected values come back in a form of their own, so the
			// admin can correct them without searching again.
			if !strings.Contains(body, "<h2>Popraw wpis</h2>") {
				t.Errorf("the page does not offer the rejected entry for correction:\n%s", body)
			}
			if got := tc.vals.Get("performer"); got != "" &&
				!strings.Contains(body, `name="performer" value="`+html.EscapeString(got)+`"`) {
				t.Errorf("the typed performer %q is not kept", got)
			}
			for _, e := range esc.entries {
				if e.Performer == "Mia Nicolai & Dion Cooper" && e.YouTubeURL != "" {
					t.Errorf("a rejected edit changed the store: %+v", e)
				}
			}
		})
	}
}

// TestAdminEditCollision: renaming an entry onto another entry's identity key
// is refused with a Polish message, and nothing is written.
func TestAdminEditCollision(t *testing.T) {
	ts, _, esc := newAdminServer(t, adminUser)
	// The identity key is (year, country_code, performer, song), so a collision
	// needs a second entry of the same edition and country: the fixture holds
	// one entry per country, so this adds Poland's second 2023 row.
	esc.mu.Lock()
	esc.entries = append(esc.entries, store.ESCEntry{
		Year: 2023, CountryCode: "pl", NameEN: "Poland", NamePL: "Polska",
		Performer: "Blanka", Song: "Solo (remix)",
	})
	esc.mu.Unlock()

	code, body, _ := adminPost(t, ts, adminUser, adminPin,
		entryForm("2023", "pl", "Blanka", "Solo (remix)",
			"Blanka", "Solo", ""))
	if code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body: %s)", code, body)
	}
	if !strings.Contains(body, adminDuplicateMsg) {
		t.Errorf("page missing the collision message %q:\n%s", adminDuplicateMsg, body)
	}
	var remix *store.ESCEntry
	for i, e := range esc.entries {
		if e.Year == 2023 && e.CountryCode == "pl" && e.Song == "Solo (remix)" {
			remix = &esc.entries[i]
		}
	}
	if remix == nil {
		t.Fatal("the seeded 2023 Poland entry vanished")
	}
	if remix.Song != "Solo (remix)" {
		t.Errorf("the refused rename reached the store: %+v", remix)
	}
}

// TestAdminEditUnknownEntry: the identity in the form no longer matches a row
// (someone else changed it first) — a 404 with a Polish message, no write.
func TestAdminEditUnknownEntry(t *testing.T) {
	ts, _, _ := newAdminServer(t, adminUser)

	code, body, _ := adminPost(t, ts, adminUser, adminPin,
		entryForm("2023", "pl", "Nobody", "Nothing",
			"Somebody", "Something", ""))
	if code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body: %s)", code, body)
	}
	if !strings.Contains(body, adminMissingMsg) {
		t.Errorf("page missing %q:\n%s", adminMissingMsg, body)
	}
}

// TestMeAdminLink: the dashboard only shows the way into the panel to an
// account ADMIN_USERS lists, so an admin discovers the page without a
// bookmark — and everybody else never sees it.
func TestMeAdminLink(t *testing.T) {
	ts, _, _ := newAdminServer(t, adminUser)

	_, body, _ := adminGet(t, ts, mePath, adminUser, adminPin)
	if !strings.Contains(body, `<a href="/admin">Panel administratora</a>`) {
		t.Errorf("the admin dashboard has no link to the panel:\n%s", body)
	}

	_, body, _ = adminGet(t, ts, mePath, plainUser, plainPin)
	if strings.Contains(body, "Panel administratora") {
		t.Errorf("a non-admin dashboard links the panel:\n%s", body)
	}
}

// TestAdminCookieScope pins the cookie change the panel needs: the dashboard
// cookie keeps its name, value and MAC scheme but is now scoped to "/", so the
// browser sends the very same cookie to /me and to /admin.
func TestAdminCookieScope(t *testing.T) {
	ts, st, _ := newAdminServer(t, adminUser)

	cookie := meLogin(t, ts, adminUser, adminPin)
	if cookie.Path != "/" {
		t.Errorf("cookie Path = %q, want \"/\" (a /me-scoped cookie is never sent to /admin)", cookie.Path)
	}
	if cookie.Path != userCookiePath {
		t.Errorf("cookie Path = %q, want userCookiePath %q", cookie.Path, userCookiePath)
	}
	// The value scheme is untouched: "<username>.<HMAC of userToken>".
	if want := adminUser + "." + userToken(userPinHash(t, st, adminUser), adminUser); cookie.Value != want {
		t.Errorf("cookie value = %q, want %q", cookie.Value, want)
	}

	// One cookie, both pages.
	if code, body, _ := getWithCookie(t, ts, mePath, cookie); code != http.StatusOK ||
		!strings.Contains(body, "Twoje głosowania") {
		t.Errorf("/me with the new cookie: status = %d", code)
	}
	if code, body, _ := getWithCookie(t, ts, adminPath, cookie); code != http.StatusOK ||
		!strings.Contains(body, "Panel administratora") {
		t.Errorf("/admin with the new cookie: status = %d (body: %s)", code, body)
	}
}

// TestMeLoginNextPath: the admin panel sends an anonymous visitor to
// /me?next=/admin, the login form carries that target through, and a successful
// login lands on the panel. Anything that is not a path on this site is
// dropped, so the form cannot be used as an open redirect.
func TestMeLoginNextPath(t *testing.T) {
	ts, _, _ := newAdminServer(t, adminUser)

	// The form the panel's redirect shows carries the target.
	code, body, _ := get(t, ts, mePath+"?next=%2Fadmin")
	if code != http.StatusOK {
		t.Fatalf("login page: status = %d", code)
	}
	if !strings.Contains(body, `<input type="hidden" name="next" value="/admin">`) {
		t.Errorf("the login form does not carry next=%s:\n%s", adminPath, body)
	}

	// A successful login honours it.
	code, body, hdr := postFormAuth(t, ts, mePath, "", "",
		url.Values{"username": {adminUser}, "pin": {adminPin}, "next": {adminPath}})
	if code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303 (body: %s)", code, body)
	}
	if got, want := hdr.Get("Location"), adminPath; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}

	// Without a target the dashboard stays the destination.
	_, _, hdr = postFormAuth(t, ts, mePath, "", "",
		url.Values{"username": {adminUser}, "pin": {adminPin}})
	if got, want := hdr.Get("Location"), mePath; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}

	// Off-site, scheme-relative, backslash and over-long targets are dropped.
	for _, next := range []string{
		"https://evil.example/x",
		"//evil.example/x",
		`/\evil.example`,
		"javascript:alert(1)",
		"/" + strings.Repeat("a", maxNextPathLen),
	} {
		code, body, hdr = postFormAuth(t, ts, mePath, "", "",
			url.Values{"username": {adminUser}, "pin": {adminPin}, "next": {next}})
		if code != http.StatusSeeOther {
			t.Fatalf("next=%q: status = %d (body: %s)", next, code, body)
		}
		if got, want := hdr.Get("Location"), mePath; got != want {
			t.Errorf("next=%q: Location = %q, want %q", next, got, want)
		}
	}

	// A failed login keeps the target in the form it re-renders.
	code, body, _ = postFormAuth(t, ts, mePath, "", "",
		url.Values{"username": {adminUser}, "pin": {"0000"}, "next": {adminPath}})
	if code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", code)
	}
	if !strings.Contains(body, `<input type="hidden" name="next" value="/admin">`) {
		t.Errorf("the failed login dropped next:\n%s", body)
	}
}

// TestSafeNextPath pins the validator itself.
func TestSafeNextPath(t *testing.T) {
	ok := []string{"/admin", "/me", "/admin?x=1", "/esc/2023"}
	for _, next := range ok {
		if got := safeNextPath(next); got != next {
			t.Errorf("safeNextPath(%q) = %q, want it kept", next, got)
		}
	}
	bad := []string{"", " ", "admin", "https://evil.example", "//evil.example", `/\evil.example`,
		"/a\nb", "/" + strings.Repeat("a", maxNextPathLen)}
	for _, next := range bad {
		if got := safeNextPath(next); got != "" {
			t.Errorf("safeNextPath(%q) = %q, want \"\"", next, got)
		}
	}
}

// TestParseAdminUsers covers the ADMIN_USERS value: comma-separated, spaces
// trimmed, empty entries dropped, and an empty value meaning "nobody".
func TestParseAdminUsers(t *testing.T) {
	cases := []struct {
		value string
		want  []string
	}{
		{"", nil},
		{"   ", nil},
		{",,", nil},
		{"ola", []string{"ola"}},
		{" ola , bartek ,, ", []string{"ola", "bartek"}},
		{"Ola.Admin", []string{"Ola.Admin"}},
	}
	for _, c := range cases {
		got := ParseAdminUsers(c.value)
		if len(got) != len(c.want) {
			t.Errorf("ParseAdminUsers(%q) = %q, want %q", c.value, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("ParseAdminUsers(%q) = %q, want %q", c.value, got, c.want)
			}
		}
	}
}

// TestAdminFormsAreEscaped guards the templates: a performer carrying markup is
// escaped in the missing-link table and in the form values alike.
func TestAdminFormsAreEscaped(t *testing.T) {
	ts, _, esc := newAdminServer(t, adminUser)
	esc.mu.Lock()
	esc.entries = append(esc.entries, storeEntryWithMarkup())
	esc.mu.Unlock()

	_, body, _ := adminGet(t, ts, adminPath+"?q=%22%3E%3Cscript%3E", adminUser, adminPin)
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Errorf("unescaped markup in the panel:\n%s", body)
	}
}

// TestAdminPanelJSONShape is a small guard on the ESC fixture itself: the fake
// store must keep its "no link" entries distinguishable from the linked ones,
// which the panel's assertions rely on.
func TestAdminPanelFixtureShape(t *testing.T) {
	esc := newESCFake()
	var without, with int
	for _, e := range esc.entries {
		if strings.TrimSpace(e.YouTubeURL) == "" {
			without++
			continue
		}
		with++
		if !e.HasYouTube {
			t.Errorf("entry %d/%s has a link but HasYouTube is false", e.Year, e.CountryCode)
		}
	}
	if without == 0 || with == 0 {
		t.Fatalf("fixture has %d entries without a link and %d with one, want both", without, with)
	}
}

// storeEntryWithMarkup is an entry whose names try to break out of the HTML.
func storeEntryWithMarkup() store.ESCEntry {
	return store.ESCEntry{
		Year: 2023, CountryCode: "es", NameEN: "Spain", NamePL: "Hiszpania",
		Performer: `<script>alert(1)</script>`, Song: `"><img src=x>`,
	}
}

// TestAdminEditJSONBodyIgnored: the write handler reads a form body only, so a
// JSON POST is a rejected edit (Polish 400), never a silent write.
func TestAdminEditJSONBody(t *testing.T) {
	ts, _, _ := newAdminServer(t, adminUser)
	cookie := meLogin(t, ts, adminUser, adminPin)

	req, err := http.NewRequest(http.MethodPost, ts.URL+adminEntryPath,
		strings.NewReader(`{"year":2023,"performer":"Loreen"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	code, body, _ := doRequest(t, ts, req)
	if code != http.StatusBadRequest || !strings.Contains(body, adminInvalidEntryMsg) {
		t.Errorf("status = %d, body = %s, want the 400 validation page", code, body)
	}
	var probe map[string]any
	if json.Unmarshal([]byte(body), &probe) == nil {
		t.Errorf("the answer is JSON, want the panel page")
	}
}
