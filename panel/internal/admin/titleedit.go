package admin

import (
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/logos"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Details of movies, series, seasons and episodes edited by hand. A field
// typed here is the operator's own: no reload, refresh or fixed match writes
// it again until it is given back ("release").
//
//	PATCH /api/admin/titles/{id}/details             {title, year, release_date, overview, genres, actors, director, runtime, rating, country, trailer, poster, backdrop, release}
//	PATCH /api/admin/titles/{id}/episodes/{episode}  {title, overview, air_date, still, release}
//	PUT   /api/admin/titles/{id}/seasons/{season}    {name, overview, poster}
//	POST  /api/admin/titles/picture                  a PNG / JPEG body → {"url"}, like a channel logo's upload
//
// Matching rules (a new title called like this is looked up as …):
//
//	GET    /api/admin/vod/match-rules
//	POST   /api/admin/vod/match-rules {kind, title, search_title | tmdb_id}
//	DELETE /api/admin/vod/match-rules/{id}
func (h *Handler) registerTitleEdit(mux *http.ServeMux) {
	mux.HandleFunc("PATCH /api/admin/titles/{id}/details", h.protect(h.editTitle))
	mux.HandleFunc("PATCH /api/admin/titles/{id}/episodes/{episode}", h.protect(h.editEpisode))
	mux.HandleFunc("PUT /api/admin/titles/{id}/seasons/{season}", h.protect(h.editSeason))
	mux.HandleFunc("POST /api/admin/titles/picture", h.protect(h.uploadTitlePicture))
	mux.HandleFunc("GET /api/admin/vod/match-rules", h.protect(h.listMatchRules))
	mux.HandleFunc("POST /api/admin/vod/match-rules", h.protect(h.addMatchRule))
	mux.HandleFunc("DELETE /api/admin/vod/match-rules/{id}", h.protect(h.deleteMatchRule))
}

// a YouTube video's key, alone or in one of YouTube's addresses
var (
	trailerKey = regexp.MustCompile(`^[A-Za-z0-9_-]{6,20}$`)
	trailerURL = regexp.MustCompile(`^https?://(?:www\.|m\.)?(?:youtube\.com/(?:watch\?(?:[^#]*&)?v=|embed/)|youtu\.be/)([A-Za-z0-9_-]{6,20})(?:[?&#/].*)?$`)
)

// line is a one-line text of at most max characters, trimmed.
func line(s *string, max int) bool {
	if s == nil {
		return true
	}
	*s = strings.TrimSpace(*s)
	return utf8.RuneCountInString(*s) <= max && !hasControl(*s)
}

// text is a text of several lines.
func text(s *string, max int) bool {
	if s == nil {
		return true
	}
	*s = strings.TrimSpace(strings.ReplaceAll(*s, "\r\n", "\n"))
	return utf8.RuneCountInString(*s) <= max && !hasControl(strings.ReplaceAll(*s, "\n", ""))
}

func day(s *string) bool {
	if s == nil || *s == "" {
		return true
	}
	t, err := time.Parse(time.DateOnly, *s)
	return err == nil && t.Year() >= 1870 && t.Year() <= 2100
}

func known(release, fields []string) bool {
	for _, f := range release {
		if !slices.Contains(fields, f) {
			return false
		}
	}
	return true
}

// editable: the title id of the request, when its details can be edited
// (answered otherwise). Adult Content's titles are not: their details are
// written by that module alone.
func (h *Handler) editable(w http.ResponseWriter, r *http.Request) (*store.VODItem, bool) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return nil, false
	}
	it, err := h.st.ItemByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return nil, false
	}
	lib, err := h.st.LibraryByID(r.Context(), it.LibraryID)
	if err != nil {
		h.fail(w, r, err)
		return nil, false
	}
	if lib.Adult {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.title_edit_adult")
		return nil, false
	}
	return it, true
}

func (h *Handler) editTitle(w http.ResponseWriter, r *http.Request) {
	it, ok := h.editable(w, r)
	if !ok {
		return
	}
	var in store.ItemEdit
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	switch {
	case !line(in.Title, 300) || in.Title != nil && *in.Title == "":
		h.badRequest(w, r, "title: 1 to 300 characters")
		return
	case in.Year != nil && *in.Year != 0 && (*in.Year < 1870 || *in.Year > 2100):
		h.badRequest(w, r, "year: 1870 to 2100, or 0 for none")
		return
	case !day(in.ReleaseDate):
		h.badRequest(w, r, "release_date: YYYY-MM-DD")
		return
	case !text(in.Overview, 4000):
		h.badRequest(w, r, "overview: at most 4000 characters")
		return
	case !line(in.Actors, 1000) || !line(in.Director, 300) || !line(in.Country, 100):
		h.badRequest(w, r, "actors (1000), director (300), country (100): too long")
		return
	case in.Runtime != nil && (*in.Runtime < 0 || *in.Runtime > 1500):
		h.badRequest(w, r, "runtime: 0 to 1500 minutes")
		return
	case in.Rating != nil && (*in.Rating < 0 || *in.Rating > 10):
		h.badRequest(w, r, "rating: 0 to 10")
		return
	case in.Age != nil && *in.Age != "" && !validAge(*in.Age):
		h.badRequest(w, r, "age: 0 to 21, or empty for none")
		return
	case in.Poster != nil && !validLogo(*in.Poster) || in.Backdrop != nil && !validLogo(*in.Backdrop):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.picture_url")
		return
	case !known(in.Release, store.ItemFields):
		h.badRequest(w, r, "release: unknown field")
		return
	}
	if in.Genres != nil {
		g := []string{}
		for _, x := range *in.Genres {
			if !line(&x, 60) {
				h.badRequest(w, r, "genres: at most 60 characters each")
				return
			}
			if x != "" && !slices.Contains(g, x) {
				g = append(g, x)
			}
		}
		if len(g) > 12 {
			h.badRequest(w, r, "genres: at most 12")
			return
		}
		in.Genres = &g
	}
	if in.Trailer != nil {
		v := strings.TrimSpace(*in.Trailer)
		if m := trailerURL.FindStringSubmatch(v); m != nil {
			v = m[1]
		}
		if v != "" && !trailerKey.MatchString(v) {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.trailer_invalid")
			return
		}
		in.Trailer = &v
	}
	if err := h.st.EditItem(r.Context(), it.ID, in); err != nil {
		h.fail(w, r, err)
		return
	}
	h.vod.Invalidate() // the players see it now
	if in.Genres != nil || slices.Contains(in.Release, "genres") {
		h.vod.WakeAutoCategories()
	}
	h.titleEdited(w, r, it.ID)
}

