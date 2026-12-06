package api

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"regexp"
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

// wizardForm is the state of the create-voting wizard's fields. Deadline and
// Start are the combined "2006-01-02T15:04" values the wizard round-trips
// between its steps; DeadlineDate/DeadlineTime and StartDate/StartTime are
// their 24-hour halves, which step 1 edits (see deadline.go). Creator and
// CreatorPin are the optional account the new voting belongs to.
type wizardForm struct {
	Title        string
	Videos       string
	Deadline     string
	DeadlineDate string
	DeadlineTime string
	Start        string
	StartDate    string
	StartTime    string
	Creator      string
	CreatorPin   string
	Pin          string
	Pin2         string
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
	// Deadline and Start are the 24-hour date + time pairs of step 1,
	// prefilled from the form.
	Deadline deadlineFields
	Start    deadlineFields
	// CopyFrom is the code of the voting whose songs were prefilled
	// (GET /create?from=<code>), "" for a blank wizard.
	CopyFrom string
	// Creator is the account the browser is logged in with (the same cookie
	// /me reads). When it is set the wizard names the creator itself and asks
	// for no username + PIN at all.
	Creator string
	// CreatorName is that account's display name, falling back to the username.
	CreatorName string
	// CreatorNote is a Polish line about the creator, e.g. after a login or a
	// registration made from this page.
	CreatorNote string
}

// successData drives the final page after a voting is persisted.
type successData struct {
	Title      string
	Code       string
	StatsLink  string
	VotingLink string
}

