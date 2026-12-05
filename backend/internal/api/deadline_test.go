package api

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"easy-voting/backend/internal/store"
	"easy-voting/backend/internal/voting"
)

// --- helpers ------------------------------------------------------------------

// newVotingWithCatalog stores a voting with a full song catalog (country, year,
// artist and title included) and a stats PIN in the fake store.
func newVotingWithCatalog(t *testing.T, st *memStore, title, pin string, songs []store.NewSong, deadline *time.Time) store.Voting {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(pin), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return newVotingForTest(t, st, title, songs, string(hash), deadline, nil, "")
}

// newVotingForTest stores one voting with every wizard option spelled out: the
// stats PIN hash, the deadline, the start date (nil = now) and the creator.
func newVotingForTest(t *testing.T, st *memStore, title string, songs []store.NewSong, hash string, deadline, startsAt *time.Time, createdBy string) store.Voting {
	t.Helper()
	v, err := st.CreateVotingWithSongs(context.Background(), title, songs, hash, deadline, startsAt, createdBy)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// postPanelForm posts a form to a panel route, carrying the panel cookie when
// one is given.
func postPanelForm(t *testing.T, ts *httptest.Server, path string, cookie *http.Cookie, vals url.Values) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(vals.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	status, body, _ := doRequest(t, ts, req)
	return status, body
}

// textareaContent returns the decoded content of the wizard's Filmy textarea.
func textareaContent(t *testing.T, body string) string {
	t.Helper()
	open := strings.Index(body, "<textarea")
	if open < 0 {
		t.Fatal("page has no textarea")
	}
	start := strings.Index(body[open:], ">")
	end := strings.Index(body[open:], "</textarea>")
	if start < 0 || end < 0 {
		t.Fatalf("unterminated textarea near %q", body[open:open+60])
	}
	return html.UnescapeString(body[open+start+1 : open+end])
}

// --- Task 1: the 24-hour deadline control -------------------------------------

func TestCombineDeadline(t *testing.T) {
	tests := []struct {
		name    string
		date    string
		clock   string
		want    string
		wantErr bool
	}{
		{name: "evening", date: "2025-06-01", clock: "18:30", want: "2025-06-01T18:30"},
		{name: "midnight is 00:00", date: "2025-06-01", clock: "00:00", want: "2025-06-01T00:00"},
		{name: "last slot", date: "2025-12-31", clock: "23:45", want: "2025-12-31T23:45"},
		{name: "trimmed", date: " 2025-06-01 ", clock: " 18:30 ", want: "2025-06-01T18:30"},
		{name: "no deadline", date: "", clock: "", want: ""},
		{name: "date without time", date: "2025-06-01", clock: "", wantErr: true},
		{name: "time without date", date: "", clock: "18:30", wantErr: true},
		{name: "impossible date", date: "2025-02-30", clock: "18:30", wantErr: true},
		{name: "hour 24 does not exist", date: "2025-06-01", clock: "24:00", wantErr: true},
		{name: "no 12-hour clock", date: "2025-06-01", clock: "6:30 PM", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := combineDeadline(tt.date, tt.clock, testLoc)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("combineDeadline(%q, %q) = %q, want an error", tt.date, tt.clock, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("combineDeadline(%q, %q) error: %v", tt.date, tt.clock, err)
			}
			if got != tt.want {
				t.Fatalf("combineDeadline(%q, %q) = %q, want %q", tt.date, tt.clock, got, tt.want)
			}
			// The combined value is exactly what the wizard round-trips and
			// the panel parses back.
			date, clock := splitDeadline(got, testLoc)
			if date != strings.TrimSpace(tt.date) || clock != strings.TrimSpace(tt.clock) {
				t.Errorf("splitDeadline(%q) = (%q, %q), want (%q, %q)",
					got, date, clock, strings.TrimSpace(tt.date), strings.TrimSpace(tt.clock))
			}
		})
	}
}

func TestSplitDeadlineAcceptsRFC3339(t *testing.T) {
	stamp := time.Date(2025, 6, 1, 18, 30, 0, 0, testLoc)
	date, clock := splitDeadline(stamp.Format(time.RFC3339), testLoc)
	if date != "2025-06-01" || clock != "18:30" {
		t.Fatalf("splitDeadline(RFC3339) = (%q, %q)", date, clock)
	}
	if date, clock := splitDeadline("cokolwiek", testLoc); date != "" || clock != "" {
		t.Fatalf("splitDeadline(garbage) = (%q, %q), want empty", date, clock)
	}
}

