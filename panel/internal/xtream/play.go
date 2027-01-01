package xtream

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/refusals"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Encrypted stream links (XUI style):
//
//	GET /play/{token}            GET /play/{token}/{ext}
//
// The token is AES-GCM sealed (secure.PlayBox): line, kind and id of the
// stream and a fingerprint of the line's password – no username or password
// in the URL, nothing to guess or alter, and a password change invalidates
// all links of the line. Playlists (get.php, /playlist/…) use these links by
// default (Settings › Playlist & API › link format); the legacy formats
// /live/u/p/id.ext and /u/p/id keep working for apps.
//
//	GET /playlist/{username}/{password}/{type}   XUI form of get.php (type m3u_plus, m3u, enigma2 …)

func (h *Handler) registerPlay(mux playerMux) {
	mux.HandleFunc("GET /play/{token}", h.playRedirect)
	mux.HandleFunc("GET /play/{token}/{ext}", h.playRedirect)
	mux.HandleFunc("GET /xmltv/{token}", h.xmltvToken)
	mux.HandleFunc("GET /playlist/{username}/{password}/{type}", func(w http.ResponseWriter, r *http.Request) {
		xuiPlaylistQuery(r)
		h.getPlaylist(w, r)
	})
}

// xuiPlaylistQuery turns /playlist/u/p/type?output=… into the query get.php
// reads, so both forms serve the same playlist.
func xuiPlaylistQuery(r *http.Request) {
	q := r.URL.Query()
	q.Set("username", r.PathValue("username"))
	q.Set("password", r.PathValue("password"))
	if q.Get("type") == "" {
		q.Set("type", r.PathValue("type"))
	}
	r.URL.RawQuery = q.Encode()
}

// playKind maps a stream to the kind in its play token.
func playKind(s store.Stream) secure.PlayKind {
	if s.StreamType == "vod" {
		return secure.PlayMovie
	}
	return secure.PlayLive
}

// streamLink is the URL of a playlist entry in the configured format; t is
// the playlist's token (playlistToken).
func (h *Handler) streamLink(r *http.Request, u *store.User, username, password string, s store.Stream, t secure.PlayToken) string {
	base := panelBase(r)
	ext := playlistExt(r)
	if s.StreamType == "vod" {
		ext = streamContainer(&s) // a film is a file: its own type, whatever the channels' format
	}
	legacy := func() string {
		kind := "live"
		if s.StreamType == "vod" {
			kind = "movie"
		}
		return base + "/" + kind + "/" + url.PathEscape(username) + "/" + url.PathEscape(password) + "/" + strconv.FormatInt(s.ID, 10) + "." + ext
	}
	if h.links == nil || h.set.Get().PlaylistLinks == "legacy" {
		return legacy()
	}
	t.Kind, t.ID = playKind(s), s.ID
	return base + "/play/" + h.links.Seal(t) + "/" + ext
}

// permanentLink is a link that never expires (receivers keep bouquets for
// months): the encrypted link, or the legacy one in legacy mode.
func (h *Handler) permanentLink(r *http.Request, u *store.User, username, password string, s store.Stream) string {
	if h.links == nil || h.set.Get().PlaylistLinks == "legacy" {
		kind := "live"
		if s.StreamType == "vod" {
			kind = "movie"
		}
		return panelBase(r) + "/" + kind + "/" + url.PathEscape(username) + "/" + url.PathEscape(password) + "/" + strconv.FormatInt(s.ID, 10) + ".ts"
	}
	// Enigma2 boxes play MPEG-TS best.
	return panelBase(r) + "/play/" + h.links.Seal(secure.PlayToken{Kind: playKind(s), LineID: u.ID, ID: s.ID,
		PassFP: secure.PasswordFingerprint(u.PasswordHash)}) + "/ts"
}

// playRedirect opens a play token and sends the player to the stream.
func (h *Handler) playRedirect(w http.ResponseWriter, r *http.Request) {
	if !h.gate(w, r) {
		return
	}
	if h.links == nil {
		http.NotFound(w, r)
		return
	}
	t, err := h.links.Open(r.PathValue("token"))
	if err != nil {
		h.failedLogin(r, "play")
		h.auth.RefusedRequest(refusals.BadLink, httpx.ClientIP(r)) // the link itself is not kept
		httpx.Text(w, r, h.b, http.StatusNotFound, "error.stream_not_found")
		return
	}
	u, err := h.auth.UserByID(r.Context(), t.LineID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && secure.PasswordFingerprint(u.PasswordHash) != t.PassFP) {
		// Deleted line or changed password: the link is dead.
		h.auth.RefusedRequest(refusals.BadLink, httpx.ClientIP(r))
		httpx.Text(w, r, h.b, http.StatusForbidden, "error.link_expired")
		return
	}
	if err != nil {
		h.authError(w, r, err)
		return
	}
	if !h.linkOpens(r.Context(), t, httpx.ClientIP(r), time.Now()) {
		h.auth.RefusedLine(refusals.BadLink, u, httpx.ClientIP(r))
		httpx.Text(w, r, h.b, http.StatusForbidden, "error.link_reload")
		return
	}
	if err == nil && u.Kind == "mag" {
		err = auth.ErrMagOnly
	}
	if err == nil {
		err = auth.CheckAccount(u)
	}
	if err != nil {
		h.auth.Refused(r.Context(), u, err, httpx.ClientIP(r))
	} else {
		err = h.auth.CheckClient(r.Context(), u, httpx.ClientIP(r), r.UserAgent()) // remembers its own refusals
	}
	if err != nil {
		h.playError(w, r, err)
		return
	}
	h.auth.Observe(r.Context(), u, httpx.ClientIP(r), r.UserAgent())
	if t.Kind == secure.PlayCatchup { // a module app's catch-up link (content.go): a range of the channel's archive
		h.serveTimeshift(w, r, u, t.ID, time.Unix(t.Start, 0), t.Minutes, timeshiftFormat(r.PathValue("ext")))
		return
	}
	kind := "live"
	switch t.Kind {
	case secure.PlayMovie:
		kind = "vod"
	case secure.PlaySeries:
		kind = "series"
	}
	h.sendStream(w, r, u, kind, t.ID)
}
