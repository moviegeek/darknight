-- 013: mirror of the Trakt watched-movie list, for the 观看历史 (history) page
--
-- The sync used to keep only what matched a local movie (as watch_status
-- rows). The history page needs every watched film, in the library or not,
-- so each sync now also replaces this table with the full Trakt list.
-- Matching to local movies happens at read time (tmdb_id, then imdb_id), so
-- a film added to the library later moves to the in-library state without
-- another sync.
--
-- The TMDB columns (poster, localized titles, ...) are filled by a
-- background pass after the sync, only for rows with no local match - matched
-- rows show the local movie's metadata. enriched_at > 0 marks a row as done
-- (even when TMDB had nothing) so it is not retried on every sync.

CREATE TABLE trakt_watched (
    trakt_id          INTEGER PRIMARY KEY,
    tmdb_id           INTEGER NOT NULL DEFAULT 0,
    imdb_id           TEXT NOT NULL DEFAULT '',
    slug              TEXT NOT NULL DEFAULT '',
    title             TEXT NOT NULL DEFAULT '',
    year              INTEGER NOT NULL DEFAULT 0,
    plays             INTEGER NOT NULL DEFAULT 0,
    last_watched_at   INTEGER NOT NULL DEFAULT 0, -- unix seconds
    -- TMDB metadata (rows without a local match only)
    original_title    TEXT NOT NULL DEFAULT '',
    title_en          TEXT NOT NULL DEFAULT '',
    title_zh          TEXT NOT NULL DEFAULT '',
    original_language TEXT NOT NULL DEFAULT '',
    poster_path       TEXT NOT NULL DEFAULT '',
    runtime           INTEGER NOT NULL DEFAULT 0,
    vote_average      REAL NOT NULL DEFAULT 0,
    country           TEXT NOT NULL DEFAULT '',
    countries         TEXT NOT NULL DEFAULT '',
    enriched_at       INTEGER NOT NULL DEFAULT 0  -- unix seconds, 0 = not yet
);

CREATE INDEX idx_trakt_watched_tmdb ON trakt_watched(tmdb_id);
CREATE INDEX idx_trakt_watched_imdb ON trakt_watched(imdb_id);

-- Force the next sync to fetch the full list (a remote-unchanged sync would
-- otherwise skip, leaving this new table empty).
UPDATE trakt_state SET remote_watched_at = '';
