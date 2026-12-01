package api

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"easy-voting/backend/internal/store"
)

// ESC search tuning: the wizard picker asks for 20 hits, the endpoint never
// returns more than 50 whatever the caller asks for.
const (
	escSearchDefaultLimit = 20
	escSearchMaxLimit     = 50
)

// Years the dataset can carry an edition for. A 4-digit token inside this
// range filters the search by edition; anything else is a text token.
const (
	escMinYear = 1956
	escMaxYear = 2030
)

// The points chart draws each finalist against its country's average final
// points over a window of editions before the browsed one: 15 by default,
// and the page's select offers every width from escAvgWindowMin to
// escAvgWindowMax.
const (
	escAvgWindowDefault = 15
	escAvgWindowMin     = 2
	escAvgWindowMax     = 20
)

// escYearToken matches a 4-digit query token (already whitespace-split).
var escYearToken = regexp.MustCompile(`^\d{4}$`)

// escVotesCountry matches the country parameter of GET /api/esc/votes: the
// dataset's lowercase two-letter codes ('pl', 'gb', 'wld').
var escVotesCountry = regexp.MustCompile(`^[a-z]{2}$`)

// --- search endpoint ---------------------------------------------------------

// escSearchEntry is one hit of GET /api/esc/search. Nullable result fields
// stay pointers so absent values encode as null (1956 has no final place, the
// 2020 edition has no results at all, tele/jury splits exist only for 2016+).
type escSearchEntry struct {
	Year            int    `json:"year"`
	CountryCode     string `json:"country_code"`
	Country         string `json:"country"`
	CountryEN       string `json:"country_en"`
	Performer       string `json:"performer"`
	Song            string `json:"song"`
	PlaceFinal      *int   `json:"place_final"`
	PlaceContest    *int   `json:"place_contest"`
	PointsFinal     *int   `json:"points_final"`
	PointsTeleFinal *int   `json:"points_tele_final"`
	PointsJuryFinal *int   `json:"points_jury_final"`
	SFNum           *int   `json:"sf_num"`
	PlaceSF         *int   `json:"place_sf"`
	PointsSF        *int   `json:"points_sf"`
	YouTubeURL      string `json:"youtube_url"`
	HasYouTube      bool   `json:"has_youtube"`
}

