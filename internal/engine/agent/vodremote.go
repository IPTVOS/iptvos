package agent

// Remote titles (protocol 26): a movie or an episode an operator imported
// from a playlist and assigned to this server. Nothing of it is stored here:
// the server passes the source on (internal/engine/vodremote).
//
//	/vod/remote/<n>.<ext>?t=<token>          Main's token (once) → 302 to …?s=<session>
//	/vod/remote/<n>.<ext>?s=<session>        the title, with Range requests
//	/vod/remote/<n>.<ext>?s=<session>&u=<…>  a playlist or segment of an HLS title
//
// Where the title comes from is asked of Main per session (POST
// /lb/v1/vod-source) and kept in memory while the session lives. It carries
// the provider's login: never logged, never sent to the viewer.

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/pace"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
)

// remoteAskAgain: a source that refuses is read from Main again at most this
// often per session (a new playlist may have given the title a new address).
const remoteAskAgain = 5 * time.Second

// remoteAskAnew: the source of a title whose provider had no connection limit
// is asked for again after this long, so a limit that was switched on, or a
// provider that was switched off, reaches a title that is playing.
const remoteAskAnew = 5 * time.Minute

type remoteTitles struct {
	mu   sync.Mutex
	rl   *vodremote.Relay
	srcs map[string]*remoteSrc // session → its title's source
}

type remoteSrc struct {
	mu  sync.Mutex // one question to Main at a time
	src uplink.VODSource
	at  time.Time // when Main was asked last
}

func (a *Agent) remoteRelay() *vodremote.Relay {
	t := &a.remote
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.rl == nil {
		t.rl = vodremote.New(a.lb.id.HMACKey) // kept over restarts: the links of running HLS titles stay good
		t.rl.Proxies = a.proxies
		t.rl.DialProxy = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	}
	return t.rl
}

// remoteSource is the source of the session's title; again asks Main anew.
// release ends its use: a title of a limited provider holds a connection of
// the provider while it is read (slots.go).
func (a *Agent) remoteSource(ctx context.Context, sid string, ch, line uint64, ip netip.Addr, again bool) (src vodremote.Source, release func(stopped bool), err error) {
	t := &a.remote
	t.mu.Lock()
	if t.srcs == nil {
		t.srcs = map[string]*remoteSrc{}
	}
	s := t.srcs[sid]
	if s == nil {
		for old := range t.srcs { // sessions that ended on their own
			if len(t.srcs) >= 64 && a.lb.sess.SessionNonce(old) == 0 {
				delete(t.srcs, old)
			}
		}
		s = &remoteSrc{}
		t.srcs[sid] = s
	}
	t.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	free := func(bool) {}
	if s.src.URL != "" && (!again || time.Since(s.at) < remoteAskAgain) {
		if s.src.Holder == "" && time.Since(s.at) < remoteAskAnew {
			return s.src.Source, free, nil
		}
		if release, ok := a.titleSlot(s.src.Holder, false); ok {
			return s.src.Source, release, nil
		}
	}
	if a.ho.frozen() { // after an update only the new process asks Main: the player comes back to it
		return uplink.VODSource{}.Source, free, errUpgrading
	}
	v := titleViewer{line, ch, ip}
	a.titleSlotsIdle(v, s.src.Holder)
	if s.src.Holder != "" {
		a.titleSlotReleased(ctx, s.src.Holder)
	}
	got, err := a.lb.client.VODSource(ctx, uplink.VODSourceRequest{Channel: ch, Nonce: a.lb.sess.SessionNonce(sid), Session: sid})
	if err != nil {
		if s.src.URL != "" && !errors.Is(err, uplink.ErrNoTitle) && !errors.Is(err, uplink.ErrSlotFull) {
			if release, ok := a.titleSlot(s.src.Holder, true); ok {
				free = release
			}
			return s.src.Source, free, nil // Main is away: a running title goes on
		}
		if errors.Is(err, uplink.ErrSlotFull) {
			if src, release, ok := a.titleSlotShared(v); ok {
				return src.Source, release, nil
			}
		}
		return got.Source, free, err
	}
	s.src, s.at = got, time.Now()
	if got.Holder != "" {
		free = a.titleGranted(got, v)
	}
	return got.Source, free, nil
}

