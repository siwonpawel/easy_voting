-- name: VotingStats :many
-- Per-song statistics of one managed voting. The order is the standings: total
-- points desc, then the number of voters that gave the song any points (points
-- above zero) desc — so of two songs on the same score, the one more people
-- voted for comes first — then the highest single score the song received, so
-- 8+5 beats 7+6 — and finally the video id, which only keeps the result stable
-- for songs nobody scored.
SELECT
	vs.video_id,
	COALESCE(s.country, ''),
	s.year,
	COALESCE(s.artist, vs.artist),
	COALESCE(s.title, vs.title),
	COALESCE(ag.total_points, 0),
	COALESCE(ag.points_from_voters, 0),
	COALESCE(ag.times_ranked, 0),
	COALESCE(ag.times_unranked, 0),
	COALESCE(ag.votes_total, 0),
	COALESCE(ag.avg_all, 0),
	COALESCE(ag.avg_ranked, 0),
	COALESCE(ag.max_points, 0)::int AS max_points,
	COALESCE(ag.min_points, 0)::int AS min_points,
	COALESCE(ag.avg_position, 0),
	COALESCE(ag.best_position, 0)::int AS best_position,
	COALESCE(ag.worst_position, 0)::int AS worst_position,
	COALESCE(ag.first_places, 0),
	COALESCE(ag.p12, 0), COALESCE(ag.p10, 0), COALESCE(ag.p8, 0),
	COALESCE(ag.p7, 0), COALESCE(ag.p6, 0), COALESCE(ag.p5, 0),
	COALESCE(ag.p4, 0), COALESCE(ag.p3, 0), COALESCE(ag.p2, 0),
	COALESCE(ag.p1, 0), COALESCE(ag.p0, 0)
FROM voting_songs vs
LEFT JOIN songs s ON s.id = vs.song_id
LEFT JOIN (
	SELECT sv.video_id,
		SUM(sv.points) AS total_points,
		COUNT(*) FILTER (WHERE sv.points > 0) AS points_from_voters,
		COUNT(*) FILTER (WHERE sv.position IS NOT NULL) AS times_ranked,
		COUNT(*) FILTER (WHERE sv.position IS NULL) AS times_unranked,
		COUNT(*) AS votes_total,
		AVG(sv.points)::float8 AS avg_all,
		AVG(sv.points) FILTER (WHERE sv.position IS NOT NULL)::float8 AS avg_ranked,
		MAX(sv.points) FILTER (WHERE sv.position IS NOT NULL) AS max_points,
		MIN(sv.points) FILTER (WHERE sv.position IS NOT NULL) AS min_points,
		AVG(sv.position)::float8 AS avg_position,
		MIN(sv.position) AS best_position,
		MAX(sv.position) AS worst_position,
		COUNT(*) FILTER (WHERE sv.position = 1) AS first_places,
		COUNT(*) FILTER (WHERE sv.points = 12) AS p12,
		COUNT(*) FILTER (WHERE sv.points = 10) AS p10,
		COUNT(*) FILTER (WHERE sv.points = 8)  AS p8,
		COUNT(*) FILTER (WHERE sv.points = 7)  AS p7,
		COUNT(*) FILTER (WHERE sv.points = 6)  AS p6,
		COUNT(*) FILTER (WHERE sv.points = 5)  AS p5,
		COUNT(*) FILTER (WHERE sv.points = 4)  AS p4,
		COUNT(*) FILTER (WHERE sv.points = 3)  AS p3,
		COUNT(*) FILTER (WHERE sv.points = 2)  AS p2,
		COUNT(*) FILTER (WHERE sv.points = 1)  AS p1,
		COUNT(*) FILTER (WHERE sv.points = 0)  AS p0
	FROM song_votes sv
	JOIN submissions s ON s.id = sv.submission_id
	WHERE s.voting_key = (SELECT voting_key FROM votings WHERE code = sqlc.arg('code'))
	GROUP BY sv.video_id
) ag ON ag.video_id = vs.video_id
WHERE vs.voting_code = sqlc.arg('code')
ORDER BY COALESCE(ag.total_points, 0) DESC,
	COALESCE(ag.points_from_voters, 0) DESC,
	COALESCE(ag.max_points, 0) DESC,
	vs.video_id ASC;
