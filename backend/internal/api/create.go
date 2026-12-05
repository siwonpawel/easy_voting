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
	// Deadline and Start are the 24-hour date + time pairs of step 1,
	// prefilled from the form.
	Deadline deadlineFields
	Start    deadlineFields
	// CopyFrom is the code of the voting whose songs were prefilled
	// (GET /create?from=<code>), "" for a blank wizard.
	CopyFrom string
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
        Sam link też zadziała — opis (kraj, rok, artysta, tytuł) jest rozpoznawany automatycznie.</span>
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
        <input type="date" name="start_date" value="{{.Start.Date}}">
      </label>
      <label>Godzina (24h)
        <select name="start_time">
          <option value="">—</option>
          {{range .Start.Times}}<option value="{{.Value}}"{{if .Selected}} selected{{end}}>{{.Value}}</option>{{end}}
        </select>
      </label>
    </div>
    <span class="hint">Przed tą chwilą głosowanie jest niewidoczne dla głosujących i nie przyjmuje głosów —
      zobaczysz je w swoim panelu „Utworzone głosowania”. Bez daty głosowanie startuje od razu.</span>
  </fieldset>
  <fieldset class="deadline">
    <legend>Termin głosowania (opcjonalnie)</legend>
    <div class="deadline-fields">
      <label>Data
        <input type="date" name="deadline_date" value="{{.Deadline.Date}}">
      </label>
      <label>Godzina (24h)
        <select name="deadline_time">
          <option value="">—</option>
          {{range .Deadline.Times}}<option value="{{.Value}}"{{if .Selected}} selected{{end}}>{{.Value}}</option>{{end}}
        </select>
      </label>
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
    <span class="hint">Konto, do którego należy to głosowanie — pojawi się na Twojej stronie
      „Twoje głosowania” (/me) na liście „Utworzone głosowania”. Nowa nazwa zakłada konto przy zapisie;
      istniejąca musi mieć ten sam PIN. Oba pola puste = głosowanie bez twórcy.</span>
  </fieldset>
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
  input.cell { width: 100%; box-sizing: border-box; }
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
  <p class="hint">Panel statystyk wymaga PIN-u (w polu loginu wpisz cokolwiek, hasłem jest PIN).</p>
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
	data := wizardData{}
	if from := strings.TrimSpace(r.URL.Query().Get("from")); from != "" {
		data.Form.Videos = s.prefillVideos(r, from)
		if data.Form.Videos != "" {
			data.CopyFrom = from
		}
	}
	renderWizardStep1Data(w, http.StatusOK, data)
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

// handleCreateBack returns from the review step to step 1, values kept.
func (s *Server) handleCreateBack(w http.ResponseWriter, r *http.Request) {
	form, errMsg := s.wizardFormFromRequest(r)
	if errMsg != "" {
		renderWizardStep1(w, http.StatusBadRequest, wizardForm{}, errMsg)
		return
	}
	if !s.checkCreatorForm(w, r, form) {
		return
	}
	renderWizardStep1(w, http.StatusOK, form, "")
}

// handleCreatePreview parses the pasted lines and renders the review step.
func (s *Server) handleCreatePreview(w http.ResponseWriter, r *http.Request) {
	form, errMsg := s.wizardFormFromRequest(r)
	if errMsg != "" {
		renderWizardStep1(w, http.StatusBadRequest, form, errMsg)
		return
	}
	if !s.checkCreatorForm(w, r, form) {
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
	form, errMsg := s.wizardFormFromRequest(r)
	if errMsg != "" {
		renderWizardStep1(w, http.StatusBadRequest, form, errMsg)
		return
	}
	if !s.checkCreatorForm(w, r, form) {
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
	deadline, err := s.parseDeadline(form.Deadline)
	if err != nil {
		renderWizardStep1(w, http.StatusBadRequest, form, "Nieprawidłowy format terminu.")
		return
	}
	// The start date is the same optional date + time pair; empty means the
	// voting opens right away.
	start, err := s.parseDeadline(form.Start)
	if err != nil {
		renderWizardStep1(w, http.StatusBadRequest, form, "Nieprawidłowy format rozpoczęcia.")
		return
	}

	pinHash, err := bcrypt.GenerateFromPassword([]byte(form.Pin), 10)
	if err != nil {
		http.Error(w, "failed to hash pin", http.StatusInternalServerError)
		return
	}
	// The creator account must exist before the voting can name it (the
	// column is a foreign key): a new username is created here, an existing
	// one has its PIN verified again — the form was validated steps ago.
	if form.Creator != "" {
		err := s.store.EnsureUser(r.Context(), store.Account{Username: form.Creator, Pin: form.CreatorPin})
		if errors.Is(err, store.ErrInvalidPin) {
			renderWizardStep1(w, http.StatusBadRequest, form, "Nieprawidłowy PIN dla tej nazwy użytkownika.")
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
	renderWizardStep1Data(w, status, wizardData{Form: form, Error: errMsg})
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

// wizardFormFromRequest reads the wizard fields and validates the basics
// (title, PIN pair, deadline and start date). An empty message means the form
// is valid. The creator pair needs the store, so the handlers validate it
// separately with checkCreator.
func (s *Server) wizardFormFromRequest(r *http.Request) (wizardForm, string) {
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
		renderWizardStep1(w, http.StatusBadRequest, form, msg)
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
