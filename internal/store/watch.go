package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/moviegeek/darknight/internal/model"
)

// playColumns lists the watch_history columns in scanPlay order.
const playColumns = `h.id, h.movie_id, h.trakt_id, h.watched_at, h.has_time, h.precision,
	h.period, h.location, h.theater, h.screen, h.seat, h.people, h.source, h.trakt_at, h.created_at`

// playOrder sorts the latest viewing first; unknown dates (0) go last, even
// behind pre-1970 (negative) ones.
const playOrder = `h.watched_at = 0, h.watched_at DESC, h.id DESC`

func scanPlay(row scanner) (model.WatchPlay, error) {
	var p model.WatchPlay
	var movieID, traktID, traktAt sql.NullInt64
	err := row.Scan(&p.ID, &movieID, &traktID, &p.WatchedAt, &p.HasTime, &p.Precision,
		&p.Period, &p.Location, &p.Theater, &p.Screen, &p.Seat, &p.People, &p.Source, &traktAt, &p.CreatedAt)
	p.MovieID, p.TraktID = movieID.Int64, traktID.Int64
	if traktAt.Valid {
		p.TraktAt = &traktAt.Int64
	}
	return p, err
}

// querier is satisfied by *sql.DB and *sql.Tx.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func queryPlays(ctx context.Context, q querier, where string, args ...any) ([]model.WatchPlay, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT `+playColumns+` FROM watch_history h WHERE `+where+` ORDER BY `+playOrder, args...)
	if err != nil {
		return nil, fmt.Errorf("query watch history: %w", err)
	}
	defer rows.Close()
	out := []model.WatchPlay{}
	for rows.Next() {
		p, err := scanPlay(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// insertPlay writes p as a new row and sets its id.
func insertPlay(ctx context.Context, tx *sql.Tx, p *model.WatchPlay) error {
	p.People = max(p.People, 1)
	res, err := tx.ExecContext(ctx, `
		INSERT INTO watch_history (movie_id, trakt_id, watched_at, has_time, precision, period,
			location, theater, screen, seat, people, source, trakt_at, created_at)
		VALUES (NULLIF(?, 0), NULLIF(?, 0), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.MovieID, p.TraktID, p.WatchedAt, p.HasTime, p.Precision, p.Period,
		p.Location, p.Theater, p.Screen, p.Seat, p.People, p.Source, p.TraktAt, p.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert watch history: %w", err)
	}
	p.ID, err = res.LastInsertId()
	return err
}

// undetailedPlay is a viewing known only by a timestamp (a watch_status mark
// or a Trakt last-watched time) that has no watch_history row: ID 0.
func undetailedPlay(at int64, source string) model.WatchPlay {
	p := model.WatchPlay{WatchedAt: at, HasTime: at != 0, Precision: model.PrecisionDay, Source: source, People: 1}
	if at == 0 {
		p.Precision = model.PrecisionUnknown
	}
	return p
}

func applyInput(p *model.WatchPlay, in WatchInput) {
	p.WatchedAt, p.HasTime = in.WatchedAt, in.HasTime
	p.Precision, p.Period = in.Precision, in.Period
	p.Location, p.Theater, p.Screen, p.Seat = in.Location, in.Theater, in.Screen, in.Seat
	p.People = in.People
}

// AddWatch records a manual viewing and marks the movie watched.
func (s *Store) AddWatch(ctx context.Context, movieID int64, in WatchInput) (*model.WatchPlay, error) {
	if movieID <= 0 {
		return nil, fmt.Errorf("movie id required")
	}
	if err := in.normalize(); err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().Unix()
	// A status-only mark stands for one viewing. Give it a row of its own
	// first, or it would vanish from the list once a real row exists.
	existing, err := queryPlays(ctx, tx, `h.movie_id = ?`, movieID)
	if err != nil {
		return nil, err
	}
	if len(existing) == 0 {
		at, ok, err := statusPlayedAt(ctx, tx, movieID)
		if err != nil {
			return nil, err
		}
		if ok {
			mark := undetailedPlay(at, "trakt")
			mark.MovieID, mark.CreatedAt = movieID, now
			if err := insertPlay(ctx, tx, &mark); err != nil {
				return nil, err
			}
		}
	}

	p := model.WatchPlay{MovieID: movieID, Source: "manual", CreatedAt: now}
	applyInput(&p, in)
	if err := insertPlay(ctx, tx, &p); err != nil {
		return nil, err
	}
	if err := resyncWatchStatus(ctx, tx, movieID); err != nil {
		return nil, err
	}
	return &p, tx.Commit()
}

// AddFilmWatch records a manual viewing of any watched film: AddWatch for a
// local movie, otherwise a record on the film's trakt_watched row.
func (s *Store) AddFilmWatch(ctx context.Context, film WatchedFilm, in WatchInput) (*model.WatchPlay, error) {
	if film.MovieID != 0 {
		return s.AddWatch(ctx, film.MovieID, in)
	}
	if err := in.normalize(); err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM trakt_watched WHERE trakt_id = ?`, film.TraktID).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrNotFound
	}
	p := model.WatchPlay{TraktID: film.TraktID, Source: "manual", CreatedAt: time.Now().Unix()}
	applyInput(&p, in)
	if err := insertPlay(ctx, tx, &p); err != nil {
		return nil, err
	}
	return &p, tx.Commit()
}

// WatchedFilmByTMDB finds the film with a TMDB id among local movies and the
// Trakt mirror. A film in neither gets a local-only trakt_watched row, keyed
// by the negative TMDB id, so viewings never logged on Trakt can be recorded
// too. Its metadata is filled by the usual background TMDB lookup, and the
// row gives way to Trakt's own once Trakt lists the film (ReplaceTraktWatched).
func (s *Store) WatchedFilmByTMDB(ctx context.Context, tmdbID int64, title string, year int) (WatchedFilm, error) {
	if tmdbID <= 0 {
		return WatchedFilm{}, fmt.Errorf("%w: tmdb id required", ErrInvalidWatch)
	}
	var film WatchedFilm
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM movies WHERE tmdb_id = ?`, tmdbID).Scan(&film.MovieID)
	if err == nil || err != sql.ErrNoRows {
		return film, err
	}
	err = s.DB.QueryRowContext(ctx, `
		SELECT trakt_id FROM trakt_watched WHERE tmdb_id = ? ORDER BY trakt_id DESC LIMIT 1`, tmdbID).
		Scan(&film.TraktID)
	if err == nil || err != sql.ErrNoRows {
		return film, err
	}
	film.TraktID = -tmdbID
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO trakt_watched (trakt_id, tmdb_id, title, year) VALUES (?, ?, ?, ?)`,
		film.TraktID, tmdbID, title, year)
	return film, err
}

