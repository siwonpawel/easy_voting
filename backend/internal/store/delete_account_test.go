package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"easy-voting/backend/internal/voting"
)

// userRowExists asks the users table itself whether the account is still
// there, rather than going through GetUserAuth.
func userRowExists(t *testing.T, st *PostgresStore, username string) bool {
	t.Helper()
	var n int
	if err := st.pool.QueryRow(context.Background(),
		"SELECT count(*) FROM users WHERE username = $1", username).Scan(&n); err != nil {
		t.Fatalf("count users %q: %v", username, err)
	}
	return n > 0
}

// submissionUserID reads the account a submission is linked to straight from
// the table ("" when anonymous or when the row is gone).
func submissionUserID(t *testing.T, st *PostgresStore, submissionID int64) string {
	t.Helper()
	var userID *string
	err := st.pool.QueryRow(context.Background(),
		"SELECT user_id FROM submissions WHERE id = $1", submissionID).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ""
	}
	if err != nil {
		t.Fatalf("read user_id of %d: %v", submissionID, err)
	}
	if userID == nil {
		return ""
	}
	return *userID
}

// cleanupUsers removes the accounts a test created (a throwaway database would
// not need it, a reused one does).
func cleanupUsers(t *testing.T, st *PostgresStore, usernames ...string) {
	t.Helper()
	for _, u := range usernames {
		if _, err := st.pool.Exec(context.Background(),
			"DELETE FROM users WHERE username = $1", u); err != nil {
			t.Errorf("cleanup user %q: %v", u, err)
		}
	}
}

// account is the Account of a test voter: created on first use with this PIN.
func account(username string) *Account {
	return &Account{Username: username, Pin: "1234"}
}

