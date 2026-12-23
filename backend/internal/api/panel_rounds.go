package api

import (
	"fmt"
	"sort"
	"strings"

	"easy-voting/backend/internal/store"
	"easy-voting/backend/internal/voting"
)

// roundSong is one song in the replay of a voting. Label is the full label
// used elsewhere on the panel; CompactLabel keeps the chart's right-hand
// labels readable (country + year for Eurovision entries).
type roundSong struct {
	VideoID      string
	Label        string
	CompactLabel string
}

// roundStanding is one song's place in the cumulative standings right after a
// submission. Move is the place change since the previous snapshot (positive =
// climbed); the first snapshot is compared with the voting's catalog order.
type roundStanding struct {
	Place   int
	Move    int
	Points  int
	VideoID string
	Label   string
}

// roundStandings replays a voting's submissions in chronological order. It
// returns the songs in their starting order and the cumulative standings after
// every vote. The chart draws the starting order as its "Start" column, so the
// first vote's transition is visible too.
//
// The ordering is the same as VotingStats: total points desc, then the number
// of voters that gave the song any points desc, then the highest single score
// desc, then the video id asc. All catalog songs stay in the standings even
// while they have 0 points, as they do in the final standings.
func roundStandings(catalog []store.VotingSong, subs []store.Submission) ([]roundSong, [][]roundStanding) {
	songs := roundSongs(catalog, subs)
	total := make(map[string]int, len(songs))
	voters := make(map[string]int, len(songs))
	best := make(map[string]int, len(songs))
	prevPlace := make(map[string]int, len(songs))
	for i, song := range songs {
		prevPlace[song.VideoID] = i + 1
	}

	type entry struct {
		id, label           string
		points, voters, top int
	}
	rounds := make([][]roundStanding, len(subs))
	for si, sub := range subs {
		for _, vote := range sub.Votes {
			id := vote.VideoID
			if id == "" {
				continue
			}
			total[id] += vote.Points
			if vote.Points > 0 {
				voters[id]++
			}
			if vote.Position != nil && vote.Points > best[id] {
				best[id] = vote.Points
			}
		}

		entries := make([]entry, 0, len(songs))
		for _, song := range songs {
			entries = append(entries, entry{
				id: song.VideoID, label: song.Label,
				points: total[song.VideoID], voters: voters[song.VideoID], top: best[song.VideoID],
			})
		}
		sort.SliceStable(entries, func(i, j int) bool {
			if entries[i].points != entries[j].points {
				return entries[i].points > entries[j].points
			}
			if entries[i].voters != entries[j].voters {
				return entries[i].voters > entries[j].voters
			}
			if entries[i].top != entries[j].top {
				return entries[i].top > entries[j].top
			}
			return entries[i].id < entries[j].id
		})

		rows := make([]roundStanding, 0, len(entries))
		for i, e := range entries {
			place := i + 1
			rows = append(rows, roundStanding{
				Place:   place,
				Move:    prevPlace[e.id] - place,
				Points:  e.points,
				VideoID: e.id,
				Label:   e.label,
			})
			prevPlace[e.id] = place
		}
		rounds[si] = rows
	}
	return songs, rounds
}

// roundSongs returns every song the replay needs, in starting order: catalog
// position first, then any legacy/hand-made vote outside the catalog in video
// id order. The labels are resolved once here so the replay and the chart
// cannot disagree about a song's name.
func roundSongs(catalog []store.VotingSong, subs []store.Submission) []roundSong {
	ordered := make([]store.VotingSong, len(catalog))
	copy(ordered, catalog)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Position != ordered[j].Position {
			return ordered[i].Position < ordered[j].Position
		}
		return ordered[i].VideoID < ordered[j].VideoID
	})

	songs := make([]roundSong, 0, len(ordered))
	seen := make(map[string]bool, len(ordered))
	for _, song := range ordered {
		id := song.VideoID
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		year := 0
		if song.Year != nil {
			year = *song.Year
		}
		songs = append(songs, roundSong{
			VideoID:      id,
			Label:        voting.FormatSongLabel(song.Country, year, song.Artist, song.Title, id),
			CompactLabel: compactRoundLabel(song.Country, year, song.Artist, song.Title, id),
		})
	}

	extras := map[string]string{}
	for _, sub := range subs {
		for _, vote := range sub.Votes {
			id := vote.VideoID
			if id == "" || seen[id] {
				continue
			}
			if _, ok := extras[id]; !ok {
				extras[id] = voteLabel(vote)
			}
		}
	}
	extraIDs := make([]string, 0, len(extras))
	for id := range extras {
		extraIDs = append(extraIDs, id)
	}
	sort.Strings(extraIDs)
	for _, id := range extraIDs {
		label := extras[id]
		songs = append(songs, roundSong{VideoID: id, Label: label, CompactLabel: label})
	}
	return songs
}

// compactRoundLabel is the chart's short song label. The full label remains
// available in the tooltips; country + year is enough to identify an ESC entry
// next to its line.
func compactRoundLabel(country string, year int, artist, title, videoID string) string {
	if country != "" && year != 0 {
		return fmt.Sprintf("%s %d", country, year)
	}
	if artist != "" && title != "" {
		return artist + " – " + title
	}
	return videoID
}

// --- the bump chart ---------------------------------------------------------

const (
	roundsChartLeft       = 42
	roundsChartTop        = 32
	roundsChartRowHeight  = 26
	roundsChartVoteStep   = 96
	roundsChartLabelWidth = 250
	roundsChartBottom     = 44
)