// WatchedFilm names the film a watch record belongs to: a local movie, or
// (MovieID 0) a film known only from the Trakt mirror.
type WatchedFilm struct {
	MovieID int64
	TraktID int64
}

// UpdateWatch replaces the date and location of one watch record. playID 0
// edits the film's viewing that has no row yet (a status-only mark or the
// Trakt mirror's last watch), which creates the row. An edited Trakt record
// remembers Trakt's timestamp so imports leave it alone.
func (s *Store) UpdateWatch(ctx context.Context, film WatchedFilm, playID int64, in WatchInput) (*model.WatchPlay, error) {
	if err := in.normalize(); err != nil {
		return nil, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	where, key := `h.movie_id = ?`, film.MovieID
	if film.MovieID == 0 {
		where, key = `h.movie_id IS NULL AND h.trakt_id = ?`, film.TraktID
	}
	plays, err := queryPlays(ctx, tx, where, key)
	if err != nil {
		return nil, err
	}

	var p *model.WatchPlay
	if playID == 0 {
		at, ok, err := undetailedAt(ctx, tx, film, len(plays) > 0)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrNotFound
		}
		// a repeated submit finds the row the first one created
		for i := range plays {
			if plays[i].TraktAt != nil && *plays[i].TraktAt == at {
				p = &plays[i]
			}
		}
		if p == nil {
			p = &model.WatchPlay{Source: "trakt", TraktAt: &at, CreatedAt: time.Now().Unix()}
			if p.MovieID = film.MovieID; film.MovieID == 0 {
				p.TraktID = film.TraktID
			}
		}
	} else {
		for i := range plays {
			if plays[i].ID == playID {
				p = &plays[i]
			}
		}
		if p == nil {
			return nil, ErrNotFound
		}
		if p.Source == "trakt" && p.TraktAt == nil {
			at := p.WatchedAt
			p.TraktAt = &at
		}
	}

	applyInput(p, in)
	if p.ID == 0 {
		err = insertPlay(ctx, tx, p)
	} else {
		_, err = tx.ExecContext(ctx, `
			UPDATE watch_history SET watched_at = ?, has_time = ?, precision = ?, period = ?,
				location = ?, theater = ?, screen = ?, seat = ?, people = ?, trakt_at = ?
			WHERE id = ?`,
			p.WatchedAt, p.HasTime, p.Precision, p.Period, p.Location, p.Theater, p.Screen, p.Seat, p.People, p.TraktAt, p.ID)
	}
	if err != nil {
		return nil, fmt.Errorf("update watch history: %w", err)
	}
	if film.MovieID != 0 {
		if err := resyncWatchStatus(ctx, tx, film.MovieID); err != nil {
			return nil, err
		}
	}
	return p, tx.Commit()
}

