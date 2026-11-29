// Package store defines the persistence layer for voting submissions.
// Handlers depend only on the Store interface so they can be tested with
// an in-memory fake; the PostgreSQL implementation lives in postgres.go.
package store

import (
	"context"
	"time"

	"eurovision-voting/backend/internal/eurovision"
)

// Submission is one stored voting submission.
type Submission struct {
	ID        int64
	VotingKey string
	CreatedAt time.Time
	Payload   eurovision.SubmissionPayload
}

// Store persists and reads voting submissions, oldest first.
type Store interface {
	// CreateSubmission stores one submission and returns the row id and
	// creation timestamp assigned by the database.
	CreateSubmission(ctx context.Context, votingKey string, payload eurovision.SubmissionPayload) (int64, time.Time, error)
	// ListSubmissions returns all submissions for a voting key, oldest first.
	ListSubmissions(ctx context.Context, votingKey string) ([]Submission, error)
}
