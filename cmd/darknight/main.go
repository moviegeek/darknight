// Command darknight is the single binary of the moviegeek media library: it
// opens the SQLite database, runs migrations, exposes the REST API, serves the
// embedded web UI, and (optionally) scans libraries on start.
//
// One-shot maintenance subcommands are dispatched before the server starts:
//
//	darknight reenrich  re-run TMDB enrichment to backfill bilingual titles
//	darknight reprobe   re-probe files to backfill the cached ffprobe JSON
//	darknight rematch   re-run scored TMDB matching for unmatched movies
//	darknight rescan    rescan libraries, same as the web UI scan button
//	darknight trakt-import <export.zip>  load a trakt.tv export as watch history
//
// Run with no subcommand (or an unknown one) to start the server as usual.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/moviegeek/darknight/internal/api"
	"github.com/moviegeek/darknight/internal/config"
	"github.com/moviegeek/darknight/internal/ffprobe"
	"github.com/moviegeek/darknight/internal/matcher"
	"github.com/moviegeek/darknight/internal/metadata"
	"github.com/moviegeek/darknight/internal/model"
	"github.com/moviegeek/darknight/internal/parser"
	"github.com/moviegeek/darknight/internal/scanner"
	"github.com/moviegeek/darknight/internal/server"
	"github.com/moviegeek/darknight/internal/store"
	"github.com/moviegeek/darknight/internal/tmdb"
	"github.com/moviegeek/darknight/internal/trakt"
	"github.com/moviegeek/darknight/internal/traktsync"
)

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Subcommand dispatch: `reenrich` / `reprobe` run a one-shot maintenance
	// task instead of starting the server.
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "reenrich":
			os.Exit(runReenrich(ctx, os.Args[2:]))
		case "reprobe":
			os.Exit(runReprobe(ctx, os.Args[2:]))
		case "rematch":
			os.Exit(runRematch(ctx, os.Args[2:]))
		case "rescan":
			os.Exit(runRescan(ctx, os.Args[2:]))
		case "trakt-import":
			os.Exit(runTraktImport(ctx, os.Args[2:]))
		}
	}

	rt, err := buildRuntime(ctx)
	if err != nil {
		slog.New(slog.NewTextHandler(os.Stdout, nil)).Error("startup", "err", err)
		os.Exit(1)
	}
	defer rt.st.Close()

	apih := api.New(rt.st, rt.sc, rt.log, rt.enricher)
	apih.Matcher = rt.matcher

	// Trakt watch-status sync: enabled only when app credentials are set.
	traktSync := traktsync.New(rt.st,
		trakt.New(rt.cfg.TraktClientID, rt.cfg.TraktClientSecret, rt.cfg.TraktRedirectURI), rt.log)
	if rt.enricher.Enabled() {
		// TMDB posters/titles for watched films not in the library (history
		// page). Only with a key: an offline lookup would mark the rows done
		// with empty metadata. Resumed on start regardless of Trakt API
		// credentials - the rows may come from `trakt-import` of an export.
		traktSync.Meta = rt.enricher
		traktSync.StartHistoryEnrich()
	}
	if traktSync.Enabled() {
		apih.TraktSync = traktSync
		rt.log.Info("trakt watch-status sync enabled")
	} else {
		rt.log.Info("trakt sync disabled (set TRAKT_CLIENT_ID / TRAKT_CLIENT_SECRET to enable)")
	}

	handler := server.New(rt.cfg, apih, rt.log)

	if rt.cfg.ScanOnStart {
		go scanAll(ctx, rt.st, rt.sc, rt.log)
	}

	srv := &http.Server{
		Addr:              rt.cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// graceful shutdown on SIGINT / SIGTERM
	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		<-sigCh
		rt.log.Info("shutting down")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		_ = srv.Shutdown(shutdownCtx)
		cancel()
	}()

	rt.log.Info("listening", "addr", rt.cfg.HTTPAddr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		rt.log.Error("server", "err", err)
		os.Exit(1)
	}
}

// runtime bundles the long-lived dependencies built from config. Shared by the
// server path and the maintenance subcommands so they construct the store,
// scanner and enricher identically.
type runtime struct {
	cfg      *config.Config
	log      *slog.Logger
	st       *store.Store
	sc       *scanner.Scanner
	enricher *metadata.Enricher
	matcher  *matcher.Matcher
}

