package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"easy-voting/backend/internal/store"
)

// scheduledVoting stores a voting with a stats PIN, a start date and a creator
// in the fake store (deadline nil = never closes).
func scheduledVoting(t *testing.T, st *memStore, title, videos, pin string,
	startsAt *time.Time, createdBy string) store.Voting {
	t.Helper()
	songs := []store.NewSong{}
	for _, id := range strings.Split(videos, ",") {
		songs = append(songs, store.NewSong{VideoID: id})
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pin), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return newVotingForTest(t, st, title, songs, string(hash), nil, startsAt, createdBy)
}

// TestStartDateVisibility pins the visibility rules of a voting that has not
// started yet: it is missing from the public open list, its short link answers
// the countdown page (200, and nothing about the voting but its start),
// totals/submissions/voters answer 404 like an unknown key, and the send
// endpoint rejects the vote with the chosen 403 + Polish message. Once the start
// date passes, all of it works again.
func TestStartDateVisibility(t *testing.T) {
	ts, st := newTestServer(Config{Location: testLoc})
	defer ts.Close()

	key := "aaaaaaaaaaa,bbbbbbbbbbb"
	future := time.Now().Add(2 * time.Hour)
	scheduled := newVotingForTest(t, st, "Zaplanowane",
		[]store.NewSong{{VideoID: "aaaaaaaaaaa"}, {VideoID: "bbbbbbbbbbb"}},
		"", nil, &future, "")
	running := newVotingForTest(t, st, "Trwające",
		[]store.NewSong{{VideoID: "ccccccccccc"}, {VideoID: "ddddddddddd"}},
		"", nil, nil, "")

	submission := func(code string) string {
		body := `{"voter":"Ala"`
		if code != "" {
			body += `,"code":"` + code + `"`
		}
		return body + `,"ranked":[{"id":"aaaaaaaaaaa","artist":"A","title":"T"}],"unranked":[]}`
	}

	// A scheduled voting whose deadline already passed is not in the closed
	// list either: no public list shows a voting before it opens.
	closedEarly := time.Now().Add(-time.Hour)
	hiddenClosed := newVotingForTest(t, st, "Zamknięte przed startem",
		[]store.NewSong{{VideoID: "jjjjjjjjjjj"}}, "", &closedEarly, &future, "")
	if code, recent, _ := get(t, ts, "/api/votings/recent"); code != http.StatusOK ||
		strings.Contains(recent, hiddenClosed.Code) {
		t.Errorf("recent list shows a voting that has not started: %s", recent)
	}

	// The public open list carries the running voting only.
	code, body, _ := get(t, ts, "/api/votings/open")
	if code != http.StatusOK {
		t.Fatalf("open list: status = %d", code)
	}
	if !strings.Contains(body, running.Code) {
		t.Errorf("open list misses the running voting: %s", body)
	}
	if strings.Contains(body, scheduled.Code) {
		t.Errorf("open list shows a voting that has not started: %s", body)
	}

	// Short link: the countdown page while it has not started.
	if code, body, _ := get(t, ts, "/v/"+scheduled.Code); code != http.StatusOK ||
		!strings.Contains(body, "Głosowanie jeszcze się nie rozpoczęło") {
		t.Errorf("short link of a scheduled voting: status = %d, want the countdown page (body %s)", code, body)
	}
	if code, _, _ := get(t, ts, "/v/"+running.Code); code != http.StatusSeeOther {
		t.Errorf("short link of a running voting: status = %d, want 303", code)
	}

	// The read endpoints hide the voting entirely.
	for _, path := range []string{
		"/api/votings/" + key + "/totals",
		"/api/votings/" + key + "/submissions",
		"/api/votings/" + key + "/voters/Ala",
	} {
		code, body, _ := get(t, ts, path)
		if code != http.StatusNotFound {
			t.Errorf("%s of a scheduled voting: status = %d, want 404", path, code)
		}
		if !strings.Contains(body, hiddenVotingMsg) {
			t.Errorf("%s: body = %q, want %q", path, body, hiddenVotingMsg)
		}
	}

	// The send endpoint rejects with 403 and the Polish message, whether the
	// link carried the code or only the voting key.
	for name, body := range map[string]string{
		"with code": submission(scheduled.Code),
		"key only":  submission(""),
	} {
		code, respBody, _ := postJSON(t, ts, "/api/votings/"+key+"/submissions", body)
		if code != http.StatusForbidden {
			t.Fatalf("%s: status = %d, want 403 (body %s)", name, code, respBody)
		}
		var e struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(respBody), &e); err != nil || e.Error != notStartedMsg {
			t.Errorf("%s: body = %q, want the Polish message %q", name, respBody, notStartedMsg)
		}
	}
	if notStartedMsg != "Głosowanie jeszcze się nie rozpoczęło." {
		t.Errorf("the rejection message changed: %q", notStartedMsg)
	}
	if subs, _ := st.ListSubmissions(context.Background(), key); len(subs) != 0 {
		t.Errorf("the 403 stored %d submissions", len(subs))
	}

	// The stats panel stays reachable with its PIN before the start, and says
	// the voting has not started yet.
	pinVoting := scheduledVoting(t, st, "Zaplanowane z PIN-em", "eeeeeeeeeee,fffffffffff",
		"1234", &future, "")
	code, panelBody, _ := getWithCookie(t, ts, "/stats/"+pinVoting.Code, nil)
	if code != http.StatusOK || !strings.Contains(panelBody, `name="pin"`) {
		t.Fatalf("panel of a scheduled voting: status = %d", code)
	}
	cookie := statsLogin(t, ts, pinVoting.Code, "1234")
	code, panelBody, _ = getWithCookie(t, ts, "/stats/"+pinVoting.Code, cookie)
	if code != http.StatusOK {
		t.Fatalf("panel with cookie: status = %d", code)
	}
	if !strings.Contains(panelBody, "Głosowanie jeszcze się nie rozpoczęło") {
		t.Errorf("the panel does not report the missing start: %s", panelBody)
	}

	// After the start date passes everything opens up.
	if err := st.SetVotingStart(context.Background(), scheduled.Code, time.Now().Add(-time.Second)); err != nil {
		t.Fatalf("start the voting: %v", err)
	}
	if code, _, hdr := get(t, ts, "/v/"+scheduled.Code); code != http.StatusSeeOther {
		t.Errorf("short link after the start: status = %d, want 303 (Location %q)", code, hdr.Get("Location"))
	}
	_, listBody, _ := get(t, ts, "/api/votings/open")
	if !strings.Contains(listBody, scheduled.Code) {
		t.Errorf("open list still hides the started voting: %s", listBody)
	}
	for _, path := range []string{
		"/api/votings/" + key + "/totals",
		"/api/votings/" + key + "/submissions",
		"/api/votings/" + key + "/voters/Ala",
	} {
		if code, _, _ := get(t, ts, path); code != http.StatusOK {
			t.Errorf("%s after the start: status = %d, want 200", path, code)
		}
	}
	if code, respBody, _ := postJSON(t, ts, "/api/votings/"+key+"/submissions",
		submission(scheduled.Code)); code != http.StatusCreated {
		t.Errorf("send after the start: status = %d, want 201 (body %s)", code, respBody)
	}
}

