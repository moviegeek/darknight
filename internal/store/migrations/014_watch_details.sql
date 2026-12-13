-- 014: imprecise watch dates, where a film was watched, editable records
--
-- A viewing no longer needs an exact date. `precision` says how much of the
-- date is known and `period` names the known part:
--
--   precision | period     | watched_at
--   day       | ''         | the instant (has_time = 0: local midnight)
--   month     | '2023-06'  | last second of the month
--   quarter   | '2023-Q2'  | last second of the quarter
--   year      | '2023'     | last second of the year
--   unknown   | ''         | 0
--
-- watched_at is thus always the sort key. `period` is what gets displayed, so
-- an imprecise date reads the same in every time zone.
--
-- location is '' (not recorded), 'home' or 'theater'; theater is the optional
-- theater name.
--
-- The table is rebuilt because movie_id becomes nullable: most watched films
-- are known only from Trakt (trakt_watched) and have no movies row, and their
-- records must be editable too. Such a record carries trakt_id instead, and
-- gets its movie_id once the film joins the library (adoptTraktRecords).
--
-- trakt_at is set once the user edits a record that came from Trakt: it keeps
-- Trakt's own timestamp, so a later import or sync recognises the viewing and
-- neither overwrites the edit nor adds the viewing a second time.

BEGIN;

CREATE TABLE watch_history_new (
    id         INTEGER PRIMARY KEY,
    movie_id   INTEGER,                       -- NULL = not in the local index
    trakt_id   INTEGER,                       -- trakt_watched key, when movie_id was NULL
    watched_at INTEGER NOT NULL,              -- unix seconds, 0 = unknown
    has_time   INTEGER NOT NULL DEFAULT 0,    -- 1 = a clock time is known
    precision  TEXT NOT NULL DEFAULT 'day'
               CHECK (precision IN ('day', 'month', 'quarter', 'year', 'unknown')),
    period     TEXT NOT NULL DEFAULT '',
    location   TEXT NOT NULL DEFAULT ''
               CHECK (location IN ('', 'home', 'theater')),
    theater    TEXT NOT NULL DEFAULT '',
    source     TEXT NOT NULL DEFAULT 'manual'
               CHECK (source IN ('manual', 'trakt')),
    trakt_at   INTEGER,                       -- original Trakt time of an edited record
    created_at INTEGER NOT NULL DEFAULT 0,
    CHECK (movie_id IS NOT NULL OR trakt_id IS NOT NULL),
    FOREIGN KEY (movie_id) REFERENCES movies(id) ON DELETE CASCADE
);

INSERT INTO watch_history_new (id, movie_id, watched_at, has_time, source, created_at)
SELECT id, movie_id, watched_at, has_time, source, created_at FROM watch_history;

DROP TABLE watch_history;
ALTER TABLE watch_history_new RENAME TO watch_history;

CREATE INDEX idx_watch_history_movie ON watch_history(movie_id, watched_at DESC);
CREATE INDEX idx_watch_history_trakt ON watch_history(trakt_id) WHERE trakt_id IS NOT NULL;

COMMIT;
