package api

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"easy-voting/backend/internal/store"
)

// The admin panel (/admin) is the one place the Eurovision catalog is edited
// outside the importer: it lists the entries the dataset never carried a
// YouTube link for and lets an admin fix names and links one entry at a time,
// so no manual SQL is needed when a video disappears or a fan upload has to be
// replaced by the official one.
//
// Who is an admin is configuration, not data: Config.AdminUsers holds the
// usernames (ADMIN_USERS in the environment), matched case-insensitively. The
// panel re-checks that on every single request — GET and POST alike — so
// removing a username from ADMIN_USERS ends that account's access immediately,
// without a schema change, a flag column or a re-login. An account that is not
// listed sees the same 404 an unknown path gets, so the panel never advertises
// itself to a logged-in non-admin; an anonymous visitor is sent to the /me
// login form with ?next=/admin so one login lands on the panel.
const (
	// adminPath is the panel's address; the login redirect carries it as the
	// "next" the dashboard form honours.
	adminPath = "/admin"
	// adminEntryPath is the panel's one write target.
	adminEntryPath = "/admin/esc/entry"
	// adminEscSearchLimit caps one page of search results: entries are edited
	// one at a time, so a longer list only makes the page heavier.
	adminEscSearchLimit = 30
	// adminSavedNotice is the note a successful edit leaves on the page.
	adminSavedNotice = "Zapisano."
)

// The panel's Polish messages. A validation error is answered with 400, a
// failed rename with 409, an entry that vanished with 404, and a successful
// save with 200 — every one of them renders the panel, so the admin always
// lands on a page they can retry from.
const (
	adminInvalidEntryMsg = "Nieprawidłowy rok lub kraj wpisu — odśwież panel i spróbuj ponownie."
	adminInvalidNamesMsg = "Podaj wykonawcę i tytuł (każde najwyżej 300 znaków)."
	adminInvalidURLMsg   = "Link YouTube musi mieć postać https://youtube.com/watch?v=<identyfikator> " +
		"albo https://www.youtube.com/watch?v=<identyfikator> — lub być pusty."
	adminDuplicateMsg = "Wpis o tym roku, kraju, wykonawcy i tytule już istnieje — zmień wykonawcę lub tytuł."
	adminMissingMsg   = "Nie znaleziono wpisu — ktoś mógł go w międzyczasie zmienić. Wyszukaj go ponownie."
	adminUnavailable  = "Dane Eurowizji są niedostępne na tym wdrożeniu."
)

// adminYouTubeURLPattern is the only link shape the catalog carries: the
// canonical watch page, with or without the www host. The identifier is
// validated loosely (11 characters in practice) and nothing else is accepted,
// because the point of the panel is to replace the fan uploads and short links
// the dataset used to hold.
var adminYouTubeURLPattern = regexp.MustCompile(`^https://(?:www\.)?youtube\.com/watch\?v=[A-Za-z0-9_-]{11,}$`)

// adminCountryCodePattern matches the dataset's lowercase country ids ('pl',
// 'gb', 'wld'): the panel only ever edits a row of an existing country.
var adminCountryCodePattern = regexp.MustCompile(`^[a-z]{2,3}$`)

// adminEntryRow is one entry as the panel renders it: the identity the update
// keys on (the hidden old_performer/old_song fields) and the values it writes
// (the editable ones). Missing reports that the entry has no link yet.
type adminEntryRow struct {
	Year         int
	CountryCode  string
	Country      string
	OldPerformer string
	OldSong      string
	Performer    string
	Song         string
	YouTubeURL   string
	// Query travels back with the form so the panel can re-run the same search
	// after the save.
	Query string
}

// adminData is everything the panel page renders.
type adminData struct {
	Username string
	Query    string
	// Searched distinguishes "no search yet" from "a search that found
	// nothing", so the page only claims emptiness after a real query.
	Searched     bool
	MissingLabel string
	Missing      []adminEntryRow
	Results      []adminEntryRow
	// Edit is the single entry form re-rendered after a rejected edit, so the
	// admin can correct exactly what they typed instead of searching again.
	Edit   *adminEntryRow
	Notice string
	Error  string
}

