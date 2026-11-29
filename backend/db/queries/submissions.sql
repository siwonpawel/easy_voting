-- name: CreateSubmission :one
INSERT INTO submissions (voting_key, voter, payload, voting_code, user_id)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, created_at;

-- name: InsertSongVotes :copyfrom
INSERT INTO song_votes (submission_id, video_id, position, points)
VALUES ($1, $2, $3, $4);

-- name: ListSubmissionsByKey :many
-- The LEFT JOIN documents the users relation; the "(user: …)" marker on
-- the stats panel shows the username.
SELECT s.id, s.created_at, COALESCE(s.user_id, '') AS user_id, s.payload
FROM submissions s
LEFT JOIN users u ON u.username = s.user_id
WHERE s.voting_key = $1
ORDER BY s.created_at, s.id;

-- name: CountSubmissionsByKey :one
SELECT COUNT(*) FROM submissions WHERE voting_key = $1;

-- name: ListVotingSummaries :many
SELECT voting_key, COUNT(*) AS submissions
FROM submissions
GROUP BY voting_key
ORDER BY MIN(created_at), voting_key;

-- name: CountVoterSubmissions :one
SELECT COUNT(*) FROM submissions WHERE voting_key = $1 AND voter = $2;

-- name: ListVoterSubmissions :many
SELECT s.id, s.created_at, COALESCE(s.user_id, '') AS user_id, s.payload
FROM submissions s
WHERE s.voting_key = $1 AND s.voter = $2
ORDER BY s.created_at DESC, s.id DESC
LIMIT $3;

-- name: ListUserSubmissions :many
SELECT s.id, s.created_at, s.voting_key, COALESCE(v.title, '') AS voting_title, s.payload
FROM submissions s
LEFT JOIN votings v ON v.code = s.voting_code
WHERE s.user_id = $1
ORDER BY s.created_at DESC, s.id DESC;
