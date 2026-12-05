package traktsync

import (
	"context"
	"testing"
	"time"

	"github.com/moviegeek/darknight/internal/model"
	"github.com/moviegeek/darknight/internal/store"
	"github.com/moviegeek/darknight/internal/trakt"
)

type fakeMeta struct{ calls []int64 }

func (f *fakeMeta) LookupTraktMeta(_ context.Context, tmdbID int64, _, title string, _ int) (*store.TraktWatchedMeta, error) {
	f.calls = append(f.calls, tmdbID)
	if tmdbID == 0 {
		return nil, nil // no TMDB match
	}
	return &store.TraktWatchedMeta{PosterPath: "/" + title + ".jpg"}, nil
}

func TestSyncMirrorsFullWatchedList(t *testing.T) {
	now := time.Now()
	f := newFakeTrakt(t, []trakt.WatchedMovie{
		{Plays: 3, LastWatchedAt: now, Movie: trakt.Movie{Title: "Owned", IDs: trakt.IDs{Trakt: 1, TMDB: 101}}},
		{Plays: 1, LastWatchedAt: now, Movie: trakt.Movie{Title: "Elsewhere", IDs: trakt.IDs{Trakt: 2, TMDB: 202}}},
		{Plays: 1, LastWatchedAt: now, Movie: trakt.Movie{Title: "Obscure", IDs: trakt.IDs{Trakt: 3}}},
	}, "2024-05-01T09:00:00Z")
	syncer := newSyncer(t, f)
	meta := &fakeMeta{}
	syncer.Meta = meta
	ctx := context.Background()
	seed(t, syncer, model.Movie{Title: "Owned", TMDBID: 101})

	if _, err := syncer.BeginConnect(ctx); err != nil {
		t.Fatal(err)
	}
	f.granted.Store(true)
	if err := syncer.PollConnect(ctx); err != nil {
		t.Fatal(err)
	}
	syncer.Meta = nil // keep the background pass out of the way; run it inline below
	if _, err := syncer.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	tws, err := syncer.Store.ListTraktWatched(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tws) != 3 {
		t.Fatalf("mirror has %d rows, want 3", len(tws))
	}

	syncer.Meta = meta
	n, err := syncer.EnrichHistory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// the owned film uses local metadata; only the two others are looked up
	if n != 2 || len(meta.calls) != 2 {
		t.Fatalf("looked up %d (%v), want 2", n, meta.calls)
	}
	if n, _ := syncer.EnrichHistory(ctx); n != 0 {
		t.Fatalf("second pass looked up %d, want 0 (no-match rows are remembered)", n)
	}

	hist, err := syncer.Store.ListHistory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 3 {
		t.Fatalf("history has %d entries, want 3", len(hist))
	}
}
