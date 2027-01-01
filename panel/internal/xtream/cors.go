package xtream

import (
	"net/http"
	"path"
	"strconv"
	"strings"
)

// playerMux registers the players' routes: playlists, guide, player API and
// streams. A player on a web page of its own (another origin) may read them,
// as it may the stream servers (agent.viewerCORS): the login or a token is in
// the address or the form, no cookie is ever read, and no credentials are
// allowed. The header is on errors and redirects too. Nothing else of the
// panel gets it, above all not /api/….
type playerMux struct {
	mux  *http.ServeMux
	seen map[string]bool // paths with an OPTIONS route
}

func newPlayerMux(mux *http.ServeMux) playerMux {
	return playerMux{mux: mux, seen: map[string]bool{}}
}

func (m playerMux) HandleFunc(pattern string, f http.HandlerFunc) {
	m.handle(pattern, func(*http.Request) bool { return true }, f)
}

// handle registers f; only requests open says yes to are open to other origins.
func (m playerMux) handle(pattern string, open func(*http.Request) bool, f http.HandlerFunc) {
	m.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if open(r) {
			w.Header().Set("Access-Control-Allow-Origin", "*")
			w.Header().Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Retry-After")
		}
		f(w, r)
	})
	_, p, _ := strings.Cut(pattern, " ")
	if m.seen[p] {
		return
	}
	m.seen[p] = true
	m.mux.HandleFunc("OPTIONS "+p, func(w http.ResponseWriter, r *http.Request) {
		if !open(r) {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, HEAD, POST, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "*")
		h.Set("Access-Control-Max-Age", "86400")
		w.WriteHeader(http.StatusNoContent)
	})
}

// shortStream: /<user>/<password>/<id>[.ext] is a stream; the pattern also
// takes every other address of three parts.
func shortStream(r *http.Request) bool {
	file := r.PathValue("file")
	_, err := strconv.ParseInt(strings.TrimSuffix(file, path.Ext(file)), 10, 64)
	return err == nil && r.PathValue("username") != "api"
}
