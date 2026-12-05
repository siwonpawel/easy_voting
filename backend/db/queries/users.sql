-- name: CreateUserOnConflictDoNothing :exec
-- First use of a username creates the account; a concurrent winner is
-- reconciled afterwards by re-reading and verifying the hash.
INSERT INTO users (username, pin_hash, display_name)
VALUES ($1, $2, $3)
ON CONFLICT (username) DO NOTHING;

-- name: GetUserAuth :one
SELECT username, pin_hash, display_name
FROM users
WHERE username = $1;

-- name: SetDisplayNameIfEmpty :exec
UPDATE users SET display_name = $2
WHERE username = $1 AND display_name = '';

-- name: DeleteOrphanUser :execrows
-- An account exists only to own its votes: once its last submission anywhere
-- is gone, the row would be a login nobody can use, so the vote removal drops
-- it. The NOT EXISTS guards the rule (only this username, only when no
-- submission in any voting still points at it), and submissions.user_id is
-- ON DELETE SET NULL, so nothing else can be surprised by the row going away.
-- An account that created a voting is never orphaned either: the voting still
-- names it as its creator (votings.created_by), so the account has to outlive
-- its last vote.
DELETE FROM users u
WHERE u.username = $1
	AND NOT EXISTS (
		SELECT 1 FROM submissions s WHERE s.user_id = u.username
	)
	AND NOT EXISTS (
		SELECT 1 FROM votings v WHERE v.created_by = u.username
	);
