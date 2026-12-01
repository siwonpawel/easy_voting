package api

import (
	"html"
	"net/http"
	"os"
	"strings"
	"testing"
)

// metaContent returns the content of the meta tag whose property (or name, for
// the Twitter and robots tags) is key, and whether the page carries it at all.
// Attribute values are read one tag at a time, so a tag whose attributes are
// wrapped over several lines (the SPA's prettier-formatted head) parses too.
func metaContent(page, key string) (string, bool) {
	rest := page
	for {
		i := strings.Index(rest, "<meta")
		if i < 0 {
			return "", false
		}
		rest = rest[i:]
		end := strings.Index(rest, ">")
		if end < 0 {
			return "", false
		}
		tag, tail := rest[:end], rest[end:]
		rest = tail
		if metaAttr(tag, "property") == key || metaAttr(tag, "name") == key {
			return metaAttr(tag, "content"), true
		}
	}
}

// metaAttr reads one attribute out of a single meta tag. The leading space is
// part of the pattern, so "name" never matches inside "og:site_name".
func metaAttr(tag, attr string) string {
	start := " " + attr + `="`
	i := strings.Index(tag, start)
	if i < 0 {
		return ""
	}
	rest := tag[i+len(start):]
	j := strings.Index(rest, `"`)
	if j < 0 {
		return ""
	}
	return html.UnescapeString(rest[:j])
}

// pageHead is the part of a rendered page before </head>: the metadata lives
// there and nowhere else.
func pageHead(t *testing.T, page, body string) string {
	t.Helper()
	end := strings.Index(body, "</head>")
	if end < 0 {
		t.Fatalf("%s: no </head>", page)
	}
	return body[:end]
}

// assertPublicMetaTags checks one public page for the full Open Graph + Twitter
// Card block: og:title/og:description/og:type/og:site_name and the summary card
// with its two copies, og:title equal to the page's <title> without its
// " — Easy Voting" suffix, and no og:image (the repository ships no raster
// image). wantURL, when set, must be the page's og:url — the absolute URL of
// the origin the page was served from, never a hardcoded domain.
func assertPublicMetaTags(t *testing.T, page, body, wantTitle, wantURL string) {
	t.Helper()
	head := pageHead(t, page, body)

	title, ok := metaContent(head, "og:title")
	if !ok {
		t.Fatalf("%s: no og:title in <head>", page)
	}
	if title != wantTitle {
		t.Errorf("%s: og:title = %q, want %q", page, title, wantTitle)
	}
	// The document title keeps the brand and drops nothing else.
	if !strings.Contains(head, "<title>"+wantTitle+" — Easy Voting</title>") {
		t.Errorf("%s: <title> does not match og:title %q", page, wantTitle)
	}

	description, ok := metaContent(head, "og:description")
	if !ok || description == "" {
		t.Fatalf("%s: no og:description in <head>", page)
	}
	for _, twitter := range []string{"twitter:title", "twitter:description"} {
		want := description
		if twitter == "twitter:title" {
			want = title
		}
		if got, ok := metaContent(head, twitter); !ok || got != want {
			t.Errorf("%s: %s = %q, want %q", page, twitter, got, want)
		}
	}
	for key, want := range map[string]string{
		"og:type":       "website",
		"og:site_name":  metaSiteName,
		"twitter:card":  "summary",
		"twitter:title": title,
	} {
		if got, ok := metaContent(head, key); !ok || got != want {
			t.Errorf("%s: %s = %q, want %q", page, key, got, want)
		}
	}

	if got, ok := metaContent(head, "og:url"); ok != (wantURL != "") {
		t.Errorf("%s: og:url present = %v, want %v", page, ok, wantURL != "")
	} else if ok && got != wantURL {
		t.Errorf("%s: og:url = %q, want %q", page, got, wantURL)
	}
	if strings.Contains(head, "og:image") {
		t.Errorf("%s: og:image is set, but the repository ships no image to point at", page)
	}
}

// Every publicly interesting page carries the full Open Graph + Twitter Card
// block, with a per-page og:title in step with its <title> and a Polish
// description: the edition index, one edition's results, one country's
// statistics, the all-countries dashboard and the wizard's first step.
func TestPublicPagesMetaTags(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	cases := []struct {
		path    string
		title   string
		keyword string // a word the Polish description must carry
		url     bool   // the page knows its own absolute URL
	}{
		{"/esc", "Eurowizja — wszystkie edycje", "konkursu", true},
		{"/esc/2023", "Eurowizja 2023 — wyniki", "wyniki", true},
		{"/esc/country/se", "Eurowizja — Szwecja", "statystyki", true},
		{"/esc/stats", "Eurowizja — statystyki ogólne", "zwycięstwa", true},
		{"/create", "Nowe głosowanie", "głosowanie", false},
	}
	for _, c := range cases {
		status, body, _ := get(t, ts, c.path)
		if status != http.StatusOK {
			t.Fatalf("%s: status = %d", c.path, status)
		}
		wantURL := ""
		if c.url {
			wantURL = ts.URL + c.path
		}
		assertPublicMetaTags(t, c.path, body, c.title, wantURL)

		description, _ := metaContent(pageHead(t, c.path, body), "og:description")
		if !strings.Contains(strings.ToLower(description), c.keyword) {
			t.Errorf("%s: og:description %q does not mention %q", c.path, description, c.keyword)
		}
	}
}

