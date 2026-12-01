DROP INDEX IF EXISTS esc_entries_performer_trgm_idx;
DROP INDEX IF EXISTS esc_entries_song_trgm_idx;
DROP INDEX IF EXISTS esc_countries_name_en_trgm_idx;
DROP INDEX IF EXISTS esc_countries_name_pl_trgm_idx;

-- Nothing else in this schema depends on pg_trgm, so the extension goes too.
DROP EXTENSION IF EXISTS pg_trgm;
