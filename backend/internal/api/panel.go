package api

import (
	"database/sql"
	"errors"
	"html/template"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"eurovision-voting/backend/internal/eurovision"
	"eurovision-voting/backend/internal/store"
)

// statsRealm is the Basic auth challenge for a voting's statistics panel.
const statsRealm = `Basic realm="eurovision-stats"`

// panelStyle is the shared dark inline CSS of the organizer pages.
const panelStyle = `
  :root { color-scheme: dark; }
  body { background: #14141c; color: #e8e8ef; font-family: system-ui, -apple-system, sans-serif;
         margin: 0 auto; max-width: 60rem; padding: 1.5rem 1rem 3rem; }
  h1 { font-size: 1.6rem; }
  h2 { font-size: 1.1rem; border-bottom: 1px solid #33334a; padding-bottom: .4rem; margin: 1.5rem 0 .5rem; }
  h3 { font-size: 1rem; margin: 1rem 0 .25rem; color: #c3c3dd; }
  h4 { font-size: .95rem; margin: .9rem 0 .2rem; color: #c3c3dd; }
  section { background: #1d1d29; border: 1px solid #2c2c44; border-radius: .5rem;
            padding: .9rem 1.25rem 1.25rem; margin: 1.25rem 0; }
  code { background: #2c2c44; padding: .1rem .35rem; border-radius: .3rem;
         word-break: break-all; font-size: .85em; }
  table { border-collapse: collapse; width: 100%; margin: .5rem 0 1rem; }
  th, td { border: 1px solid #2c2c44; padding: .35rem .55rem; text-align: left; }
  th { background: #232335; }
  td.num, th.num { text-align: right; }
  .count { color: #a6a6c3; margin: .25rem 0 .25rem; }
  ol { padding-left: 1.4rem; margin: .3rem 0; }
  ol li { margin: .15rem 0; }
  .sub { border-top: 1px dashed #2c2c44; margin-top: .9rem; padding-top: .6rem; }
  .sub-head { color: #a6a6c3; margin: 0 0 .3rem; }
  .empty { color: #a6a6c3; font-style: italic; margin-top: 2rem; }
  .pts { font-weight: 600; color: #ffd76e; }
  button { background: #37375a; color: #e8e8ef; border: 1px solid #4c4c7a; border-radius: .3rem;
           padding: .35rem .9rem; font: inherit; cursor: pointer; }
  button:hover { background: #4c4c7a; }
  input, textarea { background: #14141c; color: #e8e8ef; border: 1px solid #2c2c44;
                    border-radius: .3rem; padding: .4rem .5rem; font: inherit; }
  label { display: grid; gap: .2rem; font-weight: 600; }
  .hint { color: #a6a6c3; font-size: .85em; font-weight: 400; }
  .error { background: #4a1d1d; border: 1px solid #7a2e2e; color: #ffb3b3;
           border-radius: .3rem; padding: .5rem .7rem; margin: .6rem 0; }
  .warn { background: #3d3118; border: 1px solid #7a6a2e; color: #ffe6a6;
          border-radius: .3rem; padding: .4rem .7rem; margin: .6rem 0; }
  .warn p { margin: .15rem 0; }
  .danger { background: #4a1d1d; border-color: #7a2e2e; }
  .podium { display: flex; flex-wrap: wrap; gap: .6rem; margin: .5rem 0 1rem; }
  .podium-box { flex: 1 1 12rem; max-width: 18rem; border: 1px solid #4c4c7a; border-radius: .4rem;
                padding: .6rem .7rem; background: #232335; }
  .podium-place { font-size: .8rem; font-weight: 700; color: #ffd76e; letter-spacing: .04em; }
  .podium-pts { font-size: 1.4rem; font-weight: 700; color: #ffd76e; margin-top: .2rem; }
  .podium-song { margin-top: .2rem; }
  .barwrap { position: relative; min-width: 3.2rem; }
  .bar { position: absolute; inset: 0 auto 0 0; background: #37375a; border-radius: .2rem; }
  .barlabel { position: relative; display: block; text-align: right; }
  tr.top3 td { background: #2b2b45; }
  .nowrap { white-space: nowrap; }
`