// The wizard's success page knows the absolute URL of the voting it created
// (publicBaseURL), so its og:url is that voting link rather than a guessed
// page address — the page itself only exists as the answer to a POST.
func TestWizardSuccessMetaTagsURL(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	vals := wizardValues("Półfinał 2", wizardVideos, "2468")
	vals.Set("songcount", "1")
	vals.Set("song_0_id", "ChkJpnOgIwQ")
	status, body := postWizard(t, ts, "/create/persist", vals)
	if status != http.StatusOK {
		t.Fatalf("wizard success: status = %d, body = %s", status, body)
	}

	head := pageHead(t, "wizard success", body)
	url, ok := metaContent(head, "og:url")
	if !ok {
		t.Fatal("wizard success: no og:url")
	}
	link := ""
	if i := strings.Index(body, `<p><code>`); i >= 0 {
		rest := body[i+len(`<p><code>`):]
		if j := strings.Index(rest, `</code>`); j >= 0 {
			link = rest[:j]
		}
	}
	if link == "" {
		t.Fatal("wizard success: no voting link in the page")
	}
	if url != link {
		t.Errorf("wizard success: og:url = %q, want the voting link %q", url, link)
	}
	if !strings.HasPrefix(link, ts.URL) {
		t.Errorf("wizard success: voting link %q is not on the served origin %q", link, ts.URL)
	}
	if title, ok := metaContent(head, "og:title"); !ok || title != "Głosowanie utworzone" {
		t.Errorf("wizard success: og:title = %q", title)
	}
}

// The metadata sits inside <head>, after the charset/viewport/title and before
// the page style, in one stable order — so a card parser never has to guess
// and a reviewer can read the block top to bottom.
func TestMetaTagsOrderInHead(t *testing.T) {
	ts, _ := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()

	status, body, _ := get(t, ts, "/esc/2023")
	if status != http.StatusOK {
		t.Fatalf("/esc/2023 status = %d", status)
	}
	head := pageHead(t, "/esc/2023", body)

	order := []string{
		`<meta charset="utf-8">`,
		`<meta name="viewport"`,
		"<title>Eurowizja 2023 — wyniki — Easy Voting</title>",
		`<meta property="og:title"`,
		`<meta property="og:description"`,
		`<meta property="og:type"`,
		`<meta property="og:site_name"`,
		`<meta property="og:url"`,
		`<meta name="twitter:card"`,
		`<meta name="twitter:title"`,
		`<meta name="twitter:description"`,
		"<style>",
	}
	at := -1
	for _, tag := range order {
		i := strings.Index(head, tag)
		if i < 0 {
			t.Fatalf("/esc/2023: %q missing from <head>", tag)
		}
		if i < at {
			t.Errorf("/esc/2023: %q at %d is out of order (previous tag at %d)", tag, i, at)
		}
		at = i
	}
	// The metadata must not leak out of the head.
	bodyOnly := body[strings.Index(body, "</head>"):]
	for _, tag := range order[3:9] {
		if strings.Contains(bodyOnly, tag) {
			t.Errorf("/esc/2023: %q also appears after </head>", tag)
		}
	}
}

