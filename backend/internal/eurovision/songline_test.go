package eurovision

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseSongLine(t *testing.T) {
	const id1 = "ChkJpnOgIwQ" // Armenia 2014 example
	const id2 = "eg5RtEX1zJ0"
	const id3 = "c0kP074Mw0k"

	tests := []struct {
		name     string
		line     string
		want     SongLine
		wantWarn []string
	}{
		{
			name: "google-form line: country year - artist - \"title\" + watch URL",
			line: `1. Armenia 2014 - Aram MP3 "Not Alone" https://www.youtube.com/watch?v=` + id1,
			want: SongLine{VideoID: id1, Country: "Armenia", Year: 2014, Artist: "Aram MP3", Title: "Not Alone"},
		},
		{
			name: "country year - artist - title + bare id (no numbering)",
			line: "Polska 2025 - Justyna Steczkowska - GAJA " + id2,
			want: SongLine{VideoID: id2, Country: "Polska", Year: 2025, Artist: "Justyna Steczkowska", Title: "GAJA"},
		},
		{
			name: "bare link with query",
			line: "https://youtu.be/" + id3 + "?t=42",
			want: SongLine{VideoID: id3},
		},
		{
			name: "multi-word countries",
			line: "Wielka Brytania 2004 - Artist - Title https://youtu.be/" + id1,
			want: SongLine{VideoID: id1, Country: "Wielka Brytania", Year: 2004, Artist: "Artist", Title: "Title"},
		},
		{
			name: "multi-word country with and",
			line: "Serbia i Czarnogóra 2005 - No Name - Zauvijek moja https://youtu.be/" + id2,
			want: SongLine{VideoID: id2, Country: "Serbia i Czarnogóra", Year: 2005, Artist: "No Name", Title: "Zauvijek moja"},
		},
		{
			name: "Macedonia Północna",
			line: "Macedonia Północna 2004 - Tose Proeski - Life https://youtu.be/" + id3,
			want: SongLine{VideoID: id3, Country: "Macedonia Północna", Year: 2004, Artist: "Tose Proeski", Title: "Life"},
		},
		{
			name: "quoted title containing a dash",
			line: "Polska 2025 - Artist - \"Tytuł - z myślnikiem\" https://youtu.be/" + id1,
			want: SongLine{VideoID: id1, Country: "Polska", Year: 2025, Artist: "Artist", Title: "Tytuł - z myślnikiem"},
		},
		{
			name: "artist + quoted title, no country/year",
			line: "Justyna Steczkowska \"GAJA\" https://youtu.be/" + id2,
			want: SongLine{VideoID: id2, Artist: "Justyna Steczkowska", Title: "GAJA"},
		},
		{
			name: "country year - artist + quoted title",
			line: "Ukraina 2004 - Ruslana - \"Wild Dances\" https://youtu.be/" + id3,
			want: SongLine{VideoID: id3, Country: "Ukraina", Year: 2004, Artist: "Ruslana", Title: "Wild Dances"},
		},
		{
			name: "artist - title, no year (pattern c)",
			line: "Justyna - GAJA https://youtu.be/" + id1,
			want: SongLine{VideoID: id1, Artist: "Justyna", Title: "GAJA"},
		},
		{
			name: "title with extra dash survives via rejoin",
			line: "A - B - C https://youtu.be/" + id2,
			want: SongLine{VideoID: id2, Artist: "A", Title: "B - C"},
		},
		{
			name: "only quoted title (pattern d)",
			line: `"Sobranie" https://youtu.be/` + id3,
			want: SongLine{VideoID: id3, Title: "Sobranie"},
		},
		{
			name: "country + year + quoted title, no artist",
			line: `Armenia 2014 "Not Alone" https://youtu.be/` + id1,
			want: SongLine{VideoID: id1, Country: "Armenia", Year: 2014, Title: "Not Alone"},
		},
		{
			name:     "garbage descriptor -> warning, empty metadata",
			line:     "cokolwiek dziwnego https://youtu.be/" + id2,
			want:     SongLine{VideoID: id2},
			wantWarn: []string{"nie rozpoznano opisu"},
		},
		{
			name:     "no link at all",
			line:     "Polska 2025 - Justyna - GAJA",
			want:     SongLine{},
			wantWarn: []string{"nie zawiera linku do YouTube"},
		},
		{
			name:     "multiple links -> first wins",
			line:     "https://youtu.be/" + id1 + " https://youtu.be/" + id2,
			want:     SongLine{VideoID: id1},
			wantWarn: []string{"więcej niż jeden link"},
		},
		{
			name: "year below 1950 treated as absent (falls to artist - title)",
			line: "Armenia 1900 - X - Y https://youtu.be/" + id3,
			want: SongLine{VideoID: id3, Artist: "Armenia 1900", Title: "X - Y"},
		},
		{
			name: "numbering with parenthesis",
			line: "3) Polska 2025 - A - B https://youtu.be/" + id1,
			want: SongLine{VideoID: id1, Country: "Polska", Year: 2025, Artist: "A", Title: "B"},
		},
		{
			name: "bare year as first part",
			line: "2014 - Aram MP3 - Not Alone https://youtu.be/" + id2,
			want: SongLine{VideoID: id2, Year: 2014, Artist: "Aram MP3", Title: "Not Alone"},
		},
		{
			name: "dangling separator before the link",
			line: "Armenia 2014 - Aram MP3 - https://youtu.be/" + id3,
			want: SongLine{VideoID: id3, Country: "Armenia", Year: 2014, Artist: "Aram MP3"},
		},
		{
			name:     "unbalanced quote -> no quoted title",
			line:     `Artist "Nie domknięty https://youtu.be/` + id1,
			want:     SongLine{VideoID: id1},
			wantWarn: []string{"nie rozpoznano opisu"},
		},
		{
			name: "country truncated to 80",
			line: strings.Repeat("A", 90) + " 2014 - X - Y https://youtu.be/" + id2,
			want: SongLine{VideoID: id2, Country: strings.Repeat("A", 80), Year: 2014, Artist: "X", Title: "Y"},
		},
		{
			name: "en dash separators work like hyphens",
			line: "Polska 2025 – Justyna Steczkowska – GAJA https://youtu.be/" + id3,
			want: SongLine{VideoID: id3, Country: "Polska", Year: 2025, Artist: "Justyna Steczkowska", Title: "GAJA"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseSongLine(tt.line)
			if got.VideoID != tt.want.VideoID || got.Country != tt.want.Country || got.Year != tt.want.Year ||
				got.Artist != tt.want.Artist || got.Title != tt.want.Title {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
			for _, w := range tt.wantWarn {
				if !containsSubstring(got.Warnings, w) {
					t.Errorf("warnings %v missing %q", got.Warnings, w)
				}
			}
			if tt.wantWarn == nil && len(got.Warnings) > 0 {
				t.Errorf("unexpected warnings %v", got.Warnings)
			}
		})
	}
}

func containsSubstring(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func TestFormatSongLabel(t *testing.T) {
	tests := []struct {
		country       string
		year          int
		artist, title string
		want          string
	}{
		{"Armenia", 2014, "Aram MP3", "Not Alone", "Armenia 2014 — Aram MP3 – Not Alone"},
		{"", 0, "Artist", "Title", "Artist – Title"},
		{"Polska", 2025, "", "GAJA", "eg5RtEX1zJ0"},
		{"", 0, "", "", "eg5RtEX1zJ0"},
		{"Polska", 0, "A", "T", "A – T"},
	}
	for _, tt := range tests {
		got := FormatSongLabel(tt.country, tt.year, tt.artist, tt.title, "eg5RtEX1zJ0")
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("FormatSongLabel(%q, %d, %q, %q) = %q, want %q",
				tt.country, tt.year, tt.artist, tt.title, got, tt.want)
		}
	}
}