// buildRuntime loads config, opens the store, runs migrations, and wires the
// scanner + TMDB enricher. The caller is responsible for closing st.
func buildRuntime(ctx context.Context) (*runtime, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: parseLogLevel(cfg.LogLevel)}))
	slog.SetDefault(log)
	log.Info("config", "cfg", cfg.String())

	st, err := store.Open(ctx, cfg.DatabasePath)
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	sc, enricher, matchr := wireScanStack(st, cfg, log)
	return &runtime{cfg: cfg, log: log, st: st, sc: sc, enricher: enricher, matcher: matchr}, nil
}

// wireScanStack wires the scanner + TMDB enricher + scored matcher over st.
// Shared by buildRuntime and the dry-run rescan, which rebuilds the identical
// stack over a snapshot copy of the database.
func wireScanStack(st *store.Store, cfg *config.Config, log *slog.Logger) (*scanner.Scanner, *metadata.Enricher, *matcher.Matcher) {
	sc := scanner.New(st, log)
	// wire TMDB enrichment when an API key is configured; otherwise the app
	// runs in offline mode using only filename + .nfo metadata.
	tmdbClient := tmdb.New(cfg.TMDBAPIKey, cfg.TMDBLanguage, cfg.TMDBLanguageAlt)
	enricher := metadata.New(tmdbClient, st, log)
	if enricher.Enabled() {
		log.Info("tmdb enrichment enabled", "language", cfg.TMDBLanguage, "alt", cfg.TMDBLanguageAlt)
	} else {
		log.Info("tmdb enrichment disabled (set TMDB_API_KEY to enable)")
	}
	sc.Enricher = enricher
	// scored matcher replaces the legacy first-result search for movies
	// without an authoritative NFO id; nil keeps offline mode unchanged.
	var matchr *matcher.Matcher
	if enricher.Enabled() {
		matchr = matcher.New(tmdbClient, log)
		sc.Matcher = matchr
	}
	return sc, enricher, matchr
}

// runReenrich re-runs TMDB enrichment for movies missing the bilingual /
// original-title fields (or every movie with --all), using the force path that
// bypasses the local TMDB cache. It is the one-shot backfill for movies
// enriched before bilingual titles landed.
func runReenrich(ctx context.Context, args []string) int {
	rt, err := buildRuntime(ctx)
	if err != nil {
		slog.New(slog.NewTextHandler(os.Stdout, nil)).Error("startup", "err", err)
		return 1
	}
	defer rt.st.Close()
	if !rt.enricher.Enabled() {
		rt.log.Error("reenrich requires TMDB enrichment (set TMDB_API_KEY)")
		return 1
	}
	all := false
	for _, a := range args {
		if a == "--all" {
			all = true
		}
	}

	movies, err := rt.st.ListMovies(ctx, store.ListMoviesOpts{})
	if err != nil {
		rt.log.Error("list movies", "err", err)
		return 1
	}
	done, skipped, failed := 0, 0, 0
	for i := range movies {
		m := &movies[i]
		if !all && m.OriginalTitle != "" && m.OriginalLanguage != "" {
			skipped++
			continue
		}
		refreshed, err := rt.enricher.EnrichMovieForce(ctx, m)
		if err != nil {
			rt.log.Warn("reenrich", "title", m.Title, "err", err)
			failed++
			continue
		}
		done++
		rt.log.Info("reenriched", "title", m.Title, "tmdb_id", m.TMDBID, "refreshed", refreshed)
	}
	rt.log.Info("reenrich done", "total", len(movies), "enriched", done, "skipped", skipped, "failed", failed)
	return 0
}

