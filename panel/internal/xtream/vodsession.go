package xtream

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// LineEngine is the stream engine's count of a line's connections from other
// addresses than ip.
type LineEngine interface {
	LineConnectionsElsewhere(line int64, ip string) int
}

// vodSession registers (or finds again) the viewer session of a line playing
// a library movie or episode and counts it as one connection of the line, by
// the same rules as a channel (max_connections; the same device's older
// session is replaced). It returns the session's tag (the relay keeps it
// alive while the file is read). auth.ErrMaxConnections: every screen is in
// use.
func (h *Handler) vodSession(r *http.Request, u *store.User, itemID, episodeID int64) (string, error) {
	ctx := r.Context()
	series := itemID
	if episodeID > 0 {
		id, err := h.st.EpisodeItemID(ctx, episodeID)
		if err != nil {
			return "", nil
		}
		series = id
	}
	ip := httpx.ClientIP(r)
	// the work the title is a version of: another language of the same film or
	// episode takes the place of this viewer's session (leaveOtherVersion)
	work := ""
	if w, season, number, err := h.st.WorkSlot(ctx, series, episodeID); err == nil && w > 0 {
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
	if !again {
		h.leaveOtherVersion(ctx, s)
	}
	limit := u.MaxConnections
	if le, ok := h.engine2.(LineEngine); ok && limit > 0 && u.Kind != "restream" { // the line's other devices on the stream servers
		if limit -= le.LineConnectionsElsewhere(u.ID, ip); limit <= 0 {
			h.auth.Refused(ctx, u, auth.ErrMaxConnections, ip)
			return "", auth.ErrMaxConnections
		}
	}
	ok, _, err := h.c.AddConnection(ctx, u.ID, cache.VODMemberPrefix+s.Tag, ip, limit, u.Kind != "restream", u.Kind == "mag")
	if err != nil {
		return "", nil
	}
	if !ok {
		h.auth.Refused(ctx, u, auth.ErrMaxConnections, ip)
		return "", auth.ErrMaxConnections
	}
	if err := h.c.StartVODSession(ctx, s); err != nil {
		return "", nil
	}
	return s.Tag, nil
}

// Versions of one work are the same film (store/titleworks.go). A viewer who
// changes the language goes from one title to another; the session on the
// title they left would hold a connection of the line until it ages out.
//
// A viewer is told apart as before: by line, address and title. What is
// added: a session on another version of the same work, from the same
// address and the same player (its user agent), that nobody is reading at
// this moment is the one this viewer just left, and ends. A session that is
// being read belongs to somebody who is watching – a second viewer behind
// the address – and stays: the two count as two.

// leaveOtherVersion ends the session s's viewer left on another version.
func (h *Handler) leaveOtherVersion(ctx context.Context, s cache.VODSession) {
	old, ok := h.c.VODWorkSession(ctx, s.UserID, s.IP, s.Work)
	if ok && old.Tag != s.Tag && old.UserAgent == s.UserAgent && !h.readers.busy(old.Tag) {
		_ = h.c.EndVODSession(ctx, old.Tag)
	}
}

// relayLeft: the last reader of session tag is gone. When the same player
// has meanwhile started another version of the work (its request came before
// this one ended), this session is the one it left.
func (h *Handler) relayLeft(tag string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s, ok, err := h.c.VODSessionByTag(ctx, tag)
	if err != nil || !ok || s.Work == "" {
		return
	}
	if cur, ok := h.c.VODWorkSession(ctx, s.UserID, s.IP, s.Work); ok && cur.Tag != tag && cur.UserAgent == s.UserAgent && cur.Started >= s.Started {
		_ = h.c.EndVODSession(ctx, tag)
	}
}

// relayReaders counts the requests that read a session's title right now.
type relayReaders struct {
	mu sync.Mutex
	n  map[string]int
}

func (r *relayReaders) add(tag string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.n == nil {
		r.n = map[string]int{}
	}
	r.n[tag]++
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
