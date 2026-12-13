// Watch-history endpoint for the 观看历史 page: every watched film, whether
// or not the library has it. Local watch data and the Trakt watched mirror
// are merged by the store; this handler shapes, filters and sorts them.
package api

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/moviegeek/darknight/internal/model"
	"github.com/moviegeek/darknight/internal/store"
)

// historyItem is one card on the history page. MovieID 0 means the film is
// not in the index at all; InLibrary means at least one file is on disk.
type historyItem struct {
	Key       string `json:"key"` // stable React key: "m<id>" or "t<trakt id>"
	MovieID   int64  `json:"movie_id"`
	InLibrary bool   `json:"in_library"`
	TraktID   int64  `json:"trakt_id"`
	TraktSlug string `json:"trakt_slug"`
	TMDBID    int64  `json:"tmdb_id"`
	IMDBID    string `json:"imdb_id"`

	Title            string  `json:"title"`
	OriginalTitle    string  `json:"original_title"`
	TitleEn          string  `json:"title_en"`
	TitleZh          string  `json:"title_zh"`
	OriginalLanguage string  `json:"original_language"`
	Year             int     `json:"year"`
	Runtime          int     `json:"runtime"`
	PosterPath       string  `json:"poster_path"`
	VoteAverage      float64 `json:"vote_average"`
	Country          string  `json:"country"`
	Countries        string  `json:"countries"`

	LastWatchedAt int64           `json:"last_watched_at"` // unix seconds, 0 = unknown
	WatchYear     int             `json:"watch_year"`      // calendar year of the latest viewing, 0 = unknown
	LastWatch     model.WatchPlay `json:"last_watch"`      // the latest viewing; id 0 = no record yet
	Plays         int             `json:"plays"`
	InTheater     bool            `json:"in_theater"`   // any viewing in a theater
	AtHome        bool            `json:"at_home"`      // any viewing not in a theater (home or not recorded)
	WithFriends   bool            `json:"with_friends"` // any viewing with more than one person

	// best-file badges, in-library films only
	FileCount      int    `json:"file_count"`
	BestResolution string `json:"best_resolution"`
	BestHDR        string `json:"best_hdr"`
	DolbyVision    bool   `json:"dolby_vision"`
	HasChiSubtitle bool   `json:"has_chi_subtitle"`

	sortTitle   string
	sortRelease string // release date, or just the year when that is all we know
}

// historyFilter is the parsed filter part of a /api/history query. Each
// dimension is independent, so facets can be counted with one dimension
// switched off at a time.
type historyFilter struct {
	needle    string   // lowercased title substring
	scope     string   // all | library | missing
	location  string   // "" | theater | home: any viewing there
	countries []string // any-of
	runtime   string   // runtime histogram band, same values as the library
	watchYear int      // local calendar year of the last watch, 0 = any
	rewatched bool     // watched more than once
}

// history filter dimensions, for facet counting
const (
	hdScope = iota
	hdLocation
	hdCountry
	hdRuntime
	hdWatchYear
	hdRewatched
	hdCount
)

// match reports whether it passes every dimension except skip (-1 = none).
func (f *historyFilter) match(it *historyItem, skip int) bool {
	if f.needle != "" && !historyMatches(it, f.needle) {
		return false
	}
	if skip != hdScope && ((f.scope == "library" && !it.InLibrary) || (f.scope == "missing" && it.InLibrary)) {
		return false
	}
	if skip != hdLocation && ((f.location == model.LocationTheater && !it.InTheater) ||
		(f.location == model.LocationHome && !it.AtHome)) {
		return false
	}
	if skip != hdCountry && len(f.countries) > 0 && !slices.ContainsFunc(f.countries, func(c string) bool {
		return slices.Contains(itemCountries(it), c)
	}) {
		return false
	}
	if skip != hdRuntime && f.runtime != "" && runtimeBand(it.Runtime) != f.runtime {
		return false
	}
	if skip != hdWatchYear && f.watchYear != 0 && it.WatchYear != f.watchYear {
		return false
	}
	if skip != hdRewatched && f.rewatched && it.Plays < 2 {
		return false
	}
	return true
}

// runtimeBand buckets minutes like the library's 片长 histogram; "" = unknown.
func runtimeBand(min int) string {
	switch {
	case min <= 0:
		return ""
	case min <= 60:
		return "0-1"
	case min <= 120:
		return "1-2"
	case min <= 180:
		return "2-3"
	default:
		return "3-inf"
	}
}

func itemCountries(it *historyItem) []string {
	if it.Countries != "" {
		return splitCSV(it.Countries)
	}
	if it.Country != "" {
		return []string{it.Country}
	}
	return nil
}

type historyFacets struct {
	Scope     map[string]int `json:"scope"`    // all | library | missing
	Location  map[string]int `json:"location"` // all | theater | home
	Country   map[string]int `json:"country"`
	Runtime   map[string]int `json:"runtime"`
	WatchYear map[string]int `json:"watch_year"`
	Rewatched int            `json:"rewatched"`
}