// runReprobe re-probes file releases whose ffprobe JSON cache is missing or
// stale (captured under a different ProbeVersion) and writes the raw JSON back
// without touching the parsed/derived columns. It is the one-shot backfill for
// files scanned before the ffprobe cache existed.
func runReprobe(ctx context.Context, args []string) int {
	rt, err := buildRuntime(ctx)
	if err != nil {
		slog.New(slog.NewTextHandler(os.Stdout, nil)).Error("startup", "err", err)
		return 1
	}
	defer rt.st.Close()

	// optional flags: --library ID limits to one library; --limit N processes
	// at most N files this run (incremental batching over a large library).
	var libraryID int64
	limit := 0
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--library":
			if i+1 < len(args) {
				if id, err := strconv.ParseInt(args[i+1], 10, 64); err == nil {
					libraryID = id
				}
				i++
			}
		case "--limit":
			if i+1 < len(args) {
				if n, err := strconv.Atoi(args[i+1]); err == nil && n >= 0 {
					limit = n
				}
				i++
			}
		}
	}

	// resolve library roots so we can reconstruct absolute file paths.
	libs, err := rt.st.ListLibraries(ctx)
	if err != nil {
		rt.log.Error("list libraries", "err", err)
		return 1
	}
	roots := make(map[int64]string, len(libs))
	for _, l := range libs {
		roots[l.ID] = l.RootPath
	}

	files, err := rt.st.ListMovieFilesForReprobe(ctx, ffprobe.ProbeVersion)
	if err != nil {
		rt.log.Error("list files for reprobe", "err", err)
		return 1
	}
	rt.log.Info("reprobe", "files", len(files), "version", ffprobe.ProbeVersion,
		"library", libraryID, "limit", limit)
	done, failed := 0, 0
	for i := range files {
		mf := files[i]
		if libraryID != 0 && mf.LibraryID != libraryID {
			continue
		}
		root := roots[mf.LibraryID]
		if root == "" {
			rt.log.Warn("reprobe: unknown library", "movie_file_id", mf.ID, "library_id", mf.LibraryID)
			failed++
			continue
		}
		path := filepath.Join(root, mf.DirPath, mf.FileName)
		_, raw, err := ffprobe.Probe(ctx, path)
		if err != nil {
			rt.log.Warn("reprobe ffprobe", "file", path, "err", err)
			failed++
			continue
		}
		if err := rt.st.UpdateFFProbeCache(ctx, mf.ID, string(raw), ffprobe.ProbeVersion, time.Now().Unix()); err != nil {
			rt.log.Warn("reprobe update", "file", path, "err", err)
			failed++
			continue
		}
		done++
		if limit > 0 && done >= limit {
			break
		}
		if done%50 == 0 {
			rt.log.Info("reprobe progress", "done", done, "total", len(files))
		}
	}
	rt.log.Info("reprobe done", "total", len(files), "probed", done, "failed", failed)
	return 0
}

// runRematch re-runs the scored TMDB matcher over every pending/unmatched
// movie (manual matches are never touched). --dry-run prints the decisions
// without writing anything - the report to review before committing a run.
//
//	darknight rematch --dry-run    report only
//	darknight rematch              apply decisions (accept/pending/unmatched)
func runRematch(ctx context.Context, args []string) int {
	rt, err := buildRuntime(ctx)
	if err != nil {
		slog.New(slog.NewTextHandler(os.Stdout, nil)).Error("startup", "err", err)
		return 1
	}
	defer rt.st.Close()
	if rt.matcher == nil {
		rt.log.Error("rematch requires TMDB (set TMDB_API_KEY)")
		return 1
	}
	dryRun := false
	for _, a := range args {
		if a == "--dry-run" {
			dryRun = true
		}
	}

	movies, err := rt.st.ListMoviesForRematch(ctx, 0)
	if err != nil {
		rt.log.Error("list movies for rematch", "err", err)
		return 1
	}
	rt.log.Info("rematch", "movies", len(movies), "dry_run", dryRun)

	accepted, pending, failed, merges := 0, 0, 0, 0
	for i := range movies {
		m := &movies[i]
		variants := parser.SearchVariants(m.Title)
		res, err := rt.matcher.Match(ctx, variants, m.Year)
		if err != nil {
			rt.log.Warn("rematch error", "title", m.Title, "err", err)
			failed++
			continue
		}
		switch res.Decision {
		case matcher.DecisionAccept:
			accepted++
			rt.log.Info("rematch accept", "title", m.Title, "tmdb_id", res.Best.TMDBID,
				"best", res.Best.Title, "score", res.Best.Score)
			if !dryRun {
				// ApplyMatch merges into the row that already owns this tmdb_id
				// instead of hitting the UNIQUE constraint on movies.tmdb_id.
				mm := *m
				if _, merged, err := rt.enricher.ApplyMatch(ctx, &mm, res.Best.TMDBID, int(res.Best.Score)); err != nil {
					rt.log.Warn("rematch apply", "title", m.Title, "err", err)
				} else if merged {
					merges++
				}
			}
		case matcher.DecisionPending:
			pending++
			rt.log.Info("rematch pending", "title", m.Title,
				"best", res.Best.Title, "score", res.Best.Score, "reason", res.Reason)
			if !dryRun {
				if err := rt.st.SetMovieMatch(ctx, m.ID, 0,
					model.MatchStatusPending, int(res.Best.Score), res.Reason); err != nil {
					rt.log.Warn("rematch set match", "id", m.ID, "err", err)
				}
				rt.st.SetMatchCandidates(ctx, m.ID, res.Candidates)
			}
		default:
			failed++
			rt.log.Warn("rematch unmatched", "title", m.Title, "reason", res.Reason)
			if !dryRun {
				if err := rt.st.SetMovieMatch(ctx, m.ID, 0,
					model.MatchStatusUnmatched, 0, res.Reason); err != nil {
					rt.log.Warn("rematch set match", "id", m.ID, "err", err)
				}
			}
		}
	}
	rt.log.Info("rematch done", "total", len(movies),
		"accepted", accepted, "merged_into_existing", merges,
		"pending", pending, "unmatched", failed, "dry_run", dryRun)
	return 0
}

