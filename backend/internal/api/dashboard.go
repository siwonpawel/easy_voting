package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"html/template"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"eurovision-voting/backend/internal/eurovision"
	"eurovision-voting/backend/internal/store"
)

// dashboardRealm is the Basic auth challenge for /dashboard.
const dashboardRealm = `Basic realm="eurovision"`

const maxTitleLength = 200

// dashboardTemplate renders the organizer's page: voting management (create
// form + votings table), per-voting statistics (Top 3, Statystyki utworów,
// Rozkład punktów) and the legacy per-key statistics below. All dynamic
// values are inserted through html/template's contextual auto-escaping.
var dashboardTemplate = template.Must(template.New("dashboard").Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Zarządzanie głosowaniami — Eurovision Easy Voting</title>
<style>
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
  form.voting-form { display: grid; gap: .6rem; max-width: 34rem; margin-top: .5rem; }
  label { display: grid; gap: .2rem; font-weight: 600; }
  input, textarea { background: #14141c; color: #e8e8ef; border: 1px solid #2c2c44;
                    border-radius: .3rem; padding: .4rem .5rem; font: inherit; }
  textarea { font-family: ui-monospace, monospace; font-size: .85em; }
  button { background: #37375a; color: #e8e8ef; border: 1px solid #4c4c7a; border-radius: .3rem;
           padding: .35rem .9rem; font: inherit; cursor: pointer; }
  button:hover { background: #4c4c7a; }
  .error { background: #4a1d1d; border: 1px solid #7a2e2e; color: #ffb3b3;
           border-radius: .3rem; padding: .5rem .7rem; margin: .6rem 0; }
  .hint { color: #a6a6c3; font-size: .85em; font-weight: 400; }
  .danger { background: #4a1d1d; border-color: #7a2e2e; }
  /* podium */
  .podium { display: flex; flex-wrap: wrap; gap: .6rem; margin: .5rem 0 1rem; }
  .podium-box { flex: 1 1 12rem; max-width: 18rem; border: 1px solid #4c4c7a; border-radius: .4rem;
                padding: .6rem .7rem; background: #232335; }
  .podium-place { font-size: .8rem; font-weight: 700; color: #ffd76e; letter-spacing: .04em; }
  .podium-pts { font-size: 1.4rem; font-weight: 700; color: #ffd76e; margin-top: .2rem; }
  .podium-song { margin-top: .2rem; }
  /* histogram cells */
  .barwrap { position: relative; min-width: 3.2rem; }
  .bar { position: absolute; inset: 0 auto 0 0; background: #37375a; border-radius: .2rem; }
  .barlabel { position: relative; display: block; text-align: right; }
  tr.top3 td { background: #2b2b45; }
  .nowrap { white-space: nowrap; }
</style>
</head>
<body>
<h1>Zarządzanie głosowaniami</h1>

<section id="create">
  <h2>Utwórz głosowanie</h2>
  {{if .FormError}}<p class="error">{{.FormError}}</p>{{end}}
  <form class="voting-form" method="post" action="/dashboard/votings">
    <label>Tytuł
      <input type="text" name="title" maxlength="200" required value="{{.Form.Title}}">
    </label>
    <label>Filmy
      <textarea name="videos" rows="5" placeholder="https://www.youtube.com/watch?v=…&#10;https://youtu.be/…&#10; albo goły 11-znakowy ID, jeden na linię">{{.Form.Videos}}</textarea>
      <span class="hint">Jeden lub więcej na linię: pełne linki YouTube albo 11-znakowe ID.</span>
    </label>
    <label>Deadline (opcjonalnie)
      <input type="datetime-local" name="deadline" value="{{.Form.Deadline}}">
      <span class="hint">Po tym terminie głosy w tym głosowaniu będą odrzucane.</span>
    </label>
    <div><button type="submit">Utwórz głosowanie</button></div>
  </form>
</section>

<section id="votings">
  <h2>Głosowania</h2>
  {{if .Votings}}
  <table>
    <thead>
      <tr><th>Tytuł</th><th>Kod</th><th>Link</th><th>Deadline</th><th>Liczba głosów</th><th></th></tr>
    </thead>
    <tbody>
      {{range .Votings}}
      <tr>
        <td>{{.Title}}</td>
        <td><code>{{.Code}}</code></td>
        <td><code>{{.Link}}</code></td>
        <td>{{.Deadline}}</td>
        <td>{{.Votes}}</td>
        <td><form method="post" action="/dashboard/votings/{{.Code}}/delete">
          <button class="danger" type="submit">Usuń</button>
        </form></td>
      </tr>
      {{end}}
    </tbody>
  </table>
  {{else}}
  <p class="empty">Brak utworzonych głosowań.</p>
  {{end}}
</section>

<h2>Statystyki głosowań</h2>
{{if .Managed}}
{{range .Managed}}
<section>
  <h3>{{.Title}} — kod <code>{{.Code}}</code></h3>
  <p class="count">Link: <code>{{.Link}}</code> · Deadline: {{.Deadline}} · Liczba głosów: {{.Votes}}</p>

  {{if .HasVotes}}
  <h4>Top 3</h4>
  <div class="podium">
    {{range .Top3}}
    <div class="podium-box">
      <div class="podium-place">{{.Place}}. miejsce</div>
      <div class="podium-pts">{{.Points}} pkt</div>
      <div class="podium-song"><a href="https://youtu.be/{{.VideoID}}"><code>{{.VideoID}}</code></a><br>
        {{.Artist}} – {{.Title}}</div>
    </div>
    {{end}}
  </div>

  <h4>Statystyki utworów</h4>
  <table>
    <thead>
      <tr><th>#</th><th>ID utworu</th><th>Wykonawca – tytuł</th>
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
        <td>{{.Artist}} – {{.Title}}</td>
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

  <h4>Rozkład punktów</h4>
  <table>
    <thead>
      <tr><th>ID utworu</th>
        {{range .DistHeader}}<th class="num">{{.}}</th>{{end}}
      </tr>
    </thead>
    <tbody>
      {{range .DistRows}}
      <tr {{if .Top3}}class="top3"{{end}}>
        <td class="nowrap"><a href="https://youtu.be/{{.VideoID}}"><code>{{.VideoID}}</code></a></td>
        {{range .Cells}}
        <td class="num"><span class="barwrap"><span class="bar" style="width: {{.Pct}}%"></span><span class="barlabel">{{.Count}}</span></span></td>
        {{end}}
      </tr>
      {{end}}
    </tbody>
  </table>
  {{else}}
  <p class="empty">Brak głosów</p>
  {{end}}
</section>
{{end}}
{{else}}
<p class="empty">Brak utworzonych głosowań.</p>
{{end}}

<h2>Statystyki głosowania (bez kodu)</h2>
{{if .Stats}}
{{range .Stats}}
<section>
  <h3>Głosowanie: <code>{{.Key}}</code></h3>
  <p class="count">Liczba głosów: {{.Count}}</p>
  <h4>Punkty</h4>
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
  <h4>Głosy</h4>
  {{range .Submissions}}
  <div class="sub">
    <p class="sub-head">Data: {{.CreatedAt}} — Głosujący: {{if .Voter}}{{.Voter}}{{else}}—{{end}}{{if .User}} (user: {{.User}}){{end}}</p>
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

// --- view models -------------------------------------------------------------

// dashboardForm keeps the entered values when the create form fails.
type dashboardForm struct {
	Title    string
	Videos   string
	Deadline string
}

// dashboardVotingRow is one row of the managed votings table.
type dashboardVotingRow struct {
	Title    string
	Code     string
	Link     string
	Deadline string
	Votes    int
}

// dashboardPodiumEntry is one box of the Top 3 podium.
type dashboardPodiumEntry struct {
	Place   int
	Points  int
	VideoID string
	Artist  string
	Title   string
}

// dashboardStatsRow is one row of the "Statystyki utworów" table.
type dashboardStatsRow struct {
	Place         int
	VideoID       string
	Artist        string
	Title         string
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

// dashboardDistCell is one histogram cell of the "Rozkład punktów" table.
type dashboardDistCell struct {
	Count int
	Pct   int // bar width, relative to the highest count in its column
}

// dashboardDistRow is one row of the "Rozkład punktów" table.
type dashboardDistRow struct {
	VideoID string
	Top3    bool
	Cells   []dashboardDistCell
}

// dashboardManagedVoting is one managed voting's statistics section.
type dashboardManagedVoting struct {
	Title      string
	Code       string
	Link       string
	Deadline   string
	Votes      int
	HasVotes   bool
	Top3       []dashboardPodiumEntry
	Stats      []dashboardStatsRow
	DistHeader []int
	DistRows   []dashboardDistRow
}

// dashboardTotalRow is one row of a legacy voting's totals table.
type dashboardTotalRow struct {
	Position int
	ID       string
	Artist   string
	Title    string
	Points   int
}

// dashboardRankedRow is one ranked song line inside a legacy submission.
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
	User      string // username the submission is linked to, "" = anonymous
	Ranked    []dashboardRankedRow
}

// dashboardVoting is one legacy per-key statistics section of the page.
type dashboardVoting struct {
	Key         string
	Count       int
	Totals      []dashboardTotalRow
	Submissions []dashboardSubmission
}

// dashboardData is everything the template renders.
type dashboardData struct {
	Form      dashboardForm
	FormError string
	Votings   []dashboardVotingRow
	Managed   []dashboardManagedVoting
	Stats     []dashboardVoting
}

// --- basic auth ---------------------------------------------------------------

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

// dashboardGate enforces that the dashboard is enabled and the request
// carries valid credentials. It writes the response itself when denied.
func (s *Server) dashboardGate(w http.ResponseWriter, r *http.Request) bool {
	if !s.dashboardEnabled() {
		// Feature off: indistinguishable from any other unknown page.
		http.NotFound(w, r)
		return false
	}
	if !s.dashboardAuthorized(r) {
		w.Header().Set("WWW-Authenticate", dashboardRealm)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, "Wymagana autoryzacja.")
		return false
	}
	return true
}

// publicBaseURL returns the base URL for short links: PUBLIC_BASE_URL when
// set, else the scheme + host the request arrived on (https when via TLS or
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

// --- dashboard rendering -----------------------------------------------------

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	if !s.dashboardGate(w, r) {
		return
	}
	s.renderDashboard(w, r, http.StatusOK, dashboardData{})
}

// renderDashboard assembles the whole page (management + statistics) and
// writes it with the given status. A non-empty data.FormError re-renders the
// create form with the entered values kept.
func (s *Server) renderDashboard(w http.ResponseWriter, r *http.Request, status int, data dashboardData) {
	base := s.publicBaseURL(r)

	// Managed votings with per-key submission counts.
	votings, err := s.store.ListAllVotings(r.Context())
	if err != nil {
		http.Error(w, "failed to list votings", http.StatusInternalServerError)
		return
	}
	counts := map[string]int{}
	if summaries, err := s.store.ListVotings(r.Context()); err == nil {
		for _, sum := range summaries {
			counts[sum.VotingKey] = sum.Submissions
		}
	}
	data.Votings = make([]dashboardVotingRow, 0, len(votings))
	for _, v := range votings {
		data.Votings = append(data.Votings, dashboardVotingRow{
			Title:    v.Title,
			Code:     v.Code,
			Link:     base + "/v/" + v.Code,
			Deadline: formatDeadline(v.Deadline),
			Votes:    counts[v.VotingKey],
		})
	}

	// Rich statistics per managed voting.
	managedKeys := map[string]bool{}
	data.Managed = make([]dashboardManagedVoting, 0, len(votings))
	for _, v := range votings {
		managedKeys[v.VotingKey] = true
		stats, err := s.store.VotingStats(r.Context(), v.Code)
		if err != nil {
			http.Error(w, "failed to compute statistics", http.StatusInternalServerError)
			return
		}
		data.Managed = append(data.Managed, buildManagedSection(v, base, counts[v.VotingKey], stats))
	}

	// Legacy per-key statistics sections (only for codeless submissions).
	summaries, err := s.store.ListVotings(r.Context())
	if err != nil {
		http.Error(w, "failed to list votings", http.StatusInternalServerError)
		return
	}
	data.Stats = make([]dashboardVoting, 0, len(summaries))
	for _, sum := range summaries {
		if managedKeys[sum.VotingKey] {
			continue // covered by a managed voting's section above
		}
		subs, err := s.store.ListSubmissions(r.Context(), sum.VotingKey)
		if err != nil {
			http.Error(w, "failed to list submissions", http.StatusInternalServerError)
			return
		}
		section := dashboardVoting{Key: sum.VotingKey, Count: sum.Submissions,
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
				User:      sub.UserID,
				Ranked:    []dashboardRankedRow{},
			}
			for i, rs := range sub.Payload.Ranked {
				entry.Ranked = append(entry.Ranked, dashboardRankedRow{
					Position: i + 1, Points: rs.Points, Artist: rs.Artist, Title: rs.Title,
				})
			}
			section.Submissions = append(section.Submissions, entry)
		}
		data.Stats = append(data.Stats, section)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	dashboardTemplate.Execute(w, data)
}

// buildManagedSection turns a voting plus its SongStats into the template's
// section model, including the Top 3 podium and the histogram columns.
func buildManagedSection(v store.Voting, base string, votes int, stats []store.SongStats) dashboardManagedVoting {
	section := dashboardManagedVoting{
		Title:      v.Title,
		Code:       v.Code,
		Link:       base + "/v/" + v.Code,
		Deadline:   formatDeadline(v.Deadline),
		Votes:      votes,
		HasVotes:   votes > 0,
		DistHeader: store.DistPoints[:],
	}
	if len(stats) == 0 {
		return section
	}

	// Per-column maxima for the histogram bar widths.
	var colMax [11]int
	for _, st := range stats {
		for i, c := range st.Distribution {
			if c > colMax[i] {
				colMax[i] = c
			}
		}
	}

	for i, st := range stats {
		row := dashboardStatsRow{
			Place:         i + 1,
			VideoID:       st.VideoID,
			Artist:        st.Artist,
			Title:         st.Title,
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
		}
		section.Stats = append(section.Stats, row)
		if i < 3 {
			section.Top3 = append(section.Top3, dashboardPodiumEntry{
				Place: i + 1, Points: st.TotalPoints, VideoID: st.VideoID, Artist: st.Artist, Title: st.Title,
			})
		}
		cells := make([]dashboardDistCell, len(st.Distribution))
		for j, c := range st.Distribution {
			pct := 0
			if colMax[j] > 0 {
				pct = c * 100 / colMax[j]
			}
			cells[j] = dashboardDistCell{Count: c, Pct: pct}
		}
		section.DistRows = append(section.DistRows, dashboardDistRow{VideoID: st.VideoID, Top3: i < 3, Cells: cells})
	}
	return section
}

// formatDeadline renders a voting deadline for the dashboard.
func formatDeadline(deadline *time.Time) string {
	if deadline == nil {
		return "—"
	}
	return deadline.Format("2006-01-02 15:04")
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

// --- create / delete forms ----------------------------------------------------

// handleCreateVotingForm creates a voting from the dashboard form.
func (s *Server) handleCreateVotingForm(w http.ResponseWriter, r *http.Request) {
	if !s.dashboardGate(w, r) {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := r.ParseForm(); err != nil {
		s.renderDashboard(w, r, http.StatusBadRequest, dashboardData{FormError: "Nieprawidłowe dane formularza."})
		return
	}
	form := dashboardForm{
		Title:    strings.TrimSpace(r.PostFormValue("title")),
		Videos:   r.PostFormValue("videos"),
		Deadline: strings.TrimSpace(r.PostFormValue("deadline")),
	}

	// Validate; on any failure re-render with a Polish error and keep values.
	data := dashboardData{Form: form}
	reject := func(status int, msg string) {
		data.FormError = msg
		s.renderDashboard(w, r, status, data)
	}
	if form.Title == "" {
		reject(http.StatusBadRequest, "Podaj tytuł głosowania.")
		return
	}
	if utf8.RuneCountInString(form.Title) > maxTitleLength {
		reject(http.StatusBadRequest, "Tytuł może mieć co najwyżej 200 znaków.")
		return
	}
	extracted := eurovision.ExtractVideoIDs(form.Videos)
	if len(extracted.Invalid) > 0 {
		reject(http.StatusBadRequest, "Nieprawidłowe wpisy: "+strings.Join(extracted.Invalid, ", ")+".")
		return
	}
	if len(extracted.IDs) == 0 {
		reject(http.StatusBadRequest, "Podaj co najmniej jeden film.")
		return
	}
	deadline, err := parseDeadline(form.Deadline)
	if err != nil {
		reject(http.StatusBadRequest, "Nieprawidłowy format terminu.")
		return
	}

	if _, err := s.store.CreateVoting(r.Context(), form.Title, strings.Join(extracted.IDs, ","), deadline); err != nil {
		http.Error(w, "failed to create voting", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}

// handleDeleteVotingForm removes a managed voting (never its submissions).
func (s *Server) handleDeleteVotingForm(w http.ResponseWriter, r *http.Request) {
	if !s.dashboardGate(w, r) {
		return
	}
	if err := s.store.DeleteVoting(r.Context(), r.PathValue("code")); err != nil {
		http.Error(w, "failed to delete voting", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}

// parseDeadline parses the optional deadline field: RFC3339, or the
// datetime-local shape "2006-01-02T15:04" in the server's local timezone.
func parseDeadline(raw string) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return &t, nil
	}
	t, err := time.ParseInLocation("2006-01-02T15:04", raw, time.Local)
	if err != nil {
		return nil, errors.New("invalid deadline format")
	}
	return &t, nil
}

// --- short link ---------------------------------------------------------------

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
