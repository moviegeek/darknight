package metadata

import (
	"context"
	"errors"
	"strings"

	"github.com/moviegeek/darknight/internal/model"
	"github.com/moviegeek/darknight/internal/store"
	"github.com/moviegeek/darknight/internal/tmdb"
)

// LookupTraktMeta resolves display metadata (poster, bilingual titles,
// runtime, rating, countries) for a Trakt watched entry that is not in the
// library. Nothing is written to the movies table - the result goes to the
// trakt_watched mirror. Uses the same TMDB cache as library enrichment.
//
// Returns (nil, nil) when offline or when TMDB has no match.
func (e *Enricher) LookupTraktMeta(ctx context.Context, tmdbID int64, imdbID, title string, year int) (*store.TraktWatchedMeta, error) {
	if !e.Enabled() {
		return nil, nil
	}
	probe := &model.Movie{TMDBID: tmdbID, IMDBID: imdbID, Title: title, Year: year}
	d, err := e.fetchMovie(ctx, probe, false)
	if err != nil {
		if errors.Is(err, tmdb.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}

	meta := &store.TraktWatchedMeta{
		OriginalTitle:    d.OriginalTitle,
		TitleEn:          d.Title,
		OriginalLanguage: d.OriginalLanguage,
		PosterPath:       d.PosterPath,
		Runtime:          d.Runtime,
		VoteAverage:      d.VoteAverage,
		ReleaseDate:      d.ReleaseDate,
	}
	var codes []string
	for _, c := range d.ProductionCountries {
		if c.ISO3166_1 != "" {
			codes = append(codes, c.ISO3166_1)
		}
	}
	if len(codes) == 0 {
		codes = d.OriginCountry
	}
	if len(codes) > 0 {
		meta.Country = codes[0]
		meta.Countries = strings.Join(codes, ",")
	}
	if isChineseLang(d.OriginalLanguage) {
		meta.TitleZh = d.OriginalTitle
	} else if e.TMDB.LanguageAlt != "" {
		if zh, err := e.fetchTitle(ctx, d.ID, e.TMDB.LanguageAlt, false); err == nil {
			meta.TitleZh = zh
		} else {
			e.Logger.Warn("tmdb secondary title", "tmdb_id", d.ID, "err", err)
		}
	}
	return meta, nil
}