// rescanOpts holds the parsed flags of the rescan subcommand.
type rescanOpts struct {
	library string // "all" or a numeric library id
	dryRun  bool
}

// parseRescanArgs understands "--library=<id|all>" (or "--library <id|all>")
// and "--dry-run".
func parseRescanArgs(args []string) (rescanOpts, error) {
	var o rescanOpts
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--dry-run":
			o.dryRun = true
		case strings.HasPrefix(a, "--library="):
			o.library = strings.TrimPrefix(a, "--library=")
		case a == "--library":
			if i+1 >= len(args) {
				return o, fmt.Errorf("--library needs a value: a library id or \"all\"")
			}
			i++
			o.library = args[i]
		default:
			return o, fmt.Errorf("unknown flag %q", a)
		}
	}
	if strings.EqualFold(o.library, "all") {
		o.library = "all"
	}
	if o.library == "" {
		return o, fmt.Errorf("--library is required: a library id or \"all\"")
	}
	if o.library != "all" {
		if _, err := strconv.ParseInt(o.library, 10, 64); err != nil {
			return o, fmt.Errorf("invalid --library %q: expected a library id or \"all\"", o.library)
		}
	}
	return o, nil
}

// runRescan rescans libraries exactly like the "扫描" button in the web UI: the
// same incremental Scanner.ScanLibrary pass (unchanged files are skipped),
// run synchronously with per-library stats.
//
// With --dry-run nothing is written to the database: the scan runs against a
// throwaway Snapshot copy with debug logging forced on, so the log shows every
// decision the real scan would make. TMDB is still queried live whenever the
// scan needs data the local cache does not have - only the results land in the
// snapshot, never in the real database.
//
//	darknight rescan --library=3             rescan library 3
//	darknight rescan --library=all           rescan every library
//	darknight rescan --dry-run --library=3   preview the scan of library 3
func runRescan(ctx context.Context, args []string) int {
	opts, err := parseRescanArgs(args)
	if err != nil {
		slog.New(slog.NewTextHandler(os.Stderr, nil)).Error("rescan", "err", err,
			"usage", "darknight rescan [--dry-run] --library=<id|all>")
		return 2
	}

	rt, err := buildRuntime(ctx)
	if err != nil {
		slog.New(slog.NewTextHandler(os.Stdout, nil)).Error("startup", "err", err)
		return 1
	}
	defer rt.st.Close()

	libs, err := resolveRescanLibraries(ctx, rt.st, opts.library)
	if err != nil {
		rt.log.Error("rescan", "err", err)
		return 1
	}
	if len(libs) == 0 {
		rt.log.Info("rescan: no libraries configured", "dry_run", opts.dryRun)
		return 0
	}

	names := make([]string, 0, len(libs))
	for _, l := range libs {
		names = append(names, fmt.Sprintf("%s(%d)", l.Name, l.ID))
	}
	rt.log.Info("rescan", "libraries", strings.Join(names, ", "), "dry_run", opts.dryRun)

	if opts.dryRun {
		return rescanDryRun(ctx, rt, libs)
	}
	failed := scanLibraries(ctx, rt.sc, rt.log, libs, "scan library done")
	if failed > 0 {
		return 1
	}
	return 0
}