// titleEdited answers with the title as it is now.
func (h *Handler) titleEdited(w http.ResponseWriter, r *http.Request, id int64) {
	it, err := h.st.ItemByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, it)
}

func (h *Handler) editEpisode(w http.ResponseWriter, r *http.Request) {
	it, ok := h.editable(w, r)
	if !ok {
		return
	}
	ep, err := strconv.ParseInt(r.PathValue("episode"), 10, 64)
	if err != nil {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in store.EpisodeEdit
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	switch {
	case !line(in.Title, 300):
		h.badRequest(w, r, "title: at most 300 characters")
		return
	case !text(in.Overview, 4000):
		h.badRequest(w, r, "overview: at most 4000 characters")
		return
	case !day(in.AirDate):
		h.badRequest(w, r, "air_date: YYYY-MM-DD")
		return
	case in.Still != nil && !validLogo(*in.Still):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.picture_url")
		return
	case !known(in.Release, store.EpisodeFields):
		h.badRequest(w, r, "release: unknown field")
		return
	}
	if err := h.st.EditEpisode(r.Context(), it.ID, ep, in); err != nil {
		h.fail(w, r, err)
		return
	}
	h.vod.Invalidate()
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) editSeason(w http.ResponseWriter, r *http.Request) {
	it, ok := h.editable(w, r)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("season"))
	if err != nil || n < 0 || it.Kind != "series" {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	var in struct {
		Name     string `json:"name"`
		Overview string `json:"overview"`
		Poster   string `json:"poster"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if !line(&in.Name, 120) || !text(&in.Overview, 4000) {
		h.badRequest(w, r, "name (120) or overview (4000): too long")
		return
	}
	if !validLogo(in.Poster) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.picture_url")
		return
	}
	if err := h.st.SetSeason(r.Context(), it.ID, store.Season{Season: n, Name: in.Name, Overview: in.Overview, Poster: in.Poster}); err != nil {
		h.fail(w, r, err)
		return
	}
	h.vod.Invalidate()
	w.WriteHeader(http.StatusNoContent)
}

// uploadTitlePicture: a poster, backdrop or episode picture of one's own. It
// is used once a title is saved with its address.
func (h *Handler) uploadTitlePicture(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, logos.MaxUpload))
	if err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.picture_invalid")
		return
	}
	u, err := h.logos.SaveTitlePicture(data)
	if errors.Is(err, logos.ErrImage) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.picture_invalid")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, map[string]string{"url": u})
}

// ---- matching rules ------------------------------------------------------------------------

func (h *Handler) listMatchRules(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.MatchRules(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

const maxMatchRules = 500

func (h *Handler) addMatchRule(w http.ResponseWriter, r *http.Request) {
	var in store.MatchRule
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.ID = 0
	if !titleKind(in.Kind) || !line(&in.Title, 300) || in.Title == "" || !line(&in.SearchTitle, 300) || in.TMDB < 0 ||
		(in.SearchTitle == "") == (in.TMDB == 0) {
		h.badRequest(w, r, "kind (movie, series), title, and either search_title or tmdb_id are required")
		return
	}
	if list, err := h.st.MatchRules(r.Context()); err == nil && len(list) >= maxMatchRules {
		h.badRequest(w, r, "at most 500 rules")
		return
	}
	m, err := h.st.SaveMatchRule(r.Context(), in)
	if errors.Is(err, store.ErrConflict) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.match_rule_exists")
		return
	}
	if errors.Is(err, store.ErrInvalid) { // nothing but tags, a year or punctuation
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.match_rule_title")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, m)
}

func (h *Handler) deleteMatchRule(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	if err := h.st.DeleteMatchRule(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// validAge: an age rating as a number from 0 to 21.
func validAge(v string) bool {
	n, err := strconv.Atoi(v)
	return err == nil && n >= 0 && n <= 21 && strconv.Itoa(n) == v
}
