package api

import (
	"html"
	"html/template"
	"net/http"
	"strings"
)

// Social-media metadata (Open Graph + Twitter Card) for the server-rendered
// pages.
//
// Every public page carries the same block, built by metaTags so the pages
// cannot drift apart: og:title, og:description, og:type=website, og:site_name
// and twitter:card=summary with twitter:title/twitter:description as the
// copies. There is no twitter:site, because a self-hosted deployment has no
// X account of its own. og:type is "website" even on the per-edition page: it
// is a results table, not an article with a publication date.
//
// The semi-private pages — the organizer panel, its PIN lock, the delete
// confirmation and the "deleted" page, and the personal /me dashboard — get
// privateMetaTags instead: noindex, plus only og:site_name and og:title, so a
// link pasted into a chat shows the app's name and nothing about the voting.
//
// og:image is deliberately absent everywhere: the repository ships no raster
// image (the only icon is the inline data: SVG the SPA uses in <link
// rel="icon">), and a card without an image beats a card pointing at a file
// that is not served.
//
// Two pages carry nothing new: the "no Eurovision data" notice (/esc on a
// deployment without the dataset) keeps only its <title>, and the static SPA
// writes its app-level tags by hand in index.html.
//
// og:url is emitted only where the handler knows the public origin (it gets
// there through publicBaseURL), never guessed: the app runs at an arbitrary
// origin — https://vote.devcast.pl is just one deployment — so a hardcoded
// domain would be wrong everywhere else. The static SPA at index.html can know
// no origin at all, so it omits og:url.

// metaSiteName is the og:site_name of every page: the brand the <title>s carry
// as their " — Easy Voting" suffix.
const metaSiteName = "Easy Voting"

// metaFuncMap is the template FuncMap every page template registers before it
// is parsed, so the metadata lives in one place for all thirteen templates.
var metaFuncMap = template.FuncMap{
	"metaTags":        metaTags,
	"privateMetaTags": privateMetaTags,
	// The ESC pages ask this before offering a link to the all-time dashboard:
	// it is hidden for now (see escStatsVisible in esc.go).
	"escStatsOn": escStatsOn,
}

// metaTags renders the Open Graph + Twitter Card block of a public page.
//
// title is the page's <title> without its " — Easy Voting" suffix (the brand
// travels in og:site_name) and description is one Polish sentence about the
// page. url is the page's absolute canonical URL, or "" to leave og:url out.
// The arguments are plain text: they are HTML-escaped here, and the returned
// markup is trusted for insertion into the page's <head>.
func metaTags(title, description, url string) template.HTML {
	const nl = "\n"
	var b strings.Builder
	b.WriteString(`<meta property="og:title" content="` + html.EscapeString(title) + `">` + nl)
	b.WriteString(`<meta property="og:description" content="` + html.EscapeString(description) + `">` + nl)
	b.WriteString(`<meta property="og:type" content="website">` + nl)
	b.WriteString(`<meta property="og:site_name" content="` + html.EscapeString(metaSiteName) + `">` + nl)
	if url != "" {
		b.WriteString(`<meta property="og:url" content="` + html.EscapeString(url) + `">` + nl)
	}
	b.WriteString(`<meta name="twitter:card" content="summary">` + nl)
	b.WriteString(`<meta name="twitter:title" content="` + html.EscapeString(title) + `">` + nl)
	b.WriteString(`<meta name="twitter:description" content="` + html.EscapeString(description) + `">` + nl)
	return template.HTML(b.String())
}

// privateMetaTags renders the metadata of a page that must not be indexed or
// previewed: a bot sees noindex and the app's name, nothing else. title is the
// page's <title> without the " — Easy Voting" suffix.
func privateMetaTags(title string) template.HTML {
	return template.HTML(`<meta name="robots" content="noindex">` + "\n" +
		`<meta property="og:site_name" content="` + html.EscapeString(metaSiteName) + `">` + "\n" +
		`<meta property="og:title" content="` + html.EscapeString(title) + `">` + "\n")
}

// pageURL builds the absolute URL of a server-rendered page from the public
// base URL of the request and the page's root-relative path, so og:url names
// the origin the page was actually served from (PUBLIC_BASE_URL when the
// deployment sets one). An empty base URL yields "", which omits og:url.
func (s *Server) pageURL(r *http.Request, path string) string {
	base := s.publicBaseURL(r)
	if base == "" {
		return ""
	}
	return strings.TrimSuffix(base, "/") + path
}
