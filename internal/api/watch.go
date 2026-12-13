package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/moviegeek/darknight/internal/store"
)

// watchReq is the body of both adding and editing a watch record. See
// store.WatchInput for which fields go with which precision.
type watchReq struct {
	Precision string `json:"precision"`  // day (default) | month | quarter | year | unknown
	WatchedAt int64  `json:"watched_at"` // unix seconds; day precision
	HasTime   bool   `json:"has_time"`   // true when a clock time was supplied
	Period    string `json:"period"`     // "2023-06" | "2023-Q2" | "2023"
	Location  string `json:"location"`   // "" | home | theater
	Theater   string `json:"theater"`    // optional, theater only
	Screen    string `json:"screen"`     // optional, theater only: "Screen 10"
	Seat      string `json:"seat"`       // optional, theater only: "G-11"
	People    int    `json:"people"`     // people watching together, counting me; 0 or 1 = alone
}

func decodeWatch(w http.ResponseWriter, r *http.Request) (in store.WatchInput, ok bool) {
	var req watchReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return in, false
	}
	return store.WatchInput(req), true
}

// writeWatchError maps a store error from adding or editing a watch record.
func writeWatchError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrInvalidWatch):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "watch not found")
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

// listWatches returns every viewing of a movie (newest first). Status-only
// Trakt marks appear as a single synthetic entry with id=0.
func (a *API) listWatches(w http.ResponseWriter, r *http.Request) {
	id, err := parseInt64(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := a.Store.GetMovie(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "movie not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	plays, err := a.Store.ListWatchHistory(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, plays)
}

// addWatch records a manual viewing and marks the movie watched.
func (a *API) addWatch(w http.ResponseWriter, r *http.Request) {
	id, err := parseInt64(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	in, ok := decodeWatch(w, r)
	if !ok {
		return
	}
	if _, err := a.Store.GetMovie(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "movie not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	play, err := a.Store.AddWatch(r.Context(), id, in)
	if err != nil {
		writeWatchError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, play)
}

// updateWatch edits the date and location of one viewing. wid 0 edits the
// viewing that has no record yet (a Trakt mark), which creates the record.
func (a *API) updateWatch(w http.ResponseWriter, r *http.Request) {
	id, err := parseInt64(r, "id")
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid movie id")
		return
	}
	a.putWatch(w, r, store.WatchedFilm{MovieID: id})
}

// updateTraktWatch is updateWatch for a film that is not in the local index;
// {id} is its Trakt id.
func (a *API) updateTraktWatch(w http.ResponseWriter, r *http.Request) {
	id, err := parseInt64(r, "id")
	if err != nil || id == 0 {
		writeError(w, http.StatusBadRequest, "invalid trakt id")
		return
	}
	a.putWatch(w, r, store.WatchedFilm{TraktID: id})
}

func (a *API) putWatch(w http.ResponseWriter, r *http.Request, film store.WatchedFilm) {
	wid, err := parseInt64(r, "wid")
	if err != nil || wid < 0 {
		writeError(w, http.StatusBadRequest, "invalid watch id")
		return
	}
	in, ok := decodeWatch(w, r)
	if !ok {
		return
	}
	play, err := a.Store.UpdateWatch(r.Context(), film, wid, in)
	if err != nil {
		writeWatchError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, play)
}

// addTraktWatch records a viewing of a film that is not in the local index;
// {id} is its Trakt id.
func (a *API) addTraktWatch(w http.ResponseWriter, r *http.Request) {
	id, err := parseInt64(r, "id")
	if err != nil || id == 0 {
		writeError(w, http.StatusBadRequest, "invalid trakt id")
		return
	}
	in, ok := decodeWatch(w, r)
	if !ok {
		return
	}
	play, err := a.Store.AddFilmWatch(r.Context(), store.WatchedFilm{TraktID: id}, in)
	if err != nil {
		writeWatchError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, play)
}

// addFilmWatch records a viewing of any film by TMDB id, adding the film to
// the watch history when it is in neither the library nor the Trakt mirror.
// Body: the watch fields plus tmdb_id, title and year.
func (a *API) addFilmWatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		watchReq
		TMDBID int64  `json:"tmdb_id"`
		Title  string `json:"title"`
		Year   int    `json:"year"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	film, err := a.Store.WatchedFilmByTMDB(r.Context(), req.TMDBID, strings.TrimSpace(req.Title), req.Year)
	if err != nil {
		writeWatchError(w, err)
		return
	}
	play, err := a.Store.AddFilmWatch(r.Context(), film, store.WatchInput(req.watchReq))
	if err != nil {
		writeWatchError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, play)
}

// listTheaters returns the theater names entered so far, for the watch
// dialog's suggestions.
func (a *API) listTheaters(w http.ResponseWriter, r *http.Request) {
	names, err := a.Store.ListTheaters(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, names)
}

// deleteWatch removes one viewing. Path param wid=0 (or "latest") deletes the
// most recent play; otherwise the specific history id is removed.
func (a *API) deleteWatch(w http.ResponseWriter, r *http.Request) {
	movieID, err := parseInt64(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	widRaw := chi.URLParam(r, "wid")
	var playID int64
	if widRaw == "" || widRaw == "latest" {
		playID = 0
	} else {
		playID, err = parseInt64(r, "wid")
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if err := a.Store.DeleteWatch(r.Context(), movieID, playID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "watch not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
