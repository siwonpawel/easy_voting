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

// oEmbed lookup tuning: at most 8 concurrent lookups, each bounded by the
// client's ~3s per-request timeout, inside an ~8s overall budget.
const (
	oembedWorkers = 8
	oembedBudget  = 8 * time.Second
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
	// VideoTitle is the raw YouTube title (oEmbed), shown on the review step
	// together with the thumbnail so the organizer can recognise the video
	// without opening YouTube in another tab. It is never persisted.
	VideoTitle string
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
	// Countries are the suggestions offered by the review step's country
	// field, so an undetected country can be picked instead of typed free-form.
	Countries []string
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
      Sam link też zadziała — opis (kraj, rok, artysta, tytuł) jest rozpoznawany automatycznie.<br>
      Dozwolone są tylko utwory z Eurowizji: każdy wideo sprawdzamy po tytule i kanale YouTube
      (musi zawierać „Eurovision”/„Eurowizja”), a wiersze z innymi filmami są pomijane.</span>
  </label>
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
  input.cell { width: 100%; min-width: 8rem; box-sizing: border-box; }
  table.review { margin: .5rem 0 1rem; }
  /* Each song is one <tbody> of two rows: the YouTube evidence on top, the
     editable (parsed) data below. */
  tbody.song + tbody.song tr:first-child td { border-top: 3px solid #33334a; }
  tr.song-media td { border-bottom: none; }
  .song-cell { display: flex; gap: .7rem; align-items: flex-start; }
  .thumb { display: block; flex: 0 0 auto; width: 7rem; aspect-ratio: 16 / 9; object-fit: cover;
           border: 1px solid #2c2c44; border-radius: .3rem; background: #14141c; }
  .song-meta { display: grid; gap: .3rem; justify-items: start; }
  .song-meta input.cell { max-width: 9rem; }
  .video-title { margin: 0; color: #c3c3dd; font-size: .85em; }
  .field-grid { display: grid; gap: .5rem .8rem;
                grid-template-columns: repeat(auto-fit, minmax(11rem, 1fr)); }
  .field-grid label { display: grid; gap: .15rem; font-size: .85em; color: #a6a6c3; font-weight: 600; }
  .field-grid input.cell { font-weight: 400; color: #e8e8ef; }
  .song-fields .hint { display: block; margin-top: .4rem; }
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
  <p class="hint">Kraj podpowiadamy z opisu wideo — jeśli pole jest puste albo się nie zgadza,
    wpisz kilka liter i wybierz właściwy kraj z listy podpowiedzi.</p>
  <table class="review">
    {{range $i, $row := .Rows}}
    <tbody class="song">
      <tr class="song-media">
        <td>
          <div class="song-cell">
            <img class="thumb" src="https://i.ytimg.com/vi/{{$row.VideoID}}/hqdefault.jpg"
                 alt="" width="112" height="63" loading="lazy" decoding="async">
            <div class="song-meta">
              <input class="cell" readonly name="song_{{$i}}_id" value="{{$row.VideoID}}">
              <input type="hidden" name="song_{{$i}}_videotitle" value="{{$row.VideoTitle}}">
              {{if $row.VideoTitle}}
              <p class="video-title">{{$row.VideoTitle}}</p>
              {{else}}
              <p class="hint">Brak tytułu z YouTube — sprawdź film.</p>
              {{end}}
              <a href="https://youtu.be/{{$row.VideoID}}" target="_blank" rel="noopener noreferrer">YouTube ↗</a>
            </div>
          </div>
        </td>
      </tr>
      <tr class="song-fields">
        <td>
          <div class="field-grid">
            <label>Kraj
              <input class="cell" name="song_{{$i}}_country" value="{{$row.Country}}"
                     list="country-options" placeholder="wybierz kraj" autocomplete="off">
            </label>
            <label>Rok
              <input class="cell" name="song_{{$i}}_year" value="{{$row.Year}}">
            </label>
            <label>Artysta
              <input class="cell" name="song_{{$i}}_artist" value="{{$row.Artist}}">
            </label>
            <label>Tytuł
              <input class="cell" name="song_{{$i}}_title" value="{{$row.Title}}">
            </label>
          </div>
          {{range $row.Warnings}}<span class="hint">{{.}}</span>{{end}}
        </td>
      </tr>
    </tbody>
    {{end}}
  </table>
  <datalist id="country-options">
    {{range $.Countries}}<option value="{{.}}"></option>{{end}}
  </datalist>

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
	// rows/lines are parallel: the line is remembered so a row dropped by
	// the Eurovision verification can be shown with its original text.
	rows := []wizardRow{}
	lines := []string{}
	seen := map[string]bool{}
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
		rows = append(rows, row)
		lines = append(lines, line)
	}
	if len(rows) == 0 {
		renderWizardStep1(w, http.StatusBadRequest, form, "Żaden wiersz nie zawiera linku do YouTube.")
		return
	}

	// Only links to Eurovision songs are allowed: look every video up on
	// YouTube and drop the ones whose title/channel carry no Eurovision
	// marker. A video that cannot be looked up at all stays in the list
	// with an "unverified" warning, mirroring the graceful prefill.
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = rows[i].VideoID
	}
	details := s.lookupSongDetails(r.Context(), ids)
	kept := make([]wizardRow, 0, len(rows))
	for i := range rows {
		d := details[rows[i].VideoID]
		switch {
		case d.Err != nil:
			rows[i].Warnings = append(rows[i].Warnings,
				"Nie udało się pobrać szczegółów z YouTube — utwór nie został zweryfikowany; uzupełnij dane ręcznie.")
			kept = append(kept, rows[i])
		case !voting.IsEurovisionUpload(d.Title, d.Channel):
			data.Dropped = append(data.Dropped, wizardDropped{
				Line:    lines[i],
				Warning: "to nie wygląda na utwór z Eurowizji — w tytule i nazwie kanału nie ma słowa „Eurovision”/„Eurowizja”",
			})
		default:
			applySongDetails(&rows[i], d)
			kept = append(kept, rows[i])
		}
	}
	if len(kept) == 0 {
		renderWizardStep1(w, http.StatusBadRequest, form,
			"Żaden wiersz nie jest potwierdzonym utworem z Eurowizji.")
		return
	}
	data.Rows = kept
	if len(data.Dropped) > 0 {
		data.Warning = fmt.Sprintf("Pominięto %d wiersz(e) — głosowanie powstanie z %d utworu/ów poniżej.", len(data.Dropped), len(data.Rows))
	}
	// One song per (country, year) per voting: warn about a duplicate at
	// preview — after the oEmbed pass, so a country coming from the video
	// title counts too — and let the persist step reject the paste outright.
	seenCountryYear := map[string]bool{}
	for i := range data.Rows {
		row := &data.Rows[i]
		// A country that neither the pasted line nor the video title revealed
		// is picked from the suggestions instead of typed from memory.
		if row.Country == "" {
			row.Warnings = append(row.Warnings,
				"Nie rozpoznano kraju — wybierz go z listy podpowiedzi.")
			continue
		}
		if row.Year == "" {
			continue
		}
		key := countryYearKey(row.Country, row.Year)
		if seenCountryYear[key] {
			row.Warnings = append(row.Warnings,
				fmt.Sprintf("drugi utwór z krajem %s (%s) — jeden kraj może wystąpić tylko raz",
					row.Country, row.Year))
			continue
		}
		seenCountryYear[key] = true
	}
	data.Countries = voting.ContestCountries
	data.SongCount = len(data.Rows)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	wizardStep2Template.Execute(w, data)
}

// songDetails is the outcome of one oEmbed lookup: the video's channel
// name and title, or the reason the lookup failed.
type songDetails struct {
	Channel string
	Title   string
	Err     error
}

// lookupSongDetails fetches the oEmbed channel name and video title for
// every given video id (organizer-time only, once per song at creation;
// ids are de-duplicated). Lookups run with bounded concurrency inside an
// overall budget so a huge paste cannot hang the wizard; failures are
// reported per song and handled gracefully by the callers.
func (s *Server) lookupSongDetails(ctx context.Context, ids []string) map[string]songDetails {
	unique := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	out := make(map[string]songDetails, len(unique))
	if len(unique) == 0 {
		return out
	}

	budget, cancel := context.WithTimeout(ctx, oembedBudget)
	defer cancel()

	workers := oembedWorkers
	if workers > len(unique) {
		workers = len(unique)
	}
	jobs := make(chan string)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range jobs {
				// The budget bounds the whole pass; the client adds its
				// own hard per-request timeout on top.
				channel, videoTitle, err := s.oembed.SongDetails(budget, id)
				mu.Lock()
				out[id] = songDetails{Channel: channel, Title: videoTitle, Err: err}
				mu.Unlock()
			}
		}()
	}
	for _, id := range unique {
		jobs <- id
	}
	close(jobs)
	wg.Wait()
	return out
}

// applySongDetails fills a review row's empty metadata fields from one
// oEmbed lookup. Values derived from the video title's
// "Artist - Title (Country) … Year …" shape win; the channel name / raw
// title are the fallback for whatever they did not produce. Values
// already parsed from the pasted line are never overwritten (each
// assignment below only fills an empty field).
func applySongDetails(row *wizardRow, d songDetails) {
	// The raw title is shown next to the thumbnail on the review step.
	row.VideoTitle = truncateField(d.Title, maxSongFieldLength)
	artistVal, titleVal := d.Channel, d.Title
	countryVal, yearVal := "", 0
	if info, ok := voting.ParseOEmbedTitle(d.Title); ok {
		if info.Artist != "" {
			artistVal = info.Artist
		}
		if info.Title != "" {
			titleVal = info.Title
		}
		countryVal, yearVal = info.Country, info.Year
	}
	if row.Artist == "" {
		row.Artist = truncateField(artistVal, maxSongFieldLength)
	}
	if row.Title == "" {
		row.Title = truncateField(titleVal, maxSongFieldLength)
	}
	if row.Country == "" {
		row.Country = truncateField(countryVal, maxWizardCountryLength)
	}
	if row.Year == "" && yearVal != 0 {
		row.Year = strconv.Itoa(yearVal)
	}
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

	// Only links to Eurovision songs are allowed, so re-check the submitted
	// videos the same way the preview step did — the review form is a plain
	// POST and must not be able to smuggle a non-Eurovision video in. A
	// failed lookup stays graceful (the preview already warned about it),
	// but a video that is definitively not a Eurovision upload is rejected.
	ids := make([]string, len(songs))
	for i := range songs {
		ids[i] = songs[i].VideoID
	}
	details := s.lookupSongDetails(r.Context(), ids)
	for _, song := range songs {
		if d := details[song.VideoID]; d.Err == nil && !voting.IsEurovisionUpload(d.Title, d.Channel) {
			s.renderWizardStep2(w, r, http.StatusBadRequest, form,
				fmt.Sprintf("Utwór %s (%s) nie wygląda na utwór z Eurowizji — w głosowaniu mogą być tylko utwory z Eurowizji.",
					song.VideoID, song.Title))
			return
		}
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
			VideoID:    id,
			Country:    strings.TrimSpace(r.PostFormValue(prefix + "country")),
			Year:       strings.TrimSpace(r.PostFormValue(prefix + "year")),
			Artist:     strings.TrimSpace(r.PostFormValue(prefix + "artist")),
			Title:      strings.TrimSpace(r.PostFormValue(prefix + "title")),
			VideoTitle: truncateField(r.PostFormValue(prefix+"videotitle"), maxSongFieldLength),
		})
	}
	data.Countries = voting.ContestCountries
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
