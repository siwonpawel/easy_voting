package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
	// The zone database is embedded so Europe/Warsaw resolves on every machine
	// the tests run on, whatever its /usr/share/zoneinfo holds.
	_ "time/tzdata"

	"golang.org/x/crypto/bcrypt"

	"easy-voting/backend/internal/store"
)

// testLoc is the app timezone the timezone-sensitive tests run their server in:
// a fixed zone that observes DST, so an assertion about a December or a July
// wall clock no longer depends on the machine running the tests (UTC on a CI
// runner, Europe/Warsaw on a developer's laptop).
//
// The columns are TIMESTAMPTZ, so the zoneless values the organizer types are
// the only place a zone enters the system: parseDeadline reads them in
// Config.Location and the pages render them back in it. These tests pin that
// pairing; the DST cases at the bottom document what a nonexistent or ambiguous
// wall clock resolves to.
var testLoc = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		panic("timezone_test: cannot load Europe/Warsaw: " + err.Error())
	}
	return loc
}()

// utcStamp formats an instant the way the assertion messages spell it out.
func utcStamp(t *testing.T, ts time.Time) string {
	t.Helper()
	return ts.UTC().Format(time.RFC3339)
}

// TestWizardTimesAreReadInAppTimezone is the acceptance case of the plan: 21:00
// typed on a winter date means 21:00 in the app's zone (20:00Z in CET), and the
// same wall clock in July is 19:00Z (CEST). Before Config.Location existed the
// value went through time.Local, so a container running in UTC stored 21:00Z and
// showed the organizer 22:00.
func TestWizardTimesAreReadInAppTimezone(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		date    string
		wantUTC string
	}{
		{name: "winter is CET", date: "2026-12-12", wantUTC: "2026-12-12T20:00:00Z"},
		{name: "summer is CEST", date: "2026-07-04", wantUTC: "2026-07-04T19:00:00Z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, st := newTestServer(Config{Location: testLoc})
			defer ts.Close()

			vals := wizardValues("Czas", wizardVideos, "1234")
			vals.Set("start_date", tt.date)
			vals.Set("start_time", "21:00")
			vals.Set("songcount", "1")
			vals.Set("song_0_id", "eg5RtEX1zJ0")
			code, body := postWizard(t, ts, "/create/persist", vals)
			if code != http.StatusOK {
				t.Fatalf("persist: status = %d, body = %s", code, body)
			}
			votings, err := st.ListAllVotings(ctx)
			if err != nil || len(votings) != 1 {
				t.Fatalf("votings = %v (err %v)", votings, err)
			}
			if got := utcStamp(t, votings[0].StartsAt); got != tt.wantUTC {
				t.Fatalf("21:00 on %s stored as %s, want %s", tt.date, got, tt.wantUTC)
			}
			// The wall clock the organizer typed survives the round trip.
			if got := votings[0].StartsAt.In(testLoc).Format("2006-01-02 15:04"); got != tt.date+" 21:00" {
				t.Errorf("stored start reads back as %q in %s, want %q", got, testLoc, tt.date+" 21:00")
			}
		})
	}
}