// TestWizardCreatorAndStartRoundTrip covers the two new step-1 blocks: the
// optional creator pair (existing username → its PIN must match, new username →
// the account exists after persist) and the optional start date, which travels
// through the review step and lands in votings.starts_at / votings.created_by.
func TestWizardCreatorAndStartRoundTrip(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{Location: testLoc})
	defer ts.Close()

	// Step 1 renders both new controls.
	code, page, _ := get(t, ts, "/create")
	if code != http.StatusOK {
		t.Fatalf("GET /create: status = %d", code)
	}
	for _, want := range []string{
		"Rozpoczęcie głosowania (opcjonalnie)",
		`type="date" name="start_date"`,
		`name="start_time"`,
		"Twórca (opcjonalnie)",
		`name="creator"`,
		`name="creator_pin"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("step 1 missing %q", want)
		}
	}

	// An existing account with the wrong PIN is rejected on the review step.
	submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola", "aaaaaaaaaaa")
	vals := wizardValues("Z twórcą", "https://youtu.be/eg5RtEX1zJ0", "4321")
	vals.Set("creator", "ola.n")
	vals.Set("creator_pin", "9999")
	code, body := postWizard(t, ts, "/create/preview", vals)
	if code != http.StatusBadRequest || !strings.Contains(body, "Nieprawidłowy PIN dla tej nazwy użytkownika.") {
		t.Fatalf("mismatched creator PIN: status = %d, body = %s", code, body)
	}

	// Half a pair is rejected too.
	half := wizardValues("Z twórcą", "https://youtu.be/eg5RtEX1zJ0", "4321")
	half.Set("creator", "ola.n")
	code, body = postWizard(t, ts, "/create/preview", half)
	if code != http.StatusBadRequest || !strings.Contains(body, "Podaj nazwę użytkownika i PIN twórcy") {
		t.Fatalf("half a creator pair: status = %d, body = %s", code, body)
	}

	// The happy path: a new creator account plus a start date, both carried
	// through the review step.
	vals = wizardValues("Z twórcą", "https://youtu.be/eg5RtEX1zJ0", "4321")
	vals.Set("creator", "nowy.tworca")
	vals.Set("creator_pin", "7777")
	vals.Set("start_date", "2025-07-01")
	vals.Set("start_time", "21:15")
	vals.Set("deadline_date", "2025-07-04")
	vals.Set("deadline_time", "20:00")
	code, body = postWizard(t, ts, "/create/preview", vals)
	if code != http.StatusOK {
		t.Fatalf("preview: status = %d, body = %s", code, body)
	}
	if !strings.Contains(body, `name="start" value="2025-07-01T21:15"`) {
		t.Errorf("preview does not carry the assembled start date: %s", body)
	}
	if !strings.Contains(body, `name="creator" value="nowy.tworca"`) ||
		!strings.Contains(body, `name="creator_pin" value="7777"`) {
		t.Errorf("preview does not carry the creator pair: %s", body)
	}
	if !strings.Contains(body, "Rozpoczęcie: 2025-07-01T21:15") {
		t.Errorf("preview does not show the start date: %s", body)
	}

	// Persist: the voting carries both, and the account exists afterwards.
	vals.Set("songcount", "1")
	vals.Set("song_0_id", "eg5RtEX1zJ0")
	code, body = postWizard(t, ts, "/create/persist", vals)
	if code != http.StatusOK {
		t.Fatalf("persist: status = %d, body = %s", code, body)
	}
	votings, _ := st.ListAllVotings(ctx)
	if len(votings) != 1 {
		t.Fatalf("votings = %d, want 1 (the vote of ola.n is not a voting)", len(votings))
	}
	created := votings[0]
	if created.CreatedBy != "nowy.tworca" {
		t.Errorf("CreatedBy = %q, want the creator username", created.CreatedBy)
	}
	wantStart := time.Date(2025, 7, 1, 21, 15, 0, 0, testLoc)
	if !created.StartsAt.Equal(wantStart) {
		t.Errorf("StartsAt = %v, want %v", created.StartsAt, wantStart)
	}
	wantDeadline := time.Date(2025, 7, 4, 20, 0, 0, 0, testLoc)
	if created.Deadline == nil || !created.Deadline.Equal(wantDeadline) {
		t.Errorf("Deadline = %v, want %v", created.Deadline, wantDeadline)
	}
	if _, err := st.GetUserAuth(ctx, "nowy.tworca"); err != nil {
		t.Errorf("the new creator account does not exist: %v", err)
	}

	// A voting without a creator and without a start date starts now.
	bare := wizardValues("Bez twórcy", "https://youtu.be/ChkJpnOgIwQ", "4321")
	bare.Set("songcount", "1")
	bare.Set("song_0_id", "ChkJpnOgIwQ")
	if code, body := postWizard(t, ts, "/create/persist", bare); code != http.StatusOK {
		t.Fatalf("persist without creator: status = %d, body = %s", code, body)
	}
	all, _ := st.ListAllVotings(ctx)
	last := all[len(all)-1]
	if last.CreatedBy != "" {
		t.Errorf("CreatedBy = %q, want empty", last.CreatedBy)
	}
	if !last.Started(time.Now()) {
		t.Errorf("a voting without a start date does not start now: %v", last.StartsAt)
	}
}

// TestWizardRejectsBadStartDate pins the start-date validation: a date without
// a time (or a value the pair cannot hold) re-renders step 1 with a Polish
// error instead of creating anything.
func TestWizardRejectsBadStartDate(t *testing.T) {
	ts, st := newTestServer(Config{Location: testLoc})
	defer ts.Close()

	vals := wizardValues("Zły start", "https://youtu.be/eg5RtEX1zJ0", "4321")
	vals.Set("start_date", "2025-07-01")
	code, body := postWizard(t, ts, "/create/preview", vals)
	if code != http.StatusBadRequest || !strings.Contains(body, "Nieprawidłowe rozpoczęcie") {
		t.Fatalf("date without a time: status = %d, body = %s", code, body)
	}
	vals = wizardValues("Zły start", "https://youtu.be/eg5RtEX1zJ0", "4321")
	vals.Set("start", "kiedyś")
	code, body = postWizard(t, ts, "/create/preview", vals)
	if code != http.StatusBadRequest || !strings.Contains(body, "Nieprawidłowy format rozpoczęcia.") {
		t.Fatalf("unparsable start: status = %d, body = %s", code, body)
	}
	if votings, _ := st.ListAllVotings(context.Background()); len(votings) != 0 {
		t.Errorf("a rejected start date created %d votings", len(votings))
	}
}

// TestMeCreatedVotings covers the dashboard's "Utworzone głosowania" section: it
// lists the account's own votings only, with both dates and the Polish status
// word the server derives.
func TestMeCreatedVotings(t *testing.T) {
	ts, st := newTestServer(Config{Location: testLoc})
	defer ts.Close()

	// ola.n creates votings for an existing account with its PIN.
	submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola", "aaaaaaaaaaa")
	future := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	closed := time.Now().Add(-time.Hour).Truncate(time.Second)
	notStarted := newVotingForTest(t, st, "Zaplanowane", []store.NewSong{{VideoID: "eeeeeeeeeee"}},
		"", nil, &future, "ola.n")
	running := newVotingForTest(t, st, "Trwające", []store.NewSong{{VideoID: "fffffffffff"}},
		"", nil, nil, "ola.n")
	finished := newVotingForTest(t, st, "Zakończone", []store.NewSong{{VideoID: "ggggggggggg"}},
		"", &closed, nil, "ola.n")
	stranger := newVotingForTest(t, st, "Cudze głosowanie", []store.NewSong{{VideoID: "hhhhhhhhhhh"}},
		"", nil, &future, "ktos.inny")

	cookie := meLogin(t, ts, "ola.n", "1234")
	code, body, _ := getWithCookie(t, ts, "/me", cookie)
	if code != http.StatusOK {
		t.Fatalf("dashboard: status = %d", code)
	}
	if !strings.Contains(body, "Utworzone głosowania") {
		t.Errorf("the dashboard has no created-votings section: %s", body)
	}
	for _, want := range []string{
		"Zaplanowane", "Trwające", "Zakończone",
		"Nierozpoczęte", "Trwa",
		"/v/" + notStarted.Code, "/v/" + running.Code, "/v/" + finished.Code,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
	if strings.Contains(body, stranger.Code) || strings.Contains(body, "Cudze głosowanie") {
		t.Errorf("the dashboard lists another account's voting: %s", body)
	}
	// The not-started voting is listed with its start date.
	if !strings.Contains(body, notStarted.StartsAt.Format("2006-01-02 15:04")) {
		t.Errorf("the not-started voting shows no start date: %s", body)
	}

	// An account that created nothing sees the section's empty state.
	submitWithAccount(t, ts, "iiiiiiiiiii", "ewa.n", "1234", "Ewa", "iiiiiiiiiii")
	ewaCookie := meLogin(t, ts, "ewa.n", "1234")
	code, ewaBody, _ := getWithCookie(t, ts, "/me", ewaCookie)
	if code != http.StatusOK {
		t.Fatalf("second dashboard: status = %d", code)
	}
	if !strings.Contains(ewaBody, "Nie utworzyłeś jeszcze żadnego głosowania.") {
		t.Errorf("the empty state is missing: %s", ewaBody)
	}
}

// TestStatsPanelStartEdit covers the panel's start-date editor: without the
// panel cookie nothing is written (401 PIN page), with it a save moves the date,
// an unusable date is rejected in Polish, and "Rozpocznij teraz" opens the
// voting immediately.
func TestStatsPanelStartEdit(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{Location: testLoc})
	defer ts.Close()

	future := time.Now().Add(72 * time.Hour).Truncate(time.Minute)
	v := scheduledVoting(t, st, "Półfinał 1", "aaaaaaaaaaa,bbbbbbbbbbb", "1234", &future, "")

	// Without the cookie the panel asks for the PIN and writes nothing.
	status, body := postPanelForm(t, ts, "/stats/"+v.Code+"/start", nil, url.Values{
		"start_date": {"2025-08-01"}, "start_time": {"20:00"}, "action": {"save"},
	})
	if status != http.StatusUnauthorized || !strings.Contains(body, `name="pin"`) {
		t.Fatalf("no cookie: status = %d, want 401 PIN page", status)
	}
	if got := mustVoting(t, st, v.Code); !got.StartsAt.Equal(future) {
		t.Fatalf("the start date changed without the PIN: %v", got.StartsAt)
	}

	// With the cookie: only the start date moves.
	cookie := statsLogin(t, ts, v.Code, "1234")
	status, body = postPanelForm(t, ts, "/stats/"+v.Code+"/start", cookie, url.Values{
		"start_date": {"2025-08-01"}, "start_time": {"20:00"}, "action": {"save"},
	})
	if status != http.StatusOK {
		t.Fatalf("save status = %d, body = %s", status, body)
	}
	if !strings.Contains(body, "Rozpoczęcie zapisane.") {
		t.Errorf("save: missing the success note: %s", body)
	}
	want := time.Date(2025, 8, 1, 20, 0, 0, 0, testLoc)
	after := mustVoting(t, st, v.Code)
	if !after.StartsAt.Equal(want) {
		t.Fatalf("StartsAt = %v, want %v", after.StartsAt, want)
	}
	if !strings.Contains(body, "Obecne rozpoczęcie: 2025-08-01 20:00") {
		t.Errorf("the panel does not show the new start date: %s", body)
	}
	if after.Title != v.Title || after.PinHash != v.PinHash || after.VideoIDs != v.VideoIDs {
		t.Errorf("the start edit touched more than the start date: %+v", after)
	}
	if catalog, _ := st.ListSongs(ctx, v.Code); len(catalog) != 2 {
		t.Errorf("catalog = %+v", catalog)
	}

	// Unusable values: a Polish error and no write.
	for name, vals := range map[string]url.Values{
		"hour 24":    {"start_date": {"2025-08-02"}, "start_time": {"24:00"}, "action": {"save"}},
		"impossible": {"start_date": {"2025-02-30"}, "start_time": {"10:00"}, "action": {"save"}},
		"no time":    {"start_date": {"2025-08-02"}, "action": {"save"}},
		"both empty": {"action": {"save"}},
	} {
		status, body = postPanelForm(t, ts, "/stats/"+v.Code+"/start", cookie, vals)
		if status != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", name, status)
		}
		if !strings.Contains(body, "Nieprawidłowe rozpoczęcie") {
			t.Errorf("%s: missing the Polish error: %s", name, body)
		}
		if got := mustVoting(t, st, v.Code); !got.StartsAt.Equal(want) {
			t.Fatalf("%s: start date written anyway: %v", name, got.StartsAt)
		}
	}

	// "Rozpocznij teraz" opens the voting immediately, so the public short
	// link works again.
	status, body = postPanelForm(t, ts, "/stats/"+v.Code+"/start", cookie, url.Values{"action": {"clear"}})
	if status != http.StatusOK {
		t.Fatalf("clear status = %d", status)
	}
	if !strings.Contains(body, "Głosowanie rozpoczęte teraz.") {
		t.Errorf("clear: missing the note: %s", body)
	}
	now := mustVoting(t, st, v.Code)
	if !now.Started(time.Now()) {
		t.Fatalf("the voting did not start: %v", now.StartsAt)
	}
	if code, _, _ := get(t, ts, "/v/"+v.Code); code != http.StatusSeeOther {
		t.Errorf("short link after starting: status = %d, want 303", code)
	}
}

// TestVotelessCleanupSparesCreatorAccount covers the panel's vote deletion for
// an account that created a voting: its last vote going away must not delete the
// account (the voting still names it), and its dashboard keeps working.
func TestVotelessCleanupSparesCreatorAccount(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{Location: testLoc})
	defer ts.Close()

	key := "aaaaaaaaaaa"
	// ola.n creates a voting (the wizard's creator field) and votes in it.
	if err := st.EnsureUser(ctx, store.Account{Username: "ola.n", Pin: "1234"}); err != nil {
		t.Fatalf("ensure creator: %v", err)
	}
	owned := scheduledVoting(t, st, "Głosowanie Oli", "aaaaaaaaaaa", "1234", nil, "ola.n")
	submitWithAccount(t, ts, key, "ola.n", "1234", "Ola", "aaaaaaaaaaa")

	cookie := statsLogin(t, ts, owned.Code, "1234")
	subs, _ := st.ListSubmissions(ctx, key)
	if len(subs) != 1 {
		t.Fatalf("submissions = %d, want 1", len(subs))
	}
	status, _, hdr := postWithCookie(t, ts, "/stats/"+owned.Code+"/votes/delete/confirm", cookie,
		voteDeleteForm(subs[0].ID))
	if status != http.StatusSeeOther || !strings.Contains(hdr.Get("Location"), "/stats/"+owned.Code) {
		t.Fatalf("vote delete: status = %d, location = %q", status, hdr.Get("Location"))
	}
	if _, err := st.GetUserAuth(ctx, "ola.n"); err != nil {
		t.Fatalf("the creator account was deleted with its last vote: %v", err)
	}

	meCookie := meLogin(t, ts, "ola.n", "1234")
	code, body, _ := getWithCookie(t, ts, "/me", meCookie)
	if code != http.StatusOK || !strings.Contains(body, "Głosowanie Oli") {
		t.Fatalf("the creator's dashboard: status = %d, body = %s", code, body)
	}
}
