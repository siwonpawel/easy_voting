package api

import (
	"errors"
	"html/template"
	"net/http"
	"time"

	"golang.org/x/crypto/bcrypt"

	"eurovision-voting/backend/internal/store"
)

// meRealm is the Basic auth challenge for the personal dashboard.
const meRealm = `Basic realm="eurovision-user"`

// meTemplate renders the personal dashboard: every submission the logged-in
// user ever sent, newest first, across all votings. All dynamic values are
// inserted through html/template's contextual auto-escaping.
var meTemplate = template.Must(template.New("me").Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Twoje głosowania — Eurovision Easy Voting</title>
<style>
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
	// Catalog records per voting key, so ranked lines render the
	// normalized labels (country/year from the structured lines).
	catalogs := map[string]catalogIndex{}
	loadCatalog := func(votingKey string) catalogIndex {
		if c, ok := catalogs[votingKey]; ok {
			return c
		}
		c := s.songCatalog(r, votingKey)
		catalogs[votingKey] = c
		return c
	}
	data := meData{Username: auth.Username, DisplayName: auth.DisplayName, Submissions: []meSubmission{}}
	for _, sub := range subs {
		catalog := loadCatalog(sub.VotingKey)
		entry := meSubmission{
			VotingTitle:   sub.VotingTitle,
			VotingKey:     sub.VotingKey,
			CreatedAt:     sub.CreatedAt.Format(time.RFC3339),
			Voter:         sub.Payload.Voter,
			Ranked:        []meRankedRow{},
			UnrankedCount: len(sub.Payload.Unranked),
		}
		for _, rs := range sub.Payload.Ranked {
			entry.Ranked = append(entry.Ranked, meRankedRow{
				Points: rs.Points,
				Label:  labelFor(catalog, rs.ID, rs.Artist, rs.Title),
			})
		}
		data.Submissions = append(data.Submissions, entry)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := meTemplate.Execute(w, data); err != nil {
		return
	}
}

// labelFor renders the canonical label of a song seen in a payload: from
// the normalized catalog record when there is one, filling empty
// artist/title from the payload; else from the payload alone.
func labelFor(catalog catalogIndex, videoID, payloadArtist, payloadTitle string) string {
	if song, ok := catalog[videoID]; ok {
		return songLabel(song, payloadArtist, payloadTitle)
	}
	return payloadLabel(videoID, payloadArtist, payloadTitle)
}

func writeMeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", meRealm)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusUnauthorized)
	w.Write([]byte("Wymagana autoryzacja."))
}
