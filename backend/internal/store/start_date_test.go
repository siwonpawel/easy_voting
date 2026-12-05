package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"easy-voting/backend/internal/voting"
)

// startDateVoting creates one managed voting with a full option set, using
// video ids that cannot collide with the other tests' catalogs (the canonical
// voting key is unique, so each test needs its own).
func startDateVoting(t *testing.T, st *PostgresStore, title string, videoID string,
	deadline, startsAt *time.Time, createdBy string) Voting {
	t.Helper()
	v, err := st.CreateVotingWithSongs(context.Background(), title,
		[]NewSong{{VideoID: videoID}}, "", deadline, startsAt, createdBy)
	if err != nil {
		t.Fatalf("create voting %q: %v", title, err)
	}
	t.Cleanup(func() { cleanupVoting(t, st, v.Code) })
	return v
}

// TestCreateVotingWithStartAndCreator pins the two new columns end to end:
// the start date and the creator username are written as given (and "now" when
// no start date is given), read back by GetVoting, and listed for their
// creator only by ListUserCreatedVotings.
func TestCreateVotingWithStartAndCreator(t *testing.T) {
	ctx := context.Background()
	st := testPostgres(t)

	suffix := time.Now().Format("150405.000000")
	ola := "test.start.ola." + suffix
	ewa := "test.start.ewa." + suffix
	t.Cleanup(func() { cleanupUsers(t, st, ola, ewa) })
	if err := st.EnsureUser(ctx, Account{Username: ola, Pin: "1234"}); err != nil {
		t.Fatalf("ensure creator: %v", err)
	}

	startsAt := time.Now().Add(6 * time.Hour).Truncate(time.Second)
	deadline := startsAt.Add(72 * time.Hour)
	scheduled := startDateVoting(t, st, "Zaplanowane", "startdate01",
		&deadline, &startsAt, ola)

	got, err := st.GetVoting(ctx, scheduled.Code)
	if err != nil {
		t.Fatalf("get voting: %v", err)
	}
	if diff := got.StartsAt.Sub(startsAt); diff > time.Second || diff < -time.Second {
		t.Errorf("StartsAt = %v, want %v", got.StartsAt, startsAt)
	}
	if got.CreatedBy != ola {
		t.Errorf("CreatedBy = %q, want %q", got.CreatedBy, ola)
	}
	if got.Started(time.Now()) {
		t.Error("a voting starting in 6 hours reports itself as started")
	}

	// No start date in the request means "starts now", and no creator means
	// an ownerless voting.
	nowVoting := startDateVoting(t, st, "Od razu", "startdate02", nil, nil, "")
	if now, _ := st.GetVoting(ctx, nowVoting.Code); !now.Started(time.Now()) {
		t.Errorf("voting without a start date does not start immediately: %v", now.StartsAt)
	}
	if now, _ := st.GetVoting(ctx, nowVoting.Code); now.CreatedBy != "" {
		t.Errorf("CreatedBy = %q, want empty", now.CreatedBy)
	}

	// The creator's list: both dates, and nothing of another account's.
	created, err := st.ListUserCreatedVotings(ctx, ola)
	if err != nil {
		t.Fatalf("list created votings: %v", err)
	}
	if len(created) != 1 || created[0].Code != scheduled.Code {
		t.Fatalf("created votings of %s = %+v, want only %s", ola, created, scheduled.Code)
	}
	if created[0].Title != "Zaplanowane" || created[0].Deadline == nil ||
		!created[0].Deadline.Equal(deadline) || !created[0].StartsAt.Equal(startsAt) {
		t.Errorf("created voting row = %+v", created[0])
	}
	if other, err := st.ListUserCreatedVotings(ctx, ewa); err != nil || len(other) != 0 {
		t.Errorf("created votings of a stranger = %+v (err %v), want none", other, err)
	}

	// SetVotingStart moves the start date and nothing else.
	if err := st.SetVotingStart(ctx, scheduled.Code, time.Now().Add(-time.Minute)); err != nil {
		t.Fatalf("set start: %v", err)
	}
	moved, _ := st.GetVoting(ctx, scheduled.Code)
	if !moved.Started(time.Now()) {
		t.Error("SetVotingStart did not move the start date into the past")
	}
	if moved.Title != scheduled.Title || moved.Deadline == nil ||
		!moved.Deadline.Equal(deadline) || moved.CreatedBy != ola {
		t.Errorf("SetVotingStart touched more than the start date: %+v", moved)
	}
}