// panelTemplate renders one voting's statistics panel. All dynamic values
// are inserted through html/template's contextual auto-escaping.
var panelTemplate = template.Must(template.New("panel").Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Statystyki — Eurovision Easy Voting</title>
<style>` + panelStyle + `</style>
</head>
<body>
<h1>{{.Title}}</h1>
<p class="count">Kod: <code>{{.Code}}</code> · Link do głosowania: <code>{{.VotingLink}}</code> · Deadline: {{.Deadline}} · Liczba głosów: {{.Votes}}</p>

{{if .HasVotes}}
<section>
  <h3>Top 3</h3>
  <div class="podium">
    {{range .Top3}}
    <div class="podium-box">
      <div class="podium-place">{{.Place}}. miejsce</div>
      <div class="podium-pts">{{.Points}} pkt</div>
      <div class="podium-song"><a href="https://youtu.be/{{.VideoID}}"><code>{{.VideoID}}</code></a><br>
        {{.Label}}</div>
    </div>
    {{end}}
  </div>

  <h3>Statystyki utworów</h3>
  <table>
    <thead>
      <tr><th>#</th><th>ID utworu</th><th>Utwór</th>
        <th class="num">Suma</th><th class="num">Śr. (wszyscy)</th><th class="num">Śr. (oceniający)</th>
        <th class="num">Max</th><th class="num">Min</th>
        <th class="num">W rankingu</th><th class="num">Poza rankingiem</th><th class="num">Miejsca 1.</th>
        <th class="num">Śr. pozycja</th><th class="num">Najlepsza poz.</th></tr>
    </thead>
    <tbody>
      {{range .Stats}}
      <tr {{if .Top3}}class="top3"{{end}}>
        <td class="num">{{.Place}}</td>
        <td class="nowrap"><a href="https://youtu.be/{{.VideoID}}"><code>{{.VideoID}}</code></a></td>
        <td>{{.Label}}</td>
        <td class="num pts">{{.TotalPoints}}</td>
        <td class="num">{{.AvgAll}}</td>
        <td class="num">{{.AvgRanked}}</td>
        <td class="num">{{.Max}}</td>
        <td class="num">{{.Min}}</td>
        <td class="num">{{.TimesRanked}}</td>
        <td class="num">{{.TimesUnranked}}</td>
        <td class="num">{{.FirstPlaces}}</td>
        <td class="num">{{.AvgPos}}</td>
        <td class="num">{{.BestPos}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>

  <h3>Rozkład punktów</h3>
  <table>
    <thead>
      <tr><th>Utwór</th>
        {{range .DistHeader}}<th class="num">{{.}}</th>{{end}}
      </tr>
    </thead>
    <tbody>
      {{range .DistRows}}
      <tr {{if .Top3}}class="top3"{{end}}>
        <td><a href="https://youtu.be/{{.VideoID}}">{{.Label}}</a> <code>{{.VideoID}}</code></td>
        {{range .Cells}}
        <td class="num"><span class="barwrap"><span class="bar" style="width: {{.Pct}}%"></span><span class="barlabel">{{.Count}}</span></span></td>
        {{end}}
      </tr>
      {{end}}
    </tbody>
  </table>

  <h3>Głosy</h3>
  {{range .Submissions}}
  <div class="sub">
    <p class="sub-head">Data: {{.CreatedAt}} — Głosujący: {{if .Voter}}{{.Voter}}{{else}}—{{end}}{{if .User}} (user: {{.User}}){{end}}</p>
    <ol>
      {{range .Ranked}}<li><span class="pts">{{.Points}} pkt</span> — {{.Label}}</li>{{end}}
    </ol>
  </div>
  {{end}}
</section>
{{else}}
<p class="empty">Brak głosów</p>
{{end}}

<section>
  <h3>Zarządzanie</h3>
  <form method="post" action="/stats/{{.Code}}/delete">
    <button class="danger" type="submit">Usuń głosowanie</button>
  </form>
</section>
</body>
</html>
`))

// confirmTemplate asks before deleting a voting (no client-side JS).
var confirmTemplate = template.Must(template.New("confirm").Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Usunąć głosowanie? — Eurovision Easy Voting</title>
<style>` + panelStyle + `</style>
</head>
<body>
<h1>Czy na pewno usunąć głosowanie "{{.Title}}"?</h1>
<p class="count">Kod: <code>{{.Code}}</code></p>
<p>Usunięcie <b>nie</b> kasuje oddanych głosów — zostaną jako anonimowe, ale skrótowy link <code>/v/{{.Code}}</code> przestanie działać.</p>
<form method="post" action="/stats/{{.Code}}/delete/confirm">
  <button class="danger" type="submit">TAK, usuń</button>
</form>
<p><a href="/stats/{{.Code}}">← Anuluj</a></p>
</body>
</html>
`))

