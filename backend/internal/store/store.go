// Package store defines the persistence layer for voting submissions.
// Handlers depend only on the Store interface so they can be tested with
// an in-memory fake; the PostgreSQL implementation lives in postgres.go.
package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"eurovision-voting/backend/internal/eurovision"
)

// ErrNotFound is returned by GetVoting/GetUserAuth when no row matches.
var ErrNotFound = errors.New("not found")

// ErrInvalidPin is returned by CreateSubmission when a known username sent
// the wrong PIN; the submission is not stored.
var ErrInvalidPin = errors.New("invalid pin")

// Account identifies a logged-in voter on a submission. The store verifies
// the PIN (creating the user on first use) inside the submission
// transaction.
type Account struct {
	Username string
	Pin      string // plaintext; hashed by the store
}

// UserAuth is the data needed to authenticate a user (GET /me).
type UserAuth struct {
	Username    string
	PinHash     string
	DisplayName string
}

// UserSubmission is one of a user's submissions, with the managed voting's
// title when the submission is linked to one.
type UserSubmission struct {
	ID          int64
	CreatedAt   time.Time
	VotingKey   string
	VotingTitle string // "" when the submission has no managed voting
	Payload     eurovision.SubmissionPayload
}

// DistPoints is the points column order of SongStats.Distribution.
var DistPoints = [11]int{12, 10, 8, 7, 6, 5, 4, 3, 2, 1, 0}

// SongStats aggregates one song's performance in a managed voting.
// Null fields mean "no ranked votes for this song".
type SongStats struct {
	VideoID         string
	Country         string
	Year            sql.NullInt64
	Artist          string
	Title           string
	TotalPoints     int
	TimesRanked     int
	TimesUnranked   int
	VotesTotal      int
	AvgPointsAll    float64 // over all votes; unranked counts 0
	AvgPointsRanked float64
	MaxPoints       sql.NullInt64 // among ranked
	MinPoints       sql.NullInt64 // among ranked
	AvgPosition     sql.NullFloat64
	BestPosition    sql.NullInt64
	WorstPosition   sql.NullInt64
	FirstPlaces     int
	Distribution    [11]int // counts aligned with DistPoints
}

// Submission is one stored voting submission.
type Submission struct {
	ID        int64
	VotingKey string
	UserID    string // username the submission is linked to ("" = anonymous)
	CreatedAt time.Time
	Payload   eurovision.SubmissionPayload
}

// VotingSummary names a voting that has at least one submission.
type VotingSummary struct {
	VotingKey   string
	Submissions int
}

// Voting is a managed voting created through the wizard: a short link plus
// its ordered video list, the stats-panel PIN hash and an optional deadline.
type Voting struct {
	Code      string
	Title     string
	VideoIDs  string // ordered, comma-joined, unique
	VotingKey string // sorted, comma-joined (canonical)
	PinHash   string // bcrypt of the stats-panel PIN; "" = no panel
	Deadline  *time.Time
	CreatedAt time.Time
}

// VotingSong is one row of a voting's song catalog.
type VotingSong struct {
	VideoID  string
	Position int
	Country  string
	Year     *int // nil = unknown
	Artist   string
	Title    string
}

// NewSong is one song of a voting being created, with the normalized
// record parsed from its "Filmy" line (country/year/artist/title may all
// be empty).
type NewSong struct {
	VideoID string
	Country string
	Year    int // 0 = unknown
	Artist  string
	Title   string
}

// Store persists and reads voting submissions, oldest first.
type Store interface {
	// CreateSubmission stores one submission (its payload for audit, plus
	// the normalized song_votes rows) and returns the row id and creation
	// timestamp assigned by the database. code, when non-empty and matching
	// a managed voting with the same voting key, is recorded on the row.
	// acct, when non-nil, links the submission to a user account: the PIN
	// is verified (user created on first use) inside the transaction and
	// ErrInvalidPin is returned on mismatch.
	CreateSubmission(ctx context.Context, votingKey, code string, acct *Account, payload eurovision.SubmissionPayload) (int64, time.Time, error)
	// ListSubmissions returns all submissions for a voting key, oldest first.
	ListSubmissions(ctx context.Context, votingKey string) ([]Submission, error)
	// VoterSubmissions returns the newest submissions of one voter for a
	// voting key (at most limit), plus the total matching count.
	VoterSubmissions(ctx context.Context, votingKey, voter string, limit int) ([]Submission, int, error)
	// ListVotings returns all voting keys with at least one submission,
	// ordered by the time of the first submission, then by voting key.
	ListVotings(ctx context.Context) ([]VotingSummary, error)
	// CreateVoting stores a new managed voting with a freshly generated
	// short code and its song catalog, and returns it.
	CreateVoting(ctx context.Context, title, videoIDs string, deadline *time.Time) (Voting, error)
	// CreateVotingWithSongs stores a new managed voting with its song
	// catalog, including the normalized records (country/year/artist/
	// title) parsed from the "Filmy" lines, and the stats-panel PIN hash.
	CreateVotingWithSongs(ctx context.Context, title string, songs []NewSong, pinHash string, deadline *time.Time) (Voting, error)
	// GetVoting returns the voting with the given short code, or
	// ErrNotFound.
	GetVoting(ctx context.Context, code string) (Voting, error)
	// ListAllVotings returns every managed voting, oldest first.
	ListAllVotings(ctx context.Context) ([]Voting, error)
	// ListSongs returns a voting's song catalog (artist/title may be
	// empty until known; country/year from the structured line).
	ListSongs(ctx context.Context, code string) ([]VotingSong, error)
	// SongCatalogByKey returns the catalog rows of the managed voting with
	// the given canonical voting key (empty when there is none).
	SongCatalogByKey(ctx context.Context, votingKey string) ([]VotingSong, error)
	// DeleteVoting removes a managed voting (never its submissions).
	DeleteVoting(ctx context.Context, code string) error
	// VotingStats returns per-song statistics for a managed voting, ordered
	// by total points desc, then video id asc. Songs of the catalog that
	// never received a vote appear with zeros.
	VotingStats(ctx context.Context, code string) ([]SongStats, error)
	// GetUserAuth returns the auth data of a user, or ErrNotFound.
	GetUserAuth(ctx context.Context, username string) (UserAuth, error)
	// ListUserSubmissions returns all submissions linked to a user,
	// newest first, with the managed voting's title when linked.
	ListUserSubmissions(ctx context.Context, username string) ([]UserSubmission, error)
}
