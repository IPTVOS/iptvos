// Package httpx holds small HTTP helpers shared by all handlers.
package httpx

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Error writes a localized JSON error: {"error":{"code":key,"message":...}}.
// Under /api/v1/ the code is the stable v1 code of key (V1Code).
func Error(w http.ResponseWriter, r *http.Request, b *i18n.Bundle, status int, key string, args ...string) {
	var body errorBody
	body.Error.Code = key
	if IsV1(r.URL.Path) {
		body.Error.Code = V1Code(key, status)
	}
	body.Error.Message = noDetail.ReplaceAllString(b.T(i18n.LangFrom(r.Context()), key, args...), "")
	JSON(w, status, body)
}

// noDetail is the end of "Bad request: {detail}" when nothing more is known.
var noDetail = regexp.MustCompile(`\s*:\s*\{detail\}$`)

// Text writes a localized plain-text error (used by M3U / stream endpoints,
// which players expect to be non-JSON).
func Text(w http.ResponseWriter, r *http.Request, b *i18n.Bundle, status int, key string, args ...string) {
	http.Error(w, b.T(i18n.LangFrom(r.Context()), key, args...), status)
}

// Middleware: language resolution, panic recovery and request logging.
func Middleware(b *i18n.Bundle, log *i18n.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		r = r.WithContext(i18n.WithLang(r.Context(), b.ForRequest(r, "")))
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		clientip.Note(r)
		defer func() {
			if p := recover(); p != nil {
				if p == http.ErrAbortHandler { // the handler breaks its answer off on purpose
					panic(p)
				}
				log.Error("log.panic", "error", toString(p), "stack", string(debug.Stack()))
				Error(rec, r, b, http.StatusInternalServerError, "error.internal")
			}
			log.Debug("log.request", "method", r.Method, "path", LogPath(r),
				"status", strconv.Itoa(rec.status), "duration", time.Since(start).String())
		}()
		next.ServeHTTP(rec, r)
		rec.private() // an empty answer: the header goes out after the handler
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool // the header is out (or about to be)
}

// private keeps an answer that names no caching of its own out of every
// shared cache (Cache-Control: no-store): an answer belongs to the one who
// asked, also behind a CDN that is told to cache everything. Files that may
// be cached say so themselves.
func (s *statusRecorder) private() {
	if !s.wrote {
		s.wrote = true
		if h := s.Header(); h.Get("Cache-Control") == "" {
			h.Set("Cache-Control", "no-store")
		}
	}
}

func (s *statusRecorder) WriteHeader(code int) {
	s.private()
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(p []byte) (int, error) {
	s.private()
	return s.ResponseWriter.Write(p)
}

// Flush and Unwrap let streaming handlers (http.Flusher, http.ResponseController
// write deadlines) reach the real writer through the recorder.
func (s *statusRecorder) Flush() {
	s.private()
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func toString(v any) string {
	if e, ok := v.(error); ok {
		return e.Error()
	}
	if s, ok := v.(string); ok {
		return s
	}
	return "panic"
}

// LogPath is the request path for logs: the route pattern when the path can
// carry credentials (line playlists and streams put user and password in it).
func LogPath(r *http.Request) string {
	if r.Pattern != "" && strings.Contains(r.Pattern, "{password}") {
		return r.Pattern
	}
	return r.URL.Path
}

// ---- who the request came from: package clientip, wrapped for the callers here ----

// SetTrustedProxies parses "127.0.0.1,::1,10.0.0.0/8" (IPs or CIDR ranges).
func SetTrustedProxies(list string) error { return clientip.SetTrustedProxies(list) }

// FromTrustedProxy reports whether the request came through a trusted proxy.
func FromTrustedProxy(r *http.Request) bool { return clientip.FromTrustedProxy(r) }

// ClientIP returns the client's IP (clientip.ClientIP).
func ClientIP(r *http.Request) string { return clientip.ClientIP(r) }

// IsHTTPS reports whether the client used HTTPS (directly or via a trusted proxy).
func IsHTTPS(r *http.Request) bool { return clientip.IsHTTPS(r) }

// Scheme is "https" or "http" as seen by the client.
func Scheme(r *http.Request) string { return clientip.Scheme(r) }

// SetEdgeNetworks sets the networks of the CDN (nil / empty = none known).
func SetEdgeNetworks(list []netip.Prefix) { clientip.SetEdgeNetworks(list) }

// SetEdgeMode says whether the operator runs the panel behind the CDN.
func SetEdgeMode(on bool) { clientip.SetEdgeMode(on) }

// EdgeOn reports whether the operator runs the panel behind the CDN.
func EdgeOn() bool { return clientip.EdgeOn() }

// EdgeWait is how long an answer may take to begin behind the CDN. Cloudflare
// gives up when the server has sent nothing for its Proxy Read Timeout (125
// seconds by its documentation, error 524); what takes longer is cut short
// well before that and the client asked to come back.
const EdgeWait = 90 * time.Second

// ViaEdge reports whether the request came through the CDN.
func ViaEdge(r *http.Request) bool { return clientip.ViaEdge(r) }
