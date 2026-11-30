-- name: UpsertSongRecord :one
-- The canonical record for a (country, year) identity: created on first
-- use, later organizer decisions update it — non-empty review values win,
-- empty ones leave the stored record untouched.
INSERT INTO songs (country, year, artist, title)
VALUES ($1, $2, $3, $4)
ON CONFLICT (country, year) WHERE country <> '' AND year IS NOT NULL DO UPDATE SET
  artist = CASE WHEN EXCLUDED.artist <> '' THEN EXCLUDED.artist ELSE songs.artist END,
  title  = CASE WHEN EXCLUDED.title  <> '' THEN EXCLUDED.title  ELSE songs.title  END
RETURNING id;

-- name: FillCanonicalSongNames :exec
-- Fill empty artist/title of the canonical record a voting's song row is
-- linked to (never overwrites non-empty values). No-op for unlinked songs.
UPDATE songs s SET
  artist = CASE WHEN s.artist = '' THEN sqlc.arg('artist') ELSE s.artist END,
  title  = CASE WHEN s.title  = '' THEN sqlc.arg('title')  ELSE s.title  END
WHERE s.id = (
	SELECT vs.song_id FROM voting_songs vs
	WHERE vs.voting_code = sqlc.arg('voting_code')
	  AND vs.video_id = sqlc.arg('video_id')
	  AND vs.song_id IS NOT NULL
);