// adminTemplate renders the panel. All dynamic values are inserted through
// html/template's contextual auto-escaping.
var adminTemplate = template.Must(template.New("admin").Funcs(metaFuncMap).Parse(`<!DOCTYPE html>
<html lang="pl">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Panel administratora — Easy Voting</title>
{{privateMetaTags "Panel administratora"}}
<style>` + panelStyle + `
  /* One entry's edit form: its head line, then the three fields in a row. */
  .entry-form { border-top: 1px dashed #2c2c44; padding: .7rem 0 .2rem; margin: 0; }
  .entry-form:first-of-type { border-top: 0; }
  .entry-head { margin: 0 0 .45rem; color: #c3c3dd; font-size: .9rem; }
  .entry-fields { display: flex; flex-wrap: wrap; gap: .7rem; align-items: end; }
  .entry-fields label { font-size: .85rem; }
  .entry-fields input[name="performer"], .entry-fields input[name="song"] { min-width: 15rem; }
  .entry-fields input[name="youtube_url"] { min-width: 21rem; }
  .no-link { color: #ffb3b3; }
  .admin-search { display: flex; flex-wrap: wrap; gap: .6rem; align-items: end; margin: .6rem 0 .2rem; }
  .admin-search input[name="q"] { min-width: 20rem; }
</style>
</head>
<body>
` + siteHeader + `
<h1>Panel administratora{{if .Username}} — {{.Username}}{{end}}</h1>
<p class="hint">Edycja katalogu Eurowizji: uzupełnianie brakujących linków do występów
  i poprawianie wykonawców oraz tytułów. Zmiany są od razu widoczne w wyszukiwarce
  kreatora głosowania i na stronach /esc.</p>
{{if .Notice}}<p class="ok">{{.Notice}}</p>{{end}}
{{if .Error}}<p class="error">{{.Error}}</p>{{end}}

<section>
  <h2>Wpisy bez linku YouTube</h2>
  <p class="count">{{.MissingLabel}}</p>
  {{if .Missing}}
  <table>
    <thead><tr><th>Rok</th><th>Kraj</th><th>Wykonawca</th><th>Tytuł</th></tr></thead>
    <tbody>
      {{range .Missing}}
      <tr><td class="num nowrap">{{.Year}}</td><td>{{.Country}}</td><td>{{.Performer}}</td><td>{{.Song}}</td></tr>
      {{end}}
    </tbody>
  </table>
  <p class="hint">Aby dodać link, wyszukaj wpis poniżej i zapisz go z linkiem.</p>
  {{else}}
  <p class="empty">Każdy wpis ma link do YouTube.</p>
  {{end}}
</section>

{{if .Edit}}
<section>
  <h2>Popraw wpis</h2>
  {{template "adminEntryForm" .Edit}}
</section>
{{end}}

<section>
  <h2>Wyszukaj wpis</h2>
  <form class="admin-search" method="get" action="/admin">
    <label>Wykonawca, tytuł, kraj lub rok
      <input type="text" name="q" value="{{.Query}}" spellcheck="false" autofocus>
    </label>
    <p><button type="submit">Szukaj</button></p>
  </form>
  {{if .Results}}
  <p class="count">{{len .Results}} — pokazano najwyżej ` + strconv.Itoa(adminEscSearchLimit) + ` wyników</p>
  {{range .Results}}
  {{template "adminEntryForm" .}}
  {{end}}
  {{else if .Searched}}
  <p class="empty">Brak wyników dla „{{.Query}}”.</p>
  {{end}}
</section>
</body>
</html>
{{define "adminEntryForm"}}
<form class="entry-form" method="post" action="` + adminEntryPath + `">
  <p class="entry-head">{{.Year}} — {{.Country}} <code>{{.CountryCode}}</code>
    {{if .YouTubeURL}}· <a href="{{.YouTubeURL}}" rel="noreferrer noopener">dotychczasowy link</a>
    {{else}}· <span class="no-link">brak linku</span>{{end}}</p>
  <input type="hidden" name="year" value="{{.Year}}">
  <input type="hidden" name="country_code" value="{{.CountryCode}}">
  <input type="hidden" name="old_performer" value="{{.OldPerformer}}">
  <input type="hidden" name="old_song" value="{{.OldSong}}">
  <input type="hidden" name="q" value="{{.Query}}">
  <div class="entry-fields">
    <label>Wykonawca
      <input type="text" name="performer" value="{{.Performer}}" maxlength="300" required>
    </label>
    <label>Tytuł
      <input type="text" name="song" value="{{.Song}}" maxlength="300" required>
    </label>
    <label>Link YouTube
      <input type="text" name="youtube_url" value="{{.YouTubeURL}}" spellcheck="false"
        placeholder="https://youtube.com/watch?v=…">
    </label>
    <p><button type="submit">Zapisz</button></p>
  </div>
</form>
{{end}}`))