type countryCount struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
}

type yearCount struct {
	Year  int `json:"year"`
	Count int `json:"count"`
}

// listHistory serves GET /api/history.
//
//	sort           last_watched (default) | title | year | vote_average | runtime | plays
//	desc           1 = descending; with no sort given, last_watched descending
//	q              substring match over every title variant, case-insensitive
//	scope          all (default) | library | missing
//	location       theater: any viewing in a theater; home: any viewing
//	               that was not (marked home, or no location recorded)
//	country        comma-separated ISO codes, any-of
//	runtime_bucket 0-1 | 1-2 | 2-3 | 3-inf (hours)
//	watch_year     year of the last watch
//	rewatched      1 = watched more than once
//
// Besides the items it returns facets (per chip: how many films that chip
// would show given the other active filters) and the unfiltered country and
// watch-year lists the sidebar builds its chips from.
func (a *API) listHistory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	entries, err := a.Store.ListHistory(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	q := r.URL.Query()
	f := historyFilter{
		needle:    strings.ToLower(strings.TrimSpace(q.Get("q"))),
		scope:     q.Get("scope"),
		location:  q.Get("location"),
		countries: splitCSV(q.Get("country")),
		runtime:   q.Get("runtime_bucket"),
		watchYear: queryInt(r, "watch_year", 0),
		rewatched: queryBool(r, "rewatched"),
	}

	all := make([]historyItem, 0, len(entries))
	for i := range entries {
		all = append(all, a.historyItemFrom(r, &entries[i]))
	}

	facets := historyFacets{
		Scope: map[string]int{}, Location: map[string]int{}, Country: map[string]int{},
		Runtime: map[string]int{}, WatchYear: map[string]int{},
	}
	countryTotals := map[string]int{}
	yearTotals := map[int]int{}
	items := make([]historyItem, 0, len(all))
	for i := range all {
		it := &all[i]
		for _, c := range itemCountries(it) {
			countryTotals[c]++
		}
		if y := it.WatchYear; y != 0 {
			yearTotals[y]++
		}

		if f.match(it, hdScope) {
			facets.Scope["all"]++
			if it.InLibrary {
				facets.Scope["library"]++
			} else {
				facets.Scope["missing"]++
			}
		}
		if f.match(it, hdLocation) {
			facets.Location["all"]++
			if it.InTheater {
				facets.Location[model.LocationTheater]++
			}
			if it.AtHome {
				facets.Location[model.LocationHome]++
			}
		}
		if f.match(it, hdCountry) {
			for _, c := range itemCountries(it) {
				facets.Country[c]++
			}
		}
		if f.match(it, hdRuntime) {
			if b := runtimeBand(it.Runtime); b != "" {
				facets.Runtime[b]++
			}
		}
		if f.match(it, hdWatchYear) {
			if y := it.WatchYear; y != 0 {
				facets.WatchYear[strconv.Itoa(y)]++
			}
		}
		if f.match(it, hdRewatched) && it.Plays > 1 {
			facets.Rewatched++
		}
		if f.match(it, -1) {
			items = append(items, *it)
		}
	}

	countries := make([]countryCount, 0, len(countryTotals))
	for c, n := range countryTotals {
		countries = append(countries, countryCount{c, n})
	}
	slices.SortFunc(countries, func(a, b countryCount) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Code, b.Code))
	})
	years := make([]yearCount, 0, len(yearTotals))
	for y, n := range yearTotals {
		years = append(years, yearCount{y, n})
	}
	slices.SortFunc(years, func(a, b yearCount) int { return cmp.Compare(b.Year, a.Year) })

	sortField, desc := q.Get("sort"), queryBool(r, "desc")
	if sortField == "" {
		sortField, desc = "last_watched", true // newest first
	}
	sortHistory(items, sortField, desc)

	writeJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"total":       len(items),
		"facets":      facets,
		"countries":   countries,
		"watch_years": years,
	})
}

