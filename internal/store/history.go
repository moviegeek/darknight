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
}

// ReplaceTraktWatched makes trakt_watched mirror rows: new entries are
// inserted, existing ones get their Trakt fields refreshed (TMDB metadata is
// kept), and entries no longer on Trakt are deleted. One transaction.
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
		if _, err := up.ExecContext(ctx, w.TraktID, w.TMDBID, w.IMDBID, w.Slug,
			w.Title, w.Year, w.Plays, w.LastWatchedAt); err != nil {
			return fmt.Errorf("upsert trakt_watched %d: %w", w.TraktID, err)
		}
		delete(existing, w.TraktID)
	}
	for id := range existing {
		if _, err := tx.ExecContext(ctx, `DELETE FROM trakt_watched WHERE trakt_id = ?`, id); err != nil {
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
		  AND NOT EXISTS (SELECT 1 FROM movies m WHERE
		        (t.tmdb_id != 0 AND m.tmdb_id = t.tmdb_id)
		     OR (t.imdb_id != '' AND LOWER(m.imdb_id) = LOWER(t.imdb_id)))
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
			enriched_at = ?
		WHERE trakt_id = ?`,
		m.OriginalTitle, m.TitleEn, m.TitleZh, m.OriginalLanguage,
		m.PosterPath, m.Runtime, m.VoteAverage, m.Country, m.Countries,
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
	t.poster_path, t.runtime, t.vote_average, t.country, t.countries, t.enriched_at`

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
			&w.Country, &w.Countries, &w.EnrichedAt); err != nil {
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
	LastWatchedAt int64 // unix seconds, newest of local and Trakt
	Plays         int   // best known play count (local history vs Trakt)
}

// ListHistory merges every watched film: local movies marked watched, and
// every Trakt watched entry. A Trakt entry matching a local movie (tmdb_id,
// then imdb_id) joins that movie's entry; unmatched Trakt entries stand
// alone. Order is unspecified - the caller sorts.
func (s *Store) ListHistory(ctx context.Context) ([]HistoryEntry, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT `+movieColumns("m.")+`, ws.last_played_at,
		       (SELECT COUNT(*) FROM watch_history h WHERE h.movie_id = m.id),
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
		var plays, files int
		m, err := scanMovieRow(extraScanner{rows, []any{&lastPlayed, &plays, &files}})
		if err != nil {
			rows.Close()
			return nil, err
		}
		if plays == 0 {
			plays = 1 // watched status without per-play rows (Trakt-only mark)
		}
		byMovie[m.ID] = &HistoryEntry{Movie: m, FileCount: files, LastWatchedAt: lastPlayed, Plays: plays}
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
			standalone = append(standalone, HistoryEntry{
				Trakt: tw, LastWatchedAt: tw.LastWatchedAt, Plays: tw.Plays,
			})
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
			var files int
			if err := s.DB.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM movie_files WHERE movie_id = ?`, id).Scan(&files); err != nil {
				return nil, err
			}
			e = &HistoryEntry{Movie: m, FileCount: files}
			byMovie[id] = e
			order = append(order, id)
		}
		if e.Trakt == nil {
			e.Trakt = tw
		}
		if tw.LastWatchedAt > e.LastWatchedAt {
			e.LastWatchedAt = tw.LastWatchedAt
		}
		if tw.Plays > e.Plays {
			e.Plays = tw.Plays
		}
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
	SkippedManual int // a manual play within manualDedupWindow already covers it
	Duplicates    int // same movie + same time listed twice in the input
	Movies        int // distinct movies with at least one play
}

// manualDedupWindow: a Trakt play this close to a manually logged play of
// the same movie is taken to be the same viewing, logged in both places.
const manualDedupWindow = 12 * 60 * 60

// ReplaceTraktPlays makes the source='trakt' rows of watch_history match
// plays (an export is a full snapshot, so earlier imported rows are dropped
// first). Manual rows are never touched. Every movie with a play is then
// marked watched, with last_played_at advanced to its newest play (never
// moved backwards). One transaction.
func (s *Store) ReplaceTraktPlays(ctx context.Context, plays []TraktPlay) (*TraktPlaysResult, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	res := &TraktPlaysResult{}

	del, err := tx.ExecContext(ctx, `DELETE FROM watch_history WHERE source = 'trakt'`)
	if err != nil {
		return nil, fmt.Errorf("drop trakt plays: %w", err)
	}
	n, _ := del.RowsAffected()
	res.Removed = int(n)

	manual := make(map[int64][]int64)
	rows, err := tx.QueryContext(ctx, `SELECT movie_id, watched_at FROM watch_history WHERE source = 'manual'`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, at int64
		if err := rows.Scan(&id, &at); err != nil {
			rows.Close()
			return nil, err
		}
		manual[id] = append(manual[id], at)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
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
		if cur, ok := newest[p.MovieID]; !ok || p.WatchedAt > cur {
			newest[p.MovieID] = p.WatchedAt
		}
		covered := false
		for _, at := range manual[p.MovieID] {
			if d := at - p.WatchedAt; d < manualDedupWindow && d > -manualDedupWindow {
				covered = true
				break
			}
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
	res.Movies = len(newest)
	return res, tx.Commit()
}
