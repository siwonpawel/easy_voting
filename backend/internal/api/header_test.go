package api

import (
	"net/http"
	"strings"
	"testing"
)

// assertSiteHeader checks one rendered page for the shared site header: the
// brand as a link back to /, labelled in Polish, inside the page body and
// above the page heading, with the matching CSS in the page's own style block.
func assertSiteHeader(t *testing.T, page, body string) {
	t.Helper()

	const header = `<header class="site-header">`
	const brand = `<a class="brand" href="/" aria-label="Easy Voting — strona główna">← Easy Voting</a>`

	if got := strings.Count(body, header); got != 1 {
		t.Fatalf("%s: %d site headers, want exactly 1", page, got)
	}
	headerAt := strings.Index(body, header)
	brandAt := strings.Index(body, brand)
	if brandAt < 0 {
		t.Fatalf("%s: no branded home link with an accessible name", page)
	}
	if brandAt < headerAt {
		t.Errorf("%s: the brand link is not inside the header", page)
	}
	bodyAt := strings.Index(body, "<body>")
	if bodyAt < 0 || headerAt < bodyAt {
		t.Errorf("%s: header at %d is not inside the page body (%d)", page, headerAt, bodyAt)
	}
	h1At := strings.Index(body, "<h1>")
	if h1At < 0 || headerAt > h1At {
		t.Errorf("%s: header at %d is not before the <h1> at %d", page, headerAt, h1At)
	}
	if !strings.Contains(body, ".site-header .brand") {
		t.Errorf("%s: the page style block lacks the site header CSS", page)
	}
}

// Every server-rendered page starts its body with the same header linking back
// to the SPA at /: the Eurovision browse pages (with and without imported
// data), both wizard steps and the success page, the panel with its PIN and
// delete pages, and the personal /me dashboard.
func TestSiteHeaderOnEveryPage(t *testing.T) {
	ts, st := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()
	v := createVotingWithPIN(t, st, "Półfinał 1", "aaaaaaaaaaa,bbbbbbbbbbb", "1234")
	cookie := statsLogin(t, ts, v.Code, "1234")

	type rendered struct {
		name string
		body string
	}
	pages := []rendered{}

	record := func(name string, status int, body string) {
		t.Helper()
		if status != http.StatusOK {
			t.Fatalf("%s: status = %d, body = %s", name, status, body)
		}
		pages = append(pages, rendered{name, body})
	}
	getPage := func(name, url string) {
		t.Helper()
		status, body, _ := get(t, ts, url)
		record(name, status, body)
	}

	// The browse pages, all four of them.
	getPage("esc index", "/esc")
	getPage("esc year", "/esc/2023")
	getPage("esc country", "/esc/country/se")
	getPage("esc stats", "/esc/stats")

	// The notice page of a deployment without the Eurovision dataset.
	noticeTS, _ := newTestServer(Config{})
	defer noticeTS.Close()
	status, body, _ := get(t, noticeTS, "/esc")
	record("esc notice", status, body)

	// The three wizard steps.
	getPage("wizard step 1", "/create")
	status, body = postWizard(t, ts, "/create/preview", wizardValues("Półfinał 2", wizardVideos, "2468"))
	record("wizard step 2", status, body)
	vals := wizardValues("Półfinał 2", wizardVideos, "2468")
	vals.Set("songcount", "1")
	vals.Set("song_0_id", "ChkJpnOgIwQ")
	status, body = postWizard(t, ts, "/create/persist", vals)
	record("wizard step 3", status, body)

	// The organizer panel and its PIN lock.
	status, body, _ = getWithCookie(t, ts, "/stats/"+v.Code, nil)
	record("pin page", status, body)
	status, body, _ = getWithCookie(t, ts, "/stats/"+v.Code, cookie)
	record("panel", status, body)

	// The personal dashboard, for a user the vote below creates.
	if code, submitBody := submitWithAccount(t, ts, "aaaaaaaaaaa,bbbbbbbbbbb", "ola.n", "1234", "Ola", "aaaaaaaaaaa"); code != http.StatusCreated {
		t.Fatalf("account vote: status = %d, body = %s", code, submitBody)
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/me", nil)
	req.SetBasicAuth("ola.n", "1234")
	status, body, _ = doRequest(t, ts, req)
	record("/me", status, body)

	// The delete confirmation and the page after the deletion.
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/stats/"+v.Code+"/delete", nil)
	req.AddCookie(cookie)
	status, body, _ = doRequest(t, ts, req)
	record("delete confirmation", status, body)
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/stats/"+v.Code+"/delete/confirm", nil)
	req.AddCookie(cookie)
	status, body, _ = doRequest(t, ts, req)
	record("deleted page", status, body)

	if len(pages) != 13 {
		t.Fatalf("rendered %d pages, want 13", len(pages))
	}
	for _, p := range pages {
		assertSiteHeader(t, p.name, p.body)
	}
}
