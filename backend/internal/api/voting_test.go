package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// dashCredsCfg is the config for a test server with the dashboard enabled.
var dashCredsCfg = Config{DashboardUser: "admin", DashboardPass: "secret"}

// postFormAuth posts a form-encoded body with the given basic credentials.
func postFormAuth(t *testing.T, ts *httptest.Server, path, user, pass string, vals url.Values) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(vals.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if user != "" || pass != "" {
		req.SetBasicAuth(user, pass)
	}
	return doRequest(t, ts, req)
}

var codeShape = regexp.MustCompile(`^[0-9A-Za-z]{8}$`)

func TestCreateVotingFormHappyPath(t *testing.T) {
	ts, st := newTestServer(dashCredsCfg)
	defer ts.Close()

	deadline := time.Now().Add(24 * time.Hour)
	code, _, _ := postFormAuth(t, ts, "/dashboard/votings", "admin", "secret", url.Values{
		"title":    {"Ćwierćfinał 1"},
		"videos":   {"https://www.youtube.com/watch?v=zyxwVUTS987\nhttps://youtu.be/abcdEFGH123\nQQQ-wwwWW11"},
		"deadline": {deadline.Format("2006-01-02T15:04")},
	})
	if code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", code)
	}
	votings, _ := st.ListAllVotings(context.Background())
	if len(votings) != 1 {
		t.Fatalf("stored %d votings, want 1", len(votings))
	}
	v := votings[0]
	if v.Title != "Ćwierćfinał 1" {
		t.Errorf("title = %q", v.Title)
	}
	if v.VideoIDs != "zyxwVUTS987,abcdEFGH123,QQQ-wwwWW11" {
		t.Errorf("video_ids = %q (order must be preserved)", v.VideoIDs)
	}
	if !codeShape.MatchString(v.Code) {
		t.Errorf("code %q does not match the 8-char base62 shape", v.Code)
	}
	if v.Deadline == nil {
		t.Fatal("deadline not stored")
	}
}

func TestCreateVotingFormNoDeadline(t *testing.T) {
	ts, st := newTestServer(dashCredsCfg)
	defer ts.Close()
	code, _, _ := postFormAuth(t, ts, "/dashboard/votings", "admin", "secret", url.Values{
		"title":  {"Finał"},
		"videos": {"abcdEFGH123"},
	})
	if code != http.StatusSeeOther {
		t.Fatalf("status = %d", code)
	}
	votings, _ := st.ListAllVotings(context.Background())
	if len(votings) != 1 || votings[0].Deadline != nil {
		t.Fatalf("votings = %+v, want one with nil deadline", votings)
	}
}

func TestCreateVotingFormValidation(t *testing.T) {
	tests := []struct {
		name          string
		vals          url.Values
		wantErr       string
		wantKeptTitle string
	}{
		{"missing title", url.Values{"title": {"   "}, "videos": {"abcdEFGH123"}}, "Podaj tytuł głosowania.", ""},
		{"title too long", url.Values{"title": {strings.Repeat("x", 201)}, "videos": {"abcdEFGH123"}}, "co najwyżej 200 znaków", strings.Repeat("x", 201)},
		{"no videos", url.Values{"title": {"T"}}, "Podaj co najmniej jeden film.", "T"},
		{"only invalid videos", url.Values{"title": {"T"}, "videos": {"https://vimeo.com/1\nshortid"}}, "Nieprawidłowe wpisy", "T"},
		{"bad deadline", url.Values{"title": {"T"}, "videos": {"abcdEFGH123"}, "deadline": {"jutro"}}, "Nieprawidłowy format terminu.", "T"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, st := newTestServer(dashCredsCfg)
			defer ts.Close()
			code, body, _ := postFormAuth(t, ts, "/dashboard/votings", "admin", "secret", tt.vals)
			if code != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s", code, body)
			}
			if !strings.Contains(body, tt.wantErr) {
				t.Errorf("body missing %q:\n%s", tt.wantErr, body)
			}
			if !strings.Contains(body, `value="`+tt.wantKeptTitle+`"`) {
				t.Errorf("body does not keep the entered title %q", tt.wantKeptTitle)
			}
			if n, _ := st.ListAllVotings(context.Background()); len(n) != 0 {
				t.Errorf("invalid voting was stored")
			}
			if tt.name == "only invalid videos" {
				if !strings.Contains(body, "https://vimeo.com/1") {
					t.Errorf("error does not name the invalid entries:\n%s", body)
				}
			}
		})
	}
}

