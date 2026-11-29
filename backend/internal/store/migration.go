package store

// migration is the idempotent database normalization applied on every
// startup (inside a single transaction — see NewPostgresStore). It is safe
// to run against an existing database: every statement either checks for
// existence first (CREATE TABLE IF NOT EXISTS / ADD COLUMN IF NOT EXISTS /
// CREATE INDEX IF NOT EXISTS) or only fills in missing values (UPDATE …
// WHERE IS NULL, INSERT … WHERE NOT EXISTS / ON CONFLICT DO NOTHING).
// Nothing is ever dropped, deleted or overwritten with non-null values.
const migration = `
BEGIN;

-- submissions (legacy shape kept for audit)
CREATE TABLE IF NOT EXISTS submissions (
	id BIGSERIAL PRIMARY KEY,
	voting_key TEXT NOT NULL,
	voter TEXT NOT NULL DEFAULT '',
	payload JSONB NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS submissions_voting_key_created_at_idx
	ON submissions (voting_key, created_at);

-- votings (managed): short link, catalog, canonical voting key and the
-- per-voting stats-panel PIN (bcrypt; '' = panel disabled for that voting)
CREATE TABLE IF NOT EXISTS votings (
	code TEXT PRIMARY KEY,
	title TEXT NOT NULL,
	video_ids TEXT NOT NULL,
	voting_key TEXT NOT NULL,
	pin_hash TEXT NOT NULL DEFAULT '',
	deadline TIMESTAMPTZ NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE votings ADD COLUMN IF NOT EXISTS voting_key TEXT;
UPDATE votings
SET voting_key = (SELECT string_agg(x, ',' ORDER BY x)
                  FROM unnest(string_to_array(video_ids, ',')) AS x)
WHERE voting_key IS NULL;
ALTER TABLE votings ALTER COLUMN voting_key SET NOT NULL;
ALTER TABLE votings ADD COLUMN IF NOT EXISTS pin_hash TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS votings_voting_key_key
	ON votings (voting_key);

-- submissions: optional link to the managed voting the vote belongs to
ALTER TABLE submissions
	ADD COLUMN IF NOT EXISTS voting_code TEXT REFERENCES votings(code) ON DELETE SET NULL;

-- users: personal accounts (username + bcrypt PIN hash); submissions link
-- to them via user_id (NULL = anonymous submission, stays that way)
CREATE TABLE IF NOT EXISTS users (
	username TEXT PRIMARY KEY,
	pin_hash TEXT NOT NULL,
	display_name TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE submissions
	ADD COLUMN IF NOT EXISTS user_id TEXT REFERENCES users(username) ON DELETE SET NULL;

-- voting_songs: the voting's song catalog (names filled opportunistically)
CREATE TABLE IF NOT EXISTS voting_songs (
	voting_code TEXT NOT NULL REFERENCES votings(code) ON DELETE CASCADE,
	video_id TEXT NOT NULL,
	position INT NOT NULL,
	artist TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (voting_code, video_id)
);
-- normalized song records (structured "Filmy" lines); existing rows keep
-- ''/NULL and display through the label fallbacks
ALTER TABLE voting_songs ADD COLUMN IF NOT EXISTS country TEXT NOT NULL DEFAULT '';
ALTER TABLE voting_songs ADD COLUMN IF NOT EXISTS year INT NULL;

-- song_votes: one row per (submission, song); position NULL = unranked
CREATE TABLE IF NOT EXISTS song_votes (
	submission_id BIGINT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
	video_id TEXT NOT NULL,
	position INT NULL,
	points INT NOT NULL DEFAULT 0,
	PRIMARY KEY (submission_id, video_id)
);
CREATE INDEX IF NOT EXISTS song_votes_video_id_idx ON song_votes (video_id);

-- Backfill 1: submissions.voting_code from the matching voting key.
UPDATE submissions s
SET voting_code = v.code
FROM votings v
WHERE s.voting_key = v.voting_key AND s.voting_code IS NULL;

-- Backfill 2: song catalog rows from votings.video_ids, preserving order.
INSERT INTO voting_songs (voting_code, video_id, position)
SELECT v.code, x.id, x.ord::int
FROM votings v
CROSS JOIN LATERAL unnest(string_to_array(v.video_ids, ',')) WITH ORDINALITY AS x(id, ord)
ON CONFLICT (voting_code, video_id) DO NOTHING;

-- Backfill 3: song_votes rows from each submission's payload, skipping
-- rows that already exist. The guard is per (submission, video_id) so the
-- ranked insert does not shadow the unranked insert for the same
-- submission. Ranked entries carry position and points; unranked entries
-- get position NULL and 0 points.
INSERT INTO song_votes (submission_id, video_id, position, points)
SELECT s.id, r.entry->>'id', r.ord::int, (r.entry->>'points')::int
FROM submissions s
CROSS JOIN LATERAL jsonb_array_elements(s.payload->'ranked') WITH ORDINALITY AS r(entry, ord)
WHERE NOT EXISTS (SELECT 1 FROM song_votes sv
                  WHERE sv.submission_id = s.id AND sv.video_id = r.entry->>'id');

INSERT INTO song_votes (submission_id, video_id, position, points)
SELECT s.id, u.entry->>'id', NULL, 0
FROM submissions s
CROSS JOIN LATERAL jsonb_array_elements(s.payload->'unranked') WITH ORDINALITY AS u(entry, ord)
WHERE NOT EXISTS (SELECT 1 FROM song_votes sv
                  WHERE sv.submission_id = s.id AND sv.video_id = u.entry->>'id');

-- Backfill 4: fill empty voting_songs names from the most recent payload
-- containing the song. Never overwrites a non-empty name.
WITH latest_names AS (
	SELECT DISTINCT ON (v.code, e->>'id')
	       v.code AS voting_code,
	       e->>'id' AS video_id,
	       COALESCE(e->>'artist', '') AS artist,
	       COALESCE(e->>'title', '') AS title
	FROM votings v
	JOIN submissions s ON s.voting_key = v.voting_key
	CROSS JOIN LATERAL (
		SELECT value AS e FROM jsonb_array_elements(s.payload->'ranked')
		UNION ALL
		SELECT value FROM jsonb_array_elements(s.payload->'unranked')
	) entries
	WHERE COALESCE(entries.e->>'artist', '') <> ''
	   OR COALESCE(entries.e->>'title', '') <> ''
	ORDER BY v.code, e->>'id', s.created_at DESC, s.id DESC
)
UPDATE voting_songs vs
SET artist = COALESCE(NULLIF(ln.artist, ''), vs.artist),
    title = COALESCE(NULLIF(ln.title, ''), vs.title)
FROM latest_names ln
WHERE vs.voting_code = ln.voting_code
  AND vs.video_id = ln.video_id
  AND (vs.artist = '' OR vs.title = '');

COMMIT;
`
