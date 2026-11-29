package eurovision

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SongLine is the result of parsing one "Filmy" textarea line: a YouTube
// link (any supported form) plus optional free-text metadata, normalized
// into country/year/artist/title.
type SongLine struct {
	VideoID  string
	Country  string
	Year     int // 0 = absent
	Artist   string
	Title    string
	Warnings []string
}

var (
	numberingPattern = regexp.MustCompile(`^\d{1,3}[.)]\s*`)
	yearSuffix       = regexp.MustCompile(`^(.+)\s+(19\d{2}|20\d{2})$`)
	yearOnly         = regexp.MustCompile(`^(19\d{2}|20\d{2})$`)
)

// Field length limits for the normalized record.
const (
	maxCountryLength   = 80
	maxSongFieldLength = 300
	minYear            = 1950
	maxYear            = 2100
)

// ParseSongLine parses one textarea line: the first YouTube link in the line
// (full URL or bare ID, possibly surrounded by other text) identifies the
// song; everything else is the descriptor, normalized into
// country/year/artist/title. Supported descriptor shapes (all optional):
//
//	"<country> <year> - <artist> - <title>"
//	"<country> <year> - <artist> \"<title>\""   (quoted title wins)
//	"<artist> - <title>"                        (no trailing year in part 0)
//	"\"<title>\""
//
// Lines that contain a link but no recognizable descriptor produce a
// warning and keep the metadata empty (oEmbed fill can still happen later).
func ParseSongLine(line string) SongLine {
	result := SongLine{}

	// Normalize dash variants so " – " and " — " behave like " - ".
	norm := strings.NewReplacer("–", "-", "—", "-").Replace(line)

	extracted := ExtractVideoIDs(norm)
	if len(extracted.IDs) == 0 {
		result.Warnings = append(result.Warnings, "nie zawiera linku do YouTube")
		return result
	}
	if countSongLinks(norm) > 1 {
		result.Warnings = append(result.Warnings, "więcej niż jeden link — zapisano pierwszy")
	}

	// Prefer a URL-shaped token over a bare id, so metadata words of
	// exactly 11 URL-safe characters (like "Steczkowska") cannot shadow
	// the real link. Among bare ids the LAST candidate wins — the
	// Google-Form convention pastes the id at the end of the line.
	token, id := findSongToken(norm)
	if id == "" {
		result.Warnings = append(result.Warnings, "nie zawiera linku do YouTube")
		return result
	}
	result.VideoID = id
	descriptor := strings.TrimSpace(strings.Replace(norm, token, "", 1))
	descriptor = strings.Trim(descriptor, " \t-,;")
	// A leading list numbering like "12." or "12)" is not metadata.
	descriptor = numberingPattern.ReplaceAllString(descriptor, "")
	descriptor = strings.TrimSpace(descriptor)

	if descriptor == "" {
		// Bare link: keep the metadata empty, no warning.
		return result
	}

	// Quoted title wins over dash-splitting, so titles with " - " work.
	if open := strings.Index(descriptor, `"`); open >= 0 {
		if close := strings.Index(descriptor[open+1:], `"`); close >= 0 {
			result.Title = truncateRunes(descriptor[open+1:open+1+close], maxSongFieldLength)
			pre := strings.Trim(descriptor[:open], " -")
			post := strings.TrimSpace(descriptor[open+1+close+1:])
			if post != "" {
				result.Warnings = append(result.Warnings, "tekst za cudzysłowem został pominięty")
			}
			if pre != "" {
				parsePre(pre, &result)
			}
			return result
		}
		// Unbalanced quote: no quoted title, fall through to dashes.
	}

	// Dash-separated descriptor.
	parts := strings.Split(descriptor, " - ")
	switch {
	case len(parts) == 1:
		// Nothing recognizable (e.g. random words around the link).
		result.Warnings = append(result.Warnings, "nie rozpoznano opisu — zapisano samą piosenkę")
	case splitCountryYear(parts[0], &result):
		result.Artist = truncateRunes(parts[1], maxSongFieldLength)
		result.Title = truncateRunes(strings.Join(parts[2:], " - "), maxSongFieldLength)
	default:
		result.Artist = truncateRunes(parts[0], maxSongFieldLength)
		result.Title = truncateRunes(strings.Join(parts[1:], " - "), maxSongFieldLength)
	}
	return result
}