func TestManagementRoutesRequireAuth(t *testing.T) {
	// Dashboard disabled: management routes answer 404.
	ts, _ := newTestServer(Config{})
	defer ts.Close()
	code, _, _ := postFormAuth(t, ts, "/dashboard/votings", "admin", "secret", url.Values{
		"title": {"T"}, "videos": {"abcdEFGH123"},
	})
	if code != http.StatusNotFound {
		t.Errorf("create with dashboard off: status = %d, want 404", code)
	}
	code, _, _ = postFormAuth(t, ts, "/dashboard/votings/AbCdEf12/delete", "admin", "secret", nil)
	if code != http.StatusNotFound {
		t.Errorf("delete with dashboard off: status = %d, want 404", code)
	}

	// Dashboard enabled: no credentials -> 401 with challenge.
	ts2, _ := newTestServer(dashCredsCfg)
	defer ts2.Close()
	code, body, hdr := postFormAuth(t, ts2, "/dashboard/votings", "", "", url.Values{
		"title": {"T"}, "videos": {"abcdEFGH123"},
	})
	if code != http.StatusUnauthorized {
		t.Errorf("create without creds: status = %d, want 401", code)
	}
	if got := hdr.Get("WWW-Authenticate"); got != `Basic realm="eurovision"` {
		t.Errorf("WWW-Authenticate = %q", got)
	}
	if !strings.Contains(body, "Wymagana autoryzacja.") {
		t.Errorf("401 body = %q", body)
	}
	code, _, _ = postFormAuth(t, ts2, "/dashboard/votings/AbCdEf12/delete", "admin", "wrong", nil)
	if code != http.StatusUnauthorized {
		t.Errorf("delete with wrong creds: status = %d, want 401", code)
	}
}

