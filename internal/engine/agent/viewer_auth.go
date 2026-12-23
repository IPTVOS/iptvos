package agent

// Viewer admission in LB mode.
//
//	/live/<ch>.ts?t=<token>     Main's token (once) → 302 to /live/<ch>.ts?s=<session>
//	/live/<ch>.ts?s=<session>   the LB session: reconnects, Range requests
//	/live/<ch>.m3u8?t=… or ?s=… master playlist; its variant carries ?s=<session>
//	/live/<ch>/…?s=<session>    HLS media playlist and segments
//	/live/<user>/<pass>/<ch>.ts (and .m3u8) refused: 403 with Main (its
//	                            links carry tokens), 503 without (K-251)
//
// <ch> is the channel's num (or its config id). The viewer's address is the
// TCP peer: a proxy in front of the LB is not supported. A session ends 60 s
// after its last request; an MPEG-TS connection keeps it alive.

import (
	"net/http"
	"net/netip"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// playPass is an admitted request.
type playPass struct {
	sid   string
	line  uint64 // the session's line (the fingerprint)
	num   uint64
	ip    netip.Addr
	fresh bool // opened on this request (a token)
}

func peerIP(r *http.Request) netip.Addr {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return ap.Addr().Unmap()
}

func refuse(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Cache-Control", "no-store")
	if code == http.StatusServiceUnavailable {
		w.Header().Set("Retry-After", "10")
	}
	http.Error(w, msg, code)
}

// blocked refuses every request while the policy says stop.
func (l *LB) blocked(w http.ResponseWriter, d uplink.Decision) bool {
	if d.Stop {
		refuse(w, http.StatusServiceUnavailable, "server stopped")
		return true
	}
	return false
}

// admit lets a request for channel num in with a live session (?s=) or
// Main's token (?t=), which opens one.
func (l *LB) admit(w http.ResponseWriter, r *http.Request, num uint64, kind byte) (playPass, bool) {
	d := l.decide()
	if l.blocked(w, d) {
		return playPass{}, false
	}
	ip := peerIP(r)
	q := r.URL.Query()
	tok := q.Get("t")
	if sid := q.Get("s"); sid != "" {
		if s, ok := l.sess.Touch(sid, num, ip); ok {
			if !l.claim(sid, kind) {
				refuse(w, http.StatusForbidden, "session is in use for another format")
				return playPass{}, false
			}
			l.noteAgent(sid, r)
			return playPass{sid: sid, line: s.Line, num: num, ip: ip}, true
		}
		if tok == "" {
			refuse(w, http.StatusForbidden, "session ended")
			return playPass{}, false
		}
	}
	if tok == "" {
		refuse(w, http.StatusForbidden, "token required")
		return playPass{}, false
	}
	if !d.AllowNew {
		refuse(w, http.StatusServiceUnavailable, "no new viewers now")
		return playPass{}, false
	}
	c, err := l.verify.Verify(tok, ip)
	if err != nil {
		l.log.Info("token refused", "err", err, "ip", ip)
		refuse(w, http.StatusForbidden, "token refused")
		return playPass{}, false
	}
	l.a.peers.mu.Lock()
	legacy := l.a.peers.legacy
	l.a.peers.mu.Unlock()
	if c.Channel != num || (!legacy && c.Archive != (kind&kindArchive != 0)) {
		refuse(w, http.StatusForbidden, "token is for another channel")
		return playPass{}, false
	}
	// Main reconciles connections across all servers.
	ss, _ := l.sess.OpenIf(c, func(int) bool { return true })
	l.claim(ss.ID, kind)
	l.noteAgent(ss.ID, r)
	return playPass{sid: ss.ID, line: c.Line, num: num, ip: ip, fresh: true}, true
}

// continueSession lets an HLS media playlist or segment request in with a
// live session only; it returns the session's line.
func (l *LB) continueSession(w http.ResponseWriter, r *http.Request, num uint64, kind byte) (uint64, bool) {
	if l.blocked(w, l.decide()) {
		return 0, false
	}
	sid := r.URL.Query().Get("s")
	s, ok := l.sess.Touch(sid, num, peerIP(r))
	if !ok {
		refuse(w, http.StatusForbidden, "session required")
		return 0, false
	}
	if !l.claim(sid, kind) {
		refuse(w, http.StatusForbidden, "session is in use for another format")
		return 0, false
	}
	l.noteAgent(sid, r)
	return s.Line, true
}

// serveLineLogin: GET /live/<user>/<pass>/<num>.ts|.m3u8 (and the VOD and
// catch-up forms) on a stream server. Lines never log in here (K-251): with
// Main connected its play links carry tokens (403 points there); without
// Main nobody new gets in (503).
func (a *Agent) serveLineLogin(w http.ResponseWriter, r *http.Request) {
	if a.lb == nil {
		http.NotFound(w, r)
		return
	}
	a.lb.refuseLineLogin(w)
}

// refuseLineLogin answers a line login (K-251: no admission without Main's
// token).
func (l *LB) refuseLineLogin(w http.ResponseWriter) {
	d := l.decide()
	switch {
	case l.blocked(w, d):
	case d.Connected:
		refuse(w, http.StatusForbidden, "use the panel's play link")
	default:
		refuse(w, http.StatusServiceUnavailable, "no new viewers now")
	}
}