// TestPanelTimesAreReadInAppTimezone covers the same values through the panel's
// two editors: POST /stats/{code}/start and POST /stats/{code}/deadline must read
// their date + time pair in the app zone too, and render it back unchanged.
func TestPanelTimesAreReadInAppTimezone(t *testing.T) {
	songs := []store.NewSong{
		{VideoID: "aaaaaaaaaaa", Country: "Polska", Year: 2025, Artist: "Justyna Steczkowska", Title: "GAJA"},
	}
	tests := []struct {
		name      string
		handler   string // the route under /stats/{code}/
		dateField string
		wantUTC   string
		date      string
	}{
		{name: "start winter", handler: "start", dateField: "start_date", date: "2026-12-12", wantUTC: "2026-12-12T20:00:00Z"},
		{name: "start summer", handler: "start", dateField: "start_date", date: "2026-07-04", wantUTC: "2026-07-04T19:00:00Z"},
		{name: "deadline winter", handler: "deadline", dateField: "deadline_date", date: "2026-12-12", wantUTC: "2026-12-12T20:00:00Z"},
		{name: "deadline summer", handler: "deadline", dateField: "deadline_date", date: "2026-07-04", wantUTC: "2026-07-04T19:00:00Z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, st := newTestServer(Config{Location: testLoc})
			defer ts.Close()
			v := newVotingWithCatalog(t, st, "Czas", "1234", songs, nil)
			cookie := statsLogin(t, ts, v.Code, "1234")

			vals := url.Values{
				tt.dateField: {tt.date},
				"action":     {"save"},
			}
			if tt.handler == "start" {
				vals.Set("start_time", "21:00")
			} else {
				vals.Set("deadline_time", "21:00")
			}
			status, body := postPanelForm(t, ts, "/stats/"+v.Code+"/"+tt.handler, cookie, vals)
			if status != http.StatusOK {
				t.Fatalf("%s: status = %d, body = %s", tt.handler, status, body)
			}
			after := mustVoting(t, st, v.Code)
			stored := after.StartsAt
			if tt.handler == "deadline" {
				if after.Deadline == nil {
					t.Fatalf("%s: no deadline stored", tt.handler)
				}
				stored = *after.Deadline
			}
			if got := utcStamp(t, stored); got != tt.wantUTC {
				t.Fatalf("%s: 21:00 on %s stored as %s, want %s", tt.handler, tt.date, got, tt.wantUTC)
			}
			if !strings.Contains(body, tt.date+" 21:00") {
				t.Errorf("%s: the panel does not show %q: %s", tt.handler, tt.date+" 21:00", body)
			}
		})
	}
}

// TestPanelEditorsPrefillInAppTimezone pins the editor prefill against the value
// the database actually returns: pgx hands a TIMESTAMPTZ back in UTC, so both
// editors (start and deadline) must convert it before filling their controls.
// Rendering the stored instant raw showed 20:00 for a deadline saved as 21:00.
func TestPanelEditorsPrefillInAppTimezone(t *testing.T) {
	tests := []struct {
		name     string
		stored   time.Time // the instant as the database returns it
		wantDate string
	}{
		{name: "winter", stored: time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC), wantDate: "2026-12-12"},
		{name: "summer", stored: time.Date(2026, 7, 4, 19, 0, 0, 0, time.UTC), wantDate: "2026-07-04"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, st := newTestServer(Config{Location: testLoc})
			defer ts.Close()
			hash, err := bcrypt.GenerateFromPassword([]byte("1234"), bcrypt.MinCost)
			if err != nil {
				t.Fatal(err)
			}
			// start and deadline both carry the UTC instant, as pgx returns it.
			v := newVotingForTest(t, st, "Czas", []store.NewSong{{VideoID: "aaaaaaaaaaa"}},
				string(hash), &tt.stored, &tt.stored, "")

			status, body, _ := getWithCookie(t, ts, "/stats/"+v.Code, statsLogin(t, ts, v.Code, "1234"))
			if status != http.StatusOK {
				t.Fatalf("panel status = %d, body = %s", status, body)
			}
			for _, want := range []string{
				`<input type="date" name="start_date" value="` + tt.wantDate + `">`,
				`<input type="date" name="deadline_date" value="` + tt.wantDate + `">`,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("editor prefill missing %q", want)
				}
			}
			if got := strings.Count(body, `<option value="21:00" selected>`); got != 2 {
				t.Errorf("21:00 is selected in %d of the two time selects, want 2", got)
			}
			if !strings.Contains(body, tt.wantDate+" 21:00") {
				t.Errorf("the panel header does not show %q", tt.wantDate+" 21:00")
			}
		})
	}
}

