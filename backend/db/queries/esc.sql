-- name: UpsertESCCountry :exec
-- Eurovision Song Contest reference data (db/migrations/000002_esc.up.sql).
-- Writes are idempotent upserts driven by cmd/escimport; reads serve
-- /api/esc/search and the /esc browse pages.
INSERT INTO esc_countries (code, name_en, name_pl, name_en_norm, name_pl_norm)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (code) DO UPDATE SET
  name_en      = EXCLUDED.name_en,
  name_pl      = EXCLUDED.name_pl,
  name_en_norm = EXCLUDED.name_en_norm,
  name_pl_norm = EXCLUDED.name_pl_norm;

-- name: UpsertESCContest :exec
-- host_country/host_city are NULL for editions whose host is unknown (and
-- for the cancelled 2020 edition); a later import that knows more fills
-- them without ever clearing what an earlier one wrote.
INSERT INTO esc_contests (year, host_country, host_city)
VALUES ($1, $2, $3)
ON CONFLICT (year) DO UPDATE SET
  host_country = COALESCE(EXCLUDED.host_country, esc_contests.host_country),
  host_city    = COALESCE(EXCLUDED.host_city, esc_contests.host_city);

-- name: UpsertESCEntry :exec
-- Re-importing must never lose data: nullable columns keep the stored value
-- when the new row has NULL (older dataset exports are sparse), and the
-- free-text columns (composers/lyricists/lyrics/youtube_url and the search
-- normalization columns) only overwrite when the new value is non-empty.
-- created_at therefore stays at the row's first import.
INSERT INTO esc_entries (
  year, country_code, performer, song,
  place_contest, place_final, points_final, points_tele_final, points_jury_final,
  sf_num, place_sf, points_sf, points_tele_sf, points_jury_sf,
  running_final, running_sf,
  composers, lyricists, lyrics, youtube_url,
  performer_norm, song_norm
) VALUES (
  $1, $2, $3, $4,
  $5, $6, $7, $8, $9,
  $10, $11, $12, $13, $14,
  $15, $16,
  $17, $18, $19, $20,
  $21, $22
)
ON CONFLICT (year, country_code, performer, song) DO UPDATE SET
  place_contest      = COALESCE(EXCLUDED.place_contest, esc_entries.place_contest),
  place_final        = COALESCE(EXCLUDED.place_final, esc_entries.place_final),
  points_final       = COALESCE(EXCLUDED.points_final, esc_entries.points_final),
  points_tele_final  = COALESCE(EXCLUDED.points_tele_final, esc_entries.points_tele_final),
  points_jury_final  = COALESCE(EXCLUDED.points_jury_final, esc_entries.points_jury_final),
  sf_num             = COALESCE(EXCLUDED.sf_num, esc_entries.sf_num),
  place_sf           = COALESCE(EXCLUDED.place_sf, esc_entries.place_sf),
  points_sf          = COALESCE(EXCLUDED.points_sf, esc_entries.points_sf),
  points_tele_sf     = COALESCE(EXCLUDED.points_tele_sf, esc_entries.points_tele_sf),
  points_jury_sf     = COALESCE(EXCLUDED.points_jury_sf, esc_entries.points_jury_sf),
  running_final      = COALESCE(EXCLUDED.running_final, esc_entries.running_final),
  running_sf         = COALESCE(EXCLUDED.running_sf, esc_entries.running_sf),
  composers          = CASE WHEN EXCLUDED.composers   <> '' THEN EXCLUDED.composers   ELSE esc_entries.composers   END,
  lyricists          = CASE WHEN EXCLUDED.lyricists   <> '' THEN EXCLUDED.lyricists   ELSE esc_entries.lyricists   END,
  lyrics             = CASE WHEN EXCLUDED.lyrics      <> '' THEN EXCLUDED.lyrics      ELSE esc_entries.lyrics      END,
  youtube_url        = CASE WHEN EXCLUDED.youtube_url <> '' THEN EXCLUDED.youtube_url ELSE esc_entries.youtube_url END,
  performer_norm     = CASE WHEN EXCLUDED.performer_norm <> '' THEN EXCLUDED.performer_norm ELSE esc_entries.performer_norm END,
  song_norm          = CASE WHEN EXCLUDED.song_norm      <> '' THEN EXCLUDED.song_norm      ELSE esc_entries.song_norm      END;

-- name: UpsertESCVote :exec
INSERT INTO esc_votes (year, round, from_country, to_country, total_points, tele_points, jury_points)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (year, round, from_country, to_country) DO UPDATE SET
  total_points = EXCLUDED.total_points,
  tele_points  = EXCLUDED.tele_points,
  jury_points  = EXCLUDED.jury_points;

