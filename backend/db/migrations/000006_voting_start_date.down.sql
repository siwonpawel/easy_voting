-- Back to votings without a start date and without a creator: both columns
-- hold information the older schema had no place for, so dropping them loses
-- it (the votings themselves stay).
ALTER TABLE votings DROP COLUMN created_by;
ALTER TABLE votings DROP COLUMN starts_at;
