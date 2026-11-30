package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"eurovision-voting/backend/internal/store"
)

// persistSongs runs the wizard's persist step directly with the given
// review rows (bypassing the preview render) and returns the created
// voting via the fake store. wantVotings is the total number of managed
// votings expected in the store afterwards.
func persistSongs(t *testing.T, ts *httptest.Server, st *memStore, wantVotings int, title, pin string, songs []store.NewSong) store.Voting {
	t.Helper()
	vals := wizardValues(title, "unused", pin)
	vals.Set("songcount", strconv.Itoa(len(songs)))
	for i, s := range songs {
		p := "song_" + strconv.Itoa(i) + "_"
		vals.Set(p+"id", s.VideoID)
		vals.Set(p+"country", s.Country)
		if s.Year != 0 {
			vals.Set(p+"year", strconv.Itoa(s.Year))
		} else {
			vals.Set(p+"year", "")
		}
		vals.Set(p+"artist", s.Artist)
		vals.Set(p+"title", s.Title)
	}
	code, body := postWizard(t, ts, "/create/persist", vals)
	if code != http.StatusOK {
		t.Fatalf("persist status = %d, body = %s", code, body)
	}
	votings, err := st.ListAllVotings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(votings) != wantVotings {
		t.Fatalf("votings = %d, want %d", len(votings), wantVotings)
	}
	return votings[len(votings)-1]
}

func newSong(id, country string, year int, artist, title string) store.NewSong {
	return store.NewSong{VideoID: id, Country: country, Year: year, Artist: artist, Title: title}
}

func TestCanonicalSongRecordSharedAcrossVotings(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()

	// Voting A: Armenia 2014, artist "Aram MP3", title "Not Alone".
	a := persistSongs(t, ts, st, 1, "A", "1234",
		[]store.NewSong{newSong("aaaaaaaaaaa", "Armenia", 2014, "Aram MP3", "Not Alone")})
	// Voting B: same (country, year), different video, updated names.
	b := persistSongs(t, ts, st, 2, "B", "1234",
		[]store.NewSong{newSong("bbbbbbbbbbb", "Armenia", 2014, "Aram MP3", "Not Alone (Live)")})

	st.mu.Lock()
	if len(st.songs) != 1 {
		t.Fatalf("canonical songs rows = %d, want 1", len(st.songs))
	}
	idA, idB := st.catalogs[a.Code][0].SongID, st.catalogs[b.Code][0].SongID
	if idA == nil || idB == nil || *idA != *idB {
		t.Fatalf("voting_songs not linked to one shared record: A=%v B=%v", idA, idB)
	}
	// Linked rows keep their fallback columns empty.
	if st.catalogs[a.Code][0].Artist != "" || st.catalogs[a.Code][0].Title != "" {
		t.Errorf("linked row keeps fallback names: %+v", st.catalogs[a.Code][0])
	}
	st.mu.Unlock()

	// The second organizer's non-empty values updated the canonical
	// record, so BOTH votings render the updated names.
	for _, code := range []string{a.Code, b.Code} {
		songs, err := st.ListSongs(ctx, code)
		if err != nil {
			t.Fatal(err)
		}
		if len(songs) != 1 {
			t.Fatalf("catalog of %s = %d songs", code, len(songs))
		}
		if songs[0].Artist != "Aram MP3" || songs[0].Title != "Not Alone (Live)" {
			t.Errorf("voting %s renders %+v, want the updated canonical record", code, songs[0])
		}
		if songs[0].Country != "Armenia" || songs[0].Year == nil || *songs[0].Year != 2014 {
			t.Errorf("voting %s renders %+v, want Armenia 2014", code, songs[0])
		}
	}

	// Deleting voting A leaves the canonical record intact for B.
	if err := st.DeleteVoting(ctx, a.Code); err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	if len(st.songs) != 1 {
		t.Errorf("canonical record deleted with the voting")
	}
	st.mu.Unlock()
	songs, err := st.ListSongs(ctx, b.Code)
	if err != nil || len(songs) != 1 {
		t.Fatalf("voting B catalog broken after A's deletion: %v %d", err, len(songs))
	}
	if songs[0].Title != "Not Alone (Live)" {
		t.Errorf("voting B renders %+v after A's deletion", songs[0])
	}
}

