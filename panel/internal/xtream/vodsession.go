package xtream

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// LineEngine is the stream engine's count of a line's connections from other
// addresses than ip.
type LineEngine interface {
	LineConnectionsElsewhere(line int64, ip string) int
}

// RuleEngine is the stream engine's part in a line's rule for when all its
// connections are in use (streamlink/linerule.go): PanelPlace makes room for
// a connection the panel itself holds (free: how many of maxConn are left
// for those), LimitReason tells why the last request was refused.
type RuleEngine interface {
	PanelPlace(ctx context.Context, line int64, maxConn int, ip string) (free int)
	PanelPlaced(line int64, ip string) // the connection is there: what the rule ends for it ends now
	LimitReason(line int64, ip string) string
	SeenAt(line int64, ip string) // the line's app asked the player API from ip
}

// vodSession registers (or finds again) the viewer session of a line playing
// a library movie or episode and counts it as one connection of the line, by
// the same rules as a channel (max_connections; the same device's older
// session is replaced). It returns the session's tag (the relay keeps it
// alive while the file is read). auth.ErrMaxConnections: every screen is in
// use.
func (h *Handler) vodSession(r *http.Request, u *store.User, itemID, episodeID int64) (string, error) {
	ctx := r.Context()
	if r.Method == http.MethodHead { // a request that only looks ends nobody (a line's rule)
		ctx = playscheme.Probe(ctx)
	}
	series := itemID
	if episodeID > 0 {
		id, err := h.st.EpisodeItemID(ctx, episodeID)
		if err != nil {
			return "", nil
		}
		series = id
	}
	ip := httpx.ClientIP(r)
	// the work the title is a version of: a viewer who changes the language
	// leaves a session on another version of it behind (leftVersion)
	work := ""
	if !h.perWork(u) {
		// a line that lists every language: sessions exactly as before
	} else if w, season, number, err := h.st.WorkSlot(ctx, series, episodeID); err == nil && w > 0 {
		work = strconv.FormatInt(w, 10)
		if episodeID > 0 {
			work += ":" + strconv.Itoa(season) + ":" + strconv.Itoa(number)
		}
	}
	return h.lineSession(ctx, u, cache.VODSession{UserID: u.ID, IP: ip, UserAgent: r.UserAgent(),
		ItemID: series, EpisodeID: episodeID, Work: work})
}

// lineSession finds the viewer's session again or starts it as a connection
// of the line.
func (h *Handler) lineSession(ctx context.Context, u *store.User, want cache.VODSession) (string, error) {
	ip := want.IP
	s, again, err := h.c.VODSessionFor(ctx, want)
	if err != nil {
		return "", nil // no tracking without Redis; the title still plays
	}
	limit := u.MaxConnections
	full := func() (string, error) {
		err := h.limitError(u, ip)
		h.auth.Refused(ctx, u, err, ip)
		return "", err
	}
	if limit > 0 && u.Kind != "restream" { // the line's other devices on the stream servers
		if re, ok := h.engine2.(RuleEngine); ok { // with the line's rule, also for one who comes back from a pause
			limit = re.PanelPlace(ctx, u.ID, limit, ip)
		} else if le, ok := h.engine2.(LineEngine); ok {
			limit -= le.LineConnectionsElsewhere(u.ID, ip)
		}
		if limit <= 0 {
			return full()
		}
	}
	ok, _, err := h.c.AddConnection(ctx, u.ID, cache.VODMemberPrefix+s.Tag, ip, limit, u.Kind != "restream", u.Kind == "mag")
	if err != nil {
		return "", nil
	}
	if !ok {
		return full()
	}
	var left cache.VODSession // the session on another version of the work, read before this one takes its entry
	leave := false
	if !again {
		left, leave = h.c.VODWorkSession(ctx, s.UserID, s.IP, s.Work)
	}
	if err := h.c.StartVODSession(ctx, s); err != nil {
		return "", nil
	}
	if re, ok := h.engine2.(RuleEngine); ok {
		re.PanelPlaced(u.ID, ip)
	}
	if leave {
		h.leftVersion(left, s)
	}
	return s.Tag, nil
}

// Versions of one work are the same film (store/titleworks.go). A viewer who
// changes the language goes from one title to another. On a line that is
// full the new session takes the place of the old one as with any two titles
// from one address (cache.AddConnection). On a line with room the session
// left behind would count as a second connection until it ages out; for
// lines that list every work once (only their sessions know their work) it
// is ended sooner, by this rule.
//
// A viewer is told apart as before: by line, address and title. Session old
// is taken for left by the viewer of session cur only when all of this holds:
// both are versions of one work, from the same address and the same player
// (its user agent); cur started after old's last request began; nothing
// reads old; and for versionLeaveGrace after that no request for old begins.
// A second viewer behind the address – the same app on another screen, also
// one between two requests of a seek – asks again within that time, and the
// two stay two connections. In doubt nothing is ended.
var versionLeaveGrace = 5 * time.Second

// leftVersion: session cur started while old, on another version of its
// work, was there. When old is quiet it may be the one cur's viewer left.
func (h *Handler) leftVersion(old, cur cache.VODSession) {
	if old.Tag == cur.Tag || old.UserAgent != cur.UserAgent || h.readers.busy(old.Tag) {
		return
	}
	go h.endIfLeft(old.Tag, cur.Tag)
}

// relayLeft: the last reader of session tag is gone. When the same player
// started another version of the work after this session's last request
// began, this session may be the one it left.
func (h *Handler) relayLeft(tag string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s, ok, err := h.c.VODSessionByTag(ctx, tag)
	if err != nil || !ok || s.Work == "" {
		return
	}
	cur, ok := h.c.VODWorkSession(ctx, s.UserID, s.IP, s.Work)
	if !ok || cur.Tag == tag || cur.UserAgent != s.UserAgent || cur.Started <= h.readers.began(tag).UnixMilli() {
		return
	}
	go h.endIfLeft(tag, cur.Tag)
}

// endIfLeft ends session old when no request for it begins within the grace
// time and the session that took its viewer (cur) is still there.
func (h *Handler) endIfLeft(old, cur string) {
	since := time.Now()
	time.Sleep(versionLeaveGrace)
	if h.readers.busy(old) || h.readers.began(old).After(since) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, ok, err := h.c.VODSessionByTag(ctx, cur); err != nil || !ok {
		return
	}
	_ = h.c.EndVODSession(ctx, old)
}

// relayReaders knows the requests that read a session's title right now and
// when the last one of a session began.
type relayReaders struct {
	mu   sync.Mutex
	n    map[string]int
	last map[string]time.Time
}

func (r *relayReaders) add(tag string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.n == nil {
		r.n, r.last = map[string]int{}, map[string]time.Time{}
	}
	now := time.Now()
	if len(r.last) > 4096 { // sessions long gone
		for t, at := range r.last {
			if r.n[t] == 0 && now.Sub(at) > time.Hour {
				delete(r.last, t)
			}
		}
	}
	r.n[tag]++
	r.last[tag] = now
}

// done says whether that was the session's last reader.
func (r *relayReaders) done(tag string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.n[tag]--; r.n[tag] > 0 {
		return false
	}
	delete(r.n, tag)
	return true
}

func (r *relayReaders) busy(tag string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.n[tag] > 0
}

// began: when the session's last request began (zero: none is known).
func (r *relayReaders) began(tag string) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last[tag]
}
