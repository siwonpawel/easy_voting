package eurovision

import (
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// --- YouTube ID extraction, ported from js/logic/parse.js -------------------

var (
	vTokenPattern     = regexp.MustCompile(`^[?&]?v=([A-Za-z0-9_-]{11})$`)
	hasSchemePattern  = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.\-]*://`)
	domainLikePattern = regexp.MustCompile(`(?i)^[a-z0-9-]+(?:\.[a-z0-9-]+)+(?:[/:?#]|$)`)
	leadWrapPattern   = regexp.MustCompile(`^[<"'(\[{]+`)
	trailWrapPattern  = regexp.MustCompile(`[>"')\]}.,;]+$`)
)

// youtubeHosts are the hosts a YouTube URL may live on (mirrors YOUTUBE_HOSTS).
var youtubeHosts = map[string]bool{
	"youtube.com":            true,
	"m.youtube.com":          true,
	"music.youtube.com":      true,
	"youtube-nocookie.com":   true,
	"m.youtube-nocookie.com": true,
}

// ExtractResult reports the outcome of parsing a free-form blob of
// YouTube links/IDs: the extracted IDs in order (first occurrence wins),
// plus the dropped duplicates and unrecognised tokens.
type ExtractResult struct {
	IDs        []string
	Duplicates []string
	Invalid    []string
}

// ExtractVideoIDs extracts every valid YouTube ID from free-form text
// (whitespace- and comma-separated; full URLs or bare IDs), preserving order
// and de-duplicating with first-occurrence-wins. Port of extractVideoIds
// from js/logic/parse.js.
func ExtractVideoIDs(text string) ExtractResult {
	result := ExtractResult{}
	seen := map[string]bool{}

	for _, part := range strings.Fields(text) {
		// `id1,id2` should split, but a URL with `?list=a,b` must stay intact.
		if strings.Contains(part, ",") && extractVideoID(cleanToken(part)) == "" {
			for _, token := range strings.Split(part, ",") {
				if token != "" {
					collect(token, seen, &result)
				}
			}
			continue
		}
		collect(part, seen, &result)
	}
	return result
}

func collect(raw string, seen map[string]bool, result *ExtractResult) {
	token := cleanToken(raw)
	if token == "" {
		return
	}
	id := extractVideoID(token)
	if id == "" {
		result.Invalid = append(result.Invalid, token)
		return
	}
	if seen[id] {
		result.Duplicates = append(result.Duplicates, id)
		return
	}
	seen[id] = true
	result.IDs = append(result.IDs, id)
}

// extractVideoID extracts a video ID from one token: a bare ID, an app-style
// ?v=<id> token, or a YouTube URL in all shapes the frontend supports.
// Returns "" for anything else. Port of extractId from js/logic/parse.js.
func extractVideoID(token string) string {
	value := strings.TrimSpace(token)
	if value == "" {
		return ""
	}
	if ValidSongID(value) {
		return value
	}
	if m := vTokenPattern.FindStringSubmatch(value); m != nil {
		return m[1]
	}

	hasScheme := hasSchemePattern.MatchString(value)
	looksLikeDomain := domainLikePattern.MatchString(value)
	if !hasScheme && !looksLikeDomain {
		return ""
	}
	raw := value
	if !hasScheme {
		raw = "https://" + value
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}

	host := strings.ToLower(u.Hostname())
	host = strings.TrimPrefix(host, "www.")
	segments := nonEmpty(u.Path)

	if host == "youtu.be" {
		if len(segments) > 0 && ValidSongID(segments[0]) {
			return segments[0]
		}
		return ""
	}
	if !youtubeHosts[host] {
		return ""
	}
	if len(segments) == 0 {
		return ""
	}
	switch segments[0] {
	case "watch":
		id := u.Query().Get("v")
		if ValidSongID(id) {
			return id
		}
		return ""
	case "shorts", "embed", "live", "v":
		if len(segments) > 1 && ValidSongID(segments[1]) {
			return segments[1]
		}
	}
	return ""
}

// cleanToken strips common wrapping punctuation pasted around links
// (port of cleanToken from js/logic/parse.js).
func cleanToken(token string) string {
	value := strings.TrimSpace(token)
	value = leadWrapPattern.ReplaceAllString(value, "")
	return trailWrapPattern.ReplaceAllString(value, "")
}

func nonEmpty(path string) []string {
	var out []string
	for _, seg := range strings.Split(path, "/") {
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}

// --- voting key derivation ---------------------------------------------------

// VotingKeyFromIDs derives the canonical voting key for a set of song IDs:
// sorted lexicographically and joined with "," (the form ValidateVotingKey
// accepts). The input must contain valid IDs.
func VotingKeyFromIDs(ids []string) string {
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	return strings.Join(sorted, ",")
}
