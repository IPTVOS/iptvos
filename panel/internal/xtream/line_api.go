package xtream

import (
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Line-facing API for apps and the web player; credentials as in
// player_api.php (username / password as query or form values).
//
//	GET  /api/line/lookup?q=&kind=movie|series&language=de   TMDB search with availability
//	GET  /api/line/requests                                  own requests
//	POST /api/line/requests   kind, tmdb_id, language, note
//	POST /api/line/reports    target (channel | movie | series | episode), id (XC stream / series id), reason, message
//	POST /api/line/adult/unlock  pin                         check the adult PIN (web player lock)
//	POST /api/line/adult/pin     pin (current, if set), new_pin
//	GET  /api/line/search?q=&limit=                          channels, films and series by name (search.go)
//	GET  /api/line/cards?channel=                            the card to draw over the channel now (cards.go)
func (h *Handler) registerLineAPI(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/line/adult/unlock", h.lineAuth(h.lineAdultUnlock))
	mux.HandleFunc("POST /api/line/adult/pin", h.lineAuth(h.lineAdultPin))
	// requests and reports (/api/line/lookup, requests, reports): package account
	mux.HandleFunc("GET /api/line/guide", h.lineAuth(h.lineGuide))
	mux.HandleFunc("GET /api/line/progress", h.lineAuth(h.lineProgress))
	mux.HandleFunc("POST /api/line/progress", h.lineAuth(h.lineSaveProgress))
	mux.HandleFunc("GET /api/line/search", h.lineAuth(h.lineSearch)) // search.go
	mux.HandleFunc("GET /api/line/cards", h.lineAuth(h.lineCards))   // cards.go
}

// lineAuth authenticates the line like player_api.php does.
func (h *Handler) lineAuth(next func(http.ResponseWriter, *http.Request, *store.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.gate(w, r) {
			return
		}
		_ = r.ParseForm()
		w.Header().Set("Cache-Control", "no-store")
		u, r, err := h.authenticate(r, r.Form.Get("username"), r.Form.Get("password"))
		if err != nil {
			h.authError(w, r, err)
			return
		}
		next(w, withAsks(r, asksParam(r)), u)
	}
}

// LineAuth is lineAuth for the line API routes of package account.
func (h *Handler) LineAuth(next func(http.ResponseWriter, *http.Request, *store.User)) http.HandlerFunc {
	return h.lineAuth(next)
}
