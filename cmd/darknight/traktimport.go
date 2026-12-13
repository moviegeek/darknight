package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/moviegeek/darknight/internal/traktimport"
	"github.com/moviegeek/darknight/internal/traktsync"
)

const traktImportUsage = "darknight trakt-import [--dry-run] [--no-enrich] <export.zip | export-dir>"

// runTraktImport loads a trakt.tv account export (zip or unpacked folder) as
// the full watch history - the offline stand-in for the Trakt API sync:
//
//   - every watched film goes into the trakt_watched mirror (history page)
//   - every viewing of a film in the library becomes a source='trakt'
//     watch_history row, and the film is marked watched
//   - TMDB posters/titles are then fetched for films not in the library
//     (skip with --no-enrich; the server also resumes it on start)
//
// Re-running with a newer export replaces what the previous import wrote.
//
//	darknight trakt-import refs/trakt-export.zip
//	darknight trakt-import --dry-run refs/trakt-export.zip
func runTraktImport(ctx context.Context, args []string) int {
	var src string
	dryRun, enrich := false, true
	for _, a := range args {
		switch {
		case a == "--dry-run":
			dryRun = true
		case a == "--no-enrich":
			enrich = false
		case strings.HasPrefix(a, "-"):
			fmt.Fprintf(os.Stderr, "unknown flag %q\nusage: %s\n", a, traktImportUsage)
			return 2
		case src == "":
			src = a
		default:
			fmt.Fprintf(os.Stderr, "one export path expected\nusage: %s\n", traktImportUsage)
			return 2
		}
	}
	if src == "" {
		fmt.Fprintf(os.Stderr, "usage: %s\n", traktImportUsage)
		return 2
	}

	rt, err := buildRuntime(ctx)
	if err != nil {
		slog.New(slog.NewTextHandler(os.Stdout, nil)).Error("startup", "err", err)
		return 1
	}
	defer rt.st.Close()

	ex, err := traktimport.Load(src)
	if err != nil {
		rt.log.Error("trakt-import: read export", "path", src, "err", err)
		return 1
	}
	res, err := traktimport.Import(ctx, rt.st, ex, dryRun)
	if err != nil {
		rt.log.Error("trakt-import", "err", err)
		return 1
	}

	rt.log.Info("trakt-import: export",
		"films", res.Films, "in_library_index", res.FilmsInIndex, "not_in_index", res.FilmsNotInIndex,
		"plays", res.Plays, "plays_of_indexed_films", res.PlaysMatched)
	if len(res.UnmatchedSample) > 0 {
		rt.log.Info("trakt-import: e.g. not in the library", "titles", strings.Join(res.UnmatchedSample, "; "))
	}
	if dryRun {
		rt.log.Info("trakt-import: dry run, nothing written")
		return 0
	}
	w := res.Written
	rt.log.Info("trakt-import: written",
		"history_films", res.Films, "plays_inserted", w.Inserted, "plays_replaced", w.Removed,
		"plays_already_logged_manually", w.SkippedManual, "plays_kept_as_edited", w.KeptEdited, "duplicate_plays", w.Duplicates,
		"films_marked_watched", w.Movies)

	if !enrich {
		return 0
	}
	if !rt.enricher.Enabled() {
		rt.log.Info("trakt-import: TMDB disabled (no TMDB_API_KEY); films not in the library will have no posters")
		return 0
	}
	syncer := traktsync.New(rt.st, nil, rt.log)
	syncer.Meta = rt.enricher
	rt.log.Info("trakt-import: fetching TMDB metadata for films not in the library (Ctrl-C to stop; the server resumes it)")
	n, err := syncer.EnrichHistory(ctx)
	if err != nil {
		rt.log.Error("trakt-import: enrich", "looked_up", n, "err", err)
		return 1
	}
	rt.log.Info("trakt-import: done", "tmdb_looked_up", n)
	return 0
}
