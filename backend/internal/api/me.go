package api

import (
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"easy-voting/backend/internal/store"
)

// loginRequest is the JSON body of POST /api/login.
type loginRequest struct {
	Username string `json:"username"`
	Pin      string `json:"pin"`
}

// loginResponse is the account the SPA keeps for the browser tab. It never
// carries the PIN or the hash: the SPA resends the PIN it already has with
// every submission, and the store verifies it again there.
type loginResponse struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

// meRealm is the Basic auth challenge for the personal dashboard.
const meRealm = `Basic realm="easy-voting-user"`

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
</style>
</head>
<body>
` + siteHeader + `
<h1>Twoje głosowania{{if .DisplayName}} — {{.DisplayName}}{{else}} — {{.Username}}{{end}}</h1>
{{if .Submissions}}
{{range .Submissions}}
<section>
  <h2>{{if .VotingTitle}}{{.VotingTitle}}{{else}}Głosowanie: <code>{{.VotingKey}}</code>{{end}}</h2>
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
</body>
</html>
`))

type meRankedRow struct {
	Points int
	Label  string
}

type meSubmission struct {
	VotingTitle   string
	VotingKey     string
	CreatedAt     string
	Voter         string
	Ranked        []meRankedRow
	UnrankedCount int
}

type meData struct {
	Username    string
	DisplayName string
	Submissions []meSubmission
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
	writeJSON(w, http.StatusOK, loginResponse{Username: auth.Username, DisplayName: auth.DisplayName})
}

// handleMe renders the personal dashboard behind browser-native Basic auth
// (username:pin). It is always enabled — no credentials or wrong PIN get
// a 401 with the challenge header.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	username, pin, ok := r.BasicAuth()
	if !ok || username == "" || pin == "" {
		writeMeUnauthorized(w)
		return
	}
	auth, err := s.store.GetUserAuth(r.Context(), username)
	if errors.Is(err, store.ErrNotFound) {
		writeMeUnauthorized(w)
		return
	}
	if err != nil {
		http.Error(w, "failed to load user", http.StatusInternalServerError)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(auth.PinHash), []byte(pin)) != nil {
		writeMeUnauthorized(w)
		return
	}

	subs, err := s.store.ListUserSubmissions(r.Context(), username)
	if err != nil {
		http.Error(w, "failed to list submissions", http.StatusInternalServerError)
		return
	}
	data := meData{Username: auth.Username, DisplayName: auth.DisplayName, Submissions: []meSubmission{}}
	for _, sub := range subs {
		entry := meSubmission{
			VotingTitle: sub.VotingTitle,
			VotingKey:   sub.VotingKey,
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

func writeMeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", meRealm)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	w.Write([]byte("Wymagana autoryzacja."))
}
