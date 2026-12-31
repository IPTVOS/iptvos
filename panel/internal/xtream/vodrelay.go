package xtream

import (
	"context"
	"errors"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Relayed remote titles (vod_libraries.remote_mode = relay, migration 0125):
// the panel fetches the title's URL itself and passes the bytes on, with the
// player's Range requests, so a source locked to the panel's address works
// and the source stays hidden. The viewer holds a VOD session (a connection
// of the line) that is kept alive while bytes flow and ended when the line
// is kicked.
//
//	GET|HEAD /vodrelay/{token}            GET|HEAD /vodrelay/{token}/{file}
//
// The token is a play token (secure.PlayBox) of kind movie (ID = the title)
// or series (ID = the episode); libraryRedirect hands it out after the
// usual checks, and this handler repeats them per request.

const relayTouchEvery = 15 * time.Second

var relayClient = newRelayClient()

func newRelayClient() *http.Client {
	c := webhooks.GuardedClient(0)
	tr := c.Transport.(*http.Transport)
	tr.ResponseHeaderTimeout = 30 * time.Second
	tr.MaxIdleConnsPerHost = 8
	tr.IdleConnTimeout = 90 * time.Second
	tr.DisableCompression = true
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.User != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
			return errors.New("invalid media redirect")
		}
		req.Header.Del("Referer")
		return nil
	}
	return c
}

func (h *Handler) registerRelay(mux *http.ServeMux) {
	mux.HandleFunc("GET /vodrelay/{token}", h.vodRelay)
	mux.HandleFunc("HEAD /vodrelay/{token}", h.vodRelay)
	mux.HandleFunc("GET /vodrelay/{token}/{file}", h.vodRelay)
	mux.HandleFunc("HEAD /vodrelay/{token}/{file}", h.vodRelay)
}

// relayLink is the relay URL of a title or an episode for the line ("" when
// links cannot be sealed: the request is refused).
func (h *Handler) relayLink(r *http.Request, u *store.User, itemID, episodeID int64, container string) string {
	if h.links == nil {
		return ""
	}
	t := relayTerm(h.playlistToken(r, u)) // lifetime and address as in a playlist
	t.Kind, t.ID = secure.PlayMovie, itemID
	if episodeID > 0 {
		t.Kind, t.ID = secure.PlaySeries, episodeID
	}
	file := "video"
	if container != "" {
		file += "." + container
	}
	return panelBase(r) + "/vodrelay/" + h.links.Seal(t) + "/" + file
}

// relayTerm: every request of an app for a title, so every seek, gets a new
// link. Those of one hour are one playlist to linkOpens, and their lifetime
// starts at its end: it is never shorter than set.
func relayTerm(t secure.PlayToken) secure.PlayToken {
	if over := t.Issued % 3600; over > 0 {
		t.Issued += 3600 - over
	}
	return t
}

func (h *Handler) vodRelay(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) {
		return
	}
	if h.links == nil {
		http.NotFound(w, r)
		return
	}
	t, err := h.links.Open(r.PathValue("token"))
	if err != nil || (t.Kind != secure.PlayMovie && t.Kind != secure.PlaySeries) {
		h.failedLogin(r, "play")
		httpx.Text(w, r, h.b, http.StatusNotFound, "error.stream_not_found")
		return
	}
	ctx := r.Context()
	u, err := h.auth.UserByID(ctx, t.LineID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && secure.PasswordFingerprint(u.PasswordHash) != t.PassFP) {
		httpx.Text(w, r, h.b, http.StatusForbidden, "error.link_expired")
		return
	}
	if err != nil {
		h.authError(w, r, err)
		return
	}
	if !h.linkOpens(ctx, t, httpx.ClientIP(r), time.Now()) {
		httpx.Text(w, r, h.b, http.StatusForbidden, "error.link_reload")
		return
	}
	if err = auth.CheckAccount(u); err == nil {
		err = h.auth.CheckClient(ctx, u, httpx.ClientIP(r), r.UserAgent())
	}
	if err != nil {
		h.playError(w, r, err)
		return
	}
	var itemID, episodeID int64
	if t.Kind == secure.PlaySeries {
		episodeID = t.ID
	} else {
		itemID = t.ID
	}
	if !h.libraryAccess(ctx, u, itemID, episodeID) {
		httpx.Text(w, r, h.b, http.StatusNotFound, "error.stream_not_found")
		return
	}
	f, err := h.st.BestFile(ctx, itemID, episodeID)
	if err != nil || f.SourceURL == "" || strings.HasPrefix(f.SourceURL, "engine://") {
		httpx.Text(w, r, h.b, http.StatusNotFound, "error.stream_not_found")
		return
	}
	h.auth.Observe(ctx, u, httpx.ClientIP(r), r.UserAgent())
	// the viewer's session: a connection of the line, replaced / refused by the usual rules
	tag := ""
	if r.Method != http.MethodHead {
		tag, err = h.vodSession(r, u, itemID, episodeID)
		if err != nil {
			h.playError(w, r, err)
			return
		}
		if rg := r.Header.Get("Range"); rg == "" || strings.HasPrefix(rg, "bytes=0-") {
			go h.countPlay(u.ID, itemID, episodeID)
		}
	}
	keep := func(n int64) bool { return h.relayTouch(tag, n) }
	proxyRemote(w, r, f.SourceURL, keep)
}