func TestDeadlineTimeOptions(t *testing.T) {
	options := deadlineTimeOptions("")
	if len(options) != 96 {
		t.Fatalf("options = %d, want 96 quarter-hours", len(options))
	}
	if options[0].Value != "00:00" || options[1].Value != "00:15" ||
		options[47].Value != "11:45" || options[48].Value != "12:00" ||
		options[95].Value != "23:45" {
		t.Fatalf("unexpected grid: %q %q %q %q %q",
			options[0].Value, options[1].Value, options[47].Value, options[48].Value, options[95].Value)
	}
	selected := deadlineTimeOptions("21:15")
	for _, option := range selected {
		if option.Selected != (option.Value == "21:15") {
			t.Fatalf("selection marks %q", option.Value)
		}
	}
	// A time off the quarter-hour grid is kept, in order, instead of dropped.
	offGrid := deadlineTimeOptions("21:07")
	if len(offGrid) != 97 || offGrid[84].Value != "21:00" || offGrid[85].Value != "21:07" ||
		offGrid[86].Value != "21:15" || !offGrid[85].Selected {
		t.Fatalf("off-grid option not inserted in order: %+v", offGrid[83:88])
	}
}

func TestWizardStep1Uses24HourControl(t *testing.T) {
	ts, _ := newTestServer(Config{Location: testLoc})
	defer ts.Close()

	code, body, _ := get(t, ts, "/create")
	if code != http.StatusOK {
		t.Fatalf("GET /create status = %d", code)
	}
	if strings.Contains(body, "datetime-local") {
		t.Error("step 1 still renders a datetime-local input (12-hour AM/PM on some locales)")
	}
	for _, want := range []string{
		`type="date" name="deadline_date"`,
		`name="deadline_time"`,
		"Godzina (24h)",
		`<option value="00:00"`,
		`<option value="12:00"`,
		`<option value="23:45"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("step 1 missing %q", want)
		}
	}
	// Two 24-hour selects (start date and deadline), each 96 quarter-hour
	// slots plus the empty "no time" option, all 24-hour.
	if got, want := strings.Count(body, "<option value="), 2*(len(deadlineTimeSlots)+1); got != want {
		t.Errorf("time selects have %d options, want %d", got, want)
	}
	for _, ampm := range []string{"AM", "PM", "am/pm", "a.m."} {
		if strings.Contains(body, `>`+ampm) || strings.Contains(body, ampm+"<") {
			t.Errorf("step 1 renders %q near a value", ampm)
		}
	}
}

func TestWizardDeadlinePairRoundTrip(t *testing.T) {
	ts, st := newTestServer(Config{Location: testLoc})
	defer ts.Close()

	vals := wizardValues("Termin", wizardVideos, "1234")
	vals.Set("deadline_date", "2025-07-01")
	vals.Set("deadline_time", "21:15")

	// Step 2 carries the assembled value in its single hidden field.
	code, body := postWizard(t, ts, "/create/preview", vals)
	if code != http.StatusOK {
		t.Fatalf("preview status = %d body = %s", code, body)
	}
	if !strings.Contains(body, `name="deadline" value="2025-07-01T21:15"`) {
		t.Error("preview did not carry the assembled deadline")
	}

	// Back to step 1: the picked date and time are still there.
	code, body = postWizard(t, ts, "/create", vals)
	if code != http.StatusOK {
		t.Fatalf("back status = %d", code)
	}
	if !strings.Contains(body, `name="deadline_date" value="2025-07-01"`) {
		t.Error("date not kept on the way back")
	}
	if !strings.Contains(body, `<option value="21:15" selected>`) {
		t.Error("time not kept on the way back")
	}

	// The combined hidden value alone (what steps 2 and 3 post back) still
	// lands in the 24-hour controls.
	hidden := wizardValues("Termin", wizardVideos, "1234")
	hidden.Set("deadline", "2025-07-01T21:15")
	code, body = postWizard(t, ts, "/create", hidden)
	if code != http.StatusOK {
		t.Fatalf("hidden deadline: status = %d", code)
	}
	if !strings.Contains(body, `name="deadline_date" value="2025-07-01"`) ||
		!strings.Contains(body, `<option value="21:15" selected>`) {
		t.Error("hidden deadline did not fill the 24-hour controls")
	}

	// A broken pair is rejected in Polish, with the picked date kept.
	bad := wizardValues("Termin", wizardVideos, "1234")
	bad.Set("deadline_date", "2025-07-01")
	bad.Set("deadline_time", "25:00")
	code, body = postWizard(t, ts, "/create/preview", bad)
	if code != http.StatusBadRequest {
		t.Fatalf("invalid pair: status = %d, want 400", code)
	}
	if !strings.Contains(body, "Nieprawidłowy termin") {
		t.Errorf("invalid pair: body = %s", body)
	}
	if !strings.Contains(body, `name="deadline_date" value="2025-07-01"`) {
		t.Error("invalid pair: picked date not kept")
	}

	// Persisting stores the assembled deadline.
	persist := wizardValues("Termin", wizardVideos, "1234")
	persist.Set("deadline_date", "2025-07-01")
	persist.Set("deadline_time", "21:15")
	persist.Set("songcount", "1")
	persist.Set("song_0_id", "eg5RtEX1zJ0")
	code, body = postWizard(t, ts, "/create/persist", persist)
	if code != http.StatusOK {
		t.Fatalf("persist status = %d body = %s", code, body)
	}
	votings, err := st.ListAllVotings(context.Background())
	if err != nil || len(votings) != 1 {
		t.Fatalf("votings = %v (err %v)", votings, err)
	}
	want := time.Date(2025, 7, 1, 21, 15, 0, 0, testLoc)
	if votings[0].Deadline == nil || !votings[0].Deadline.Equal(want) {
		t.Fatalf("stored deadline = %v, want %v", votings[0].Deadline, want)
	}
}

// --- Task 2: the panel's deadline editor --------------------------------------

func TestStatsPanelDeadlineEdit(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{Location: testLoc})
	defer ts.Close()

	songs := []store.NewSong{
		{VideoID: "aaaaaaaaaaa", Country: "Polska", Year: 2025, Artist: "Justyna Steczkowska", Title: "GAJA"},
		{VideoID: "bbbbbbbbbbb", Country: "Armenia", Year: 2014, Artist: "Aram MP3", Title: "Not Alone"},
	}
	future := time.Now().Add(72 * time.Hour).Truncate(time.Minute)
	v := newVotingWithCatalog(t, st, "Półfinał 1", "1234", songs, &future)

	// Without the cookie (and without the PIN): the PIN page, nothing written.
	status, body := postPanelForm(t, ts, "/stats/"+v.Code+"/deadline", nil, url.Values{
		"deadline_date": {"2025-08-01"}, "deadline_time": {"20:00"}, "action": {"save"},
	})
	if status != http.StatusUnauthorized || !strings.Contains(body, `name="pin"`) {
		t.Fatalf("no cookie: status = %d, want 401 PIN page", status)
	}
	if got := mustVoting(t, st, v.Code); got.Deadline == nil || !got.Deadline.Equal(future) {
		t.Fatalf("deadline changed without the PIN: %v", got.Deadline)
	}

	// With the cookie: only the deadline moves.
	cookie := statsLogin(t, ts, v.Code, "1234")
	status, body = postPanelForm(t, ts, "/stats/"+v.Code+"/deadline", cookie, url.Values{
		"deadline_date": {"2025-08-01"}, "deadline_time": {"20:00"}, "action": {"save"},
	})
	if status != http.StatusOK {
		t.Fatalf("save status = %d body = %s", status, body)
	}
	if !strings.Contains(body, "Termin zapisany.") {
		t.Errorf("save: missing the success note: %s", body)
	}
	want := time.Date(2025, 8, 1, 20, 0, 0, 0, testLoc)
	after := mustVoting(t, st, v.Code)
	if after.Deadline == nil || !after.Deadline.Equal(want) {
		t.Fatalf("deadline = %v, want %v", after.Deadline, want)
	}
	if !strings.Contains(body, "2025-08-01 20:00") {
		t.Error("panel header does not show the new deadline")
	}
	if after.Title != v.Title || after.PinHash != v.PinHash ||
		after.VideoIDs != v.VideoIDs || after.VotingKey != v.VotingKey {
		t.Errorf("deadline edit touched more than the deadline: %+v", after)
	}
	catalog, err := st.ListSongs(ctx, v.Code)
	if err != nil || len(catalog) != len(songs) {
		t.Fatalf("catalog = %+v (err %v)", catalog, err)
	}
	if catalog[0].VideoID != "aaaaaaaaaaa" || catalog[0].Artist != "Justyna Steczkowska" ||
		catalog[1].Country != "Armenia" {
		t.Errorf("catalog changed: %+v", catalog)
	}

	// Invalid values: a Polish error, and the stored deadline stays put.
	for name, vals := range map[string]url.Values{
		"hour 24":    {"deadline_date": {"2025-08-02"}, "deadline_time": {"24:00"}, "action": {"save"}},
		"impossible": {"deadline_date": {"2025-02-30"}, "deadline_time": {"10:00"}, "action": {"save"}},
		"no time":    {"deadline_date": {"2025-08-02"}, "action": {"save"}},
		"no date":    {"deadline_time": {"10:00"}, "action": {"save"}},
		"both empty": {"action": {"save"}},
	} {
		status, body = postPanelForm(t, ts, "/stats/"+v.Code+"/deadline", cookie, vals)
		if status != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", name, status)
		}
		if !strings.Contains(body, "Nieprawidłowy termin") {
			t.Errorf("%s: missing the Polish error: %s", name, body)
		}
		if got := mustVoting(t, st, v.Code).Deadline; got == nil || !got.Equal(want) {
			t.Fatalf("%s: deadline written anyway: %v", name, got)
		}
	}

	// Clearing removes the deadline.
	status, body = postPanelForm(t, ts, "/stats/"+v.Code+"/deadline", cookie, url.Values{"action": {"clear"}})
	if status != http.StatusOK {
		t.Fatalf("clear status = %d", status)
	}
	if !strings.Contains(body, "Termin usunięty.") {
		t.Errorf("clear: missing the note: %s", body)
	}
	if got := mustVoting(t, st, v.Code).Deadline; got != nil {
		t.Fatalf("deadline not cleared: %v", got)
	}
	if !strings.Contains(body, "Obecny termin: brak") {
		t.Error("panel does not report the missing deadline")
	}

	// A closed voting opens again when the deadline is extended — and the
	// panel's public view (no cookie) offers no deadline form.
	past := time.Now().Add(-2 * time.Hour).Truncate(time.Minute)
	expired := newVotingWithCatalog(t, st, "Zakończone", "1234",
		[]store.NewSong{{VideoID: "ccccccccccc"}}, &past)
	status, publicBody, _ := getWithCookie(t, ts, "/stats/"+expired.Code, nil)
	if status != http.StatusOK || strings.Contains(publicBody, "Zapisz termin") {
		t.Errorf("public panel: status = %d, deadline form shown = %v",
			status, strings.Contains(publicBody, "Zapisz termin"))
	}
	expiredCookie := statsLogin(t, ts, expired.Code, "1234")
	extended := time.Now().Add(48 * time.Hour).Truncate(time.Minute)
	status, body = postPanelForm(t, ts, "/stats/"+expired.Code+"/deadline", expiredCookie, url.Values{
		"deadline_date": {extended.Format(deadlineDateLayout)},
		"deadline_time": {extended.Format(deadlineClockLayout)},
		"action":        {"save"},
	})
	if status != http.StatusOK {
		t.Fatalf("expired voting: status = %d body = %s", status, body)
	}
	reopened := mustVoting(t, st, expired.Code)
	if reopened.Deadline == nil || !reopened.Deadline.After(time.Now()) || votingClosed(reopened) {
		t.Fatalf("expired voting not reopened: %v", reopened.Deadline)
	}
	if !reopened.Deadline.Equal(extended) {
		t.Fatalf("reopened deadline = %v, want %v", reopened.Deadline, extended)
	}
}

// --- Task 3: copying a voting into a new one ----------------------------------

func TestSongLineForRoundTrip(t *testing.T) {
	year2025, year2014 := 2025, 2014
	songs := []store.VotingSong{
		{VideoID: "aaaaaaaaaaa", Country: "Polska", Year: &year2025, Artist: "Justyna Steczkowska", Title: "GAJA"},
		{VideoID: "bbbbbbbbbbb", Country: "Armenia", Year: &year2014, Artist: "Aram MP3", Title: "Not Alone"},
		// No country/year: the artist line stands alone.
		{VideoID: "ccccccccccc", Artist: "Someone", Title: "Something"},
		// Nothing but the id: the bare link carries the song.
		{VideoID: "ddddddddddd"},
		// A country/year without names has no parsable shape; the line keeps
		// the link, the review step refills the names.
		{VideoID: "eeeeeeeeeee", Country: "Polska", Year: &year2025},
	}
	for _, song := range songs {
		line := songLineFor(song)
		if !strings.HasPrefix(line, "https") && !strings.HasSuffix(line, "https://www.youtube.com/watch?v="+song.VideoID) {
			t.Errorf("line %q does not end with the canonical link", line)
		}
		parsed := voting.ParseSongLine(line)
		if parsed.VideoID != song.VideoID {
			t.Errorf("line %q parsed id = %q, want %q", line, parsed.VideoID, song.VideoID)
		}
		wantYear := 0
		if song.Year != nil {
			wantYear = *song.Year
		}
		// The nameless-country row is the documented exception.
		nameless := song.Artist == "" && song.Title == ""
		wantCountry, wantArtist, wantTitle := song.Country, song.Artist, song.Title
		wantY := wantYear
		if nameless {
			wantCountry, wantArtist, wantTitle, wantY = "", "", "", 0
		}
		if parsed.Country != wantCountry || parsed.Year != wantY ||
			parsed.Artist != wantArtist || parsed.Title != wantTitle {
			t.Errorf("line %q round-trips to %+v, want country %q year %d artist %q title %q",
				line, parsed, wantCountry, wantY, wantArtist, wantTitle)
		}
	}
}

func TestCreatePrefillFromVoting(t *testing.T) {
	ts, st := newTestServer(Config{Location: testLoc})
	defer ts.Close()

	songs := []store.NewSong{
		{VideoID: "aaaaaaaaaaa", Country: "Polska", Year: 2025, Artist: "Justyna Steczkowska", Title: "GAJA"},
		{VideoID: "bbbbbbbbbbb", Country: "Armenia", Year: 2014, Artist: "Aram MP3", Title: "Not Alone"},
		{VideoID: "ccccccccccc"},
		{VideoID: "ddddddddddd", Artist: "Someone", Title: "Something"},
	}
	v := newVotingWithCatalog(t, st, "Oryginał", "1234", songs, nil)

	status, body, _ := get(t, ts, "/create?from="+v.Code)
	if status != http.StatusOK {
		t.Fatalf("GET /create?from= status = %d", status)
	}
	videos := textareaContent(t, body)
	for _, want := range []string{
		"Polska 2025 - Justyna Steczkowska - GAJA https://www.youtube.com/watch?v=aaaaaaaaaaa",
		"Armenia 2014 - Aram MP3 - Not Alone https://www.youtube.com/watch?v=bbbbbbbbbbb",
		"Someone - Something https://www.youtube.com/watch?v=ddddddddddd",
		"https://www.youtube.com/watch?v=ccccccccccc",
	} {
		if !strings.Contains(videos, want) {
			t.Errorf("prefilled textarea missing %q\ngot: %q", want, videos)
		}
	}
	if got, want := strings.Count(videos, "https://www.youtube.com/watch?v="), len(songs); got != want {
		t.Errorf("prefilled %d links, want %d", got, want)
	}
	if !strings.Contains(body, "Utwory skopiowane z głosowania <code>"+v.Code+"</code>") {
		t.Error("page does not say where the songs came from")
	}
	// The title and the PIN are deliberately not copied: they belong to the
	// new voting.
	if !strings.Contains(body, `name="title" maxlength="200" required value=""`) {
		t.Error("title was prefilled")
	}
	if strings.Contains(body, "Oryginał") {
		t.Error("the old title leaked into the new wizard")
	}
	if !strings.Contains(body, `name="pin" required value=""`) {
		t.Error("PIN was prefilled")
	}

	// Unknown and malformed codes prefill nothing at all.
	for _, from := range []string{"zzzzzzzz", "abc", "..%2F..", url.QueryEscape("<script>")} {
		status, body, _ = get(t, ts, "/create?from="+from)
		if status != http.StatusOK {
			t.Fatalf("from=%q: status = %d", from, status)
		}
		if got := textareaContent(t, body); got != "" {
			t.Errorf("from=%q prefilled %q, want an empty wizard", from, got)
		}
		if strings.Contains(body, "Utwory skopiowane") {
			t.Errorf("from=%q claims a copy", from)
		}
	}
}

func TestCreateCopyFlow(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{Location: testLoc})
	defer ts.Close()

	songs := []store.NewSong{
		{VideoID: "aaaaaaaaaaa", Country: "Polska", Year: 2025, Artist: "Justyna Steczkowska", Title: "GAJA"},
		{VideoID: "bbbbbbbbbbb", Country: "Armenia", Year: 2014, Artist: "Aram MP3", Title: "Not Alone"},
	}
	original := newVotingWithCatalog(t, st, "Oryginał", "1234", songs, nil)

	// The panel offers the copy link.
	cookie := statsLogin(t, ts, original.Code, "1234")
	status, panel, _ := getWithCookie(t, ts, "/stats/"+original.Code, cookie)
	if status != http.StatusOK {
		t.Fatalf("panel status = %d", status)
	}
	if !strings.Contains(panel, `href="/create?from=`+original.Code+`"`) {
		t.Error("panel has no copy link")
	}
	if !strings.Contains(panel, "Skopiuj do nowego głosowania") {
		t.Error("copy button has no label")
	}

	// Copy: the wizard arrives with this voting's lines.
	_, body, _ := get(t, ts, "/create?from="+original.Code)
	videos := textareaContent(t, body)

	// Adjust nothing but the title and the PIN, then preview and save.
	vals := wizardValues("Kopia", videos, "9999")
	status, body = postWizard(t, ts, "/create/preview", vals)
	if status != http.StatusOK {
		t.Fatalf("preview status = %d body = %s", status, body)
	}
	for _, want := range []string{
		`name="song_0_id" value="aaaaaaaaaaa"`,
		`name="song_0_country" value="Polska"`,
		`name="song_0_artist" value="Justyna Steczkowska"`,
		`name="song_1_id" value="bbbbbbbbbbb"`,
		`name="song_1_title" value="Not Alone"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview missing %q", want)
		}
	}
	persist := wizardValues("Kopia", videos, "9999")
	persist.Set("songcount", "2")
	persist.Set("song_0_id", "aaaaaaaaaaa")
	persist.Set("song_0_country", "Polska")
	persist.Set("song_0_year", "2025")
	persist.Set("song_0_artist", "Justyna Steczkowska")
	persist.Set("song_0_title", "GAJA")
	persist.Set("song_1_id", "bbbbbbbbbbb")
	persist.Set("song_1_country", "Armenia")
	persist.Set("song_1_year", "2014")
	persist.Set("song_1_artist", "Aram MP3")
	persist.Set("song_1_title", "Not Alone")
	status, body = postWizard(t, ts, "/create/persist", persist)
	if status != http.StatusOK || !strings.Contains(body, "Głosowanie utworzone") {
		t.Fatalf("persist status = %d body = %s", status, body)
	}

	votings, err := st.ListAllVotings(ctx)
	if err != nil || len(votings) != 2 {
		t.Fatalf("votings = %+v (err %v), want the copy next to the original", votings, err)
	}
	if votings[0].Code != original.Code {
		t.Fatalf("original code changed: %q", votings[0].Code)
	}
	copied := votings[1]
	if copied.Code == original.Code {
		t.Fatal("the copy reused the original code")
	}
	if copied.Title != "Kopia" || bcrypt.CompareHashAndPassword([]byte(copied.PinHash), []byte("9999")) != nil {
		t.Errorf("copy carries the wrong title or PIN: %q", copied.Title)
	}
	if copied.VotingKey != original.VotingKey {
		t.Errorf("copy key = %q, want the same songs as %q", copied.VotingKey, original.VotingKey)
	}
	copiedCatalog, err := st.ListSongs(ctx, copied.Code)
	if err != nil || len(copiedCatalog) != len(songs) {
		t.Fatalf("copied catalog = %+v (err %v)", copiedCatalog, err)
	}
	if copiedCatalog[0].VideoID != "aaaaaaaaaaa" || copiedCatalog[1].Title != "Not Alone" {
		t.Errorf("copied catalog lost its names: %+v", copiedCatalog)
	}

	// The original is untouched.
	kept := mustVoting(t, st, original.Code)
	if kept.Title != original.Title || kept.PinHash != original.PinHash ||
		kept.VideoIDs != original.VideoIDs || kept.Deadline != nil {
		t.Errorf("original changed: %+v", kept)
	}
	keptCatalog, err := st.ListSongs(ctx, original.Code)
	if err != nil || len(keptCatalog) != len(songs) {
		t.Fatalf("original catalog = %+v (err %v)", keptCatalog, err)
	}
}
