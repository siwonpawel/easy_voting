package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// --- A. voter history --------------------------------------------------------

func TestVoterHistoryHappyPath(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	key := testKey
	post := func(voter, top string) {
		postJSON(t, ts, "/api/votings/"+key+"/submissions",
			`{"voter":"`+voter+`","ranked":[{"id":"`+top+`","artist":"A","title":"T"}],"unranked":[{"id":"bbbbbbbbbbb","artist":"B","title":"U"}]}`)
	}
	post("Ala", "aaaaaaaaaaa")
	post("Bob", "aaaaaaaaaaa")
	post("Ala", "ccccccccccc")
	post("Ala", "aaaaaaaaaaa")

	code, body, hdr := get(t, ts, "/api/votings/"+key+"/voters/Ala")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	if got := hdr.Get("Content-Type"); !strings.Contains(got, "application/json") {
		t.Errorf("Content-Type = %q", got)
	}
	var hist struct {
		Voter       string `json:"voter"`
		Count       int    `json:"count"`
		Submissions []struct {
			ID        int64  `json:"id"`
			CreatedAt string `json:"createdAt"`
			Ranked    []struct {
				ID     string `json:"id"`
				Points int    `json:"points"`
			} `json:"ranked"`
			Unranked []map[string]any `json:"unranked"`
		} `json:"submissions"`
	}
	if err := json.Unmarshal([]byte(body), &hist); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, body)
	}
	if hist.Voter != "Ala" || hist.Count != 3 {
		t.Errorf("voter=%q count=%d, want Ala/3", hist.Voter, hist.Count)
	}
	if len(hist.Submissions) != 3 {
		t.Fatalf("returned %d submissions, want 3", len(hist.Submissions))
	}
	// Newest first: Ala's ids are 1, 3 and 4 (Bob got 2).
	if hist.Submissions[0].ID != 4 || hist.Submissions[1].ID != 3 || hist.Submissions[2].ID != 1 {
		t.Errorf("order = %d,%d,%d, want 4,3,1",
			hist.Submissions[0].ID, hist.Submissions[1].ID, hist.Submissions[2].ID)
	}
	// RFC3339 dates, points from the stored payload.
	if _, err := time.Parse(time.RFC3339, hist.Submissions[0].CreatedAt); err != nil {
		t.Errorf("createdAt not RFC3339: %q", hist.Submissions[0].CreatedAt)
	}
	if got := hist.Submissions[0].Ranked[0].ID; got != "aaaaaaaaaaa" {
		t.Errorf("newest ranked[0].id = %q, want aaaaaaaaaaa", got)
	}
	if len(hist.Submissions[0].Ranked) != 1 || len(hist.Submissions[0].Unranked) != 1 {
		t.Errorf("ranked/unranked shape wrong: %+v", hist.Submissions[0])
	}
	_ = st
}

func TestVoterHistoryTruncationAtFifty(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	for i := 0; i < 55; i++ {
		postJSON(t, ts, "/api/votings/aaaaaaaaaaa/submissions",
			`{"voter":"Maraton","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`)
	}
	code, body, _ := get(t, ts, "/api/votings/aaaaaaaaaaa/voters/Maraton")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	var hist struct {
		Count       int `json:"count"`
		Submissions []struct {
			ID int64 `json:"id"`
		} `json:"submissions"`
	}
	if err := json.Unmarshal([]byte(body), &hist); err != nil {
		t.Fatal(err)
	}
	if hist.Count != 55 {
		t.Errorf("count = %d, want 55 (total, not truncated)", hist.Count)
	}
	if len(hist.Submissions) != 50 {
		t.Errorf("returned %d submissions, want 50", len(hist.Submissions))
	}
	if hist.Submissions[0].ID != 55 {
		t.Errorf("first = id %d, want 55 (newest)", hist.Submissions[0].ID)
	}
}

