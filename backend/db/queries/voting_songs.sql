-- name: CreateVotingSongs :copyfrom
INSERT INTO voting_songs (voting_code, video_id, position, country, year, artist, title)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: UpsertSongNames :exec
-- Fill empty catalog names (and register songs missing from the catalog,
-- defensively) without overwriting anything non-empty.
INSERT INTO voting_songs (voting_code, video_id, position, country, year, artist, title)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (voting_code, video_id) DO UPDATE SET
  artist = CASE WHEN voting_songs.artist = '' THEN EXCLUDED.artist ELSE voting_songs.artist END,
  title  = CASE WHEN voting_songs.title  = '' THEN EXCLUDED.title  ELSE voting_songs.title  END;

-- name: ListVotingSongs :many
SELECT video_id, position, country, year, artist, title
FROM voting_songs
WHERE voting_code = $1
ORDER BY position, video_id;

-- name: SongCatalogByKey :many
SELECT vs.video_id, vs.position, vs.country, vs.year, vs.artist, vs.title
FROM voting_songs vs
JOIN votings v ON v.code = vs.voting_code
WHERE v.voting_key = $1
ORDER BY vs.position, vs.video_id;
