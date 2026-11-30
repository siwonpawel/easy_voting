-- Drop everything in reverse dependency order.
DROP INDEX IF EXISTS song_votes_video_id_idx;
DROP TABLE IF EXISTS song_votes;
DROP INDEX IF EXISTS submissions_voting_key_created_at_idx;
DROP TABLE IF EXISTS submissions;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS voting_songs;
DROP INDEX IF EXISTS songs_country_year_key;
DROP TABLE IF EXISTS songs;
DROP INDEX IF EXISTS votings_voting_key_key;
DROP TABLE IF EXISTS votings;