func TestVoterHistoryEmptyAndInvalid(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	// No submissions at all: empty list and count 0.
	code, body, _ := get(t, ts, "/api/votings/"+testKey+"/voders/Nobody")
	_ = body
	code, body, _ = get(t, ts, "/api/votings/"+testKey+"/voters/Nobody")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	if !strings.Contains(body, `"count":0`) || !strings.Contains(body, `"submissions":[]`) {
		t.Errorf("empty history = %s", body)
	}

	// Invalid voting key -> 400.
	code, _, _ = get(t, ts, "/api/votings/not-a-key/voters/Nobody")
	if code != http.StatusBadRequest {
		t.Errorf("invalid key status = %d, want 400", code)
	}

	// The name is trimmed and matched case-sensitively.
	postJSON(t, ts, "/api/votings/aaaaaaaaaaa/submissions",
		`{"voter":"Ola","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`)
	code, body, _ = get(t, ts, "/api/votings/aaaaaaaaaaa/voters/%20%20Ola%20")
	if code != http.StatusOK || !strings.Contains(body, `"count":1`) {
		t.Errorf("trimmed name status=%d body=%s", code, body)
	}
	code, body, _ = get(t, ts, "/api/votings/aaaaaaaaaaa/voters/ola")
	if code != http.StatusOK || !strings.Contains(body, `"count":0`) {
		t.Errorf("case-sensitive match failed: %s", body)
	}
}

func TestVoterHistoryCORS(t *testing.T) {
	ts, _ := newTestServer(Config{AllowedOrigins: []string{"*"}})
	defer ts.Close()
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/votings/"+testKey+"/voters/Ala", nil)
	req.Header.Set("Origin", "https://example.com")
	_, _, hdr := doRequest(t, ts, req)
	if got := hdr.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q", got)
	}
}

// --- B. user accounts --------------------------------------------------------

func submitWithAccount(t *testing.T, ts *httptest.Server, key, username, pin, voter, top string) (int, string) {
	t.Helper()
	body := `{"voter":` + jsonString(voter) +
		`,"username":` + jsonString(username) +
		`,"pin":` + jsonString(pin) +
		`,"ranked":[{"id":"` + top + `","artist":"A","title":"T"}],"unranked":[]}`
	code, respBody, _ := postJSON(t, ts, "/api/votings/"+key+"/submissions", body)
	return code, respBody
}

// jsonString is a tiny helper for building request bodies.
func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestAccountCreateOnFirstVote(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()

	code, body := submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola Nowak", "aaaaaaaaaaa")
	if code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	auth, err := st.GetUserAuth(ctx, "ola.n")
	if err != nil {
		t.Fatalf("user not created: %v", err)
	}
	if auth.DisplayName != "Ola Nowak" {
		t.Errorf("display name = %q, want Ola Nowak", auth.DisplayName)
	}
	if bcrypt.CompareHashAndPassword([]byte(auth.PinHash), []byte("1234")) != nil {
		t.Error("pin hash does not verify against 1234")
	}
	// The submission is linked.
	subs, err := st.ListUserSubmissions(ctx, "ola.n")
	if err != nil || len(subs) != 1 {
		t.Fatalf("user submissions = %d (err %v), want 1", len(subs), err)
	}
	if subs[0].Payload.Voter != "Ola Nowak" {
		t.Errorf("linked submission voter = %q", subs[0].Payload.Voter)
	}
}

func TestAccountWrongPin(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola", "aaaaaaaaaaa")
	code, body := submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "9999", "Ola", "aaaaaaaaaaa")
	if code != http.StatusUnauthorized {
		t.Fatalf("status = %d", code)
	}
	if !strings.Contains(body, "invalid pin") {
		t.Errorf("body = %s", body)
	}
	// The rejected vote was not stored.
	_, listBody, _ := get(t, ts, "/api/votings/aaaaaaaaaaa/submissions")
	if strings.Count(listBody, `"voter":"Ola"`) != 1 {
		t.Errorf("rejected submission stored anyway: %s", listBody)
	}
}

