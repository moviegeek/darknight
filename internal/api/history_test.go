package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moviegeek/darknight/internal/model"
	"github.com/moviegeek/darknight/internal/store"
)

type historyResp struct {
	Items []struct {
		Title string `json:"title"`
	} `json:"items"`
	Facets struct {
		Scope     map[string]int `json:"scope"`
		Location  map[string]int `json:"location"`
		Country   map[string]int `json:"country"`
		Runtime   map[string]int `json:"runtime"`
		WatchYear map[string]int `json:"watch_year"`
		Rewatched int            `json:"rewatched"`
	} `json:"facets"`
	Countries []struct {
		Code  string `json:"code"`
		Count int    `json:"count"`
	} `json:"countries"`
}

func TestHistoryFiltersAndFacets(t *testing.T) {
	st, srv := newApp(t)
	ctx := context.Background()

	m := model.Movie{Title: "Owned", TMDBID: 1, Runtime: 95, Country: "JP", Countries: "JP"}
	if err := st.UpsertMovieSeed(ctx, &m); err != nil {
		t.Fatal(err)
	}
	var id int64
	_ = st.DB.QueryRow(`SELECT id FROM movies WHERE tmdb_id = 1`).Scan(&id)
	_, _ = st.DB.Exec(`UPDATE movies SET runtime = 95, country = 'JP', countries = 'JP' WHERE id = ?`, id)
	if _, err := st.DB.Exec(`INSERT INTO libraries (id, name, root_path) VALUES (1, 'lib', '/m')`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO movie_files (movie_id, library_id, dir_path) VALUES (?, 1, '/m/owned')`, id); err != nil {
		t.Fatal(err)
	}

	y2024 := time.Date(2024, 6, 1, 12, 0, 0, 0, time.Local).Unix()
	y2025 := time.Date(2025, 6, 1, 12, 0, 0, 0, time.Local).Unix()
	if err := st.ReplaceTraktWatched(ctx, []store.TraktWatched{
		{TraktID: 10, TMDBID: 1, Title: "Owned", Plays: 3, LastWatchedAt: y2025},
		{TraktID: 11, TMDBID: 2, Title: "Elsewhere US", Plays: 1, LastWatchedAt: y2024},
		{TraktID: 12, TMDBID: 3, Title: "Elsewhere JP long", Plays: 2, LastWatchedAt: y2025},
	}); err != nil {
		t.Fatal(err)
	}
	_ = st.SaveTraktWatchedMeta(ctx, 11, store.TraktWatchedMeta{Runtime: 100, Country: "US", Countries: "US"})
	_ = st.SaveTraktWatchedMeta(ctx, 12, store.TraktWatchedMeta{Runtime: 200, Country: "JP", Countries: "JP,FR"})

	get := func(qs string) historyResp {
		t.Helper()
		res, err := http.Get(srv.URL + "/api/history" + qs)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out historyResp
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	all := get("")
	if len(all.Items) != 3 || all.Facets.Scope["library"] != 1 || all.Facets.Scope["missing"] != 2 {
		t.Fatalf("unfiltered: %+v", all)
	}
	if all.Items[0].Title == "Elsewhere US" {
		t.Fatalf("default sort should be newest first: %+v", all.Items)
	}
	if all.Countries[0].Code != "JP" || all.Countries[0].Count != 2 {
		t.Fatalf("countries: %+v", all.Countries)
	}

	jp := get("?country=JP")
	if len(jp.Items) != 2 {
		t.Fatalf("country=JP: %+v", jp.Items)
	}
	// the country facet ignores the country filter itself; others honour it
	if jp.Facets.Country["US"] != 1 || jp.Facets.Runtime["1-2"] != 1 || jp.Facets.Rewatched != 2 {
		t.Fatalf("country=JP facets: %+v", jp.Facets)
	}

	r := get("?watch_year=2025&rewatched=1&scope=missing")
	if len(r.Items) != 1 || r.Items[0].Title != "Elsewhere JP long" {
		t.Fatalf("combined filter: %+v", r.Items)
	}
	if r.Facets.Scope["all"] != 2 || r.Facets.WatchYear["2025"] != 1 {
		t.Fatalf("combined facets: %+v", r.Facets)
	}

	if rt := get("?runtime_bucket=3-inf"); len(rt.Items) != 1 {
		t.Fatalf("runtime filter: %+v", rt.Items)
	}
}

func TestHistoryImpreciseDatesAndEditing(t *testing.T) {
	st, srv := newApp(t)
	ctx := context.Background()
	at := func(y int, m time.Month, d int) int64 { return time.Date(y, m, d, 20, 0, 0, 0, time.Local).Unix() }
	if err := st.ReplaceTraktWatched(ctx, []store.TraktWatched{
		{TraktID: 1, Title: "Exact", Plays: 1, LastWatchedAt: at(2023, 12, 30)},
		{TraktID: 2, Title: "Old", Plays: 1, LastWatchedAt: at(1965, 1, 1)},
		{TraktID: 3, Title: "YearOnly", Plays: 1, LastWatchedAt: at(2025, 1, 1)},
		{TraktID: 4, Title: "Quarter", Plays: 1, LastWatchedAt: at(2025, 1, 1)},
		{TraktID: 5, Title: "Forgotten", Plays: 1, LastWatchedAt: at(2025, 1, 1)},
	}); err != nil {
		t.Fatal(err)
	}
	put := func(path, body string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api"+path, strings.NewReader(body))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	for path, body := range map[string]string{
		"/history/trakt/3/watches/0": `{"precision":"year","period":"2023"}`,
		"/history/trakt/4/watches/0": `{"precision":"quarter","period":"2023-Q4","location":"theater","theater":"Rex"}`,
		"/history/trakt/5/watches/0": `{"precision":"unknown"}`,
	} {
		if c := put(path, body); c != http.StatusOK {
			t.Fatalf("PUT %s = %d", path, c)
		}
	}
	if c := put("/history/trakt/3/watches/0", `{"precision":"month","period":"nope"}`); c != http.StatusBadRequest {
		t.Fatalf("bad period = %d", c)
	}
	if c := put("/history/trakt/77/watches/0", `{"precision":"unknown"}`); c != http.StatusNotFound {
		t.Fatalf("unknown film = %d", c)
	}

	titles := func(qs string) string {
		t.Helper()
		res, err := http.Get(srv.URL + "/api/history" + qs)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out historyResp
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, it := range out.Items {
			names = append(names, it.Title)
		}
		return strings.Join(names, ",")
	}
	if got := titles(""); got != "YearOnly,Quarter,Exact,Old,Forgotten" {
		t.Errorf("newest first: %s", got)
	}
	if got := titles("?sort=last_watched"); got != "Old,Exact,Quarter,YearOnly,Forgotten" {
		t.Errorf("oldest first must still end with unknown: %s", got)
	}
	if got := titles("?watch_year=2023"); got != "YearOnly,Quarter,Exact" {
		t.Errorf("watch_year=2023: %s", got)
	}

	res, err := http.Get(srv.URL + "/api/theaters")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var names []string
	_ = json.NewDecoder(res.Body).Decode(&names)
	if len(names) != 1 || names[0] != "Rex" {
		t.Errorf("theaters = %v", names)
	}
}

// Films with an unknown watch date end the list, newest release first, in
// both sort directions; a bare year stands in for a missing release date.
func TestHistoryUnknownDatesByRelease(t *testing.T) {
	st, srv := newApp(t)
	ctx := context.Background()
	m := model.Movie{Title: "Owned2003", TMDBID: 9, Year: 2003}
	if err := st.UpsertMovieSeed(ctx, &m); err != nil {
		t.Fatal(err)
	}
	var id int64
	_ = st.DB.QueryRow(`SELECT id FROM movies WHERE tmdb_id = 9`).Scan(&id)
	if _, err := st.DB.Exec(`UPDATE movies SET release_date = '2003-12-01' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddWatch(ctx, id, store.WatchInput{Precision: "unknown"}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceTraktWatched(ctx, []store.TraktWatched{
		{TraktID: 1, Title: "Dated", Year: 1990, Plays: 1, LastWatchedAt: 1_700_000_000},
		{TraktID: 2, Title: "Early2003", Year: 2003, Plays: 1},
		{TraktID: 3, Title: "YearOnly1999", Year: 1999, Plays: 1},
		{TraktID: 4, Title: "New2010", Year: 2010, Plays: 1},
	}); err != nil {
		t.Fatal(err)
	}
	_ = st.SaveTraktWatchedMeta(ctx, 2, store.TraktWatchedMeta{ReleaseDate: "2003-02-01"})
	_ = st.SaveTraktWatchedMeta(ctx, 4, store.TraktWatchedMeta{ReleaseDate: "2010-05-05"})
	for _, qs := range []string{"", "?sort=last_watched"} {
		res, err := http.Get(srv.URL + "/api/history" + qs)
		if err != nil {
			t.Fatal(err)
		}
		var out historyResp
		err = json.NewDecoder(res.Body).Decode(&out)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, it := range out.Items {
			got = append(got, it.Title)
		}
		if s := strings.Join(got, ","); s != "Dated,New2010,Owned2003,Early2003,YearOnly1999" {
			t.Errorf("%q: %s", qs, s)
		}
	}
}

// A film added by TMDB id (not in the library or on Trakt) gets a negative
// key; its viewings must be editable like any other, seat included.
func TestAddAndEditFilmOutsideTrakt(t *testing.T) {
	_, srv := newApp(t)
	send := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+"/api"+path, strings.NewReader(body))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	c, p := send(http.MethodPost, "/history/watches",
		`{"tmdb_id":14784,"title":"The Fall","year":2006,"watched_at":1764463500,"has_time":true,"location":"theater","theater":"Rex","seat":"G-11"}`)
	if c != http.StatusCreated || p["trakt_id"] != float64(-14784) || p["seat"] != "G-11" {
		t.Fatalf("add = %d %v", c, p)
	}
	path := fmt.Sprintf("/history/trakt/-14784/watches/%d", int64(p["id"].(float64)))
	c, p = send(http.MethodPut, path, `{"watched_at":1764463500,"has_time":true,"location":"theater","theater":"Rex","seat":"H-1, H-2"}`)
	if c != http.StatusOK || p["seat"] != "H-1, H-2" {
		t.Fatalf("edit = %d %v", c, p)
	}
}

// location=theater keeps films with any viewing in a theater; location=home
// those with any other viewing, including ones with no location recorded.
func TestHistoryLocationFilter(t *testing.T) {
	st, srv := newApp(t)
	ctx := context.Background()
	at := func(d int) int64 { return time.Date(2024, 5, d, 20, 0, 0, 0, time.Local).Unix() }
	if err := st.ReplaceTraktWatched(ctx, []store.TraktWatched{
		{TraktID: 1, Title: "Both", Plays: 1, LastWatchedAt: at(1)},
		{TraktID: 2, Title: "Cinema", Plays: 1, LastWatchedAt: at(2)},
		{TraktID: 3, Title: "Sofa", Plays: 1, LastWatchedAt: at(3)},
		{TraktID: 4, Title: "Unsaid", Plays: 1, LastWatchedAt: at(4)},
	}); err != nil {
		t.Fatal(err)
	}
	add := func(id int64, d int, loc string) {
		t.Helper()
		if _, err := st.AddFilmWatch(ctx, store.WatchedFilm{TraktID: id},
			store.WatchInput{WatchedAt: at(d), Location: loc}); err != nil {
			t.Fatal(err)
		}
	}
	add(1, 1, "theater") // the viewing Trakt logged
	add(1, 11, "home")
	add(2, 2, "theater")
	add(3, 3, "home")

	get := func(qs string) historyResp {
		t.Helper()
		res, err := http.Get(srv.URL + "/api/history" + qs)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out historyResp
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	names := func(r historyResp) string {
		var n []string
		for _, it := range r.Items {
			n = append(n, it.Title)
		}
		slices.Sort(n)
		return strings.Join(n, ",")
	}
	if got := names(get("?location=theater")); got != "Both,Cinema" {
		t.Errorf("theater: %s", got)
	}
	if got := names(get("?location=home")); got != "Both,Sofa,Unsaid" {
		t.Errorf("home: %s", got)
	}
	all := get("")
	if got := names(all); got != "Both,Cinema,Sofa,Unsaid" {
		t.Errorf("all: %s", got)
	}
	if l := all.Facets.Location; l["all"] != 4 || l["theater"] != 2 || l["home"] != 3 {
		t.Errorf("facets: %v", l)
	}
}
