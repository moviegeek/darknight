package store_test

import (
	"context"
	"testing"

	"github.com/moviegeek/darknight/internal/model"
	"github.com/moviegeek/darknight/internal/store"
)

func TestListHistoryMergesLocalAndTrakt(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// A: in library (has a file), watched locally twice, also on Trakt (by tmdb)
	a := seedMovie(t, s, model.Movie{Title: "Alien", TMDBID: 348, Year: 1979})
	if _, err := s.DB.Exec(`INSERT INTO libraries (id, name, root_path) VALUES (1, 'lib', '/m')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO movie_files (movie_id, library_id, dir_path) VALUES (?, 1, '/m/alien')`, a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddWatch(ctx, a, store.WatchInput{WatchedAt: 1000, HasTime: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddWatch(ctx, a, store.WatchInput{WatchedAt: 2000, HasTime: false}); err != nil {
		t.Fatal(err)
	}
	// B: indexed without files, only Trakt knows it's watched (matched by imdb)
	b := seedMovie(t, s, model.Movie{Title: "Heat", IMDBID: "tt0113277", Year: 1995})
	// C: not indexed, Trakt only

	err := s.ReplaceTraktWatched(ctx, []store.TraktWatched{
		{TraktID: 1, TMDBID: 348, Title: "Alien", Plays: 5, LastWatchedAt: 1500},
		{TraktID: 2, IMDBID: "TT0113277", Title: "Heat", Plays: 1, LastWatchedAt: 3000},
		{TraktID: 3, TMDBID: 603, Title: "The Matrix", Year: 1999, Plays: 2, LastWatchedAt: 4000},
	})
	if err != nil {
		t.Fatal(err)
	}

	hist, err := s.ListHistory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 3 {
		t.Fatalf("want 3 entries, got %d", len(hist))
	}
	got := map[string]store.HistoryEntry{}
	for _, e := range hist {
		switch {
		case e.Movie != nil && e.Movie.ID == a:
			got["a"] = e
		case e.Movie != nil && e.Movie.ID == b:
			got["b"] = e
		case e.Movie == nil && e.Trakt != nil && e.Trakt.TraktID == 3:
			got["c"] = e
		}
	}
	if e := got["a"]; e.FileCount != 1 || e.Plays != 5 || e.LastWatchedAt != 2000 || e.Trakt == nil {
		t.Errorf("A merged wrong: files=%d plays=%d last=%d trakt=%v", e.FileCount, e.Plays, e.LastWatchedAt, e.Trakt != nil)
	}
	if e := got["b"]; e.Movie == nil || e.FileCount != 0 || e.LastWatchedAt != 3000 {
		t.Errorf("B wrong: %+v", e)
	}
	if e := got["c"]; e.Trakt == nil || e.Plays != 2 || e.LastWatchedAt != 4000 {
		t.Errorf("C wrong: %+v", e)
	}

	// only C needs a TMDB lookup (A and B match local movies)
	todo, err := s.ListTraktWatchedToEnrich(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(todo) != 1 || todo[0].TraktID != 3 {
		t.Fatalf("enrich todo = %+v", todo)
	}
	if err := s.SaveTraktWatchedMeta(ctx, 3, store.TraktWatchedMeta{PosterPath: "/p.jpg", TitleZh: "黑客帝国"}); err != nil {
		t.Fatal(err)
	}
	if todo, _ = s.ListTraktWatchedToEnrich(ctx, 0); len(todo) != 0 {
		t.Fatalf("enriched row still pending: %+v", todo)
	}

	// a re-sync drops entries gone from Trakt and keeps metadata of the rest
	if err := s.ReplaceTraktWatched(ctx, []store.TraktWatched{
		{TraktID: 3, TMDBID: 603, Title: "The Matrix", Year: 1999, Plays: 3, LastWatchedAt: 5000},
	}); err != nil {
		t.Fatal(err)
	}
	tws, err := s.ListTraktWatched(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tws) != 1 || tws[0].Plays != 3 || tws[0].PosterPath != "/p.jpg" || tws[0].EnrichedAt == 0 {
		t.Fatalf("after resync: %+v", tws)
	}
}
