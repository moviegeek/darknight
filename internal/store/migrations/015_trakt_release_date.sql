-- 015: release date of watched films that are not in the library
--
-- The history page orders films with an unknown watch date by release date.
-- Library films have movies.release_date; Trakt-only ones get their own
-- column here, filled by the TMDB lookup like the other metadata. Films looked
-- up before this migration are backfilled from the cached TMDB responses, so
-- nothing has to be fetched again.

ALTER TABLE trakt_watched ADD COLUMN release_date TEXT NOT NULL DEFAULT ''; -- YYYY-MM-DD

CREATE TEMP TABLE cached_release AS
SELECT json_extract(body_json, '$.id') AS tmdb_id,
       MAX(json_extract(body_json, '$.release_date')) AS release_date
FROM tmdb_cache
WHERE endpoint LIKE '/movie/%'
  AND CASE WHEN body_json LIKE '{%' AND json_valid(body_json)
           THEN json_extract(body_json, '$.release_date') END != ''
GROUP BY 1;

UPDATE trakt_watched SET release_date = COALESCE(
    (SELECT c.release_date FROM cached_release c WHERE c.tmdb_id = trakt_watched.tmdb_id), '')
WHERE tmdb_id != 0;

DROP TABLE cached_release;
