package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"eurovision-voting/backend/internal/eurovision"
)

// maxCodeAttempts bounds short-code generation retries on collision.
const maxCodeAttempts = 8

// CreateVoting implements Store (convenience for catalogs without metadata).
func (s *PostgresStore) CreateVoting(ctx context.Context, title, videoIDs string, deadline *time.Time) (Voting, error) {
	ids := strings.Split(videoIDs, ",")
	songs := make([]NewSong, 0, len(ids))
	for _, id := range ids {
		songs = append(songs, NewSong{VideoID: id})
	}
	return s.CreateVotingWithSongs(ctx, title, songs, "", deadline)
}

// CreateVotingWithSongs implements Store. The short code is generated here
// and retried on a primary-key collision (8 random base62 chars make
// collisions astronomically unlikely, but the loop keeps the invariant).
// The voting's canonical voting_key and its song catalog, including the
// normalized records, are written in the same transaction.
func (s *PostgresStore) CreateVotingWithSongs(ctx context.Context, title string, songs []NewSong, pinHash string, deadline *time.Time) (Voting, error) {
	ids := make([]string, 0, len(songs))
	for _, song := range songs {
		ids = append(ids, song.VideoID)
	}
	videoIDs := strings.Join(ids, ",")
	votingKey := eurovision.VotingKeyFromIDs(ids)

	var lastErr error
	for attempt := 0; attempt < maxCodeAttempts; attempt++ {
		code, err := GenerateVotingCode()
		if err != nil {
			return Voting{}, fmt.Errorf("generate voting code: %w", err)
		}

		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return Voting{}, fmt.Errorf("begin: %w", err)
		}
		defer tx.Rollback()

		var v Voting
		err = tx.QueryRowContext(ctx,
			`INSERT INTO votings (code, title, video_ids, voting_key, pin_hash, deadline)
			 VALUES ($1, $2, $3, $4, $5, $6)
			 RETURNING code, title, video_ids, voting_key, pin_hash, deadline, created_at`,
			code, title, videoIDs, votingKey, pinHash, deadline,
		).Scan(&v.Code, &v.Title, &v.VideoIDs, &v.VotingKey, &v.PinHash, &v.Deadline, &v.CreatedAt)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
				lastErr = err
				tx.Rollback()
				continue
			}
			return Voting{}, fmt.Errorf("insert voting: %w", err)
		}

		// Song catalog: position is the creation order, 1..N, with the
		// normalized records from the parsed lines.
		var b strings.Builder
		args := make([]any, 0, len(songs)*7)
		for i, song := range songs {
			if i > 0 {
				b.WriteString(",")
			}
			base := len(args)
			b.WriteString("(")
			for col := 0; col < 7; col++ {
				fmt.Fprintf(&b, "$%d", base+col+1)
				if col < 6 {
					b.WriteString(",")
				}
			}
			b.WriteString(")")
			var year any
			if song.Year != 0 {
				year = song.Year
			}
			args = append(args, code, song.VideoID, i+1, song.Country, year, song.Artist, song.Title)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO voting_songs (voting_code, video_id, position, country, year, artist, title)
			 VALUES `+b.String(), args...); err != nil {
			return Voting{}, fmt.Errorf("insert song catalog: %w", err)
		}

		if err := tx.Commit(); err != nil {
			return Voting{}, fmt.Errorf("commit: %w", err)
		}
		return v, nil
	}
	return Voting{}, fmt.Errorf("could not generate a unique voting code: %w", lastErr)
}

// GetVoting implements Store.
func (s *PostgresStore) GetVoting(ctx context.Context, code string) (Voting, error) {
	var v Voting
	err := s.db.QueryRowContext(ctx,
		`SELECT code, title, video_ids, voting_key, pin_hash, deadline, created_at
		 FROM votings
		 WHERE code = $1`,
		code,
	).Scan(&v.Code, &v.Title, &v.VideoIDs, &v.VotingKey, &v.PinHash, &v.Deadline, &v.CreatedAt)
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
		`SELECT code, title, video_ids, voting_key, pin_hash, deadline, created_at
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
		if err := rows.Scan(&v.Code, &v.Title, &v.VideoIDs, &v.VotingKey, &v.PinHash, &v.Deadline, &v.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan voting: %w", err)
		}
		votings = append(votings, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate votings: %w", err)
	}
	return votings, nil
}

// ListSongs implements Store.
func (s *PostgresStore) ListSongs(ctx context.Context, code string) ([]VotingSong, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT video_id, position, COALESCE(country, ''), year, artist, title
		 FROM voting_songs
		 WHERE voting_code = $1
		 ORDER BY position, video_id`,
		code,
	)
	if err != nil {
		return nil, fmt.Errorf("query song catalog: %w", err)
	}
	defer rows.Close()

	songs := []VotingSong{}
	for rows.Next() {
		var vs VotingSong
		if err := rows.Scan(&vs.VideoID, &vs.Position, &vs.Country, &vs.Year, &vs.Artist, &vs.Title); err != nil {
			return nil, fmt.Errorf("scan song: %w", err)
		}
		songs = append(songs, vs)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate songs: %w", err)
	}
	return songs, nil
}

// SongCatalogByKey implements Store.
func (s *PostgresStore) SongCatalogByKey(ctx context.Context, votingKey string) ([]VotingSong, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT vs.video_id, vs.position, COALESCE(vs.country, ''), vs.year, vs.artist, vs.title
		 FROM voting_songs vs
		 JOIN votings v ON v.code = vs.voting_code
		 WHERE v.voting_key = $1
		 ORDER BY vs.position, vs.video_id`,
		votingKey,
	)
	if err != nil {
		return nil, fmt.Errorf("query song catalog: %w", err)
	}
	defer rows.Close()

	songs := []VotingSong{}
	for rows.Next() {
		var vs VotingSong
		if err := rows.Scan(&vs.VideoID, &vs.Position, &vs.Country, &vs.Year, &vs.Artist, &vs.Title); err != nil {
			return nil, fmt.Errorf("scan song: %w", err)
		}
		songs = append(songs, vs)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate songs: %w", err)
	}
	return songs, nil
}