// deletedTemplate is shown after a voting was deleted.
var deletedTemplate = template.Must(template.New("deleted").Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Usunięto — Eurovision Easy Voting</title>
<style>` + panelStyle + `</style>
</head>
<body>
<h1>Głosowanie usunięte</h1>
<p class="count">Jego oddane głosy zostały (jako anonimowe).</p>
<p><a href="/create">Utwórz nowe głosowanie</a></p>
</body>
</html>
`))

// --- view models -------------------------------------------------------------

type panelPodiumEntry struct {
	Place   int
	Points  int
	VideoID string
	Label   string
}

type panelStatsRow struct {
	Place         int
	VideoID       string
	Label         string
	TotalPoints   int
	AvgAll        string
	AvgRanked     string
	Max           string
	Min           string
	TimesRanked   int
	TimesUnranked int
	FirstPlaces   int
	AvgPos        string
	BestPos       string
	Top3          bool
}

type panelDistCell struct {
	Count int
	Pct   int
}

type panelDistRow struct {
	VideoID string
	Label   string
	Top3    bool
	Cells   []panelDistCell
}

type panelRankedRow struct {
	Points int
	Label  string
}

type panelSubmission struct {
	CreatedAt string
	Voter     string
	User      string
	Ranked    []panelRankedRow
}

type panelData struct {
	Title       string
	Code        string
	VotingLink  string
	Deadline    string
	Votes       int
	HasVotes    bool
	Top3        []panelPodiumEntry
	Stats       []panelStatsRow
	DistHeader  [11]int
	DistRows    []panelDistRow
	Submissions []panelSubmission
}

// --- auth --------------------------------------------------------------------

// statsAuth resolves the voting for a stats-panel request and enforces the
// PIN: unknown codes and votings without a PIN answer 404; a missing or
// wrong PIN answers 401 with the challenge. It writes the response itself
// when denied.
func (s *Server) statsAuth(w http.ResponseWriter, r *http.Request) (store.Voting, bool) {
	v, err := s.store.GetVoting(r.Context(), r.PathValue("code"))
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return store.Voting{}, false
	}
	if err != nil {
		http.Error(w, "failed to load voting", http.StatusInternalServerError)
		return store.Voting{}, false
	}
	if v.PinHash == "" {
		// Legacy voting without a PIN: no panel at all.
		http.NotFound(w, r)
		return store.Voting{}, false
	}
	_, pin, ok := r.BasicAuth()
	if !ok || bcrypt.CompareHashAndPassword([]byte(v.PinHash), []byte(pin)) != nil {
		w.Header().Set("WWW-Authenticate", statsRealm)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, "Wymagana autoryzacja.")
		return store.Voting{}, false
	}
	return v, true
}

// --- handlers ------------------------------------------------------------------

// handleStatsPanel renders one voting's statistics panel behind its PIN.
func (s *Server) handleStatsPanel(w http.ResponseWriter, r *http.Request) {
	v, ok := s.statsAuth(w, r)
	if !ok {
		return
	}
	data, err := s.buildPanel(r, v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	panelTemplate.Execute(w, data)
}

// handleStatsDeleteConfirmAsk renders the "are you sure?" page.
func (s *Server) handleStatsDeleteConfirmAsk(w http.ResponseWriter, r *http.Request) {
	v, ok := s.statsAuth(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	confirmTemplate.Execute(w, v)
}

// handleStatsDelete performs the deletion after the confirm page.
func (s *Server) handleStatsDelete(w http.ResponseWriter, r *http.Request) {
	v, ok := s.statsAuth(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteVoting(r.Context(), v.Code); err != nil {
		http.Error(w, "failed to delete voting", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	deletedTemplate.Execute(w, nil)
}

// buildPanel assembles the panel data for one voting: song statistics,
// distribution histogram and the submissions list.
func (s *Server) buildPanel(r *http.Request, v store.Voting) (panelData, error) {
	data := panelData{
		Title:      v.Title,
		Code:       v.Code,
		VotingLink: s.publicBaseURL(r) + "/v/" + v.Code,
		Deadline:   formatDeadline(v.Deadline),
		DistHeader: store.DistPoints,
	}

	stats, err := s.store.VotingStats(r.Context(), v.Code)
	if err != nil {
		return panelData{}, errors.New("failed to compute statistics")
	}

	// Vote count for this voting's key.
	votes := 0
	if summaries, err := s.store.ListVotings(r.Context()); err == nil {
		for _, sum := range summaries {
			if sum.VotingKey == v.VotingKey {
				votes = sum.Submissions
				break
			}
		}
	}
	data.Votes = votes
	data.HasVotes = votes > 0

	if len(stats) > 0 {
		var colMax [11]int
		for _, st := range stats {
			for i, c := range st.Distribution {
				if c > colMax[i] {
					colMax[i] = c
				}
			}
		}
		for i, st := range stats {
			label := eurovision.FormatSongLabel(st.Country, nullYear(st.Year), st.Artist, st.Title, st.VideoID)
			data.Stats = append(data.Stats, panelStatsRow{
				Place:         i + 1,
				VideoID:       st.VideoID,
				Label:         label,
				TotalPoints:   st.TotalPoints,
				AvgAll:        formatFloat(st.AvgPointsAll),
				AvgRanked:     formatFloat(st.AvgPointsRanked),
				Max:           formatNullInt(st.MaxPoints),
				Min:           formatNullInt(st.MinPoints),
				TimesRanked:   st.TimesRanked,
				TimesUnranked: st.TimesUnranked,
				FirstPlaces:   st.FirstPlaces,
				AvgPos:        formatNullFloat(st.AvgPosition),
				BestPos:       formatNullInt(st.BestPosition),
				Top3:          i < 3,
			})
			if i < 3 {
				data.Top3 = append(data.Top3, panelPodiumEntry{
					Place: i + 1, Points: st.TotalPoints, VideoID: st.VideoID, Label: label,
				})
			}
			cells := make([]panelDistCell, len(st.Distribution))
			for j, c := range st.Distribution {
				pct := 0
				if colMax[j] > 0 {
					pct = c * 100 / colMax[j]
				}
				cells[j] = panelDistCell{Count: c, Pct: pct}
			}
			data.DistRows = append(data.DistRows, panelDistRow{VideoID: st.VideoID, Label: label, Top3: i < 3, Cells: cells})
		}
	}

	// Submissions list (oldest first, like the API) with user links.
	subs, err := s.store.ListSubmissions(r.Context(), v.VotingKey)
	if err != nil {
		return panelData{}, errors.New("failed to list submissions")
	}
	data.Submissions = []panelSubmission{}
	for _, sub := range subs {
		entry := panelSubmission{
			CreatedAt: sub.CreatedAt.Format(time.RFC3339),
			Voter:     sub.Payload.Voter,
			User:      sub.UserID,
			Ranked:    []panelRankedRow{},
		}
		for _, rs := range sub.Payload.Ranked {
			entry.Ranked = append(entry.Ranked, panelRankedRow{
				Points: rs.Points,
				Label:  payloadLabel(rs.ID, rs.Artist, rs.Title),
			})
		}
		data.Submissions = append(data.Submissions, entry)
	}
	if len(data.Submissions) == 0 {
		data.Submissions = nil
	}
	return data, nil
}

// --- shared helpers (previously on the admin dashboard) ------------------------

// publicBaseURL returns the base URL for links: PUBLIC_BASE_URL when set,
// else the scheme + host the request arrived on (https when via TLS or
// behind a proxy that says so).
func (s *Server) publicBaseURL(r *http.Request) string {
	if s.publicBase != "" {
		return s.publicBase
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// formatDeadline renders a voting deadline for the pages.
func formatDeadline(deadline *time.Time) string {
	if deadline == nil {
		return "—"
	}
	return deadline.Format("2006-01-02 15:04")
}

// nullYear converts a nullable stats year to an int (0 = unknown).
func nullYear(v sql.NullInt64) int {
	if v.Valid {
		return int(v.Int64)
	}
	return 0
}

func formatFloat(f float64) string {
	if f == 0 {
		return "0"
	}
	return strconv.FormatFloat(f, 'f', 1, 64)
}

func formatNullInt(v sql.NullInt64) string {
	if !v.Valid {
		return "—"
	}
	return strconv.FormatInt(v.Int64, 10)
}

func formatNullFloat(v sql.NullFloat64) string {
	if !v.Valid {
		return "—"
	}
	return formatFloat(v.Float64)
}

// handleShortLink redirects the public short link /v/{code} to the app with
// the voting's videos, the API base and the code as query parameters.
func (s *Server) handleShortLink(w http.ResponseWriter, r *http.Request) {
	v, err := s.store.GetVoting(r.Context(), r.PathValue("code"))
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "failed to load voting", http.StatusInternalServerError)
		return
	}
	base := s.publicBaseURL(r)
	http.Redirect(w, r, base+"/?v="+v.VideoIDs+"&api="+base+"&c="+v.Code, http.StatusSeeOther)
}
