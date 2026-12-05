-- Fix YouTube links for 12 ESC entries — verified 2026-12-05 against the
-- official Eurovision channel (browser check of every video).
-- Safe to run multiple times: each UPDATE is idempotent.
-- The same corrections are baked into backend/escdata/contestants.csv and
-- senior.json, so a re-import keeps them; run this only to fix an existing
-- database without re-importing.
--
-- Server usage (podman quadlet): copy this file to the server, then:
--   podman exec -i easy-voting-db psql -U ev -d ev < fix-youtube-links.sql
-- (adjust user/db if different) — or psql directly on any host.

UPDATE esc_entries SET youtube_url = 'https://youtube.com/watch?v=p_Ke8LAPcyU' WHERE year = 2004 AND country_code = 'pt'; -- Sofia – Foi Magia
UPDATE esc_entries SET youtube_url = 'https://youtube.com/watch?v=y1c7gDOaFY0' WHERE year = 2015 AND country_code = 'si'; -- Maraaya – Here for You (Grand Final)
UPDATE esc_entries SET youtube_url = 'https://youtube.com/watch?v=tNXwZeHHM84' WHERE year = 2005 AND country_code = 'es'; -- Son de sol – Brujería
UPDATE esc_entries SET youtube_url = 'https://youtube.com/watch?v=Hw9hXHY2Te0' WHERE year = 2004 AND country_code = 'si'; -- Platin – Stay Forever
UPDATE esc_entries SET youtube_url = 'https://youtube.com/watch?v=Nok82rVImbw' WHERE year = 2004 AND country_code = 'lv'; -- Fomins & Kleins – Dziesma Par Laimi
UPDATE esc_entries SET youtube_url = 'https://youtube.com/watch?v=JNweec5olYw' WHERE year = 2021 AND country_code = 'lt'; -- The Roop – Discoteque (was empty)
UPDATE esc_entries SET youtube_url = 'https://youtube.com/watch?v=i777psA2gP4' WHERE year = 2022 AND country_code = 'se'; -- Cornelia Jakobs – Hold Me Closer (was empty)
UPDATE esc_entries SET youtube_url = 'https://youtube.com/watch?v=xZaLGKGbqSo' WHERE year = 2004 AND country_code = 'ch'; -- Piero Esteriore & the MusicStars – Celebrate
UPDATE esc_entries SET youtube_url = 'https://youtube.com/watch?v=tyq-YbhYuT8' WHERE year = 2004 AND country_code = 'fi'; -- Jari Sillanpää – Takes 2 To Tango
UPDATE esc_entries SET youtube_url = 'https://youtube.com/watch?v=j6jSUb_RvXM' WHERE year = 2004 AND country_code = 'de'; -- Max – Can't Wait Until Tonight
UPDATE esc_entries SET youtube_url = 'https://youtube.com/watch?v=jbbc2yKnv0M' WHERE year = 2021 AND country_code = 'mt'; -- Destiny – Je Me Casse (was empty)
UPDATE esc_entries SET youtube_url = 'https://youtube.com/watch?v=Fqw0AcUaQSY' WHERE year = 2004 AND country_code = 'by'; -- Aleksandra & Konstantin – My Galileo

-- Verification: all 12 rows, one line each.
SELECT year, country_code, performer, song, youtube_url
FROM esc_entries
WHERE (year = 2004 AND country_code IN ('pt','si','lv','ch','fi','de','by'))
   OR (year = 2005 AND country_code = 'es')
   OR (year = 2015 AND country_code = 'si')
   OR (year = 2021 AND country_code IN ('lt','mt'))
   OR (year = 2022 AND country_code = 'se')
ORDER BY year, country_code;
