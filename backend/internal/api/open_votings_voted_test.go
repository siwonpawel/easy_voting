package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"easy-voting/backend/internal/store"
	"easy-voting/backend/internal/voting"
)

// The home page's "Otwarte głosowania" list can say whether the browser's own
// account already voted in each voting. The flag rides on the public list, so
// it is only there for a request that carries the account session: an anonymous
// visitor gets the list it always got, and the page never claims "not voted" for
// somebody it cannot identify.

// listVotedFlags decodes one list answer into code → voted (nil = absent).
func listVotedFlags(t *testing.T, code int, body string) map[string]*bool {
	t.Helper()
	if code != http.StatusOK {
		t.Fatalf("GET /api/votings/open: status = %d", code)
	}
	var payload struct {
		Votings []struct {
			Code  string `json:"code"`
			Voted *bool  `json:"voted"`
		} `json:"votings"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	flags := make(map[string]*bool, len(payload.Votings))
	for _, entry := range payload.Votings {
		flags[entry.Code] = entry.Voted
	}
	return flags
}

func TestOpenVotingsVotedFlag(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	ctx := context.Background()

	voted := createVotingWithPIN(t, st, "Zagłosowane", "ChkJpnOgIwQ,c0kP074Mw0k", "1234")
	other := createVotingWithPIN(t, st, "Nietknięte", "eg5RtEX1zJ0,V-Di9A28e5E", "4321")

	// The account votes in one of the two, through the public API.
	if err := st.EnsureUser(ctx, store.Account{Username: "ola.lista", Pin: "2025", DisplayName: "Ola"}); err != nil {
		t.Fatalf("ensure user: %v", err)
	}
	body := `{"voter":"Ola","ranked":[{"id":"ChkJpnOgIwQ","position":1}],` +
		`"username":"ola.lista","pin":"2025","code":"` + voted.Code + `"}`
	req, err := http.NewRequest(http.MethodPost,
		ts.URL+"/api/votings/"+voting.VotingKeyFromIDs([]string{"ChkJpnOgIwQ", "c0kP074Mw0k"})+"/submissions",
		strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if code, page, _ := doRequest(t, ts, req); code != http.StatusCreated {
		t.Fatalf("submission: status = %d, body %q", code, firstLine(page))
	}

	// Anonymous: no flag at all, in any entry.
	code, page, _ := get(t, ts, "/api/votings/open")
	flags := listVotedFlags(t, code, page)
	for _, c := range []string{voted.Code, other.Code} {
		if value, ok := flags[c]; ok && value != nil {
			t.Errorf("anonymous list carries voted=%v for %s", *value, c)
		}
	}

	// Signed in: true where the account voted, false where it did not.
	cookie := meLogin(t, ts, "ola.lista", "2025")
	code, page, _ = getWithCookie(t, ts, "/api/votings/open", cookie)
	flags = listVotedFlags(t, code, page)
	if flags[voted.Code] == nil || !*flags[voted.Code] {
		t.Errorf("voted flag for %s = %v, want true", voted.Code, flags[voted.Code])
	}
	if flags[other.Code] == nil || *flags[other.Code] {
		t.Errorf("voted flag for %s = %v, want false", other.Code, flags[other.Code])
	}

	// Another account's list says false for both: the flag is per session.
	if err := st.EnsureUser(ctx, store.Account{Username: "ktos.lista", Pin: "9999"}); err != nil {
		t.Fatalf("ensure user: %v", err)
	}
	stranger := meLogin(t, ts, "ktos.lista", "9999")
	code, page, _ = getWithCookie(t, ts, "/api/votings/open", stranger)
	flags = listVotedFlags(t, code, page)
	if flags[voted.Code] == nil || *flags[voted.Code] {
		t.Errorf("another account sees voted=%v for %s, want false", flags[voted.Code], voted.Code)
	}
}
