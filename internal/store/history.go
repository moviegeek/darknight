// Watch-history persistence for the 观看历史 page: the Trakt watched-list
// mirror (migration 013) and the read-side merge of local watch data with it.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/moviegeek/darknight/internal/model"
)

// TraktWatched is one row of the trakt_watched mirror. The core fields come
// from /users/me/watched/movies; the metadata fields are filled from TMDB for
// rows without a local match (see SaveTraktWatchedMeta).
type TraktWatched struct {
	TraktID       int64
	TMDBID        int64
	IMDBID        string
	Slug          string
	Title         string
	Year          int
	Plays         int
	LastWatchedAt int64 // unix seconds

	TraktWatchedMeta
	EnrichedAt int64 // unix seconds, 0 = not looked up yet
}

// TraktWatchedMeta is the TMDB-derived display metadata of a trakt_watched row.
type TraktWatchedMeta struct {
	OriginalTitle    string
	TitleEn          string
	TitleZh          string
	OriginalLanguage string
	PosterPath       string
	Runtime          int
	VoteAverage      float64
	Country          string
	Countries        string
	ReleaseDate      string // YYYY-MM-DD
}

// ReplaceTraktWatched makes trakt_watched mirror rows: new entries are
// inserted, existing ones get their Trakt fields refreshed (TMDB metadata is
// kept), and entries no longer on Trakt are deleted - except those carrying a
// record the user edited, which would become unreachable. One transaction.
func (s *Store) ReplaceTraktWatched(ctx context.Context, rows []TraktWatched) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("replace trakt_watched: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	existing := make(map[int64]bool)
	r, err := tx.QueryContext(ctx, `SELECT trakt_id FROM trakt_watched`)
	if err != nil {
		return fmt.Errorf("replace trakt_watched: %w", err)
	}
	for r.Next() {
		var id int64
		if err := r.Scan(&id); err != nil {
			r.Close()
			return err
		}
		existing[id] = true
	}
	r.Close()
	if err := r.Err(); err != nil {
		return err
	}

	up, err := tx.PrepareContext(ctx, `
		INSERT INTO trakt_watched (trakt_id, tmdb_id, imdb_id, slug, title, year, plays, last_watched_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(trakt_id) DO UPDATE SET
			tmdb_id = excluded.tmdb_id,
			imdb_id = excluded.imdb_id,
			slug = excluded.slug,
			title = excluded.title,
			year = excluded.year,
			plays = excluded.plays,
			last_watched_at = excluded.last_watched_at,
			-- a changed id means the old TMDB lookup may be wrong: redo it
			enriched_at = CASE
				WHEN trakt_watched.tmdb_id != excluded.tmdb_id
				  OR trakt_watched.imdb_id != excluded.imdb_id THEN 0
				ELSE trakt_watched.enriched_at END`)
	if err != nil {
		return fmt.Errorf("replace trakt_watched prepare: %w", err)
	}
	defer up.Close()

	for _, w := range rows {
		if w.TraktID == 0 {
			continue
		}
		// Trakt now lists a film recorded locally (WatchedFilmByTMDB): its
		// records move to Trakt's row and the local row goes.
		if w.TMDBID != 0 {
			if _, err := tx.ExecContext(ctx, `
				UPDATE watch_history SET trakt_id = ?
				WHERE trakt_id IN (SELECT trakt_id FROM trakt_watched WHERE trakt_id < 0 AND tmdb_id = ?)`,
				w.TraktID, w.TMDBID); err != nil {
				return fmt.Errorf("move local records to trakt %d: %w", w.TraktID, err)
			}
			if _, err := tx.ExecContext(ctx,
				`DELETE FROM trakt_watched WHERE trakt_id < 0 AND tmdb_id = ?`, w.TMDBID); err != nil {
				return err
			}
			for id := range existing {
				if id < 0 && id == -w.TMDBID {
					delete(existing, id)
				}
			}
		}
		if _, err := up.ExecContext(ctx, w.TraktID, w.TMDBID, w.IMDBID, w.Slug,
			w.Title, w.Year, w.Plays, w.LastWatchedAt); err != nil {
			return fmt.Errorf("upsert trakt_watched %d: %w", w.TraktID, err)
		}
		delete(existing, w.TraktID)
	}
	for id := range existing {
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM trakt_watched WHERE trakt_id = ? AND NOT EXISTS (
				SELECT 1 FROM watch_history h
				WHERE h.movie_id IS NULL AND h.trakt_id = trakt_watched.trakt_id)`, id); err != nil {
			return fmt.Errorf("delete trakt_watched %d: %w", id, err)
		}
	}
	return tx.Commit()
}

// ListTraktWatchedToEnrich returns trakt_watched rows that have no local
// movie match and no TMDB lookup yet, most recently watched first.
func (s *Store) ListTraktWatchedToEnrich(ctx context.Context, limit int) ([]TraktWatched, error) {
	q := `
		SELECT ` + traktWatchedColumns + `
		FROM trakt_watched t
		WHERE t.enriched_at = 0
		  AND NOT EXISTS (SELECT 1 FROM movies m WHERE ` + traktMovieMatch + `)
		ORDER BY t.last_watched_at DESC`
	if limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", limit)
	}
	return s.queryTraktWatched(ctx, q)
}

// SaveTraktWatchedMeta stores the TMDB metadata of a trakt_watched row and
// marks it looked up. A zero meta is valid ("TMDB had nothing").
func (s *Store) SaveTraktWatchedMeta(ctx context.Context, traktID int64, m TraktWatchedMeta) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE trakt_watched SET
			original_title = ?, title_en = ?, title_zh = ?, original_language = ?,
			poster_path = ?, runtime = ?, vote_average = ?, country = ?, countries = ?,
			release_date = ?, enriched_at = ?
		WHERE trakt_id = ?`,
		m.OriginalTitle, m.TitleEn, m.TitleZh, m.OriginalLanguage,
		m.PosterPath, m.Runtime, m.VoteAverage, m.Country, m.Countries, m.ReleaseDate,
		time.Now().Unix(), traktID)
	if err != nil {
		return fmt.Errorf("save trakt_watched meta %d: %w", traktID, err)
	}
	return nil
}