// remoteHolder is the provider connection of the session's title ("": none,
// or Main is being asked just now).
func (a *Agent) remoteHolder(sid string) string {
	a.remote.mu.Lock()
	s := a.remote.srcs[sid]
	a.remote.mu.Unlock()
	if s == nil || !s.mu.TryLock() {
		return ""
	}
	defer s.mu.Unlock()
	return s.src.Holder
}

// remoteDuration is the length of the session's title as Main said it (0:
// not known).
func (a *Agent) remoteDuration(sid string) int64 {
	a.remote.mu.Lock()
	s := a.remote.srcs[sid]
	a.remote.mu.Unlock()
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.src.DurationMS
}

func (a *Agent) remoteDrop(sid string) {
	a.remote.mu.Lock()
	s := a.remote.srcs[sid]
	delete(a.remote.srcs, sid)
	a.remote.mu.Unlock()
	if s != nil {
		go func() { // a question to Main may be under way
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.src.Holder != "" {
				a.titleSlotEnded(s.src.Holder)
			}
		}()
	}
}

// serveVODRemote: GET /vod/remote/<n>.<ext>.
func (a *Agent) serveVODRemote(w http.ResponseWriter, r *http.Request) {
	idStr, _, _ := strings.Cut(r.PathValue("file"), ".")
	num, err := strconv.ParseUint(idStr, 10, 62)
	if a.lb == nil || err != nil || num == 0 || strconv.FormatUint(num, 10) != idStr {
		http.NotFound(w, r)
		return
	}
	ch := uplink.VODChannel(num)
	p, ok := a.lb.admit(w, r, ch, kindVOD)
	if !ok {
		return
	}
	if p.fresh { // the token is spent: seeks and resumes use the session
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, url.PathEscape(r.PathValue("file"))+"?s="+p.sid, http.StatusFound)
		return
	}
	piece := r.URL.Query().Get("u") != ""
	ctx, end := a.vodHold(r.Context(), w, p.sid, ch, p.ip, piece)
	defer end()
	var kept *keptAnswer
	if !piece {
		ctx, kept = a.keepFilm(ctx, w, p.sid, ch, p.ip)
		defer kept.drop()
	}
	r = r.WithContext(ctx)
	rl := a.remoteRelay()
	q := vodremote.Request{ID: idStr, Sealed: r.URL.Query().Get("u"), Link: func(sealed, ext string) string {
		return idStr + ext + "?s=" + p.sid + "&u=" + sealed
	}}
	// a file is paced by its own bitrate, when Main knows its length from the file itself; the pieces of
	// an HLS title say nothing about the title's
	out := a.vodPaced(ctx, a.vodWriter(ctx, w, p.sid, kept), p.sid, p.line, ch, p.ip, pace.Title{}, q.Sealed == "")
	defer out.End()
	if q.Sealed == "" {
		q.Size = func(n int64) {
			out.SetSize(n)
			a.lb.size.Store(p.sid, n)
		}
	}
	for try := 0; ; try++ {
		var release func(bool)
		q.Source, release, err = a.remoteSource(ctx, p.sid, ch, p.line, p.ip, try > 0)
		if err == nil {
			if q.Sealed != "" {
				a.titlePlaylist(titleViewer{p.line, ch, p.ip})
			}
			if q.Sealed == "" {
				out.SetDuration(a.remoteDuration(p.sid))
			}
			err = rl.Serve(out, r, q)
		}
		release(false)
		if err == nil || ctx.Err() != nil {
			return
		}
		if try == 0 && q.Sealed == "" && vodremote.Refused(err) {
			continue
		}
		break
	}
	a.lb.log.Warn("remote title not played", "title", num, "err", err)
	w.Header().Set("Cache-Control", "no-store")
	if errors.Is(err, uplink.ErrNoTitle) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Retry-After", "10")
	if errors.Is(err, uplink.ErrSlotFull) {
		http.Error(w, errProviderFull, http.StatusServiceUnavailable)
		return
	}
	http.Error(w, "the title's source does not answer", http.StatusBadGateway)
}
