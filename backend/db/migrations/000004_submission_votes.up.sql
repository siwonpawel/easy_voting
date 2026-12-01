-- song_votes is the single source of truth for votes.
--
-- submissions.payload used to hold a copy of them (plus the bulky per-song
-- YouTube artist/title, which also lives in voting_songs/songs): ~1.6 kB per
-- 20-song submission that every read path had to JSON-decode, and that could
-- drift from the normalized rows. This backfills any vote that exists only in
-- a payload, then drops the column.

-- Ranked entries carry their 1-based position in the payload array and the
-- points awarded at that position.
INSERT INTO song_votes (submission_id, video_id, position, points)
SELECT s.id, e.entry->>'id', (e.ord)::int, COALESCE((e.entry->>'points')::int, 0)
FROM submissions s
CROSS JOIN LATERAL jsonb_array_elements(COALESCE(s.payload->'ranked', '[]'::jsonb))
	WITH ORDINALITY AS e(entry, ord)
WHERE COALESCE(e.entry->>'id', '') <> ''
ON CONFLICT (submission_id, video_id) DO NOTHING;

-- Unranked entries are presence-only votes: no position, no points.
INSERT INTO song_votes (submission_id, video_id, position, points)
SELECT s.id, e.entry->>'id', NULL, 0
FROM submissions s
CROSS JOIN LATERAL jsonb_array_elements(COALESCE(s.payload->'unranked', '[]'::jsonb)) AS e(entry)
WHERE COALESCE(e.entry->>'id', '') <> ''
ON CONFLICT (submission_id, video_id) DO NOTHING;

ALTER TABLE submissions DROP COLUMN payload;
