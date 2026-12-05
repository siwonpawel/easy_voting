package store

import (
	"context"
	"testing"
	"time"

	"easy-voting/backend/internal/voting"
)

// TestListUserSubmissionsCarriesTheVotingCode pins what the personal dashboard
// needs to link a voting: the query returns the managed voting's short code
// (and title) of a linked submission, and nothing for one that has no managed
// voting (its legacy key only).
func TestListUserSubmissionsCarriesTheVotingCode(t *testing.T) {
	ctx := context.Background()
	st := testPostgres(t)

	// The username carries the test's own mark, so a reused database cannot
	// collide with another run's rows.
	suffix := time.Now().Format("150405.000000")
	ola := "test.me." + suffix

	v, err := st.CreateVotingWithSongs(ctx, "Panel użytkownika", []NewSong{
		{VideoID: "aaaaaaaaaaa"}, {VideoID: "bbbbbbbbbbb"},
	}, "", nil, nil, "")
	if err != nil {
		t.Fatalf("create voting: %v", err)
	}
	t.Cleanup(func() {
		cleanupVoting(t, st, v.Code)
		cleanupUsers(t, st, ola)
	})

	// A linked vote and one in a voting that was never created (no code).
	if _, err := st.CreateSubmission(ctx, v.VotingKey, v.Code, account(ola), voting.Submission{
		Voter:  "Ola",
		Ranked: []voting.RankedSong{{Song: voting.Song{ID: "aaaaaaaaaaa"}, Points: 12}},
	}); err != nil {
		t.Fatalf("create linked submission: %v", err)
	}
	orphanKey := "ddddddddddd,eeeeeeeeeee"
	if _, err := st.CreateSubmission(ctx, orphanKey, "", account(ola), voting.Submission{
		Voter:  "Ola",
		Ranked: []voting.RankedSong{{Song: voting.Song{ID: "ddddddddddd"}, Points: 12}},
	}); err != nil {
		t.Fatalf("create orphan submission: %v", err)
	}

	subs, err := st.ListUserSubmissions(ctx, ola)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(subs) != 2 {
		t.Fatalf("returned %d submissions, want 2: %+v", len(subs), subs)
	}
	// Newest first: the orphan vote came second.
	orphan, linked := subs[0], subs[1]
	if orphan.VotingKey != orphanKey || orphan.VotingCode != "" || orphan.VotingTitle != "" {
		t.Errorf("orphan = %+v, want the key only (no code, no title)", orphan)
	}
	if linked.VotingCode != v.Code || linked.VotingTitle != "Panel użytkownika" {
		t.Errorf("linked = code %q title %q, want %q / %q",
			linked.VotingCode, linked.VotingTitle, v.Code, "Panel użytkownika")
	}
}
