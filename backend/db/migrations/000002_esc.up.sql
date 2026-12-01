-- Eurovision Song Contest reference data (normalized). Populated by
-- cmd/escimport from the esc_data CSV export; read by the /api/esc/search
-- endpoint, the /esc browse pages and the create-wizard ESC picker.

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
CREATE UNIQUE INDEX esc_entries_identity_key ON esc_entries (year, country_code, performer, song);
CREATE INDEX esc_entries_year_idx ON esc_entries (year);
CREATE INDEX esc_entries_country_idx ON esc_entries (country_code);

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
