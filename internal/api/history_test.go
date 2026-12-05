package api_test

import (
	"context"
	"encoding/json"
	"net/http"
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
