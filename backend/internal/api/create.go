package api

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"easy-voting/backend/internal/store"
	"easy-voting/backend/internal/voting"
)

const maxWizardTitleLength = 200

// oEmbed prefill tuning: at most 8 concurrent lookups, each bounded by the
// client's ~3s per-request timeout, inside an ~8s overall budget.
const (
	oembedPrefillWorkers = 8
	oembedPrefillBudget  = 8 * time.Second
)

// maxSongFieldLength is the shared cap for artist/title inputs.
const maxSongFieldLength = 300

// maxWizardCountryLength is the cap for the country input.
const maxWizardCountryLength = 80

// countryYearKey identifies a canonical song record within one paste.
func countryYearKey(country, year string) string {
	return country + "|" + year
}

// wizardForm is the state of the create-voting wizard's fields.
type wizardForm struct {
	Title    string
	Videos   string
	Deadline string
	Pin      string
	Pin2     string
}

// wizardRow is one parsed song line on the review step, editable.
type wizardRow struct {
	VideoID  string
	Country  string
	Year     string
	Artist   string
	Title    string
	Warnings []string
}

// wizardDropped is a line that could not be used (no YouTube link or a
// duplicate id); it is shown on the review step but never persisted.
type wizardDropped struct {
	Line    string
	Warning string
}

// wizardData drives all three wizard templates.
type wizardData struct {
	Form      wizardForm
	Error     string
	Rows      []wizardRow
	Dropped   []wizardDropped
	Warning   string // summary line about dropped lines
	SongCount int
}

// successData drives the final page after a voting is persisted.
type successData struct {
	Title      string
	Code       string
	StatsLink  string
	VotingLink string
}