// handleESCSearch serves the wizard picker's JSON search: every whitespace
// token must match the country name, performer or song of an entry, and a
// 4-digit token inside the contest's range restricts the search to that
// edition.
func (s *Server) handleESCSearch(w http.ResponseWriter, r *http.Request) {
	if s.esc == nil {
		writeError(w, http.StatusServiceUnavailable, "esc data unavailable")
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		writeError(w, http.StatusBadRequest, "missing query")
		return
	}
	year, tokens := parseESCSearchQuery(query)
	limit := parseESCSearchLimit(r.URL.Query().Get("limit"))

	entries, err := s.esc.ESCSearch(r.Context(), year, tokens, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to search esc data")
		return
	}
	out := make([]escSearchEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, escSearchEntry{
			Year:            e.Year,
			CountryCode:     e.CountryCode,
			Country:         escCountryName(e),
			CountryEN:       e.NameEN,
			Performer:       e.Performer,
			Song:            e.Song,
			PlaceFinal:      e.PlaceFinal,
			PlaceContest:    e.PlaceContest,
			PointsFinal:     e.PointsFinal,
			PointsTeleFinal: e.PointsTeleFinal,
			PointsJuryFinal: e.PointsJuryFinal,
			SFNum:           e.SFNum,
			PlaceSF:         e.PlaceSF,
			PointsSF:        e.PointsSF,
			YouTubeURL:      e.YouTubeURL,
			HasYouTube:      e.HasYouTube,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// parseESCSearchQuery splits a query into the edition filter (the first
// 4-digit token in the contest's range; every year-like token is consumed)
// and the folded text tokens the store compares against the *_norm columns.
func parseESCSearchQuery(query string) (*int, []string) {
	var year *int
	tokens := make([]string, 0, 4)
	for _, field := range strings.Fields(query) {
		if escYearToken.MatchString(field) {
			if y, err := strconv.Atoi(field); err == nil && y >= escMinYear && y <= escMaxYear {
				if year == nil {
					year = &y
				}
				continue
			}
		}
		if folded := store.FoldSearchToken(field); folded != "" {
			tokens = append(tokens, folded)
		}
	}
	return year, tokens
}

// parseESCSearchLimit reads the limit parameter: 20 when absent or not a
// number, clamped to 1..50 otherwise.
func parseESCSearchLimit(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return escSearchDefaultLimit
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return escSearchDefaultLimit
	}
	if n < 1 {
		n = 1
	}
	if n > escSearchMaxLimit {
		n = escSearchMaxLimit
	}
	return n
}

// parseESCAvgWindow reads the points chart's window from the page's ?avg=
// parameter, defaulting to escAvgWindowDefault and clamping to
// [escAvgWindowMin, escAvgWindowMax].
func parseESCAvgWindow(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return escAvgWindowDefault
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return escAvgWindowDefault
	}
	if n < escAvgWindowMin {
		n = escAvgWindowMin
	}
	if n > escAvgWindowMax {
		n = escAvgWindowMax
	}
	return n
}

// escAvgWindowChoices lists the windows the chart control offers: every whole
// number of editions from escAvgWindowMin to escAvgWindowMax.
func escAvgWindowChoices() []int {
	choices := make([]int, 0, escAvgWindowMax-escAvgWindowMin+1)
	for n := escAvgWindowMin; n <= escAvgWindowMax; n++ {
		choices = append(choices, n)
	}
	return choices
}

// escCountryName renders an entry's country in Polish, falling back to the
// English name and finally the dataset code.
func escCountryName(e store.ESCEntry) string {
	if e.NamePL != "" {
		return e.NamePL
	}
	if e.NameEN != "" {
		return e.NameEN
	}
	return strings.ToUpper(e.CountryCode)
}

// --- votes endpoint ----------------------------------------------------------

// escVoteEntry is one voter of GET /api/esc/votes. Tele/Jury stay pointers so
// an unpublished half of the vote encodes as null.
type escVoteEntry struct {
	From   string `json:"from"`
	Name   string `json:"name"`
	Points int    `json:"points"`
	Tele   *int   `json:"tele"`
	Jury   *int   `json:"jury"`
}

// escVotesResponse is one country's votes in one edition, grouped by round
// ('final', 'semi-final', 'semi-final-1', 'semi-final-2'). The pie on the year
// page picks one round out of it.
type escVotesResponse struct {
	Year      int                       `json:"year"`
	Country   string                    `json:"country"`
	CountryPL string                    `json:"country_pl,omitempty"`
	Rounds    map[string][]escVoteEntry `json:"rounds"`
}

// handleESCVotes serves the year page's vote pie: every vote the given country
// received in the given edition, grouped by round.
func (s *Server) handleESCVotes(w http.ResponseWriter, r *http.Request) {
	if s.esc == nil {
		writeError(w, http.StatusServiceUnavailable, "esc data unavailable")
		return
	}
	query := r.URL.Query()
	rawYear := strings.TrimSpace(query.Get("year"))
	if rawYear == "" {
		writeError(w, http.StatusBadRequest, "missing year")
		return
	}
	year, err := strconv.Atoi(rawYear)
	if !escYearToken.MatchString(rawYear) || err != nil || year < escMinYear || year > escMaxYear {
		writeError(w, http.StatusBadRequest, "invalid year")
		return
	}
	country := strings.TrimSpace(query.Get("country"))
	if country == "" {
		writeError(w, http.StatusBadRequest, "missing country")
		return
	}
	if !escVotesCountry.MatchString(country) {
		writeError(w, http.StatusBadRequest, "invalid country")
		return
	}

	votes, err := s.esc.ESCCountryVotes(r.Context(), year, country)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load esc votes")
		return
	}
	out := escVotesResponse{Year: year, Country: country, Rounds: map[string][]escVoteEntry{}}
	for _, v := range votes {
		out.Rounds[v.Round] = append(out.Rounds[v.Round], escVoteEntry{
			From:   v.FromCode,
			Name:   v.FromNamePl,
			Points: v.Points,
			Tele:   escPointsOrNil(v.TelePoints),
			Jury:   escPointsOrNil(v.JuryPoints),
		})
	}
	// The Polish name of the voted-for country is a nicety: the country list
	// is one small query and a failure only drops the label.
	if countries, err := s.esc.ESCCountries(r.Context()); err == nil {
		for _, c := range countries {
			if c.Code == country {
				out.CountryPL = c.NamePL
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// escPointsOrNil maps the store's -1 ("not published") to a JSON null.
func escPointsOrNil(v int) *int {
	if v < 0 {
		return nil
	}
	return &v
}

// escPickLabel renders one option of the vote-split select: the Polish country
// name, then " — " and the performer and song when the dataset has them.
func escPickLabel(e store.ESCEntry) string {
	label := escCountryName(e)
	detail := e.Performer
	switch {
	case detail != "" && e.Song != "":
		detail += " – " + e.Song
	case detail == "":
		detail = e.Song
	}
	if detail != "" {
		label += " — " + detail
	}
	return label
}

// --- shared page pieces ------------------------------------------------------

// escNoticeTemplate is the page shown when the deployment has no imported
// Eurovision data (no ESC store configured).
var escNoticeTemplate = template.Must(template.New("escNotice").Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Eurowizja — Easy Voting</title>
<style>` + panelStyle + `</style>
</head>
<body>
<h1>Eurowizja</h1>
<p class="count">Dane Eurowizji niedostępne.</p>
<p class="hint">Ta instalacja nie ma wgranej bazy utworów Eurowizji — administracja może ją dodać narzędziem <code>escimport</code>.</p>
<p><a href="/create">Utwórz głosowanie</a></p>
</body>
</html>
`))

// escIndexRow is one edition row of the /esc index.
type escIndexRow struct {
	Year  int
	Host  string // "Liverpool, Wielka Brytania"; "" when unknown
	Songs string
}

type escIndexData struct {
	Years []escIndexRow
}

// escIndexTemplate lists every edition, newest first.
var escIndexTemplate = template.Must(template.New("escIndex").Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Eurowizja — Easy Voting</title>
<style>` + panelStyle + `
  ul.editions { list-style: none; padding: 0; margin: 0; }
  ul.editions li { padding: .3rem 0; border-bottom: 1px solid #26263a; }
  ul.editions li:last-child { border-bottom: none; }
  .year { font-weight: 600; color: #ffd76e; }
</style>
</head>
<body>
<header class="esc-site-header">
  <a class="esc-home" href="/">← Easy Voting</a>
</header>
<h1>Eurowizja</h1>
<p class="count">Wszystkie edycje Konkursu Piosenki Eurowizji w bazie. Wybierz rok, żeby zobaczyć wyniki.</p>
<section>
  <ul class="editions">
    {{range .Years}}
    <li><a class="year" href="/esc/{{.Year}}">{{.Year}}</a> — {{if .Host}}{{.Host}}{{else}}—{{end}} <span class="hint">({{.Songs}})</span></li>
    {{end}}
  </ul>
</section>
<p><a href="/create">Utwórz głosowanie</a></p>
</body>
</html>
`))

// escYearEntry is one row of an edition's tables.
type escYearEntry struct {
	Place      string
	Country    string
	Performer  string
	Song       string
	Points     string
	Tele       string
	Jury       string
	SFPoints   string
	YouTubeURL string
	HasYouTube bool
	IsWinner   bool // final table only: shared first places (1969) all win
}

// escYearSection is one "Półfinał" block (the dataset splits them by sf_num).
type escYearSection struct {
	Title string
	Rows  []escYearEntry
}

type escYearData struct {
	Year       int
	Host       string
	PrevYear   int // 0 = no earlier edition (1956)
	NextYear   int // 0 = no later edition
	Final      []escYearEntry
	Semis      []escYearSection
	Songs      []escYearEntry
	ChartsJSON template.JS // chart datasets; empty when the edition has no final
	ChartH     int         // pixel height of one chart
	AvgWindow  int         // editions the chart's average baseline covers
	AvgWindows []int       // selectable baseline widths, narrowest first
	HasSplit   bool        // the edition publishes televote/jury points
	HasRunning bool        // at least one finalist has a final running order slot
}

// escYearTemplate renders one edition: the final result table, the semi-final
// tables and — for editions without any result (1956, the cancelled 2020) —
// the plain line-up.
var escYearTemplate = template.Must(template.New("escYear").Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Eurowizja {{.Year}} — Easy Voting</title>
<style>` + panelStyle + `
  /* Wide result tables scroll rather than break the page... */
  .tablewrap { overflow-x: auto; }
  /* ...and on phones they are replaced by compact result cards. */
  .esc-cards { display: none; list-style: none; margin: .5rem 0 1rem; padding: 0; gap: .45rem; }
  .ecard { display: grid; grid-template-columns: 2.2ch 1fr auto; align-items: baseline;
           gap: .05rem .55rem; background: #232335; border: 1px solid #2c2c44;
           border-radius: .4rem; padding: .5rem .7rem; }
  .ecard.top { background: #2b2b45; border-color: #4c4c7a; }
  .ecard-place { font-weight: 700; color: #ffd76e; text-align: right; }
  .ecard-country { font-weight: 700; }
  .ecard-yt { white-space: nowrap; }
  .ecard-song { grid-column: 2 / -1; color: #c9c9e0; }
  .ecard-pts { grid-column: 2 / -1; color: #a6a6c3; font-size: .9em; }
  @media (max-width: 39.9rem) {
    .esc-tablewrap { display: none; }
    .esc-cards { display: grid; }
  }
  /* Edition pager: previous / all editions / next, always three slots. */
  .esc-nav { display: grid; grid-template-columns: 1fr auto 1fr; gap: .5rem; margin: .6rem 0 .2rem; }
  .esc-nav a { background: #37375a; color: #e8e8ef; border: 1px solid #4c4c7a;
               border-radius: .3rem; padding: .35rem .9rem; font: inherit;
               text-align: center; text-decoration: none; }
  .esc-nav a:hover { background: #4c4c7a; }
  /* Baseline control of the points chart: how many editions the country
     average covers. */
  .esc-avg-window { margin: .4rem 0 .8rem; }
  .esc-avg-window label { display: inline; font-weight: 400; }
  .esc-avg-window select { background: #14141c; color: #e8e8ef; border: 1px solid #2c2c44;
                           border-radius: .3rem; padding: .2rem .35rem; font: inherit; }
  /* Vote-split controls: the country, round and vote group of the pie. */
  .esc-votes-controls { display: flex; flex-wrap: wrap; gap: .8rem; margin: .4rem 0 .8rem; }
  .esc-votes-controls label { display: inline; font-weight: 400; }
  .esc-votes-controls select { background: #14141c; color: #e8e8ef; border: 1px solid #2c2c44;
                               border-radius: .3rem; padding: .2rem .35rem; font: inherit; }
  @media (max-width: 39.9rem) {
    .esc-votes-controls { flex-direction: column; gap: .5rem; }
    .esc-votes-controls select { width: 100%; }
  }
</style>
</head>
<body>
<header class="esc-site-header">
  <a class="esc-home" href="/">← Easy Voting</a>
</header>
<h1>Eurowizja {{.Year}}</h1>
<p class="count">{{if .Host}}Gospodarz: {{.Host}}{{else}}Gospodarz nieznany{{end}}</p>
<nav class="esc-nav" aria-label="Edycje">
  {{if .PrevYear}}<a href="/esc/{{.PrevYear}}">← {{.PrevYear}}</a>{{else}}<span hidden></span>{{end}}
  <a href="/esc">Wszystkie edycje</a>
  {{if .NextYear}}<a href="/esc/{{.NextYear}}">{{.NextYear}} →</a>{{else}}<span hidden></span>{{end}}
</nav>

{{if .Final}}
<section>
  <h3>Finał</h3>
  <div class="esc-tablewrap tablewrap">
  <table>
    <thead>
      <tr><th class="num">Miejsce</th><th>Kraj</th><th>Wykonawca</th><th>Utwór</th>
        <th class="num">Punkty (razem)</th><th class="num">Teległosy</th><th class="num">Głosy jury</th>
        <th>Link</th></tr>
    </thead>
    <tbody>
      {{range .Final}}
      <tr{{if .IsWinner}} class="top3"{{end}}>
        <td class="num">{{.Place}}</td>
        <td>{{.Country}}</td>
        <td>{{.Performer}}</td>
        <td>{{.Song}}</td>
        <td class="num pts">{{.Points}}</td>
        <td class="num">{{.Tele}}</td>
        <td class="num">{{.Jury}}</td>
        <td class="nowrap">{{if .HasYouTube}}<a href="{{.YouTubeURL}}">YouTube</a>{{else}}—{{end}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>
  </div>
  <ol class="esc-cards">
    {{range .Final}}
    <li class="ecard{{if .IsWinner}} top{{end}}">
      <span class="ecard-place">{{.Place}}</span>
      <span class="ecard-country">{{.Country}}</span>{{if .HasYouTube}}<a class="ecard-yt" href="{{.YouTubeURL}}">YouTube</a>{{end}}
      <span class="ecard-song">{{.Performer}} – {{.Song}}</span>
      {{if ne .Points "—"}}<span class="ecard-pts"><span class="pts">{{.Points}} pkt</span>{{if ne .Tele "—"}} · tele {{.Tele}}{{end}}{{if ne .Jury "—"}} · jury {{.Jury}}{{end}}</span>{{end}}
    </li>
    {{end}}
  </ol>
</section>
{{end}}

{{if .ChartsJSON}}
<section>
  <h3>Wykresy</h3>
  <p class="hint">Punkty finalistów {{if .HasSplit}}— teległosy i jury jako składowe wyniku — {{end}}na tle średniej z ich ostatnich {{.AvgWindow}} lat{{if .HasSplit}}. Osobno różnica teległosów i głosów jury, punkty wg kolejności występów oraz zestawienie głosów jury z teległosami{{else if .HasRunning}}. Osobno punkty wg kolejności występów{{end}}. Wykresy wymagają JavaScriptu.</p>
  <p class="esc-avg-window"><label for="esc-chart-avg">Średnia z ostatnich</label>
    <select id="esc-chart-avg">{{range .AvgWindows}}<option value="{{.}}"{{if eq . $.AvgWindow}} selected{{end}}>{{.}}</option>{{end}}</select> lat</p>
  <div class="esc-chart" style="height: {{.ChartH}}px"><canvas id="esc-chart-points" role="img" aria-label="Punkty finalistów {{if .HasSplit}}(teległosy i jury) {{end}}na tle średniej z ostatnich {{.AvgWindow}} lat"></canvas></div>
  {{if .HasSplit}}
  <div class="esc-chart" style="height: {{.ChartH}}px"><canvas id="esc-chart-diff" role="img" aria-label="Różnica teległosów i głosów jury finalistów"></canvas></div>
  {{end}}
  {{if .HasRunning}}
  <div class="esc-chart" style="height: 320px"><canvas id="esc-chart-running" role="img" aria-label="Punkty finalistów wg kolejności występów"></canvas></div>
  {{end}}
  {{if .HasSplit}}
  <div class="esc-chart" style="height: 420px"><canvas id="esc-chart-scatter" role="img" aria-label="Głosy jury a teległosy finalistów"></canvas></div>
  {{end}}
</section>
<section>
  <h3>Rozkład głosów</h3>
  <p class="hint">Wybierz kraj, rundę i rodzaj głosów, aby zobaczyć, kto ile punktów przyznał. Wymaga JavaScriptu.</p>
  <div class="esc-votes-controls">
    <label>Kraj <select id="esc-votes-country"></select></label>
    <label>Runda <select id="esc-votes-round"></select></label>
    <label>Głosy <select id="esc-votes-group"><option value="total">Razem</option><option value="tele">Teległosy</option><option value="jury">Głosy jury</option></select></label>
  </div>
  <div class="esc-chart" style="height: 460px"><canvas id="esc-chart-votes" role="img" aria-label="Punkty przyznane przez poszczególne kraje"></canvas></div>
  <p class="hint" id="esc-votes-empty" hidden>Brak głosów na ten kraj w tej rundzie.</p>
</section>
<script src="/js/vendor/chart.umd.js"></script>
<script>
(function () {
  var data = {{.ChartsJSON}};
  // The baseline control reloads the page with another ?avg= window; it works
  // without Chart.js, so it is wired before the vendor check.
  var avg = document.getElementById("esc-chart-avg");
  if (avg) {
    avg.addEventListener("change", function () {
      var url = new URL(window.location.href);
      url.searchParams.set("avg", avg.value);
      window.location.assign(url.toString());
    });
  }
  if (typeof Chart === "undefined") return;
  var GRID = "#2c2c44", TICKS = "#a6a6c3", LEGEND = "#c3c3dd";
  var GOLD = "#ffd76e", BAR = "rgba(90,90,140,.85)";
  var TELE = "rgba(34,211,238,.8)", JURY = "rgba(167,139,250,.8)";
  var opts = {
    indexAxis: "y",
    responsive: true,
    maintainAspectRatio: false,
    scales: {
      x: { grid: { color: GRID }, ticks: { color: TICKS } },
      y: { grid: { display: false }, ticks: { color: LEGEND, autoSkip: false } }
    },
    plugins: { legend: { labels: { color: LEGEND } } }
  };
  // totalLabels draws each finalist's total points just past the end of
  // its bar — the stacked tele/jury halves already sum to it, the label
  // makes the sum explicit.
  var escTotalLabels = {
    id: "escTotalLabels",
    afterDatasetsDraw: function (chart) {
      var ctx = chart.ctx, ends = [];
      // Rightmost bar end per row: the top half of the stack ends at the
      // total, a lone bar at its own value. The max across the bar metas
      // covers both without knowing which dataset is on top.
      for (var d = 0; d < chart.data.datasets.length; d++) {
        var meta = chart.getDatasetMeta(d);
        if (!meta || meta.type !== "bar") continue;
        for (var i = 0; i < meta.data.length; i++) {
          var el = meta.data[i];
          if (!el || el.skip || !isFinite(el.x)) continue;
          if (!ends[i] || el.x > ends[i].x) ends[i] = { x: el.x, y: el.y };
        }
      }
      for (var j = 0; j < ends.length; j++) {
        var end = ends[j], total = data.points[j];
        if (!end || total === null || total === undefined) continue;
        var text = String(total), x = end.x + 6;
        ctx.save();
        ctx.font = "600 11px system-ui, sans-serif";
        ctx.textBaseline = "middle";
        if (x + ctx.measureText(text).width > chart.chartArea.right + 30) {
          // Past the plot area: a dark label on the bright bar instead.
          ctx.fillStyle = "#14141c";
          x = end.x - ctx.measureText(text).width - 6;
        } else {
          ctx.fillStyle = "#e8e8ef";
        }
        ctx.fillText(text, x, end.y);
        ctx.restore();
      }
    }
  };
  // One chart for the finalist points. A split edition stacks its televote and
  // jury halves into the final total (their sum is data.points); an older one
  // draws the single total bar. The average baseline rides along as gold
  // diamonds and must stay out of the bar stack, so it gets its own "marker"
  // stack group while the bars share "bars": with a stacked scale, datasets
  // only add up inside the same group.
  var c1 = document.getElementById("esc-chart-points");
  if (c1) {
    var bars = [], pointsOpts = JSON.parse(JSON.stringify(opts));
    // Room to the right of the longest bar for its total label.
    pointsOpts.layout = { padding: { right: 40 } };
    if (data.tele) {
      bars = [
        { label: "Teległosy", data: data.tele, backgroundColor: TELE, borderRadius: 3, stack: "bars" },
        { label: "Głosy jury", data: data.jury, backgroundColor: JURY, borderRadius: 3, stack: "bars" }
      ];
      pointsOpts.scales.x.stacked = true;
      pointsOpts.scales.y.stacked = true;
    } else {
      bars = [{ label: "Punkty w finale", data: data.points,
                backgroundColor: BAR, borderRadius: 3 }];
    }
    bars.push({ type: "line", label: "Średnia z ostatnich {{.AvgWindow}} lat", data: data.averages,
      stack: "marker", showLine: false, pointStyle: "rectRot", pointRadius: 6,
      pointHoverRadius: 8, borderColor: "transparent", backgroundColor: GOLD });
    new Chart(c1, {
      type: "bar",
      data: { labels: data.labels, datasets: bars },
      options: pointsOpts,
      plugins: [escTotalLabels]
    });
  }
  // Televote minus jury, one diverging bar per finalist: cyan to the right
  // (the televote rated the entry higher), purple to the left (the jury did).
  var c3 = document.getElementById("esc-chart-diff");
  if (c3 && data.tele) {
    var diff = [];
    for (var i = 0; i < data.tele.length; i++) {
      var t = data.tele[i], j = data.jury[i];
      diff.push(t === null || j === null ? null : t - j);
    }
    new Chart(c3, {
      type: "bar",
      data: { labels: data.labels, datasets: [
        { label: "Teległosy − jury", data: diff, borderRadius: 3,
          backgroundColor: function (ctx) {
            return ctx.parsed.x >= 0 ? TELE : JURY;
          } }
      ]},
      options: opts
    });
  }
  // Points against the slot the finalist performed in: the top three stand
  // out in gold, the rest stay neutral.
  var c4 = document.getElementById("esc-chart-running");
  if (c4 && data.running) {
    var runs = [];
    for (var k = 0; k < data.running.length; k++) {
      if (data.running[k] === null) continue;
      runs.push({ slot: data.running[k], points: data.points[k],
                  place: data.places[k], label: data.labels[k] });
    }
    runs.sort(function (a, b) { return a.slot - b.slot; });
    new Chart(c4, {
      type: "bar",
      data: {
        labels: runs.map(function (r) { return r.slot + "."; }),
        datasets: [
          { label: "Punkty wg kolejności występów",
            data: runs.map(function (r) { return r.points; }),
            borderRadius: 3,
            backgroundColor: function (ctx) {
              return runs[ctx.dataIndex].place <= 3 ? GOLD : BAR;
            } }
        ]
      },
      options: {
        responsive: true,
        maintainAspectRatio: false,
        scales: {
          x: { grid: { display: false }, ticks: { color: TICKS },
               title: { display: true, text: "Kolejność występów w finale", color: TICKS } },
          y: { grid: { color: GRID }, ticks: { color: TICKS },
               title: { display: true, text: "Punkty", color: TICKS } }
        },
        plugins: {
          legend: { labels: { color: LEGEND } },
          tooltip: { callbacks: { label: function (ctx) {
            return runs[ctx.dataIndex].label + " — " + ctx.parsed.y + " pkt";
          } } }
        }
      }
    });
  }
  // Jury points against televote points, one dot per finalist, with y = x as
  // the line where both halves of the result weigh the same.
  var c5 = document.getElementById("esc-chart-scatter");
  if (c5 && data.tele) {
    var dots = [], names = [], max = 0;
    for (var m = 0; m < data.tele.length; m++) {
      var tele = data.tele[m], jury = data.jury[m];
      if (tele === null || jury === null) continue;
      dots.push({ x: jury, y: tele });
      names.push(data.labels[m]);
      if (jury > max) max = jury;
      if (tele > max) max = tele;
    }
    if (dots.length) {
      new Chart(c5, {
        type: "scatter",
        data: { datasets: [
          { label: "Finaliści", data: dots, backgroundColor: GOLD,
            pointRadius: 5, pointHoverRadius: 7 },
          { type: "line", label: "y = x", data: [{ x: 0, y: 0 }, { x: max, y: max + 10 }],
            borderColor: "#4c4c6a", borderDash: [6, 6], pointRadius: 0, fill: false }
        ]},
        options: {
          responsive: true,
          maintainAspectRatio: false,
          scales: {
            x: { grid: { color: GRID }, ticks: { color: TICKS },
                 title: { display: true, text: "Głosy jury", color: TICKS } },
            y: { grid: { color: GRID }, ticks: { color: TICKS },
                 title: { display: true, text: "Teległosy", color: TICKS } }
          },
          plugins: {
            legend: { labels: { color: LEGEND } },
            tooltip: { callbacks: { label: function (ctx) {
              if (ctx.datasetIndex !== 0) return "y = x";
              return names[ctx.dataIndex] + " — jury " + ctx.parsed.x + ", tele " + ctx.parsed.y;
            } } }
          }
        }
      });
    }
  }
  // "Rozkład głosów": who gave the picked country its points. The country list
  // and the edition year ride along in the chart data; every country's votes
  // are fetched once and cached, and a round without votes shows the empty
  // hint instead of a pie.
  var pickSel = document.getElementById("esc-votes-country");
  var roundSel = document.getElementById("esc-votes-round");
  var groupSel = document.getElementById("esc-votes-group");
  var votesCanvas = document.getElementById("esc-chart-votes");
  var votesEmpty = document.getElementById("esc-votes-empty");
  if (pickSel && roundSel && groupSel && votesCanvas && data.picks && data.picks.length) {
    var PIE = ["#7fb3ff", "#ffd76e", "#8ee6b0", "#ff9aa2", "#c6a3ff", "#7fe3e0",
               "#ffb87f", "#9fb3ff", "#e0a3d6", "#b8e07f", "#ffd7a8", "#a3c4e6",
               "#d0d0e6"];
    var ROUND_ORDER = ["final", "semi-final-1", "semi-final-2", "semi-final"];
    var ROUND_LABELS = { "final": "Finał", "semi-final": "Półfinał",
                         "semi-final-1": "Półfinał 1", "semi-final-2": "Półfinał 2" };
    var MAX_SLICES = 12;
    var votesBox = votesCanvas.parentNode;
    var cache = {}, votesChart = null, payload = { rounds: {} };

    var roundVotes = function () {
      return (payload.rounds && payload.rounds[roundSel.value]) || [];
    };
    var showEmpty = function () {
      if (votesChart) { votesChart.destroy(); votesChart = null; }
      if (votesBox) votesBox.hidden = true;
      if (votesEmpty) votesEmpty.hidden = false;
    };
    var syncGroups = function () {
      var votes = roundVotes(), tele = false, jury = false;
      for (var i = 0; i < votes.length; i++) {
        if (votes[i].tele !== null) tele = true;
        if (votes[i].jury !== null) jury = true;
      }
      var teleOpt = groupSel.querySelector("option[value=tele]");
      var juryOpt = groupSel.querySelector("option[value=jury]");
      if (teleOpt) teleOpt.disabled = !tele;
      if (juryOpt) juryOpt.disabled = !jury;
      if ((groupSel.value === "tele" && !tele) || (groupSel.value === "jury" && !jury)) {
        groupSel.value = "total";
      }
    };
    var draw = function () {
      var votes = roundVotes(), group = groupSel.value, slices = [];
      for (var i = 0; i < votes.length; i++) {
        var v = votes[i];
        var pts = group === "tele" ? v.tele : group === "jury" ? v.jury : v.points;
        if (pts === null || pts === undefined || pts <= 0) continue;
        slices.push({ name: v.name, points: pts });
      }
      slices.sort(function (a, b) { return b.points - a.points; });
      if (slices.length > MAX_SLICES) {
        var rest = 0, restCount = slices.length - MAX_SLICES;
        for (var r = MAX_SLICES; r < slices.length; r++) rest += slices[r].points;
        slices = slices.slice(0, MAX_SLICES);
        slices.push({ name: "Pozostałe (" + restCount + ")", points: rest });
      }
      if (!slices.length) { showEmpty(); return; }
      if (votesEmpty) votesEmpty.hidden = true;
      if (votesBox) votesBox.hidden = false;
      if (votesChart) { votesChart.destroy(); votesChart = null; }
      votesChart = new Chart(votesCanvas, {
        type: "pie",
        data: {
          labels: slices.map(function (s) { return s.name; }),
          datasets: [{
            data: slices.map(function (s) { return s.points; }),
            backgroundColor: slices.map(function (s, i) { return PIE[i % PIE.length]; }),
            borderColor: "#14141c",
            borderWidth: 2
          }]
        },
        options: {
          responsive: true,
          maintainAspectRatio: false,
          plugins: {
            legend: { position: window.innerWidth >= 640 ? "right" : "bottom",
                      labels: { color: LEGEND, boxWidth: 12, padding: 8 } },
            tooltip: { callbacks: { label: function (ctx) {
              return ctx.label + ": " + ctx.parsed + " pkt";
            } } }
          }
        }
      });
    };
    // The round select lists the rounds the country actually has votes in:
    // final first, then the semi-finals, then anything else the data carries.
    var render = function (json) {
      payload = json && json.rounds ? json : { rounds: {} };
      var rounds = payload.rounds, keys = [], others = [];
      for (var i = 0; i < ROUND_ORDER.length; i++) {
        if (rounds[ROUND_ORDER[i]]) keys.push(ROUND_ORDER[i]);
      }
      for (var k in rounds) {
        if (rounds.hasOwnProperty(k) && ROUND_ORDER.indexOf(k) < 0) others.push(k);
      }
      others.sort();
      keys = keys.concat(others);
      roundSel.innerHTML = "";
      for (var j = 0; j < keys.length; j++) {
        var option = document.createElement("option");
        option.value = keys[j];
        option.textContent = ROUND_LABELS[keys[j]] || keys[j];
        roundSel.appendChild(option);
      }
      roundSel.selectedIndex = 0; // 'final' whenever the country reached it
      syncGroups();
      draw();
    };
    var load = function (code) {
      if (cache.hasOwnProperty(code)) { render(cache[code]); return; }
      fetch("/api/esc/votes?year=" + encodeURIComponent(data.year) +
            "&country=" + encodeURIComponent(code))
        .then(function (res) {
          if (!res.ok) throw new Error("http " + res.status);
          return res.json();
        })
        .then(function (json) {
          cache[code] = json;
          if (pickSel.value === code) render(json);
        })
        .catch(function () {
          if (pickSel.value === code) render({ rounds: {} });
        });
    };

    for (var p = 0; p < data.picks.length; p++) {
      var pick = document.createElement("option");
      pick.value = data.picks[p].code;
      pick.textContent = data.picks[p].label;
      pickSel.appendChild(pick);
    }
    pickSel.selectedIndex = 0; // store order: the winner is picks[0]
    pickSel.addEventListener("change", function () { load(pickSel.value); });
    roundSel.addEventListener("change", function () { syncGroups(); draw(); });
    groupSel.addEventListener("change", draw);
    load(pickSel.value);
  }
})();
</script>
{{end}}

{{range .Semis}}
<section>
  <h3>{{.Title}}</h3>
  <div class="esc-tablewrap tablewrap">
  <table>
    <thead>
      <tr><th class="num">Miejsce</th><th>Kraj</th><th>Wykonawca</th><th>Utwór</th>
        <th class="num">Punkty</th><th>Link</th></tr>
    </thead>
    <tbody>
      {{range .Rows}}
      <tr>
        <td class="num">{{.Place}}</td>
        <td>{{.Country}}</td>
        <td>{{.Performer}}</td>
        <td>{{.Song}}</td>
        <td class="num pts">{{.SFPoints}}</td>
        <td class="nowrap">{{if .HasYouTube}}<a href="{{.YouTubeURL}}">YouTube</a>{{else}}—{{end}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>
  </div>
  <ol class="esc-cards">
    {{range .Rows}}
    <li class="ecard">
      <span class="ecard-place">{{.Place}}</span>
      <span class="ecard-country">{{.Country}}</span>{{if .HasYouTube}}<a class="ecard-yt" href="{{.YouTubeURL}}">YouTube</a>{{end}}
      <span class="ecard-song">{{.Performer}} – {{.Song}}</span>
      {{if ne .SFPoints "—"}}<span class="ecard-pts"><span class="pts">{{.SFPoints}} pkt</span></span>{{end}}
    </li>
    {{end}}
  </ol>
</section>
{{end}}

{{if .Songs}}
<section>
  <h3>Utwory</h3>
  <p class="hint">Ta edycja nie ma wyników w bazie — poniżej sama lista utworów.</p>
  <table>
    <thead>
      <tr><th>Kraj</th><th>Wykonawca</th><th>Utwór</th><th>Link</th></tr>
    </thead>
    <tbody>
      {{range .Songs}}
      <tr>
        <td>{{.Country}}</td>
        <td>{{.Performer}}</td>
        <td>{{.Song}}</td>
        <td class="nowrap">{{if .HasYouTube}}<a href="{{.YouTubeURL}}">YouTube</a>{{else}}—{{end}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>
</section>
{{end}}

<p><a href="/esc">← Wszystkie edycje</a> · <a href="/create">Utwórz głosowanie</a></p>
</body>
</html>
`))

// --- browse handlers ---------------------------------------------------------

// handleESCIndex lists every edition, newest first.
func (s *Server) handleESCIndex(w http.ResponseWriter, r *http.Request) {
	if s.esc == nil {
		renderESCPage(w, escNoticeTemplate, nil)
		return
	}
	years, err := s.esc.ESCContestYears(r.Context())
	if err != nil {
		http.Error(w, "failed to load esc editions", http.StatusInternalServerError)
		return
	}
	data := escIndexData{Years: make([]escIndexRow, 0, len(years))}
	hosts, _ := s.escHostNames(r) // a missing country list only drops the host names
	for _, y := range years {
		data.Years = append(data.Years, escIndexRow{
			Year:  y.Year,
			Host:  escHostLabel(y, hosts),
			Songs: escSongCountLabel(y.EntryCount),
		})
	}
	renderESCPage(w, escIndexTemplate, data)
}

// handleESCYear renders one edition: final table, semi-final tables and the
// plain line-up of editions without results. The chart baseline covers the
// ?avg= editions before it (15 by default).
func (s *Server) handleESCYear(w http.ResponseWriter, r *http.Request) {
	if s.esc == nil {
		renderESCPage(w, escNoticeTemplate, nil)
		return
	}
	year, err := strconv.Atoi(r.PathValue("year"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	entries, err := s.esc.ESCYear(r.Context(), year)
	if err != nil {
		http.Error(w, "failed to load esc edition", http.StatusInternalServerError)
		return
	}
	if len(entries) == 0 {
		http.NotFound(w, r)
		return
	}
	data := escYearData{
		Year:       year,
		AvgWindow:  parseESCAvgWindow(r.URL.Query().Get("avg")),
		AvgWindows: escAvgWindowChoices(),
	}
	if years, err := s.esc.ESCContestYears(r.Context()); err == nil {
		hosts, _ := s.escHostNames(r)
		// years come back newest first: the neighbours of the current
		// edition are the rows right before and after it.
		for i, y := range years {
			if y.Year != year {
				continue
			}
			data.Host = escHostLabel(y, hosts)
			if i > 0 {
				data.NextYear = years[i-1].Year
			}
			if i+1 < len(years) {
				data.PrevYear = years[i+1].Year
			}
			break
		}
	}
	data.Final, data.Semis, data.Songs = groupESCEntries(entries)
	if len(data.Final) > 0 {
		avgs, _ := s.esc.ESCCountryAverages(r.Context(), year, data.AvgWindow) // missing history = no markers, not a failure
		charts := escYearCharts(entries, avgs)
		data.ChartsJSON, data.ChartH = charts.JSON, charts.Height
		data.HasSplit, data.HasRunning = charts.Split, charts.Running
	}
	renderESCPage(w, escYearTemplate, data)
}

// escCharts is what escYearCharts hands the template: the datasets as JSON
// plus the page-level facts the template needs to place the canvases.
type escCharts struct {
	JSON    template.JS // empty when there is nothing to draw
	Height  int         // pixel height of one per-finalist chart
	Split   bool        // draw the televote/jury charts (split editions)
	Running bool        // draw the running-order chart
}

// escYearCharts marshals the chart datasets for one edition: the finalists'
// points and places, their countries' average final points over the window
// editions before the viewed one (handleESCYear passes that year and the
// reader's window to ESCCountryAverages, so the entries it plots are the ones
// the averages exclude) and — when the
// edition publishes them — the televote/jury split and the final running-order
// slot (null for entries the dataset has no slot for). The "picks" array
// carries the edition's countries for the vote-split select, in store order
// (final places first, so the winner is picks[0] for a normal year). Zero value
// when there is nothing to draw (no final place with points).
func escYearCharts(entries []store.ESCEntry, avgs []store.ESCCountryAverage) escCharts {
	byCountry := make(map[string]store.ESCCountryAverage, len(avgs))
	for _, a := range avgs {
		byCountry[a.CountryCode] = a
	}
	type chartPick struct {
		Code  string `json:"code"`
		Label string `json:"label"`
	}
	type chartData struct {
		Year     int         `json:"year"`
		Labels   []string    `json:"labels"`
		Points   []int       `json:"points"`
		Places   []int       `json:"places"`
		Averages []*int      `json:"averages"`
		Tele     []*int      `json:"tele,omitempty"`
		Jury     []*int      `json:"jury,omitempty"`
		Running  []*int      `json:"running,omitempty"`
		Picks    []chartPick `json:"picks"`
	}
	cd := chartData{Labels: []string{}, Points: []int{}, Places: []int{}, Averages: []*int{},
		Picks: []chartPick{}}
	if len(entries) > 0 {
		cd.Year = entries[0].Year // one edition per call; the vote pie reads it
	}
	var tele, jury, running []*int
	split, hasRunning := false, false
	for _, e := range entries {
		// The vote-split select offers every entry with a result, including
		// the semi-finalists that never reached the final table.
		if e.PlaceFinal != nil || (e.SFNum != nil && e.PlaceSF != nil) {
			cd.Picks = append(cd.Picks, chartPick{Code: e.CountryCode, Label: escPickLabel(e)})
		}
		// Only entries with both a final place and final points can be plotted;
		// 1956 shares second place across its twelve entries and carries no
		// points at all, so that edition draws no charts.
		if e.PlaceFinal == nil || e.PointsFinal == nil {
			continue
		}
		cd.Labels = append(cd.Labels, escCountryName(e)+" "+strconv.Itoa(*e.PlaceFinal)+".")
		cd.Points = append(cd.Points, *e.PointsFinal)
		cd.Places = append(cd.Places, *e.PlaceFinal)
		if a, ok := byCountry[e.CountryCode]; ok {
			cd.Averages = append(cd.Averages, &a.AvgPoints)
		} else {
			cd.Averages = append(cd.Averages, nil)
		}
		tele = append(tele, e.PointsTeleFinal)
		jury = append(jury, e.PointsJuryFinal)
		running = append(running, e.RunningFinal)
		if e.PointsTeleFinal != nil {
			split = true
		}
		if e.RunningFinal != nil {
			hasRunning = true
		}
	}
	if len(cd.Labels) == 0 {
		return escCharts{}
	}
	if split {
		cd.Tele, cd.Jury = tele, jury
	}
	if hasRunning {
		cd.Running = running
	}
	raw, err := json.Marshal(cd)
	if err != nil {
		return escCharts{}
	}
	// ~26px per finalist row plus legend space.
	return escCharts{JSON: template.JS(raw), Height: len(cd.Labels)*26 + 70, Split: split, Running: hasRunning}
}

// escHostNames returns the country names by code for the host labels.
func (s *Server) escHostNames(r *http.Request) (map[string]string, error) {
	countries, err := s.esc.ESCCountries(r.Context())
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(countries))
	for _, c := range countries {
		name := c.NamePL
		if name == "" {
			name = c.NameEN
		}
		if name == "" {
			name = strings.ToUpper(c.Code)
		}
		names[c.Code] = name
	}
	return names, nil
}

// escHostLabel renders an edition's host as "Miasto, Kraj" ("Miasto" or
// "Kraj" alone when only one of them is known, "" when neither is).
func escHostLabel(y store.ESCContestYear, names map[string]string) string {
	country := ""
	if y.HostCountry != "" {
		country = names[y.HostCountry]
		if country == "" {
			country = strings.ToUpper(y.HostCountry)
		}
	}
	switch {
	case y.HostCity != "" && country != "":
		return y.HostCity + ", " + country
	case y.HostCity != "":
		return y.HostCity
	default:
		return country
	}
}

// groupESCEntries splits one edition's entries into the final table (rows
// with a final place, best place first), the semi-final tables (by sf_num,
// 0 = the single semi-final of 2004-2007) and the plain line-up (entries with
// no place at all, e.g. the cancelled 2020 edition, whose entries carry only
// the semi-final allocation drawn before it was called off). A qualifier
// carries BOTH results: it appears in the final table AND in its semi-final
// table, so each semi shows its full line-up of 15/16 entries.
func groupESCEntries(entries []store.ESCEntry) ([]escYearEntry, []escYearSection, []escYearEntry) {
	var final []escYearEntry
	var songs []escYearEntry
	semis := map[int][]escYearEntry{}
	for _, e := range entries {
		base := escYearEntry{
			Country:    escCountryName(e),
			Performer:  e.Performer,
			Song:       e.Song,
			YouTubeURL: e.YouTubeURL,
			HasYouTube: e.HasYouTube,
		}
		inFinal := e.PlaceFinal != nil
		if inFinal {
			row := base
			row.Place = escIntLabel(e.PlaceFinal)
			row.IsWinner = row.Place == "1"
			row.Points = escIntLabel(e.PointsFinal)
			row.Tele = escIntLabel(e.PointsTeleFinal)
			row.Jury = escIntLabel(e.PointsJuryFinal)
			final = append(final, row)
		}
		inSemi := e.SFNum != nil && e.PlaceSF != nil
		if inSemi {
			row := base
			row.Place = escIntLabel(e.PlaceSF)
			row.SFPoints = escIntLabel(e.PointsSF)
			semis[*e.SFNum] = append(semis[*e.SFNum], row)
		}
		if !inFinal && !inSemi {
			songs = append(songs, base)
		}
	}
	// The store already orders by place, but the final table must not depend
	// on that: a stable sort keeps tied places (1969: four firsts) together.
	sort.SliceStable(final, func(i, j int) bool { return escPlaceLess(final[i].Place, final[j].Place) })
	// The store orders final places first, so each semi table must be
	// re-sorted by its own semi-final place (ties keep the store order).
	for n := range semis {
		rows := semis[n]
		sort.SliceStable(rows, func(i, j int) bool { return escPlaceLess(rows[i].Place, rows[j].Place) })
	}

	nums := make([]int, 0, len(semis))
	for n := range semis {
		nums = append(nums, n)
	}
	sort.Ints(nums)
	sections := make([]escYearSection, 0, len(nums))
	for _, n := range nums {
		title := "Półfinał"
		if n > 0 {
			title = "Półfinał " + strconv.Itoa(n)
		}
		sections = append(sections, escYearSection{Title: title, Rows: semis[n]})
	}
	return final, sections, songs
}

// escPlaceLess orders two rendered places ("1", "12", "—").
func escPlaceLess(a, b string) bool {
	an, aerr := strconv.Atoi(a)
	bn, berr := strconv.Atoi(b)
	switch {
	case aerr != nil && berr != nil:
		return false
	case aerr != nil:
		return false // unknown places last
	case berr != nil:
		return true
	default:
		return an < bn
	}
}

// escIntLabel renders a nullable number, "—" when the dataset has no value.
func escIntLabel(v *int) string {
	if v == nil {
		return "—"
	}
	return strconv.Itoa(*v)
}

// escSongCountLabel renders an entry count with its Polish plural form.
func escSongCountLabel(n int) string {
	word := "utworów"
	switch {
	case n == 1:
		word = "utwór"
	default:
		if mod10 := n % 10; mod10 >= 2 && mod10 <= 4 {
			if teens := n % 100; teens < 12 || teens > 14 {
				word = "utwory"
			}
		}
	}
	return fmt.Sprintf("%d %s", n, word)
}

// renderESCPage writes a browse page.
func renderESCPage(w http.ResponseWriter, tmpl *template.Template, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	tmpl.Execute(w, data)
}
