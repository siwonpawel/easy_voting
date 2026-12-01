-- Drop the Eurovision reference data in reverse dependency order.
DROP INDEX IF EXISTS esc_votes_year_round_to_idx;
DROP TABLE IF EXISTS esc_votes;
DROP INDEX IF EXISTS esc_entries_country_idx;
DROP INDEX IF EXISTS esc_entries_year_idx;
DROP INDEX IF EXISTS esc_entries_identity_key;
DROP TABLE IF EXISTS esc_entries;
DROP TABLE IF EXISTS esc_contests;
DROP TABLE IF EXISTS esc_countries;
