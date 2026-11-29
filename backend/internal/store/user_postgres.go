package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"eurovision-voting/backend/internal/eurovision"
)

// VoterSubmissions implements Store: the newest submissions of one voter for
// a voting key (at most limit), plus the total matching count. The voter
// match is exact (the handler trims the name).
func (s *PostgresStore) VoterSubmissions(ctx context.Context, votingKey, voter string, limit int) ([]Submission, int, error) {
	var total int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM submissions WHERE voting_key = $1 AND voter = $2`,
		votingKey, voter,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count voter submissions: %w", err)
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT id, created_at, COALESCE(user_id, ''), payload
		 FROM submissions
		 WHERE voting_key = $1 AND voter = $2
		 ORDER BY created_at DESC, id DESC
		 LIMIT $3`,
		votingKey, voter, limit,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("query voter submissions: %w", err)
	}
	defer rows.Close()

	submissions := []Submission{}
	for rows.Next() {
		var (
			sub Submission
			raw []byte
		)
		if err := rows.Scan(&sub.ID, &sub.CreatedAt, &sub.UserID, &raw); err != nil {
			return nil, 0, fmt.Errorf("scan submission: %w", err)
		}
		if err := scanPayload(raw, &sub.Payload); err != nil {
			return nil, 0, err
		}
		sub.VotingKey = votingKey
		submissions = append(submissions, sub)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate submissions: %w", err)
	}
	return submissions, total, nil
}

// GetUserAuth implements Store.
func (s *PostgresStore) GetUserAuth(ctx context.Context, username string) (UserAuth, error) {
	var u UserAuth
	err := s.db.QueryRowContext(ctx,
		`SELECT username, pin_hash, display_name
		 FROM users
		 WHERE username = $1`,
		username,
	).Scan(&u.Username, &u.PinHash, &u.DisplayName)
	if errors.Is(err, sql.ErrNoRows) {
		return UserAuth{}, fmt.Errorf("user %q: %w", username, ErrNotFound)
	}
	if err != nil {
		return UserAuth{}, fmt.Errorf("query user: %w", err)
	}
	return u, nil
}

// ListUserSubmissions implements Store: all submissions linked to a user,
// newest first, with the managed voting's title when linked.
func (s *PostgresStore) ListUserSubmissions(ctx context.Context, username string) ([]UserSubmission, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT s.id, s.created_at, s.voting_key, COALESCE(v.title, ''), s.payload
		 FROM submissions s
		 LEFT JOIN votings v ON v.code = s.voting_code
		 WHERE s.user_id = $1
		 ORDER BY s.created_at DESC, s.id DESC`,
		username,
	)
	if err != nil {
		return nil, fmt.Errorf("query user submissions: %w", err)
	}
	defer rows.Close()

	subs := []UserSubmission{}
	for rows.Next() {
		var (
			sub UserSubmission
			raw []byte
		)
		if err := rows.Scan(&sub.ID, &sub.CreatedAt, &sub.VotingKey, &sub.VotingTitle, &raw); err != nil {
			return nil, fmt.Errorf("scan user submission: %w", err)
		}
		if err := scanPayload(raw, &sub.Payload); err != nil {
			return nil, err
		}
		subs = append(subs, sub)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate user submissions: %w", err)
	}
	return subs, nil
}

// scanPayload decodes a stored JSONB payload.
func scanPayload(raw []byte, payload *eurovision.SubmissionPayload) error {
	if err := json.Unmarshal(raw, payload); err != nil {
		return fmt.Errorf("decode payload: %w", err)
	}
	return nil
}
