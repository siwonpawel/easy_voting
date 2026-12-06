package api

import (
	"crypto/hmac"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"easy-voting/backend/internal/store"
)

// loginRequest is the JSON body of POST /api/login.
type loginRequest struct {
	Username string `json:"username"`
	Pin      string `json:"pin"`
}

// registerRequest is the JSON body of POST /api/register. DisplayName is the
// optional "Imię/pseudonim" of the create-account form: empty means the
// username stands in for it, exactly as an account created by a vote behaves.
type registerRequest struct {
	Username    string `json:"username"`
	Pin         string `json:"pin"`
	DisplayName string `json:"displayName"`
}

// The registration endpoint's Polish answers: the SPA shows them verbatim, so
// they say what to fix rather than echoing the field names.
const (
	registerInvalidJSONMsg   = "Nieprawidłowe dane formularza — spróbuj ponownie."
	registerUsernameMsg      = "Nazwa użytkownika: 3–64 znaki (litery, cyfry, kropka, kreska, podkreślenie)."
	registerPinMsg           = "PIN: 4–8 cyfr."
	registerDisplayNameMsg   = "Imię/pseudonim: 2–64 znaki (albo zostaw puste)."
	registerAccountExistsMsg = "Konto o tej nazwie już istnieje."
	registerFailedMsg        = "Nie udało się utworzyć konta — spróbuj ponownie."
	// The optional display name is 2–64 characters, like the SPA's own rule.
	minDisplayNameLen = 2
	maxDisplayNameLen = 64
)

// loginResponse is the account the SPA keeps for the browser tab. It never
// carries the PIN or the hash: the SPA resends the PIN it already has with
// every submission, and the store verifies it again there.
type loginResponse struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

// The personal dashboard (/me) unlocks exactly like the organizer panel: an
// in-page form on /me itself (no HTTP Basic auth, so no browser password
// popup), then one stateless cookie holding "<username>.<hmac>", the MAC of
// userToken (see authcookie.go for the scheme both lock pages share).
const (
	// userCookieName is the dashboard cookie's name.
	userCookieName = "easy_voting_user"
	// userTokenPrefix domain-separates the MAC from the stats panel's, so a
	// stats cookie can never open a dashboard and vice versa.
	userTokenPrefix = "user-panel:"
	// userCookiePath is the Path attribute of the cookie. It used to be "/me",
	// the one page that read it; the admin panel reads the same cookie at
	// /admin, and a browser only sends a cookie to paths its Path attribute
	// covers, so the scope had to broaden to the whole site. The name, the
	// value and the MAC scheme are unchanged, so /me keeps accepting every
	// cookie it ever issued — an old Path=/me cookie is simply never sent to
	// /admin, which asks such a user to log in once more.
	userCookiePath = "/"
	// mePath is the dashboard's own address: the login form's action, the
	// default target after a successful login and the page an anonymous
	// admin-panel visitor is sent to.
	mePath = "/me"
	// invalidLoginMsg is the one answer for an unknown username and a wrong
	// PIN, so the form cannot enumerate accounts.
	invalidLoginMsg = "Nieprawidłowa nazwa użytkownika lub PIN."
	// maxNextPathLen bounds the "next" field a login may carry, so a crafted
	// link cannot turn the login into a redirect to an arbitrarily long path.
	maxNextPathLen = 200
)