// isAdmin reports whether an account may use the admin panel. The comparison
// is case-insensitive: ADMIN_USERS is typed by hand in a deployment file, while
// the stored username keeps whatever case it was registered with.
func (s *Server) isAdmin(username string) bool {
	if len(s.admins) == 0 {
		return false
	}
	return s.admins[strings.ToLower(strings.TrimSpace(username))]
}

// adminAccount resolves the admin behind a request, and answers the request
// itself when the caller may not see the panel:
//
//   - no ADMIN_USERS configured: 404, for everybody — the panel does not exist
//     in this deployment, so not even a login redirect hints at it;
//   - no valid user cookie: 303 to the /me login form with ?next=/admin, which
//     the login POST honours and lands straight on the panel;
//   - a valid cookie of an account that is not listed: 404, the same answer an
//     unknown path gets, so a logged-in non-admin cannot discover the panel.
//
// ok is true only for an admin, and only then may the handler touch the data.
func (s *Server) adminAccount(w http.ResponseWriter, r *http.Request) (store.UserAuth, bool) {
	if len(s.admins) == 0 {
		http.NotFound(w, r)
		return store.UserAuth{}, false
	}
	auth, found, err := s.meAccount(r)
	if err != nil {
		http.Error(w, "failed to load user", http.StatusInternalServerError)
		return store.UserAuth{}, false
	}
	if !found {
		http.Redirect(w, r, mePath+"?next="+url.QueryEscape(adminPath), http.StatusSeeOther)
		return store.UserAuth{}, false
	}
	if !s.isAdmin(auth.Username) {
		http.NotFound(w, r)
		return store.UserAuth{}, false
	}
	return auth, true
}

// handleAdmin renders the panel: the entries without a YouTube link, and the
// search results (with their edit forms) when the query string carries one.
func (s *Server) handleAdmin(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.adminAccount(w, r)
	if !ok {
		return
	}
	if s.esc == nil {
		http.Error(w, adminUnavailable, http.StatusServiceUnavailable)
		return
	}
	data, err := s.adminPageData(r.Context(), auth.Username, strings.TrimSpace(r.URL.Query().Get("q")))
	if err != nil {
		http.Error(w, "failed to load esc data", http.StatusInternalServerError)
		return
	}
	writeAdminPage(w, data, http.StatusOK)
}

// handleAdminESCEntryUpdate saves one edited entry: the admin submits the
// entry's identity (year, country, its current performer and song) plus the
// values to write. The store answers ErrNotFound when the entry is gone (404)
// and ErrESCDuplicate when the rename would collide with another entry (409);
// both, and every validation failure, re-render the panel with a Polish
// message, and a rejected edit keeps the typed values in a form of its own.
func (s *Server) handleAdminESCEntryUpdate(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.adminAccount(w, r)
	if !ok {
		return
	}
	if s.esc == nil {
		http.Error(w, adminUnavailable, http.StatusServiceUnavailable)
		return
	}
	row, msg := parseAdminEntryForm(r)
	data, err := s.adminPageData(r.Context(), auth.Username, row.Query)
	if err != nil {
		http.Error(w, "failed to load esc data", http.StatusInternalServerError)
		return
	}
	if msg != "" {
		data.Error, data.Edit = msg, &row
		writeAdminPage(w, data, http.StatusBadRequest)
		return
	}

	_, err = s.esc.UpdateESCEntry(r.Context(), store.ESCEntryUpdate{
		Year:         row.Year,
		CountryCode:  row.CountryCode,
		OldPerformer: row.OldPerformer,
		OldSong:      row.OldSong,
		Performer:    row.Performer,
		Song:         row.Song,
		YouTubeURL:   row.YouTubeURL,
	})
	switch {
	case errors.Is(err, store.ErrNotFound):
		data.Error, data.Edit = adminMissingMsg, &row
		writeAdminPage(w, data, http.StatusNotFound)
		return
	case errors.Is(err, store.ErrESCDuplicate):
		data.Error, data.Edit = adminDuplicateMsg, &row
		writeAdminPage(w, data, http.StatusConflict)
		return
	case err != nil:
		http.Error(w, "failed to update esc entry", http.StatusInternalServerError)
		return
	}
	data.Notice = adminSavedNotice
	writeAdminPage(w, data, http.StatusOK)
}

