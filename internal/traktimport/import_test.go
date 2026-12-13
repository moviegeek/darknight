package traktimport

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/moviegeek/darknight/internal/model"
	"github.com/moviegeek/darknight/internal/store"
)

const watchedJSON = `[
 {"last_watched_at":"2026-09-26T13:53:00.000Z","plays":2,"total_count":3,
  "movie":{"title":"Owned","year":2020,"ids":{"trakt":1,"slug":"owned-2020","tmdb":101,"imdb":"tt1","plex":{"guid":"x","slug":"y"}}}},
 {"last_watched_at":"2026-08-01T10:00:00.000Z","plays":1,
  "movie":{"title":"Not Owned","year":2021,"ids":{"trakt":2,"slug":"not-owned-2021","tmdb":202}}},
 {"last_watched_at":"2026-07-01T10:00:00.000Z","plays":1,
  "movie":{"title":"Owned No History","year":2019,"ids":{"trakt":3,"tmdb":303}}}
]`

const historyJSON = `[
 {"id":11,"watched_at":"2026-09-26T13:53:00.000Z","action":"watch","type":"movie",
  "movie":{"title":"Owned","year":2020,"ids":{"trakt":1,"tmdb":101}}},
 {"id":12,"watched_at":"2025-01-02T20:00:00.000Z","action":"scrobble","type":"movie",
  "movie":{"title":"Owned","year":2020,"ids":{"trakt":1,"tmdb":101}}},
 {"id":13,"watched_at":"2026-08-01T10:00:00.000Z","action":"watch","type":"movie",
  "movie":{"title":"Not Owned","year":2021,"ids":{"trakt":2,"tmdb":202}}},
 {"id":14,"watched_at":"2026-08-02T10:00:00.000Z","action":"watch","type":"episode",
  "episode":{"title":"Pilot"}}
]`

func TestImportExportFolder(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("watched-movies-1.json", watchedJSON)
	write("watched-history-1.json", historyJSON)
	write("user-profile.json", `{}`)

	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, m := range []model.Movie{{Title: "Owned", TMDBID: 101}, {Title: "Owned No History", TMDBID: 303}} {
		if err := st.UpsertMovieSeed(ctx, &m); err != nil {
			t.Fatal(err)
		}
	}
	var owned int64
	_ = st.DB.QueryRow(`SELECT id FROM movies WHERE tmdb_id = 101`).Scan(&owned)

	ex, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ex.Watched) != 3 || len(ex.Plays) != 3 {
		t.Fatalf("loaded %d films / %d plays, want 3 / 3", len(ex.Watched), len(ex.Plays))
	}

	dry, err := Import(ctx, st, ex, true)
	if err != nil {
		t.Fatal(err)
	}
	if dry.FilmsInIndex != 2 || dry.FilmsNotInIndex != 1 || dry.PlaysMatched != 2 || dry.Written != nil {
		t.Fatalf("dry run: %+v", dry)
	}
	if tws, _ := st.ListTraktWatched(ctx); len(tws) != 0 {
		t.Fatal("dry run wrote trakt_watched")
	}

	// a manual play of the same viewing must not be duplicated
	if _, err := st.AddWatch(ctx, owned, store.WatchInput{WatchedAt: 1735848000 + 3600, HasTime: true}); err != nil { // 2025-01-02T21:00Z
		t.Fatal(err)
	}

	for run := 0; run < 2; run++ { // re-import is idempotent
		res, err := Import(ctx, st, ex, false)
		if err != nil {
			t.Fatal(err)
		}
		w := res.Written
		// Owned: 2 history plays (1 covered by the manual one); Owned No
		// History: 1 fallback play at its last watch time
		if w.Inserted != 2 || w.SkippedManual != 1 || w.Movies != 2 {
			t.Fatalf("run %d written: %+v", run, w)
		}
	}

	plays, err := st.ListWatchHistory(ctx, owned)
	if err != nil {
		t.Fatal(err)
	}
	if len(plays) != 2 {
		t.Fatalf("owned plays = %+v, want manual + 1 trakt", plays)
	}
	hist, err := st.ListHistory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 3 {
		t.Fatalf("history has %d films, want 3", len(hist))
	}
	for _, e := range hist {
		if e.Movie != nil && e.Movie.ID == owned && e.LastWatchedAt != 1790430780 {
			t.Errorf("owned last watched = %d", e.LastWatchedAt)
		}
	}
}