// parsePre normalizes the text before a quoted title: either
// "<country> <year> - <artist>", "<artist> ...", "<country> <year>" or
// just "<artist>".
func parsePre(pre string, result *SongLine) {
	if strings.Contains(pre, " - ") {
		parts := strings.Split(pre, " - ")
		if splitCountryYear(parts[0], result) {
			result.Artist = truncateRunes(strings.Join(parts[1:], " - "), maxSongFieldLength)
			return
		}
		result.Artist = truncateRunes(pre, maxSongFieldLength)
		return
	}
	// No dash: "<country> <year>" or a plain artist.
	country, year, ok := matchCountryYear(pre)
	if ok {
		result.Country, result.Year = country, year
		return
	}
	result.Artist = truncateRunes(pre, maxSongFieldLength)
}

// splitCountryYear checks whether the first dash part is "<country> <year>"
// (or a bare year), fills the result and reports whether it matched.
func splitCountryYear(part string, result *SongLine) bool {
	country, year, ok := matchCountryYear(part)
	if !ok {
		return false
	}
	result.Country, result.Year = country, year
	return true
}

// matchCountryYear extracts country+year from a descriptor part. The year
// must be 1950..2100, otherwise it is treated as absent.
func matchCountryYear(part string) (country string, year int, ok bool) {
	if m := yearSuffix.FindStringSubmatch(part); m != nil {
		y, err := strconv.Atoi(m[2])
		if err != nil || y < minYear || y > maxYear {
			return "", 0, false
		}
		return truncateRunes(strings.TrimSpace(m[1]), maxCountryLength), y, true
	}
	if m := yearOnly.FindStringSubmatch(part); m != nil {
		y, err := strconv.Atoi(m[1])
		if err != nil || y < minYear || y > maxYear {
			return "", 0, false
		}
		return "", y, true
	}
	return "", 0, false
}

// lineTokens splits a line into the same candidate tokens ExtractVideoIDs
// considers (whitespace-separated, with comma-splitting for bare id lists).
func lineTokens(line string) []string {
	fields := strings.Fields(line)
	candidates := make([]string, 0, len(fields))
	for _, f := range fields {
		if strings.Contains(f, ",") && extractVideoID(cleanToken(f)) == "" {
			for _, piece := range strings.Split(f, ",") {
				if piece != "" {
					candidates = append(candidates, piece)
				}
			}
			continue
		}
		candidates = append(candidates, f)
	}
	return candidates
}

// countSongLinks counts the URL-shaped tokens of the line that yield a
// video id (a second full link, not a lookalike metadata word).
func countSongLinks(line string) int {
	n := 0
	for _, c := range lineTokens(line) {
		cleaned := cleanToken(c)
		if hasSchemePattern.MatchString(cleaned) || domainLikePattern.MatchString(cleaned) {
			if extractVideoID(cleaned) != "" {
				n++
			}
		}
	}
	return n
}

// findSongToken returns the token of the line that yields the song's video
// id plus the id itself, preferring URL-shaped tokens over bare ids (see
// ParseSongLine). Empty strings when the line has no link.
func findSongToken(line string) (token, id string) {
	candidates := lineTokens(line)
	for _, c := range candidates {
		cleaned := cleanToken(c)
		if hasSchemePattern.MatchString(cleaned) || domainLikePattern.MatchString(cleaned) {
			if extracted := extractVideoID(cleaned); extracted != "" {
				return c, extracted
			}
		}
	}
	for i := len(candidates) - 1; i >= 0; i-- {
		if extracted := extractVideoID(cleanToken(candidates[i])); extracted != "" {
			return candidates[i], extracted
		}
	}
	return "", ""
}

func truncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max])
}

// FormatSongLabel renders the canonical display label of a song record:
//
//	country+year+artist+title: "<country> <year> — <artist> – <title>"
//	artist+title only:         "<artist> – <title>"
//	otherwise:                 the video id
func FormatSongLabel(country string, year int, artist, title, videoID string) string {
	yearStr := ""
	if year != 0 {
		yearStr = strconv.Itoa(year)
	}
	switch {
	case country != "" && year != 0 && artist != "" && title != "":
		return fmt.Sprintf("%s %s — %s – %s", country, yearStr, artist, title)
	case artist != "" && title != "":
		return artist + " – " + title
	default:
		return videoID
	}
}