// relayTouch keeps the session alive with the bytes delivered so far and
// says whether delivery may go on (false: the session was ended).
func (h *Handler) relayTouch(tag string, bytes int64) bool {
	if tag == "" {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if ended, err := h.c.VODEnded(ctx, []string{tag}); err == nil && ended[tag] {
		return false
	}
	if s, ok, err := h.c.VODSessionByTag(ctx, tag); err == nil && ok {
		_ = h.c.TouchVODSession(ctx, s, bytes)
		_ = h.c.RefreshConnection(ctx, s.UserID, s.Member())
	}
	return true
}

// proxyRemote fetches src with the player's range and passes the answer on.
// keep is called with the bytes sent so far every relayTouchEvery; false
// stops the delivery.
func proxyRemote(w http.ResponseWriter, r *http.Request, src string, keep func(int64) bool) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, r.Method, src, nil)
	if err != nil {
		http.Error(w, "bad source", http.StatusBadGateway)
		return
	}
	for _, k := range []string{"Range", "If-Range", "If-None-Match", "If-Modified-Since"} {
		if v := r.Header.Get(k); v != "" {
			req.Header.Set(k, v)
		}
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity")
	ua := r.UserAgent()
	if ua == "" {
		ua = "VLC/3.0.20 LibVLC/3.0.20"
	}
	req.Header.Set("User-Agent", ua)
	resp, err := relayClient.Do(req)
	if err != nil {
		http.Error(w, "source unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	h := w.Header()
	switch {
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent || resp.StatusCode == http.StatusNotModified:
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
		if v := resp.Header.Get("Content-Range"); v != "" {
			h.Set("Content-Range", v)
		}
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	default:
		http.Error(w, "source answered "+strconv.Itoa(resp.StatusCode), http.StatusBadGateway)
		return
	}
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if media == "" && resp.Header.Get("Content-Type") == "" {
		media = "application/octet-stream"
	}
	if !(strings.HasPrefix(media, "video/") || strings.HasPrefix(media, "audio/") || media == "application/octet-stream" || media == "application/mp4") || strings.Contains(media, "mpegurl") {
		http.Error(w, "unsupported media", http.StatusBadGateway)
		return
	}
	h.Set("Content-Type", media)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	for _, k := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(k); v != "" {
			h.Set(k, v)
		}
	}
	if h.Get("Accept-Ranges") == "" && resp.StatusCode == http.StatusPartialContent {
		h.Set("Accept-Ranges", "bytes")
	}
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead || resp.StatusCode == http.StatusNotModified {
		return
	}
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 256<<10)
	var sent int64
	last := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Second))
			if _, werr := w.Write(buf[:n]); werr != nil {
				return // the player went away
			}
			sent += int64(n)
			if flusher != nil {
				flusher.Flush()
			}
		}
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) && keep != nil {
				keep(sent)
			}
			return
		}
		if keep != nil && time.Since(last) >= relayTouchEvery {
			last = time.Now()
			if !keep(sent) {
				return
			}
		}
	}
}
