package store

import (
	"context"
	"path/filepath"
	"testing"
)

// Migration 014 rebuilds watch_history; every existing row must come through
// unchanged, as an exact date.
func TestMigration014KeepsRecords(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	// put the table back to its migration-012 shape with some old rows
	if _, err := s.DB.ExecContext(ctx, `
		DROP TABLE watch_history;
		CREATE TABLE watch_history (
			id INTEGER PRIMARY KEY, movie_id INTEGER NOT NULL, watched_at INTEGER NOT NULL,
			has_time INTEGER NOT NULL DEFAULT 0, source TEXT NOT NULL DEFAULT 'manual',
			created_at INTEGER NOT NULL DEFAULT 0);
		INSERT INTO watch_history VALUES (3, 10, 1700000000, 1, 'trakt', 5), (9, 11, -494938800, 0, 'manual', 6);
		DELETE FROM schema_migrations WHERE version IN ('014_watch_details.sql', '016_watch_seat.sql', '017_watch_screen.sql', '018_watch_people.sql')`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	if s, err = Open(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	plays, err := queryPlays(ctx, s.DB, `1 = 1`)
	if err != nil || len(plays) != 2 {
		t.Fatalf("plays = %+v err=%v", plays, err)
	}
	a, b := plays[0], plays[1]
	if a.ID != 3 || a.MovieID != 10 || a.WatchedAt != 1700000000 || !a.HasTime || a.Source != "trakt" || a.CreatedAt != 5 ||
		a.Precision != "day" || a.Location != "" || a.TraktAt != nil {
		t.Errorf("row 3: %+v", a)
	}
	if b.ID != 9 || b.WatchedAt != -494938800 || b.HasTime || b.Source != "manual" || b.Precision != "day" {
		t.Errorf("row 9: %+v", b)
	}
}
