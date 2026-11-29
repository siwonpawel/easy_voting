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