// roundsChartPalette gives neighbouring songs visibly different lines. The
// final labels identify songs even when a long voting reuses a colour.
var roundsChartPalette = []string{
	"#ffd76e", "#7dd3fc", "#a7f3d0", "#f9a8d4", "#c4b5fd",
	"#fdba74", "#86efac", "#93c5fd", "#fca5a5", "#f0abfc",
	"#fde68a", "#5eead4", "#d8b4fe", "#bef264", "#f87171",
	"#60a5fa", "#34d399", "#fb7185", "#a3e635", "#e879f9",
}

// panelRoundsChart is the server-computed geometry of the SVG bump chart. The
// template only writes shapes and text; no client-side JavaScript is needed.
type panelRoundsChart struct {
	Width  int
	Height int
	Grid   []panelRoundsGridLine
	Axis   []panelRoundsAxisLabel
	Songs  []panelRoundsSong
}

type panelRoundsGridLine struct {
	X1, X2, Y      int
	Label          string
	LabelX, LabelY int
}

type panelRoundsAxisLabel struct {
	X, Y  int
	Label string
}

type panelRoundsSong struct {
	VideoID   string
	Label     string // compact label at the last vote
	FullLabel string // native tooltip of the whole line
	Color     string
	Path      string
	Points    []panelRoundsPoint
	LabelX    int
	LabelY    int
}

type panelRoundsPoint struct {
	X, Y    int
	Tooltip string
}

// buildRoundsChart lays out the starting order plus every cumulative round as
// one SVG polyline per song. Songs are emitted in final-standings order, so
// their right-hand labels sit next to their last point without crossing.
func buildRoundsChart(songs []roundSong, rounds [][]roundStanding) *panelRoundsChart {
	if len(songs) == 0 || len(rounds) == 0 {
		return nil
	}
	lastX := roundsChartLeft + roundsChartVoteStep*len(rounds)
	lastY := roundsChartTop + roundsChartRowHeight*(len(songs)-1)
	chart := &panelRoundsChart{
		Width:  lastX + roundsChartLabelWidth,
		Height: lastY + roundsChartBottom,
	}

	// Too many horizontal rules turn into a solid band; keep about 25.
	gridStep := 1
	if len(songs) > 25 {
		gridStep = (len(songs) + 24) / 25
	}
	lastGridPlace := 0
	addGrid := func(place int) {
		if place == lastGridPlace {
			return
		}
		lastGridPlace = place
		y := roundsChartTop + roundsChartRowHeight*(place-1)
		chart.Grid = append(chart.Grid, panelRoundsGridLine{
			X1: roundsChartLeft, X2: lastX, Y: y,
			Label: fmt.Sprintf("%d", place), LabelX: roundsChartLeft - 8, LabelY: y + 4,
		})
	}
	for place := 1; place <= len(songs); place += gridStep {
		addGrid(place)
	}
	addGrid(len(songs))

	chart.Axis = append(chart.Axis, panelRoundsAxisLabel{
		X: roundsChartLeft, Y: chart.Height - 16, Label: "Start",
	})
	for i := range rounds {
		chart.Axis = append(chart.Axis, panelRoundsAxisLabel{
			X: roundsChartLeft + roundsChartVoteStep*(i+1),
			Y: chart.Height - 16, Label: fmt.Sprintf("%d", i+1),
		})
	}

	byID := make(map[string]roundSong, len(songs))
	startPlace := make(map[string]int, len(songs))
	for i, song := range songs {
		byID[song.VideoID] = song
		startPlace[song.VideoID] = i + 1
	}
	roundByID := make([]map[string]roundStanding, len(rounds))
	for i, round := range rounds {
		roundByID[i] = make(map[string]roundStanding, len(round))
		for _, standing := range round {
			roundByID[i][standing.VideoID] = standing
		}
	}

	for i, final := range rounds[len(rounds)-1] {
		song := byID[final.VideoID]
		label := song.CompactLabel
		if label == "" {
			label = song.Label
		}
		line := panelRoundsSong{
			VideoID: song.VideoID, Label: label, FullLabel: song.Label,
			Color: roundsChartPalette[i%len(roundsChartPalette)],
		}
		coordinates := make([]string, 0, len(rounds)+1)
		addPoint := func(vote, place, points int) {
			x := roundsChartLeft + roundsChartVoteStep*vote
			y := roundsChartTop + roundsChartRowHeight*(place-1)
			tooltip := fmt.Sprintf("%s — Start: %d. miejsce", song.Label, place)
			if vote > 0 {
				tooltip = fmt.Sprintf("%s — Po głosie %d: %d. miejsce, %d pkt",
					song.Label, vote, place, points)
			}
			line.Points = append(line.Points, panelRoundsPoint{X: x, Y: y, Tooltip: tooltip})
			coordinates = append(coordinates, fmt.Sprintf("%d,%d", x, y))
		}
		addPoint(0, startPlace[song.VideoID], 0)
		for vote := range rounds {
			standing := roundByID[vote][song.VideoID]
			addPoint(vote+1, standing.Place, standing.Points)
		}
		line.Path = strings.Join(coordinates, " ")
		line.LabelX = lastX + 12
		line.LabelY = roundsChartTop + roundsChartRowHeight*(final.Place-1) + 4
		chart.Songs = append(chart.Songs, line)
	}
	return chart
}