// meLoginTemplate is the dashboard's in-page login form. All dynamic values
// are inserted through html/template's contextual auto-escaping.
var meLoginTemplate = template.Must(template.New("me-login").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Twoje głosowania — Easy Voting</title>
{{privateMetaTags "Twoje głosowania"}}
<style>` + panelStyle + `</style>
</head>
<body>
` + siteHeader + `
<h1>Twoje głosowania — zaloguj się</h1>
<p class="hint">Panel pokazuje każde głosowanie, w którym oddałeś głos. Zaloguj się nazwą
  użytkownika i PIN-em, których użyłeś przy głosowaniu na konto.</p>
{{if .Error}}<p class="error">{{.Error}}</p>{{end}}
<form method="post" action="/me">
  {{if .Next}}<input type="hidden" name="next" value="{{.Next}}">{{end}}
  <label>Nazwa użytkownika
    <input type="text" name="username" value="{{.Username}}" autocomplete="username"
      spellcheck="false" required autofocus>
  </label>
  <label>PIN
    <input type="password" name="pin" inputmode="numeric" autocomplete="current-password" required>
  </label>
  <p><button type="submit">Zaloguj się</button></p>
</form>
</body>
</html>
`))

// meTemplate renders the personal dashboard: every submission the logged-in
// user ever sent, newest first, across all votings. All dynamic values are
// inserted through html/template's contextual auto-escaping.
var meTemplate = template.Must(template.New("me").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Twoje głosowania — Easy Voting</title>
{{privateMetaTags "Twoje głosowania"}}
<style>` + siteHeaderStyle + `
  :root { color-scheme: dark; }
  body { background: #14141c; color: #e8e8ef; font-family: system-ui, -apple-system, sans-serif;
         margin: 0 auto; max-width: 60rem; padding: 1.5rem 1rem 3rem; }
  h1 { font-size: 1.5rem; margin-bottom: .3rem; }
  h2 { font-size: 1.05rem; color: #c3c3dd; margin: 0 0 .4rem; }
  h2 a { color: #cbd3f5; }
  code { background: #2c2c44; padding: .1rem .35rem; border-radius: .3rem;
         word-break: break-all; font-size: .85em; }
  section { background: #1d1d29; border: 1px solid #2c2c44; border-radius: .5rem;
            padding: .9rem 1.25rem 1.25rem; margin: 1.25rem 0; }
  .count { color: #a6a6c3; margin: .2rem 0 .4rem; }
  .sub-head { color: #a6a6c3; margin: 0 0 .3rem; }
  .empty { color: #a6a6c3; font-style: italic; margin-top: 2rem; }
  .pts { font-weight: 600; color: #ffd76e; }
  ol { padding-left: 1.4rem; margin: .3rem 0; }
  ol li { margin: .15rem 0; }
  h2.section-title { font-size: 1.2rem; color: #e8e8ef; margin: 2rem 0 .5rem; }
  ul.created { list-style: none; padding: 0; margin: 0; display: grid; gap: .5rem; }
  ul.created li { border-bottom: 1px solid #2c2c44; padding-bottom: .4rem; }
  ul.created li:last-child { border-bottom: 0; padding-bottom: 0; }
  .status { font-weight: 600; color: #ffd76e; }
  /* Each created voting's way into its panel: the creator's session opens it
     without the PIN. */
  .stats-link { margin-left: .35rem; font-size: .9em; }
  .dates { color: #a6a6c3; font-size: .85em; display: block; margin-top: .15rem; }
  /* The session's way out: logging out clears the browser's cookie. */
  .logout { margin: 0 0 1rem; }
  .logout button { background: #37375a; color: #e8e8ef; border: 1px solid #4c4c7a;
                   border-radius: .3rem; padding: .35rem .9rem; font: inherit; cursor: pointer; }
  .logout button:hover { background: #4c4c7a; }
  /* The admin panel link, shown to an account listed in ADMIN_USERS only. */
  .admin-link { margin: 0 0 1rem; }
  .admin-link a { display: inline-block; background: #37375a; color: #e8e8ef;
                  border: 1px solid #4c4c7a; border-radius: .3rem; padding: .35rem .9rem;
                  text-decoration: none; }
  .admin-link a:hover { background: #4c4c7a; }
</style>
</head>
<body>
` + siteHeader + `
<h1>Twoje głosowania{{if .DisplayName}} — {{.DisplayName}}{{else}} — {{.Username}}{{end}}</h1>
<p class="logout"><form method="post" action="/me/logout"><button type="submit">Wyloguj</button></form></p>
{{if .IsAdmin}}<p class="admin-link"><a href="/admin">Panel administratora</a></p>{{end}}
{{if .Submissions}}
{{range .Submissions}}
<section>
  <h2>{{if .VotingURL}}<a href="{{.VotingURL}}">{{.VotingTitle}}</a>{{else if .VotingTitle}}{{.VotingTitle}}{{else}}Głosowanie: <code>{{.VotingKey}}</code>{{end}}</h2>
  <p class="sub-head">Data: {{.CreatedAt}} — Głosujący: {{if .Voter}}{{.Voter}}{{else}}—{{end}}</p>
  <ol>
    {{range .Ranked}}<li><span class="pts">{{.Points}} pkt</span> — {{.Label}}</li>{{end}}
  </ol>
  <p class="count">Poza rankingiem: {{.UnrankedCount}}</p>
</section>
{{end}}
{{else}}
<p class="empty">Nie masz jeszcze żadnych głosów.</p>
{{end}}
<h2 class="section-title">Utworzone głosowania</h2>
{{if .Created}}
<section>
  <ul class="created">
    {{range .Created}}
    <li>
      <a href="{{.VotingURL}}">{{.Title}}</a> — <span class="status">{{.Status}}</span>
      <a class="stats-link" href="{{.StatsURL}}">Statystyki</a>
      <span class="dates">Rozpoczęcie: {{.StartsAt}} · Deadline: {{.Deadline}}</span>
    </li>
    {{end}}
  </ul>
</section>
{{else}}
<p class="empty">Nie utworzyłeś jeszcze żadnego głosowania.</p>
{{end}}
</body>
</html>
`))