var wizardStep1Template = template.Must(template.New("create1").Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Nowe głosowanie — Easy Voting</title>
<style>` + panelStyle + `
  form.wizard { display: grid; gap: .7rem; max-width: 40rem; margin-top: .5rem; }
  textarea { font-family: ui-monospace, monospace; font-size: .85em; }
  .esc-picker { display: grid; gap: .35rem; }
  .esc-picker .esc-title { font-weight: 600; }
  .esc-results { display: grid; gap: .25rem; }
  .esc-results:empty { display: none; }
  .esc-hit { display: block; width: 100%; text-align: left; background: #1d1d29;
             border: 1px solid #2c2c44; border-radius: .3rem; padding: .35rem .5rem;
             font: inherit; color: #e8e8ef; cursor: pointer; }
  .esc-hit:hover, .esc-hit:focus { background: #2c2c44; }
  .esc-hit[disabled] { color: #7a7a94; cursor: not-allowed; }
  .esc-hit[disabled]:hover { background: #1d1d29; }
  .esc-meta { color: #a6a6c3; font-size: .8em; }
</style>
</head>
<body>
<h1>Nowe głosowanie</h1>
<p class="hint">Krok 1 z 3 — wklej utwory, ustaw PIN statystyk, a potem sprawdź rozpoznane dane.</p>
{{if .Error}}<p class="error">{{.Error}}</p>{{end}}
<section>
<form class="wizard" method="post" action="/create/preview">
  <label>Tytuł
    <input type="text" name="title" maxlength="200" required value="{{.Form.Title}}">
  </label>
  <label>Filmy
    <textarea name="videos" rows="8" required placeholder="https://www.youtube.com/watch?v=…&#10;Polska 2025 - Justyna Steczkowska - GAJA eg5RtEX1zJ0">{{.Form.Videos}}</textarea>
    <span class="hint">Jeden utwór na linię: opcjonalny opis + link YouTube, np.<br>
      <code>1. Armenia 2014 - Aram MP3 "Not Alone" https://www.youtube.com/watch?v=…</code><br>
      <code>Polska 2025 - Justyna Steczkowska - GAJA eg5RtEX1zJ0</code><br>
      Sam link też zadziała — opis (kraj, rok, artysta, tytuł) jest rozpoznawany automatycznie.</span>
  </label>
  <div class="esc-picker">
    <span class="esc-title">Dodaj utwory z Eurowizji</span>
    <span class="hint">Wpisz np. Polska 2023 albo wykonawcę — i wybierz z listy.</span>
    <input type="search" id="esc-query" autocomplete="off" placeholder="np. Polska 2023"
           aria-label="Szukaj utworów Eurowizji" aria-controls="esc-results" aria-expanded="false">
    <div id="esc-results" class="esc-results" role="listbox" aria-label="Wyniki wyszukiwania"></div>
  </div>
  <label>Deadline (opcjonalnie)
    <input type="datetime-local" name="deadline" value="{{.Form.Deadline}}">
    <span class="hint">Po tym terminie głosy w tym głosowaniu będą odrzucane.</span>
  </label>
  <label>PIN do statystyk (4–8 cyfr)
    <input type="password" name="pin" required value="{{.Form.Pin}}">
    <span class="hint">Statystyki tego głosowania będą dostępne tylko po podaniu PIN-u.</span>
  </label>
  <label>Powtórz PIN
    <input type="password" name="pin2" required value="{{.Form.Pin2}}">
  </label>
  <div><button type="submit">Dalej — sprawdź utwory</button></div>
</form>
</section>

<script>
// ESC picker: progressive enhancement only. Without JS the search field is a
// plain, nameless input that never submits and never blocks the wizard.
(function () {
  var input = document.getElementById('esc-query');
  var box = document.getElementById('esc-results');
  var textarea = input && input.form ? input.form.querySelector('textarea[name="videos"]') : null;
  if (!input || !box || !textarea) { return; }
  var timer = null;
  var requestId = 0;

  function hide() {
    box.textContent = '';
    input.setAttribute('aria-expanded', 'false');
  }

  function placeInfo(hit) {
    if (hit.place_final !== null && hit.place_final !== undefined) {
      var points = hit.points_final === null || hit.points_final === undefined ? 0 : hit.points_final;
      return '(' + hit.place_final + '. miejsce w finale, ' + points + ' pkt)';
    }
    if (hit.place_sf !== null && hit.place_sf !== undefined) {
      return '(' + hit.place_sf + '. miejsce w półfinale)';
    }
    return '(bez wyników)';
  }

  function addLine(hit) {
    var line = hit.country + ' ' + hit.year + ' - ' + hit.performer + ' - ' + hit.song + ' ' + hit.youtube_url;
    var value = textarea.value;
    if (value !== '' && value.charAt(value.length - 1) !== '\n') { value += '\n'; }
    textarea.value = value + line + '\n';
    hide();
    input.value = '';
    textarea.focus();
  }

  function render(hits) {
    hide();
    if (!hits || !hits.length) { return; }
    hits.forEach(function (hit) {
      var button = document.createElement('button');
      button.type = 'button';
      button.setAttribute('role', 'option');
      button.className = 'esc-hit';
      button.textContent = hit.country + ' ' + hit.year + ' — ' + hit.performer + ' – ' + hit.song + ' ';
      var meta = document.createElement('span');
      meta.className = 'esc-meta';
      meta.textContent = placeInfo(hit) + (hit.has_youtube ? '' : ' (brak linku YouTube)');
      button.appendChild(meta);
      if (hit.has_youtube) {
        button.addEventListener('click', function () { addLine(hit); });
      } else {
        button.disabled = true;
        button.setAttribute('aria-disabled', 'true');
      }
      box.appendChild(button);
    });
    input.setAttribute('aria-expanded', 'true');
  }

  function search(value) {
    requestId += 1;
    var id = requestId;
    fetch('/api/esc/search?q=' + encodeURIComponent(value) + '&limit=20')
      .then(function (resp) { return resp.ok ? resp.json() : []; })
      .then(function (hits) { if (id === requestId) { render(hits); } })
      .catch(function () { if (id === requestId) { hide(); } });
  }

  input.addEventListener('input', function () {
    var value = input.value.trim();
    if (timer) { window.clearTimeout(timer); }
    if (value === '') { hide(); return; }
    timer = window.setTimeout(function () { search(value); }, 300);
  });
  input.addEventListener('keydown', function (event) {
    if (event.key === 'Escape') { hide(); }
  });
  document.addEventListener('click', function (event) {
    if (event.target !== input && !box.contains(event.target)) { hide(); }
  });
})();
</script>
</body>
</html>
`))

var wizardStep2Template = template.Must(template.New("create2").Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Sprawdź utwory — Easy Voting</title>
<style>` + panelStyle + `
  input.cell { width: 100%; box-sizing: border-box; }
  .actions { display: flex; gap: .6rem; margin-top: 1rem; }
</style>
</head>
<body>
<h1>Sprawdź utwory</h1>
<p class="hint">Krok 2 z 3 — popraw rozpoznane dane, jeśli trzeba, i zapisz.</p>
{{if .Error}}<p class="error">{{.Error}}</p>{{end}}
{{if .Warning}}<p class="warn">{{.Warning}}</p>{{end}}

<p>Tytuł: <b>{{.Form.Title}}</b> · Deadline: {{if .Form.Deadline}}{{.Form.Deadline}}{{else}}—{{end}}</p>
<section>
<form method="post">
  <input type="hidden" name="title" value="{{.Form.Title}}">
  <input type="hidden" name="videos" value="{{.Form.Videos}}">
  <input type="hidden" name="deadline" value="{{.Form.Deadline}}">
  <input type="hidden" name="pin" value="{{.Form.Pin}}">
  <input type="hidden" name="pin2" value="{{.Form.Pin2}}">
  <input type="hidden" name="songcount" value="{{.SongCount}}">

  <h3>Utwory ({{.SongCount}})</h3>
  <table>
    <thead>
      <tr><th>YouTube ID</th><th>Kraj</th><th>Rok</th><th>Artysta</th><th>Tytuł</th><th>Uwagi</th></tr>
    </thead>
    <tbody>
      {{range $i, $row := .Rows}}
      <tr>
        <td class="nowrap"><input class="cell" readonly name="song_{{$i}}_id" value="{{$row.VideoID}}">
          <a href="https://youtu.be/{{$row.VideoID}}">YouTube</a></td>
        <td><input class="cell" name="song_{{$i}}_country" value="{{$row.Country}}"></td>
        <td><input class="cell" name="song_{{$i}}_year" value="{{$row.Year}}"></td>
        <td><input class="cell" name="song_{{$i}}_artist" value="{{$row.Artist}}"></td>
        <td><input class="cell" name="song_{{$i}}_title" value="{{$row.Title}}"></td>
        <td>{{range $row.Warnings}}<span class="hint">{{.}}</span>{{end}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>

  {{if .Dropped}}
  <h3>Pominięte wiersze</h3>
  <ul>
    {{range .Dropped}}<li class="hint"><code>{{.Line}}</code> — {{.Warning}}</li>{{end}}
  </ul>
  {{end}}

  <div class="actions">
    <button type="submit" formaction="/create">Wróć do edycji</button>
    <button type="submit" formaction="/create/persist">Zapisz głosowanie</button>
  </div>
</form>
</section>
</body>
</html>
`))

var wizardSuccessTemplate = template.Must(template.New("create3").Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Głosowanie utworzone — Easy Voting</title>
<style>` + panelStyle + `
  .bigcode { font-size: 2.2rem; font-weight: 700; color: #ffd76e; letter-spacing: .08em; }
</style>
</head>
<body>
<h1>Głosowanie utworzone!</h1>
<p class="hint">Krok 3 z 3 — gotowe. Zapisz te linki.</p>
<section>
  <h3>Kod</h3>
  <p class="bigcode">{{.Code}}</p>
  <h3>Link do głosowania (prześlij głosującym)</h3>
  <p><code>{{.VotingLink}}</code></p>
  <p class="hint">Głosujący nie potrzebują żadnego logowania — wystarczy ten link.</p>
  <h3>Statystyki (tylko dla Ciebie)</h3>
  <p><code>{{.StatsLink}}</code></p>
  <p class="hint">Panel statystyk wymaga PIN-u (w polu loginu wpisz cokolwiek, hasłem jest PIN).</p>
</section>
</body>
</html>
`))

// --- handlers ------------------------------------------------------------------

// handleCreatePage renders step 1 of the wizard.
func (s *Server) handleCreatePage(w http.ResponseWriter, r *http.Request) {
	renderWizardStep1(w, http.StatusOK, wizardForm{}, "")
}

// handleCreateBack returns from the review step to step 1, values kept.
func (s *Server) handleCreateBack(w http.ResponseWriter, r *http.Request) {
	form, errMsg := wizardFormFromRequest(r)
	if errMsg != "" {
		renderWizardStep1(w, http.StatusBadRequest, wizardForm{}, errMsg)
		return
	}
	renderWizardStep1(w, http.StatusOK, form, "")
}

// handleCreatePreview parses the pasted lines and renders the review step.
func (s *Server) handleCreatePreview(w http.ResponseWriter, r *http.Request) {
	form, errMsg := wizardFormFromRequest(r)
	if errMsg != "" {
		renderWizardStep1(w, http.StatusBadRequest, form, errMsg)
		return
	}

	data := wizardData{Form: form, Rows: []wizardRow{}, Dropped: []wizardDropped{}}
	seen := map[string]bool{}
	seenCountryYear := map[string]bool{}
	for i, rawLine := range strings.Split(form.Videos, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		parsed := voting.ParseSongLine(line)
		if parsed.VideoID == "" {
			data.Dropped = append(data.Dropped, wizardDropped{Line: line, Warning: "brak linku do YouTube"})
			continue
		}
		if seen[parsed.VideoID] {
			data.Dropped = append(data.Dropped, wizardDropped{Line: line, Warning: "duplikat utworu " + parsed.VideoID})
			continue
		}
		seen[parsed.VideoID] = true
		row := wizardRow{VideoID: parsed.VideoID, Country: parsed.Country, Artist: parsed.Artist, Title: parsed.Title}
		if parsed.Year != 0 {
			row.Year = strconv.Itoa(parsed.Year)
		}
		for _, warn := range parsed.Warnings {
			row.Warnings = append(row.Warnings, fmt.Sprintf("wiersz %d: %s", i+1, warn))
		}
		// One song per (country, year) per voting: warn at preview, the
		// persist step rejects the paste outright if still duplicated.
		if row.Country != "" && row.Year != "" {
			key := countryYearKey(row.Country, row.Year)
			if seenCountryYear[key] {
				row.Warnings = append(row.Warnings,
					fmt.Sprintf("drugi utwór z krajem %s (%s) — jeden kraj może wystąpić tylko raz",
						row.Country, row.Year))
			} else {
				seenCountryYear[key] = true
			}
		}
		data.Rows = append(data.Rows, row)
	}
	if len(data.Rows) == 0 {
		renderWizardStep1(w, http.StatusBadRequest, form, "Żaden wiersz nie zawiera linku do YouTube.")
		return
	}
	if len(data.Dropped) > 0 {
		data.Warning = fmt.Sprintf("Pominięto %d wiersz(e) — głosowanie powstanie z %d utworu/ów poniżej.", len(data.Dropped), len(data.Rows))
	}
	s.prefillSongDetails(r.Context(), data.Rows)
	data.SongCount = len(data.Rows)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	wizardStep2Template.Execute(w, data)
}

// prefillSongDetails fills the artist/title fields of the review rows from
// YouTube's public oEmbed endpoint (organizer-time only, once per song at
// creation). Parsed values are never overwritten; rows whose fields are
// already complete are not fetched at all. Lookups run with bounded
// concurrency inside an overall budget so a huge paste cannot hang the
// preview; failures are graceful — the fields stay empty and the row gets
// a warning asking the organizer to fill them in by hand.
func (s *Server) prefillSongDetails(ctx context.Context, rows []wizardRow) {
	needed := 0
	for i := range rows {
		if rows[i].Artist == "" || rows[i].Title == "" {
			needed++
		}
	}
	if needed == 0 {
		return
	}

	budget, cancel := context.WithTimeout(ctx, oembedPrefillBudget)
	defer cancel()

	workers := oembedPrefillWorkers
	if workers > needed {
		workers = needed
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				// The budget bounds the whole prefill; the client adds its
				// own hard per-request timeout on top.
				author, videoTitle, err := s.oembed.SongDetails(budget, rows[i].VideoID)
				if err != nil {
					rows[i].Warnings = append(rows[i].Warnings,
						"Nie udało się pobrać szczegółów z YouTube — uzupełnij ręcznie.")
					continue
				}
				// Prefer values derived from the video title's
				// "Artist - Title (Country) … Year …" shape; fall back to
				// the channel name / raw title for whatever it did not
				// produce. Line-parsed values are never touched (each
				// assignment below only fills empty fields).
				artistVal, titleVal := author, videoTitle
				countryVal, yearVal := "", 0
				if info, ok := voting.ParseOEmbedTitle(videoTitle); ok {
					if info.Artist != "" {
						artistVal = info.Artist
					}
					if info.Title != "" {
						titleVal = info.Title
					}
					countryVal, yearVal = info.Country, info.Year
				}
				if rows[i].Artist == "" {
					rows[i].Artist = truncateField(artistVal, maxSongFieldLength)
				}
				if rows[i].Title == "" {
					rows[i].Title = truncateField(titleVal, maxSongFieldLength)
				}
				if rows[i].Country == "" {
					rows[i].Country = truncateField(countryVal, maxWizardCountryLength)
				}
				if rows[i].Year == "" && yearVal != 0 {
					rows[i].Year = strconv.Itoa(yearVal)
				}
			}
		}()
	}
	for i := range rows {
		if rows[i].Artist == "" || rows[i].Title == "" {
			jobs <- i
		}
	}
	close(jobs)
	wg.Wait()
}

// handleCreatePersist validates the reviewed rows and stores the voting.
func (s *Server) handleCreatePersist(w http.ResponseWriter, r *http.Request) {
	form, errMsg := wizardFormFromRequest(r)
	if errMsg != "" {
		renderWizardStep1(w, http.StatusBadRequest, form, errMsg)
		return
	}

	count, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("songcount")))
	if err != nil || count < 1 || count > 1000 {
		renderWizardStep1(w, http.StatusBadRequest, form, "Nieprawidłowa lista utworów.")
		return
	}
	songs := make([]store.NewSong, 0, count)
	seen := map[string]bool{}
	seenCountryYear := map[string]bool{}
	for i := 0; i < count; i++ {
		prefix := "song_" + strconv.Itoa(i) + "_"
		id := strings.TrimSpace(r.PostFormValue(prefix + "id"))
		if !voting.ValidSongID(id) {
			s.renderWizardStep2(w, r, http.StatusBadRequest, form, "Nieprawidłowy identyfikator utworu: "+id)
			return
		}
		if seen[id] {
			s.renderWizardStep2(w, r, http.StatusBadRequest, form, "Duplikat utworu: "+id)
			return
		}
		seen[id] = true
		year := 0
		if raw := strings.TrimSpace(r.PostFormValue(prefix + "year")); raw != "" {
			if y, err := strconv.Atoi(raw); err == nil && y >= 1950 && y <= 2100 {
				year = y
			}
		}
		country := truncateField(r.PostFormValue(prefix+"country"), maxWizardCountryLength)
		// One song per (country, year) per voting.
		if country != "" && year != 0 {
			key := countryYearKey(country, strconv.Itoa(year))
			if seenCountryYear[key] {
				s.renderWizardStep2(w, r, http.StatusBadRequest, form,
					fmt.Sprintf("Duplikat kraju i roku: %s (%d) — w jednym głosowaniu może być tylko jeden utwór na kraj i rok.", country, year))
				return
			}
			seenCountryYear[key] = true
		}
		songs = append(songs, store.NewSong{
			VideoID: id,
			Country: country,
			Year:    year,
			Artist:  truncateField(r.PostFormValue(prefix+"artist"), 300),
			Title:   truncateField(r.PostFormValue(prefix+"title"), 300),
		})
	}
	deadline, err := parseDeadline(form.Deadline)
	if err != nil {
		renderWizardStep1(w, http.StatusBadRequest, form, "Nieprawidłowy format terminu.")
		return
	}

	pinHash, err := bcrypt.GenerateFromPassword([]byte(form.Pin), 10)
	if err != nil {
		http.Error(w, "failed to hash pin", http.StatusInternalServerError)
		return
	}
	v, err := s.store.CreateVotingWithSongs(r.Context(), form.Title, songs, string(pinHash), deadline)
	if err != nil {
		http.Error(w, "failed to create voting", http.StatusInternalServerError)
		return
	}

	base := s.publicBaseURL(r)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	wizardSuccessTemplate.Execute(w, successData{
		Title:      v.Title,
		Code:       v.Code,
		StatsLink:  base + "/stats/" + v.Code,
		VotingLink: base + "/v/" + v.Code,
	})
}

// renderWizardStep2 re-renders the review step with an error, rebuilding
// the rows from the submitted form fields.
func (s *Server) renderWizardStep2(w http.ResponseWriter, r *http.Request, status int, form wizardForm, errMsg string) {
	count, _ := strconv.Atoi(strings.TrimSpace(r.PostFormValue("songcount")))
	data := wizardData{Form: form, Error: errMsg, Rows: []wizardRow{}, Dropped: []wizardDropped{}, SongCount: 0}
	for i := 0; i < count; i++ {
		prefix := "song_" + strconv.Itoa(i) + "_"
		id := strings.TrimSpace(r.PostFormValue(prefix + "id"))
		if id == "" {
			continue
		}
		data.Rows = append(data.Rows, wizardRow{
			VideoID: id,
			Country: strings.TrimSpace(r.PostFormValue(prefix + "country")),
			Year:    strings.TrimSpace(r.PostFormValue(prefix + "year")),
			Artist:  strings.TrimSpace(r.PostFormValue(prefix + "artist")),
			Title:   strings.TrimSpace(r.PostFormValue(prefix + "title")),
		})
	}
	data.SongCount = len(data.Rows)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	wizardStep2Template.Execute(w, data)
}

func renderWizardStep1(w http.ResponseWriter, status int, form wizardForm, errMsg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	wizardStep1Template.Execute(w, wizardData{Form: form, Error: errMsg})
}

// wizardFormFromRequest reads the wizard fields and validates the basics
// (title, PIN pair, deadline). An empty message means the form is valid.
func wizardFormFromRequest(r *http.Request) (wizardForm, string) {
	form := wizardForm{
		Title:    strings.TrimSpace(r.PostFormValue("title")),
		Videos:   r.PostFormValue("videos"),
		Deadline: strings.TrimSpace(r.PostFormValue("deadline")),
		Pin:      r.PostFormValue("pin"),
		Pin2:     r.PostFormValue("pin2"),
	}
	if form.Title == "" {
		return form, "Podaj tytuł głosowania."
	}
	if utf8.RuneCountInString(form.Title) > maxWizardTitleLength {
		return form, "Tytuł może mieć co najwyżej 200 znaków."
	}
	if !pinPattern.MatchString(form.Pin) {
		return form, "PIN musi mieć od 4 do 8 cyfr."
	}
	if form.Pin != form.Pin2 {
		return form, "PIN-y nie są identyczne."
	}
	if _, err := parseDeadline(form.Deadline); err != nil {
		return form, "Nieprawidłowy format terminu."
	}
	return form, ""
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

// truncateField trims a manually edited wizard field to its length limit.
func truncateField(s string, max int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
