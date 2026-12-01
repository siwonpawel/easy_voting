package eurovision

import "testing"

func TestIsEurovisionUpload(t *testing.T) {
	tests := []struct {
		name    string
		title   string
		channel string
		want    bool
	}{
		{name: "official contest upload", title: "Aram MP3 - Not Alone (Armenia) 2014 Eurovision Song Contest", channel: "Eurovision Song Contest", want: true},
		{name: "polish marker in title", title: "Justyna Steczkowska - GAJA (Polska) Eurowizja 2025", channel: "TVN", want: true},
		{name: "cyrillic marker in title", title: "Руслан Майдан - Песня | Евровидение 2017", channel: "Канал", want: true},
		{name: "marker only in channel", title: "Not Alone", channel: "Eurovision Song Contest", want: true},
		{name: "case insensitive", title: "some artist - some song EUROVISION 2019", channel: "", want: true},
		{name: "junior eurovision counts", title: "Artist - Song Junior EUROVISION 2012", channel: "", want: true},
		{name: "plain music video", title: "Artist - Song (Official Video)", channel: "Artist Official", want: false},
		{name: "random content", title: "Cat compilation", channel: "Someone", want: false},
		{name: "both empty", title: "", channel: "", want: false},
		{name: "marker inside word", title: "The Eurovisionaries", channel: "", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsEurovisionUpload(tt.title, tt.channel); got != tt.want {
				t.Errorf("IsEurovisionUpload(%q, %q) = %v, want %v", tt.title, tt.channel, got, tt.want)
			}
		})
	}
}
