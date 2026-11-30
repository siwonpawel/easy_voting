package eurovision

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// OEmbedSongInfo is the song metadata extracted from an oEmbed video title.
type OEmbedSongInfo struct {
	Artist  string
	Title   string
	Country string
	Year    int // 0 = unknown
}

// oembedYearRe matches a standalone 19xx/20xx token; the \b guards keep it
// from matching mid-word (e.g. "ABBA2024" is not a year).
var oembedYearRe = regexp.MustCompile(`\b(?:19|20)\d{2}\b`)

// oembedNoiseWords mark parenthetical annotations that are never countries
// ("(Official Video)", "(LIVE)", "(Grand Final)" …).
var oembedNoiseWords = map[string]bool{
	"official": true, "video": true, "audio": true, "live": true,
	"lyrics": true, "lyric": true, "hd": true, "4k": true, "uhd": true,
	"remaster": true, "remastered": true, "remix": true, "explicit": true,
	"feat": true, "ft": true, "visualizer": true, "version": true,
	"music": true, "grand": true, "final": true, "semi": true,
}

// oembedDashes are the spaced dash forms that separate artist from title.
var oembedDashes = []string{" - ", " – ", " — "}

// ParseOEmbedTitle extracts {artist, title, country, year} from a video
// title in the common Eurovision-upload shape, e.g.
//
//	"Aram MP3 - Not Alone (Armenia) 2014 Eurovision Song Contest"
//	"Justyna Steczkowska - GAJA (Polska) Eurowizja 2025"
//
// Rules: the year is the first standalone 19xx/20xx token anywhere in the
// string; the country is the first parenthesized group that contains
// neither a year nor obvious annotation noise and has at least one letter;
// artist/title split at the first spaced dash (en/em dashes accepted),
// with the title truncated at the parenthetical annotation (or a " | "
// segment separator) and stripped of a trailing year suffix. It is
// conservative: when the derived title would be empty, ok=false and the
// caller should fall back to the raw oEmbed values.
func ParseOEmbedTitle(s string) (info OEmbedSongInfo, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return OEmbedSongInfo{}, false
	}

	// Year: first standalone 19xx/20xx token in the string.
	if m := oembedYearRe.FindString(s); m != "" {
		info.Year, _ = strconv.Atoi(m)
	}

	// Country: first parenthesized group without a year or noise words.
	for _, g := range parentheticals(s) {
		if oembedYearRe.MatchString(g) || hasOEmbedNoiseWord(g) || !containsLetter(g) {
			continue
		}
		if c := strings.TrimSpace(g); c != "" {
			info.Country = c
		}
		break
	}

	// Artist/title: split at the earliest spaced dash.
	rest := s
	cut, cutLen := -1, 0
	for _, d := range oembedDashes {
		if i := strings.Index(s, d); i >= 0 && (cut < 0 || i < cut) {
			cut, cutLen = i, len(d)
		}
	}
	if cut >= 0 {
		info.Artist = strings.TrimSpace(s[:cut])
		rest = s[cut+cutLen:]
	}

	// Truncate the title at its first parenthetical annotation or pipe
	// separator, whichever comes first, then drop a trailing year suffix
	// and any dangling separators.
	if i := strings.IndexAny(rest, "(|"); i >= 0 {
		rest = rest[:i]
	}
	rest = strings.TrimSpace(rest)
	if m := oembedYearRe.FindString(rest); m != "" && strings.HasSuffix(rest, m) {
		rest = strings.TrimSpace(strings.TrimSuffix(rest, m))
	}
	rest = strings.Trim(rest, " \t-–—|·:·")
	if rest == "" {
		// Nothing sensible can be derived from this title.
		return OEmbedSongInfo{}, false
	}
	info.Title = rest
	return info, true
}

// parentheticals returns the contents of all top-level "(…)" groups.
func parentheticals(s string) []string {
	var out []string
	depth, start := 0, -1
	for i, r := range s {
		switch r {
		case '(':
			if depth == 0 {
				start = i + 1
			}
			depth++
		case ')':
			if depth > 0 {
				depth--
				if depth == 0 && start >= 0 {
					out = append(out, s[start:i])
					start = -1
				}
			}
		}
	}
	return out
}

// hasOEmbedNoiseWord reports whether the annotation contains a word that
// marks it as video metadata rather than a country.
func hasOEmbedNoiseWord(s string) bool {
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if oembedNoiseWords[strings.ToLower(f)] {
			return true
		}
	}
	return false
}

// containsLetter reports whether s has any Unicode letter (a group of
// only flag emoji or digits is not a country).
func containsLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}
