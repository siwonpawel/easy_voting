package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// maxCodeAttempts bounds short-code generation retries on collision.
const maxCodeAttempts = 8

// CreateVoting implements Store. The short code is generated here and retried
// on a primary-key collision (8 random base62 chars make collisions
// astronomically unlikely, but the loop keeps the invariant).
func (s *PostgresStore) CreateVoting(ctx context.Context, title, videoIDs string, deadline *time.Time) (Voting, error) {
	var lastErr error
	for attempt := 0; attempt < maxCodeAttempts; attempt++ {
		code, err := GenerateVotingCode()
		if err != nil {
			return Voting{}, fmt.Errorf("generate voting code: %w", err)
		}
		var v Voting
		err = s.db.QueryRowContext(ctx,
			`INSERT INTO votings (code, title, video_ids, deadline)
			 VALUES ($1, $2, $3, $4)
			 RETURNING code, title, video_ids, deadline, created_at`,
			code, title, videoIDs, deadline,
		).Scan(&v.Code, &v.Title, &v.VideoIDs, &v.Deadline, &v.CreatedAt)
		if err == nil {
			return v, nil
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
			lastErr = err
			continue
		}
		return Voting{}, fmt.Errorf("insert voting: %w", err)
	}
	return Voting{}, fmt.Errorf("could not generate a unique voting code: %w", lastErr)
}

// GetVoting implements Store.
func (s *PostgresStore) GetVoting(ctx context.Context, code string) (Voting, error) {
	var v Voting
	err := s.db.QueryRowContext(ctx,
		`SELECT code, title, video_ids, deadline, created_at
		 FROM votings
		 WHERE code = $1`,
		code,
	).Scan(&v.Code, &v.Title, &v.VideoIDs, &v.Deadline, &v.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Voting{}, fmt.Errorf("voting %q: %w", code, ErrNotFound)
	}
	if err != nil {
		return Voting{}, fmt.Errorf("query voting: %w", err)
	}
	return v, nil
}

// ListAllVotings implements Store.
func (s *PostgresStore) ListAllVotings(ctx context.Context) ([]Voting, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT code, title, video_ids, deadline, created_at
		 FROM votings
		 ORDER BY created_at, code`,
	)
	if err != nil {
		return nil, fmt.Errorf("query votings: %w", err)
	}
	defer rows.Close()

	votings := []Voting{}
	for rows.Next() {
		var v Voting
		if err := rows.Scan(&v.Code, &v.Title, &v.VideoIDs, &v.Deadline, &v.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan voting: %w", err)
		}
		votings = append(votings, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate votings: %w", err)
	}
	return votings, nil
}

// DeleteVoting implements Store. It removes only the votings row; any
// submissions for its key stay in place.
func (s *PostgresStore) DeleteVoting(ctx context.Context, code string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM votings WHERE code = $1`, code); err != nil {
		return fmt.Errorf("delete voting: %w", err)
	}
	return nil
}
