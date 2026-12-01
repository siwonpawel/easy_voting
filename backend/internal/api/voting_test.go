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

func TestShortLinkRedirect(t *testing.T) {
	ts, st := newTestServer(Config{})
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

	// Nothing was stored for the 410 case, and the repeated "Alice" votes
	// replace each other ("newest wins"), so the two voters leave two rows.
	subs, _ := st.ListSubmissions(context.Background(), key)
	if len(subs) != 2 {
		t.Errorf("stored %d submissions, want 2 (the 410 must not store, a repeat replaces)", len(subs))
	}

	// Old ?v= links (voting keys never created via the dashboard) keep working.
	otherKey := "ccccccccccc"
	code, _, _ = postJSON(t, ts, "/api/votings/"+otherKey+"/submissions",
		`{"voter":"Carol","ranked":[{"id":"ccccccccccc","artist":"C","title":"W"}],"unranked":[]}`)
	if code != http.StatusCreated {
		t.Errorf("plain ?v= voting: status = %d, want 201", code)
	}
}
