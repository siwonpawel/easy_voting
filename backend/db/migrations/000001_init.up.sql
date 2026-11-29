-- Full schema from day one (no legacy, no backfills).
-- Canonical schema (kept in sync with db/migrations/000001_init.up.sql,
-- which is an exact copy of this file). This is the sqlc input.

CREATE TABLE votings (
	code TEXT PRIMARY KEY,
	title TEXT NOT NULL,
	video_ids TEXT NOT NULL,
	voting_key TEXT NOT NULL,
	deadline TIMESTAMPTZ NULL,
	pin_hash TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX votings_voting_key_key ON votings (voting_key);

CREATE TABLE voting_songs (
	voting_code TEXT NOT NULL REFERENCES votings(code) ON DELETE CASCADE,
	video_id TEXT NOT NULL,
	position INT NOT NULL,
	country TEXT NOT NULL DEFAULT '',
	year INT NULL,
	artist TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (voting_code, video_id)
);

CREATE TABLE users (
	username TEXT PRIMARY KEY,
	pin_hash TEXT NOT NULL,
	display_name TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE submissions (
	id BIGSERIAL PRIMARY KEY,
	voting_code TEXT REFERENCES votings(code) ON DELETE SET NULL,
	voting_key TEXT NOT NULL,
	user_id TEXT REFERENCES users(username) ON DELETE SET NULL,
	voter TEXT NOT NULL DEFAULT '',
	payload JSONB NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX submissions_voting_key_created_at_idx ON submissions (voting_key, created_at);

CREATE TABLE song_votes (
	submission_id BIGINT NOT NULL REFERENCES submissions(id) ON DELETE CASCADE,
	video_id TEXT NOT NULL,
	position INT NULL,
	points INT NOT NULL DEFAULT 0,
	PRIMARY KEY (submission_id, video_id)
);
CREATE INDEX song_votes_video_id_idx ON song_votes (video_id);