-- name: DeleteESCYearVotes :exec
-- The EurovisionAPI refresh (-escapi) owns every edition from 2023 on and
-- replaces it wholesale, so the year it is about to write is cleared first.
DELETE FROM esc_votes WHERE year = $1;

-- name: DeleteESCYearEntries :exec
-- See DeleteESCYearVotes: the entries of a refreshed edition go too, so a
-- country the new source dropped cannot leave a stale row behind.
DELETE FROM esc_entries WHERE year = $1;

-- name: SearchESCEntries :many
-- year NULL = every edition; tokens empty = every entry. Every token must
-- match at least one of the normalized columns (country EN/PL, performer,
-- song); tokens arrive already folded/lowercased by Go, so the columns are
-- compared as-is. bool_and over no rows yields NULL, hence the COALESCE.
SELECT
  e.year,
  e.country_code,
  c.name_en,
  c.name_pl,
  e.performer,
  e.song,
  e.place_contest,
  e.place_final,
  e.points_final,
  e.points_tele_final,
  e.points_jury_final,
  e.sf_num,
  e.place_sf,
  e.points_sf,
  e.running_final,
  e.youtube_url,
  (e.youtube_url IS NOT NULL AND e.youtube_url <> '')::bool AS has_youtube
FROM esc_entries e
JOIN esc_countries c ON c.code = e.country_code
WHERE (sqlc.narg('year')::int IS NULL OR e.year = sqlc.narg('year')::int)
  AND COALESCE((
    SELECT bool_and(
      c.name_en_norm LIKE '%' || t || '%'
      OR c.name_pl_norm LIKE '%' || t || '%'
      OR e.performer_norm LIKE '%' || t || '%'
      OR e.song_norm LIKE '%' || t || '%'
    )
    FROM unnest(sqlc.arg('tokens')::text[]) AS t
  ), true)
ORDER BY e.year DESC, e.place_final ASC NULLS LAST, e.place_contest ASC NULLS LAST, e.performer
LIMIT sqlc.arg('limit');

-- name: SearchESCEntriesFuzzy :many
-- Fallback of SearchESCEntries for queries the strict substring match cannot
-- answer (typos: "alcja" for "Alicja"). Same columns, same aliases, same year
-- handling and same ORDER BY as the strict query, so the store maps both with
-- one row mapper and results never change order depending on which ran; it is
-- deliberately NOT ranked by similarity, which would make a second query's
-- ordering differ from the first. A token now matches an entry when any
-- normalized column contains it OR when pg_trgm's word_similarity of the
-- token against that column reaches 'threshold'. word_similarity's first
-- argument is the query token, the second the haystack; both sides are the
-- already-folded *_norm forms because Go folds the tokens before the call.
SELECT
  e.year,
  e.country_code,
  c.name_en,
  c.name_pl,
  e.performer,
  e.song,
  e.place_contest,
  e.place_final,
  e.points_final,
  e.points_tele_final,
  e.points_jury_final,
  e.sf_num,
  e.place_sf,
  e.points_sf,
  e.running_final,
  e.youtube_url,
  (e.youtube_url IS NOT NULL AND e.youtube_url <> '')::bool AS has_youtube
FROM esc_entries e
JOIN esc_countries c ON c.code = e.country_code
WHERE (sqlc.narg('year')::int IS NULL OR e.year = sqlc.narg('year')::int)
  AND COALESCE((
    SELECT bool_and(
      c.name_en_norm LIKE '%' || t || '%'
      OR c.name_pl_norm LIKE '%' || t || '%'
      OR e.performer_norm LIKE '%' || t || '%'
      OR e.song_norm LIKE '%' || t || '%'
      OR word_similarity(t, e.performer_norm) >= sqlc.arg('threshold')::float8
      OR word_similarity(t, e.song_norm) >= sqlc.arg('threshold')::float8
      OR word_similarity(t, c.name_en_norm) >= sqlc.arg('threshold')::float8
      OR word_similarity(t, c.name_pl_norm) >= sqlc.arg('threshold')::float8
    )
    FROM unnest(sqlc.arg('tokens')::text[]) AS t
  ), true)
ORDER BY e.year DESC, e.place_final ASC NULLS LAST, e.place_contest ASC NULLS LAST, e.performer
LIMIT sqlc.arg('limit');

