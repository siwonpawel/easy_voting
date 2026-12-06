package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"easy-voting/backend/internal/store"
)

// The organizer typed this voting's PIN when creating it, so the stats panel
// opens on the creator's session alone: no PIN page, and the management forms
// work straight away. The PIN stays as the second key — for a voter, for a
// co-organizer without the account, and for the author signed out on a shared
// machine.

// pinPageMarker is the PIN page's own heading, absent from the open panel.
const pinPageMarker = "Panel organizatora — podaj PIN głosowania"

// createVotingFor creates a voting whose stats PIN is `pin` and whose creator
// account is `createdBy` ("" for an ownerless one).
func createVotingFor(t *testing.T, st *memStore, title, videos, pin, createdBy string) store.Voting {
	t.Helper()
	v := createVotingWithPIN(t, st, title, videos, pin)
	v.CreatedBy = createdBy
	st.mu.Lock()
	st.votings[v.Code] = v
	st.mu.Unlock()
	return v
}

func TestStatsPanelAuthorNeedsNoPIN(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	ctx := context.Background()
	for _, acct := range []store.Account{
		{Username: "autorka", Pin: "2025", DisplayName: "Autorka"},
		{Username: "ktos.inny", Pin: "7777"},
	} {
		if err := st.EnsureUser(ctx, acct); err != nil {
			t.Fatalf("ensure user %s: %v", acct.Username, err)
		}
	}
	v := createVotingFor(t, st, "Autorskie głosowanie", "ChkJpnOgIwQ,c0kP074Mw0k", "4821", "autorka")

	// Anonymous: the PIN page, exactly as before.
	code, body, _ := get(t, ts, "/stats/"+v.Code)
	if code != http.StatusOK || !strings.Contains(body, pinPageMarker) {
		t.Fatalf("anonymous GET /stats: status = %d, has PIN page = %v",
			code, strings.Contains(body, pinPageMarker))
	}

	// The creator's session opens the panel with no PIN typed anywhere.
	author := meLogin(t, ts, "autorka", "2025")
	code, body, _ = getWithCookie(t, ts, "/stats/"+v.Code, author)
	if code != http.StatusOK {
		t.Fatalf("author GET /stats: status = %d", code)
	}
	if strings.Contains(body, pinPageMarker) {
		t.Error("the creator still got the PIN page")
	}
	for _, want := range []string{"Zalogowany jako twórca tego głosowania — PIN nie jest potrzebny",
		"Zarządzanie", "Rozpoczęcie głosowania"} {
		if !strings.Contains(body, want) {
			t.Errorf("author panel missing %q", want)
		}
	}

	// The dashboard offers the same way in: a "Statystyki" link per created
	// voting, which lands on the panel that needs no PIN for this session.
	code, body, _ = getWithCookie(t, ts, mePath, author)
	if code != http.StatusOK || !strings.Contains(body, `href="/stats/`+v.Code+`"`) {
		t.Errorf("dashboard has no stats link for the created voting (status = %d)", code)
	}

	// A different signed-in account is not the author: the PIN page stands.
	other := meLogin(t, ts, "ktos.inny", "7777")
	code, body, _ = getWithCookie(t, ts, "/stats/"+v.Code, other)
	if code != http.StatusOK || !strings.Contains(body, pinPageMarker) {
		t.Errorf("another account: status = %d, has PIN page = %v", code, strings.Contains(body, pinPageMarker))
	}

	// The organizer's own POST forms accept the creator's session too: the
	// deadline editor saves without a panel cookie.
	code, body, _ = postFormAuthCookie(t, ts, "/stats/"+v.Code+"/deadline", author,
		url.Values{"deadline_date": {"2099-01-02"}, "deadline_time": {"20:00"}, "action": {"save"}})
	if code != http.StatusOK {
		t.Fatalf("author deadline POST: status = %d", code)
	}
	if !strings.Contains(body, "Termin zapisany.") {
		t.Errorf("author deadline POST was not accepted: %s", firstLine(body))
	}
	saved, err := st.GetVoting(ctx, v.Code)
	if err != nil {
		t.Fatalf("reload voting: %v", err)
	}
	if saved.Deadline == nil || saved.Deadline.Format("2006-01-02 15:04") != "2099-01-02 20:00" {
		t.Errorf("deadline = %v, want 2099-01-02 20:00", saved.Deadline)
	}

	// Without the session the same POST is refused (401 and the PIN page), so
	// the bypass is the account, never the route.
	code, body, _ = postFormAuth(t, ts, "/stats/"+v.Code+"/deadline", "", "",
		url.Values{"deadline_date": {"2099-01-03"}, "deadline_time": {"21:00"}, "action": {"save"}})
	if code != http.StatusUnauthorized || !strings.Contains(body, pinPageMarker) {
		t.Errorf("anonymous deadline POST: status = %d, has PIN page = %v", code, strings.Contains(body, pinPageMarker))
	}

	// The PIN still works for everyone else, and still works for the author on
	// another machine: the panel cookie path is untouched.
	code, _, hdr := postFormAuth(t, ts, "/stats/"+v.Code, "", "", url.Values{"pin": {"4821"}})
	if code != http.StatusSeeOther {
		t.Fatalf("PIN login: status = %d, want 303", code)
	}
	var panel *http.Cookie
	for _, c := range (&http.Response{Header: hdr}).Cookies() {
		if c.Name == statsCookieName {
			panel = c
		}
	}
	if panel == nil {
		t.Fatalf("PIN login set no %s cookie: %v", statsCookieName, hdr.Values("Set-Cookie"))
	}
	code, body, _ = getWithCookie(t, ts, "/stats/"+v.Code, panel)
	if code != http.StatusOK || strings.Contains(body, pinPageMarker) {
		t.Errorf("panel cookie: status = %d, has PIN page = %v", code, strings.Contains(body, pinPageMarker))
	}
	if strings.Contains(body, "Zalogowany jako twórca tego głosowania") {
		t.Error("a PIN-opened panel claims the creator's session")
	}
}

// A voting made before accounts were recorded on votings has no author: only
// its PIN opens the panel, whoever is signed in.
func TestStatsPanelOwnerlessVotingStaysBehindThePIN(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	if err := st.EnsureUser(context.Background(), store.Account{Username: "ktos", Pin: "1234"}); err != nil {
		t.Fatal(err)
	}
	v := createVotingWithPIN(t, st, "Bez twórcy", "ChkJpnOgIwQ", "9999")
	cookie := meLogin(t, ts, "ktos", "1234")
	code, body, _ := getWithCookie(t, ts, "/stats/"+v.Code, cookie)
	if code != http.StatusOK || !strings.Contains(body, pinPageMarker) {
		t.Errorf("ownerless voting: status = %d, has PIN page = %v", code, strings.Contains(body, pinPageMarker))
	}
}
