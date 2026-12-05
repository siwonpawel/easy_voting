package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"easy-voting/backend/internal/store"
)

// TestShortLinkCountdownPage covers the page a not-started voting's short link
// renders: 200 with the planned start, a live countdown and the site chrome,
// and nothing else about the voting. Everything the app hides before a voting
// opens stays hidden — the other endpoints keep answering 404 / 403 — and once
// the start passes the link redirects to the SPA as it always did.
func TestShortLinkCountdownPage(t *testing.T) {
	ts, st := newTestServer(Config{Location: testLoc})
	defer ts.Close()

	start := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	scheduled := newVotingForTest(t, st, "Tajny tytuł finału",
		[]store.NewSong{{VideoID: "aaaaaaaaaaa"}, {VideoID: "bbbbbbbbbbb"}},
		"", nil, &start, "")

	code, body, hdr := get(t, ts, "/v/"+scheduled.Code)
	if code != http.StatusOK {
		t.Fatalf("countdown page: status = %d, want 200 (body %s)", code, body)
	}
	if got := hdr.Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Errorf("countdown page: Content-Type = %q, want text/html", got)
	}

	// The static, server-rendered sentence: the fallback without JavaScript.
	for _, want := range []string{
		"Głosowanie jeszcze się nie rozpoczęło",
		`<time id="countdown-start" datetime="` + start.UTC().Format(time.RFC3339) + `">`,
		start.In(testLoc).Format(countdownStartLayout),
	} {
		if !strings.Contains(body, want) {
			t.Errorf("countdown page missing %q:\n%s", want, body)
		}
	}
	// The noindex metadata, the site header and the live countdown's hook.
	for _, want := range []string{
		`<meta name="robots" content="noindex">`,
		`class="site-header"`,
		`id="countdown-value"`,
		"setInterval",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("countdown page missing %q", want)
		}
	}

	// Nothing else about the voting: no title, no song ids, no code echo.
	for _, leak := range []string{"Tajny tytuł finału", "aaaaaaaaaaa", "bbbbbbbbbbb"} {
		if strings.Contains(body, leak) {
			t.Errorf("countdown page leaks %q:\n%s", leak, body)
		}
	}

	// The other surfaces stay closed until the start.
	key := scheduled.VotingKey
	for _, path := range []string{
		"/api/votings/" + key + "/totals",
		"/api/votings/" + key + "/submissions",
		"/api/votings/" + key + "/voters/Ala",
	} {
		if code, respBody, _ := get(t, ts, path); code != http.StatusNotFound ||
			!strings.Contains(respBody, hiddenVotingMsg) {
			t.Errorf("%s of a scheduled voting: status = %d, body = %q, want 404 %q",
				path, code, respBody, hiddenVotingMsg)
		}
	}
	openCode, listBody, _ := get(t, ts, "/api/votings/open")
	if openCode != http.StatusOK {
		t.Fatalf("open list: status = %d", openCode)
	}
	if strings.Contains(listBody, scheduled.Code) {
		t.Errorf("open list shows a voting that has not started: %s", listBody)
	}

	// After the start the link behaves exactly as before: a 303 into the SPA.
	if err := st.SetVotingStart(t.Context(), scheduled.Code, time.Now().Add(-time.Second)); err != nil {
		t.Fatalf("start the voting: %v", err)
	}
	code, _, hdr = get(t, ts, "/v/"+scheduled.Code)
	location := hdr.Get("Location")
	if code != http.StatusSeeOther {
		t.Fatalf("short link after the start: status = %d, want 303", code)
	}
	for _, want := range []string{"?v=aaaaaaaaaaa,bbbbbbbbbbb", "&c=" + scheduled.Code} {
		if !strings.Contains(location, want) {
			t.Errorf("Location = %q, missing %q", location, want)
		}
	}

	// An unknown code is still a plain 404, never a countdown page.
	if code, respBody, _ := get(t, ts, "/v/nope1234"); code != http.StatusNotFound ||
		strings.Contains(respBody, "odliczanie") {
		t.Errorf("unknown code: status = %d, body = %q", code, respBody)
	}
}

// TestVotingMetaEndpoint pins the shape of GET /api/votings/{votingKey}: the
// started flag and the deadline, nothing else, for a running, a closed and a
// not-started voting, plus 404 for a key no wizard produced.
func TestVotingMetaEndpoint(t *testing.T) {
	ts, st := newTestServer(Config{Location: testLoc})
	defer ts.Close()

	deadline := time.Now().Add(3 * time.Hour).Truncate(time.Second)
	closed := time.Now().Add(-time.Hour).Truncate(time.Second)
	start := time.Now().Add(24 * time.Hour).Truncate(time.Second)

	running := newVotingForTest(t, st, "Trwające", []store.NewSong{{VideoID: "aaaaaaaaaaa"}},
		"", &deadline, nil, "")
	finished := newVotingForTest(t, st, "Zakończone", []store.NewSong{{VideoID: "ccccccccccc"}},
		"", &closed, nil, "")
	scheduled := newVotingForTest(t, st, "Zaplanowane", []store.NewSong{{VideoID: "ddddddddddd"}},
		"", nil, &start, "")
	neverCloses := newVotingForTest(t, st, "Bez terminu", []store.NewSong{{VideoID: "eeeeeeeeeee"}},
		"", nil, nil, "")

	cases := []struct {
		name       string
		voting     store.Voting
		wantStart  bool
		wantDeadln string // "" = null
	}{
		{"running with deadline", running, true, deadline.Format(time.RFC3339)},
		{"closed, started", finished, true, closed.Format(time.RFC3339)},
		{"not started", scheduled, false, ""},
		{"open-ended", neverCloses, true, ""},
	}
	for _, c := range cases {
		code, body, _ := get(t, ts, "/api/votings/"+c.voting.VotingKey)
		if code != http.StatusOK {
			t.Fatalf("%s: status = %d, body = %s", c.name, code, body)
		}
		// The payload carries exactly two fields: no title, no songs, no votes.
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &raw); err != nil {
			t.Fatalf("%s: body = %q: %v", c.name, body, err)
		}
		if len(raw) != 2 {
			t.Errorf("%s: payload has %d fields, want 2: %s", c.name, len(raw), body)
		}
		var meta struct {
			Started  bool    `json:"started"`
			Deadline *string `json:"deadline"`
		}
		if err := json.Unmarshal([]byte(body), &meta); err != nil {
			t.Fatalf("%s: body = %q: %v", c.name, body, err)
		}
		if meta.Started != c.wantStart {
			t.Errorf("%s: started = %v, want %v", c.name, meta.Started, c.wantStart)
		}
		if c.wantDeadln == "" {
			if meta.Deadline != nil {
				t.Errorf("%s: deadline = %q, want null", c.name, *meta.Deadline)
			}
			continue
		}
		if meta.Deadline == nil || *meta.Deadline != c.wantDeadln {
			t.Errorf("%s: deadline = %v, want %q", c.name, meta.Deadline, c.wantDeadln)
		}
	}

	// A key no managed voting carries (an old ?v= link) is a 404, and a key
	// that is not a canonical voting key is the usual 400.
	if code, body, _ := get(t, ts, "/api/votings/zzzzzzzzzzz"); code != http.StatusNotFound ||
		!strings.Contains(body, hiddenVotingMsg) {
		t.Errorf("unknown key: status = %d, body = %q, want 404 %q", code, body, hiddenVotingMsg)
	}
	if code, _, _ := get(t, ts, "/api/votings/not-a-key"); code != http.StatusBadRequest {
		t.Errorf("malformed key: status = %d, want 400", code)
	}
}
