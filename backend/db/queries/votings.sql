-- name: CreateVoting :one
INSERT INTO votings (code, title, video_ids, voting_key, deadline, pin_hash)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING code, title, video_ids, voting_key, deadline, pin_hash, created_at;

-- name: GetVotingByCode :one
SELECT code, title, video_ids, voting_key, deadline, pin_hash, created_at
FROM votings
WHERE code = $1;

-- name: GetVotingByKey :one
SELECT code, title, video_ids, voting_key, deadline, pin_hash, created_at
FROM votings
WHERE voting_key = $1
ORDER BY created_at, code
LIMIT 1;

-- name: GetVotingCodeForKeyPair :one
SELECT code FROM votings WHERE code = $1 AND voting_key = $2;

-- name: ListAllVotings :many
SELECT code, title, video_ids, voting_key, deadline, pin_hash, created_at
FROM votings
ORDER BY created_at, code;

-- name: ListOpenVotings :many
-- The public home-page list: votings still accepting votes (no deadline, or a
-- deadline in the future), newest first. Codes break same-instant ties.
SELECT code, title, deadline, created_at
FROM votings
WHERE deadline IS NULL OR deadline > now()
ORDER BY created_at DESC, code DESC;

-- name: ListRecentVotings :many
-- The public home-page list of votings that already closed: their deadline
-- has passed. Most recently closed first (the deadline is the moment that
-- matters for a finished voting), codes breaking ties.
SELECT code, title, deadline, created_at
FROM votings
WHERE deadline IS NOT NULL AND deadline <= now()
ORDER BY deadline DESC, code DESC;

-- name: DeleteVoting :exec
DELETE FROM votings WHERE code = $1;

-- name: SetVotingDeadline :exec
-- The panel's deadline editor. It touches the deadline column only, so no
-- other field of the voting can change through it; NULL clears the deadline
-- (the voting then never closes).
UPDATE votings SET deadline = $1 WHERE code = $2;
