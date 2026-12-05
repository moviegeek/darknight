// Package traktimport loads a trakt.tv account export (the zip from
// trakt.tv/settings/data, or its unpacked folder) into the library - the
// offline counterpart of traktsync for when the API isn't available.
//
// Two parts of the export are used:
//
//   - watched-movies-*.json: one entry per watched film (plays + last watch
//     time), same shape as /users/me/watched/movies. It replaces the
//     trakt_watched mirror that the history page reads, so every film shows
//     up whether or not the library has it.
//   - watched-history-*.json: one entry per viewing, with exact timestamps.
//     Viewings of films in the library become source='trakt' watch_history
//     rows, so their detail pages list each play.
//
// Re-importing a newer export is safe: both parts are full snapshots and
// replace what an earlier import wrote. Manual plays are never touched.
package traktimport

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/moviegeek/darknight/internal/store"
	"github.com/moviegeek/darknight/internal/trakt"
)

// Export is the movie data of one Trakt export.
type Export struct {
	Watched []trakt.WatchedMovie
	Plays   []Play
}

// Play is one movie viewing from watched-history-*.json.
type Play struct {
	WatchedAt time.Time
	Movie     trakt.Movie
}

type historyEntry struct {
	WatchedAt time.Time    `json:"watched_at"`
	Type      string       `json:"type"`
	Movie     *trakt.Movie `json:"movie"`
}

// Load reads an export zip or a folder holding the unpacked files.
func Load(src string) (*Export, error) {
	fi, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	files := map[string]func() (io.ReadCloser, error){}
	if fi.IsDir() {
		entries, err := os.ReadDir(src)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			p := filepath.Join(src, e.Name())
			files[e.Name()] = func() (io.ReadCloser, error) { return os.Open(p) }
		}
	} else {
		zr, err := zip.OpenReader(src)
		if err != nil {
			return nil, fmt.Errorf("open export zip: %w", err)
		}
		defer zr.Close()
		for _, f := range zr.File {
			files[path.Base(f.Name)] = f.Open
		}
	}
	return load(files)
}

func load(files map[string]func() (io.ReadCloser, error)) (*Export, error) {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)

	ex := &Export{}
	var sawWatched, sawHistory bool
	for _, n := range names {
		switch {
		case strings.HasPrefix(n, "watched-movies") && strings.HasSuffix(n, ".json"):
			sawWatched = true
			var page []trakt.WatchedMovie
			if err := decode(files[n], &page); err != nil {
				return nil, fmt.Errorf("%s: %w", n, err)
			}
			ex.Watched = append(ex.Watched, page...)
		case strings.HasPrefix(n, "watched-history") && strings.HasSuffix(n, ".json"):
			sawHistory = true
			var page []historyEntry
			if err := decode(files[n], &page); err != nil {
				return nil, fmt.Errorf("%s: %w", n, err)
			}
			for _, e := range page {
				if e.Type == "movie" && e.Movie != nil {
					ex.Plays = append(ex.Plays, Play{WatchedAt: e.WatchedAt, Movie: *e.Movie})
				}
			}
		}
	}
	if !sawWatched && !sawHistory {
		return nil, fmt.Errorf("no watched-movies-*.json or watched-history-*.json found - is this a Trakt export?")
	}
	if !sawWatched {
		// older/partial export: rebuild the per-film summary from the plays
		ex.Watched = summarize(ex.Plays)
	}
	return ex, nil
}

func decode(open func() (io.ReadCloser, error), v any) error {
	r, err := open()
	if err != nil {
		return err
	}
	defer r.Close()
	return json.NewDecoder(r).Decode(v)
}

func summarize(plays []Play) []trakt.WatchedMovie {
	by := map[int64]*trakt.WatchedMovie{}
	var order []int64
	for _, p := range plays {
		w := by[p.Movie.IDs.Trakt]
		if w == nil {
			w = &trakt.WatchedMovie{Movie: p.Movie}
			by[p.Movie.IDs.Trakt] = w
			order = append(order, p.Movie.IDs.Trakt)
		}
		w.Plays++
		if p.WatchedAt.After(w.LastWatchedAt) {
			w.LastWatchedAt = p.WatchedAt
		}
	}
	out := make([]trakt.WatchedMovie, 0, len(order))
	for _, id := range order {
		out = append(out, *by[id])
	}
	return out
}

// Result summarizes an import (or, with DryRun, what an import would do).
type Result struct {
	Films           int // watched films in the export
	FilmsInIndex    int // ... matched to a local movie
	FilmsNotInIndex int // ... known only from Trakt
	Plays           int // movie viewings in the export
	PlaysMatched    int // ... of films in the index
	Written         *store.TraktPlaysResult
	UnmatchedSample []string // titles of a few films not in the index
}

// Import writes the export into the store. With dryRun it only computes the
// Result.
func Import(ctx context.Context, st *store.Store, ex *Export, dryRun bool) (*Result, error) {
	byTMDB, byIMDB, err := st.MovieIDByExternalID(ctx)
	if err != nil {
		return nil, err
	}
	match := func(m *trakt.Movie) int64 {
		if m.IDs.TMDB != 0 {
			if id := byTMDB[m.IDs.TMDB]; id != 0 {
				return id
			}
		}
		if m.IDs.IMDB != "" {
			return byIMDB[strings.ToLower(m.IDs.IMDB)]
		}
		return 0
	}

	res := &Result{Films: len(ex.Watched), Plays: len(ex.Plays)}
	mirror := make([]store.TraktWatched, 0, len(ex.Watched))
	// fallback: one play per matched film at its last watch time, used only
	// when the history part has no viewing of that film
	var fallback, plays []store.TraktPlay
	for i := range ex.Watched {
		w := &ex.Watched[i]
		if id := match(&w.Movie); id != 0 {
			res.FilmsInIndex++
			// films whose plays are missing from the history part still get
			// marked watched via a single play at their last watch time
			fallback = append(fallback, store.TraktPlay{MovieID: id, WatchedAt: w.LastWatchedUnix()})
		} else {
			res.FilmsNotInIndex++
			if len(res.UnmatchedSample) < 10 {
				res.UnmatchedSample = append(res.UnmatchedSample, fmt.Sprintf("%s (%d)", w.Movie.Title, w.Movie.Year))
			}
		}
		mirror = append(mirror, store.TraktWatched{
			TraktID:       w.Movie.IDs.Trakt,
			TMDBID:        w.Movie.IDs.TMDB,
			IMDBID:        w.Movie.IDs.IMDB,
			Slug:          w.Movie.IDs.Slug,
			Title:         w.Movie.Title,
			Year:          w.Movie.Year,
			Plays:         w.Plays,
			LastWatchedAt: w.LastWatchedUnix(),
		})
	}
	for i := range ex.Plays {
		p := &ex.Plays[i]
		if id := match(&p.Movie); id != 0 && !p.WatchedAt.IsZero() {
			res.PlaysMatched++
			plays = append(plays, store.TraktPlay{MovieID: id, WatchedAt: p.WatchedAt.Unix()})
		}
	}
	covered := make(map[int64]bool, len(plays))
	for _, p := range plays {
		covered[p.MovieID] = true
	}
	for _, p := range fallback {
		if !covered[p.MovieID] {
			plays = append(plays, p)
		}
	}
	if dryRun {
		return res, nil
	}

	if err := st.ReplaceTraktWatched(ctx, mirror); err != nil {
		return nil, err
	}
	written, err := st.ReplaceTraktPlays(ctx, plays)
	if err != nil {
		return nil, err
	}
	res.Written = written
	return res, nil
}