// TestDSTWallClocksPinned documents what a wall clock inside a DST transition
// resolves to. Neither is a bug to fix here — Go normalizes a nonexistent time
// and picks one of the two ambiguous ones — but the behaviour is part of the
// contract, so it is pinned rather than left to chance.
func TestDSTWallClocksPinned(t *testing.T) {
	srv := New(nil, Config{Location: testLoc})

	// Spring forward (2026-03-29): 02:00 CET jumps to 03:00 CEST, so 02:30 does
	// not exist. Go shifts it by the gap: the same instant as 03:30 CEST.
	gap, err := srv.parseDeadline("2026-03-29T02:30")
	if err != nil || gap == nil {
		t.Fatalf("parseDeadline(spring gap) = %v, %v", gap, err)
	}
	if got := utcStamp(t, *gap); got != "2026-03-29T01:30:00Z" {
		t.Errorf("02:30 on the spring-forward night = %s, want 2026-03-29T01:30:00Z", got)
	}
	if got := gap.In(testLoc).Format("2006-01-02 15:04 MST"); got != "2026-03-29 03:30 CEST" {
		t.Errorf("02:30 on the spring-forward night renders as %q, want %q", got, "2026-03-29 03:30 CEST")
	}

	// Fall back (2026-10-25): 03:00 CEST returns to 02:00 CET, so 02:30 happens
	// twice. Go resolves it to the second, standard-time occurrence (CET), one
	// hour after the first.
	ambiguous, err := srv.parseDeadline("2026-10-25T02:30")
	if err != nil || ambiguous == nil {
		t.Fatalf("parseDeadline(fall back) = %v, %v", ambiguous, err)
	}
	if got := utcStamp(t, *ambiguous); got != "2026-10-25T01:30:00Z" {
		t.Errorf("02:30 on the fall-back night = %s, want 2026-10-25T01:30:00Z (the CET occurrence)", got)
	}
	if got := ambiguous.In(testLoc).Format("2006-01-02 15:04 MST"); got != "2026-10-25 02:30 CET" {
		t.Errorf("02:30 on the fall-back night renders as %q, want %q", got, "2026-10-25 02:30 CET")
	}
}

// TestRFC3339TimesStayAbsolute: an RFC3339 value carries its own offset, so it is
// read as that instant no matter what the app zone is — only the zoneless
// "YYYY-MM-DDTHH:MM" wire value is wall clock.
func TestRFC3339TimesStayAbsolute(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		raw     string
		wantUTC string
	}{
		{name: "zulu", raw: "2026-12-12T21:00:00Z", wantUTC: "2026-12-12T21:00:00Z"},
		{name: "offset", raw: "2026-12-12T21:00:00+05:00", wantUTC: "2026-12-12T16:00:00Z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, st := newTestServer(Config{Location: testLoc})
			defer ts.Close()

			vals := wizardValues("Czas", wizardVideos, "1234")
			vals.Set("start", tt.raw)
			vals.Set("songcount", "1")
			vals.Set("song_0_id", "eg5RtEX1zJ0")
			code, body := postWizard(t, ts, "/create/persist", vals)
			if code != http.StatusOK {
				t.Fatalf("persist: status = %d, body = %s", code, body)
			}
			votings, err := st.ListAllVotings(ctx)
			if err != nil || len(votings) != 1 {
				t.Fatalf("votings = %v (err %v)", votings, err)
			}
			if got := utcStamp(t, votings[0].StartsAt); got != tt.wantUTC {
				t.Fatalf("%s stored as %s, want %s", tt.raw, got, tt.wantUTC)
			}
		})
	}
}

// TestLocationDefaultsToProcessZone keeps the unset case honest: without
// Config.Location the server keeps reading and rendering in time.Local, which is
// what every deployment did before APP_TIMEZONE existed.
func TestLocationDefaultsToProcessZone(t *testing.T) {
	if got := New(nil, Config{}).loc; got != time.Local {
		t.Errorf("Config{} resolves to %v, want time.Local (%v)", got, time.Local)
	}
	if got := New(nil, Config{Location: testLoc}).loc; got != testLoc {
		t.Errorf("Config{Location: %v} resolves to %v", testLoc, got)
	}
}