// TestDeleteSubmissionDropsVotelessAccount pins the rule behind the removal:
// an account exists only to own its votes, so removing a vote that was the
// account's last one anywhere deletes the account in the same transaction. An
// account with a vote left in another voting, another voter of the same voting
// and an anonymous vote all leave users untouched.
func TestDeleteSubmissionDropsVotelessAccount(t *testing.T) {
	ctx := context.Background()
	st := testPostgres(t)

	// Usernames carry the test's own mark, so a reused database cannot
	// collide with another run's rows.
	suffix := time.Now().Format("150405.000000")
	ala := "test.ala." + suffix
	ola := "test.ola." + suffix
	ewa := "test.ewa." + suffix

	v, err := st.CreateVotingWithSongs(ctx, "Konto po usunięciu głosu", []NewSong{
		{VideoID: "aaaaaaaaaaa"}, {VideoID: "bbbbbbbbbbb"},
	}, "", nil, nil, "")
	if err != nil {
		t.Fatalf("create voting: %v", err)
	}
	other, err := st.CreateVotingWithSongs(ctx, "Inne głosowanie", []NewSong{
		{VideoID: "ccccccccccc"},
	}, "", nil, nil, "")
	if err != nil {
		t.Fatalf("create second voting: %v", err)
	}
	t.Cleanup(func() {
		cleanupVoting(t, st, v.Code, other.Code)
		cleanupUsers(t, st, ala, ola, ewa)
	})

	// (a) Ala's only vote is in this voting: removing it must take her
	// account with it.
	alaSub, err := st.CreateSubmission(ctx, v.VotingKey, v.Code, account(ala), voting.Submission{
		Voter: "Ala",
		Ranked: []voting.RankedSong{
			{Song: voting.Song{ID: "aaaaaaaaaaa"}, Points: 12},
			{Song: voting.Song{ID: "bbbbbbbbbbb"}, Points: 10},
		},
	})
	if err != nil {
		t.Fatalf("create ala's submission: %v", err)
	}
	// (b) Ola votes here and in another voting: her account must survive the
	// removal of the first vote.
	olaHere, err := st.CreateSubmission(ctx, v.VotingKey, v.Code, account(ola), voting.Submission{
		Voter:  "Ola",
		Ranked: []voting.RankedSong{{Song: voting.Song{ID: "bbbbbbbbbbb"}, Points: 12}},
	})
	if err != nil {
		t.Fatalf("create ola's submission: %v", err)
	}
	olaThere, err := st.CreateSubmission(ctx, other.VotingKey, other.Code, account(ola), voting.Submission{
		Voter:  "Ola",
		Ranked: []voting.RankedSong{{Song: voting.Song{ID: "ccccccccccc"}, Points: 12}},
	})
	if err != nil {
		t.Fatalf("create ola's second submission: %v", err)
	}
	// (c) The same voting also holds an anonymous vote and another account's
	// vote, neither of which any removal may touch.
	anon, err := st.CreateSubmission(ctx, v.VotingKey, v.Code, nil, voting.Submission{
		Voter:  "Bob",
		Ranked: []voting.RankedSong{{Song: voting.Song{ID: "aaaaaaaaaaa"}, Points: 12}},
	})
	if err != nil {
		t.Fatalf("create the anonymous submission: %v", err)
	}
	ewaSub, err := st.CreateSubmission(ctx, v.VotingKey, v.Code, account(ewa), voting.Submission{
		Voter:  "Ewa",
		Ranked: []voting.RankedSong{{Song: voting.Song{ID: "aaaaaaaaaaa"}, Points: 10}},
	})
	if err != nil {
		t.Fatalf("create ewa's submission: %v", err)
	}

	for _, u := range []string{ala, ola, ewa} {
		if !userRowExists(t, st, u) {
			t.Fatalf("account %q was not created", u)
		}
	}
	if got := submissionUserID(t, st, alaSub.ID); got != ala {
		t.Fatalf("ala's submission is linked to %q, want %q", got, ala)
	}

	// (a) Removing ala's last vote: the submission, its song_votes and the
	// now voteless account all go.
	deleted, err := st.DeleteSubmission(ctx, v.Code, alaSub.ID)
	if err != nil {
		t.Fatalf("delete ala's vote: %v", err)
	}
	if !deleted {
		t.Fatalf("delete reported false for an existing submission of this voting")
	}
	if submissionRowExists(t, st, alaSub.ID) {
		t.Errorf("submissions row %d survived", alaSub.ID)
	}
	if got := voteRows(t, st, alaSub.ID); got != 0 {
		t.Errorf("song_votes of the deleted submission = %d, want 0", got)
	}
	if userRowExists(t, st, ala) {
		t.Errorf("account %q survived the removal of its last vote anywhere", ala)
	}

	// (c) The same call on the anonymous vote of the same voting: no account
	// is touched.
	deleted, err = st.DeleteSubmission(ctx, v.Code, anon.ID)
	if err != nil {
		t.Fatalf("delete the anonymous vote: %v", err)
	}
	if !deleted {
		t.Fatalf("delete reported false for the anonymous submission")
	}
	if submissionRowExists(t, st, anon.ID) {
		t.Errorf("the anonymous submissions row survived")
	}
	for _, u := range []string{ola, ewa} {
		if !userRowExists(t, st, u) {
			t.Errorf("account %q changed through an anonymous removal", u)
		}
	}

	// (b) Ola's vote here goes; her vote in the other voting stays linked, so
	// her account stays too.
	deleted, err = st.DeleteSubmission(ctx, v.Code, olaHere.ID)
	if err != nil {
		t.Fatalf("delete ola's first vote: %v", err)
	}
	if !deleted {
		t.Fatalf("delete reported false for ola's submission")
	}
	if !userRowExists(t, st, ola) {
		t.Errorf("account %q was deleted although it still votes in another voting", ola)
	}
	if !submissionRowExists(t, st, olaThere.ID) {
		t.Errorf("ola's submission in the other voting was deleted")
	}
	if got := submissionUserID(t, st, olaThere.ID); got != ola {
		t.Errorf("ola's remaining submission is linked to %q, want %q", got, ola)
	}

	// (d) The same id again: a plain false, with no side effects at all.
	deleted, err = st.DeleteSubmission(ctx, v.Code, alaSub.ID)
	if err != nil {
		t.Fatalf("repeat delete: %v", err)
	}
	if deleted {
		t.Errorf("repeat delete reported true")
	}
	for _, u := range []string{ola, ewa} {
		if !userRowExists(t, st, u) {
			t.Errorf("account %q changed through a failed delete", u)
		}
	}
	if !submissionRowExists(t, st, olaThere.ID) {
		t.Errorf("ola's voting-other submission vanished through a failed delete")
	}
	if !submissionRowExists(t, st, ewaSub.ID) || voteRows(t, st, ewaSub.ID) != 1 {
		t.Errorf("ewa's submission changed through a failed delete")
	}
	if got := voteRows(t, st, olaThere.ID); got != 1 {
		t.Errorf("ola's remaining song_votes = %d, want 1", got)
	}

	// The deleted account is gone for good, not just unlinked.
	if _, err := st.GetUserAuth(ctx, ala); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetUserAuth(%q) = %v, want ErrNotFound", ala, err)
	}
}