type meRankedRow struct {
	Points int
	Label  string
}

type meSubmission struct {
	VotingTitle string
	VotingKey   string
	// VotingURL is the voting's public short link (/v/{code}); empty when the
	// submission is not linked to a managed voting.
	VotingURL     string
	CreatedAt     string
	Voter         string
	Ranked        []meRankedRow
	UnrankedCount int
}

// meCreatedVoting is one row of the dashboard's "Utworzone głosowania" list:
// the voting's short link, its two dates and the Polish status word the server
// derives from them (Nierozpoczęte / Trwa / Zakończone).
type meCreatedVoting struct {
	Title     string
	VotingURL string
	StatsURL  string
	StartsAt  string
	Deadline  string
	Status    string
}

type meData struct {
	Username    string
	DisplayName string
	Submissions []meSubmission
	Created     []meCreatedVoting
	// IsAdmin shows the admin panel link: the account is listed in
	// ADMIN_USERS, so /admin would let it in. The panel re-checks that on
	// every request; this flag only saves the admin a bookmark.
	IsAdmin bool
}

// handleLogin verifies a username + PIN pair for the SPA's "Zaloguj się" panel
// and answers the account's username and display name. There is no token and
// no cookie: the SPA keeps the credentials for the tab and posts them again
// with every vote, where the store re-verifies them (a wrong PIN still fails
// with 401 and stores nothing). Unknown usernames and wrong PINs answer the
// same 401 so the endpoint cannot enumerate accounts.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	body := http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	username := strings.TrimSpace(req.Username)
	if !usernamePattern.MatchString(username) || !pinPattern.MatchString(req.Pin) {
		writeError(w, http.StatusBadRequest, "invalid username or pin")
		return
	}
	auth, err := s.store.GetUserAuth(r.Context(), username)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "invalid username or pin")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load user")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(auth.PinHash), []byte(req.Pin)) != nil {
		writeError(w, http.StatusUnauthorized, "invalid username or pin")
		return
	}
	// The session is the whole browser's, not just this tab: the same cookie the
	// dashboard and the create wizard read, so logging in here also makes /me and
	// /create recognise the account (until handleLogout clears it).
	setAuthCookie(w, userCookieName, userCookieValue(auth), userCookiePath)
	writeJSON(w, http.StatusOK, loginResponse{Username: auth.Username, DisplayName: auth.DisplayName})
}

// handleLogout ends the browser's account session: the dashboard cookie is
// dropped, so /me asks for the login again and the create wizard stops naming a
// creator. The SPA clears its own tab's copy of the credentials alongside this.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	clearAuthCookie(w, userCookieName, userCookiePath)
	w.WriteHeader(http.StatusNoContent)
}

// handleRegister creates an account up front, so a voter no longer has to cast
// a vote to get one. It mirrors handleLogin's structure: JSON in, JSON out,
// with the same username and PIN rules as the vote-assign path, plus the
// optional display name the SPA's create-account form sends. The answer is the
// account the login endpoint would return, so the SPA logs the tab in with it.
// A username that already exists answers 409 and changes nothing.
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	body := http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, registerInvalidJSONMsg)
		return
	}
	username := strings.TrimSpace(req.Username)
	if !usernamePattern.MatchString(username) {
		writeError(w, http.StatusBadRequest, registerUsernameMsg)
		return
	}
	if !pinPattern.MatchString(req.Pin) {
		writeError(w, http.StatusBadRequest, registerPinMsg)
		return
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName != "" {
		if n := utf8.RuneCountInString(displayName); n < minDisplayNameLen || n > maxDisplayNameLen {
			writeError(w, http.StatusBadRequest, registerDisplayNameMsg)
			return
		}
	}
	// Taken names are a conflict, never a 401: this endpoint says what happened.
	if _, err := s.store.GetUserAuth(r.Context(), username); err == nil {
		writeError(w, http.StatusConflict, registerAccountExistsMsg)
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusInternalServerError, registerFailedMsg)
		return
	}
	err := s.store.EnsureUser(r.Context(), store.Account{
		Username:    username,
		Pin:         req.Pin,
		DisplayName: displayName,
	})
	if errors.Is(err, store.ErrInvalidPin) {
		// A concurrent registration won the race between the check above and
		// the insert: the name exists with another PIN, so nothing was written.
		writeError(w, http.StatusConflict, registerAccountExistsMsg)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, registerFailedMsg)
		return
	}
	// Answer exactly what /api/login would answer for these credentials, with the
	// same browser-wide session cookie the login sets.
	auth, err := s.store.GetUserAuth(r.Context(), username)
	if err != nil {
		writeError(w, http.StatusInternalServerError, registerFailedMsg)
		return
	}
	setAuthCookie(w, userCookieName, userCookieValue(auth), userCookiePath)
	writeJSON(w, http.StatusCreated, loginResponse{Username: auth.Username, DisplayName: auth.DisplayName})
}

