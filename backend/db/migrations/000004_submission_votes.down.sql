-- Reverse of 000004: restore submissions.payload and rebuild it from the
-- normalized song_votes rows. The payload comes back in the slim shape the
-- code now expects ({voter, total, ranked: [{id, points}], unranked: [{id}]}):
-- the YouTube artist/title cache it used to carry is gone for good, because
-- voting_songs/songs is where names live.
ALTER TABLE submissions ADD COLUMN payload JSONB NOT NULL DEFAULT '{}'::jsonb;

UPDATE submissions s SET payload = jsonb_build_object(
	'voter', s.voter,
	'total', (
		SELECT COUNT(*) FROM song_votes v WHERE v.submission_id = s.id
	),
	'ranked', COALESCE((
		SELECT jsonb_agg(jsonb_build_object('id', v.video_id, 'points', v.points)
			ORDER BY v.position)
		FROM song_votes v
		WHERE v.submission_id = s.id AND v.position IS NOT NULL
	), '[]'::jsonb),
	'unranked', COALESCE((
		SELECT jsonb_agg(jsonb_build_object('id', v.video_id) ORDER BY v.video_id)
		FROM song_votes v
		WHERE v.submission_id = s.id AND v.position IS NULL
	), '[]'::jsonb)
);
