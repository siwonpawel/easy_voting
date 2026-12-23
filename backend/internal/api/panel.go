package api

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"easy-voting/backend/internal/store"
	"easy-voting/backend/internal/voting"
)

// The stats panel unlocks with an in-page PIN form (no HTTP Basic auth, so no
// browser password popup). A correct PIN sets one stateless cookie holding
// "code.hmac", the MAC of statsToken (see authcookie.go for the scheme the
// panel shares with the personal /me dashboard).
const (
	// statsCookieName is the cookie's name; the Path attribute scopes it to
	// one voting's panel.
	statsCookieName = "easy_voting_stats"
	// statsTokenPrefix domain-separates the MAC from any other use of the hash.
	statsTokenPrefix = "stats-panel:"
)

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
  /* One submission's head line with its "Usuń" button on the right. */
  .sub-top { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem;
             justify-content: space-between; margin-bottom: .3rem; }
  .sub-top .sub-head { margin: 0; }
  button.small { padding: .15rem .6rem; font-size: .85em; }
  /* The confirmation page's "Usuń głos" + "Wróć" pair, side by side. */
  .actions-row { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem;
                 margin: .9rem 0 0; }
  .empty { color: #a6a6c3; font-style: italic; margin-top: 2rem; }
  .pts { font-weight: 600; color: #ffd76e; }
  button { background: #37375a; color: #e8e8ef; border: 1px solid #4c4c7a; border-radius: .3rem;
           padding: .35rem .9rem; font: inherit; cursor: pointer; }
  button:hover { background: #4c4c7a; }
  input, textarea, select { background: #14141c; color: #e8e8ef; border: 1px solid #2c2c44;
                            border-radius: .3rem; padding: .4rem .5rem; font: inherit; }
  label { display: grid; gap: .2rem; font-weight: 600; }
  .hint { color: #a6a6c3; font-size: .85em; font-weight: 400; }
  .error { background: #4a1d1d; border: 1px solid #7a2e2e; color: #ffb3b3;
           border-radius: .3rem; padding: .5rem .7rem; margin: .6rem 0; }
  .ok { background: #1d3a24; border: 1px solid #2e7a45; color: #b6ffcf;
        border-radius: .3rem; padding: .5rem .7rem; margin: .6rem 0; }
  /* The 24-hour deadline control (see deadline.go): a date input next to a
     time select, side by side where there is room. */
  fieldset.deadline { border: 1px solid #2c2c44; border-radius: .4rem; margin: 0;
                      padding: .45rem .8rem .6rem; display: grid; gap: .4rem; }
  fieldset.deadline legend { padding: 0 .3rem; font-weight: 600; }
  .deadline-fields { display: flex; flex-wrap: wrap; align-items: end; gap: .7rem; }
  .deadline-form { display: flex; flex-wrap: wrap; align-items: end; gap: .7rem;
                   margin: .5rem 0 .3rem; }
  .deadline-form .actions { display: flex; gap: .5rem; }
  a.button { display: inline-block; background: #37375a; color: #e8e8ef; border: 1px solid #4c4c7a;
             border-radius: .3rem; padding: .35rem .9rem; text-decoration: none; }
  a.button:hover { background: #4c4c7a; }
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
  tr.top3 td { background: #2b2b45; }
  .nowrap { white-space: nowrap; }
  .chart { margin: .5rem 0 1rem; }
  .crow { display: grid; grid-template-columns: 2.2rem 1fr 4.6rem; gap: .6rem; align-items: center;
          padding: .4rem .2rem; border-bottom: 1px solid #26263a; }
  .crow:last-child { border-bottom: none; }
  .cplace { font-weight: 700; color: #a6a6c3; text-align: right; }
  .crow.top .cplace { color: #ffd76e; }
  .cpts { font-weight: 700; color: #ffd76e; text-align: right; }
  .cbarwrap { background: #232335; border-radius: .25rem; height: .8rem; overflow: hidden; margin: .18rem 0; }
  .cbar { height: 100%; background: #5a5a8c; border-radius: .25rem .15rem .15rem .25rem; }
  .crow.top .cbar { background: linear-gradient(90deg, #8a6d1f, #ffd76e); }
  .cmeta { color: #a6a6c3; font-size: .8rem; }
  table.heat th, table.heat td { text-align: center; }
  table.heat td.heat { font-weight: 600; border-color: #26263a; }
  table.heat td.zero { color: #4c4c6a; font-weight: 400; }
  table.heat td.h1 { background: rgba(255,215,110,.2); }
  table.heat td.h2 { background: rgba(255,215,110,.33); }
  table.heat td.h3 { background: rgba(255,215,110,.46); }
  table.heat td.h4 { background: rgba(255,215,110,.6); }
  table.heat td.h5 { background: rgba(255,215,110,.75); }
  /* The bump chart: one line per song, from the catalog order through every
     vote. Hover/focus isolates a song without any client-side JavaScript. */
  .rounds-chart-wrap { overflow-x: auto; margin: .5rem 0 1rem; border: 1px solid #2c2c44;
                       border-radius: .4rem; background: #181822; }
  .rounds-chart { display: block; }
  .rounds-chart .grid-line { stroke: #2c2c44; stroke-width: 1; }
  .rounds-chart .axis-label { fill: #a6a6c3; font-size: 11px; text-anchor: middle; }
  .rounds-chart .place-label { fill: #a6a6c3; font-size: 11px; text-anchor: end; }
  .rounds-chart .song { outline: none; cursor: default; }
  .rounds-chart .song polyline { fill: none; stroke-width: 2; opacity: .9; }
  .rounds-chart .song circle { stroke-width: 2; }
  .rounds-chart .song-label { font-size: 12px; }
  .rounds-chart .song:hover polyline, .rounds-chart .song:focus polyline { stroke-width: 4; opacity: 1; }
  .rounds-chart .song:hover circle, .rounds-chart .song:focus circle { stroke-width: 3; }
  .rounds-chart .song:hover .song-label, .rounds-chart .song:focus .song-label { font-weight: 700; }
  .rounds-chart:has(.song:hover) .song:not(:hover),
  .rounds-chart:has(.song:focus) .song:not(:focus) { opacity: .16; }
  details.fold { margin: .6rem 0 1rem; }
  details.fold summary { cursor: pointer; color: #c3c3dd; padding: .3rem 0; }
  details.fold[open] summary { border-bottom: 1px dashed #2c2c44; margin-bottom: .6rem; }
` + siteHeaderStyle

// panelTemplate renders one voting's statistics panel. All dynamic values
// are inserted through html/template's contextual auto-escaping.
var panelTemplate = template.Must(template.New("panel").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Statystyki — Easy Voting</title>
{{privateMetaTags "Statystyki"}}
<style>` + panelStyle + `</style>
</head>
<body>
` + siteHeader + `
<h1>{{.Title}}</h1>
<p class="count">Kod: <code>{{.Code}}</code> · Link do głosowania: <code>{{.VotingLink}}</code> · Rozpoczęcie: {{.StartsAt}} · Deadline: {{.Deadline}} · Liczba głosów: {{.Votes}}</p>
{{if .NotStarted}}<p class="warn">Głosowanie jeszcze się nie rozpoczęło ({{.StartsAt}}) — jest niewidoczne dla głosujących i nie przyjmuje głosów.</p>{{end}}
{{if .Closed}}<p class="warn">Głosowanie zakończone {{.Deadline}} — wyniki są publiczne, panel nie wymaga już PIN-u.</p>{{end}}
{{if .AuthorSession}}<p class="ok">Zalogowany jako twórca tego głosowania — PIN nie jest potrzebny. PIN nadal otwiera ten panel osobom bez tego konta.</p>{{end}}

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

  <h3>Wyniki</h3>
  <div class="chart">
    {{range .Stats}}
    <div class="crow{{if .Top3}} top{{end}}">
      <div class="cplace">{{.Place}}.</div>
      <div>
        <div><a href="https://youtu.be/{{.VideoID}}">{{.Label}}</a></div>
        <div class="cbarwrap"><div class="cbar" style="width: {{.Pct}}%"></div></div>
        <div class="cmeta">{{.Meta}}</div>
      </div>
      <div class="cpts">{{.TotalPoints}} pkt</div>
    </div>
    {{end}}
  </div>

  {{if .Rounds}}
  <h3>Zmiany miejsc</h3>
  <p class="hint">Każda linia to jeden utwór: miejsce przed głosowaniem („Start”)
    i po kolejnych głosach. Najedź na linię albo punkt (lub przejdź klawiszem Tab),
    aby podświetlić utwór; punkt pokazuje też jego miejsce i punkty.</p>
  <div class="rounds-chart-wrap">
    <svg class="rounds-chart" viewBox="0 0 {{.Rounds.Width}} {{.Rounds.Height}}"
      width="{{.Rounds.Width}}" height="{{.Rounds.Height}}" role="img"
      aria-label="Zmiany miejsc utworów po kolejnych głosach">
      <title>Zmiany miejsc utworów po kolejnych głosach</title>
      {{range .Rounds.Grid}}
      <line class="grid-line" x1="{{.X1}}" y1="{{.Y}}" x2="{{.X2}}" y2="{{.Y}}"></line>
      <text class="place-label" x="{{.LabelX}}" y="{{.LabelY}}">{{.Label}}</text>
      {{end}}
      {{range .Rounds.Axis}}
      <text class="axis-label" x="{{.X}}" y="{{.Y}}">{{.Label}}</text>
      {{end}}
      {{range .Rounds.Songs}}
      <g class="song" tabindex="0" stroke="{{.Color}}" fill="{{.Color}}">
        <title>{{.FullLabel}}</title>
        <polyline points="{{.Path}}"></polyline>
        {{range .Points}}
        <circle cx="{{.X}}" cy="{{.Y}}" r="3" fill="#181822"><title>{{.Tooltip}}</title></circle>
        {{end}}
        <text class="song-label" x="{{.LabelX}}" y="{{.LabelY}}">{{.Label}}</text>
      </g>
      {{end}}
    </svg>
  </div>
  {{end}}

  <h3>Rozkład punktów</h3>
  <table class="heat">
    <thead>
      <tr><th>Utwór</th>
        {{range .DistHeader}}<th class="num">{{.}}</th>{{end}}
      </tr>
    </thead>
    <tbody>
      {{range .DistRows}}
      <tr {{if .Top3}}class="top3"{{end}}>
        <td class="nowrap"><a href="https://youtu.be/{{.VideoID}}">{{.Label}}</a></td>
        {{range .Cells}}
        <td class="heat{{if .Level}} h{{.Level}}{{else}} zero{{end}}">{{if .Level}}{{.Count}}{{else}}·{{end}}</td>
        {{end}}
      </tr>
      {{end}}
    </tbody>
  </table>

  <details class="fold">
    <summary>Statystyki utworów — pełna tabela</summary>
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
  </details>

  <h3>Głosy</h3>
  {{range .Submissions}}
  <div class="sub">
    <div class="sub-top">
      <p class="sub-head">Głos {{.Number}}/{{.Total}} · Data: {{.CreatedAt}} — Głosujący: {{if .Voter}}{{.Voter}}{{else}}—{{end}}{{if .User}} (user: {{.User}}){{end}}</p>
      {{if $.CanManage}}
      <form method="post" action="/stats/{{$.Code}}/votes/delete">
        <input type="hidden" name="submission_id" value="{{.ID}}">
        <button class="danger small" type="submit">Usuń</button>
      </form>
      {{end}}
    </div>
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
  <p class="hint">Utworów działającego głosowania nie da się już zmienić — skopiuj je do nowego,
    popraw, co trzeba, i zapisz (nowe głosowanie dostanie własny kod).</p>
  <p><a class="button" href="/create?from={{.Code}}">Skopiuj do nowego głosowania</a></p>
  {{if .CanManage}}
  {{if .Note}}<p class="ok">{{.Note}}</p>{{end}}
  <h3>Rozpoczęcie głosowania</h3>
  <p class="count">Obecne rozpoczęcie: {{.StartsAt}}</p>
  {{if .StartError}}<p class="error">{{.StartError}}</p>{{end}}
  <form class="deadline-form" method="post" action="/stats/{{.Code}}/start">
    <label>Data
      <input type="date" name="start_date" value="{{.StartForm.Date}}">
    </label>
    <label>Godzina (24h)
      <select name="start_time">
        <option value="">—</option>
        {{range .StartForm.Times}}<option value="{{.Value}}"{{if .Selected}} selected{{end}}>{{.Value}}</option>{{end}}
      </select>
    </label>
    <div class="actions">
      <button type="submit" name="action" value="save">Zapisz rozpoczęcie</button>
      <button type="submit" name="action" value="clear" class="danger">Rozpocznij teraz</button>
    </div>
  </form>
  <p class="hint">Przed rozpoczęciem głosowanie jest niewidoczne dla głosujących i nie przyjmuje głosów.
    „Rozpocznij teraz” otwiera je natychmiast.</p>
  <h3>Termin głosowania</h3>
  <p class="count">Obecny termin: {{if .HasDeadline}}{{.Deadline}}{{else}}brak{{end}}</p>
  {{if .DeadlineError}}<p class="error">{{.DeadlineError}}</p>{{end}}
  <form class="deadline-form" method="post" action="/stats/{{.Code}}/deadline">
    <label>Data
      <input type="date" name="deadline_date" value="{{.DeadlineForm.Date}}">
    </label>
    <label>Godzina (24h)
      <select name="deadline_time">
        <option value="">—</option>
        {{range .DeadlineForm.Times}}<option value="{{.Value}}"{{if .Selected}} selected{{end}}>{{.Value}}</option>{{end}}
      </select>
    </label>
    <div class="actions">
      <button type="submit" name="action" value="save">Zapisz termin</button>
      <button type="submit" name="action" value="clear" class="danger">Usuń termin</button>
    </div>
  </form>
  <p class="hint">Zmiana terminu nie rusza niczego innego. Wydłużenie terminu po jego upływie
    otwiera głosowanie ponownie.</p>
  {{end}}
  <form method="post" action="/stats/{{.Code}}/delete">
    <button class="danger" type="submit">Usuń głosowanie</button>
  </form>
</section>
</body>
</html>
`))

// pinTemplate is the in-page PIN lock (no client-side JS, no Basic auth).
var pinTemplate = template.Must(template.New("pin").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Panel organizatora — Easy Voting</title>
{{privateMetaTags "Panel organizatora"}}
<style>` + panelStyle + `</style>
</head>
<body>
` + siteHeader + `
<h1>Panel organizatora — podaj PIN głosowania</h1>
<p class="count">Głosowanie: <b>{{.Title}}</b> · Kod: <code>{{.Code}}</code></p>
{{if .Error}}<p class="error">{{.Error}}</p>{{end}}
<p>Panel jest zabezpieczony PIN-em, który ustawiono przy tworzeniu głosowania.</p>
<form method="post" action="/stats/{{.Code}}">
  <label>PIN
    <input type="password" name="pin" inputmode="numeric" autocomplete="off" required autofocus>
  </label>
  <p><button type="submit">Wejdź</button></p>
</form>
</body>
</html>
`))

// confirmTemplate asks before deleting a voting (no client-side JS).
var confirmTemplate = template.Must(template.New("confirm").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Usunąć głosowanie? — Easy Voting</title>
{{privateMetaTags "Usunąć głosowanie?"}}
<style>` + panelStyle + `</style>
</head>
<body>
` + siteHeader + `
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

// voteDeleteTemplate asks before removing one voter's votes (no client-side
// JS): the same no-JS confirmation the voting delete uses, for one submission.
// "Usuń głos" posts on to the confirm route (formaction), "Wróć" only links
// back to the panel and writes nothing.
var voteDeleteTemplate = template.Must(template.New("vote-delete").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Usunąć ten głos? — Easy Voting</title>
{{privateMetaTags "Usunąć ten głos?"}}
<style>` + panelStyle + `</style>
</head>
<body>
` + siteHeader + `
<h1>Czy na pewno usunąć ten głos?</h1>
<p class="count">Głosowanie: <b>{{.Title}}</b> · Kod: <code>{{.Code}}</code></p>
<table>
  <tbody>
    <tr><th>Głosujący</th><td>{{if .Voter}}{{.Voter}}{{else}}—{{end}}{{if .User}} (user: {{.User}}){{end}}</td></tr>
    <tr><th>Data</th><td>{{.CreatedAt}}</td></tr>
    <tr><th>Utwory</th><td>{{.Songs}} ({{.Ranked}} w rankingu, {{.Unranked}} poza rankingiem)</td></tr>
    <tr><th>Suma punktów</th><td>{{.Points}} pkt</td></tr>
  </tbody>
</table>
<p>Usunięcie kasuje ten jeden głos wraz z jego punktami za utwory — statystyki
  i miejsca w rankingu przeliczą się od razu. Pozostałe głosy zostają nietknięte.</p>
<form method="post" action="/stats/{{.Code}}/votes/delete">
  <input type="hidden" name="submission_id" value="{{.SubmissionID}}">
  <p class="actions-row">
    <button class="danger" type="submit" formaction="/stats/{{.Code}}/votes/delete/confirm">Usuń głos</button>
    <a class="button" href="/stats/{{.Code}}">Wróć</a>
  </p>
</form>
</body>
</html>
`))

// deletedTemplate is shown after a voting was deleted.
var deletedTemplate = template.Must(template.New("deleted").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Usunięto — Easy Voting</title>
{{privateMetaTags "Usunięto"}}
<style>` + panelStyle + `</style>
</head>
<body>
` + siteHeader + `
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
	Pct           int
	Meta          string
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
	Level int // heat intensity 1..5, 0 = no votes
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
	ID        int64
	Number    int // 1-based position among the voting's submissions
	Total     int // how many submissions the voting has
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
	Closed      bool // deadline passed: the panel is public
	Votes       int
	HasVotes    bool
	Top3        []panelPodiumEntry
	Stats       []panelStatsRow
	DistHeader  [11]int
	DistRows    []panelDistRow
	Submissions []panelSubmission
	// Rounds is the interactive bump chart of places over the submissions;
	// nil while the voting has no votes.
	Rounds *panelRoundsChart

	// CanManage is true when the request carries this voting's panel cookie
	// or belongs to the account that created it: only then does the panel
	// offer the deadline form (a closed voting's panel is public, but
	// editing it is not).
	CanManage bool
	// AuthorSession marks a panel reached with the creator's account
	// instead of the PIN, so the page can say why it asked for nothing.
	AuthorSession bool
	// HasDeadline reports whether the voting has a deadline at all; the
	// deadline section renders "brak" otherwise.
	HasDeadline bool
	// DeadlineForm is the 24-hour date + time pair of the deadline editor.
	DeadlineForm deadlineFields
	// StartsAt is the voting's start date, formatted for the header and the
	// start-date section; NotStarted marks a voting that has not opened yet
	// (invisible to voters, no votes accepted).
	StartsAt   string
	NotStarted bool
	// StartForm is the 24-hour date + time pair of the start-date editor.
	StartForm deadlineFields
	// Note, DeadlineError and StartError are the outcome of the last panel
	// action: a success note in Polish, or the reason the submitted date of
	// one of the two editors was rejected.
	Note          string
	DeadlineError string
	StartError    string
}

// voteDeleteTarget is the confirmation page's view of one submission that is
// about to be removed: who voted, when, and how much of the ballot it holds.
type voteDeleteTarget struct {
	Title        string
	Code         string
	SubmissionID int64
	Voter        string
	User         string
	CreatedAt    string
	Songs        int
	Ranked       int
	Unranked     int
	Points       int
}

// panelNoteKeys maps the ?note= key a panel redirect carries onto the Polish
// note the panel shows. It is an allow-list, so a crafted query string can
// never put its own text on the page. The one note that names the account a
// removal also deleted carries it at noteAccountSlot, filled from the
// redirect's ?konto= field (see panelNote).
var panelNoteKeys = map[string]string{
	noteVoteDeleted:            "Głos usunięty.",
	noteVoteDeletedWithAccount: "Głos usunięty. Konto " + noteAccountSlot + " też usunięte — nie miało już żadnych głosów.",
}

// The ?note= keys the vote-removal redirect can carry, and the slot in the
// note text that holds the deleted account's username.
const (
	noteVoteDeleted            = "glos-usuniety"
	noteVoteDeletedWithAccount = "glos-usuniety-konto"
	noteAccountSlot            = "%s"
)

// panelNote returns the note a redirect asked for ("" for none or unknown).
func panelNote(r *http.Request) string {
	q := r.URL.Query()
	text, ok := panelNoteKeys[q.Get("note")]
	if !ok {
		return ""
	}
	if !strings.Contains(text, noteAccountSlot) {
		return text
	}
	// The account name travels as data of its own (?konto=), never as part of
	// the message, and it has to look like a username: a hand-made URL cannot
	// put arbitrary text into the note (the template escapes what it does
	// show). Without a usable name the plain removal note still tells the
	// organizer the vote is gone.
	account := q.Get("konto")
	if !usernamePattern.MatchString(account) {
		return panelNoteKeys[noteVoteDeleted]
	}
	return strings.Replace(text, noteAccountSlot, account, 1)
}

// --- auth --------------------------------------------------------------------

// statsVoting resolves the voting of a stats-panel request: unknown codes and
// votings without a PIN answer 404 (their panel stays disabled). It writes the
// response itself when it returns false.
func (s *Server) statsVoting(w http.ResponseWriter, r *http.Request) (store.Voting, bool) {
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
	return v, true
}

// statsAuth resolves the voting of a stats-panel request and accepts the
// request when it may manage the panel — its cookie, or the session of the
// account that created the voting. Otherwise it renders the PIN page itself —
// 200 for a page view, 401 for the panel's own POST forms — and returns false.
// There is no WWW-Authenticate header in this flow: the lock is the page.
// It guards the organizer-only actions (the delete flow), which stay locked
// even after the voting's deadline passed.
func (s *Server) statsAuth(w http.ResponseWriter, r *http.Request) (store.Voting, bool) {
	v, ok := s.statsVoting(w, r)
	if !ok {
		return store.Voting{}, false
	}
	if s.statsAccess(r, v) {
		return v, true
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		status = http.StatusUnauthorized
	}
	s.writeStatsPIN(w, v, "", status)
	return store.Voting{}, false
}

// statsAccess reports whether this request may read and manage the voting's
// panel: it carries the panel cookie, or the browser is signed in as the
// account that created the voting. The creator typed this PIN when creating the
// voting, so asking for it again on every visit is busywork; everyone else —
// a voter, or the author signed out on a shared machine — still needs it.
func (s *Server) statsAccess(r *http.Request, v store.Voting) bool {
	return s.statsCookieValid(r, v) || s.isVotingAuthor(r, v)
}

// isVotingAuthor reports whether the browser's session belongs to the account
// that created this voting. An ownerless voting (created before accounts were
// recorded) has no author, only its PIN.
func (s *Server) isVotingAuthor(r *http.Request, v store.Voting) bool {
	if v.CreatedBy == "" {
		return false
	}
	auth, found, err := s.meAccount(r)
	if err != nil || !found {
		return false
	}
	return auth.Username == v.CreatedBy
}

// writeStatsPIN renders the PIN page with the given status and error message.
func (s *Server) writeStatsPIN(w http.ResponseWriter, v store.Voting, errMsg string, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	pinTemplate.Execute(w, struct {
		Title string
		Code  string
		Error string
	}{Title: v.Title, Code: v.Code, Error: errMsg})
}

// handleStatsPin checks the submitted PIN (bcrypt against the stored hash,
// exactly like the old Basic auth did): a wrong PIN re-renders the PIN page
// with an error, a correct one sets the panel cookie and redirects back to the
// panel.
func (s *Server) handleStatsPin(w http.ResponseWriter, r *http.Request) {
	v, ok := s.statsVoting(w, r)
	if !ok {
		return
	}
	pin := r.PostFormValue("pin")
	if bcrypt.CompareHashAndPassword([]byte(v.PinHash), []byte(pin)) != nil {
		s.writeStatsPIN(w, v, "Nieprawidłowy PIN.", http.StatusUnauthorized)
		return
	}
	setAuthCookie(w, statsCookieName, statsCookieValue(v), "/stats/"+v.Code)
	http.Redirect(w, r, "/stats/"+v.Code, http.StatusSeeOther)
}

// statsCookieValue is the cookie payload "code.hmac" of one voting.
func statsCookieValue(v store.Voting) string {
	return v.Code + "." + statsToken(v.PinHash, v.Code)
}

// statsToken is the panel cookie's MAC of one voting (the code is both the
// cookie's subject and, with the prefix, its MAC domain).
func statsToken(pinHash, code string) string {
	return authCookieMAC(pinHash, statsTokenPrefix, code)
}

// statsCookieValid reports whether the request carries this voting's panel
// cookie with the expected token (constant-time comparison).
func (s *Server) statsCookieValid(r *http.Request, v store.Voting) bool {
	code, mac, ok := authCookieParts(r, statsCookieName)
	if !ok || code != v.Code {
		return false
	}
	return hmac.Equal([]byte(mac), []byte(statsToken(v.PinHash, v.Code)))
}

// --- handlers ------------------------------------------------------------------

// handleStatsPanel renders one voting's statistics panel. It is readable with
// the panel cookie, by the account that created the voting, and — once the
// voting's deadline has passed — without either: results become public when
// voting closes. Everything else (the delete flow and the deadline editor)
// stays behind the PIN or the creator's session.
func (s *Server) handleStatsPanel(w http.ResponseWriter, r *http.Request) {
	v, ok := s.statsVoting(w, r)
	if !ok {
		return
	}
	if !s.statsAccess(r, v) && !votingClosed(v) {
		s.writeStatsPIN(w, v, "", http.StatusOK)
		return
	}
	s.renderPanel(w, r, v, http.StatusOK, panelNote(r), "", "")
}

// renderPanel writes the panel of v, with an optional success note or the
// error of the editor action that led here (deadlineErr for the deadline
// editor, startErr for the start-date one).
func (s *Server) renderPanel(w http.ResponseWriter, r *http.Request, v store.Voting, status int, note, deadlineErr, startErr string) {
	data, err := s.buildPanel(r, v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	data.Note = note
	data.DeadlineError = deadlineErr
	data.StartError = startErr
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	panelTemplate.Execute(w, data)
}

// handleStatsDeadline saves or clears the voting's deadline through the 24-hour
// date + time controls. Like the delete flow it requires the panel cookie (a
// closed voting's panel is public, its deadline is not), and it accepts a
// closed voting on purpose: extending the deadline is how an organizer reopens
// one. The form posts one action value — "save" (the default) or "clear" — so
// clearing needs no second route; everything happens through the single
// deadline-column UPDATE behind s.store.SetVotingDeadline.
func (s *Server) handleStatsDeadline(w http.ResponseWriter, r *http.Request) {
	v, ok := s.statsAuth(w, r)
	if !ok {
		return
	}
	const invalidTerm = "Nieprawidłowy termin — wybierz datę i godzinę (24h)."
	var (
		deadline *time.Time
		note     = "Termin zapisany."
		err      error
	)
	if r.PostFormValue("action") == "clear" {
		note = "Termin usunięty."
	} else {
		combined, err := combineDeadline(r.PostFormValue("deadline_date"), r.PostFormValue("deadline_time"), s.loc)
		if err != nil || combined == "" {
			s.renderPanel(w, r, v, http.StatusBadRequest, "",
				"Nieprawidłowy termin — wybierz datę i godzinę (24h) albo użyj „Usuń termin”.", "")
			return
		}
		if deadline, err = s.parseDeadline(combined); err != nil {
			s.renderPanel(w, r, v, http.StatusBadRequest, "", invalidTerm, "")
			return
		}
	}
	if err := s.store.SetVotingDeadline(r.Context(), v.Code, deadline); err != nil {
		http.Error(w, "failed to update the deadline", http.StatusInternalServerError)
		return
	}
	// Re-read the voting so the panel header shows the deadline the edit
	// just produced (the delete rule, the closed flag and the votes follow
	// from it).
	updated, err := s.store.GetVoting(r.Context(), v.Code)
	if err != nil {
		http.Error(w, "failed to load voting", http.StatusInternalServerError)
		return
	}
	s.renderPanel(w, r, updated, http.StatusOK, note, "", "")
}

// handleStatsStart saves a new start date or — with action=clear — restarts
// the voting right now. It is the start-date twin of handleStatsDeadline: the
// same panel cookie (a public, closed panel is readable but never editable),
// the same 24-hour date + time pair, one action value and one column UPDATE
// behind s.store.SetVotingStart. Starting early is allowed on purpose: an
// organizer who finished preparing a voting does not have to wait for the date
// they typed earlier.
func (s *Server) handleStatsStart(w http.ResponseWriter, r *http.Request) {
	v, ok := s.statsAuth(w, r)
	if !ok {
		return
	}
	var (
		startsAt time.Time
		note     = "Rozpoczęcie zapisane."
	)
	if r.PostFormValue("action") == "clear" {
		startsAt = time.Now()
		note = "Głosowanie rozpoczęte teraz."
	} else {
		combined, err := combineDeadline(r.PostFormValue("start_date"), r.PostFormValue("start_time"), s.loc)
		if err != nil || combined == "" {
			s.renderPanel(w, r, v, http.StatusBadRequest, "",
				"", "Nieprawidłowe rozpoczęcie — wybierz datę i godzinę (24h) albo użyj „Rozpocznij teraz”.")
			return
		}
		parsed, err := s.parseDeadline(combined)
		if err != nil || parsed == nil {
			s.renderPanel(w, r, v, http.StatusBadRequest, "",
				"", "Nieprawidłowe rozpoczęcie — wybierz datę i godzinę (24h).")
			return
		}
		startsAt = *parsed
	}
	if err := s.store.SetVotingStart(r.Context(), v.Code, startsAt); err != nil {
		http.Error(w, "failed to update the start date", http.StatusInternalServerError)
		return
	}
	// Re-read the voting so the header and both editors show the dates the
	// edit just produced.
	updated, err := s.store.GetVoting(r.Context(), v.Code)
	if err != nil {
		http.Error(w, "failed to load voting", http.StatusInternalServerError)
		return
	}
	s.renderPanel(w, r, updated, http.StatusOK, note, "", "")
}

// votingClosed reports whether a voting's deadline has passed. From then on
// its results are public and the stats panel needs no PIN.
func votingClosed(v store.Voting) bool {
	return v.Deadline != nil && v.Deadline.Before(time.Now())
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

// handleStatsVoteDeleteAsk renders the "remove this vote?" page for one of the
// voting's submissions. Like the voting delete it needs the panel cookie (the
// panel is public once the deadline passed, removing a vote never is), and an
// id that does not belong to this voting answers 404.
func (s *Server) handleStatsVoteDeleteAsk(w http.ResponseWriter, r *http.Request) {
	v, ok := s.statsAuth(w, r)
	if !ok {
		return
	}
	target, ok := s.voteDeleteTarget(w, r, v)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	voteDeleteTemplate.Execute(w, target)
}

// handleStatsVoteDelete removes the confirmed submission and returns to the
// panel with a note. The submission id comes from the same form the ask page
// posted, and the store scopes the delete to this voting, so a foreign id is
// a 404 rather than someone else's votes. A vote that left its account with no
// votes anywhere took that account with it (the store's rule), which the note
// says: the account's username is read off the submission before the delete,
// and the store is asked afterwards whether the account is really gone.
func (s *Server) handleStatsVoteDelete(w http.ResponseWriter, r *http.Request) {
	v, ok := s.statsAuth(w, r)
	if !ok {
		return
	}
	target, ok := s.voteDeleteTarget(w, r, v)
	if !ok {
		return
	}
	deleted, err := s.store.DeleteSubmission(r.Context(), v.Code, target.SubmissionID)
	if err != nil {
		http.Error(w, "failed to delete submission", http.StatusInternalServerError)
		return
	}
	if !deleted {
		http.NotFound(w, r)
		return
	}
	note := "?note=" + noteVoteDeleted
	if target.User != "" && s.accountGone(r.Context(), target.User) {
		note = "?note=" + noteVoteDeletedWithAccount + "&konto=" + url.QueryEscape(target.User)
	}
	http.Redirect(w, r, "/stats/"+v.Code+note, http.StatusSeeOther)
}

// accountGone reports whether a username no longer exists, i.e. the removal
// just deleted that account because it had no submission left.
func (s *Server) accountGone(ctx context.Context, username string) bool {
	_, err := s.store.GetUserAuth(ctx, username)
	return errors.Is(err, store.ErrNotFound)
}

// voteDeleteTarget resolves the submission a vote-delete form carries, or
// writes the 404/500 answer itself.
func (s *Server) voteDeleteTarget(w http.ResponseWriter, r *http.Request, v store.Voting) (voteDeleteTarget, bool) {
	id, ok := submissionIDForm(w, r)
	if !ok {
		return voteDeleteTarget{}, false
	}
	subs, err := s.store.ListSubmissions(r.Context(), v.VotingKey)
	if err != nil {
		http.Error(w, "failed to list submissions", http.StatusInternalServerError)
		return voteDeleteTarget{}, false
	}
	for _, sub := range subs {
		if sub.ID == id {
			return newVoteDeleteTarget(v, sub), true
		}
	}
	// An id of another voting (or of no submission at all): the panel never
	// confirms a removal it cannot perform.
	http.NotFound(w, r)
	return voteDeleteTarget{}, false
}

// submissionIDForm parses the submission_id field of a vote-delete form; a
// missing or malformed value is a 404 (nothing to act on).
func submissionIDForm(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PostFormValue("submission_id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return 0, false
	}
	return id, true
}

// newVoteDeleteTarget summarizes one submission for the confirmation page.
func newVoteDeleteTarget(v store.Voting, sub store.Submission) voteDeleteTarget {
	target := voteDeleteTarget{
		Title:        v.Title,
		Code:         v.Code,
		SubmissionID: sub.ID,
		Voter:        sub.Voter,
		User:         sub.UserID,
		CreatedAt:    sub.CreatedAt.Format(time.RFC3339),
		Songs:        len(sub.Votes),
	}
	for _, vote := range sub.Votes {
		if vote.Position == nil {
			target.Unranked++
			continue
		}
		target.Ranked++
		target.Points += vote.Points
	}
	return target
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
	author := s.isVotingAuthor(r, v)
	data := panelData{
		Title:      v.Title,
		Code:       v.Code,
		VotingLink: s.publicBaseURL(r) + "/v/" + v.Code,
		Deadline:   s.formatDeadline(v.Deadline),
		DistHeader: store.DistPoints,
		CanManage:  author || s.statsCookieValid(r, v),
		// The panel opened on the creator's session, not on the PIN.
		AuthorSession: author && !s.statsCookieValid(r, v),
	}

	// Both editors start from the voting's current dates.
	data.StartsAt = s.formatDeadline(&v.StartsAt)
	data.NotStarted = !v.Started(time.Now())
	// Both editors start from the voting's dates in the server's zone, the
	// same clock the panel header shows: a value written by pgx comes back
	// in UTC, and prefilling it raw would show the organizer a different
	// time than the one they saved.
	startsAt := v.StartsAt.In(s.loc)
	data.StartForm = deadlineFieldsFor(
		startsAt.Format(deadlineDateLayout),
		startsAt.Format(deadlineClockLayout))

	// The deadline editor starts from the voting's current deadline (or
	// empty fields when it has none).
	data.HasDeadline = v.Deadline != nil
	data.DeadlineForm = deadlineFieldsFor("", "")
	if v.Deadline != nil {
		deadline := v.Deadline.In(s.loc)
		data.DeadlineForm = deadlineFieldsFor(
			deadline.Format(deadlineDateLayout),
			deadline.Format(deadlineClockLayout))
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
	data.Closed = votingClosed(v)

	if len(stats) > 0 {
		maxPoints := 0
		for _, st := range stats {
			if st.TotalPoints > maxPoints {
				maxPoints = st.TotalPoints
			}
		}
		var colMax [11]int
		for _, st := range stats {
			for i, c := range st.Distribution {
				if c > colMax[i] {
					colMax[i] = c
				}
			}
		}
		for i, st := range stats {
			label := voting.FormatSongLabel(st.Country, nullYear(st.Year), st.Artist, st.Title, st.VideoID)
			pct := 0
			if maxPoints > 0 {
				pct = st.TotalPoints * 100 / maxPoints
			}
			data.Stats = append(data.Stats, panelStatsRow{
				Place:         i + 1,
				VideoID:       st.VideoID,
				Label:         label,
				TotalPoints:   st.TotalPoints,
				Pct:           pct,
				Meta:          statsMeta(st, votes),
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
				cells[j] = panelDistCell{Count: c}
				if c > 0 && colMax[j] > 0 {
					// Column-relative intensity in 5 steps: hottest = most
					// votes for that point value across all songs.
					level := c * 5 / colMax[j]
					if level < 1 {
						level = 1
					}
					cells[j].Level = level
				}
			}
			data.DistRows = append(data.DistRows, panelDistRow{VideoID: st.VideoID, Label: label, Top3: i < 3, Cells: cells})
		}
	}

	// Submissions list (oldest first, like the API) with user links.
	subs, err := s.store.ListSubmissions(r.Context(), v.VotingKey)
	if err != nil {
		return panelData{}, errors.New("failed to list submissions")
	}
	catalog, err := s.store.ListSongs(r.Context(), v.Code)
	if err != nil {
		return panelData{}, errors.New("failed to load the song catalog")
	}
	songs, rounds := roundStandings(catalog, subs)
	if len(rounds) > 0 {
		data.Rounds = buildRoundsChart(songs, rounds)
	}
	total := len(subs)
	data.Submissions = []panelSubmission{}
	for i, sub := range subs {
		entry := panelSubmission{
			ID:        sub.ID,
			Number:    i + 1,
			Total:     total,
			CreatedAt: sub.CreatedAt.Format(time.RFC3339),
			Voter:     sub.Voter,
			User:      sub.UserID,
			Ranked:    make([]panelRankedRow, 0, len(sub.Votes)),
		}
		for _, v := range sub.Votes {
			if v.Position == nil {
				continue
			}
			entry.Ranked = append(entry.Ranked, panelRankedRow{
				Points: v.Points,
				Label:  voteLabel(v),
			})
		}
		data.Submissions = append(data.Submissions, entry)
	}
	if len(data.Submissions) == 0 {
		data.Submissions = nil
	}
	return data, nil
}

// statsMeta renders the compact per-song line under the ranking bar:
// average points among ranked voters, first places, ranked/total ratio and
// the best position reached.
func statsMeta(st store.SongStats, votes int) string {
	parts := []string{}
	if st.AvgPointsRanked > 0 {
		parts = append(parts, "śr. "+formatFloat(st.AvgPointsRanked)+" pkt")
	}
	if st.FirstPlaces > 0 {
		parts = append(parts, fmt.Sprintf("%d× 1. miejsce", st.FirstPlaces))
	}
	parts = append(parts, fmt.Sprintf("w rankingu %d/%d", st.TimesRanked, votes))
	if st.BestPosition.Valid {
		parts = append(parts, fmt.Sprintf("najlepsza poz. %d", int(st.BestPosition.Int64)))
	}
	return strings.Join(parts, " · ")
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

// formatDeadline renders a voting deadline for the pages. The stored instant is
// always converted to the server's own zone (s.loc): the database hands back
// whatever offset it was written with — UTC under pgx — and the organizer must
// read the time they typed, not that offset.
func (s *Server) formatDeadline(deadline *time.Time) string {
	if deadline == nil {
		return "—"
	}
	return deadline.In(s.loc).Format("2006-01-02 15:04")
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
// the voting's videos, the API base and the code as query parameters. A voting
// that has not started yet answers the countdown page instead (see
// countdown.go): whoever holds the unguessable link learns when the voting
// opens, and nothing else about it.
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
	if !v.Started(time.Now()) {
		s.writeVotingCountdown(w, v)
		return
	}
	base := s.publicBaseURL(r)
	http.Redirect(w, r, base+"/?v="+v.VideoIDs+"&api="+base+"&c="+v.Code, http.StatusSeeOther)
}