// undetailedAt returns the time of the film's viewing that has no row: the
// newest of its status mark (only when it has no rows at all) and its Trakt
// last-watched time. ok is false when neither exists.
func undetailedAt(ctx context.Context, tx *sql.Tx, film WatchedFilm, hasRows bool) (at int64, ok bool, err error) {
	if film.MovieID != 0 && !hasRows {
		if at, ok, err = statusPlayedAt(ctx, tx, film.MovieID); err != nil {
			return 0, false, err
		}
	}
	q, key := `SELECT t.last_watched_at FROM trakt_watched t WHERE t.trakt_id = ?`, film.TraktID
	if film.MovieID != 0 {
		q, key = `SELECT t.last_watched_at FROM trakt_watched t JOIN movies m ON `+traktMovieMatch+`
			WHERE m.id = ? ORDER BY t.last_watched_at = 0, t.last_watched_at DESC LIMIT 1`, film.MovieID
	}
	var traktAt int64
	switch err := tx.QueryRowContext(ctx, q, key).Scan(&traktAt); {
	case err == sql.ErrNoRows:
		return at, ok, nil
	case err != nil:
		return 0, false, err
	}
	if at == 0 || (traktAt != 0 && traktAt > at) {
		at = traktAt
	}
	return at, true, nil
}

// statusPlayedAt returns last_played_at of a movie marked watched.
func statusPlayedAt(ctx context.Context, tx *sql.Tx, movieID int64) (at int64, ok bool, err error) {
	err = tx.QueryRowContext(ctx, `
		SELECT last_played_at FROM watch_status WHERE movie_id = ? AND status = 'watched'`, movieID).Scan(&at)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	return at, err == nil, err
}

// traktMovieMatch joins trakt_watched t to movies m by external id.
const traktMovieMatch = `((t.tmdb_id != 0 AND m.tmdb_id = t.tmdb_id)
	OR (t.imdb_id != '' AND LOWER(m.imdb_id) = LOWER(t.imdb_id)))`

