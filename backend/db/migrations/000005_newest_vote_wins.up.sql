-- "Tylko najnowszy głos": one submission per voter and voting.
--
-- The API used to append every send, so a voter who improved their ranking left
-- several submissions behind and every statistic counted them all. The store
-- now replaces the voter's previous submission in the same transaction, but
-- rows written before that still double-count — this keeps only the newest of
-- them, per identity:
--
--   * anonymous rows (user_id IS NULL) by (voting_key, voter),
--   * account rows by (voting_key, user_id) — whatever voter name they carried.
--
-- song_votes follows through ON DELETE CASCADE. Anonymous rows that an account
-- supersedes (same voting_key and voter name) are left alone here: the account's
-- next vote removes them, and this migration must not guess names.
DELETE FROM submissions s
USING (
	SELECT id, row_number() OVER (
			PARTITION BY voting_key,
				CASE WHEN user_id IS NULL THEN 'anon:' || voter ELSE 'user:' || user_id END
			ORDER BY created_at DESC, id DESC
		) AS rn
	FROM submissions
) ranked
WHERE s.id = ranked.id AND ranked.rn > 1;
