// Package voting mirrors the pure logic of the vanilla-JS frontend
// (js/logic/points.js and js/logic/draft.js): the classic points scale
// and the canonical voting key derived from the voting's YouTube IDs.
package voting

import (
	"fmt"
	"regexp"
	"strings"
)

// songIDPattern is the shape of a YouTube video ID, identical to the
// frontend's [A-Za-z0-9_-]{11} validation.
var songIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// pointsScale is the classic 12–0 points scale by 1-based position.
var pointsScale = [10]int{12, 10, 8, 7, 6, 5, 4, 3, 2, 1}

// Song is a single song entry as sent by the frontend: its video id plus the
// artist/title the voter's page knew at submission time.
type Song struct {
	ID     string
	Artist string
	Title  string
}

// RankedSong is a song together with the points earned at its position.
type RankedSong struct {
	Song
	Points int
}

// Submission is one voter's ranking on its way from the API to the store. It
// is never persisted as a whole: the store writes one song_votes row per
// entry (ranked entries with their position and points, the rest as
// presence-only votes) and keeps Voter on the submissions row.
type Submission struct {
	Voter    string
	Ranked   []RankedSong
	Unranked []Song
}

// PointsForPosition returns the points awarded at a 1-based position in a
// voting of totalSongs songs, mirroring pointsForPosition in points.js:
//
//	totalSongs <= 10: the scale simply runs down to the last position
//	(no zeros); totalSongs > 10: positions 11 and beyond get 0.
func PointsForPosition(position, totalSongs int) int {
	if position < 1 || totalSongs < 1 {
		return 0
	}
	if position > totalSongs {
		return 0
	}
	if totalSongs > 10 && position > 10 {
		return 0
	}
	if position > len(pointsScale) {
		return 0
	}
	return pointsScale[position-1]
}

// ValidSongID reports whether id has the YouTube video ID shape.
func ValidSongID(id string) bool {
	return songIDPattern.MatchString(id)
}

// ValidateVotingKey parses and validates a voting key: the voting's YouTube
// IDs, unique, sorted lexicographically and joined with "," (the same
// canonical form draftKey builds in draft.js). It returns the key's song ID
// set in order, or an English error message describing what is wrong.
func ValidateVotingKey(key string) ([]string, error) {
	if strings.TrimSpace(key) == "" {
		return nil, fmt.Errorf("voting key must not be empty")
	}
	ids := strings.Split(key, ",")
	seen := make(map[string]bool, len(ids))
	for i, id := range ids {
		if !ValidSongID(id) {
			return nil, fmt.Errorf("invalid song id %q in voting key", id)
		}
		if seen[id] {
			return nil, fmt.Errorf("duplicate song id %q in voting key", id)
		}
		if i > 0 && id <= ids[i-1] {
			return nil, fmt.Errorf("voting key song ids must be sorted lexicographically")
		}
		seen[id] = true
	}
	return ids, nil
}
