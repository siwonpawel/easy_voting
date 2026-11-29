// Package store defines the persistence layer for voting submissions.
// Handlers depend only on the Store interface so they can be tested with
// an in-memory fake; the PostgreSQL implementation lives in postgres.go.
package store

import (
	"context"
	"errors"
	"time"

	"eurovision-voting/backend/internal/eurovision"
)

// ErrNotFound is returned by GetVoting when no voting has the given code.
var ErrNotFound = errors.New("not found")

// Submission is one stored voting submission.
type Submission struct {
	ID        int64
	VotingKey string
	CreatedAt time.Time
	Payload   eurovision.SubmissionPayload
}

// VotingSummary names a voting that has at least one submission.
type VotingSummary struct {
	VotingKey   string
	Submissions int
}

// Voting is a managed voting created from the dashboard: a short link plus
// its ordered video list and an optional deadline.
type Voting struct {
	Code      string
	Title     string
	VideoIDs  string // ordered, comma-joined, unique
	Deadline  *time.Time
	CreatedAt time.Time
}

// Store persists and reads voting submissions, oldest first.
type Store interface {
	// CreateSubmission stores one submission and returns the row id and
	// creation timestamp assigned by the database.
	CreateSubmission(ctx context.Context, votingKey string, payload eurovision.SubmissionPayload) (int64, time.Time, error)
	// ListSubmissions returns all submissions for a voting key, oldest first.
	ListSubmissions(ctx context.Context, votingKey string) ([]Submission, error)
	// ListVotings returns all voting keys with at least one submission,
	// ordered by the time of the first submission, then by voting key.
	ListVotings(ctx context.Context) ([]VotingSummary, error)
	// CreateVoting stores a new managed voting with a freshly generated
	// short code and returns it.
	CreateVoting(ctx context.Context, title, videoIDs string, deadline *time.Time) (Voting, error)
	// GetVoting returns the voting with the given short code, or
	// ErrNotFound.
	GetVoting(ctx context.Context, code string) (Voting, error)
	// ListAllVotings returns every managed voting, oldest first.
	ListAllVotings(ctx context.Context) ([]Voting, error)
	// DeleteVoting removes a managed voting (never its submissions).
	DeleteVoting(ctx context.Context, code string) error
}
