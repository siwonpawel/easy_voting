package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // database/sql driver "pgx"
	"golang.org/x/crypto/bcrypt"

	"eurovision-voting/backend/internal/eurovision"
)

// PostgresStore is a Store backed by PostgreSQL via the pgx stdlib driver.
type PostgresStore struct {
	db *sql.DB
}

// NewPostgresStore opens the database, waits for it to accept connections
// (home servers may start the app before the DB is up) and applies the
// idempotent migration. It retries ping+migration up to attempts times with
// the given pause between attempts.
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
			if _, err := db.ExecContext(ctx, migration); err == nil {
				return &PostgresStore{db: db}, nil
			} else {
				lastErr = fmt.Errorf("apply migration: %w", err)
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

// CreateSubmission implements Store. It stores the payload (audit) and the
// normalized song_votes rows in one transaction, attaching voting_code when
// the given code names a managed voting with the same voting key, and
// filling empty voting_songs names from the payload. When acct is non-nil
// the user's PIN is verified (user created on first use) in the same
// transaction and the submission is linked via user_id; a wrong PIN
// aborts with ErrInvalidPin and stores nothing.
func (s *PostgresStore) CreateSubmission(ctx context.Context, votingKey, code string, acct *Account, payload eurovision.SubmissionPayload) (int64, time.Time, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("encode payload: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback()

	// Attach the managed voting only when the code matches and the voting's
	// canonical key equals the submitted key.
	var votingCode any // nil unless a matching voting exists
	if code != "" {
		var c string
		err := tx.QueryRowContext(ctx,
			`SELECT code FROM votings WHERE code = $1 AND voting_key = $2`,
			code, votingKey,
		).Scan(&c)
		switch {
		case err == nil:
			votingCode = c
		case errors.Is(err, sql.ErrNoRows):
			// code unknown or key mismatch: keep the submission codeless
		default:
			return 0, time.Time{}, fmt.Errorf("lookup voting: %w", err)
		}
	}

	// User account: verify the PIN or create the user on first use.
	var userID any // nil unless linked to an account
	if acct != nil {
		var pinHash, displayName string
		err := tx.QueryRowContext(ctx,
			`SELECT pin_hash, display_name FROM users WHERE username = $1`,
			acct.Username,
		).Scan(&pinHash, &displayName)
		switch {
		case err == nil:
			if bcrypt.CompareHashAndPassword([]byte(pinHash), []byte(acct.Pin)) != nil {
				return 0, time.Time{}, ErrInvalidPin
			}
			// Fill an empty display name from this submission's voter.
			if displayName == "" && payload.Voter != "" {
				if _, err := tx.ExecContext(ctx,
					`UPDATE users SET display_name = $2 WHERE username = $1 AND display_name = ''`,
					acct.Username, payload.Voter); err != nil {
					return 0, time.Time{}, fmt.Errorf("update display name: %w", err)
				}
			}
		case errors.Is(err, sql.ErrNoRows):
			hash, herr := bcrypt.GenerateFromPassword([]byte(acct.Pin), 10)
			if herr != nil {
				return 0, time.Time{}, fmt.Errorf("hash pin: %w", herr)
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO users (username, pin_hash, display_name)
				 VALUES ($1, $2, $3) ON CONFLICT (username) DO NOTHING`,
				acct.Username, string(hash), payload.Voter); err != nil {
				return 0, time.Time{}, fmt.Errorf("insert user: %w", err)
			}
			// A concurrent request may have created the user first; then
			// ON CONFLICT DO NOTHING left zero rows and we must verify
			// against the existing hash.
			var existingHash string
			if err := tx.QueryRowContext(ctx,
				`SELECT pin_hash FROM users WHERE username = $1`, acct.Username,
			).Scan(&existingHash); err != nil {
				return 0, time.Time{}, fmt.Errorf("load user: %w", err)
			}
			if bcrypt.CompareHashAndPassword([]byte(existingHash), []byte(acct.Pin)) != nil {
				return 0, time.Time{}, ErrInvalidPin
			}
		default:
			return 0, time.Time{}, fmt.Errorf("lookup user: %w", err)
		}
		userID = acct.Username
	}

	var (
		id        int64
		createdAt time.Time
	)
	err = tx.QueryRowContext(ctx,
		`INSERT INTO submissions (voting_key, voter, payload, voting_code, user_id)
		 VALUES ($1, $2, $3::jsonb, $4, $5)
		 RETURNING id, created_at`,
		votingKey, payload.Voter, raw, votingCode, userID,
	).Scan(&id, &createdAt)
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("insert submission: %w", err)
	}

	// song_votes: ranked entries carry their position and points; unranked
	// entries record presence with 0 points.
	if len(payload.Ranked)+len(payload.Unranked) > 0 {
		var b strings.Builder
		var args []any
		add := func(videoID string, position any, points int) {
			if len(args) > 0 {
				b.WriteString(",")
			}
			b.WriteString(fmt.Sprintf("($%d,$%d,$%d,$%d)", len(args)+1, len(args)+2, len(args)+3, len(args)+4))
			args = append(args, id, videoID, position, points)
		}
		for i, rs := range payload.Ranked {
			add(rs.ID, i+1, rs.Points)
		}
		for _, us := range payload.Unranked {
			add(us.ID, nil, 0)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO song_votes (submission_id, video_id, position, points)
			 VALUES `+b.String(), args...); err != nil {
			return 0, time.Time{}, fmt.Errorf("insert song votes: %w", err)
		}
	}

	// Fill empty catalog names (and register songs missing from the
	// catalog, defensively) without overwriting anything non-empty.
	if votingCode != nil {
		songs := make([]eurovision.Song, 0, len(payload.Ranked)+len(payload.Unranked))
		for _, rs := range payload.Ranked {
			songs = append(songs, rs.Song)
		}
		songs = append(songs, payload.Unranked...)
		for _, song := range songs {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO voting_songs (voting_code, video_id, position, artist, title)
				 VALUES ($1, $2, $3, $4, $5)
				 ON CONFLICT (voting_code, video_id) DO UPDATE SET
				   artist = CASE WHEN voting_songs.artist = '' THEN EXCLUDED.artist ELSE voting_songs.artist END,
				   title  = CASE WHEN voting_songs.title  = '' THEN EXCLUDED.title  ELSE voting_songs.title  END`,
				votingCode, song.ID, 0, song.Artist, song.Title,
			); err != nil {
				return 0, time.Time{}, fmt.Errorf("upsert song names: %w", err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, time.Time{}, fmt.Errorf("commit: %w", err)
	}
	return id, createdAt, nil
}

// ListSubmissions implements Store.
func (s *PostgresStore) ListSubmissions(ctx context.Context, votingKey string) ([]Submission, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, created_at, COALESCE(user_id, ''), payload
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
		if err := rows.Scan(&sub.ID, &sub.CreatedAt, &sub.UserID, &raw); err != nil {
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
