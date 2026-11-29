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

-- name: DeleteVoting :exec
DELETE FROM votings WHERE code = $1;