// DeleteVoting implements Store. It removes only the votings row (the song
// catalog cascades); any submissions stay in place with voting_code NULL.
func (s *PostgresStore) DeleteVoting(ctx context.Context, code string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM votings WHERE code = $1`, code); err != nil {
		return fmt.Errorf("delete voting: %w", err)
	}
	return nil
}

// VotingStats implements Store: the per-song aggregate is computed entirely
// in SQL over song_votes joined with submissions of the voting's key, LEFT
// JOINed onto the song catalog so never-voted songs appear with zeros.
func (s *PostgresStore) VotingStats(ctx context.Context, code string) ([]SongStats, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			vs.video_id,
			COALESCE(vs.country, ''),
			vs.year,
			COALESCE(vs.artist, ''),
			COALESCE(vs.title, ''),
			COALESCE(ag.total_points, 0),
			COALESCE(ag.times_ranked, 0),
			COALESCE(ag.times_unranked, 0),
			COALESCE(ag.votes_total, 0),
			COALESCE(ag.avg_all, 0),
			COALESCE(ag.avg_ranked, 0),
			ag.max_points,
			ag.min_points,
			ag.avg_position,
			ag.best_position,
			ag.worst_position,
			COALESCE(ag.first_places, 0),
			COALESCE(ag.p12, 0), COALESCE(ag.p10, 0), COALESCE(ag.p8, 0),
			COALESCE(ag.p7, 0), COALESCE(ag.p6, 0), COALESCE(ag.p5, 0),
			COALESCE(ag.p4, 0), COALESCE(ag.p3, 0), COALESCE(ag.p2, 0),
			COALESCE(ag.p1, 0), COALESCE(ag.p0, 0)
		FROM voting_songs vs
		LEFT JOIN (
			SELECT sv.video_id,
				SUM(sv.points) AS total_points,
				COUNT(*) FILTER (WHERE sv.position IS NOT NULL) AS times_ranked,
				COUNT(*) FILTER (WHERE sv.position IS NULL) AS times_unranked,
				COUNT(*) AS votes_total,
				AVG(sv.points)::float8 AS avg_all,
				AVG(sv.points) FILTER (WHERE sv.position IS NOT NULL)::float8 AS avg_ranked,
				MAX(sv.points) FILTER (WHERE sv.position IS NOT NULL) AS max_points,
				MIN(sv.points) FILTER (WHERE sv.position IS NOT NULL) AS min_points,
				AVG(sv.position)::float8 AS avg_position,
				MIN(sv.position) AS best_position,
				MAX(sv.position) AS worst_position,
				COUNT(*) FILTER (WHERE sv.position = 1) AS first_places,
				COUNT(*) FILTER (WHERE sv.points = 12) AS p12,
				COUNT(*) FILTER (WHERE sv.points = 10) AS p10,
				COUNT(*) FILTER (WHERE sv.points = 8)  AS p8,
				COUNT(*) FILTER (WHERE sv.points = 7)  AS p7,
				COUNT(*) FILTER (WHERE sv.points = 6)  AS p6,
				COUNT(*) FILTER (WHERE sv.points = 5)  AS p5,
				COUNT(*) FILTER (WHERE sv.points = 4)  AS p4,
				COUNT(*) FILTER (WHERE sv.points = 3)  AS p3,
				COUNT(*) FILTER (WHERE sv.points = 2)  AS p2,
				COUNT(*) FILTER (WHERE sv.points = 1)  AS p1,
				COUNT(*) FILTER (WHERE sv.points = 0)  AS p0
			FROM song_votes sv
			JOIN submissions s ON s.id = sv.submission_id
			WHERE s.voting_key = (SELECT voting_key FROM votings WHERE code = $1)
			GROUP BY sv.video_id
		) ag ON ag.video_id = vs.video_id
		WHERE vs.voting_code = $1
		ORDER BY COALESCE(ag.total_points, 0) DESC, vs.video_id ASC`,
		code,
	)
	if err != nil {
		return nil, fmt.Errorf("query voting stats: %w", err)
	}
	defer rows.Close()

	stats := []SongStats{}
	for rows.Next() {
		var st SongStats
		if err := rows.Scan(
			&st.VideoID, &st.Country, &st.Year, &st.Artist, &st.Title,
			&st.TotalPoints, &st.TimesRanked, &st.TimesUnranked, &st.VotesTotal,
			&st.AvgPointsAll, &st.AvgPointsRanked,
			&st.MaxPoints, &st.MinPoints, &st.AvgPosition, &st.BestPosition, &st.WorstPosition,
			&st.FirstPlaces,
			&st.Distribution[0], &st.Distribution[1], &st.Distribution[2],
			&st.Distribution[3], &st.Distribution[4], &st.Distribution[5],
			&st.Distribution[6], &st.Distribution[7], &st.Distribution[8],
			&st.Distribution[9], &st.Distribution[10],
		); err != nil {
			return nil, fmt.Errorf("scan stats: %w", err)
		}
		stats = append(stats, st)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate stats: %w", err)
	}
	return stats, nil
}