// adoptTraktRecords hands watch records made while a film was known only from
// Trakt over to its movies row, once there is one, and marks it watched.
func adoptTraktRecords(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT h.id, MIN(m.id) FROM watch_history h
		JOIN trakt_watched t ON t.trakt_id = h.trakt_id
		JOIN movies m ON `+traktMovieMatch+`
		WHERE h.movie_id IS NULL
		GROUP BY h.id`)
	if err != nil {
		return fmt.Errorf("adopt trakt records: %w", err)
	}
	movieOf := map[int64]int64{}
	for rows.Next() {
		var id, movieID int64
		if err := rows.Scan(&id, &movieID); err != nil {
			rows.Close()
			return err
		}
		movieOf[id] = movieID
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for id, movieID := range movieOf {
		if _, err := tx.ExecContext(ctx,
			`UPDATE watch_history SET movie_id = ? WHERE id = ?`, movieID, id); err != nil {
			return fmt.Errorf("adopt trakt record %d: %w", id, err)
		}
		if err := resyncWatchStatus(ctx, tx, movieID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) adoptTraktRecords(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := adoptTraktRecords(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ListTheaters returns the distinct theater names used so far, most used
// first.
func (s *Store) ListTheaters(ctx context.Context) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT theater FROM watch_history WHERE theater != ''
		GROUP BY theater ORDER BY COUNT(*) DESC, theater`)
	if err != nil {
		return nil, fmt.Errorf("list theaters: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// ListWatchHistory returns plays for a movie, newest first (unknown dates
// last). When the movie is marked watched in watch_status but has no history
// rows (e.g. Trakt sync only), a synthetic play with id=0 and source="status"
// is returned so the UI can still edit or remove it.
func (s *Store) ListWatchHistory(ctx context.Context, movieID int64) ([]model.WatchPlay, error) {
	if err := s.adoptTraktRecords(ctx); err != nil {
		return nil, err
	}
	out, err := queryPlays(ctx, s.DB, `h.movie_id = ?`, movieID)
	if err != nil || len(out) > 0 {
		return out, err
	}

	ws, err := s.GetWatchStatus(ctx, movieID)
	if err != nil {
		return nil, err
	}
	if ws != nil && ws.Status == "watched" {
		p := undetailedPlay(ws.LastPlayedAt, "status")
		p.MovieID = movieID
		out = append(out, p)
	}
	return out, nil
}

// DeleteWatch removes one play. playID 0 means "most recent" (or the
// synthetic status-only row). After deletion, watch_status is resynced from
// remaining history or cleared when none remain.
func (s *Store) DeleteWatch(ctx context.Context, movieID, playID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var n int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM watch_history WHERE movie_id = ?`, movieID).Scan(&n); err != nil {
		return err
	}

	if n == 0 {
		// Status-only watched (Trakt): clearing removes the summary row.
		res, err := tx.ExecContext(ctx, `DELETE FROM watch_status WHERE movie_id = ?`, movieID)
		if err != nil {
			return err
		}
		aff, _ := res.RowsAffected()
		if aff == 0 {
			return ErrNotFound
		}
		return tx.Commit()
	}

	if playID > 0 {
		res, err := tx.ExecContext(ctx,
			`DELETE FROM watch_history WHERE id = ? AND movie_id = ?`, playID, movieID)
		if err != nil {
			return err
		}
		aff, _ := res.RowsAffected()
		if aff == 0 {
			return ErrNotFound
		}
	} else {
		// The latest viewing, as listed first by ListWatchHistory.
		res, err := tx.ExecContext(ctx, `
			DELETE FROM watch_history
			WHERE id = (
				SELECT h.id FROM watch_history h
				WHERE h.movie_id = ?
				ORDER BY `+playOrder+`
				LIMIT 1
			)`, movieID)
		if err != nil {
			return err
		}
		aff, _ := res.RowsAffected()
		if aff == 0 {
			return ErrNotFound
		}
	}

	if err := resyncWatchStatus(ctx, tx, movieID); err != nil {
		return err
	}
	return tx.Commit()
}

// WatchedMovieIDs returns the set of movie ids currently marked watched.
func (s *Store) WatchedMovieIDs(ctx context.Context) (map[int64]bool, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT movie_id FROM watch_status WHERE status = 'watched'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]bool)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// GetWatchStatus returns the summary row for a movie, or nil when absent.
func (s *Store) GetWatchStatus(ctx context.Context, movieID int64) (*model.WatchStatus, error) {
	var ws model.WatchStatus
	err := s.DB.QueryRowContext(ctx, `
		SELECT movie_id, status, progress, last_played_at, rating, updated_at
		FROM watch_status WHERE movie_id = ?`, movieID).
		Scan(&ws.MovieID, &ws.Status, &ws.Progress, &ws.LastPlayedAt, &ws.Rating, &ws.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ws, nil
}

func upsertWatchedStatus(ctx context.Context, tx *sql.Tx, movieID, watchedAt, now int64) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO watch_status (movie_id, status, progress, last_played_at, rating, updated_at)
		VALUES (?, 'watched', 0, ?, 0, ?)
		ON CONFLICT(movie_id) DO UPDATE SET
			status = 'watched',
			last_played_at = MAX(watch_status.last_played_at, excluded.last_played_at),
			updated_at = excluded.updated_at`, movieID, watchedAt, now)
	if err != nil {
		return fmt.Errorf("upsert watch status: %w", err)
	}
	return nil
}

// resyncWatchStatus sets watch_status from the movie's history rows, or
// deletes it when the movie has none left. last_played_at is assigned
// absolutely (it may move backwards when a play is edited or removed); 0 when
// no viewing has a known date.
func resyncWatchStatus(ctx context.Context, tx *sql.Tx, movieID int64) error {
	var n int
	var lastAt int64
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(MAX(NULLIF(watched_at, 0)), 0)
		FROM watch_history WHERE movie_id = ?`, movieID).Scan(&n, &lastAt)
	if err != nil {
		return err
	}
	if n == 0 {
		_, err := tx.ExecContext(ctx, `DELETE FROM watch_status WHERE movie_id = ?`, movieID)
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO watch_status (movie_id, status, progress, last_played_at, rating, updated_at)
		VALUES (?, 'watched', 0, ?, 0, ?)
		ON CONFLICT(movie_id) DO UPDATE SET
			status = 'watched',
			last_played_at = excluded.last_played_at,
			updated_at = excluded.updated_at`, movieID, lastAt, time.Now().Unix())
	return err
}
