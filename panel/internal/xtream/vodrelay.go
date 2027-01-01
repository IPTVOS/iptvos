package xtream

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/pace"
	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/refusals"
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

// TitleSources says how a title is asked for at its provider (package
// provider: user agent, headers, proxy).
type TitleSources interface {
	TitleSource(ctx context.Context, rawURL string, req store.SourceRequest, providerID int64) (vodremote.Source, error)
}

// TitleSlots is the providers' connection limit for titles the panel passes
// on (streamlink.Engine).
type TitleSlots interface {
	PanelTitle(ctx context.Context, line int64, ip, session string, title uint64, provider int64, src *vodremote.Source) (release func(), err error)
}

// titleViewer is who a title is passed on to: the line, its session (""
// without one) and a number for the title.
type titleViewer struct {
	line  int64
	tag   string
	title uint64
}

// Fetches counts what the lines fetch of the library (restream.Fetches).
type Fetches interface {
	Add(line, itemID, episodeID, n, size int64)
}

// SetFetches plugs in the count of the titles the panel passes on.
func (h *Handler) SetFetches(f Fetches) { h.fetches = f }

// VODPacer is the engine's setting for the films' pace (streamlink.Engine).
type VODPacer interface{ VODPace() int }

// filmAnswer is a library title on its way to a line's viewer: sent at
// about watching speed (package pace), and counted.
type filmAnswer struct {
	*pace.Writer
	count func(n, size int64)
	size  int64
}

// SetSize is told the file's size once its source said it.
func (f *filmAnswer) SetSize(n int64) {
	f.size = n
	f.Writer.SetSize(n)
}

func (f *filmAnswer) Write(b []byte) (int, error) {
	n, err := f.Writer.Write(b)
	if f.count != nil && n > 0 {
		f.count(int64(n), f.size)
	}
	return n, err
}

// film paces a library title by the setting the stream servers follow too,
// and counts what goes out of it. A viewer is the line at an address on a
// title, as on the stream servers. Restream lines are sold to fetch films:
// never paced.
func (h *Handler) film(r *http.Request, w http.ResponseWriter, u *store.User, f *store.PlayFile, itemID, episodeID int64) *filmAnswer {
	t := pace.Title{}
	if p, ok := h.engine2.(VODPacer); ok && u.Kind != "restream" {
		t.Multiple = p.VODPace()
	}
	if r.URL.Query().Get("u") == "" { // not a piece of an HLS title: its size says nothing about the title's bitrate
		t.DurationMS = f.DurationMS
	}
	key := strconv.FormatInt(u.ID, 10) + "/" + strconv.FormatInt(itemID, 10) + "/" + strconv.FormatInt(episodeID, 10) + "/" + httpx.ClientIP(r)
	out := &filmAnswer{Writer: h.pace.Writer(r.Context(), w, key, t)}
	if h.fetches != nil {
		out.count = func(n, size int64) { h.fetches.Add(u.ID, itemID, episodeID, n, size) }
	}
	return out
}

// SetTitleSources plugs in the providers.
func (h *Handler) SetTitleSources(t TitleSources) { h.titles = t }

