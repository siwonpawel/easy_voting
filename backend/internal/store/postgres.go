package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // database/sql driver "pgx"

	"eurovision-voting/backend/internal/eurovision"
)

// schema is applied on startup so a fresh database is ready to use.
const schema = `
CREATE TABLE IF NOT EXISTS submissions (
	id BIGSERIAL PRIMARY KEY,
	voting_key TEXT NOT NULL,
	voter TEXT NOT NULL DEFAULT '',
	payload JSONB NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS submissions_voting_key_created_at_idx
	ON submissions (voting_key, created_at);
CREATE TABLE IF NOT EXISTS votings (
	code TEXT PRIMARY KEY,
	title TEXT NOT NULL,
	video_ids TEXT NOT NULL,
	deadline TIMESTAMPTZ NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
`

// PostgresStore is a Store backed by PostgreSQL via the pgx stdlib driver.
type PostgresStore struct {
	db *sql.DB
}

// NewPostgresStore opens the database, waits for it to accept connections
// (home servers may start the app before the DB is up) and applies the
// schema. It retries ping+schema up to attempts times with the given pause
// between attempts.
func NewPostgresStore(ctx context.Context, dsn string, attempts int, pause time.Duration) (*PostgresStore, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)

	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for i := 1; i <= attempts; i++ {
		if lastErr = db.PingContext(ctx); lastErr == nil {
			if _, err := db.ExecContext(ctx, schema); err == nil {
				return &PostgresStore{db: db}, nil
			} else {
				lastErr = fmt.Errorf("apply schema: %w", err)
			}
		}
		if i == attempts {
			break
		}
		log.Printf("database not ready (%v), retrying in %s (attempt %d/%d)", lastErr, pause, i, attempts)
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	db.Close()
	return nil, fmt.Errorf("database unreachable: %w", lastErr)
}

// Close releases the database connection pool.
func (s *PostgresStore) Close() error { return s.db.Close() }

// CreateSubmission implements Store.
func (s *PostgresStore) CreateSubmission(ctx context.Context, votingKey string, payload eurovision.SubmissionPayload) (int64, time.Time, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("encode payload: %w", err)
	}
	var (
		id        int64
		createdAt time.Time
	)
	err = s.db.QueryRowContext(ctx,
		`INSERT INTO submissions (voting_key, voter, payload)
		 VALUES ($1, $2, $3::jsonb)
		 RETURNING id, created_at`,
		votingKey, payload.Voter, raw,
	).Scan(&id, &createdAt)
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("insert submission: %w", err)
	}
	return id, createdAt, nil
}

// ListSubmissions implements Store.
func (s *PostgresStore) ListSubmissions(ctx context.Context, votingKey string) ([]Submission, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, created_at, payload
		 FROM submissions
		 WHERE voting_key = $1
		 ORDER BY created_at, id`,
		votingKey,
	)
	if err != nil {
		return nil, fmt.Errorf("query submissions: %w", err)
	}
	defer rows.Close()

	submissions := []Submission{}
	for rows.Next() {
		var (
			sub Submission
			raw []byte
		)
		if err := rows.Scan(&sub.ID, &sub.CreatedAt, &raw); err != nil {
			return nil, fmt.Errorf("scan submission: %w", err)
		}
		if err := json.Unmarshal(raw, &sub.Payload); err != nil {
			return nil, fmt.Errorf("decode payload of submission %d: %w", sub.ID, err)
		}
		sub.VotingKey = votingKey
		submissions = append(submissions, sub)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate submissions: %w", err)
	}
	return submissions, nil
}

// ListVotings implements Store.
func (s *PostgresStore) ListVotings(ctx context.Context) ([]VotingSummary, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT voting_key, COUNT(*)
		 FROM submissions
		 GROUP BY voting_key
		 ORDER BY MIN(created_at), voting_key`,
	)
	if err != nil {
		return nil, fmt.Errorf("query votings: %w", err)
	}
	defer rows.Close()

	votings := []VotingSummary{}
	for rows.Next() {
		var v VotingSummary
		if err := rows.Scan(&v.VotingKey, &v.Submissions); err != nil {
			return nil, fmt.Errorf("scan voting: %w", err)
		}
		votings = append(votings, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate votings: %w", err)
	}
	return votings, nil
}
