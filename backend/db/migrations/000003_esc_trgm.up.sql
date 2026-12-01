-- Fuzzy search support: pg_trgm word similarity over the *_norm columns.
-- Ships with standard PostgreSQL; creating it needs a superuser/owner
-- (the compose stack's POSTGRES_USER has it).
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- Trigram GIN indexes make the similarity scans fast on 1.7k rows.
CREATE INDEX esc_entries_performer_trgm_idx ON esc_entries USING gin (performer_norm gin_trgm_ops);
CREATE INDEX esc_entries_song_trgm_idx ON esc_entries USING gin (song_norm gin_trgm_ops);
CREATE INDEX esc_countries_name_en_trgm_idx ON esc_countries USING gin (name_en_norm gin_trgm_ops);
CREATE INDEX esc_countries_name_pl_trgm_idx ON esc_countries USING gin (name_pl_norm gin_trgm_ops);