// The semi-private pages — the organizer panel behind its PIN, the PIN lock
// itself, the delete confirmation and the page after a deletion, and the
// personal /me dashboard — are only noindexed: they carry og:site_name and
// og:title, no description, no card, no og:url, so a preview shows the app's
// name and nothing about the voting or the voter.
func TestPrivatePagesNoIndex(t *testing.T) {
	ts, st := newTestServer(Config{ESCStore: newESCFake()})
	defer ts.Close()
	v := createVotingWithPIN(t, st, "Półfinał 1", "aaaaaaaaaaa,bbbbbbbbbbb", "1234")
	cookie := statsLogin(t, ts, v.Code, "1234")

	type rendered struct {
		name  string
		title string
		body  string
	}
	pages := []rendered{}

	record := func(name, title string, status int, body string) {
		t.Helper()
		if status != http.StatusOK {
			t.Fatalf("%s: status = %d, body = %s", name, status, body)
		}
		pages = append(pages, rendered{name, title, body})
	}

	status, body, _ := getWithCookie(t, ts, "/stats/"+v.Code, nil)
	record("pin page", "Panel organizatora", status, body)
	status, body, _ = getWithCookie(t, ts, "/stats/"+v.Code, cookie)
	record("panel", "Statystyki", status, body)

	if code, submitBody := submitWithAccount(t, ts, "aaaaaaaaaaa,bbbbbbbbbbb", "ola.n", "1234", "Ola", "aaaaaaaaaaa"); code != http.StatusCreated {
		t.Fatalf("account vote: status = %d, body = %s", code, submitBody)
	}
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/me", nil)
	req.SetBasicAuth("ola.n", "1234")
	status, body, _ = doRequest(t, ts, req)
	record("/me", "Twoje głosowania", status, body)

	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/stats/"+v.Code+"/delete", nil)
	req.AddCookie(cookie)
	status, body, _ = doRequest(t, ts, req)
	record("delete confirmation", "Usunąć głosowanie?", status, body)

	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/stats/"+v.Code+"/delete/confirm", nil)
	req.AddCookie(cookie)
	status, body, _ = doRequest(t, ts, req)
	record("deleted page", "Usunięto", status, body)

	for _, p := range pages {
		head := pageHead(t, p.name, p.body)
		if got, ok := metaContent(head, "robots"); !ok || got != "noindex" {
			t.Errorf("%s: robots = %q (present %v), want noindex", p.name, got, ok)
		}
		for key, want := range map[string]string{
			"og:site_name": metaSiteName,
			"og:title":     p.title,
		} {
			if got, ok := metaContent(head, key); !ok || got != want {
				t.Errorf("%s: %s = %q, want %q", p.name, key, got, want)
			}
		}
		for _, key := range []string{"og:description", "og:type", "og:url", "twitter:card", "twitter:title", "twitter:description"} {
			if got, ok := metaContent(head, key); ok {
				t.Errorf("%s: %s = %q, but a semi-private page must not carry it", p.name, key, got)
			}
		}
		if !strings.Contains(head, "<title>"+p.title+" — Easy Voting</title>") {
			t.Errorf("%s: <title> is not %q", p.name, p.title+" — Easy Voting")
		}
	}
}

// The static SPA at the repository root carries the app-level tags and nothing
// origin-dependent: no og:url and no canonical link (the app is hosted at an
// arbitrary origin), no og:image (no raster image exists in the repository).
func TestSPAMetaTags(t *testing.T) {
	raw, err := os.ReadFile("../../../index.html")
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	page := string(raw)
	head := pageHead(t, "index.html", page)

	// An empty value means "present and non-empty, whatever the text".
	want := map[string]string{
		"og:title":            "Easy Voting",
		"og:type":             "website",
		"og:site_name":        metaSiteName,
		"twitter:card":        "summary",
		"twitter:title":       "Easy Voting",
		"description":         "",
		"og:description":      "",
		"twitter:description": "",
	}
	for key, value := range want {
		got, ok := metaContent(head, key)
		if !ok {
			t.Errorf("index.html: no meta %q", key)
			continue
		}
		if got == "" {
			t.Errorf("index.html: meta %q is empty", key)
			continue
		}
		if value != "" && got != value {
			t.Errorf("index.html: %q = %q, want %q", key, got, value)
		}
	}
	// One description, shared by the plain tag and both cards.
	description, _ := metaContent(head, "description")
	for _, key := range []string{"og:description", "twitter:description"} {
		if got, _ := metaContent(head, key); got != description {
			t.Errorf("index.html: %s = %q, want the plain description %q", key, got, description)
		}
	}
	if !strings.Contains(description, "głosowanie") && !strings.Contains(description, "głosy") {
		t.Errorf("index.html: description %q does not describe the voting app", description)
	}

	for _, key := range []string{"og:url", "og:image", "twitter:image"} {
		if got, ok := metaContent(head, key); ok {
			t.Errorf("index.html: %q = %q, want it left out", key, got)
		}
	}
	if strings.Contains(head, `rel="canonical"`) {
		t.Error("index.html: a canonical link would need a hardcoded domain")
	}

	// The tags sit between the <title> and the stylesheet link.
	at := strings.Index(head, "<title>Easy Voting</title>")
	if at < 0 {
		t.Fatal("index.html: no <title>Easy Voting</title>")
	}
	for _, tag := range []string{`property="og:title"`, `name="twitter:description"`} {
		i := strings.Index(head, tag)
		if i < 0 || i < at {
			t.Errorf("index.html: %q is not after the <title>", tag)
		}
	}
	if i := strings.Index(head, `rel="stylesheet"`); i < 0 || i < strings.Index(head, `name="twitter:description"`) {
		t.Error("index.html: the metadata block is not before the stylesheet link")
	}
}