// handleMe renders the personal dashboard. It is always enabled: without a
// valid dashboard cookie it answers the in-page login form (200), with one it
// lists every voting the account took part in.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	auth, found, err := s.meAccount(r)
	if err != nil {
		http.Error(w, "failed to load user", http.StatusInternalServerError)
		return
	}
	if !found {
		writeMeLogin(w, "", "", safeNextPath(r.URL.Query().Get("next")), http.StatusOK)
		return
	}

	subs, err := s.store.ListUserSubmissions(r.Context(), auth.Username)
	if err != nil {
		http.Error(w, "failed to list submissions", http.StatusInternalServerError)
		return
	}
	created, err := s.store.ListUserCreatedVotings(r.Context(), auth.Username)
	if err != nil {
		http.Error(w, "failed to list created votings", http.StatusInternalServerError)
		return
	}
	now := time.Now()
	data := meData{
		Username:    auth.Username,
		DisplayName: auth.DisplayName,
		Submissions: []meSubmission{},
		Created:     make([]meCreatedVoting, 0, len(created)),
		IsAdmin:     s.isAdmin(auth.Username),
	}
	for _, v := range created {
		deadline := "brak"
		if v.Deadline != nil {
			deadline = s.formatDeadline(v.Deadline)
		}
		data.Created = append(data.Created, meCreatedVoting{
			Title:     v.Title,
			VotingURL: votingShortLink(v.Code),
			StatsURL:  "/stats/" + v.Code,
			StartsAt:  s.formatDeadline(&v.StartsAt),
			Deadline:  deadline,
			Status:    createdVotingStatus(v, now),
		})
	}

	for _, sub := range subs {
		entry := meSubmission{
			VotingTitle: sub.VotingTitle,
			VotingKey:   sub.VotingKey,
			VotingURL:   votingShortLink(sub.VotingCode),
			CreatedAt:   sub.CreatedAt.Format(time.RFC3339),
			Voter:       sub.Voter,
			Ranked:      make([]meRankedRow, 0, len(sub.Votes)),
		}
		for _, v := range sub.Votes {
			if v.Position == nil {
				entry.UnrankedCount++
				continue
			}
			entry.Ranked = append(entry.Ranked, meRankedRow{
				Points: v.Points,
				Label:  voteLabel(v),
			})
		}
		data.Submissions = append(data.Submissions, entry)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := meTemplate.Execute(w, data); err != nil {
		return
	}
}

// handleMeLogout ends the dashboard's session: the cookie is cleared and the
// page answers with the in-page login form again.
func (s *Server) handleMeLogout(w http.ResponseWriter, r *http.Request) {
	clearAuthCookie(w, userCookieName, userCookiePath)
	http.Redirect(w, r, mePath, http.StatusSeeOther)
}