func TestAccountRightPinSecondVote(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()

	// First vote creates the account with an empty voter name.
	postJSON(t, ts, "/api/votings/aaaaaaaaaaa/submissions",
		`{"voter":"","username":"ola.n","pin":"1234","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`)
	// Second vote with the right pin fills the empty display name.
	code, _ := submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola Nowak", "aaaaaaaaaaa")
	if code != http.StatusCreated {
		t.Fatalf("second vote status = %d", code)
	}
	auth, _ := st.GetUserAuth(ctx, "ola.n")
	if auth.DisplayName != "Ola Nowak" {
		t.Errorf("display name not filled: %q", auth.DisplayName)
	}
	// A third vote does NOT overwrite the non-empty display name.
	submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ktoś Inny", "aaaaaaaaaaa")
	auth, _ = st.GetUserAuth(ctx, "ola.n")
	if auth.DisplayName != "Ola Nowak" {
		t.Errorf("display name overwritten: %q", auth.DisplayName)
	}
	subs, _ := st.ListUserSubmissions(ctx, "ola.n")
	if len(subs) != 3 {
		t.Errorf("user has %d submissions, want 3", len(subs))
	}
}

func TestAccountFieldValidation(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	tests := []struct {
		name string
		body string
	}{
		{"username only", `{"voter":"X","username":"ola","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
		{"pin only", `{"voter":"X","pin":"1234","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
		{"username too short", `{"voter":"X","username":"ol","pin":"1234","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
		{"username too long", `{"voter":"X","username":"` + strings.Repeat("a", 65) + `","pin":"1234","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
		{"username bad chars", `{"voter":"X","username":"olą!","pin":"1234","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
		{"pin too short", `{"voter":"X","username":"ola","pin":"123","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
		{"pin too long", `{"voter":"X","username":"ola","pin":"123456789","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
		{"pin not digits", `{"voter":"X","username":"ola","pin":"12a4","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, body, _ := postJSON(t, ts, "/api/votings/aaaaaaaaaaa/submissions", tt.body)
			if code != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s", code, body)
			}
			if !strings.Contains(body, "username and pin must be provided together") {
				t.Errorf("body = %s", body)
			}
		})
	}
}

// --- GET /me -------------------------------------------------------------------

func TestMeAuth(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola", "aaaaaaaaaaa")

	check401 := func(name string, req *http.Request) {
		t.Helper()
		code, _, hdr := doRequest(t, ts, req)
		if code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, code)
		}
		if got := hdr.Get("WWW-Authenticate"); got != `Basic realm="eurovision-user"` {
			t.Errorf("%s: WWW-Authenticate = %q", name, got)
		}
	}

	// No credentials.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/me", nil)
	check401("no creds", req)
	// Unknown user.
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/me", nil)
	req.SetBasicAuth("ghost", "1234")
	check401("unknown user", req)
	// Wrong pin.
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/me", nil)
	req.SetBasicAuth("ola.n", "0000")
	check401("wrong pin", req)

	// Correct credentials -> 200 with the user's page.
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/me", nil)
	req.SetBasicAuth("ola.n", "1234")
	code, body, hdr := doRequest(t, ts, req)
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if got := hdr.Get("Content-Type"); !strings.Contains(got, "text/html") {
		t.Errorf("Content-Type = %q", got)
	}
	for _, want := range []string{"Twoje głosowania", "Ola", "12 pkt"} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q", want)
		}
	}
	// The route is always on — even with the admin dashboard disabled
	// (which is the default here: no DASHBOARD_USER/PASS set).
}

func TestMeRendersSubmissionsAcrossVotings(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	// Two managed votings plus one codeless voting; the user votes in all.
	created1, _ := st.CreateVoting(context.Background(), "Ćwierćfinał 1", "aaaaaaaaaaa,bbbbbbbbbbb", nil)
	created2, _ := st.CreateVoting(context.Background(), "Ćwierćfinał 2", "ccccccccccc,ddddddddddd", nil)
	submitWithAccount(t, ts, "aaaaaaaaaaa,bbbbbbbbbbb", "ola.n", "1234", "Ola", "aaaaaaaaaaa")
	submitWithAccount(t, ts, "ccccccccccc,ddddddddddd", "ola.n", "1234", "Ola", "ccccccccccc")
	postJSON(t, ts, "/api/votings/eeeeeeeeeee,ffffffffffg/submissions",
		`{"voter":"Ola","username":"ola.n","pin":"1234","ranked":[{"id":"eeeeeeeeeee","artist":"E","title":"EE"}],"unranked":[{"id":"ffffffffffg","artist":"","title":""}]}`)

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/me", nil)
	req.SetBasicAuth("ola.n", "1234")
	code, body, _ := doRequest(t, ts, req)
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	// Titles resolved from the managed votings, the codeless one falls
	// back to its voting key; sections are newest first.
	if !strings.Contains(body, "Ćwierćfinał 1") || !strings.Contains(body, "Ćwierćfinał 2") {
		t.Errorf("managed voting titles missing:\n%s", body)
	}
	if !strings.Contains(body, "eeeeeeeeeee") {
		t.Errorf("codeless voting key missing")
	}
	idx1 := strings.Index(body, "Ćwierćfinał 1")
	idx2 := strings.Index(body, "Ćwierćfinał 2")
	idx3 := strings.Index(body, "eeeeeeeeeee")
	if !(idx3 < idx2 && idx2 < idx1) {
		t.Errorf("submissions not newest first: idx codeless=%d, qf2=%d, qf1=%d", idx3, idx2, idx1)
	}
	if !strings.Contains(body, "Poza rankingiem: 1") {
		t.Errorf("unranked count missing")
	}
	_ = body
	_ = created1
	_ = created2
}

func TestMeEmptyState(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()
	// A user exists (created through a vote) but the empty state is about
	// submissions; use a fresh user via store-level creation through a vote
	// then delete its submission is overkill — instead check a user with no
	// submissions: create account via a vote in voting X, then verify the
	// page of a second user created directly in the fake.
	st.mu.Lock()
	hash, err := bcrypt.GenerateFromPassword([]byte("9911"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	st.users["pusto"] = &fakeUser{Username: "pusto", PinHash: string(hash), DisplayName: "Pusto"}
	st.mu.Unlock()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/me", nil)
	req.SetBasicAuth("pusto", "9911")
	code, body, _ := doRequest(t, ts, req)
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if !strings.Contains(body, "Nie masz jeszcze żadnych głosów.") {
		t.Errorf("empty state missing:\n%s", body)
	}
}

func TestMeWorksAlongsideStaticDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>SPA</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	ts, _ := newTestServer(Config{StaticDir: dir})
	defer ts.Close()

	submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola", "aaaaaaaaaaa")

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/me", nil)
	req.SetBasicAuth("ola.n", "1234")
	code, _, _ := doRequest(t, ts, req)
	if code != http.StatusOK {
		t.Errorf("/me with STATIC_DIR set: status = %d, want 200", code)
	}
	// The static SPA still works at /.
	code, body, _ := get(t, ts, "/")
	if code != http.StatusOK || !strings.Contains(body, "SPA") {
		t.Errorf("static / status = %d body = %q", code, body)
	}
	// History endpoint unaffected.
	code, _, _ = get(t, ts, "/api/votings/aaaaaaaaaaa/voters/Ola")
	if code != http.StatusOK {
		t.Errorf("history with STATIC_DIR: %d", code)
	}
}

func TestAdminDashboardShowsUser(t *testing.T) {
	ts, _ := newTestServer(dashCredsCfg)
	defer ts.Close()
	submitWithAccount(t, ts, testKey, "ola.n", "1234", "Ola", "aaaaaaaaaaa")

	_, body, _ := getWithAuth(t, ts, "/dashboard", "admin", "secret")
	if !strings.Contains(body, "(user: ola.n)") {
		t.Errorf("linked user not shown next to the voter name")
	}
}
