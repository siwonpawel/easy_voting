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
` + siteHeader + `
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
	Years     []escIndexRow
	Countries []escCountryOption // every country, for the statistics links
	PageURL   string             // absolute URL of the page; "" omits og:url
}

// escIndexTemplate lists every edition, newest first.
var escIndexTemplate = template.Must(template.New("escIndex").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Eurowizja — wszystkie edycje — Easy Voting</title>
{{metaTags "Eurowizja — wszystkie edycje" "Wszystkie edycje Konkursu Piosenki Eurowizji: wyniki finałów, punkty jury i telewidzów oraz statystyki krajów." .PageURL}}
<style>` + panelStyle + `
  ul.editions { list-style: none; padding: 0; margin: 0; }
  ul.editions li { padding: .3rem 0; border-bottom: 1px solid #26263a; }
  ul.editions li:last-child { border-bottom: none; }
  .year { font-weight: 600; color: #ffd76e; }
  /* Country statistics: one compact, wrapped list of links. */
  ul.countries { list-style: none; padding: 0; margin: 0; display: flex;
                 flex-wrap: wrap; gap: .3rem .9rem; }
</style>
</head>
<body>
` + siteHeader + `
<h1>Eurowizja</h1>
<p class="count">Wszystkie edycje Konkursu Piosenki Eurowizji w bazie. Wybierz rok, żeby zobaczyć wyniki.</p>
{{if escStatsOn}}<p class="count"><a href="/esc/stats">Statystyki ogólne</a> — zwycięstwa i ulubieńcy głosujących w całej historii.</p>{{end}}
<section>
  <ul class="editions">
    {{range .Years}}
    <li><a class="year" href="/esc/{{.Year}}">{{.Year}}</a> — {{if .Host}}{{.Host}}{{else}}—{{end}} <span class="hint">({{.Songs}})</span></li>
    {{end}}
  </ul>
</section>
{{if .Countries}}
<section>
  <h3>Statystyki według kraju</h3>
  <p class="hint">Wybór kraju pokazuje jego miejsca i punkty w finale oraz średnie punkty wymieniane z innymi krajami.</p>
  <ul class="countries">
    {{range .Countries}}<li><a href="/esc/country/{{.Code}}">{{.Label}}</a></li>{{end}}
  </ul>
</section>
{{end}}
<p><a href="/create">Utwórz głosowanie</a></p>
</body>
</html>
`))

// escYearEntry is one row of an edition's tables.
type escYearEntry struct {
	Place      string
	Code       string // dataset country code, for the /esc/country links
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
	PageURL    string      // absolute URL of the page; "" omits og:url
}

// escYearTemplate renders one edition: the final result table, the semi-final
// tables and — for editions without any result (1956, the cancelled 2020) —
// the plain line-up.
var escYearTemplate = template.Must(template.New("escYear").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Eurowizja {{.Year}} — wyniki — Easy Voting</title>
{{metaTags (printf "Eurowizja %d — wyniki" .Year) (printf "Wyniki Eurowizji %d: miejsca, punkty jury i telewidzów, półfinały oraz pełna lista utworów." .Year) .PageURL}}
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
  /* Country cells link to that country's statistics page: same text colour
     as the rest of the table, so the link does not fight the design. */
  .esc-country-link { color: inherit; text-decoration: none; }
  .esc-country-link:hover { color: #ffd76e; text-decoration: underline; }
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
` + siteHeader + `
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
        <td><a class="esc-country-link" href="/esc/country/{{.Code}}">{{.Country}}</a></td>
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
      <span class="ecard-country"><a class="esc-country-link" href="/esc/country/{{.Code}}">{{.Country}}</a></span>{{if .HasYouTube}}<a class="ecard-yt" href="{{.YouTubeURL}}">YouTube</a>{{end}}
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
        <td><a class="esc-country-link" href="/esc/country/{{.Code}}">{{.Country}}</a></td>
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
      <span class="ecard-country"><a class="esc-country-link" href="/esc/country/{{.Code}}">{{.Country}}</a></span>{{if .HasYouTube}}<a class="ecard-yt" href="{{.YouTubeURL}}">YouTube</a>{{end}}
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
        <td><a class="esc-country-link" href="/esc/country/{{.Code}}">{{.Country}}</a></td>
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

// --- country statistics page -------------------------------------------------

// escCountryResultsH is the pixel height of the merged per-year chart (points
// bars on the left axis, the place line on its own right axis).
const escCountryResultsH = 360

// escCountryVoteTop is how many countries the ranked ESC charts draw before
// merging the tail into one "Pozostałe (n)" bar: the country page's two
// average-vote charts and the dashboard's two rankings.
const escCountryVoteTop = 15

// escCountryStat is one cell of the country page's summary row.
type escCountryStat struct {
	Label string
	Value string
}

// escCountryOption is one entry of the country page's jump select and one link
// of the /esc index's country list.
type escCountryOption struct {
	Code  string
	Label string
}

type escCountryData struct {
	Code         string // dataset code, to preselect it in the jump form
	Name         string // Polish country name
	HasEntries   bool   // the country competed at least once
	Stats        []escCountryStat
	Countries    []escCountryOption
	ResultsJSON  template.JS // points + place per edition, every edition on the x axis
	VoteReceived template.JS // average points this country received per country
	VoteGiven    template.JS // average points it gave per country
	ResultsH     int         // pixel heights of the three canvases
	ReceivedH    int
	GivenH       int
	HasCharts    bool
	PageURL      string // absolute URL of the page; "" omits og:url
}

// escCountryTemplate renders one country's statistics: a summary row, the
// merged per-year chart (points and places, over every edition) and the two
// average vote charts.
var escCountryTemplate = template.Must(template.New("escCountry").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Eurowizja — {{.Name}} — Easy Voting</title>
{{metaTags (printf "Eurowizja — %s" .Name) (printf "Statystyki kraju %s w Konkursie Piosenki Eurowizji: zwycięstwa, miejsca, punkty jury i telewidzów." .Name) .PageURL}}
<style>` + panelStyle + `
  a { color: #9fb3ff; text-decoration: none; }
  a:hover { text-decoration: underline; }
  /* Country jump: a plain GET form, so it works without JavaScript; the
     onchange only saves the extra click. */
  .esc-jump { display: flex; flex-wrap: wrap; gap: .6rem; align-items: end; margin: .6rem 0 1rem; }
  .esc-jump label { display: grid; gap: .2rem; font-size: .85rem; }
  ul.esc-stats { list-style: none; padding: 0; margin: .4rem 0 0;
                 display: grid; grid-template-columns: repeat(auto-fill, minmax(11rem, 1fr)); gap: .5rem; }
  ul.esc-stats li { background: #232335; border: 1px solid #2c2c44; border-radius: .4rem; padding: .5rem .7rem; }
  .esc-stat-label { display: block; color: #a6a6c3; font-size: .8rem; }
  .esc-stat-value { font-weight: 700; color: #ffd76e; font-size: 1.15rem; }
</style>
</head>
<body>
` + siteHeader + `
<h1>{{.Name}}</h1>
<p class="count"><a href="/esc">← wszystkie edycje</a>{{if escStatsOn}} · <a href="/esc/stats">statystyki ogólne</a>{{end}}</p>
<form class="esc-jump" method="get" action="/esc/country">
  <label>Kraj
    <select name="country" onchange="this.form.submit()">{{range .Countries}}<option value="{{.Code}}"{{if eq .Code $.Code}} selected{{end}}>{{.Label}}</option>{{end}}</select>
  </label>
  <button type="submit">Pokaż</button>
</form>

<section>
  <h3>Statystyki</h3>
  {{if .HasEntries}}
  <ul class="esc-stats">
    {{range .Stats}}<li><span class="esc-stat-label">{{.Label}}</span><span class="esc-stat-value">{{.Value}}</span></li>{{end}}
  </ul>
  {{else}}
  <p class="hint">Ten kraj nie ma żadnego wpisu w bazie Eurowizji — nie brał udziału w żadnej edycji.</p>
  {{end}}
</section>

{{if .HasEntries}}
<section>
  <h3>Wyniki w finale według roku</h3>
  {{if .ResultsJSON}}
  <p class="hint">Punkty w finale (słupki, lewa oś) i miejsce w finale (linia, prawa oś — odwrócona, więc pierwsze miejsce jest na górze) w każdym roku. Złote słupki i złote punkty to zwycięskie edycje (miejsce 1). Oś pokrywa wszystkie edycje, także te bez udziału; lata bez finału (brak udziału, brak awansu, odwołane 2020) zostają puste. Wymaga JavaScriptu.</p>
  <div class="esc-chart" style="height: {{.ResultsH}}px"><canvas id="esc-country-results" role="img" aria-label="Wyniki w finale według roku — {{.Name}}"></canvas></div>
  {{else}}
  <p class="hint">Ten kraj nie ma żadnego wyniku w finale w bazie — w edycjach, w których startował, zatrzymał się w półfinale.</p>
  {{end}}
</section>
{{end}}

<section>
  <h3>Średnia punktów otrzymanych od krajów (cała historia)</h3>
  {{if .VoteReceived}}
  <p class="hint">Średnia punktów, jakie ten kraj dostawał od każdego z pozostałych — ze wszystkich głosów, finałowych i półfinałowych razem. Najlepsza piętnastka, resztę zbiera jeden słupek „Pozostałe”. Wymaga JavaScriptu.</p>
  <div class="esc-chart" style="height: {{.ReceivedH}}px"><canvas id="esc-country-received" role="img" aria-label="Średnia punktów otrzymanych od krajów — {{.Name}}"></canvas></div>
  {{else}}
  <p class="hint">Brak głosów oddanych na ten kraj w bazie.</p>
  {{end}}
</section>

<section>
  <h3>Średnia punktów przyznanych krajom (cała historia)</h3>
  {{if .VoteGiven}}
  <p class="hint">Średnia punktów, jakie ten kraj przyznawał każdemu z pozostałych — ze wszystkich głosów, finałowych i półfinałowych razem. Najlepsza piętnastka, resztę zbiera jeden słupek „Pozostałe”. Wymaga JavaScriptu.</p>
  <div class="esc-chart" style="height: {{.GivenH}}px"><canvas id="esc-country-given" role="img" aria-label="Średnia punktów przyznanych krajom — {{.Name}}"></canvas></div>
  {{else}}
  <p class="hint">Ten kraj nie oddał jeszcze żadnego głosu w bazie.</p>
  {{end}}
</section>

{{if .HasCharts}}
<script src="/js/vendor/chart.umd.js"></script>
<script>
(function () {
  if (typeof Chart === "undefined") return;
  var GRID = "#2c2c44", TICKS = "#a6a6c3", LEGEND = "#c3c3dd";
  var GOLD = "#ffd76e", BAR = "rgba(90,90,140,.85)", LINE = "#7fb3ff";
  {{if .VoteReceived}}
  var received = {{.VoteReceived}};
  {{end}}
  {{if .VoteGiven}}
  var given = {{.VoteGiven}};
  {{end}}
  {{if .ResultsJSON}}
  var results = {{.ResultsJSON}};
  /* The entry note of the hovered year ("wykonawca – tytuł · 3. miejsce", or
     that it stayed in the semi-final) rides along under the two values. */
  var resultNote = function (items) {
    if (!items || !items.length) return [];
    var note = results.notes[items[0].dataIndex];
    return note ? [note] : [];
  };
  /* A winning edition is a final place of 1; both series mark those years in
     the same gold the year page uses for top places, so the colour reads as
     "won" wherever it shows up. */
  var wonFinal = function (i) { return results.places[i] === 1; };
  var barColour = function (ctx) { return wonFinal(ctx.dataIndex) ? GOLD : BAR; };
  var pointColour = function (ctx) { return wonFinal(ctx.dataIndex) ? GOLD : LINE; };
  var pointSize = function (base) {
    return function (ctx) { return wonFinal(ctx.dataIndex) ? base + 2 : base; };
  };
  /* One chart, two axes: the final points as bars on the left linear axis and
     the final place as a line on its own reversed right axis, so place 1 sits
     on top. Both series carry null for the years the country was not in the
     final of, which Chart.js leaves as gaps. */
  var resultsCanvas = document.getElementById("esc-country-results");
  if (resultsCanvas) {
    new Chart(resultsCanvas, {
      type: "bar",
      data: { labels: results.labels, datasets: [
        { type: "bar", label: "Punkty w finale", data: results.points, yAxisID: "y",
          backgroundColor: barColour, borderRadius: 3 },
        { type: "line", label: "Miejsce w finale", data: results.places, yAxisID: "y2",
          borderColor: LINE, backgroundColor: LINE, borderWidth: 2, fill: false,
          spanGaps: false, tension: 0,
          pointBackgroundColor: pointColour, pointBorderColor: pointColour,
          pointRadius: pointSize(3), pointHoverRadius: pointSize(5) }
      ] },
      options: {
        responsive: true,
        maintainAspectRatio: false,
        /* Points and place of the same year belong together in one tooltip. */
        interaction: { mode: "index", intersect: false },
        scales: {
          x: { grid: { display: false }, ticks: { color: TICKS, maxRotation: 90, minRotation: 0 } },
          y: { position: "left", grid: { color: GRID }, ticks: { color: TICKS }, beginAtZero: true,
               title: { display: true, text: "Punkty", color: TICKS } },
          /* The place axis runs downwards (place 1 on top) and keeps its grid
             off, so it cannot be read as the points grid. */
          y2: { position: "right", reverse: true, min: 1, grid: { display: false },
                ticks: { color: LINE, precision: 0 },
                title: { display: true, text: "Miejsce", color: LINE } }
        },
        plugins: {
          legend: { labels: { color: LEGEND } },
          tooltip: { callbacks: {
            label: function (ctx) {
              if (ctx.dataset.yAxisID === "y2") return "Miejsce w finale: " + ctx.parsed.y + ".";
              return "Punkty w finale: " + ctx.parsed.y;
            },
            afterBody: resultNote
          } }
        }
      }
    });
  }
  {{end}}
  /* The two average-vote charts: one horizontal bar per country, best average
     first, so the label order of the JSON is the y axis from top to bottom. */
  var avgChart = function (canvas, json, colour, caption) {
    if (!canvas || !json) return;
    new Chart(canvas, {
      type: "bar",
      data: { labels: json.labels, datasets: [
        { label: caption, data: json.averages, backgroundColor: colour, borderRadius: 3 }
      ] },
      options: {
        indexAxis: "y",
        responsive: true,
        maintainAspectRatio: false,
        scales: {
          x: { grid: { color: GRID }, ticks: { color: TICKS }, beginAtZero: true,
               title: { display: true, text: "Średnia punktów", color: TICKS } },
          y: { grid: { display: false }, ticks: { color: LEGEND, autoSkip: false } }
        },
        plugins: { legend: { display: false },
                   tooltip: { callbacks: { label: function (ctx) {
                     return ctx.label + ": " + ctx.parsed.x.toFixed(1) + " pkt (" +
                       json.votes[ctx.dataIndex] + " głosów)";
                   } } } }
      }
    });
  };
  avgChart(document.getElementById("esc-country-received"),
           typeof received === "undefined" ? null : received, BAR, "Średnia punktów otrzymanych");
  avgChart(document.getElementById("esc-country-given"),
           typeof given === "undefined" ? null : given, GOLD, "Średnia punktów przyznanych");
})();
</script>
{{end}}

<p><a href="/esc">← wszystkie edycje</a> · <a href="/create">Utwórz głosowanie</a></p>
</body>
</html>
`))

// escCountryResultsData is the payload of the merged per-year chart: every
// edition of the dataset on the x axis, so the years the country missed stay
// visible as gaps. Points/Places are null for those years and Notes carry the
// tooltip text.
type escCountryResultsData struct {
	Labels []string  `json:"labels"`
	Points []*int    `json:"points"`
	Places []*int    `json:"places"`
	Notes  []*string `json:"notes"`
}

// escCountryVoteChartData is the payload of one average-vote chart.
type escCountryVoteChartData struct {
	Labels   []string  `json:"labels"`
	Averages []float64 `json:"averages"`
	Votes    []int     `json:"votes"`
}

// escCountryResults marshals the merged per-year chart of one country over the
// full edition list (ascending, including editions it did not take part in):
// the final points as bars and the final place as a line on its own axis.
// Empty when the country has no final result at all (no final place and no
// final points), so the page can show a notice instead of an empty chart.
func escCountryResults(entries []store.ESCEntry, years []store.ESCContestYear) template.JS {
	if len(entries) == 0 || len(years) == 0 {
		return ""
	}
	hasFinal := false
	for _, e := range entries {
		if e.PlaceFinal != nil || e.PointsFinal != nil {
			hasFinal = true
			break
		}
	}
	if !hasFinal {
		return ""
	}
	byYear := make(map[int]store.ESCEntry, len(entries))
	for _, e := range entries {
		// One point per edition: 1956 entered two songs per country, and any
		// finalist outranks the entry that stayed in the semi-final.
		if prev, ok := byYear[e.Year]; !ok || (prev.PlaceFinal == nil && e.PlaceFinal != nil) {
			byYear[e.Year] = e
		}
	}
	// The store returns editions newest first; the axis runs oldest first.
	asc := append([]store.ESCContestYear(nil), years...)
	sort.Slice(asc, func(i, j int) bool { return asc[i].Year < asc[j].Year })
	cd := escCountryResultsData{
		Labels: make([]string, 0, len(asc)),
		Points: make([]*int, 0, len(asc)),
		Places: make([]*int, 0, len(asc)),
		Notes:  make([]*string, 0, len(asc)),
	}
	for _, y := range asc {
		cd.Labels = append(cd.Labels, strconv.Itoa(y.Year))
		e, ok := byYear[y.Year]
		if !ok {
			cd.Points = append(cd.Points, nil)
			cd.Places = append(cd.Places, nil)
			cd.Notes = append(cd.Notes, nil)
			continue
		}
		cd.Points = append(cd.Points, e.PointsFinal)
		cd.Places = append(cd.Places, e.PlaceFinal)
		cd.Notes = append(cd.Notes, escCountryYearNote(e))
	}
	raw, err := json.Marshal(cd)
	if err != nil {
		return ""
	}
	return template.JS(raw)
}

// escCountryYearNote renders one edition's tooltip line: the performer and song
// plus the final place, or that the entry did not reach the final. nil when the
// dataset knows neither.
func escCountryYearNote(e store.ESCEntry) *string {
	note := e.Performer
	switch {
	case note != "" && e.Song != "":
		note += " – " + e.Song
	case note == "":
		note = e.Song
	}
	switch {
	case e.PlaceFinal != nil:
		note += " · " + strconv.Itoa(*e.PlaceFinal) + ". miejsce"
	case e.SFNum != nil:
		note += " · brak finału"
	}
	if note == "" {
		return nil
	}
	return &note
}

// escCountryVoteChart marshals one average-vote chart: the escCountryVoteTop
// best averages as bars of their own and everything below them merged into one
// "Pozostałe (n)" bar, whose average is weighted by votes so a country that
// voted twice cannot weigh as much as one that voted fifty times. The second
// result is the pixel height of the canvas.
func escCountryVoteChart(avgs []store.ESCVoteAverage, names map[string]string) (template.JS, int) {
	if len(avgs) == 0 {
		return "", 0
	}
	cd := escCountryVoteChartData{Labels: []string{}, Averages: []float64{}, Votes: []int{}}
	top := avgs
	if len(avgs) > escCountryVoteTop {
		top = avgs[:escCountryVoteTop]
	}
	for _, a := range top {
		cd.Labels = append(cd.Labels, escCountryLabel(names, a.CountryCode))
		cd.Averages = append(cd.Averages, a.AvgPoints)
		cd.Votes = append(cd.Votes, a.VoteCount)
	}
	if rest := avgs[len(top):]; len(rest) > 0 {
		sum, votes := 0.0, 0
		for _, a := range rest {
			sum += a.AvgPoints * float64(a.VoteCount)
			votes += a.VoteCount
		}
		avg := 0.0
		if votes > 0 {
			avg = sum / float64(votes)
		}
		cd.Labels = append(cd.Labels, "Pozostałe ("+strconv.Itoa(len(rest))+")")
		cd.Averages = append(cd.Averages, avg)
		cd.Votes = append(cd.Votes, votes)
	}
	raw, err := json.Marshal(cd)
	if err != nil {
		return "", 0
	}
	// ~24px per bar row plus the axis labels and the title.
	return template.JS(raw), len(cd.Labels)*24 + 70
}

// escCountryLabel renders a country code with its Polish name, falling back to
// the code itself for a country the name list does not know.
func escCountryLabel(names map[string]string, code string) string {
	if name := names[code]; name != "" {
		return name
	}
	return strings.ToUpper(code)
}

// escCountryStats builds the summary row: participations, finals reached, wins,
// best and average final place, and the final points total with its average per
// final. Empty when the country has no entries at all (e.g. 'wld').
func escCountryStats(entries []store.ESCEntry) []escCountryStat {
	if len(entries) == 0 {
		return nil
	}
	years := make(map[int]bool, len(entries))
	finals, wins, points, best := 0, 0, 0, 0
	placeSum := 0
	for _, e := range entries {
		years[e.Year] = true
		if e.PlaceFinal != nil {
			finals++
			placeSum += *e.PlaceFinal
			if *e.PlaceFinal == 1 {
				wins++
			}
			if best == 0 || *e.PlaceFinal < best {
				best = *e.PlaceFinal
			}
		}
		if e.PointsFinal != nil {
			points += *e.PointsFinal
		}
	}
	stats := []escCountryStat{
		{Label: "Udziały", Value: strconv.Itoa(len(years))},
		{Label: "Finały", Value: strconv.Itoa(finals)},
		{Label: "Zwycięstwa", Value: strconv.Itoa(wins)},
	}
	if best > 0 {
		stats = append(stats, escCountryStat{Label: "Najlepsze miejsce w finale", Value: strconv.Itoa(best)})
	}
	if finals > 0 {
		stats = append(stats, escCountryStat{
			Label: "Średnie miejsce w finale",
			Value: escDecimal(float64(placeSum) / float64(finals)),
		})
	}
	stats = append(stats, escCountryStat{Label: "Punkty w finale (razem)", Value: strconv.Itoa(points)})
	if finals > 0 {
		stats = append(stats, escCountryStat{
			Label: "Średnia punktów na finał",
			Value: escDecimal(float64(points) / float64(finals)),
		})
	}
	return stats
}

// escDecimal renders one decimal place with the Polish comma separator.
func escDecimal(v float64) string {
	return strings.Replace(strconv.FormatFloat(v, 'f', 1, 64), ".", ",", 1)
}

// --- overall statistics dashboard --------------------------------------------

// escStatsVisible hides the all-time ESC dashboard ("Statystyki Eurowizji").
// The feature stays whole — GET /esc/stats, its data, its charts and its tests —
// but while this is false nothing links to it: not the SPA header, not /esc, not
// a country page. Flip it to true and the links come back on their own
// (templates read it through escStatsOn). The SPA mirrors the same decision in
// js/app.js (ESC_STATS_VISIBLE); docs/BACKEND.md, "Hidden for now", records why
// and how to bring it back.
const escStatsVisible = false

// escStatsOn is escStatsVisible for the templates: {{if escStatsOn}}…{{end}}.
func escStatsOn() bool { return escStatsVisible }

// escStatsMinVotes is the minimum number of votes a country must have received
// before the dashboard ranks it among the voters' favourites: below it a
// handful of twelves would read as an all-time favourite.
const escStatsMinVotes = 30

// escStatsFavouriteList is how many rows the favourites ranking lists beneath
// its chart.
const escStatsFavouriteList = 20

// The win chart draws one bar per winning country, so its canvas height follows
// the number of winners: escStatsWinnerBarH px per row keeps each bar and its
// label apart at any length (28 winners on the real dataset),
// escStatsWinnerChromeH is the axis, title and tick-label room around the plot,
// and escStatsWinnerMinH is the floor under a dataset with a couple of winners.
const (
	escStatsWinnerBarH    = 24
	escStatsWinnerChromeH = 70
	escStatsWinnerMinH    = 220
)

// escStatsStat is one cell of the dashboard's summary row. Href, when set,
// makes the value a link (the all-time favourite links to its country page).
type escStatsStat struct {
	Label string
	Value string
	Href  string
}

// escStatsRankRow is one row of the dashboard's two rankings: a linked country
// name plus the figure it is ranked by.
type escStatsRankRow struct {
	Rank   int
	Code   string
	Name   string
	Detail string // "7 zwycięstw", "średnio 9,4 pkt na głos (1 234 głosy)"
}

type escStatsData struct {
	Stats      []escStatsStat
	WinnerJSON template.JS // empty when the dataset has no winner
	WinnerH    int
	WinnerRows []escStatsRankRow // every winning country, best first
	FavJSON    template.JS       // empty when no country reaches MinVotes
	FavH       int
	FavRows    []escStatsRankRow
	JuryJSON   template.JS // the jury half; empty when nobody reaches MinVotes
	JuryH      int
	JuryRows   []escStatsRankRow
	MinVotes   int
	HasCharts  bool
	PageURL    string // absolute URL of the page; "" omits og:url
}

// escStatsTemplate renders the all-countries dashboard: a summary row, the
// all-time win chart with its full ranking and the countries the voters like
// best. Every ranked country links to its /esc/country page.
var escStatsTemplate = template.Must(template.New("escStats").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Eurowizja — statystyki ogólne — Easy Voting</title>
{{metaTags "Eurowizja — statystyki ogólne" "Zwycięstwa krajów i ulubieńcy głosujących w całej historii Eurowizji: rankingi i wykresy." .PageURL}}
<style>` + panelStyle + `
  a { color: #9fb3ff; text-decoration: none; }
  a:hover { text-decoration: underline; }
  /* Summary row: the same cells the country pages use. */
  ul.esc-stats { list-style: none; padding: 0; margin: .4rem 0 0;
                 display: grid; grid-template-columns: repeat(auto-fill, minmax(11rem, 1fr)); gap: .5rem; }
  ul.esc-stats li { background: #232335; border: 1px solid #2c2c44; border-radius: .4rem; padding: .5rem .7rem; }
  .esc-stat-label { display: block; color: #a6a6c3; font-size: .8rem; }
  .esc-stat-value { font-weight: 700; color: #ffd76e; font-size: 1.15rem; }
  .esc-stat-value a { color: inherit; }
  /* Rankings beneath the charts: one row per country, compact. */
  ol.esc-rank { padding-left: 1.6rem; margin: .4rem 0 0; }
  ol.esc-rank li { padding: .12rem 0; }
  .esc-rank-detail { color: #a6a6c3; }
</style>
</head>
<body>
` + siteHeader + `
<h1>Eurowizja — statystyki ogólne</h1>
<p class="count"><a href="/esc">← wszystkie edycje</a></p>

<section>
  <h3>Podsumowanie</h3>
  <ul class="esc-stats">
    {{range .Stats}}<li><span class="esc-stat-label">{{.Label}}</span><span class="esc-stat-value">{{if .Href}}<a href="{{.Href}}">{{.Value}}</a>{{else}}{{.Value}}{{end}}</span></li>{{end}}
  </ul>
</section>

<section>
  <h3>Najwięcej zwycięstw</h3>
  {{if .WinnerJSON}}
  <p class="hint">Zwycięstwa w finale w całej historii konkursu — każde pierwsze miejsce liczy się osobno, więc czterej zwycięzcy remisowego 1969 roku mają po jednym. Wykres pokazuje wszystkie zwycięskie kraje, po jednym słupku na kraj. Wymaga JavaScriptu.</p>
  <div class="esc-chart" style="height: {{.WinnerH}}px"><canvas id="esc-stats-winners" role="img" aria-label="Najwięcej zwycięstw w Eurowizji"></canvas></div>
  {{else}}
  <p class="hint">Baza nie ma jeszcze żadnego zwycięzcy.</p>
  {{end}}
  {{if .WinnerRows}}
  <ol class="esc-rank">
    {{range .WinnerRows}}<li>{{.Rank}}. <a href="/esc/country/{{.Code}}">{{.Name}}</a> — <span class="esc-rank-detail">{{.Detail}}</span></li>{{end}}
  </ol>
  {{end}}
</section>

<section>
  <h3>Ulubieńcy głosujących</h3>
  {{if .FavJSON}}
  <p class="hint">Ile punktów kraj średnio dostawał w jednym głosowaniu — suma punktów podzielona przez liczbę głosów oddanych na ten kraj. Liczą się głosy finałowe i półfinałowe razem. W zestawieniu są tylko kraje, które dostały co najmniej {{.MinVotes}} głosów. Wykres pokazuje najlepszą piętnastkę, resztę zbiera jeden słupek „Pozostałe”. Wymaga JavaScriptu.</p>
  <div class="esc-chart" style="height: {{.FavH}}px"><canvas id="esc-stats-favourites" role="img" aria-label="Ulubieńcy głosujących — średnia punktów na głos"></canvas></div>
  {{else}}
  <p class="hint">Żaden kraj nie dostał jeszcze {{.MinVotes}} głosów w bazie.</p>
  {{end}}
  {{if .FavRows}}
  <ol class="esc-rank">
    {{range .FavRows}}<li>{{.Rank}}. <a href="/esc/country/{{.Code}}">{{.Name}}</a> — <span class="esc-rank-detail">{{.Detail}}</span></li>{{end}}
  </ol>
  {{end}}
</section>

<section>
  <h3>Ulubieńcy jury</h3>
  {{if .JuryJSON}}
  <p class="hint">Ile punktów kraj średnio dostawał od jury w jednym głosowaniu — suma punktów jury podzielona przez liczbę głosów jury oddanych na ten kraj. Głosy jury publikowano tylko w części edycji (głównie 2016 i późniejsze), więc ten ranking obejmuje mniej lat niż zestawienie łączne. W zestawieniu są tylko kraje, które dostały co najmniej {{.MinVotes}} głosów jury. Wykres pokazuje najlepszą piętnastkę, resztę zbiera jeden słupek „Pozostałe”. Wymaga JavaScriptu.</p>
  <div class="esc-chart" style="height: {{.JuryH}}px"><canvas id="esc-stats-jury" role="img" aria-label="Ulubieńcy jury — średnia punktów jury na głos"></canvas></div>
  {{else}}
  <p class="hint">Żaden kraj nie dostał jeszcze {{.MinVotes}} głosów jury w bazie.</p>
  {{end}}
  {{if .JuryRows}}
  <ol class="esc-rank">
    {{range .JuryRows}}<li>{{.Rank}}. <a href="/esc/country/{{.Code}}">{{.Name}}</a> — <span class="esc-rank-detail">{{.Detail}}</span></li>{{end}}
  </ol>
  {{end}}
</section>

{{if .HasCharts}}
<script src="/js/vendor/chart.umd.js"></script>
<script>
(function () {
  if (typeof Chart === "undefined") return;
  var GRID = "#2c2c44", TICKS = "#a6a6c3", LEGEND = "#c3c3dd";
  var GOLD = "#ffd76e", BAR = "rgba(90,90,140,.85)";
  /* Both charts are horizontal bar rankings, so they share one option set and
     only differ in the axis title. */
  var horizontal = function (title) {
    return {
      indexAxis: "y",
      responsive: true,
      maintainAspectRatio: false,
      scales: {
        x: { grid: { color: GRID }, ticks: { color: TICKS }, beginAtZero: true,
             title: { display: true, text: title, color: TICKS } },
        y: { grid: { display: false }, ticks: { color: LEGEND, autoSkip: false } }
      },
      plugins: { legend: { display: false } }
    };
  };
  /* Polish decimals use a comma: 9.4 reads as "9,4 pkt". */
  var decimals = function (v) { return v.toFixed(1).replace(".", ","); };
  {{if .WinnerJSON}}
  var wins = {{.WinnerJSON}};
  var winsCanvas = document.getElementById("esc-stats-winners");
  if (winsCanvas) {
    var winsOpts = horizontal("Zwycięstwa");
    winsOpts.plugins.tooltip = { callbacks: { label: function (ctx) {
      return ctx.label + ": " + ctx.parsed.x;
    } } };
    new Chart(winsCanvas, {
      type: "bar",
      data: { labels: wins.labels, datasets: [
        { label: "Zwycięstwa", data: wins.wins, backgroundColor: GOLD, borderRadius: 3 }
      ] },
      options: winsOpts
    });
  }
  {{end}}
  {{if .FavJSON}}
  var favourites = {{.FavJSON}};
  var favCanvas = document.getElementById("esc-stats-favourites");
  if (favCanvas) {
    var favOpts = horizontal("Średnia punktów na głos");
    favOpts.plugins.tooltip = { callbacks: { label: function (ctx) {
      return ctx.label + ": " + decimals(ctx.parsed.x) + " pkt (" +
        favourites.votes[ctx.dataIndex] + " głosów)";
    } } };
    new Chart(favCanvas, {
      type: "bar",
      data: { labels: favourites.labels, datasets: [
        { label: "Średnia punktów", data: favourites.averages, backgroundColor: BAR, borderRadius: 3 }
      ] },
      options: favOpts
    });
  }
  {{end}}
  {{if .JuryJSON}}
  var jury = {{.JuryJSON}};
  var juryCanvas = document.getElementById("esc-stats-jury");
  if (juryCanvas) {
    var juryOpts = horizontal("Średnia punktów jury na głos");
    juryOpts.plugins.tooltip = { callbacks: { label: function (ctx) {
      return ctx.label + ": " + decimals(ctx.parsed.x) + " pkt jury (" +
        jury.votes[ctx.dataIndex] + " głosów)";
    } } };
    new Chart(juryCanvas, {
      type: "bar",
      data: { labels: jury.labels, datasets: [
        { label: "Średnia punktów jury", data: jury.averages, backgroundColor: GOLD, borderRadius: 3 }
      ] },
      options: juryOpts
    });
  }
  {{end}}
})();
</script>
{{end}}

<p><a href="/esc">← wszystkie edycje</a> · <a href="/create">Utwórz głosowanie</a></p>
</body>
</html>
`))

// escStatsWinnerChartData is the payload of the win chart.
type escStatsWinnerChartData struct {
	Labels []string `json:"labels"`
	Wins   []int    `json:"wins"`
}

// escStatsWinnerChart marshals the all-time win chart: every country that ever
// won gets a bar of its own — no cutoff and no "Pozostałe" tail, because the win
// table is short even for the whole history (28 countries on the real dataset)
// and merging its tail would hide countries the page lists in full right below
// the chart. The favourites chart, with its fifty-odd countries, does merge a
// tail. The second result is the pixel height of the canvas.
func escStatsWinnerChart(winners []store.ESCWinner, names map[string]string) (template.JS, int) {
	if len(winners) == 0 {
		return "", 0
	}
	cd := escStatsWinnerChartData{Labels: []string{}, Wins: []int{}}
	for _, w := range winners {
		cd.Labels = append(cd.Labels, escCountryLabel(names, w.CountryCode))
		cd.Wins = append(cd.Wins, w.Wins)
	}
	raw, err := json.Marshal(cd)
	if err != nil {
		return "", 0
	}
	// One row per winner, so the canvas grows with the table:
	// escStatsWinnerBarH px per bar keeps every label readable however long the
	// list gets, and the floor keeps a young dataset's two or three bars from
	// collapsing into the axis.
	height := len(cd.Labels)*escStatsWinnerBarH + escStatsWinnerChromeH
	if height < escStatsWinnerMinH {
		height = escStatsWinnerMinH
	}
	return template.JS(raw), height
}

// escStatsSummary builds the summary row: the number of editions, the number of
// countries that ever won and the all-time favourite of the voters (the best
// row of the threshold-filtered ranking, linked to its country page).
func escStatsSummary(editions, winners int, favourites []store.ESCVoteAverage, names map[string]string) []escStatsStat {
	stats := []escStatsStat{
		{Label: "Edycje", Value: strconv.Itoa(editions)},
		{Label: "Kraje ze zwycięstwem", Value: strconv.Itoa(winners)},
	}
	favourite := escStatsStat{Label: "Ulubieniec głosujących", Value: "—"}
	if len(favourites) > 0 {
		f := favourites[0]
		favourite.Value = escCountryLabel(names, f.CountryCode) + " (" + escDecimal(f.AvgPoints) + " pkt)"
		favourite.Href = "/esc/country/" + f.CountryCode
	}
	return append(stats, favourite)
}

// escStatsWinnerRows renders the full win ranking beneath the chart.
func escStatsWinnerRows(winners []store.ESCWinner, names map[string]string) []escStatsRankRow {
	rows := make([]escStatsRankRow, 0, len(winners))
	for i, w := range winners {
		rows = append(rows, escStatsRankRow{
			Rank:   i + 1,
			Code:   w.CountryCode,
			Name:   escCountryLabel(names, w.CountryCode),
			Detail: escWinCountLabel(w.Wins),
		})
	}
	return rows
}

// escStatsAboveThreshold keeps the countries with at least escStatsMinVotes
// votes received, in the store's order (best average first): below the
// threshold a handful of twelves would put a country on top of the table.
func escStatsAboveThreshold(avgs []store.ESCVoteAverage) []store.ESCVoteAverage {
	ranked := make([]store.ESCVoteAverage, 0, len(avgs))
	for _, a := range avgs {
		if a.VoteCount >= escStatsMinVotes {
			ranked = append(ranked, a)
		}
	}
	return ranked
}

// escStatsFavouriteRows renders the top escStatsFavouriteList of the
// favourites ranking beneath the chart.
func escStatsFavouriteRows(favourites []store.ESCVoteAverage, names map[string]string) []escStatsRankRow {
	top := favourites
	if len(favourites) > escStatsFavouriteList {
		top = favourites[:escStatsFavouriteList]
	}
	rows := make([]escStatsRankRow, 0, len(top))
	for i, f := range top {
		rows = append(rows, escStatsRankRow{
			Rank: i + 1,
			Code: f.CountryCode,
			Name: escCountryLabel(names, f.CountryCode),
			Detail: "średnio " + escDecimal(f.AvgPoints) + " pkt na głos (" +
				escVoteCountLabel(f.VoteCount) + ")",
		})
	}
	return rows
}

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
	data := escIndexData{
		Years:   make([]escIndexRow, 0, len(years)),
		PageURL: s.pageURL(r, "/esc"),
	}
	hosts, _ := s.escHostNames(r) // a missing country list only drops the host names
	for _, y := range years {
		data.Years = append(data.Years, escIndexRow{
			Year:  y.Year,
			Host:  escHostLabel(y, hosts),
			Songs: escSongCountLabel(y.EntryCount),
		})
	}
	// The country statistics links: every country, Polish name order (the
	// store's own order), 'wld' included — its page shows the votes it gave.
	if countries, err := s.esc.ESCCountries(r.Context()); err == nil {
		data.Countries = make([]escCountryOption, 0, len(countries))
		for _, c := range countries {
			data.Countries = append(data.Countries, escCountryOption{Code: c.Code, Label: escCountryListName(c)})
		}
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
		// The canonical URL drops the ?avg= chart window.
		PageURL: s.pageURL(r, "/esc/"+strconv.Itoa(year)),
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

// handleESCCountry renders one country's statistics page: its summary row, the
// two per-year charts over every edition and the average points it received
// from and gave to each other country. A code the dataset does not know is a
// 404; a known one without entries ('wld') still gets a page.
func (s *Server) handleESCCountry(w http.ResponseWriter, r *http.Request) {
	if s.esc == nil {
		renderESCPage(w, escNoticeTemplate, nil)
		return
	}
	code := r.PathValue("code")
	countries, err := s.esc.ESCCountries(r.Context())
	if err != nil {
		http.Error(w, "failed to load esc countries", http.StatusInternalServerError)
		return
	}
	options := make([]escCountryOption, 0, len(countries))
	names := make(map[string]string, len(countries))
	for _, c := range countries {
		label := escCountryListName(c)
		options = append(options, escCountryOption{Code: c.Code, Label: label})
		names[c.Code] = label
	}
	name := names[code]
	if name == "" {
		http.NotFound(w, r)
		return
	}
	entries, err := s.esc.ESCCountryEntries(r.Context(), code)
	if err != nil {
		http.Error(w, "failed to load esc country entries", http.StatusInternalServerError)
		return
	}
	received, err := s.esc.ESCCountryReceived(r.Context(), code)
	if err != nil {
		http.Error(w, "failed to load esc country votes received", http.StatusInternalServerError)
		return
	}
	given, err := s.esc.ESCCountryGiven(r.Context(), code)
	if err != nil {
		http.Error(w, "failed to load esc country votes given", http.StatusInternalServerError)
		return
	}
	data := escCountryData{
		Code:       code,
		Name:       name,
		HasEntries: len(entries) > 0,
		Stats:      escCountryStats(entries),
		Countries:  options,
		ResultsH:   escCountryResultsH,
		PageURL:    s.pageURL(r, "/esc/country/"+code),
	}
	// Without the edition list there is no full x axis to plot over: the
	// per-year chart is dropped, the vote charts still draw.
	if years, err := s.esc.ESCContestYears(r.Context()); err == nil {
		data.ResultsJSON = escCountryResults(entries, years)
	}
	data.VoteReceived, data.ReceivedH = escCountryVoteChart(received, names)
	data.VoteGiven, data.GivenH = escCountryVoteChart(given, names)
	data.HasCharts = data.ResultsJSON != "" || data.VoteReceived != "" || data.VoteGiven != ""
	renderESCPage(w, escCountryTemplate, data)
}

// handleESCStats renders the all-countries dashboard: a summary row, the
// all-time win chart with the full ranking, and the countries the voters like
// best — over every vote and, separately, over the published jury votes — each
// with at least escStatsMinVotes votes received and their top 20.
func (s *Server) handleESCStats(w http.ResponseWriter, r *http.Request) {
	if s.esc == nil {
		renderESCPage(w, escNoticeTemplate, nil)
		return
	}
	years, err := s.esc.ESCContestYears(r.Context())
	if err != nil {
		http.Error(w, "failed to load esc editions", http.StatusInternalServerError)
		return
	}
	winners, err := s.esc.ESCWinnerCountries(r.Context())
	if err != nil {
		http.Error(w, "failed to load esc winners", http.StatusInternalServerError)
		return
	}
	favourites, err := s.esc.ESCVoterFavourites(r.Context())
	if err != nil {
		http.Error(w, "failed to load esc voter favourites", http.StatusInternalServerError)
		return
	}
	jury, err := s.esc.ESCJuryFavourites(r.Context())
	if err != nil {
		http.Error(w, "failed to load esc jury favourites", http.StatusInternalServerError)
		return
	}
	countries, err := s.esc.ESCCountries(r.Context())
	if err != nil {
		http.Error(w, "failed to load esc countries", http.StatusInternalServerError)
		return
	}
	names := make(map[string]string, len(countries))
	for _, c := range countries {
		names[c.Code] = escCountryListName(c)
	}
	ranked := escStatsAboveThreshold(favourites)
	juryRanked := escStatsAboveThreshold(jury)
	data := escStatsData{
		Stats:      escStatsSummary(len(years), len(winners), ranked, names),
		WinnerRows: escStatsWinnerRows(winners, names),
		FavRows:    escStatsFavouriteRows(ranked, names),
		JuryRows:   escStatsFavouriteRows(juryRanked, names),
		MinVotes:   escStatsMinVotes,
		PageURL:    s.pageURL(r, "/esc/stats"),
	}
	data.WinnerJSON, data.WinnerH = escStatsWinnerChart(winners, names)
	data.FavJSON, data.FavH = escCountryVoteChart(ranked, names)
	data.JuryJSON, data.JuryH = escCountryVoteChart(juryRanked, names)
	data.HasCharts = data.WinnerJSON != "" || data.FavJSON != "" || data.JuryJSON != ""
	renderESCPage(w, escStatsTemplate, data)
}

// handleESCCountryJump answers GET /esc/country without a code: the jump form's
// GET lands here and is redirected to the canonical page. An empty or unknown
// code is a 404, the same answer the page itself gives.
func (s *Server) handleESCCountryJump(w http.ResponseWriter, r *http.Request) {
	if s.esc == nil {
		renderESCPage(w, escNoticeTemplate, nil)
		return
	}
	code := strings.TrimSpace(r.URL.Query().Get("country"))
	if code == "" {
		http.NotFound(w, r)
		return
	}
	countries, err := s.esc.ESCCountries(r.Context())
	if err != nil {
		http.Error(w, "failed to load esc countries", http.StatusInternalServerError)
		return
	}
	for _, c := range countries {
		if c.Code == code {
			http.Redirect(w, r, "/esc/country/"+code, http.StatusSeeOther)
			return
		}
	}
	http.NotFound(w, r)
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
		names[c.Code] = escCountryListName(c)
	}
	return names, nil
}

// escCountryListName renders a country of the name list: the Polish name, then
// the English one, then the code.
func escCountryListName(c store.ESCCountry) string {
	if c.NamePL != "" {
		return c.NamePL
	}
	if c.NameEN != "" {
		return c.NameEN
	}
	return strings.ToUpper(c.Code)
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
			Code:       e.CountryCode,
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

// escPolishPlural picks the Polish form of a counted noun: the singular for
// one, the 2-4 form for numbers ending in 2, 3 or 4 — except the teens — and
// the genitive plural everywhere else (0, 5+, 12-14).
func escPolishPlural(n int, one, few, many string) string {
	if n == 1 {
		return one
	}
	if mod10 := n % 10; mod10 >= 2 && mod10 <= 4 {
		if teens := n % 100; teens < 12 || teens > 14 {
			return few
		}
	}
	return many
}

// escSongCountLabel renders an entry count with its Polish plural form.
func escSongCountLabel(n int) string {
	return fmt.Sprintf("%d %s", n, escPolishPlural(n, "utwór", "utwory", "utworów"))
}

// escWinCountLabel renders a win count ("1 zwycięstwo", "7 zwycięstw").
func escWinCountLabel(n int) string {
	return strconv.Itoa(n) + " " + escPolishPlural(n, "zwycięstwo", "zwycięstwa", "zwycięstw")
}

// escVoteCountLabel renders a vote count with its Polish plural form, thousands
// grouped by a space ("1 234 głosy").
func escVoteCountLabel(n int) string {
	return escGroupDigits(n) + " " + escPolishPlural(n, "głos", "głosy", "głosów")
}

// escGroupDigits separates the thousands of a number by a space, the Polish
// convention for the dashboard's four-digit vote counts.
func escGroupDigits(n int) string {
	digits := strconv.Itoa(n)
	sign := ""
	if strings.HasPrefix(digits, "-") {
		sign, digits = "-", digits[1:]
	}
	var b strings.Builder
	for i := range len(digits) {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(' ')
		}
		b.WriteByte(digits[i])
	}
	return sign + b.String()
}

// renderESCPage writes a browse page.
func renderESCPage(w http.ResponseWriter, tmpl *template.Template, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	tmpl.Execute(w, data)
}