// resolveRescanLibraries maps the --library flag ("all" or a numeric id) to
// the library rows to scan.
func resolveRescanLibraries(ctx context.Context, st *store.Store, spec string) ([]model.Library, error) {
	libs, err := st.ListLibraries(ctx)
	if err != nil {
		return nil, fmt.Errorf("list libraries: %w", err)
	}
	if spec == "all" {
		return libs, nil
	}
	id, _ := strconv.ParseInt(spec, 10, 64)
	for _, l := range libs {
		if l.ID == id {
			return []model.Library{l}, nil
		}
	}
	return nil, fmt.Errorf("library %s not found", spec)
}

// rescanDryRun runs the scan of libs against a throwaway snapshot of the
// database with debug logging forced on. The real store is closed right after
// the snapshot is taken, so nothing the scan does - movie upserts, match
// decisions, TMDB cache writes, pruning, checkpoints - can reach the real
// database.
func rescanDryRun(ctx context.Context, rt *runtime, libs []model.Library) int {
	// VACUUM INTO refuses to overwrite an existing file, so reserve a unique
	// name via CreateTemp and drop the placeholder.
	f, err := os.CreateTemp("", "darknight-rescan-dryrun-*.db")
	if err != nil {
		rt.log.Error("create snapshot file", "err", err)
		return 1
	}
	snap := f.Name()
	f.Close()
	_ = os.Remove(snap)
	defer removeSnapshotSidecars(snap)

	if err := rt.st.Snapshot(ctx, snap); err != nil {
		rt.log.Error("snapshot database", "err", err)
		return 1
	}
	// the real database is never touched past this point
	rt.st.Close()

	// force debug logging regardless of DARKNIGHT_LOG_LEVEL: the point of a
	// dry run is the detailed trace of every decision the real scan would make.
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))
	slog.SetDefault(log)

	snapSt, err := store.Open(ctx, snap)
	if err != nil {
		log.Error("open snapshot", "err", err)
		return 1
	}
	defer snapSt.Close()

	sc, _, _ := wireScanStack(snapSt, rt.cfg, log)

	names := make([]string, 0, len(libs))
	for _, l := range libs {
		names = append(names, fmt.Sprintf("%s(%d)", l.Name, l.ID))
	}
	log.Info("rescan dry-run", "database", rt.cfg.DatabasePath,
		"libraries", strings.Join(names, ", "),
		"note", "scanning a throwaway snapshot; no changes are written to the real database")
	failed := scanLibraries(ctx, sc, log, libs, "scan library done (dry-run)")
	log.Info("rescan dry-run done", "libraries", len(libs), "failed", failed)
	if failed > 0 {
		return 1
	}
	return 0
}

// removeSnapshotSidecars deletes a snapshot database plus its WAL/SHM sidecar
// files after a dry-run scan. Best effort - the temp dir cleans up eventually.
func removeSnapshotSidecars(path string) {
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		_ = os.Remove(p)
	}
}

// scanLibraries scans libs sequentially, logging per-library stats under the
// given done label. A library scan that aborts entirely is logged and counted;
// errors on individual releases are already logged by the scanner and only
// surface in the stats. Returns the number of failed library scans.
func scanLibraries(ctx context.Context, sc *scanner.Scanner, log *slog.Logger, libs []model.Library, doneLabel string) int {
	failed := 0
	for _, lib := range libs {
		stats, err := sc.ScanLibrary(ctx, &lib)
		if err != nil {
			log.Error("scan library", "library", lib.Name, "err", err)
			failed++
			continue
		}
		log.Info(doneLabel, "library", lib.Name,
			"added", stats.Added, "updated", stats.Updated,
			"unchanged", stats.Unchanged, "removed", stats.Removed, "errors", stats.Errors)
	}
	return failed
}

// parseLogLevel maps a config string ("debug"/"info"/"warn"/"error") to a
// slog.Level, defaulting to info for any unrecognised value.
func parseLogLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// scanAll scans every library once, sequentially. Used at startup when
// DARKNIGHT_SCAN_ON_START is set.
func scanAll(ctx context.Context, st *store.Store, sc *scanner.Scanner, log *slog.Logger) {
	libs, err := st.ListLibraries(ctx)
	if err != nil {
		log.Error("list libraries for startup scan", "err", err)
		return
	}
	scanLibraries(ctx, sc, log, libs, "scan library done")
}