func TestUnlinkedSongUsesFallbackNames(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()

	v := persistSongs(t, ts, st, 1, "Bare", "1234",
		[]store.NewSong{newSong("ccccccccccc", "", 0, "Some Artist", "Some Title")})

	st.mu.Lock()
	row := st.catalogs[v.Code][0]
	st.mu.Unlock()
	if row.SongID != nil {
		t.Errorf("song without country/year got linked: %+v", row)
	}
	songs, err := st.ListSongs(ctx, v.Code)
	if err != nil || len(songs) != 1 {
		t.Fatalf("catalog: %v %d", err, len(songs))
	}
	if songs[0].Artist != "Some Artist" || songs[0].Title != "Some Title" ||
		songs[0].Country != "" || songs[0].Year != nil {
		t.Errorf("unlinked song renders %+v, want fallback names", songs[0])
	}
}

func TestDuplicateCountryYearRejected(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	// Persist rejects two rows sharing (country, year) in one paste.
	vals := wizardValues("Dup", "unused", "1234")
	vals.Set("songcount", "2")
	vals.Set("song_0_id", "aaaaaaaaaaa")
	vals.Set("song_0_country", "Polska")
	vals.Set("song_0_year", "2025")
	vals.Set("song_0_artist", "A")
	vals.Set("song_0_title", "T")
	vals.Set("song_1_id", "bbbbbbbbbbb")
	vals.Set("song_1_country", "Polska")
	vals.Set("song_1_year", "2025")
	vals.Set("song_1_artist", "B")
	vals.Set("song_1_title", "U")
	code, body := postWizard(t, ts, "/create/persist", vals)
	if code != http.StatusBadRequest {
		t.Fatalf("persist status = %d, want 400", code)
	}
	if !strings.Contains(body, "Duplikat kraju i roku") {
		t.Errorf("missing duplicate country/year message: %s", body)
	}

	// The preview warns about it while staying editable.
	pv := url.Values{
		"title":  {"Dup"},
		"videos": {"Polska 2025 - A - T https://youtu.be/aaaaaaaaaaa\nPolska 2025 - B - U https://youtu.be/bbbbbbbbbbb"},
		"pin":    {"1234"},
		"pin2":   {"1234"},
	}
	code, body = postWizard(t, ts, "/create/preview", pv)
	if code != http.StatusOK {
		t.Fatalf("preview status = %d", code)
	}
	if !strings.Contains(body, "jeden kraj może wystąpić tylko raz") {
		t.Errorf("preview missing the duplicate warning: %s", body)
	}
}

func TestLinkedSongNamesFilledFromPayload(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()

	// A linked row created with empty names: a voter's payload fills the
	// canonical record (never overwriting non-empty values).
	v := persistSongs(t, ts, st, 1, "Empty", "1234", []store.NewSong{
		newSong("aaaaaaaaaaa", "Armenia", 2014, "", ""),
		newSong("bbbbbbbbbbb", "", 0, "", ""),
	})
	key := "aaaaaaaaaaa,bbbbbbbbbbb"
	submit(t, ts, key, v.Code,
		`{"voter":"Ala","code":"`+v.Code+`","ranked":[`+
			`{"id":"aaaaaaaaaaa","artist":"Aram MP3","title":"Not Alone"},{"id":"bbbbbbbbbbb","artist":"X","title":"Y"}],`+
			`"unranked":[]}`)

	songs, err := st.ListSongs(ctx, v.Code)
	if err != nil || len(songs) != 2 {
		t.Fatalf("catalog: %v %d", err, len(songs))
	}
	var linked, unlinked store.VotingSong
	for _, s := range songs {
		if s.VideoID == "aaaaaaaaaaa" {
			linked = s
		} else {
			unlinked = s
		}
	}
	if linked.Artist != "Aram MP3" || linked.Title != "Not Alone" {
		t.Errorf("linked song not filled from payload: %+v", linked)
	}
	if unlinked.Artist != "X" || unlinked.Title != "Y" {
		t.Errorf("unlinked song not filled from payload: %+v", unlinked)
	}
}
