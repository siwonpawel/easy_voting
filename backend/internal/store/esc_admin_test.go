package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

// The admin panel's two catalog operations against a real PostgreSQL: the
// missing-link list and the single-entry update (its row count, its search
// keys, and the unique identity key the rename can collide with). Both skip
// unless EASY_VOTING_TEST_DATABASE_URL names a scratch database.
const escAdminTestYear = 2999

// seedESCEditorium creates the edition, the two countries and the entries the
// admin-panel tests work on. Every insert is idempotent and the cleanup only
// removes what this test could have created, so a scratch database shared with
// the other suites stays usable.
func seedESCEditorium(t *testing.T, st *PostgresStore) {
	t.Helper()
	ctx := context.Background()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := st.pool.Exec(ctx, query, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	// The panel's own year/country ids: far outside the imported 1956..2025
	// range, so nothing here can shadow real catalog data.
	exec(`INSERT INTO esc_countries (code, name_en, name_pl, name_en_norm, name_pl_norm)
	      VALUES ('zz', 'Zetland', 'Zetlandia', 'zetland', 'zetlandia'),
	             ('yy', 'Yetland', 'Yetlandia', 'yetland', 'yetlandia')
	      ON CONFLICT (code) DO NOTHING`)
	exec(`INSERT INTO esc_contests (year, host_country, host_city)
	      VALUES ($1, 'zz', 'Testowo') ON CONFLICT (year) DO NOTHING`, escAdminTestYear)
	exec(`DELETE FROM esc_entries WHERE year = $1`, escAdminTestYear)
	exec(`INSERT INTO esc_entries (year, country_code, performer, song, place_final, youtube_url, performer_norm, song_norm)
	      VALUES ($1, 'zz', 'Old Performer', 'Old Song', 7, NULL, 'old performer', 'old song'),
	             ($1, 'yy', 'Other Act', 'Other Song', 3, 'https://youtube.com/watch?v=OTHERACT123', 'other act', 'other song'),
	             ($1, 'zz', 'Blank Act', 'Blank Song', NULL, '   ', 'blank act', 'blank song')`,
		escAdminTestYear)
	t.Cleanup(func() {
		ctx := context.Background()
		if _, err := st.pool.Exec(ctx, `DELETE FROM esc_entries WHERE year = $1`, escAdminTestYear); err != nil {
			t.Errorf("cleanup entries: %v", err)
		}
		if _, err := st.pool.Exec(ctx, `DELETE FROM esc_contests WHERE year = $1`, escAdminTestYear); err != nil {
			t.Errorf("cleanup contest: %v", err)
		}
		// The two country rows go only when nothing else points at them.
		if _, err := st.pool.Exec(ctx,
			`DELETE FROM esc_countries WHERE code IN ('zz', 'yy')
			   AND NOT EXISTS (SELECT 1 FROM esc_entries e WHERE e.country_code = esc_countries.code)
			   AND NOT EXISTS (SELECT 1 FROM esc_votes v WHERE v.from_country = esc_countries.code
			                                 OR v.to_country = esc_countries.code)`); err != nil {
			t.Errorf("cleanup countries: %v", err)
		}
	})
}

// escEntryRow is the stored state of one entry, read straight from the table so
// the assertions see the columns rather than the store's own view of them.
type escEntryRow struct {
	Performer     string
	Song          string
	YouTubeURL    sql.NullString
	PerformerNorm string
	SongNorm      string
	PlaceFinal    sql.NullInt64
}

func readESCEntry(t *testing.T, st *PostgresStore, year int, country, performer, song string) escEntryRow {
	t.Helper()
	var row escEntryRow
	err := st.pool.QueryRow(context.Background(),
		`SELECT performer, song, youtube_url, performer_norm, song_norm, place_final
		   FROM esc_entries WHERE year = $1 AND country_code = $2 AND performer = $3 AND song = $4`,
		year, country, performer, song).
		Scan(&row.Performer, &row.Song, &row.YouTubeURL, &row.PerformerNorm, &row.SongNorm, &row.PlaceFinal)
	if err != nil {
		t.Fatalf("read entry %d/%s %q/%q: %v", year, country, performer, song, err)
	}
	return row
}

// TestListESCEntriesWithoutYouTube pins the to-do query: NULL, empty and blank
// links all count as missing, an entry with a link never does, and the order is
// the newest edition first.
func TestListESCEntriesWithoutYouTube(t *testing.T) {
	st := testPostgres(t)
	seedESCEditorium(t, st)

	entries, err := st.ListESCEntriesWithoutYouTube(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, e := range entries {
		if e.YouTubeURL != "" || e.HasYouTube {
			t.Errorf("the list holds an entry with a link: %+v", e)
		}
	}
	// The country name comes from the join, so the page can print it.
	got := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Year != escAdminTestYear {
			continue
		}
		if e.NamePL != "Zetlandia" && e.NamePL != "Yetlandia" {
			t.Errorf("entry %d/%s carries no Polish country name: %q", e.Year, e.CountryCode, e.NamePL)
		}
		got = append(got, e.Performer)
	}
	// Ordered by year desc, then the Polish country name, then the performer:
	// both of these are 'zz' (Zetlandia), so the performer decides.
	want := []string{"Blank Act", "Old Performer"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("missing-link entries of %d = %v, want %v", escAdminTestYear, got, want)
	}
}

// TestUpdateESCEntry rewrites one entry: the new names and link land in the
// row, the search keys follow the names (so the renamed entry stays findable),
// the columns an edit does not touch survive, and an empty link clears the
// column.
func TestUpdateESCEntry(t *testing.T) {
	ctx := context.Background()
	st := testPostgres(t)
	seedESCEditorium(t, st)

	updated, err := st.UpdateESCEntry(ctx, ESCEntryUpdate{
		Year:         escAdminTestYear,
		CountryCode:  "zz",
		OldPerformer: "Old Performer",
		OldSong:      "Old Song",
		Performer:    "New Performer",
		Song:         "New Song",
		YouTubeURL:   "https://youtube.com/watch?v=NEWPERF0RM1",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Performer != "New Performer" || updated.Song != "New Song" ||
		updated.YouTubeURL != "https://youtube.com/watch?v=NEWPERF0RM1" || !updated.HasYouTube {
		t.Errorf("update returned %+v, want the new values", updated)
	}

	row := readESCEntry(t, st, escAdminTestYear, "zz", "New Performer", "New Song")
	if got := row.YouTubeURL.String; got != "https://youtube.com/watch?v=NEWPERF0RM1" {
		t.Errorf("stored link = %q", got)
	}
	// The search keys are recomputed from the new names.
	if row.PerformerNorm != FoldSearchToken("New Performer") || row.SongNorm != FoldSearchToken("New Song") {
		t.Errorf("search keys = %q / %q, want the folded new names", row.PerformerNorm, row.SongNorm)
	}
	// Columns the panel does not edit keep their values.
	if !row.PlaceFinal.Valid || row.PlaceFinal.Int64 != 7 {
		t.Errorf("place_final = %+v, want 7", row.PlaceFinal)
	}

	// The renamed entry is still found by the public search.
	hits, err := st.ESCSearch(ctx, nil, []string{FoldSearchToken("New Performer")}, 5)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	found := false
	for _, h := range hits {
		if h.Year == escAdminTestYear && h.CountryCode == "zz" && h.Song == "New Song" {
			found = true
		}
	}
	if !found {
		t.Errorf("the renamed entry is not searchable: %+v", hits)
	}

	// An empty link clears the column (the entry drops back to "missing").
	if _, err := st.UpdateESCEntry(ctx, ESCEntryUpdate{
		Year:         escAdminTestYear,
		CountryCode:  "zz",
		OldPerformer: "New Performer",
		OldSong:      "New Song",
		Performer:    "New Performer",
		Song:         "New Song",
		YouTubeURL:   "   ",
	}); err != nil {
		t.Fatalf("clear link: %v", err)
	}
	if row = readESCEntry(t, st, escAdminTestYear, "zz", "New Performer", "New Song"); row.YouTubeURL.Valid {
		t.Errorf("link not cleared: %+v", row.YouTubeURL)
	}
}

// TestUpdateESCEntryNotFound: nothing matches the identity in the form (someone
// changed the entry first), which the handler answers with a 404.
func TestUpdateESCEntryNotFound(t *testing.T) {
	st := testPostgres(t)
	seedESCEditorium(t, st)

	_, err := st.UpdateESCEntry(context.Background(), ESCEntryUpdate{
		Year:         escAdminTestYear,
		CountryCode:  "zz",
		OldPerformer: "Nobody",
		OldSong:      "Nothing",
		Performer:    "Somebody",
		Song:         "Something",
	})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// TestUpdateESCEntryDuplicate: renaming an entry onto another entry's identity
// key is refused by the unique index and reported as ErrESCDuplicate, and the
// row it would have overwritten is untouched.
func TestUpdateESCEntryDuplicate(t *testing.T) {
	st := testPostgres(t)
	seedESCEditorium(t, st)

	_, err := st.UpdateESCEntry(context.Background(), ESCEntryUpdate{
		Year:         escAdminTestYear,
		CountryCode:  "zz",
		OldPerformer: "Blank Act",
		OldSong:      "Blank Song",
		Performer:    "Old Performer",
		Song:         "Old Song",
	})
	if !errors.Is(err, ErrESCDuplicate) {
		t.Fatalf("err = %v, want ErrESCDuplicate", err)
	}
	// Both rows still hold their own names.
	readESCEntry(t, st, escAdminTestYear, "zz", "Blank Act", "Blank Song")
	readESCEntry(t, st, escAdminTestYear, "zz", "Old Performer", "Old Song")
}

// TestUpdateESCEntrySameCountryOnly: the identity key includes the country, so
// giving two different countries the same performer and song is not a collision
// — the edit succeeds and leaves one entry per country.
func TestUpdateESCEntrySameCountryOnly(t *testing.T) {
	st := testPostgres(t)
	seedESCEditorium(t, st)

	if _, err := st.UpdateESCEntry(context.Background(), ESCEntryUpdate{
		Year:         escAdminTestYear,
		CountryCode:  "yy",
		OldPerformer: "Other Act",
		OldSong:      "Other Song",
		Performer:    "Old Performer",
		Song:         "Old Song",
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	readESCEntry(t, st, escAdminTestYear, "yy", "Old Performer", "Old Song")
	readESCEntry(t, st, escAdminTestYear, "zz", "Old Performer", "Old Song")
}
