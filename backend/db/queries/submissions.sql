-- name: CreateSubmission :one
INSERT INTO submissions (voting_key, voter, voting_code, user_id)
VALUES ($1, $2, $3, $4)
RETURNING id, created_at;

-- name: DeleteAnonymousVoterSubmissions :execrows
-- "Newest wins": an anonymous submission replaces the anonymous rows the same
-- voter name left for this voting (their song_votes cascade away). Rows linked
-- to an account are never touched here, so typing someone's display name can
-- not delete their vote.
DELETE FROM submissions
WHERE voting_key = $1 AND voter = $2 AND user_id IS NULL;

-- name: DeleteAccountSubmissions :execrows
-- The same rule for a logged-in voter, keyed by the account: every previous
-- submission of that account for this voting is replaced (whatever voter name
-- it carried), so an account can never multiply its votes by renaming.
DELETE FROM submissions
WHERE voting_key = $1 AND user_id = $2;

-- name: DeleteSubmission :one
-- The organizer's "remove this voter's votes" action on the stats panel: one
-- submission of the voting with the given code, and nothing else (its
-- song_votes follow through ON DELETE CASCADE). It matches through the
-- voting's canonical key rather than submissions.voting_code, which stays
-- NULL for a submission sent without the code — a vote the panel shows is
-- thus always removable from it. RETURNING hands back the account the row
-- belonged to (NULL for an anonymous vote) as it disappears, so the caller
-- can drop that account in the same transaction without a second read.
DELETE FROM submissions s
USING votings v
WHERE s.id = $1 AND v.code = $2 AND s.voting_key = v.voting_key
RETURNING s.user_id;

-- name: InsertSongVotes :copyfrom
INSERT INTO song_votes (submission_id, video_id, position, points)
VALUES ($1, $2, $3, $4);

-- name: ListSubmissionsByKey :many
-- The LEFT JOIN documents the users relation; the "(user: …)" marker on
-- the stats panel shows the username.
SELECT s.id, s.created_at, COALESCE(s.user_id, '') AS user_id, s.voter
FROM submissions s
LEFT JOIN users u ON u.username = s.user_id
WHERE s.voting_key = $1
ORDER BY s.created_at, s.id;

-- name: CountSubmissionsByKey :one
SELECT COUNT(*) FROM submissions WHERE voting_key = $1;

-- name: ListVotingSummaries :many
SELECT voting_key, COUNT(*) AS submissions
FROM submissions
GROUP BY voting_key
ORDER BY MIN(created_at), voting_key;

-- name: CountVoterSubmissions :one
SELECT COUNT(*) FROM submissions WHERE voting_key = $1 AND voter = $2;

-- name: ListVoterSubmissions :many
SELECT s.id, s.created_at, COALESCE(s.user_id, '') AS user_id, s.voter
FROM submissions s
WHERE s.voting_key = $1 AND s.voter = $2
ORDER BY s.created_at DESC, s.id DESC
LIMIT $3;

-- name: ListUserSubmissions :many
-- One user's whole history (/me): every submission it ever sent, with the
-- managed voting's short code and title when the submission is linked to one.
SELECT s.id, s.created_at, s.voting_key, COALESCE(v.code, '') AS voting_code,
	COALESCE(v.title, '') AS voting_title, s.voter
FROM submissions s
LEFT JOIN votings v ON v.code = s.voting_code
WHERE s.user_id = $1
ORDER BY s.created_at DESC, s.id DESC;

-- name: ListSubmissionVotes :many
-- The votes of one voting's submissions, with the song's own names: linked
-- catalog rows through their canonical songs record, unlinked ones through
-- voting_songs' fallback columns. A submission whose key matches no managed
-- voting keeps empty names (the label then falls back to the video id).
SELECT sv.submission_id,
	sv.video_id,
	sv.position,
	sv.points,
	COALESCE(sg.country, '') AS country,
	sg.year,
	COALESCE(NULLIF(sg.artist, ''), NULLIF(vs.artist, ''), '')::text AS artist,
	COALESCE(NULLIF(sg.title, ''), NULLIF(vs.title, ''), '')::text AS title
FROM song_votes sv
JOIN submissions s ON s.id = sv.submission_id
LEFT JOIN votings v ON v.voting_key = s.voting_key
LEFT JOIN voting_songs vs ON vs.voting_code = v.code AND vs.video_id = sv.video_id
LEFT JOIN songs sg ON sg.id = vs.song_id
WHERE s.voting_key = $1
ORDER BY sv.submission_id, sv.position NULLS LAST, sv.video_id;

-- name: ListVoterSubmissionVotes :many
-- The same rows for one voter, limited to the newest submissions the voter
-- history returns (the subquery repeats ListVoterSubmissions' ordering so
-- both queries see the same window).
SELECT sv.submission_id,
	sv.video_id,
	sv.position,
	sv.points,
	COALESCE(sg.country, '') AS country,
	sg.year,
	COALESCE(NULLIF(sg.artist, ''), NULLIF(vs.artist, ''), '')::text AS artist,
	COALESCE(NULLIF(sg.title, ''), NULLIF(vs.title, ''), '')::text AS title
FROM song_votes sv
JOIN submissions s ON s.id = sv.submission_id
LEFT JOIN votings v ON v.voting_key = s.voting_key
LEFT JOIN voting_songs vs ON vs.voting_code = v.code AND vs.video_id = sv.video_id
LEFT JOIN songs sg ON sg.id = vs.song_id
WHERE s.voting_key = $1 AND s.voter = $2
	AND s.id IN (
		SELECT id FROM submissions
		WHERE voting_key = $1 AND voter = $2
		ORDER BY created_at DESC, id DESC
		LIMIT $3
	)
ORDER BY sv.submission_id, sv.position NULLS LAST, sv.video_id;

-- name: ListUserSubmissionVotes :many
-- The votes of every submission linked to a user (/me), with the song names
-- resolved the same way as ListSubmissionVotes.
SELECT sv.submission_id,
	sv.video_id,
	sv.position,
	sv.points,
	COALESCE(sg.country, '') AS country,
	sg.year,
	COALESCE(NULLIF(sg.artist, ''), NULLIF(vs.artist, ''), '')::text AS artist,
	COALESCE(NULLIF(sg.title, ''), NULLIF(vs.title, ''), '')::text AS title
FROM song_votes sv
JOIN submissions s ON s.id = sv.submission_id
LEFT JOIN votings v ON v.voting_key = s.voting_key
LEFT JOIN voting_songs vs ON vs.voting_code = v.code AND vs.video_id = sv.video_id
LEFT JOIN songs sg ON sg.id = vs.song_id
WHERE s.user_id = $1
ORDER BY sv.submission_id, sv.position NULLS LAST, sv.video_id;