func (h *Handler) registerRelay(mux playerMux) {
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
		h.auth.RefusedRequest(refusals.BadLink, httpx.ClientIP(r)) // the link itself is not kept
		httpx.Text(w, r, h.b, http.StatusNotFound, "error.stream_not_found")
		return
	}
	ctx := r.Context()
	u, err := h.auth.UserByID(ctx, t.LineID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && secure.PasswordFingerprint(u.PasswordHash) != t.PassFP) {
		h.auth.RefusedRequest(refusals.BadLink, httpx.ClientIP(r))
		httpx.Text(w, r, h.b, http.StatusForbidden, "error.link_expired")
		return
	}
	if err != nil {
		h.authError(w, r, err)
		return
	}
	if !h.linkOpens(ctx, t, httpx.ClientIP(r), time.Now()) {
		h.auth.RefusedLine(refusals.BadLink, u, httpx.ClientIP(r))
		httpx.Text(w, r, h.b, http.StatusForbidden, "error.link_reload")
		return
	}
	if err = auth.CheckAccount(u); err != nil {
		h.auth.Refused(ctx, u, err, httpx.ClientIP(r))
	} else {
		err = h.auth.CheckClient(ctx, u, httpx.ClientIP(r), r.UserAgent()) // remembers its own refusals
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
		if rg := r.Header.Get("Range"); r.URL.Query().Get("u") == "" && (rg == "" || strings.HasPrefix(rg, "bytes=0-")) {
			go h.countPlay(u.ID, itemID, episodeID)
		}
	}
	h.relayTitle(h.film(r, w, u, f, itemID, episodeID), r, strconv.Itoa(int(t.Kind))+"/"+strconv.FormatInt(t.ID, 10), f.SourceURL, f.SourceRequest, f.ProviderID,
		titleViewer{u.ID, tag, uint64(t.Kind)<<60 | uint64(t.ID)},
		r.URL.Query().Get("u"), func(sealed, ext string) string { return "video" + ext + "?u=" + sealed })
}

// relayTitle passes a title on for session tag.
func (h *Handler) relayTitle(w http.ResponseWriter, r *http.Request, id, rawURL string, req store.SourceRequest, provider int64, v titleViewer,
	sealed string, link func(sealed, ext string) string) {
	tag := v.tag
	src := vodremote.Source{URL: rawURL, UserAgent: req.UserAgent}
	if h.titles != nil {
		var err error
		if src, err = h.titles.TitleSource(r.Context(), rawURL, req, provider); err != nil {
			h.log.Warn("log.request_failed", "method", r.Method, "path", "/vodrelay", "error", err.Error())
			w.Header().Set("Retry-After", "30")
			httpx.Text(w, r, h.b, http.StatusServiceUnavailable, "error.stream_server_unavailable")
			return
		}
	}
	if ts, ok := h.engine2.(TitleSlots); ok && provider != 0 { // a connection of the provider while the title is read
		session := v.tag
		if session == "" {
			session = strconv.FormatInt(v.line, 10) + "-" + httpx.ClientIP(r) + "-" + id
		}
		ctx := r.Context()
		if sealed != "" {
			ctx = vodremote.Playlist(ctx)
		}
		release, err := ts.PanelTitle(ctx, v.line, httpx.ClientIP(r), session, v.title, provider, &src)
		if err != nil {
			h.log.Warn("log.request_failed", "method", r.Method, "path", "/vodrelay", "error", err.Error())
			w.Header().Set("Retry-After", "10")
			key := "error.stream_server_unavailable"
			var busy interface{ ProviderBusy() }
			if errors.As(err, &busy) {
				key = "error.provider_connections_full"
			}
			httpx.Text(w, r, h.b, http.StatusServiceUnavailable, key)
			return
		}
		defer release()
	}
	var total int64
	last := time.Now()
	rc := http.NewResponseController(w)
	var size func(int64)
	if f, ok := w.(*filmAnswer); ok {
		size = f.SetSize
	}
	err := h.relay.Serve(deadlined{w, rc}, r, vodremote.Request{Source: src, ID: id, Sealed: sealed, Link: link, Size: size, Sent: func(n int) bool {
		if total += int64(n); time.Since(last) < relayTouchEvery {
			return true
		}
		last = time.Now()
		return h.relayTouch(tag, total)
	}})
	if err != nil {
		h.log.Warn("log.request_failed", "method", r.Method, "path", "/vodrelay", "error", err.Error())
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "source unavailable", http.StatusBadGateway)
	}
}

// deadlined ends an answer whose player takes nothing for 30 s.
type deadlined struct {
	http.ResponseWriter
	rc *http.ResponseController
}

func (d deadlined) Write(b []byte) (int, error) {
	_ = d.rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return d.ResponseWriter.Write(b)
}

func (d deadlined) Flush() { _ = d.rc.Flush() }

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
