-- Start dates and creators of managed votings.
--
-- A voting can be prepared ahead of time: starts_at is the moment it opens for
-- votes, and everything before it is invisible to the public (the short link,
-- the totals, the vote list and the send endpoint all pretend the voting does
-- not exist yet — only its creator and its stats panel can reach it).
--
-- created_by names the account that created the voting through the wizard
-- (NULL for the older, ownerless ones). The reference keeps such an account
-- alive when its last vote is removed (see DeleteOrphanUser) and drives the
-- \"Utworzone głosowania\" section of the personal dashboard.

ALTER TABLE votings ADD COLUMN starts_at TIMESTAMPTZ;
ALTER TABLE votings ADD COLUMN created_by TEXT REFERENCES users (username) ON DELETE SET NULL;

-- Backfill: an existing voting is already running, so it starts when its
-- 24-hour deadline window opened (a day before it closes) — or now, when it
-- has no deadline at all. Existing rows stay visible exactly as they were.
UPDATE votings SET starts_at = COALESCE(deadline - interval '1 day', now());
ALTER TABLE votings ALTER COLUMN starts_at SET NOT NULL;
