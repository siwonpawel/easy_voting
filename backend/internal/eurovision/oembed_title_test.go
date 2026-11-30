package eurovision

import "testing"

func TestParseOEmbedTitle(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		want  OEmbedSongInfo
		match bool
	}{
		{
			name:  "ESC shape with country then year",
			in:    "Aram MP3 - Not Alone (Armenia) 2014 Eurovision Song Contest",
			want:  OEmbedSongInfo{Artist: "Aram MP3", Title: "Not Alone", Country: "Armenia", Year: 2014},
			match: true,
		},
		{
			name:  "Polish shape, Eurowizja",
			in:    "Justyna Steczkowska - GAJA (Polska) Eurowizja 2025",
			want:  OEmbedSongInfo{Artist: "Justyna Steczkowska", Title: "GAJA", Country: "Polska", Year: 2025},
			match: true,
		},
		{
			name:  "Denmark shape, year after contest name",
			in:    "Rasmussen - Higher Ground (Denmark) Eurovision 2018",
			want:  OEmbedSongInfo{Artist: "Rasmussen", Title: "Higher Ground", Country: "Denmark", Year: 2018},
			match: true,
		},
		{
			name:  "no dash: title only",
			in:    "GAJA (Polska) Eurowizja 2025",
			want:  OEmbedSongInfo{Title: "GAJA", Country: "Polska", Year: 2025},
			match: true,
		},
		{
			name:  "no parens: year kept, country empty, trailing year stripped",
			in:    "Aram MP3 - Not Alone Eurovision 2014",
			want:  OEmbedSongInfo{Artist: "Aram MP3", Title: "Not Alone Eurovision", Year: 2014},
			match: true,
		},
		{
			name:  "dash inside the song title",
			in:    "Artist - Rock - A (Country) 2020",
			want:  OEmbedSongInfo{Artist: "Artist", Title: "Rock - A", Country: "Country", Year: 2020},
			match: true,
		},
		{
			name:  "em dash separator",
			in:    "Artist — Tytuł (Kraj) 2019",
			want:  OEmbedSongInfo{Artist: "Artist", Title: "Tytuł", Country: "Kraj", Year: 2019},
			match: true,
		},
		{
			name:  "year in parens: year kept, no country",
			in:    "Artist - Title (2014) Eurovision",
			want:  OEmbedSongInfo{Artist: "Artist", Title: "Title", Year: 2014},
			match: true,
		},
		{
			name:  "noise parenthetical is not a country",
			in:    "Rasmussen - Higher Ground (LIVE) | Denmark | Eurovision 2018",
			want:  OEmbedSongInfo{Artist: "Rasmussen", Title: "Higher Ground", Year: 2018},
			match: true,
		},
		{
			name:  "pipe separator cut",
			in:    "Justyna Steczkowska - GAJA | Eurowizja 2025 | Poland",
			want:  OEmbedSongInfo{Artist: "Justyna Steczkowska", Title: "GAJA", Year: 2025},
			match: true,
		},
		{
			name:  "mid-word year is not a year",
			in:    "Artist - Song2024 (Polska)",
			want:  OEmbedSongInfo{Artist: "Artist", Title: "Song2024", Country: "Polska"},
			match: true,
		},
		{
			name:  "empty title falls back",
			in:    "(Armenia) 2014",
			want:  OEmbedSongInfo{},
			match: false,
		},
		{
			name:  "only separators",
			in:    " - (2014)",
			want:  OEmbedSongInfo{},
			match: false,
		},
		{
			name:  "whitespace",
			in:    "   ",
			want:  OEmbedSongInfo{},
			match: false,
		},
		{
			name:  "plain words, no metadata",
			in:    "coś tam bez danych",
			want:  OEmbedSongInfo{Title: "coś tam bez danych"},
			match: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseOEmbedTitle(tc.in)
			if ok != tc.match {
				t.Fatalf("match = %v, want %v", ok, tc.match)
			}
			if got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
