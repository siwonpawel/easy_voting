package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"html/template"
	"io"
	"net/http"
	"time"
)

// dashboardRealm is the Basic auth challenge for /dashboard.
const dashboardRealm = `Basic realm="eurovision"`

// dashboardTemplate renders the statistics page. All dynamic values are
// inserted through html/template's contextual auto-escaping.
var dashboardTemplate = template.Must(template.New("dashboard").Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Statystyki głosowania — Eurovision Easy Voting</title>
<style>
  :root { color-scheme: dark; }
  body { background: #14141c; color: #e8e8ef; font-family: system-ui, -apple-system, sans-serif;
         margin: 0 auto; max-width: 60rem; padding: 1.5rem 1rem 3rem; }
  h1 { font-size: 1.6rem; }
  h2 { font-size: 1.1rem; border-bottom: 1px solid #33334a; padding-bottom: .4rem; margin: .2rem 0 .5rem; }
  h3 { font-size: 1rem; margin: 1rem 0 .25rem; color: #c3c3dd; }
  section { background: #1d1d29; border: 1px solid #2c2c44; border-radius: .5rem;
            padding: .9rem 1.25rem 1.25rem; margin: 1.25rem 0; }
  code { background: #2c2c44; padding: .1rem .35rem; border-radius: .3rem;
         word-break: break-all; font-size: .85em; }
  table { border-collapse: collapse; width: 100%; margin: .5rem 0 1rem; }
  th, td { border: 1px solid #2c2c44; padding: .35rem .55rem; text-align: left; }
  th { background: #232335; }
  .count { color: #a6a6c3; margin: .25rem 0 .25rem; }
  ol { padding-left: 1.4rem; margin: .3rem 0; }
  ol li { margin: .15rem 0; }
  .sub { border-top: 1px dashed #2c2c44; margin-top: .9rem; padding-top: .6rem; }
  .sub-head { color: #a6a6c3; margin: 0 0 .3rem; }
  .empty { color: #a6a6c3; font-style: italic; margin-top: 2rem; }
  .pts { font-weight: 600; color: #ffd76e; }
</style>
</head>
<body>
<h1>Statystyki głosowania</h1>
{{if .}}
{{range .}}
<section>
  <h2>Głosowanie: <code>{{.Key}}</code></h2>
  <p class="count">Liczba głosów: {{.Count}}</p>
  <h3>Punkty</h3>
  <table>
    <thead>
      <tr><th>Pozycja</th><th>ID utworu</th><th>Wykonawca – tytuł</th><th>Punkty</th></tr>
    </thead>
    <tbody>
      {{range .Totals}}
      <tr>
        <td>{{.Position}}</td>
        <td><code>{{.ID}}</code></td>
        <td>{{.Artist}} – {{.Title}}</td>
        <td class="pts">{{.Points}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>
  <h3>Głosy</h3>
  {{range .Submissions}}
  <div class="sub">
    <p class="sub-head">Data: {{.CreatedAt}} — Głosujący: {{if .Voter}}{{.Voter}}{{else}}—{{end}}</p>
    <ol>
      {{range .Ranked}}<li><span class="pts">{{.Points}} pkt</span> — {{.Artist}} – {{.Title}}</li>{{end}}
    </ol>
  </div>
  {{end}}
</section>
{{end}}
{{else}}
<p class="empty">Brak głosów</p>
{{end}}
</body>
</html>
`))

// dashboardTotalRow is one row of a voting's totals table.
type dashboardTotalRow struct {
	Position int
	ID       string
	Artist   string
	Title    string
	Points   int
}

// dashboardRankedRow is one ranked song line inside a submission.
type dashboardRankedRow struct {
	Position int
	Points   int
	Artist   string
	Title    string
}

// dashboardSubmission is one stored submission rendered on the page.
type dashboardSubmission struct {
	CreatedAt string
	Voter     string
	Ranked    []dashboardRankedRow
}

// dashboardVoting is one voting section of the page.
type dashboardVoting struct {
	Key         string
	Count       int
	Totals      []dashboardTotalRow
	Submissions []dashboardSubmission
}

// dashboardEnabled reports whether basic auth credentials are configured.
func (s *Server) dashboardEnabled() bool {
	return s.dashboardUser != "" && s.dashboardPass != ""
}

// dashboardAuthorized checks the request's Basic credentials against the
// configured ones in constant time (lengths are hidden by comparing SHA-256
// digests, which are always 32 bytes).
func (s *Server) dashboardAuthorized(r *http.Request) bool {
	user, pass, ok := r.BasicAuth()
	if !ok {
		return false
	}
	userSum, passSum := sha256.Sum256([]byte(user)), sha256.Sum256([]byte(pass))
	userOK := subtle.ConstantTimeCompare(userSum[:], s.dashboardUserSum[:]) == 1
	passOK := subtle.ConstantTimeCompare(passSum[:], s.dashboardPassSum[:]) == 1
	return userOK && passOK
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	if !s.dashboardEnabled() {
		// Feature off: indistinguishable from any other unknown page.
		http.NotFound(w, r)
		return
	}
	if !s.dashboardAuthorized(r) {
		w.Header().Set("WWW-Authenticate", dashboardRealm)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, "Wymagana autoryzacja.")
		return
	}

	votings, err := s.store.ListVotings(r.Context())
	if err != nil {
		http.Error(w, "failed to list votings", http.StatusInternalServerError)
		return
	}

	page := make([]dashboardVoting, 0, len(votings))
	for _, v := range votings {
		subs, err := s.store.ListSubmissions(r.Context(), v.VotingKey)
		if err != nil {
			http.Error(w, "failed to list submissions", http.StatusInternalServerError)
			return
		}
		section := dashboardVoting{Key: v.VotingKey, Count: v.Submissions,
			Totals: []dashboardTotalRow{}, Submissions: []dashboardSubmission{}}
		for i, t := range aggregateTotals(subs) {
			section.Totals = append(section.Totals, dashboardTotalRow{
				Position: i + 1, ID: t.ID, Artist: t.Artist, Title: t.Title, Points: t.Points,
			})
		}
		for _, sub := range subs {
			entry := dashboardSubmission{
				CreatedAt: sub.CreatedAt.Format(time.RFC3339),
				Voter:     sub.Payload.Voter,
				Ranked:    []dashboardRankedRow{},
			}
			for i, rs := range sub.Payload.Ranked {
				entry.Ranked = append(entry.Ranked, dashboardRankedRow{
					Position: i + 1, Points: rs.Points, Artist: rs.Artist, Title: rs.Title,
				})
			}
			section.Submissions = append(section.Submissions, entry)
		}
		page = append(page, section)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := dashboardTemplate.Execute(w, page); err != nil {
		// Headers are already written; nothing more we can do but log nothing
		// and stop. In practice template execution over these value types
		// cannot fail.
		return
	}
}