func TestShortLinkRedirect(t *testing.T) {
	ts, st := newTestServer(dashCredsCfg)
	defer ts.Close()

	created, err := st.CreateVoting(context.Background(), "Ćwierćfinał 2",
		"zyxwVUTS987,abcdEFGH123,QQQ-wwwWW11", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Without PUBLIC_BASE_URL: the request's scheme + host.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v/"+created.Code, nil)
	code, _, hdr := doRequest(t, ts, req)
	if code != http.StatusSeeOther {
		t.Fatalf("status = %d", code)
	}
	// httptest servers run on http://<host:port>.
	want := "http://" + req.URL.Host + "/?v=zyxwVUTS987,abcdEFGH123,QQQ-wwwWW11&api=http://" + req.URL.Host + "&c=" + created.Code
	if got := hdr.Get("Location"); got != want {
		t.Errorf("Location = %q\nwant          %q", got, want)
	}

	// Unknown code -> 404, and the route is public (no auth needed, and it
	// works with the dashboard disabled).
	code, _, _ = get(t, ts, "/v/nope1234")
	if code != http.StatusNotFound {
		t.Errorf("unknown code: status = %d, want 404", code)
	}

	// With PUBLIC_BASE_URL: links use it as the base.
	ts2, st2 := newTestServer(Config{PublicBaseURL: "https://vote.example.com"})
	defer ts2.Close()
	created2, err := st2.CreateVoting(context.Background(), "Ćwierćfinał 2",
		"zyxwVUTS987,abcdEFGH123,QQQ-wwwWW11", nil)
	if err != nil {
		t.Fatal(err)
	}
	req2, _ := http.NewRequest(http.MethodGet, ts2.URL+"/v/"+created2.Code, nil)
	code, _, hdr = doRequest(t, ts2, req2)
	if code != http.StatusSeeOther {
		t.Fatalf("status = %d", code)
	}
	want2 := "https://vote.example.com/?v=zyxwVUTS987,abcdEFGH123,QQQ-wwwWW11&api=https://vote.example.com&c=" + created2.Code
	if got := hdr.Get("Location"); got != want2 {
		t.Errorf("Location = %q\nwant           %q", got, want2)
	}

	// X-Forwarded-Proto upgrade (no PUBLIC_BASE_URL).
	ts3, st3 := newTestServer(Config{})
	defer ts3.Close()
	created3, err := st3.CreateVoting(context.Background(), "Ćwierćfinał 2",
		"zyxwVUTS987,abcdEFGH123,QQQ-wwwWW11", nil)
	if err != nil {
		t.Fatal(err)
	}
	req3, _ := http.NewRequest(http.MethodGet, ts3.URL+"/v/"+created3.Code, nil)
	req3.Header.Set("X-Forwarded-Proto", "https")
	code, _, hdr = doRequest(t, ts3, req3)
	if code != http.StatusSeeOther {
		t.Fatalf("status = %d", code)
	}
	if got := hdr.Get("Location"); !strings.HasPrefix(got, "https://") {
		t.Errorf("Location = %q, want https base", got)
	}

	// The short link works with the dashboard disabled too.
	ts4, st4 := newTestServer(Config{})
	defer ts4.Close()
	created4, _ := st4.CreateVoting(context.Background(), "Finał", "abcdEFGH123,zyxwVUTS987", nil)
	code, _, hdr = get(t, ts4, "/v/"+created4.Code)
	if code != http.StatusSeeOther {
		t.Fatalf("dashboard disabled: status = %d", code)
	}
	if !strings.Contains(hdr.Get("Location"), "c="+created4.Code) {
		t.Errorf("Location = %q", hdr.Get("Location"))
	}
}

func TestDashboardShowsManagedVotings(t *testing.T) {
	ts, st := newTestServer(dashCredsCfg)
	defer ts.Close()

	created, _ := st.CreateVoting(context.Background(), "Ćwierćfinał 1", "zyxwVUTS987,abcdEFGH123", nil)
	// One submission for that voting's key.
	postJSON(t, ts, "/api/votings/abcdEFGH123,zyxwVUTS987/submissions",
		`{"voter":"Alice","ranked":[{"id":"zyxwVUTS987","artist":"A","title":"T"},{"id":"abcdEFGH123","artist":"B","title":"U"}],"unranked":[]}`)

	code, body, _ := getWithAuth(t, ts, "/dashboard", "admin", "secret")
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	for _, want := range []string{
		"Zarządzanie głosowaniami",
		"Utwórz głosowanie",
		"Ćwierćfinał 1",
		created.Code,
		"/v/" + created.Code,
		"<td>1</td>", // Liczba głosów for the managed voting
		"Usuń",
		"—", // deadline column
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
}

func TestDeleteVoting(t *testing.T) {
	ts, st := newTestServer(dashCredsCfg)
	defer ts.Close()

	created, _ := st.CreateVoting(context.Background(), "Ćwierćfinał 3", "abcdEFGH123,zyxwVUTS987", nil)
	key := "abcdEFGH123,zyxwVUTS987"
	postJSON(t, ts, "/api/votings/"+key+"/submissions",
		`{"voter":"Alice","ranked":[{"id":"abcdEFGH123","artist":"A","title":"T"}],"unranked":[{"id":"zyxwVUTS987","artist":"B","title":"U"}]}`)

	code, _, hdr := postFormAuth(t, ts, "/dashboard/votings/"+created.Code+"/delete", "admin", "secret", nil)
	if code != http.StatusSeeOther {
		t.Fatalf("status = %d", code)
	}
	if got := hdr.Get("Location"); got != "/dashboard" {
		t.Errorf("Location = %q", got)
	}
	if votings, _ := st.ListAllVotings(context.Background()); len(votings) != 0 {
		t.Errorf("voting still present: %+v", votings)
	}
	// The submissions survive the delete...
	subs, _ := st.ListSubmissions(context.Background(), key)
	if len(subs) != 1 {
		t.Errorf("submissions were deleted: %d left", len(subs))
	}
	// ...but the short link no longer resolves.
	if code, _, _ = get(t, ts, "/v/"+created.Code); code != http.StatusNotFound {
		t.Errorf("short link status after delete = %d, want 404", code)
	}
}

func TestDeadlineEnforcement(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	key := "aaaaaaaaaaa,bbbbbbbbbbb"
	body := func(code string) string {
		return `{"voter":"Alice","code":"` + code + `","ranked":[{"id":"aaaaaaaaaaa","artist":"A","title":"T"}],"unranked":[{"id":"bbbbbbbbbbb","artist":"B","title":"U"}]}`
	}

	past := time.Now().Add(-time.Hour)
	future := time.Now().Add(time.Hour)
	pastVoting, _ := st.CreateVoting(context.Background(), "Zakończone", "aaaaaaaaaaa,bbbbbbbbbbb", &past)
	futureVoting, _ := st.CreateVoting(context.Background(), "Trwające", "aaaaaaaaaaa,bbbbbbbbbbb", &future)

	// Passed deadline -> 410 with the contract error.
	code, respBody, _ := postJSON(t, ts, "/api/votings/"+key+"/submissions", body(pastVoting.Code))
	if code != http.StatusGone {
		t.Fatalf("past deadline: status = %d, body = %s", code, respBody)
	}
	var e struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(respBody), &e); err != nil || e.Error != "voting deadline passed" {
		t.Errorf("410 body = %q", respBody)
	}

	// Future deadline -> 201.
	code, respBody, _ = postJSON(t, ts, "/api/votings/"+key+"/submissions", body(futureVoting.Code))
	if code != http.StatusCreated {
		t.Fatalf("future deadline: status = %d, body = %s", code, respBody)
	}

	// Absent code -> 201, exactly as before.
	code, _, _ = postJSON(t, ts, "/api/votings/"+key+"/submissions", `{"voter":"Bob","ranked":[{"id":"aaaaaaaaaaa","artist":"A","title":"T"}],"unranked":[{"id":"bbbbbbbbbbb","artist":"B","title":"U"}]}`)
	if code != http.StatusCreated {
		t.Errorf("absent code: status = %d, want 201", code)
	}

	// Unknown code -> 201 (no deadline check).
	code, _, _ = postJSON(t, ts, "/api/votings/"+key+"/submissions", body("nope1234"))
	if code != http.StatusCreated {
		t.Errorf("unknown code: status = %d, want 201", code)
	}

	// A voting without a deadline never blocks, even with its code sent.
	noDeadline, _ := st.CreateVoting(context.Background(), "Bez terminu", "aaaaaaaaaaa,bbbbbbbbbbb", nil)
	code, _, _ = postJSON(t, ts, "/api/votings/"+key+"/submissions", body(noDeadline.Code))
	if code != http.StatusCreated {
		t.Errorf("no deadline voting: status = %d, want 201", code)
	}

	// Nothing was stored for the 410 case.
	subs, _ := st.ListSubmissions(context.Background(), key)
	if len(subs) != 4 {
		t.Errorf("stored %d submissions, want 4 (the 410 must not store)", len(subs))
	}

	// Old ?v= links (voting keys never created via the dashboard) keep working.
	otherKey := "ccccccccccc"
	code, _, _ = postJSON(t, ts, "/api/votings/"+otherKey+"/submissions",
		`{"voter":"Carol","ranked":[{"id":"ccccccccccc","artist":"C","title":"W"}],"unranked":[]}`)
	if code != http.StatusCreated {
		t.Errorf("plain ?v= voting: status = %d, want 201", code)
	}
}