// ListTraktWatched returns the whole trakt_watched mirror.
func (s *Store) ListTraktWatched(ctx context.Context) ([]TraktWatched, error) {
	return s.queryTraktWatched(ctx, `SELECT `+traktWatchedColumns+` FROM trakt_watched t`)
}

const traktWatchedColumns = `t.trakt_id, t.tmdb_id, t.imdb_id, t.slug, t.title, t.year, t.plays,
	t.last_watched_at, t.original_title, t.title_en, t.title_zh, t.original_language,
	t.poster_path, t.runtime, t.vote_average, t.country, t.countries, t.release_date, t.enriched_at`

func (s *Store) queryTraktWatched(ctx context.Context, q string, args ...any) ([]TraktWatched, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list trakt_watched: %w", err)
	}
	defer rows.Close()
	out := []TraktWatched{}
	for rows.Next() {
		var w TraktWatched
		if err := rows.Scan(&w.TraktID, &w.TMDBID, &w.IMDBID, &w.Slug, &w.Title, &w.Year,
			&w.Plays, &w.LastWatchedAt, &w.OriginalTitle, &w.TitleEn, &w.TitleZh,
			&w.OriginalLanguage, &w.PosterPath, &w.Runtime, &w.VoteAverage,
			&w.Country, &w.Countries, &w.ReleaseDate, &w.EnrichedAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// HistoryEntry is one watched film on the history page. Movie is the local
// movie row when the film is in the index (FileCount 0 = indexed but no file
// on disk); Trakt is the Trakt record when Trakt has one. At least one of the
// two is set.
type HistoryEntry struct {
	Movie         *model.Movie
	FileCount     int
	Trakt         *TraktWatched
	Latest        model.WatchPlay // the latest viewing; ID 0 = it has no record yet
	LastWatchedAt int64           // Latest.WatchedAt: unix seconds, 0 = unknown
	Plays         int             // best known play count (local history vs Trakt)
	TheaterPlays  int             // viewings recorded as in a theater; the rest count as home
	WithFriends   bool            // at least one viewing with more than one person
}

// newHistoryEntry builds an entry from a film's records (latest first), or
// from fallback when it has none.
func newHistoryEntry(plays []model.WatchPlay, fallback model.WatchPlay) HistoryEntry {
	e := HistoryEntry{Latest: fallback, Plays: 1}
	if len(plays) > 0 {
		e.Latest, e.Plays = plays[0], len(plays)
	}
	for i := range plays {
		if plays[i].Location == model.LocationTheater {
			e.TheaterPlays++
		}
		if plays[i].People > 1 {
			e.WithFriends = true
		}
	}
	e.LastWatchedAt = e.Latest.WatchedAt
	return e
}

// mergeTrakt joins a film's Trakt entry into e. Trakt's last watch becomes
// the latest viewing only when it is newer than every record in plays and
// none of them already stands for it.
func (e *HistoryEntry) mergeTrakt(tw *TraktWatched, plays []model.WatchPlay) {
	if e.Trakt == nil {
		e.Trakt = tw
	}
	e.Plays = max(e.Plays, tw.Plays)
	at := tw.LastWatchedAt
	if at == 0 || (e.LastWatchedAt != 0 && at <= e.LastWatchedAt) {
		return
	}
	for i := range plays {
		if p := &plays[i]; (p.TraktAt != nil && *p.TraktAt >= at) || sameViewing(p, at) {
			return
		}
	}
	movieID := e.Latest.MovieID
	e.Latest = undetailedPlay(at, "trakt")
	e.Latest.MovieID = movieID
	e.LastWatchedAt = at
}

// ListHistory merges every watched film: local movies marked watched, and
// every Trakt watched entry. A Trakt entry matching a local movie (tmdb_id,
// then imdb_id) joins that movie's entry; unmatched Trakt entries stand
// alone. Order is unspecified - the caller sorts.
func (s *Store) ListHistory(ctx context.Context) ([]HistoryEntry, error) {
	if err := s.adoptTraktRecords(ctx); err != nil {
		return nil, err
	}
	plays, err := queryPlays(ctx, s.DB, `1 = 1`)
	if err != nil {
		return nil, err
	}
	moviePlays := make(map[int64][]model.WatchPlay) // latest first, per film
	traktPlays := make(map[int64][]model.WatchPlay) // films not in the index
	for _, p := range plays {
		if p.MovieID != 0 {
			moviePlays[p.MovieID] = append(moviePlays[p.MovieID], p)
		} else {
			traktPlays[p.TraktID] = append(traktPlays[p.TraktID], p)
		}
	}

	rows, err := s.DB.QueryContext(ctx, `
		SELECT `+movieColumns("m.")+`, ws.last_played_at,
		       (SELECT COUNT(*) FROM movie_files f WHERE f.movie_id = m.id)
		FROM watch_status ws
		JOIN movies m ON m.id = ws.movie_id
		WHERE ws.status = 'watched'`)
	if err != nil {
		return nil, fmt.Errorf("list history: %w", err)
	}
	byMovie := make(map[int64]*HistoryEntry)
	var order []int64
	for rows.Next() {
		var lastPlayed int64
		var files int
		m, err := scanMovieRow(extraScanner{rows, []any{&lastPlayed, &files}})
		if err != nil {
			rows.Close()
			return nil, err
		}
		// watched status without per-play rows = a Trakt-only mark
		e := newHistoryEntry(moviePlays[m.ID], undetailedPlay(lastPlayed, "status"))
		e.Movie, e.FileCount, e.Latest.MovieID = m, files, m.ID
		byMovie[m.ID] = &e
		order = append(order, m.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	tws, err := s.ListTraktWatched(ctx)
	if err != nil {
		return nil, err
	}
	byTMDB, byIMDB, err := s.MovieIDByExternalID(ctx)
	if err != nil {
		return nil, err
	}

	var standalone []HistoryEntry
	for i := range tws {
		tw := &tws[i]
		var id int64
		if tw.TMDBID != 0 {
			id = byTMDB[tw.TMDBID]
		}
		if id == 0 && tw.IMDBID != "" {
			id = byIMDB[strings.ToLower(tw.IMDBID)]
		}
		if id == 0 {
			own := traktPlays[tw.TraktID]
			e := newHistoryEntry(own, undetailedPlay(tw.LastWatchedAt, "trakt"))
			e.mergeTrakt(tw, own)
			// Edited records stand for Trakt's plays; manual ones add to them,
			// unless one is the viewing Trakt last logged.
			added := 0
			for i := range own {
				if own[i].Source == "manual" && !sameViewing(&own[i], tw.LastWatchedAt) {
					added++
				}
			}
			e.Plays = max(tw.Plays, len(own)-added) + added
			if e.Plays == 0 {
				e.Plays = 1 // a local-only row before its first record
			}
			standalone = append(standalone, e)
			continue
		}
		e, ok := byMovie[id]
		if !ok {
			// in the index, watched on Trakt, but not (or no longer) marked
			// watched locally: still part of the history.
			m, err := s.GetMovie(ctx, id)
			if err != nil {
				return nil, fmt.Errorf("history movie %d: %w", id, err)
			}
			ne := newHistoryEntry(moviePlays[id], undetailedPlay(tw.LastWatchedAt, "trakt"))
			e = &ne
			if err := s.DB.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM movie_files WHERE movie_id = ?`, id).Scan(&e.FileCount); err != nil {
				return nil, err
			}
			e.Movie, e.Latest.MovieID = m, id
			byMovie[id] = e
			order = append(order, id)
		}
		e.mergeTrakt(tw, moviePlays[id])
	}

	out := make([]HistoryEntry, 0, len(order)+len(standalone))
	for _, id := range order {
		out = append(out, *byMovie[id])
	}
	return append(out, standalone...), nil
}

// extraScanner scans a movie row followed by extra trailing columns.
type extraScanner struct {
	rows  *sql.Rows
	extra []any
}

func (e extraScanner) Scan(dest ...any) error {
	return e.rows.Scan(append(dest, e.extra...)...)
}

// TraktPlay is one viewing from a Trakt history export, matched to a local
// movie.
type TraktPlay struct {
	MovieID   int64
	WatchedAt int64 // unix seconds
}

// TraktPlaysResult reports what ReplaceTraktPlays did.
type TraktPlaysResult struct {
	Removed       int // previous source='trakt' rows dropped
	Inserted      int
	SkippedManual int // a manual play of the same viewing already covers it
	KeptEdited    int // the user edited this imported play; the edit stands
	Duplicates    int // same movie + same time listed twice in the input
	Movies        int // distinct movies with at least one play
}

// manualDedupWindow: a Trakt play this close to a manually logged play of
// the same movie is taken to be the same viewing, logged in both places.
const manualDedupWindow = 12 * 60 * 60

// sameViewing reports whether a manually logged play and a Trakt time are the
// same viewing: within manualDedupWindow, or on the same local day when the
// play has no clock time. Imprecise dates never match - they can't tell.
func sameViewing(p *model.WatchPlay, traktAt int64) bool {
	if p.Source != "manual" || p.Precision != model.PrecisionDay {
		return false
	}
	if d := p.WatchedAt - traktAt; d < manualDedupWindow && d > -manualDedupWindow {
		return true
	}
	return !p.HasTime &&
		time.Unix(p.WatchedAt, 0).Format(time.DateOnly) == time.Unix(traktAt, 0).Format(time.DateOnly)
}

// ReplaceTraktPlays makes the source='trakt' rows of watch_history match
// plays (an export is a full snapshot, so earlier imported rows are dropped
// first). Manual rows and imported rows the user has edited are never
// touched. Every movie with a play is then marked watched, with
// last_played_at advanced to its newest play (never moved backwards). One
// transaction.
func (s *Store) ReplaceTraktPlays(ctx context.Context, plays []TraktPlay) (*TraktPlaysResult, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	res := &TraktPlaysResult{}

	if err := adoptTraktRecords(ctx, tx); err != nil {
		return nil, err
	}
	del, err := tx.ExecContext(ctx, `DELETE FROM watch_history WHERE source = 'trakt' AND trakt_at IS NULL`)
	if err != nil {
		return nil, fmt.Errorf("drop trakt plays: %w", err)
	}
	n, _ := del.RowsAffected()
	res.Removed = int(n)

	keptRows, err := queryPlays(ctx, tx, `h.movie_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	kept := make(map[int64][]model.WatchPlay)
	for _, p := range keptRows {
		kept[p.MovieID] = append(kept[p.MovieID], p)
	}

	ins, err := tx.PrepareContext(ctx, `
		INSERT INTO watch_history (movie_id, watched_at, has_time, source, created_at)
		VALUES (?, ?, 1, 'trakt', ?)`)
	if err != nil {
		return nil, err
	}
	defer ins.Close()

	now := time.Now().Unix()
	seen := make(map[TraktPlay]bool)
	movies := make(map[int64]bool)
	newest := make(map[int64]int64)
	for _, p := range plays {
		// WatchedAt may be negative: Trakt's "watched at release date"
		// option dates old films before 1970. Only 0 means unknown.
		if p.MovieID <= 0 || p.WatchedAt == 0 {
			continue
		}
		if seen[p] {
			res.Duplicates++
			continue
		}
		seen[p] = true
		movies[p.MovieID] = true
		edited, covered := false, false
		for i := range kept[p.MovieID] {
			k := &kept[p.MovieID][i]
			edited = edited || (k.TraktAt != nil && *k.TraktAt == p.WatchedAt)
			covered = covered || sameViewing(k, p.WatchedAt)
		}
		if edited {
			res.KeptEdited++
			continue
		}
		if cur, ok := newest[p.MovieID]; !ok || p.WatchedAt > cur {
			newest[p.MovieID] = p.WatchedAt
		}
		if covered {
			res.SkippedManual++
			continue
		}
		if _, err := ins.ExecContext(ctx, p.MovieID, p.WatchedAt, now); err != nil {
			return nil, fmt.Errorf("insert trakt play: %w", err)
		}
		res.Inserted++
	}
	for id, at := range newest {
		if err := upsertWatchedStatus(ctx, tx, id, at, now); err != nil {
			return nil, err
		}
	}
	res.Movies = len(movies)
	return res, tx.Commit()
}