var wizardStep1Template = template.Must(template.New("create1").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Nowe głosowanie — Easy Voting</title>
{{metaTags "Nowe głosowanie" "Utwórz głosowanie na piosenki: wklej linki z YouTube, ustaw PIN i termin, a potem wyślij link głosującym." ""}}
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
  .mode-switch { border: 1px solid #2c2c44; border-radius: .4rem; padding: .45rem .8rem .6rem;
                 display: grid; gap: .3rem; margin: 0; }
  .mode-switch legend { padding: 0 .3rem; font-weight: 600; }
  .mode-switch label { display: inline-flex; align-items: center; gap: .4rem; font-weight: 600; }
  .mode-panel { display: grid; gap: .7rem; }
  .mode-panel[hidden] { display: none; }
  .creator-actions { display: flex; gap: .6rem; flex-wrap: wrap; }
  /* The date shortcuts under the start and deadline fields: "Teraz" and
     "+N dni" save typing the same values by hand. */
  .deadline-quick { display: flex; gap: .4rem; flex-wrap: wrap; align-items: center; }
  .deadline-quick .hint { flex: 1 1 12rem; }
  button.quick { background: #242438; color: #e8e8ef; border: 1px solid #3a3a58;
                 border-radius: .3rem; padding: .15rem .55rem; font: inherit;
                 font-size: .85em; cursor: pointer; }
  button.quick:hover, button.quick:focus-visible { background: #37375a; }
  /* The logged-in replacement of the creator fieldset: one line naming the
     account, plus the way out of the session. */
  .creator-session { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem;
                     margin: .2rem 0; font-size: .85em; color: #a6a6c3; }
  .creator-session b { color: #e8e8ef; }
  .esc-builder .esc-list-head { display: flex; justify-content: space-between; align-items: baseline;
                                gap: .5rem; }
  .esc-list { list-style: none; display: grid; gap: .25rem; margin: 0; padding: 0; }
  .esc-row { display: flex; justify-content: space-between; align-items: center; gap: .5rem;
             background: #14141c; border: 1px solid #2c2c44; border-radius: .3rem;
             padding: .3rem .5rem; font-weight: 400; cursor: grab; }
  .esc-row.is-dragging { opacity: .45; cursor: grabbing; }
  .esc-row.is-drop-target { border-color: #6c6cb0; box-shadow: inset 0 2px 0 #6c6cb0; }
  .esc-remove { background: transparent; border: 1px solid #7a2e2e; color: #ffb3b3;
                padding: .1rem .45rem; font-size: .85em; }
  .esc-remove:hover { background: #4a1d1d; }
</style>
<noscript><style>
  /* Bez JavaScriptu tryb Eurowizja tylko informuje, że wymaga JavaScriptu;
     builder (szukanie + lista) zostaje ukryty, a radio jest nieszkodliwe. */
  #esc-builder[hidden] { display: block; }
  #esc-builder .esc-builder-ui { display: none; }
</style></noscript>
</head>
<body>
` + siteHeader + `
<h1>Nowe głosowanie</h1>
<p class="hint">Krok 1 z 3 — wybierz tryb, dodaj utwory, ustaw PIN statystyk, a potem sprawdź rozpoznane dane.</p>
{{if .Error}}<p class="error">{{.Error}}</p>{{end}}
{{if .CopyFrom}}<p class="hint">Utwory skopiowane z głosowania <code>{{.CopyFrom}}</code> — popraw listę,
  ustaw nowy tytuł, PIN i termin, a potem zapisz to jako nowe głosowanie (dostanie własny kod).</p>{{end}}
<section>
<form class="wizard" method="post" action="/create/preview">
  <fieldset class="mode-switch">
    <legend>Tryb tworzenia</legend>
    <label><input type="radio" id="mode-custom" checked> Zwykłe</label>
    <label><input type="radio" id="mode-esc"> Eurowizja</label>
    <span class="hint">Zwykłe: wklej dowolną listę filmów. Eurowizja: zbuduj listę z zarejestrowanych
      utworów eurowizyjnych (tylko te z linkiem YouTube).</span>
  </fieldset>
  <label>Tytuł
    <input type="text" name="title" maxlength="200" required value="{{.Form.Title}}">
  </label>
  <div id="custom-fields" class="mode-panel">
    <label>Filmy
      <textarea name="videos" rows="8" required placeholder="https://www.youtube.com/watch?v=…&#10;Polska 2025 - Justyna Steczkowska - GAJA eg5RtEX1zJ0">{{.Form.Videos}}</textarea>
      <span class="hint">Jeden utwór na linię: opcjonalny opis + link YouTube, np.<br>
        <code>1. Armenia 2014 - Aram MP3 "Not Alone" https://www.youtube.com/watch?v=…</code><br>
        <code>Polska 2025 - Justyna Steczkowska - GAJA eg5RtEX1zJ0</code><br>
        Sam link też zadziała — opis (kraj, rok, artysta, tytuł) jest rozpoznawany automatycznie.<br>
        Dozwolone są tylko utwory z Eurowizji: każdy wideo sprawdzamy po tytule i kanale YouTube
        (musi zawierać „Eurovision”/„Eurowizja”), a wiersze z innymi filmami są pomijane.</span>
    </label>
    <div class="esc-picker">
      <span class="esc-title">Dodaj utwory z Eurowizji</span>
      <span class="hint">Wpisz np. Polska 2023 albo wykonawcę — i wybierz z listy.</span>
      <input type="search" id="esc-query" autocomplete="off" placeholder="np. Polska 2023"
             aria-label="Szukaj utworów Eurowizji" aria-controls="esc-results" aria-expanded="false">
      <div id="esc-results" class="esc-results" role="listbox" aria-label="Wyniki wyszukiwania"></div>
    </div>
  </div>
  <div id="esc-builder" class="mode-panel esc-builder" hidden>
    <noscript><p class="hint">Tryb Eurowizja wymaga JavaScriptu — użyj trybu zwykłego.</p></noscript>
    <div class="esc-builder-ui">
      <span class="esc-title">Dodaj utwory z Eurowizji</span>
      <span class="hint">Wpisz np. Polska 2023 albo wykonawcę — i dodaj utwór z listy.
        Utwory spoza Eurowizji dodasz w trybie zwykłym.</span>
      <input type="search" id="esc-mode-query" autocomplete="off" placeholder="np. Polska 2023"
             aria-label="Szukaj utworów Eurowizji" aria-controls="esc-mode-results" aria-expanded="false">
      <div id="esc-mode-results" class="esc-results" role="listbox" aria-label="Wyniki wyszukiwania"></div>
      <p class="error" id="esc-mode-error" hidden>Dodaj co najmniej jeden utwór</p>
      <p class="hint" id="esc-mode-notice" role="status" hidden></p>
      <div class="esc-list-head">
        <span class="esc-title">Lista utworów</span>
        <span class="hint" id="esc-mode-count">0 utworów</span>
      </div>
      <span class="hint">Przeciągnij wiersz w górę lub w dół, aby zmienić kolejność utworów.</span>
      <ul id="esc-mode-list" class="esc-list" aria-label="Utwory w głosowaniu"></ul>
    </div>
  </div>
  <fieldset class="deadline">
    <legend>Rozpoczęcie głosowania (opcjonalnie)</legend>
    <div class="deadline-fields">
      <label>Data
        <input type="date" name="start_date" value="{{.Start.Date}}" id="start-date">
      </label>
      <label>Godzina (24h)
        <select name="start_time" id="start-time">
          <option value="">—</option>
          {{range .Start.Times}}<option value="{{.Value}}"{{if .Selected}} selected{{end}}>{{.Value}}</option>{{end}}
        </select>
      </label>
    </div>
    <div class="deadline-quick">
      <button type="button" class="quick" id="start-now">Teraz</button>
      <button type="button" class="quick" id="start-reset">Wyczyść</button>
      <span class="hint">„Teraz” wpisuje bieżącą datę i obecną godzinę (w dół do 15 minut), więc
        głosowanie startuje od razu. „Wyczyść” opróżnia oba pola — puste też znaczą start od razu.</span>
    </div>
    <span class="hint">Przed tą chwilą głosowanie jest niewidoczne dla głosujących i nie przyjmuje głosów —
      zobaczysz je w swoim panelu „Utworzone głosowania”. Bez daty głosowanie startuje od razu.</span>
  </fieldset>
  <fieldset class="deadline">
    <legend>Termin głosowania (opcjonalnie)</legend>
    <div class="deadline-fields">
      <label>Data
        <input type="date" name="deadline_date" value="{{.Deadline.Date}}" id="deadline-date">
      </label>
      <label>Godzina (24h)
        <select name="deadline_time" id="deadline-time">
          <option value="">—</option>
          {{range .Deadline.Times}}<option value="{{.Value}}"{{if .Selected}} selected{{end}}>{{.Value}}</option>{{end}}
        </select>
      </label>
    </div>
    <div class="deadline-quick">
      <button type="button" class="quick" id="deadline-reset">Wyczyść</button>
      <button type="button" class="quick" id="deadline-plus-1" data-add-days="1">+1 dzień</button>
      <button type="button" class="quick" id="deadline-plus-2" data-add-days="2">+2 dni</button>
      <button type="button" class="quick" id="deadline-plus-7" data-add-days="7">+7 dni</button>
      <span class="hint">Skrót liczy od daty rozpoczęcia (a gdy jej nie ma — od dziś) i zachowuje
        wybraną godzinę; bez godziny bierze obecną. „Wyczyść” usuwa termin — głosowanie trwa
        wtedy do usunięcia.</span>
    </div>
    <span class="hint">Po tym terminie głosy w tym głosowaniu będą odrzucane. Godzina jest 24-godzinna
      (00:00–23:45); bez terminu głosowanie trwa do usunięcia.</span>
  </fieldset>
  <label>PIN do statystyk (4–8 cyfr)
    <input type="password" name="pin" required value="{{.Form.Pin}}">
    <span class="hint">Statystyki tego głosowania będą dostępne tylko po podaniu PIN-u.</span>
  </label>
  <label>Powtórz PIN
    <input type="password" name="pin2" required value="{{.Form.Pin2}}">
  </label>
  {{if .CreatorNote}}<p class="ok">{{.CreatorNote}}</p>{{end}}
  {{if .Creator}}
  {{/* Logged in: the account is the creator, so nothing about it is asked — the
       same rule as the send dialog, which hides its whole account block and
       leaves one line saying where the vote lands. */}}
  <p class="creator-session">
    <span>To głosowanie zapisze się na koncie
      <b>{{.CreatorName}}</b>{{if ne .CreatorName .Creator}} ({{.Creator}}){{end}} — PIN nie jest potrzebny,
      bo jesteś zalogowany. Znajdziesz je na stronie „Twoje głosowania”, na liście
      „Utworzone głosowania”.</span>
    <button class="quick" type="submit" formaction="/create" name="action" value="logout" formnovalidate>Wyloguj</button>
  </p>
  {{else}}
  <fieldset class="deadline">
    <legend>Twórca (opcjonalnie)</legend>
      <div class="deadline-fields">
        <label>Nazwa użytkownika
          <input type="text" name="creator" maxlength="64" value="{{.Form.Creator}}"
            autocomplete="username" spellcheck="false">
        </label>
        <label>PIN
          <input type="password" name="creator_pin" maxlength="8" value="{{.Form.CreatorPin}}"
            inputmode="numeric" autocomplete="current-password">
        </label>
      </div>
      <div class="creator-actions">
        <button type="submit" formaction="/create" name="action" value="login" formnovalidate>Zaloguj</button>
        <button type="submit" formaction="/create" name="action" value="register" formnovalidate>Utwórz konto</button>
      </div>
      <span class="hint">Zaloguj się albo utwórz konto, a głosowanie zapisze się na Twoim koncie — sesja
        obejmuje całą przeglądarkę i trwa do wylogowania. Oba pola puste = głosowanie bez twórcy.</span>
  </fieldset>
  {{end}}
  <div><button type="submit">Dalej — sprawdź utwory</button></div>
</form>
</section>

<script>
// Wizard step 1: the two creation modes and the ESC search, progressive
// enhancement only. Without JS the search fields stay plain, nameless inputs
// that never submit, the radios do nothing and the wizard works as before.
(function () {
  'use strict';

  // --- shared helpers -------------------------------------------------------

  // appendLine appends one song line to the real Filmy textarea.
  function appendLine(textarea, line) {
    var value = textarea.value;
    if (value !== '' && value.charAt(value.length - 1) !== '\n') { value += '\n'; }
    textarea.value = value + line + '\n';
  }

  // escLine is the canonical line of an ESC entry, in the same shape the bulk
  // paste uses: "Kraj Rok - wykonawca - tytuł <youtube_url>".
  function escLine(hit) {
    return hit.country + ' ' + hit.year + ' - ' + hit.performer + ' - ' + hit.song + ' ' + hit.youtube_url;
  }

  function hitLabel(hit) {
    return hit.country + ' ' + hit.year + ' — ' + hit.performer + ' – ' + hit.song;
  }

  function noYouTube(hit) {
    return hit.has_youtube ? '' : ' (brak linku YouTube)';
  }

  // makeSearcher returns a function(query) that fetches the ESC search and
  // drops the response of any query that a newer one has superseded.
  function makeSearcher(onHits, onFail) {
    var requestId = 0;
    return function (value) {
      requestId += 1;
      var id = requestId;
      fetch('/api/esc/search?q=' + encodeURIComponent(value) + '&limit=20')
        .then(function (resp) { return resp.ok ? resp.json() : []; })
        .then(function (hits) { if (id === requestId) { onHits(hits); } })
        .catch(function () { if (id === requestId) { onFail(); } });
    };
  }

  // searchBox wires a debounced search input; an emptied field reports ''.
  function searchBox(input, delay, onValue) {
    var timer = null;
    input.addEventListener('input', function () {
      var value = input.value.trim();
      if (timer) { window.clearTimeout(timer); }
      if (value === '') { onValue(''); return; }
      timer = window.setTimeout(function () { onValue(value); }, delay);
    });
    input.addEventListener('keydown', function (event) {
      if (event.key === 'Escape') { onValue(''); }
    });
  }

  // hitButton renders one suggestion; entries without a YouTube link are
  // disabled and say so, while an empty meta text adds no line at all.
  function hitButton(hit, metaText, onPick) {
    var button = document.createElement('button');
    button.type = 'button';
    button.setAttribute('role', 'option');
    button.className = 'esc-hit';
    button.textContent = hitLabel(hit) + ' ';
    if (metaText !== '') {
      var meta = document.createElement('span');
      meta.className = 'esc-meta';
      meta.textContent = metaText;
      button.appendChild(meta);
    }
    if (hit.has_youtube) {
      button.addEventListener('click', function () { onPick(hit); });
    } else {
      button.disabled = true;
      button.setAttribute('aria-disabled', 'true');
    }
    return button;
  }

  // --- custom mode: the Filmy textarea and its ESC picker --------------------

  (function customPicker() {
    var input = document.getElementById('esc-query');
    var box = document.getElementById('esc-results');
    var textarea = input && input.form ? input.form.querySelector('textarea[name="videos"]') : null;
    if (!input || !box || !textarea) { return; }

    function hide() {
      box.textContent = '';
      input.setAttribute('aria-expanded', 'false');
    }

    function placeInfo(hit) {
      if (hit.place_final !== null && hit.place_final !== undefined) {
        var points = hit.points_final === null || hit.points_final === undefined ? 0 : hit.points_final;
        return '(' + hit.place_final + '. miejsce w finale, ' + points + ' pkt)' + noYouTube(hit);
      }
      if (hit.place_sf !== null && hit.place_sf !== undefined) {
        return '(' + hit.place_sf + '. miejsce w półfinale)' + noYouTube(hit);
      }
      return '(bez wyników)' + noYouTube(hit);
    }

    function addLine(hit) {
      appendLine(textarea, escLine(hit));
      hide();
      input.value = '';
      textarea.focus();
    }

    function render(hits) {
      hide();
      if (!hits || !hits.length) { return; }
      hits.forEach(function (hit) {
        box.appendChild(hitButton(hit, placeInfo(hit), addLine));
      });
      input.setAttribute('aria-expanded', 'true');
    }

    var search = makeSearcher(render, hide);
    searchBox(input, 300, function (value) {
      if (value === '') { hide(); return; }
      search(value);
    });
    document.addEventListener('click', function (event) {
      if (event.target !== input && !box.contains(event.target)) { hide(); }
    });
  })();

  // --- esc mode: search-driven list builder over the same textarea ----------

  (function escBuilder() {
    var form = document.querySelector('form.wizard');
    var textarea = form ? form.querySelector('textarea[name="videos"]') : null;
    var custom = document.getElementById('custom-fields');
    var panel = document.getElementById('esc-builder');
    var radioCustom = document.getElementById('mode-custom');
    var radioEsc = document.getElementById('mode-esc');
    var input = document.getElementById('esc-mode-query');
    var box = document.getElementById('esc-mode-results');
    var list = document.getElementById('esc-mode-list');
    var count = document.getElementById('esc-mode-count');
    var notice = document.getElementById('esc-mode-notice');
    var error = document.getElementById('esc-mode-error');
    if (!form || !textarea || !custom || !panel || !radioCustom || !radioEsc ||
        !input || !box || !list || !count) { return; }

    // Row being dragged, as an index into the textarea's lines.
    var dragIndex = null;

    // The builder is a live view of the textarea's non-empty lines.
    function lines() {
      var out = [];
      var raw = textarea.value.split('\n');
      for (var i = 0; i < raw.length; i++) {
        var line = raw[i].trim();
        if (line !== '') { out.push(line); }
      }
      return out;
    }

    function setLines(items) {
      textarea.value = items.length ? items.join('\n') + '\n' : '';
    }

    // countryYearKey is the duplicate guard: one entry per country and year,
    // which is exactly the "Kraj Rok" head of a canonical song line.
    function countryYearKey(line) {
      return line.split(' - ')[0].replace(/\s+/g, ' ').toLowerCase();
    }

    // rowLabel is "Polska 2023 — Blanka – Solo"; a line that does not have the
    // canonical "Kraj Rok - wykonawca - tytuł <youtube_url>" shape is shown
    // verbatim.
    function rowLabel(line) {
      var parts = line.split(' - ');
      if (parts.length !== 3) { return line; }
      var title = parts[2];
      var cut = title.lastIndexOf(' ');
      if (cut > 0 && /^https?:\/\//.test(title.slice(cut + 1))) { title = title.slice(0, cut); }
      if (title === '') { return line; }
      return parts[0] + ' — ' + parts[1] + ' – ' + title;
    }

    function plural(n) {
      if (n === 1) { return 'utwór'; }
      var last = n % 10;
      var tail = n % 100;
      if (last >= 2 && last <= 4 && (tail < 12 || tail > 14)) { return 'utwory'; }
      return 'utworów';
    }

    function showNotice(text) {
      if (!notice) { return; }
      notice.textContent = text;
      notice.hidden = text === '';
    }

    function hideResults() {
      box.textContent = '';
      input.setAttribute('aria-expanded', 'false');
    }

    function renderList() {
      var items = lines();
      list.textContent = '';
      for (var i = 0; i < items.length; i++) {
        list.appendChild(row(items[i], i));
      }
      count.textContent = items.length + ' ' + plural(items.length);
      if (error && items.length > 0) { error.hidden = true; }
    }

    function row(line, index) {
      var item = document.createElement('li');
      item.className = 'esc-row';
      item.draggable = true;
      var label = document.createElement('span');
      label.className = 'esc-row-label';
      label.textContent = rowLabel(line);
      var remove = document.createElement('button');
      remove.type = 'button';
      remove.className = 'esc-remove';
      remove.textContent = 'Usuń';
      remove.draggable = false;
      remove.addEventListener('click', function () {
        var items = lines();
        items.splice(index, 1);
        setLines(items);
        renderList();
        showNotice('');
      });
      item.appendChild(label);
      item.appendChild(remove);
      wireDrag(item, index);
      return item;
    }

    // move reorders the list; the textarea stays the single source of truth,
    // so dragging a row is nothing but a rewrite of its lines.
    function move(from, to) {
      var items = lines();
      if (from === to || from < 0 || to < 0 || from >= items.length || to >= items.length) { return; }
      var moved = items.splice(from, 1)[0];
      items.splice(to, 0, moved);
      setLines(items);
      renderList();
      showNotice('');
    }

    // wireDrag makes one row draggable up and down within the list.
    function wireDrag(item, index) {
      item.addEventListener('dragstart', function (event) {
        dragIndex = index;
        item.className = 'esc-row is-dragging';
        if (event.dataTransfer) {
          event.dataTransfer.effectAllowed = 'move';
          event.dataTransfer.setData('text/plain', String(index));
        }
      });
      item.addEventListener('dragover', function (event) {
        if (dragIndex === null || dragIndex === index) { return; }
        event.preventDefault();
        if (event.dataTransfer) { event.dataTransfer.dropEffect = 'move'; }
        item.className = 'esc-row is-drop-target';
      });
      item.addEventListener('dragleave', function () {
        if (dragIndex !== null && dragIndex !== index) { item.className = 'esc-row'; }
      });
      item.addEventListener('drop', function (event) {
        event.preventDefault();
        var from = dragIndex;
        dragIndex = null;
        item.className = 'esc-row';
        if (from === null) { return; }
        move(from, index);
      });
      item.addEventListener('dragend', function () {
        dragIndex = null;
        item.className = 'esc-row';
      });
    }

    // add is the only way songs enter the list in this mode.
    function add(hit) {
      var line = escLine(hit);
      var key = countryYearKey(line);
      var items = lines();
      for (var i = 0; i < items.length; i++) {
        if (countryYearKey(items[i]) === key) {
          showNotice('Ten utwór jest już na liście.');
          return;
        }
      }
      items.push(line);
      setLines(items);
      renderList();
      showNotice('');
      hideResults();
      input.value = '';
      input.focus();
    }

    // resultInfo is the subtle line under a suggestion, e.g. "19. miejsce,
    // 93 pkt"; it is omitted when the entry has no result at all.
    function resultInfo(hit) {
      var text = '';
      if (hit.place_final !== null && hit.place_final !== undefined) {
        var points = hit.points_final === null || hit.points_final === undefined ? 0 : hit.points_final;
        text = hit.place_final + '. miejsce, ' + points + ' pkt';
      } else if (hit.place_sf !== null && hit.place_sf !== undefined) {
        text = hit.place_sf + '. miejsce w półfinale';
      } else if (hit.place_contest !== null && hit.place_contest !== undefined) {
        text = hit.place_contest + '. miejsce w konkursie';
      }
      if (!hit.has_youtube) {
        return text === '' ? '(brak linku YouTube)' : text + ' (brak linku YouTube)';
      }
      return text;
    }

    function renderHits(hits) {
      hideResults();
      if (!hits || !hits.length) { return; }
      for (var i = 0; i < hits.length; i++) {
        box.appendChild(hitButton(hits[i], resultInfo(hits[i]), add));
      }
      input.setAttribute('aria-expanded', 'true');
    }

    // setMode swaps the visible panels. The Filmy textarea stays in the form
    // either way — it is the single source of truth for the song list — but it
    // is not required while hidden, so the browser does not block on it.
    function setMode(mode) {
      var isEsc = mode === 'esc';
      radioEsc.checked = isEsc;
      radioCustom.checked = !isEsc;
      custom.hidden = isEsc;
      panel.hidden = !isEsc;
      textarea.required = !isEsc;
      if (isEsc) {
        renderList();
      } else {
        hideResults();
        showNotice('');
      }
    }

    radioCustom.addEventListener('change', function () {
      if (radioCustom.checked) { setMode('custom'); }
    });
    radioEsc.addEventListener('change', function () {
      if (radioEsc.checked) { setMode('esc'); }
    });

    // In esc mode an empty list is rejected here, with the same inline error
    // style the server uses for its own validation messages.
    form.addEventListener('submit', function (event) {
      if (!radioEsc.checked) { return; }
      if (lines().length > 0) { return; }
      event.preventDefault();
      if (error) { error.hidden = false; }
      input.focus();
    });

    var search = makeSearcher(renderHits, hideResults);
    searchBox(input, 300, function (value) {
      if (value === '') { hideResults(); return; }
      search(value);
    });
    document.addEventListener('click', function (event) {
      if (event.target !== input && !box.contains(event.target)) { hideResults(); }
    });

    setMode(radioEsc.checked ? 'esc' : 'custom');
  })();

  // --- date shortcuts -------------------------------------------------------

  // pad2 pads a number to two digits: the width the date input and the time
  // select use.
  function pad2(n) { return (n < 10 ? '0' : '') + n; }

  // dateValue writes a Date the way <input type="date"> reads it, in the
  // browser's own zone.
  function dateValue(d) {
    return d.getFullYear() + '-' + pad2(d.getMonth() + 1) + '-' + pad2(d.getDate());
  }

  // slotValue floors a Date down to the quarter hour the time select offers, so
  // "Teraz" always lands on a value the form can submit.
  function slotValue(d) {
    var minutes = d.getHours() * 60 + d.getMinutes();
    minutes -= minutes % 15; // the select offers quarter hours only
    return pad2(Math.floor(minutes / 60)) + ':' + pad2(minutes % 60);
  }

  // selectTime picks one of the select's values, when it offers that one.
  function selectTime(select, value) {
    for (var i = 0; i < select.options.length; i += 1) {
      if (select.options[i].value === value) { select.value = value; return; }
    }
  }

  // parsedDate reads the date input back, or today when it is empty.
  function parsedDate(input) {
    var parts = (input && input.value ? input.value : '').split('-');
    if (parts.length === 3) {
      return new Date(Number(parts[0]), Number(parts[1]) - 1, Number(parts[2]));
    }
    var today = new Date();
    return new Date(today.getFullYear(), today.getMonth(), today.getDate());
  }

  // The two date fields carry shortcuts: "Teraz" and "Wyczyść" for the start,
  // "+1/+2/+7 dni" for the deadline. A deadline shortcut counts from the start
  // date (today without one) and keeps the hour already picked, which is how an
  // organizer actually sets "a week after we open". Progressive enhancement
  // only: without JS the fields stay plain inputs.
  (function wireDateShortcuts() {
    var startDate = document.getElementById('start-date');
    var startTime = document.getElementById('start-time');
    if (!startDate || !startTime) { return; }

    var nowButton = document.getElementById('start-now');
    if (nowButton) {
      nowButton.addEventListener('click', function () {
        var now = new Date();
        startDate.value = dateValue(now);
        selectTime(startTime, slotValue(now));
      });
    }

    var resetButton = document.getElementById('start-reset');
    if (resetButton) {
      resetButton.addEventListener('click', function () {
        startDate.value = '';
        startTime.value = '';
        startDate.focus();
      });
    }

    var deadlineDate = document.getElementById('deadline-date');
    var deadlineTime = document.getElementById('deadline-time');
    if (!deadlineDate || !deadlineTime) { return; }

    var deadlineReset = document.getElementById('deadline-reset');
    if (deadlineReset) {
      deadlineReset.addEventListener('click', function () {
        deadlineDate.value = '';
        deadlineTime.value = '';
        deadlineDate.focus();
      });
    }

    var quickButtons = document.querySelectorAll('[data-add-days]');
    for (var i = 0; i < quickButtons.length; i += 1) {
      quickButtons[i].addEventListener('click', function (event) {
        var days = Number(event.currentTarget.getAttribute('data-add-days'));
        if (!isFinite(days) || days === 0) { return; }
        var base = parsedDate(startDate);
        base.setDate(base.getDate() + days);
        deadlineDate.value = dateValue(base);
        if (deadlineTime.value === '') { selectTime(deadlineTime, slotValue(new Date())); }
      });
    }
  })();
})();
</script>
</body>
</html>
`))

var wizardStep2Template = template.Must(template.New("create2").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Sprawdź utwory — Easy Voting</title>
{{metaTags "Sprawdź utwory" "Krok 2 z 3 nowego głosowania: sprawdź rozpoznane kraje, lata, wykonawców i tytuły utworów przed zapisem." ""}}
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
` + siteHeader + `
<h1>Sprawdź utwory</h1>
<p class="hint">Krok 2 z 3 — popraw rozpoznane dane, jeśli trzeba, i zapisz.</p>
{{if .Error}}<p class="error">{{.Error}}</p>{{end}}
{{if .Warning}}<p class="warn">{{.Warning}}</p>{{end}}

<p>Tytuł: <b>{{.Form.Title}}</b> · Rozpoczęcie: {{if .Form.Start}}{{.Form.Start}}{{else}}od razu{{end}} · Deadline: {{if .Form.Deadline}}{{.Form.Deadline}}{{else}}—{{end}}</p>
{{if .Form.Creator}}<p>Twórca: <b>{{.Form.Creator}}</b></p>{{end}}
<section>
<form method="post">
  <input type="hidden" name="title" value="{{.Form.Title}}">
  <input type="hidden" name="videos" value="{{.Form.Videos}}">
  <input type="hidden" name="start" value="{{.Form.Start}}">
  <input type="hidden" name="deadline" value="{{.Form.Deadline}}">
  <input type="hidden" name="creator" value="{{.Form.Creator}}">
  <input type="hidden" name="creator_pin" value="{{.Form.CreatorPin}}">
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

var wizardSuccessTemplate = template.Must(template.New("create3").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Głosowanie utworzone — Easy Voting</title>
{{metaTags "Głosowanie utworzone" "Krok 3 z 3 — głosowanie gotowe. Skopiuj link do głosowania i wyślij go głosującym." .VotingLink}}
<style>` + panelStyle + `
  .bigcode { font-size: 2.2rem; font-weight: 700; color: #ffd76e; letter-spacing: .08em; }
</style>
</head>
<body>
` + siteHeader + `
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
  <p class="hint">Ten panel otworzy się w Twojej przeglądarce bez PIN-u, bo jesteś twórcą
    tego głosowania (albo po zalogowaniu się na swoje konto). PIN nadal otwiera go
    osobom bez Twojego konta — podaj go, gdy chcesz udostępnić statystyki komuś innemu.</p>
</section>
</body>
</html>
`))

// --- handlers ------------------------------------------------------------------

// handleCreatePage renders step 1 of the wizard. With ?from=<code> it prefills
// the "Filmy" textarea with that voting's songs — the copy flow: an organizer
// cannot edit the songs of a live voting, so the panel links here instead and
// the copied list is saved as a NEW voting by the normal persist flow.
func (s *Server) handleCreatePage(w http.ResponseWriter, r *http.Request) {
	view := wizardRender{}
	if from := strings.TrimSpace(r.URL.Query().Get("from")); from != "" {
		view.Form.Videos = s.prefillVideos(r, from)
		if view.Form.Videos != "" {
			view.CopyFrom = from
		}
	}
	s.renderWizardStep1As(w, r, http.StatusOK, view)
}

// votingCodePattern is the URL-safe shape of a voting's short code (8 base62
// characters, see store.GenerateVotingCode). A ?from= value outside it is
// ignored instead of reaching the store.
var votingCodePattern = regexp.MustCompile(`^[A-Za-z0-9]{1,32}$`)

// prefillVideos renders the "Filmy" textarea content of a copy: one canonical
// line per song of the voting identified by code, in catalog order. An unknown
// or malformed code prefills nothing (the wizard renders empty). Only the song
// list is copied: the title and the PIN are deliberately NOT prefilled — the
// new voting needs its own, and the store never exposes the PIN hash to a
// page.
func (s *Server) prefillVideos(r *http.Request, code string) string {
	if !votingCodePattern.MatchString(code) {
		return ""
	}
	songs, err := s.store.ListSongs(r.Context(), code)
	if err != nil || len(songs) == 0 {
		return ""
	}
	lines := make([]string, 0, len(songs))
	for _, song := range songs {
		lines = append(lines, songLineFor(song))
	}
	return strings.Join(lines, "\n") + "\n"
}

// songLineFor renders one catalog row as a canonical "Filmy" line, so a copied
// voting round-trips through voting.ParseSongLine:
//
//	country + year + artist + title  → "Kraj Rok - wykonawca - tytuł <url>"
//	artist + title                   → "wykonawca - tytuł <url>"
//	anything less                    → the bare link
//
// The segments a row does not know are omitted, exactly as ParseSongLine
// tolerates them. A country/year without an artist and title has no shape the
// parser carries back (a dash-less descriptor reads as unrecognized), so such a
// row copies as its bare link and the organizer refills the names in review.
func songLineFor(song store.VotingSong) string {
	url := "https://www.youtube.com/watch?v=" + song.VideoID
	switch {
	case song.Country != "" && song.Year != nil && song.Artist != "" && song.Title != "":
		return fmt.Sprintf("%s %d - %s - %s %s", song.Country, *song.Year, song.Artist, song.Title, url)
	case song.Artist != "" && song.Title != "":
		return song.Artist + " - " + song.Title + " " + url
	}
	return url
}

// handleCreateBack is the wizard's POST entry. It carries the creator actions —
// "Zaloguj", "Utwórz konto" and "Wyloguj" of step 1's creator fieldset — and
// otherwise returns from the review step to step 1 with the values kept.
func (s *Server) handleCreateBack(w http.ResponseWriter, r *http.Request) {
	switch strings.TrimSpace(r.PostFormValue("action")) {
	case "login":
		s.handleWizardLogin(w, r)
		return
	case "register":
		s.handleWizardRegister(w, r)
		return
	case "logout":
		s.handleWizardLogout(w, r)
		return
	}
	form, errMsg := s.wizardFormFromRequest(r)
	if errMsg != "" {
		s.renderWizardStep1(w, r, http.StatusBadRequest, wizardForm{}, errMsg)
		return
	}
	form, loggedIn, ok := s.wizardCreator(w, r, form)
	if !ok {
		return
	}
	if !loggedIn && !s.checkCreatorForm(w, r, form) {
		return
	}
	s.renderWizardStep1(w, r, http.StatusOK, form, "")
}

// wizardCreator settles who creates the voting. A browser logged in anywhere on
// this site (the SPA's login, /me, this wizard) carries the session cookie, so
// the voting belongs to that account without asking for a creator pair; the
// typed pair is ignored then. It answers false when the store failed, having
// written the error response itself.
func (s *Server) wizardCreator(w http.ResponseWriter, r *http.Request, form wizardForm) (wizardForm, bool, bool) {
	auth, found, err := s.meAccount(r)
	if err != nil {
		http.Error(w, "failed to load user", http.StatusInternalServerError)
		return form, false, false
	}
	if !found {
		return form, false, true
	}
	form.Creator = auth.Username
	form.CreatorPin = ""
	return form, true, true
}

// handleWizardLogin signs the browser in from the wizard's own creator fields,
// so the voting being created belongs to that account. The cookie is the same
// one /me and the SPA's login use: the session is the whole browser's and lasts
// until /api/logout, /me/logout or the wizard's "Wyloguj".
func (s *Server) handleWizardLogin(w http.ResponseWriter, r *http.Request) {
	// Only the creator pair has to be sound here: the account action must work
	// on a half-filled step 1, so the title, songs and pins are not checked.
	form, _ := s.collectWizardForm(r)
	username, pin := form.Creator, form.CreatorPin
	if !usernamePattern.MatchString(username) {
		s.renderWizardStep1(w, r, http.StatusBadRequest, form, wizardUsernameMsg)
		return
	}
	if !pinPattern.MatchString(pin) {
		s.renderWizardStep1(w, r, http.StatusBadRequest, form, wizardPinMsg)
		return
	}
	auth, err := s.store.GetUserAuth(r.Context(), username)
	if errors.Is(err, store.ErrNotFound) {
		s.renderWizardStep1(w, r, http.StatusUnauthorized, form, invalidLoginMsg)
		return
	}
	if err != nil {
		http.Error(w, "failed to load user", http.StatusInternalServerError)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(auth.PinHash), []byte(pin)) != nil {
		s.renderWizardStep1(w, r, http.StatusUnauthorized, form, invalidLoginMsg)
		return
	}
	setAuthCookie(w, userCookieName, userCookieValue(auth), userCookiePath)
	s.renderWizardStep1As(w, r, http.StatusOK, wizardRender{
		Form:       form,
		Note:       wizardLoggedInNote(auth),
		Session:    &auth,
		SessionSet: true,
	})
}

// handleWizardRegister creates the account from the wizard's creator fields and
// signs the browser in with it, so an organizer without an account can make one
// mid-wizard and carry on filling the form.
func (s *Server) handleWizardRegister(w http.ResponseWriter, r *http.Request) {
	// As with the wizard's login, a half-filled form is enough: registering is
	// about the creator pair only.
	form, _ := s.collectWizardForm(r)
	username, pin := form.Creator, form.CreatorPin
	if !usernamePattern.MatchString(username) {
		s.renderWizardStep1(w, r, http.StatusBadRequest, form, wizardUsernameMsg)
		return
	}
	if !pinPattern.MatchString(pin) {
		s.renderWizardStep1(w, r, http.StatusBadRequest, form, wizardPinMsg)
		return
	}
	if _, err := s.store.GetUserAuth(r.Context(), username); err == nil {
		s.renderWizardStep1(w, r, http.StatusConflict, form, wizardAccountExistsMsg)
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		http.Error(w, "failed to load user", http.StatusInternalServerError)
		return
	}
	err := s.store.EnsureUser(r.Context(), store.Account{Username: username, Pin: pin})
	if errors.Is(err, store.ErrInvalidPin) {
		// A concurrent registration won the race: the name is taken.
		s.renderWizardStep1(w, r, http.StatusConflict, form, wizardAccountExistsMsg)
		return
	}
	if err != nil {
		http.Error(w, "failed to create account", http.StatusInternalServerError)
		return
	}
	auth, err := s.store.GetUserAuth(r.Context(), username)
	if err != nil {
		http.Error(w, "failed to load user", http.StatusInternalServerError)
		return
	}
	setAuthCookie(w, userCookieName, userCookieValue(auth), userCookiePath)
	s.renderWizardStep1As(w, r, http.StatusOK, wizardRender{
		Form:       form,
		Note:       wizardRegisteredNote(auth),
		Session:    &auth,
		SessionSet: true,
	})
}

// handleWizardLogout ends the browser's session from the wizard, so the next
// voting is created anonymously again.
func (s *Server) handleWizardLogout(w http.ResponseWriter, r *http.Request) {
	form, _ := s.collectWizardForm(r)
	clearAuthCookie(w, userCookieName, userCookiePath)
	s.renderWizardStep1As(w, r, http.StatusOK, wizardRender{
		Form:       form,
		Note:       wizardLoggedOutNote,
		SessionSet: true,
	})
}

// The wizard's own Polish lines for the creator fieldset.
const (
	wizardUsernameMsg      = "Nazwa użytkownika: 3–64 znaki (litery, cyfry, kropka, kreska, podkreślenie)."
	wizardPinMsg           = "PIN: 4–8 cyfr."
	wizardAccountExistsMsg = "Konto o tej nazwie już istnieje — podaj PIN tego konta i użyj „Zaloguj”."
	wizardLoggedOutNote    = "Wylogowano. To głosowanie nie będzie przypisane do konta."
)

// wizardLoggedInNote greets the account a wizard login just proved.
func wizardLoggedInNote(auth store.UserAuth) string {
	name := auth.DisplayName
	if name == "" {
		name = auth.Username
	}
	return "Zalogowano jako " + name + " — to konto będzie twórcą głosowania."
}

// wizardRegisteredNote confirms a wizard registration and its session.
func wizardRegisteredNote(auth store.UserAuth) string {
	name := auth.DisplayName
	if name == "" {
		name = auth.Username
	}
	return "Konto utworzone i zalogowane (" + name + ") — to konto będzie twórcą głosowania."
}

// handleCreatePreview parses the pasted lines and renders the review step.
func (s *Server) handleCreatePreview(w http.ResponseWriter, r *http.Request) {
	form, errMsg := s.wizardFormFromRequest(r)
	if errMsg != "" {
		s.renderWizardStep1(w, r, http.StatusBadRequest, form, errMsg)
		return
	}
	form, loggedIn, ok := s.wizardCreator(w, r, form)
	if !ok {
		return
	}
	if !loggedIn && !s.checkCreatorForm(w, r, form) {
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
		s.renderWizardStep1(w, r, http.StatusBadRequest, form, "Żaden wiersz nie zawiera linku do YouTube.")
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
		s.renderWizardStep1(w, r, http.StatusBadRequest, form,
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
	form, errMsg := s.wizardFormFromRequest(r)
	if errMsg != "" {
		s.renderWizardStep1(w, r, http.StatusBadRequest, form, errMsg)
		return
	}
	form, loggedIn, ok := s.wizardCreator(w, r, form)
	if !ok {
		return
	}
	if !loggedIn && !s.checkCreatorForm(w, r, form) {
		return
	}

	count, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("songcount")))
	if err != nil || count < 1 || count > 1000 {
		s.renderWizardStep1(w, r, http.StatusBadRequest, form, "Nieprawidłowa lista utworów.")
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
	deadline, err := s.parseDeadline(form.Deadline)
	if err != nil {
		s.renderWizardStep1(w, r, http.StatusBadRequest, form, "Nieprawidłowy format terminu.")
		return
	}
	// The start date is the same optional date + time pair; empty means the
	// voting opens right away.
	start, err := s.parseDeadline(form.Start)
	if err != nil {
		s.renderWizardStep1(w, r, http.StatusBadRequest, form, "Nieprawidłowy format rozpoczęcia.")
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
	// The creator account must exist before the voting can name it (the column
	// is a foreign key). With a session it is the browser's own account, already
	// there and already proved; an anonymous wizard creates or re-verifies the
	// typed pair here — the form was validated steps ago.
	if !loggedIn && form.Creator != "" {
		err := s.store.EnsureUser(r.Context(), store.Account{Username: form.Creator, Pin: form.CreatorPin})
		if errors.Is(err, store.ErrInvalidPin) {
			s.renderWizardStep1(w, r, http.StatusBadRequest, form, "Nieprawidłowy PIN dla tej nazwy użytkownika.")
			return
		}
		if err != nil {
			http.Error(w, "failed to store creator account", http.StatusInternalServerError)
			return
		}
	}
	v, err := s.store.CreateVotingWithSongs(r.Context(), form.Title, songs, string(pinHash), deadline, start, form.Creator)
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

func (s *Server) renderWizardStep1(w http.ResponseWriter, r *http.Request, status int, form wizardForm, errMsg string) {
	s.renderWizardStep1As(w, r, status, wizardRender{Form: form, Error: errMsg})
}

// wizardRender is one step-1 rendering: the form, an error or a note, and the
// account the page treats as logged in. The zero Session means "read the
// browser's cookie"; SessionSet carries the account a wizard login just proved
// (whose cookie this very response is setting) or, with a nil Auth, the
// anonymous state a logout just produced — the request still holds the old
// cookie in both cases.
type wizardRender struct {
	Form    wizardForm
	Error   string
	Note    string
	Session *store.UserAuth
	// SessionSet marks Session as the answer instead of the request's cookie.
	SessionSet bool
	// CopyFrom is the voting whose songs were prefilled, "" for a blank list.
	CopyFrom string
}

// renderWizardStep1As paints step 1 with the creator the browser is logged in
// with, so an organizer never types a creator pair the session already answers.
func (s *Server) renderWizardStep1As(w http.ResponseWriter, r *http.Request, status int, view wizardRender) {
	auth := view.Session
	if !view.SessionSet {
		auth = nil
		if a, found, err := s.meAccount(r); err == nil && found {
			auth = &a
		}
	}
	data := wizardData{
		Form:        view.Form,
		Error:       view.Error,
		CreatorNote: view.Note,
		CopyFrom:    view.CopyFrom,
	}
	if auth != nil {
		data.Creator = auth.Username
		data.CreatorName = auth.DisplayName
		if data.CreatorName == "" {
			data.CreatorName = auth.Username
		}
		// Step 2 shows it and the review posts it back; the persisted voting
		// names this account as its creator.
		data.Form.Creator = auth.Username
		data.Form.CreatorPin = ""
	}
	renderWizardStep1Data(w, status, data)
}

// renderWizardStep1Data writes step 1, completing the 24-hour deadline pair
// from whatever the form carries — the submitted values, or the halves split
// back out of a value a later step round-tripped.
func renderWizardStep1Data(w http.ResponseWriter, status int, data wizardData) {
	data.Deadline = deadlineFieldsFor(data.Form.DeadlineDate, data.Form.DeadlineTime)
	data.Start = deadlineFieldsFor(data.Form.StartDate, data.Form.StartTime)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	wizardStep1Template.Execute(w, data)
}

// collectWizardForm reads the wizard fields and merges the 24-hour date pairs
// back into single values. It validates nothing: the caller decides whether the
// whole form (preview, persist) or only the creator fields (step 1's account
// actions) has to be sound. A non-empty message reports an unreadable date pair.
func (s *Server) collectWizardForm(r *http.Request) (wizardForm, string) {
	form := wizardForm{
		Title:        strings.TrimSpace(r.PostFormValue("title")),
		Videos:       r.PostFormValue("videos"),
		Deadline:     strings.TrimSpace(r.PostFormValue("deadline")),
		DeadlineDate: strings.TrimSpace(r.PostFormValue("deadline_date")),
		DeadlineTime: strings.TrimSpace(r.PostFormValue("deadline_time")),
		Start:        strings.TrimSpace(r.PostFormValue("start")),
		StartDate:    strings.TrimSpace(r.PostFormValue("start_date")),
		StartTime:    strings.TrimSpace(r.PostFormValue("start_time")),
		Creator:      strings.TrimSpace(r.PostFormValue("creator")),
		CreatorPin:   strings.TrimSpace(r.PostFormValue("creator_pin")),
		Pin:          r.PostFormValue("pin"),
		Pin2:         r.PostFormValue("pin2"),
	}
	// Step 1 edits the 24-hour date + time pairs; steps 2 and 3 carry the
	// combined values in one hidden field each. Whichever arrived, both
	// halves are filled so a re-rendered step 1 shows what was picked.
	if form.DeadlineDate != "" || form.DeadlineTime != "" {
		combined, err := combineDeadline(form.DeadlineDate, form.DeadlineTime, s.loc)
		if err != nil {
			return form, "Nieprawidłowy termin — wybierz datę i godzinę (24h)."
		}
		form.Deadline = combined
	} else {
		form.DeadlineDate, form.DeadlineTime = splitDeadline(form.Deadline, s.loc)
	}
	if form.StartDate != "" || form.StartTime != "" {
		combined, err := combineDeadline(form.StartDate, form.StartTime, s.loc)
		if err != nil {
			return form, "Nieprawidłowe rozpoczęcie — wybierz datę i godzinę (24h)."
		}
		form.Start = combined
	} else {
		form.StartDate, form.StartTime = splitDeadline(form.Start, s.loc)
	}
	return form, ""
}

// wizardFormFromRequest reads the wizard fields and validates the basics
// (title, PIN pair, deadline and start date). An empty message means the form
// can go on to the preview step.
func (s *Server) wizardFormFromRequest(r *http.Request) (wizardForm, string) {
	form, errMsg := s.collectWizardForm(r)
	if errMsg != "" {
		return form, errMsg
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
	if _, err := s.parseDeadline(form.Deadline); err != nil {
		return form, "Nieprawidłowy format terminu."
	}
	if _, err := s.parseDeadline(form.Start); err != nil {
		return form, "Nieprawidłowy format rozpoczęcia."
	}
	return form, ""
}

// checkCreator validates the optional creator pair ("Twórca (opcjonalnie)" of
// step 1) the way the SPA's send dialog does: both fields or neither, the
// backend's username and PIN shapes, and — for a username that already exists —
// its own PIN, verified against the stored hash. A new username is accepted and
// gets its account when the voting is saved (see handleCreatePersist). The
// returned message is the Polish error to show, "" when the pair is fine; err
// reports a store failure only.
func (s *Server) checkCreator(ctx context.Context, form wizardForm) (string, error) {
	if form.Creator == "" && form.CreatorPin == "" {
		return "", nil
	}
	if form.Creator == "" || form.CreatorPin == "" {
		return "Podaj nazwę użytkownika i PIN twórcy albo zostaw oba pola puste.", nil
	}
	if !usernamePattern.MatchString(form.Creator) {
		return "Nazwa użytkownika twórcy: 3–64 znaki (litery, cyfry, kropka, podkreślenie, myślnik).", nil
	}
	if !pinPattern.MatchString(form.CreatorPin) {
		return "PIN twórcy musi mieć od 4 do 8 cyfr.", nil
	}
	auth, err := s.store.GetUserAuth(ctx, form.Creator)
	if errors.Is(err, store.ErrNotFound) {
		// A new account: the wizard creates it when the voting is saved,
		// so a mistyped form never leaves an account behind.
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if bcrypt.CompareHashAndPassword([]byte(auth.PinHash), []byte(form.CreatorPin)) != nil {
		return "Nieprawidłowy PIN dla tej nazwy użytkownika.", nil
	}
	return "", nil
}

// checkCreatorForm runs checkCreator and renders step 1 with the Polish error
// when the pair is rejected. It reports whether the form may go on.
func (s *Server) checkCreatorForm(w http.ResponseWriter, r *http.Request, form wizardForm) bool {
	msg, err := s.checkCreator(r.Context(), form)
	if err != nil {
		http.Error(w, "failed to load user", http.StatusInternalServerError)
		return false
	}
	if msg != "" {
		s.renderWizardStep1(w, r, http.StatusBadRequest, form, msg)
		return false
	}
	return true
}

// parseDeadline parses the optional deadline field: RFC3339 (an absolute
// instant, whatever the visitor's zone), or the combined shape
// "2006-01-02T15:04", which is wall clock in the server's own zone (s.loc, see
// Config.Location). Reading the combined shape in s.loc is what keeps "21:00"
// meaning 21:00 where the organizer lives instead of 21:00 UTC.
func (s *Server) parseDeadline(raw string) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return &t, nil
	}
	t, err := time.ParseInLocation(deadlineValueLayout, raw, s.loc)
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