// TestOpenVotingsExcludesNotStarted pins the public list rule: a voting
// scheduled for later stays out of OpenVotings until its start date passes.
func TestOpenVotingsExcludesNotStarted(t *testing.T) {
	ctx := context.Background()
	st := testPostgres(t)

	future := time.Now().Add(3 * time.Hour)
	scheduled := startDateVoting(t, st, "Później", "startdate03", nil, &future, "")
	running := startDateVoting(t, st, "Teraz", "startdate04", nil, nil, "")

	codes := func() map[string]bool {
		t.Helper()
		list, err := st.OpenVotings(ctx)
		if err != nil {
			t.Fatalf("open votings: %v", err)
		}
		out := make(map[string]bool, len(list))
		for _, v := range list {
			out[v.Code] = true
		}
		return out
	}

	listed := codes()
	if listed[scheduled.Code] {
		t.Error("a voting that has not started yet is in the public open list")
	}
	if !listed[running.Code] {
		t.Error("a running voting is missing from the public open list")
	}

	// Once its start date passes it appears.
	if err := st.SetVotingStart(ctx, scheduled.Code, time.Now().Add(-time.Second)); err != nil {
		t.Fatalf("start the scheduled voting: %v", err)
	}
	if !codes()[scheduled.Code] {
		t.Error("the started voting is still missing from the public open list")
	}
}

// TestEnsureUser pins the wizard's creator handling at the store level: a new
// username gets its account with the PIN it sent, an existing one must repeat
// that PIN, and a mismatch writes nothing.
func TestEnsureUser(t *testing.T) {
	ctx := context.Background()
	st := testPostgres(t)

	username := "test.creator." + time.Now().Format("150405.000000")
	t.Cleanup(func() { cleanupUsers(t, st, username) })

	if err := st.EnsureUser(ctx, Account{Username: username, Pin: "4321"}); err != nil {
		t.Fatalf("ensure new user: %v", err)
	}
	auth, err := st.GetUserAuth(ctx, username)
	if err != nil {
		t.Fatalf("load created user: %v", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(auth.PinHash), []byte("4321")); err != nil {
		t.Errorf("stored hash does not verify the PIN: %v", err)
	}
	if err := st.EnsureUser(ctx, Account{Username: username, Pin: "4321"}); err != nil {
		t.Errorf("second ensure with the same PIN: %v", err)
	}
	if err := st.EnsureUser(ctx, Account{Username: username, Pin: "9999"}); !errors.Is(err, ErrInvalidPin) {
		t.Errorf("ensure with a wrong PIN: err = %v, want ErrInvalidPin", err)
	}
}

// TestCreatorAccountSurvivesVotelessCleanup pins the second half of the
// DeleteOrphanUser rule: an account that created a voting is not an orphan when
// its last vote is removed, because the voting still names it as its creator.
func TestCreatorAccountSurvivesVotelessCleanup(t *testing.T) {
	ctx := context.Background()
	st := testPostgres(t)

	username := "test.owner." + time.Now().Format("150405.000000")
	t.Cleanup(func() { cleanupUsers(t, st, username) })
	if err := st.EnsureUser(ctx, Account{Username: username, Pin: "1234"}); err != nil {
		t.Fatalf("ensure creator: %v", err)
	}

	owned := startDateVoting(t, st, "Głosowanie twórcy", "startdate05", nil, nil, username)

	// The creator votes in its own voting, then that vote is removed by the
	// panel: the account has no submission left anywhere.
	sub, err := st.CreateSubmission(ctx, owned.VotingKey, owned.Code,
		&Account{Username: username, Pin: "1234"}, voting.Submission{
			Voter:  "Ola",
			Ranked: []voting.RankedSong{{Song: voting.Song{ID: "startdate05"}, Points: 12}},
		})
	if err != nil {
		t.Fatalf("create submission: %v", err)
	}
	removed, err := st.DeleteSubmission(ctx, owned.Code, sub.ID)
	if err != nil || !removed {
		t.Fatalf("delete submission: removed = %v (err %v)", removed, err)
	}
	if !userRowExists(t, st, username) {
		t.Fatal("the creator account was deleted with its last vote")
	}

	// A voting without a creator does not protect anybody: dropping the
	// column's reference lets the same cleanup remove the account.
	if _, err := st.pool.Exec(ctx, "UPDATE votings SET created_by = NULL WHERE code = $1", owned.Code); err != nil {
		t.Fatalf("clear the creator: %v", err)
	}
	other, err := st.CreateSubmission(ctx, owned.VotingKey, owned.Code,
		&Account{Username: username, Pin: "1234"}, voting.Submission{
			Voter:  "Ola",
			Ranked: []voting.RankedSong{{Song: voting.Song{ID: "startdate05"}, Points: 10}},
		})
	if err != nil {
		t.Fatalf("second submission: %v", err)
	}
	if _, err := st.DeleteSubmission(ctx, owned.Code, other.ID); err != nil {
		t.Fatalf("delete second submission: %v", err)
	}
	if userRowExists(t, st, username) {
		t.Error("an account that created nothing survived the voteless cleanup")
	}
}
