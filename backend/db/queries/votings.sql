-- name: CreateVoting :one
INSERT INTO votings (code, title, video_ids, voting_key, deadline, pin_hash, starts_at, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING code, title, video_ids, voting_key, deadline, pin_hash, created_at, starts_at, created_by;

-- name: GetVotingByCode :one
SELECT code, title, video_ids, voting_key, deadline, pin_hash, created_at, starts_at, created_by
FROM votings
WHERE code = $1;

-- name: GetVotingByKey :one
SELECT code, title, video_ids, voting_key, deadline, pin_hash, created_at, starts_at, created_by
FROM votings
WHERE voting_key = $1
ORDER BY created_at, code
LIMIT 1;

-- name: GetVotingCodeForKeyPair :one
SELECT code FROM votings WHERE code = $1 AND voting_key = $2;

-- name: ListAllVotings :many
SELECT code, title, video_ids, voting_key, deadline, pin_hash, created_at, starts_at, created_by
FROM votings
ORDER BY created_at, code;

-- name: ListOpenVotings :many
-- The public home-page list: votings still accepting votes (no deadline, or a
-- deadline in the future) that have already started, newest first. A voting
-- scheduled for later stays out of it entirely, so nobody stumbles on a
-- voting they cannot vote in yet. Codes break same-instant ties.
SELECT code, title, deadline, created_at
FROM votings
WHERE (deadline IS NULL OR deadline > now())
	AND starts_at <= now()
ORDER BY created_at DESC, code DESC;

-- name: ListRecentVotings :many
-- The public home-page list of votings that already closed: their deadline
-- has passed. Most recently closed first (the deadline is the moment that
-- matters for a finished voting), codes breaking ties. The start-date guard
-- repeats the open list's rule: until a voting opens it is invisible in every
-- public list, even one whose deadline was set (and already passed) ahead of
-- its own start.
SELECT code, title, deadline, created_at
FROM votings
WHERE deadline IS NOT NULL AND deadline <= now()
	AND starts_at <= now()
ORDER BY deadline DESC, code DESC;

-- name: ListUserCreatedVotings :many
-- The personal dashboard's "Utworzone głosowania" list: every voting the
-- account created, whatever its status (not started, running or closed), the
-- newest first. Codes break same-instant ties.
SELECT code, title, starts_at, deadline, created_at
FROM votings
WHERE created_by = $1
ORDER BY created_at DESC, code DESC;

-- name: DeleteVoting :exec
DELETE FROM votings WHERE code = $1;

-- name: SetVotingDeadline :exec
-- The panel's deadline editor. It touches the deadline column only, so no
-- other field of the voting can change through it; NULL clears the deadline
-- (the voting then never closes).
UPDATE votings SET deadline = $1 WHERE code = $2;

-- name: SetVotingStart :exec
-- The panel's start-date editor. Like SetVotingDeadline it updates the one
-- column, and starts_at is NOT NULL: "clear" means "start now", which the
-- caller passes as the current time instead of NULL.
UPDATE votings SET starts_at = $1 WHERE code = $2;