// handleMeLogin is the dashboard's own POST form: it bcrypt-compares the
// username + PIN pair exactly like the SPA's /api/login does, sets the
// dashboard cookie on success and 303-redirects to the page the form asked for
// — the safe relative "next" field when it carried one (the admin panel sends
// a visitor here with next=/admin), else /me. A wrong pair re-renders the form
// with a Polish error, keeps "next" and sets nothing.
func (s *Server) handleMeLogin(w http.ResponseWriter, r *http.Request) {
	username := strings.TrimSpace(r.PostFormValue("username"))
	pin := strings.TrimSpace(r.PostFormValue("pin"))
	next := safeNextPath(r.PostFormValue("next"))
	if next == "" {
		next = safeNextPath(r.URL.Query().Get("next"))
	}
	if !usernamePattern.MatchString(username) || !pinPattern.MatchString(pin) {
		writeMeLogin(w, "Podaj nazwę użytkownika (3–64 znaki: litery, cyfry, . _ -) i PIN (4–8 cyfr).",
			username, next, http.StatusUnauthorized)
		return
	}
	auth, err := s.store.GetUserAuth(r.Context(), username)
	if errors.Is(err, store.ErrNotFound) {
		writeMeLogin(w, invalidLoginMsg, username, next, http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "failed to load user", http.StatusInternalServerError)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(auth.PinHash), []byte(pin)) != nil {
		writeMeLogin(w, invalidLoginMsg, username, next, http.StatusUnauthorized)
		return
	}
	setAuthCookie(w, userCookieName, userCookieValue(auth), userCookiePath)
	http.Redirect(w, r, meRedirectTarget(next), http.StatusSeeOther)
}

// meRedirectTarget is where a successful dashboard login lands: the caller's
// safe "next" path, or /me when it sent none.
func meRedirectTarget(next string) string {
	if next != "" {
		return next
	}
	return mePath
}

// safeNextPath validates the "next" field of the login form: a relative path
// on this site ("/admin") or "" for none. Everything else is discarded, so a
// crafted link cannot bounce a freshly logged-in user to another origin —
// "https://evil.example", "//evil.example", "/\\evil.example" and any path
// carrying a control character are all refused.
func safeNextPath(next string) string {
	next = strings.TrimSpace(next)
	if next == "" || len(next) > maxNextPathLen {
		return ""
	}
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		return ""
	}
	if strings.ContainsAny(next, "\\\r\n") {
		return ""
	}
	if u, err := url.Parse(next); err != nil || u.Scheme != "" || u.Host != "" {
		return ""
	}
	return next
}

// writeMeLogin renders the dashboard's login form with the given status and
// Polish error message ("" for none), keeping the typed username in the field
// and the page to land on after a successful login.
func writeMeLogin(w http.ResponseWriter, errMsg, username, next string, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	meLoginTemplate.Execute(w, struct {
		Username string
		Error    string
		Next     string
	}{Username: username, Error: errMsg, Next: next})
}

// meAccount returns the account of a /me request when its cookie carries the
// expected MAC for that account's stored pin_hash. found is false for a
// missing, stale or forged cookie; err reports a store failure only.
func (s *Server) meAccount(r *http.Request) (auth store.UserAuth, found bool, err error) {
	username, mac, ok := authCookieParts(r, userCookieName)
	if !ok || !usernamePattern.MatchString(username) {
		return store.UserAuth{}, false, nil
	}
	auth, err = s.store.GetUserAuth(r.Context(), username)
	if errors.Is(err, store.ErrNotFound) {
		// The account is gone (its last vote was removed) or was never real.
		return store.UserAuth{}, false, nil
	}
	if err != nil {
		return store.UserAuth{}, false, err
	}
	if !hmac.Equal([]byte(mac), []byte(userToken(auth.PinHash, auth.Username))) {
		return store.UserAuth{}, false, nil
	}
	return auth, true, nil
}

// userCookieValue is the dashboard cookie's payload "<username>.<hmac>".
func userCookieValue(auth store.UserAuth) string {
	return auth.Username + "." + userToken(auth.PinHash, auth.Username)
}

// userToken is the dashboard cookie's MAC of one account.
func userToken(pinHash, username string) string {
	return authCookieMAC(pinHash, userTokenPrefix, username)
}

// createdVotingStatus names a created voting's state in Polish, derived from
// its two dates the way the rest of the app reads them: a passed deadline wins
// over everything (the voting is closed), then a start date in the future means
// the voting has not opened yet, and anything else is running.
func createdVotingStatus(v store.CreatedVoting, now time.Time) string {
	switch {
	case v.Deadline != nil && !v.Deadline.After(now):
		return "Zakończone"
	case v.StartsAt.After(now):
		return "Nierozpoczęte"
	}
	return "Trwa"
}

// votingShortLink is the public short link of a managed voting, or "" when the
// row is not linked to one (legacy submissions keep their voting key only).
func votingShortLink(code string) string {
	if code == "" {
		return ""
	}
	return "/v/" + code
}
