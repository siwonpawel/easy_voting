-- Canonical schema (kept in sync with db/migrations: the 000001_init,
-- 000002_esc and 000003_esc_trgm up migrations in order compose this file).
-- This is the sqlc input.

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

-- songs is the canonical song record, shared across votings: one row per
-- known (country, year). votings link to it via voting_songs.song_id and
-- never delete it; artist/title reflect the last non-empty organizer
-- decision.
CREATE TABLE songs (
	id BIGSERIAL PRIMARY KEY,
	country TEXT NOT NULL DEFAULT '',
	year INT NULL,
	artist TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX songs_country_year_key ON songs (country, year) WHERE country <> '' AND year IS NOT NULL;

-- voting_songs is a voting's song catalog. song_id links to the canonical
-- record when the song carries a country+year identity; artist/title stay
-- EMPTY for linked rows and serve as the fallback for unlinked ones.
CREATE TABLE voting_songs (
	voting_code TEXT NOT NULL REFERENCES votings(code) ON DELETE CASCADE,
	video_id TEXT NOT NULL,
	position INT NOT NULL,
	song_id BIGINT REFERENCES songs(id) ON DELETE SET NULL,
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

-- Eurovision Song Contest reference data (from db/migrations/000002_esc.up.sql
-- and its 000003_esc_trgm.up.sql search indexes). Populated by cmd/escimport
-- from the esc_data CSV export; read by the /api/esc/search endpoint, the
-- /esc browse pages and the create-wizard ESC picker.

CREATE TABLE esc_countries (
	code          TEXT PRIMARY KEY,   -- dataset ids ('pl'), 'wld' = Rest of the World
	name_en       TEXT NOT NULL,
	name_pl       TEXT NOT NULL,
	name_en_norm  TEXT NOT NULL,      -- ascii-folded lowercase, for search
	name_pl_norm  TEXT NOT NULL
);

CREATE TABLE esc_contests (
	year        INT PRIMARY KEY,      -- 1956..2023 (2020 = cancelled edition)
	host_country TEXT NULL REFERENCES esc_countries(code),
	host_city   TEXT NULL
);

-- One song entered in one contest edition. NOTE: 1956 had two entries per
-- country; 2020 entries have no results (cancelled); tele/jury point splits
-- exist only for 2016+ finals. NULL = not applicable / unknown.
CREATE TABLE esc_entries (
	id                BIGSERIAL PRIMARY KEY,
	year              INT NOT NULL REFERENCES esc_contests(year),
	country_code      TEXT NOT NULL REFERENCES esc_countries(code),
	performer         TEXT NOT NULL,
	song              TEXT NOT NULL,
	place_contest     INT NULL,   -- overall place in the edition
	place_final       INT NULL,
	points_final      INT NULL,   -- total points in the final
	points_tele_final INT NULL,   -- televote (public) points in the final, 2016+
	points_jury_final INT NULL,   -- jury points in the final, 2016+
	sf_num            INT NULL,   -- 0 = single semi-final (2004-2007), 1/2 = SF1/SF2
	place_sf          INT NULL,
	points_sf         INT NULL,
	points_tele_sf    INT NULL,
	points_jury_sf    INT NULL,
	running_final     INT NULL,
	running_sf        INT NULL,
	composers         TEXT NULL,
	lyricists         TEXT NULL,
	lyrics            TEXT NULL,
	youtube_url       TEXT NULL,
	performer_norm    TEXT NOT NULL DEFAULT '',
	song_norm         TEXT NOT NULL DEFAULT '',
	created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX esc_entries_identity_key ON esc_entries (year, country_code, performer, song);
CREATE INDEX esc_entries_year_idx ON esc_entries (year);
CREATE INDEX esc_entries_country_idx ON esc_entries (country_code);

-- Fuzzy search (000003): trigram indexes over the *_norm columns back the
-- word_similarity() fallback of the search query.
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE INDEX esc_entries_performer_trgm_idx ON esc_entries USING gin (performer_norm gin_trgm_ops);
CREATE INDEX esc_entries_song_trgm_idx ON esc_entries USING gin (song_norm gin_trgm_ops);
CREATE INDEX esc_countries_name_en_trgm_idx ON esc_countries USING gin (name_en_norm gin_trgm_ops);
CREATE INDEX esc_countries_name_pl_trgm_idx ON esc_countries USING gin (name_pl_norm gin_trgm_ops);

-- Country-to-country points in one round. 'wld' = Rest of the World (2023).
-- Self-votes (from = to) exist in the source and are all 0 points.
CREATE TABLE esc_votes (
	year         INT NOT NULL REFERENCES esc_contests(year),
	round        TEXT NOT NULL CHECK (round IN ('final','semi-final','semi-final-1','semi-final-2')),
	from_country TEXT NOT NULL REFERENCES esc_countries(code),
	to_country   TEXT NOT NULL REFERENCES esc_countries(code),
	total_points INT NOT NULL DEFAULT 0,
	tele_points  INT NULL,      -- 2016+
	jury_points  INT NULL,      -- 2016+
	PRIMARY KEY (year, round, from_country, to_country)
);
CREATE INDEX esc_votes_year_round_to_idx ON esc_votes (year, round, to_country);
