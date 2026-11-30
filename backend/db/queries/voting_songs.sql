-- name: CreateVotingSongs :copyfrom
INSERT INTO voting_songs (voting_code, video_id, position, song_id, artist, title)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: UpsertSongNames :exec
-- Fill empty fallback names of UNLINKED catalog rows (and register songs
-- missing from the catalog, defensively) without overwriting anything.
-- Linked rows keep their fallback columns empty; their canonical record
-- is filled by FillCanonicalSongNames instead.
INSERT INTO voting_songs (voting_code, video_id, position, artist, title)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (voting_code, video_id) DO UPDATE SET
  artist = CASE WHEN voting_songs.artist = '' AND voting_songs.song_id IS NULL THEN EXCLUDED.artist ELSE voting_songs.artist END,
  title  = CASE WHEN voting_songs.title  = '' AND voting_songs.song_id IS NULL THEN EXCLUDED.title  ELSE voting_songs.title  END;

-- name: ListVotingSongs :many
SELECT vs.video_id, vs.position,
       COALESCE(s.country, '') AS country,
       s.year,
       COALESCE(s.artist, vs.artist) AS artist,
       COALESCE(s.title, vs.title) AS title
FROM voting_songs vs
LEFT JOIN songs s ON s.id = vs.song_id
WHERE vs.voting_code = $1
ORDER BY vs.position, vs.video_id;

-- name: SongCatalogByKey :many
SELECT vs.video_id, vs.position,
       COALESCE(s.country, '') AS country,
       s.year,
       COALESCE(s.artist, vs.artist) AS artist,
       COALESCE(s.title, vs.title) AS title
FROM voting_songs vs
JOIN votings v ON v.code = vs.voting_code
LEFT JOIN songs s ON s.id = vs.song_id
WHERE v.voting_key = $1
ORDER BY vs.position, vs.video_id;
