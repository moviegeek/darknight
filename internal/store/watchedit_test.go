package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/moviegeek/darknight/internal/model"
	"github.com/moviegeek/darknight/internal/store"
)

func local(y int, m time.Month, d, h int) int64 {
	return time.Date(y, m, d, h, 0, 0, 0, time.Local).Unix()
}

func TestWatchPrecisionSortsAsPeriodEnd(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	id := seedMovie(t, s, model.Movie{Title: "Often", TMDBID: 1})

	for _, in := range []store.WatchInput{
		{Precision: "unknown"},
		{WatchedAt: local(1965, 3, 2, 0)}, // pre-1970: negative, still a known date
		{Precision: "quarter", Period: "2023-Q2"},
		{WatchedAt: local(2023, 6, 30, 20), HasTime: true},
		{WatchedAt: local(2023, 7, 1, 0)},
		{Precision: "month", Period: "2023-02"},
		{Precision: "year", Period: "2023"},
	} {
		if _, err := s.AddWatch(ctx, id, in); err != nil {
			t.Fatalf("add %+v: %v", in, err)
		}
	}
	plays, err := s.ListWatchHistory(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range plays {
		got = append(got, p.Precision+p.Period)
	}
	want := []string{"year2023", "day", "quarter2023-Q2", "day", "month2023-02", "day", "unknown"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
	if plays[2].WatchedAt != local(2023, 7, 1, 0)-1 || plays[4].WatchedAt != local(2023, 3, 1, 0)-1 {
		t.Fatalf("period ends wrong: %+v", plays)
	}
	if plays[6].WatchedAt != 0 {
		t.Fatalf("unknown watched_at = %d", plays[6].WatchedAt)
	}
}

func TestWatchInputRejected(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	id := seedMovie(t, s, model.Movie{Title: "Strict", TMDBID: 1})
	for _, in := range []store.WatchInput{
		{},
		{Precision: "month", Period: "2023-13"},
		{Precision: "month", Period: "2023"},
		{Precision: "quarter", Period: "2023-Q5"},
		{Precision: "year", Period: ""},
		{Precision: "decade", Period: "202"},
		{Precision: "unknown", Location: "plane"},
	} {
		if _, err := s.AddWatch(ctx, id, in); !errors.Is(err, store.ErrInvalidWatch) {
			t.Errorf("%+v: err = %v, want ErrInvalidWatch", in, err)
		}
	}
	if ws, _ := s.GetWatchStatus(ctx, id); ws != nil {
		t.Fatalf("rejected input marked the movie watched: %+v", ws)
	}
}

func TestLocationAndTheaters(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	id := seedMovie(t, s, model.Movie{Title: "Out", TMDBID: 1})
	add := func(loc, theater string) *model.WatchPlay {
		t.Helper()
		p, err := s.AddWatch(ctx, id, store.WatchInput{Precision: "unknown", Location: loc, Theater: theater})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	add("theater", "Toho Shinjuku")
	add("theater", "  IMAX   Ikebukuro ")
	add("theater", "IMAX Ikebukuro")
	add("theater", "")
	if p := add("home", "ignored"); p.Theater != "" {
		t.Fatalf("home kept a theater name: %+v", p)
	}
	names, err := s.ListTheaters(ctx)
	if err != nil || len(names) != 2 || names[0] != "IMAX Ikebukuro" {
		t.Fatalf("theaters = %v err=%v", names, err)
	}
}

// Editing a Trakt-imported record must survive a re-import, without the
// original viewing coming back as a second record.
func TestEditedTraktPlaySurvivesReimport(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	id := seedMovie(t, s, model.Movie{Title: "Imported", TMDBID: 7})
	t1, t2 := local(2020, 1, 5, 21), local(2022, 1, 5, 21)
	snapshot := []store.TraktPlay{{MovieID: id, WatchedAt: t1}, {MovieID: id, WatchedAt: t2}}
	mirror := []store.TraktWatched{{TraktID: 70, TMDBID: 7, Title: "Imported", Plays: 2, LastWatchedAt: t2}}
	if err := s.ReplaceTraktWatched(ctx, mirror); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReplaceTraktPlays(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	plays, _ := s.ListWatchHistory(ctx, id)
	film := store.WatchedFilm{MovieID: id}
	edit := store.WatchInput{Precision: "year", Period: "2015", Location: "home"}
	if _, err := s.UpdateWatch(ctx, film, plays[0].ID, edit); err != nil {
		t.Fatal(err)
	}

	check := func(when string) {
		t.Helper()
		plays, _ := s.ListWatchHistory(ctx, id)
		if len(plays) != 2 || plays[0].WatchedAt != t1 || plays[1].Period != "2015" || plays[1].Location != "home" {
			t.Fatalf("%s: %+v", when, plays)
		}
		hist, err := s.ListHistory(ctx)
		if err != nil || len(hist) != 1 || hist[0].LastWatchedAt != t1 || hist[0].Plays != 2 || hist[0].Latest.ID == 0 {
			t.Fatalf("%s: history %+v err=%v", when, hist, err)
		}
		if ws, _ := s.GetWatchStatus(ctx, id); ws.LastPlayedAt != t1 {
			t.Fatalf("%s: last_played_at = %d, want %d", when, ws.LastPlayedAt, t1)
		}
	}
	check("after edit")

	res, err := s.ReplaceTraktPlays(ctx, snapshot)
	if err != nil || res.KeptEdited != 1 || res.Inserted != 1 {
		t.Fatalf("reimport: %+v err=%v", res, err)
	}
	check("after reimport")

	// the API sync reports the original time too
	if err := s.MarkWatched(ctx, []store.WatchedMark{{MovieID: id, LastPlayedAt: t2}}); err != nil {
		t.Fatal(err)
	}
	check("after sync")

	// editing again keeps the first (Trakt's) timestamp
	if _, err := s.UpdateWatch(ctx, film, plays[0].ID, edit); err != nil {
		t.Fatal(err)
	}
	if res, _ := s.ReplaceTraktPlays(ctx, snapshot); res.KeptEdited != 1 {
		t.Fatalf("second edit lost the Trakt time: %+v", res)
	}
	check("after second edit")
}

// A film known only from Trakt can be edited; the record follows the film
// when it later joins the library.
func TestEditFilmNotInLibrary(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	at := local(2019, 5, 1, 20)
	mirror := []store.TraktWatched{{TraktID: 50, TMDBID: 5, Title: "Elsewhere", Plays: 1, LastWatchedAt: at}}
	if err := s.ReplaceTraktWatched(ctx, mirror); err != nil {
		t.Fatal(err)
	}
	film := store.WatchedFilm{TraktID: 50}
	one := func(when string) store.HistoryEntry {
		t.Helper()
		hist, err := s.ListHistory(ctx)
		if err != nil || len(hist) != 1 {
			t.Fatalf("%s: %+v err=%v", when, hist, err)
		}
		return hist[0]
	}
	if e := one("before"); e.Latest.ID != 0 || e.Latest.WatchedAt != at {
		t.Fatalf("before: %+v", e.Latest)
	}

	p, err := s.UpdateWatch(ctx, film, 0, store.WatchInput{Precision: "unknown", Location: "theater", Theater: "Rex"})
	if err != nil {
		t.Fatal(err)
	}
	// a double submit must not add a second record
	if again, err := s.UpdateWatch(ctx, film, 0, store.WatchInput{Precision: "unknown", Location: "theater", Theater: "Rex"}); err != nil || again.ID != p.ID {
		t.Fatalf("double submit: %+v err=%v", again, err)
	}
	if e := one("edited"); e.Latest.ID != p.ID || e.LastWatchedAt != 0 || e.Plays != 1 || e.Latest.Theater != "Rex" {
		t.Fatalf("edited: %+v", e)
	}

	// gone from Trakt: the edited film stays listed
	if err := s.ReplaceTraktWatched(ctx, nil); err != nil {
		t.Fatal(err)
	}
	one("dropped by trakt")

	id := seedMovie(t, s, model.Movie{Title: "Elsewhere", TMDBID: 5})
	if e := one("in library"); e.Movie == nil || e.Movie.ID != id || e.Latest.ID != p.ID || e.Latest.Theater != "Rex" {
		t.Fatalf("in library: %+v", e)
	}
	if plays, _ := s.ListWatchHistory(ctx, id); len(plays) != 1 || plays[0].ID != p.ID {
		t.Fatalf("adopted plays: %+v", plays)
	}
	if _, err := s.UpdateWatch(ctx, store.WatchedFilm{TraktID: 99}, 0, store.WatchInput{Precision: "unknown"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown film: %v", err)
	}
}

// Adding a viewing to a status-only (synced) movie keeps the synced one.
func TestAddWatchKeepsStatusOnlyViewing(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	id := seedMovie(t, s, model.Movie{Title: "Synced", TMDBID: 1})
	synced := local(2021, 4, 1, 20)
	if err := s.MarkWatched(ctx, []store.WatchedMark{{MovieID: id, LastPlayedAt: synced}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddWatch(ctx, id, store.WatchInput{Precision: "year", Period: "2010"}); err != nil {
		t.Fatal(err)
	}
	plays, _ := s.ListWatchHistory(ctx, id)
	if len(plays) != 2 || plays[0].WatchedAt != synced || plays[0].ID == 0 {
		t.Fatalf("plays = %+v", plays)
	}
}

// Viewings of films outside the library: one Trakt knows, and one it doesn't
// until a later import lists it.
func TestAddWatchForFilmsOutsideLibrary(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	old := local(2011, 12, 7, 11)
	known := store.TraktWatched{TraktID: 515, TMDBID: 639, Title: "When Harry Met Sally...", Plays: 1, LastWatchedAt: old}
	if err := s.ReplaceTraktWatched(ctx, []store.TraktWatched{known}); err != nil {
		t.Fatal(err)
	}
	cinema := store.WatchInput{WatchedAt: local(2026, 10, 31, 10), HasTime: true, Location: "theater", Theater: "Rex"}

	film, err := s.WatchedFilmByTMDB(ctx, 639, "ignored", 0)
	if err != nil || film.TraktID != 515 {
		t.Fatalf("known film = %+v err=%v", film, err)
	}
	if _, err := s.AddFilmWatch(ctx, film, cinema); err != nil {
		t.Fatal(err)
	}
	newFilm, err := s.WatchedFilmByTMDB(ctx, 14784, "The Fall", 2006)
	if err != nil || newFilm.TraktID != -14784 {
		t.Fatalf("new film = %+v err=%v", newFilm, err)
	}
	if again, _ := s.WatchedFilmByTMDB(ctx, 14784, "The Fall", 2006); again != newFilm {
		t.Fatalf("second lookup = %+v", again)
	}
	if _, err := s.AddFilmWatch(ctx, newFilm, cinema); err != nil {
		t.Fatal(err)
	}

	check := func(when string, wantFall int64) {
		t.Helper()
		hist, err := s.ListHistory(ctx)
		if err != nil || len(hist) != 2 {
			t.Fatalf("%s: %+v err=%v", when, hist, err)
		}
		for _, e := range hist {
			switch e.Trakt.TMDBID {
			case 639:
				if e.Plays != 2 || e.Latest.Theater != "Rex" {
					t.Errorf("%s: harry %+v", when, e)
				}
			case 14784:
				if e.Trakt.TraktID != wantFall || e.Plays != 1 || e.Latest.Theater != "Rex" {
					t.Errorf("%s: fall %+v", when, e)
				}
			}
		}
	}
	check("added", -14784)
	if todo, _ := s.ListTraktWatchedToEnrich(ctx, 0); len(todo) != 2 {
		t.Fatalf("local row not queued for TMDB lookup: %+v", todo)
	}

	// an import that doesn't list The Fall keeps it; one that does takes over
	if err := s.ReplaceTraktWatched(ctx, []store.TraktWatched{known}); err != nil {
		t.Fatal(err)
	}
	check("import without it", -14784)
	fall := store.TraktWatched{TraktID: 7000, TMDBID: 14784, Title: "The Fall", Plays: 1, LastWatchedAt: local(2026, 10, 31, 13)}
	if err := s.ReplaceTraktWatched(ctx, []store.TraktWatched{known, fall}); err != nil {
		t.Fatal(err)
	}
	check("import with it", 7000)
}

// The seat goes with a theater viewing only.
func TestWatchSeat(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	id := seedMovie(t, s, model.Movie{Title: "Seat", TMDBID: 1})
	p, err := s.AddWatch(ctx, id, store.WatchInput{WatchedAt: local(2026, 7, 12, 13), HasTime: true,
		Location: "theater", Theater: "Hibiya", Screen: " Screen  5 ", Seat: "  G-11  "})
	if err != nil || p.Seat != "G-11" || p.Screen != "Screen 5" {
		t.Fatalf("add: %+v err=%v", p, err)
	}
	plays, err := s.ListWatchHistory(ctx, id)
	if err != nil || len(plays) != 1 || plays[0].Seat != "G-11" {
		t.Fatalf("list: %+v err=%v", plays, err)
	}
	p, err = s.UpdateWatch(ctx, store.WatchedFilm{MovieID: id}, p.ID,
		store.WatchInput{WatchedAt: p.WatchedAt, HasTime: true, Location: "home", Seat: "G-11"})
	if err != nil || p.Seat != "" || p.Screen != "" {
		t.Fatalf("home keeps no seat: %+v err=%v", p, err)
	}
	if _, err := s.AddWatch(ctx, id, store.WatchInput{Location: "theater", Seat: strings.Repeat("x", 51)}); err == nil {
		t.Fatal("overlong seat accepted")
	}
}

// People defaults to 1 (alone), keeps a count for any location, and must be
// 1 to 99.
func TestWatchPeople(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	id := seedMovie(t, s, model.Movie{Title: "Friends", TMDBID: 1})
	p, err := s.AddWatch(ctx, id, store.WatchInput{WatchedAt: local(2026, 7, 12, 13), HasTime: true})
	if err != nil || p.People != 1 {
		t.Fatalf("default: %+v err=%v", p, err)
	}
	p, err = s.UpdateWatch(ctx, store.WatchedFilm{MovieID: id}, p.ID,
		store.WatchInput{WatchedAt: p.WatchedAt, HasTime: true, Location: "theater", Seat: "G-11, G-12", People: 2})
	if err != nil || p.People != 2 {
		t.Fatalf("theater with a friend: %+v err=%v", p, err)
	}
	plays, err := s.ListWatchHistory(ctx, id)
	if err != nil || len(plays) != 1 || plays[0].People != 2 {
		t.Fatalf("stored: %+v err=%v", plays, err)
	}
	p, err = s.UpdateWatch(ctx, store.WatchedFilm{MovieID: id}, p.ID,
		store.WatchInput{WatchedAt: p.WatchedAt, HasTime: true, Location: "home", People: 3})
	if err != nil || p.People != 3 {
		t.Fatalf("home with friends: %+v err=%v", p, err)
	}
	for _, n := range []int{-1, 100} {
		if _, err := s.AddWatch(ctx, id, store.WatchInput{WatchedAt: p.WatchedAt, People: n}); err == nil {
			t.Errorf("people %d accepted", n)
		}
	}
	h, err := s.ListHistory(ctx)
	if err != nil || len(h) != 1 || !h[0].WithFriends {
		t.Fatalf("history: %+v err=%v", h, err)
	}
}
