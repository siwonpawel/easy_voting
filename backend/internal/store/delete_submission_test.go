package store

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"easy-voting/backend/internal/voting"
)

// testPostgres opens the throwaway PostgreSQL named by
// EASY_VOTING_TEST_DATABASE_URL and brings its schema up to date. Without the
// variable the test skips, so `go test ./...` needs no database (and the
// variable is deliberately not DATABASE_URL: it must never point at a real
// deployment).
func testPostgres(t *testing.T) *PostgresStore {
	t.Helper()
	dsn := os.Getenv("EASY_VOTING_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("EASY_VOTING_TEST_DATABASE_URL not set: skipping the postgres-backed store test")
	}
	ctx := context.Background()
	if err := Migrate(dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	st := New(pool)
	t.Cleanup(func() { st.Close() })
	return st
}

// voteRows counts a submission's song_votes rows straight from the table, so
// the test sees the stored votes rather than the store's own view of them.
func voteRows(t *testing.T, st *PostgresStore, submissionID int64) int {
	t.Helper()
	var n int
	if err := st.pool.QueryRow(context.Background(),
		"SELECT count(*) FROM song_votes WHERE submission_id = $1", submissionID).Scan(&n); err != nil {
		t.Fatalf("count song_votes of %d: %v", submissionID, err)
	}
	return n
}

// submissionRowExists reports whether the submissions row itself is gone.
func submissionRowExists(t *testing.T, st *PostgresStore, submissionID int64) bool {
	t.Helper()
	var n int
	if err := st.pool.QueryRow(context.Background(),
		"SELECT count(*) FROM submissions WHERE id = $1", submissionID).Scan(&n); err != nil {
		t.Fatalf("count submissions %d: %v", submissionID, err)
	}
	return n > 0
}

// cleanupVoting removes the test's own rows (a throwaway database would not
// need it, a reused one does).
func cleanupVoting(t *testing.T, st *PostgresStore, codes ...string) {
	t.Helper()
	ctx := context.Background()
	for _, code := range codes {
		var key string
		err := st.pool.QueryRow(ctx, "SELECT voting_key FROM votings WHERE code = $1", code).Scan(&key)
		if err == nil {
			if _, err := st.pool.Exec(ctx, "DELETE FROM submissions WHERE voting_key = $1", key); err != nil {
				t.Errorf("cleanup submissions of %s: %v", code, err)
			}
		}
		if _, err := st.pool.Exec(ctx, "DELETE FROM votings WHERE code = $1", code); err != nil {
			t.Errorf("cleanup voting %s: %v", code, err)
		}
	}
}

// TestDeleteSubmissionRemovesItsSongVotes pins the cascade fact behind the
// organizer's "remove this vote" action: song_votes is the only place votes
// live, its submission_id foreign key is ON DELETE CASCADE, so deleting the
// one submission row also deletes exactly that submission's votes.
func TestDeleteSubmissionRemovesItsSongVotes(t *testing.T) {
	ctx := context.Background()
	st := testPostgres(t)

	v, err := st.CreateVotingWithSongs(ctx, "Usuwanie głosu", []NewSong{
		{VideoID: "aaaaaaaaaaa"}, {VideoID: "bbbbbbbbbbb"},
	}, "", nil, nil, "")
	if err != nil {
		t.Fatalf("create voting: %v", err)
	}
	other, err := st.CreateVotingWithSongs(ctx, "Inne głosowanie", []NewSong{
		{VideoID: "ccccccccccc"}, {VideoID: "ddddddddddd"},
	}, "", nil, nil, "")
	if err != nil {
		t.Fatalf("create second voting: %v", err)
	}
	t.Cleanup(func() { cleanupVoting(t, st, v.Code, other.Code) })

	ala, err := st.CreateSubmission(ctx, v.VotingKey, v.Code, nil, voting.Submission{
		Voter: "Ala",
		Ranked: []voting.RankedSong{
			{Song: voting.Song{ID: "aaaaaaaaaaa"}, Points: 12},
			{Song: voting.Song{ID: "bbbbbbbbbbb"}, Points: 10},
		},
	})
	if err != nil {
		t.Fatalf("create submission: %v", err)
	}
	bob, err := st.CreateSubmission(ctx, v.VotingKey, v.Code, nil, voting.Submission{
		Voter:    "Bob",
		Ranked:   []voting.RankedSong{{Song: voting.Song{ID: "bbbbbbbbbbb"}, Points: 12}},
		Unranked: []voting.Song{{ID: "aaaaaaaaaaa"}},
	})
	if err != nil {
		t.Fatalf("create second submission: %v", err)
	}
	// A third submission in another voting: the id must not be removable
	// through this voting's code.
	stranger, err := st.CreateSubmission(ctx, other.VotingKey, other.Code, nil, voting.Submission{
		Voter:  "Ala",
		Ranked: []voting.RankedSong{{Song: voting.Song{ID: "ccccccccccc"}, Points: 12}},
	})
	if err != nil {
		t.Fatalf("create foreign submission: %v", err)
	}

	if got := voteRows(t, st, ala.ID); got != 2 {
		t.Fatalf("Ala song_votes = %d, want 2", got)
	}

	// The delete takes the submission and its votes, and nothing else.
	deleted, err := st.DeleteSubmission(ctx, v.Code, ala.ID)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if !deleted {
		t.Fatalf("delete reported false for an existing submission of this voting")
	}
	if submissionRowExists(t, st, ala.ID) {
		t.Errorf("submissions row %d survived", ala.ID)
	}
	if got := voteRows(t, st, ala.ID); got != 0 {
		t.Errorf("song_votes of the deleted submission = %d, want 0 (the FK is ON DELETE CASCADE)", got)
	}
	if got := voteRows(t, st, bob.ID); got != 2 {
		t.Errorf("Bob's song_votes = %d, want 2 (another voter of the same voting was touched)", got)
	}
	if got := voteRows(t, st, stranger.ID); got != 1 {
		t.Errorf("foreign submission song_votes = %d, want 1", got)
	}

	subs, err := st.ListSubmissions(ctx, v.VotingKey)
	if err != nil {
		t.Fatalf("list submissions: %v", err)
	}
	if len(subs) != 1 || subs[0].ID != bob.ID || subs[0].Voter != "Bob" {
		t.Fatalf("remaining submissions = %+v, want only Bob's", subs)
	}

	// An id of another voting is not this voting's to delete.
	deleted, err = st.DeleteSubmission(ctx, v.Code, stranger.ID)
	if err != nil {
		t.Fatalf("delete foreign: %v", err)
	}
	if deleted {
		t.Errorf("delete reported true for a submission of another voting")
	}
	if !submissionRowExists(t, st, stranger.ID) || voteRows(t, st, stranger.ID) != 1 {
		t.Errorf("the foreign submission was modified")
	}

	// Unknown submission id, unknown voting code: both a plain false.
	if deleted, err := st.DeleteSubmission(ctx, v.Code, 987654321); err != nil || deleted {
		t.Errorf("unknown submission id: deleted=%v err=%v, want false, nil", deleted, err)
	}
	if deleted, err := st.DeleteSubmission(ctx, "nope1234", bob.ID); err != nil || deleted {
		t.Errorf("unknown voting code: deleted=%v err=%v, want false, nil", deleted, err)
	}
	if !submissionRowExists(t, st, bob.ID) {
		t.Errorf("Bob's submission disappeared through a failed delete")
	}

	// The same call twice: the second one finds nothing.
	if deleted, err := st.DeleteSubmission(ctx, v.Code, ala.ID); err != nil || deleted {
		t.Errorf("repeated delete: deleted=%v err=%v, want false, nil", deleted, err)
	}
}