func (a *API) historyItemFrom(r *http.Request, e *store.HistoryEntry) historyItem {
	it := historyItem{
		LastWatchedAt: e.LastWatchedAt,
		WatchYear:     store.WatchYear(&e.Latest),
		LastWatch:     e.Latest,
		Plays:         e.Plays,
		InTheater:     e.TheaterPlays > 0,
		AtHome:        e.Plays > e.TheaterPlays,
		WithFriends:   e.WithFriends,
	}
	if t := e.Trakt; t != nil {
		it.TraktID = t.TraktID
		it.TraktSlug = t.Slug
	}

	if m := e.Movie; m != nil {
		it.Key = "m" + strconv.FormatInt(m.ID, 10)
		it.MovieID = m.ID
		it.InLibrary = e.FileCount > 0
		it.FileCount = e.FileCount
		it.TMDBID, it.IMDBID = m.TMDBID, m.IMDBID
		it.Title, it.OriginalTitle = m.Title, m.OriginalTitle
		it.TitleEn, it.TitleZh = m.TitleEn, m.TitleZh
		it.OriginalLanguage = m.OriginalLanguage
		it.Year, it.Runtime = m.Year, m.Runtime
		it.PosterPath, it.VoteAverage = m.PosterPath, m.VoteAverage
		it.Country, it.Countries = m.Country, m.Countries
		it.sortRelease = cmp.Or(m.ReleaseDate, strconv.Itoa(m.Year))
		it.sortTitle = m.SortTitle
		if it.sortTitle == "" {
			it.sortTitle = historySortTitle(m.Title)
		}
		if it.InLibrary {
			files, err := a.Store.ListMovieFiles(r.Context(), m.ID)
			if err != nil {
				a.Logger.Warn("history: list files", "id", m.ID, "err", err)
			}
			for i, f := range files {
				if i == 0 { // ordered best first
					it.BestResolution, it.BestHDR, it.DolbyVision = f.Resolution, f.HDR, f.DolbyVision
				}
				if hasChineseLang(f.SubtitleLanguages) {
					it.HasChiSubtitle = true
				}
			}
		}
		return it
	}

	t := e.Trakt
	it.Key = "t" + strconv.FormatInt(t.TraktID, 10)
	it.TMDBID, it.IMDBID = t.TMDBID, t.IMDBID
	it.Title = t.Title
	it.OriginalTitle, it.TitleEn, it.TitleZh = t.OriginalTitle, t.TitleEn, t.TitleZh
	if it.TitleEn == "" {
		it.TitleEn = t.Title // Trakt titles are English
	}
	it.OriginalLanguage = t.OriginalLanguage
	it.Year, it.Runtime = t.Year, t.Runtime
	it.PosterPath, it.VoteAverage = t.PosterPath, t.VoteAverage
	it.Country, it.Countries = t.Country, t.Countries
	it.sortRelease = cmp.Or(t.ReleaseDate, strconv.Itoa(t.Year))
	it.sortTitle = historySortTitle(cmp.Or(t.OriginalTitle, t.Title))
	return it
}

func historyMatches(it *historyItem, needle string) bool {
	for _, s := range []string{it.Title, it.OriginalTitle, it.TitleEn, it.TitleZh} {
		if s != "" && strings.Contains(strings.ToLower(s), needle) {
			return true
		}
	}
	return false
}

// historySortTitle mirrors the scanner's sort_title rule (lowercase, leading
// English article dropped) so Trakt-only films interleave with local ones.
func historySortTitle(title string) string {
	t := strings.ToLower(strings.TrimSpace(title))
	for _, art := range []string{"the ", "a ", "an "} {
		if strings.HasPrefix(t, art) {
			return t[len(art):]
		}
	}
	return t
}

// precisionRank orders dates that end at the same instant: newest first, "2023"
// comes before "2023 Q4", then "2023-12".
func precisionRank(p string) int {
	return slices.Index([]string{model.PrecisionDay, model.PrecisionMonth,
		model.PrecisionQuarter, model.PrecisionYear}, p)
}

// sortHistory orders items in place. Ties break on title (ascending) so the
// order is stable across requests. Sorted by last watch, films with an
// unknown date always go last, newest release first, whatever the direction.
func sortHistory(items []historyItem, field string, desc bool) {
	key := func(a, b *historyItem) int {
		switch field {
		case "title":
			return strings.Compare(a.sortTitle, b.sortTitle)
		case "year":
			return cmp.Compare(a.Year, b.Year)
		case "vote_average":
			return cmp.Compare(a.VoteAverage, b.VoteAverage)
		case "runtime":
			return cmp.Compare(a.Runtime, b.Runtime)
		case "plays":
			return cmp.Compare(a.Plays, b.Plays)
		default: // last_watched
			return cmp.Or(cmp.Compare(a.LastWatchedAt, b.LastWatchedAt),
				cmp.Compare(precisionRank(a.LastWatch.Precision), precisionRank(b.LastWatch.Precision)))
		}
	}
	byWatch := !slices.Contains([]string{"title", "year", "vote_average", "runtime", "plays"}, field)
	slices.SortStableFunc(items, func(a, b historyItem) int {
		if ua, ub := a.LastWatchedAt == 0, b.LastWatchedAt == 0; byWatch && (ua || ub) {
			switch {
			case !ub:
				return 1
			case !ua:
				return -1
			}
			return cmp.Or(strings.Compare(b.sortRelease, a.sortRelease),
				strings.Compare(a.sortTitle, b.sortTitle))
		}
		c := key(&a, &b)
		if desc {
			c = -c
		}
		if c != 0 {
			return c
		}
		return strings.Compare(a.sortTitle, b.sortTitle)
	})
}