// adminPageData loads what the panel shows: the missing-link list always, and
// the search results when a query is given (through the same trigram search
// the public /api/esc/search endpoint uses).
func (s *Server) adminPageData(ctx context.Context, username, query string) (adminData, error) {
	data := adminData{
		Username: username,
		Query:    query,
		Missing:  []adminEntryRow{},
		Results:  []adminEntryRow{},
	}
	missing, err := s.esc.ListESCEntriesWithoutYouTube(ctx)
	if err != nil {
		return adminData{}, err
	}
	for _, e := range missing {
		data.Missing = append(data.Missing, adminRowOf(e, query))
	}
	data.MissingLabel = fmt.Sprintf("%d %s", len(data.Missing),
		escPolishPlural(len(data.Missing), "wpis", "wpisy", "wpisów"))
	if query == "" {
		return data, nil
	}
	year, tokens := parseESCSearchQuery(query)
	entries, err := s.esc.ESCSearch(ctx, year, tokens, adminEscSearchLimit)
	if err != nil {
		return adminData{}, err
	}
	data.Searched = true
	for _, e := range entries {
		data.Results = append(data.Results, adminRowOf(e, query))
	}
	return data, nil
}

// adminRowOf renders one catalog entry as an editable row: its identity as it
// is now (the hidden fields the update keys on) and the same values in the
// editable inputs.
func adminRowOf(e store.ESCEntry, query string) adminEntryRow {
	return adminEntryRow{
		Year:         e.Year,
		CountryCode:  e.CountryCode,
		Country:      escCountryName(e),
		OldPerformer: e.Performer,
		OldSong:      e.Song,
		Performer:    e.Performer,
		Song:         e.Song,
		YouTubeURL:   e.YouTubeURL,
		Query:        query,
	}
}

// parseAdminEntryForm reads and validates one edit submission. An empty message
// means the values may go to the store; otherwise it is the Polish reason the
// edit was refused and the returned row still carries everything the admin
// typed, so the panel can re-render it.
func parseAdminEntryForm(r *http.Request) (adminEntryRow, string) {
	row := adminEntryRow{
		CountryCode:  strings.TrimSpace(r.PostFormValue("country_code")),
		OldPerformer: strings.TrimSpace(r.PostFormValue("old_performer")),
		OldSong:      strings.TrimSpace(r.PostFormValue("old_song")),
		Performer:    strings.TrimSpace(r.PostFormValue("performer")),
		Song:         strings.TrimSpace(r.PostFormValue("song")),
		YouTubeURL:   strings.TrimSpace(r.PostFormValue("youtube_url")),
		Query:        strings.TrimSpace(r.PostFormValue("q")),
	}
	year, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("year")))
	if err != nil || year < escMinYear || year > escMaxYear ||
		!adminCountryCodePattern.MatchString(row.CountryCode) ||
		row.OldPerformer == "" || row.OldSong == "" {
		return row, adminInvalidEntryMsg
	}
	row.Year = year
	row.Country = strings.ToUpper(row.CountryCode)
	if row.Performer == "" || row.Song == "" ||
		utf8.RuneCountInString(row.Performer) > maxSongLength ||
		utf8.RuneCountInString(row.Song) > maxSongLength {
		return row, adminInvalidNamesMsg
	}
	if row.YouTubeURL != "" && !adminYouTubeURLPattern.MatchString(row.YouTubeURL) {
		return row, adminInvalidURLMsg
	}
	return row, ""
}

// writeAdminPage renders the panel with the given status.
func writeAdminPage(w http.ResponseWriter, data adminData, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	adminTemplate.Execute(w, data)
}
