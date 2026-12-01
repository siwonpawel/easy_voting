package eurovision

import "strings"

// eurovisionMarkers are the case-insensitive name variants that mark a
// YouTube upload as Eurovision-related: the English "Eurovision", the
// Polish "Eurowizja" and the Cyrillic "Евровидение". A video whose title
// or channel name carries any of them is treated as a Eurovision song
// upload by the creation wizard's verification step.
var eurovisionMarkers = []string{
	"eurovision",
	"eurowizja",
	"евровидение",
}

// IsEurovisionUpload reports whether the oEmbed video title or channel
// name identifies the video as a Eurovision song upload, e.g.
//
//	"Aram MP3 - Not Alone (Armenia) 2014 Eurovision Song Contest"
//	"Justyna Steczkowska - GAJA (Polska) Eurowizja 2025"
//	channel: "Eurovision Song Contest"
//
// It is deliberately conservative in the other direction too: uploads
// without any marker (an artist's plain "Official Video") are NOT accepted,
// and the wizard drops them with an explanation.
func IsEurovisionUpload(title, channel string) bool {
	return hasEurovisionMarker(title) || hasEurovisionMarker(channel)
}

// hasEurovisionMarker reports whether s contains any marker variant.
func hasEurovisionMarker(s string) bool {
	if s == "" {
		return false
	}
	lower := strings.ToLower(s)
	for _, m := range eurovisionMarkers {
		if strings.Contains(lower, m) {
			return true
		}
	}
	return false
}
