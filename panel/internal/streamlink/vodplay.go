package streamlink

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/binary"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// VODPlayURL sends a viewer of line to a movie (itemID) or an episode
// (episodeID) that has a ready file on the stream servers: found is false
// when it has none (a remote title: its source or the relay). The line's limit (maxConn, 0:
// none) counts as for live (PlayURL): sessions in the fresh reports and the
// tokens on their way, except the viewer's own on this title (a seek or a
// reconnect is not refused). The server is one that holds the file or can
// pull it through: its home node, or a server with a VOD cache (mirrors
// first in the list), picked by the distribution; the URL is its
// /vod/<num>.mp4 with a VOD token (uplink.VODChannel), with hls its HLS VOD
// /vod/<num>/hls/master.m3u8 when the file has one (subtitle renditions).
func (e *Engine) VODPlayURL(ctx context.Context, lineID int64, maxConn int, ip string, itemID, episodeID int64, hls bool) (dest string, limited, found bool, err error) {
	if e.moved() { // this panel moved to another server (#147)
		return "", false, true, ErrMovedAway
	}
	num := uint64(vodMovieOffset + itemID)
	if episodeID > 0 {
		num = uint64(vodEpisodeOffset + episodeID)
	}
	e.vod.mu.Lock()
	f, ok := e.vod.byNum[num]
	e.vod.mu.Unlock()
	if !ok || (f.Home == nil && len(f.Mirrors) == 0) { // no home (its server deleted, a new one coming): the mirrors play it
		return "", false, false, nil
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return "", false, true, ErrBadIP
	}
	addr = addr.Unmap()
	ch := uplink.VODChannel(num)
	now := time.Now()
	ln := uint64(lineID)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pruneTokens(now)
	pending := e.pending
	if maxConn > 0 {
		n := 0
		for _, l := range e.live {
			if !l.connected || now.Sub(l.repAt) > reportFresh {
				continue
			}
			for _, s := range l.rep.Sessions {
				if s.Line == ln && !(s.IP == addr.String() && s.Channel == ch) {
					n++
				}
			}
		}
		for _, t := range e.tokens {
			if t.line == ln && !(t.ip == addr && t.ch == ch) && pending(t) {
				n++
			}
		}
		if n >= maxConn {
			return "", true, true, nil
		}
	}
	country := e.viewerOf(lineID, addr, false).country
	// the home node, the mirrors, then the other servers with a cache
	order := append(homeOf(f), f.Mirrors...)
	var rest []uint32
	for id := range e.servers {
		if !containsLB(order, id) {
			rest = append(rest, id)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i] < rest[j] })
	var targets []seed.Target
	for _, id := range append(order, rest...) {
		l, s := e.live[id], e.servers[id]
		if !e.usable(id, now) || s.PlayURL == "" || l.rep.VOD == nil { // the planner's eligibility
			continue
		}
		if !e.reachable(id, country, now) { // only through proxies, and none can take the viewer (#191)
			continue
		}
		if !(l.rep.VOD.Cache || (f.Home != nil && id == *f.Home && l.rep.VOD.Library)) {
			continue
		}
		viewers := l.rep.Viewers
		for _, t := range e.tokens {
			if t.lb == id && pending(t) {
				viewers++
			}
		}
		capacity := s.Capacity
		if capacity <= 0 {
			capacity = 1 << 30
		}
		targets = append(targets, seed.Target{ID: lbID(id), Healthy: true, Capacity: capacity, Viewers: viewers})
	}
	cur := e.cursors[ch]
	if cur == nil {
		cur = &seed.Cursor{}
		e.cursors[ch] = cur
	}
	pick, ok := seed.Pick(seed.Distribution(e.dist), targets, cur)
	if !ok {
		return "", false, true, ErrNoServer
	}
	lb := uint32(lbNum(pick))
	var nb [8]byte
	_, _ = rand.Read(nb[:])
	tok := access.Sign(e.keys.Token, access.Claims{Line: ln, Channel: ch, LB: lb, IP: addr,
		Expires: now.Add(access.TokenTTL).Truncate(time.Millisecond), Nonce: binary.BigEndian.Uint64(nb[:])})
	e.tokens = append(e.tokens, issued{nonce: binary.BigEndian.Uint64(nb[:]), line: ln, ch: ch, lb: lb, ip: addr, at: now})
	file := ".mp4"
	if hls && f.HLS {
		file = "/hls/master.m3u8"
	}
	base, ok := e.playBase(ctx, lb, e.viewerOf(lineID, addr, hls), now)
	if !ok {
		return "", false, true, ErrNoServer
	}
	return base + "/vod/" + strconv.FormatUint(num, 10) + file + "?t=" + url.QueryEscape(tok), false, true, nil
}

// serveVODUpload: GET /lb/v1/vod-upload/{id}?t=… on the link port: an
// uploaded file for its home node (its link certificate and the link's MAC).
func (e *Engine) serveVODUpload(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	lb, ok := uplink.LBFromCert(r.TLS.PeerCertificates[0])
	if !ok || !(registry{e}).Allowed(lb, r.TLS.PeerCertificates[0]) ||
		!hmac.Equal([]byte(r.URL.Query().Get("t")), []byte(e.vodUploadMAC(id))) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	f, err := e.d.vodFile(r.Context(), id)
	if err != nil || f.Source != "upload" || f.Home == nil || *f.Home != lb {
		http.NotFound(w, r)
		return
	}
	fh, err := os.Open(e.vodUploadPath(id))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil {
		http.Error(w, "read error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "", st.ModTime(), fh)
}