-- name: ListESCEntriesWithoutYouTube :many
-- The admin panel's "Wpisy bez linku YouTube" list: every entry whose link is
-- missing (NULL, or an empty/blank string an import left behind), newest
-- edition first. It selects the same column types as SearchESCEntries so the
-- store maps its rows with the same conversion. has_youtube is derived from the
-- trimmed column, so a row whose link is only whitespace reports false here just
-- as it is listed below.
SELECT
  e.year,
  e.country_code,
  c.name_en,
  c.name_pl,
  e.performer,
  e.song,
  e.place_contest,
  e.place_final,
  e.points_final,
  e.points_tele_final,
  e.points_jury_final,
  e.sf_num,
  e.place_sf,
  e.points_sf,
  e.running_final,
  e.youtube_url,
  (COALESCE(btrim(e.youtube_url), '') <> '')::bool AS has_youtube
FROM esc_entries e
JOIN esc_countries c ON c.code = e.country_code
WHERE COALESCE(btrim(e.youtube_url), '') = ''
ORDER BY e.year DESC, c.name_pl, e.performer;

-- name: UpdateESCEntry :one
-- The admin panel's one write. An entry has no stable id in the dataset, so it
-- is identified by its natural key (year, country_code, performer, song) — and
-- that key is exactly what an edit may change, which is why the old
-- performer/song travel as their own parameters. A row that matched nothing
-- returns no row (pgx.ErrNoRows), which the store reports as ErrNotFound; an
-- edit that would collide with another entry violates
-- esc_entries_identity_key (23505), which the store reports as ErrESCDuplicate.
-- The two *_norm columns are the search keys, so they are recomputed from the
-- new names: a renamed entry stays findable.
UPDATE esc_entries
SET performer      = sqlc.arg('performer'),
    song           = sqlc.arg('song'),
    youtube_url    = sqlc.narg('youtube_url'),
    performer_norm = sqlc.arg('performer_norm'),
    song_norm      = sqlc.arg('song_norm')
WHERE year         = sqlc.arg('year')
  AND country_code = sqlc.arg('country_code')
  AND performer    = sqlc.arg('old_performer')
  AND song         = sqlc.arg('old_song')
RETURNING
  year,
  country_code,
  performer,
  song,
  youtube_url,
  (youtube_url IS NOT NULL AND youtube_url <> '')::bool AS has_youtube;

-- name: ListESCContests :many
-- The /esc year index: one row per edition with its entry count.
SELECT
  ct.year,
  ct.host_country,
  ct.host_city,
  COUNT(e.id)::int AS entry_count
FROM esc_contests ct
LEFT JOIN esc_entries e ON e.year = ct.year
GROUP BY ct.year, ct.host_country, ct.host_city
ORDER BY ct.year DESC;

-- name: ESCYearEntries :many
-- One edition's full line-up, finalists first (NULL place = no final or no
-- result), then semi-finalists by semi-final and place.
SELECT
  e.year,
  e.country_code,
  c.name_en,
  c.name_pl,
  e.performer,
  e.song,
  e.place_contest,
  e.place_final,
  e.points_final,
  e.points_tele_final,
  e.points_jury_final,
  e.sf_num,
  e.place_sf,
  e.points_sf,
  e.running_final,
  e.youtube_url,
  (e.youtube_url IS NOT NULL AND e.youtube_url <> '')::bool AS has_youtube
FROM esc_entries e
JOIN esc_countries c ON c.code = e.country_code
WHERE e.year = $1
ORDER BY
  e.place_final ASC NULLS LAST,
  e.place_contest ASC NULLS LAST,
  e.sf_num ASC NULLS LAST,
  e.place_sf ASC NULLS LAST,
  e.performer;

-- name: ESCPointsVerification :many
-- Importer self-check: the final result stored on the entry versus the sum
-- of the country-to-country final votes cast for it. The importer compares
-- both in Go. Only entries with a known final result take part — 1956
-- (the export has no vote rows before 1957 and no final points for that
-- edition) never appears here.
SELECT
  e.year,
  e.country_code,
  e.performer,
  e.song,
  e.points_final::int AS entry_points,
  COALESCE(SUM(v.total_points), 0)::int AS vote_points
FROM esc_entries e
LEFT JOIN esc_votes v
  ON v.year = e.year
 AND v.round = 'final'
 AND v.to_country = e.country_code
WHERE e.points_final IS NOT NULL
GROUP BY e.year, e.country_code, e.performer, e.song, e.points_final
ORDER BY e.year DESC, e.country_code, e.performer;

-- name: ListESCCountries :many
-- Country names for the browse pages: the /esc index renders its host
-- countries in Polish, and the picker shows the same names as the pages.
SELECT code, name_en, name_pl
FROM esc_countries
ORDER BY name_pl;

-- name: ESCCountryRecentAverages :many
-- Average final points per country across the N editions before the viewed
-- one (editions are annual, so a year window equals an edition window; 2020
-- has no final points and simply does not count). This is the baseline the
-- points chart draws for the current edition, and the page lets the reader
-- choose how many editions N the baseline covers.
SELECT country_code,
       ROUND(AVG(points_final))::int AS avg_points,
       COUNT(*)::int AS finals_count
FROM esc_entries
WHERE points_final IS NOT NULL
  AND year > sqlc.arg('view_year')::int - sqlc.arg('window')::int
  AND year < sqlc.arg('view_year')::int
GROUP BY country_code
ORDER BY country_code;

-- name: ESCCountryYearVotes :many
-- Every vote cast for one country in one edition, all rounds at once:
-- the pie chart on the year page groups them by round in Go.
SELECT v.round, v.from_country, c.name_pl AS from_name_pl,
       v.total_points, v.tele_points, v.jury_points
FROM esc_votes v
JOIN esc_countries c ON c.code = v.from_country
WHERE v.year = $1 AND v.to_country = $2
ORDER BY v.round, v.total_points DESC, v.from_country;

-- name: ESCCountryEntries :many
-- One country's whole contest history, oldest edition first (the country
-- page plots it over every edition axis). Same column set and aliases as
-- ESCYearEntries so the store maps both with one row mapper.
SELECT
  e.year,
  e.country_code,
  c.name_en,
  c.name_pl,
  e.performer,
  e.song,
  e.place_contest,
  e.place_final,
  e.points_final,
  e.points_tele_final,
  e.points_jury_final,
  e.sf_num,
  e.place_sf,
  e.points_sf,
  e.running_final,
  e.youtube_url,
  (e.youtube_url IS NOT NULL AND e.youtube_url <> '')::bool AS has_youtube
FROM esc_entries e
JOIN esc_countries c ON c.code = e.country_code
WHERE e.country_code = $1
ORDER BY e.year, e.sf_num ASC NULLS LAST, e.performer;

-- name: ESCCountryReceivedAverages :many
-- The country page's "average points received" chart: per voting country,
-- the mean of every vote it ever gave this one, across all rounds (finals
-- and semi-finals together), best average first.
SELECT v.from_country,
       AVG(v.total_points)::float8 AS avg_points,
       COUNT(*)::int AS vote_count
FROM esc_votes v
WHERE v.to_country = $1
GROUP BY v.from_country
ORDER BY avg_points DESC, v.from_country;

-- name: ESCCountryGivenAverages :many
-- Mirror of ESCCountryReceivedAverages: per country this one voted for, the
-- mean of every vote it gave there, all rounds together.
SELECT v.to_country,
       AVG(v.total_points)::float8 AS avg_points,
       COUNT(*)::int AS vote_count
FROM esc_votes v
WHERE v.from_country = $1
GROUP BY v.to_country
ORDER BY avg_points DESC, v.to_country;

-- name: ESCWinnerCountries :many
-- The dashboard's all-time win table: one row per country that ever won,
-- COUNT of its final places of 1. Every 1969 winner counts — the edition
-- shares first place four ways — so each of the four carries a win. Best
-- count first, the code breaks ties.
SELECT country_code, COUNT(*)::int AS wins
FROM esc_entries
WHERE place_final = 1
GROUP BY country_code
ORDER BY wins DESC, country_code;

-- name: ESCVoterFavourites :many
-- The dashboard's "favourite countries of the voters": per country that ever
-- received a vote, the mean of every vote cast for it over the whole history,
-- finals and semi-finals together, best average first. The 30-vote threshold
-- the page documents is applied in Go (handleESCStats), so this query stays a
-- plain GROUP BY of the whole table.
SELECT v.to_country,
       AVG(v.total_points)::float8 AS avg_points,
       COUNT(*)::int AS vote_count
FROM esc_votes v
GROUP BY v.to_country
ORDER BY avg_points DESC, v.to_country;

-- name: ESCJuryFavourites :many
-- The dashboard's "Ulubieńcy jury": per country that ever received a jury
-- score, the mean of those jury points over the whole history, best average
-- first. Only rows the dataset fills in count (jury_points IS NULL = the
-- edition published no jury split, mostly before 2016), so this ranking covers
-- fewer editions than ESCVoterFavourites. The 30-vote threshold the page
-- documents is applied in Go, like there.
SELECT v.to_country,
       AVG(v.jury_points)::float8 AS avg_points,
       COUNT(*)::int AS vote_count
FROM esc_votes v
WHERE v.jury_points IS NOT NULL
GROUP BY v.to_country
ORDER BY avg_points DESC, v.to_country;
