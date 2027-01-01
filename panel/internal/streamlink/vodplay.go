package streamlink

import (
	"context"
	"crypto/hmac"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
)

// VODPlayURL sends a viewer of line to a movie (itemID) or an episode
// (episodeID) that has a ready file on the stream servers: found is false
// when the panel has to deliver it itself. A title of a playlist plays from
// the servers it is assigned to (remotePlayURL, vodremote.go). The line's limit (maxConn, 0:
// none) counts as for live (PlayURL): sessions in the fresh reports and the
// tokens on their way, except the viewer's own on this title (a seek or a
// reconnect is not refused). The server is one that holds the file or can
// pull it through: its home node, or a server with a VOD cache (mirrors
// first in the list), picked by the distribution; the URL is its
// /vod/<num>.mp4 with a VOD token (uplink.VODChannel), with hls its HLS VOD
// /vod/<num>/hls/master.m3u8 when the file has one (subtitle renditions).
func (e *Engine) VODPlayURL(ctx context.Context, lineID int64, maxConn int, ip string, itemID, episodeID int64, hls bool) (dest string, limited, found bool, err error) {
	num := uint64(vodMovieOffset + itemID)
	if episodeID > 0 {
		episodeID = e.fileEpisode(ctx, episodeID)
		num = uint64(vodEpisodeOffset + episodeID)
	}
	e.untilFree(ctx, lineID, maxConn, ip, uplink.VODChannel(num), func() bool {
		dest, limited, found, err = e.vodPlayURL(ctx, lineID, maxConn, ip, itemID, episodeID, num, hls)
		return limited
	})
	return dest, limited, found, err
}

// fileEpisode is the episode whose number the file of episode id plays under
// on the stream servers: another one when it is the second in its file
// ("S01E01E02", vodTitle), else id itself.
func (e *Engine) fileEpisode(ctx context.Context, id int64) int64 {
	ready := func(id int64) bool {
		e.vod.mu.Lock()
		defer e.vod.mu.Unlock()
		_, ok := e.vod.byNum[uint64(vodEpisodeOffset+id)]
		return ok
	}
	if ready(id) {
		return id
	}
	if first, err := e.d.vodFirstEpisode(ctx, id); err == nil && first != 0 && ready(first) {
		return first
	}
	return id
}

func (e *Engine) vodPlayURL(ctx context.Context, lineID int64, maxConn int, ip string, itemID, episodeID int64, num uint64, hls bool) (dest string, limited, found bool, err error) {
	if e.moved() { // this panel moved to another server (#147)
		return "", false, true, ErrMovedAway
	}
	e.vod.mu.Lock()
	f, ok := e.vod.byNum[num]
	e.vod.mu.Unlock()
	own := ok && (f.Home != nil || len(f.Mirrors) > 0) // no home (its server deleted, a new one coming): the mirrors play it
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		if !own {
			return "", false, false, nil
		}
		return "", false, true, ErrBadIP
	}
	addr = addr.Unmap()
	others := e.panelConnections(ctx, lineID, maxConn, ip)
	if !own {
		return e.remotePlayURL(ctx, lineID, maxConn, others, addr, num, itemID, episodeID)
	}
	ch := uplink.VODChannel(num)
	now := time.Now()
	ln := uint64(lineID)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pruneTokens(now)
	limited, old := e.overLimit(ln, addr, int64(ch), maxConn-others, now)
	if maxConn > 0 && (others >= maxConn || limited) {
		return "", true, true, nil
	}
	country, who := e.viewerOf(lineID, addr, false).country, viewerFor(ln, addr, int64(ch))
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
		if e.busyFor(id, who) { // its bandwidth limit is reached (#145)
			continue
		}
		if !(l.rep.VOD.Cache || (f.Home != nil && id == *f.Home && l.rep.VOD.Library)) {
			continue
		}
		targets = append(targets, seed.Target{ID: lbID(id), Healthy: true, Capacity: e.capacity(s), Viewers: e.viewersBeside(id, who, old, now)})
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
	tok := e.sign(ln, int64(ch), lb, addr, now)
	file := ".mp4"
	if hls && f.HLS {
		file = "/hls/master.m3u8"
	}
	base, ok := e.playBase(ctx, lb, e.viewerOf(lineID, addr, hls), now)
	if !ok {
		return "", false, true, ErrNoServer
	}
	if playscheme.IsProbe(ctx) {
		e.tokens[len(e.tokens)-1].probe = true
	} else {
		e.replaceSessions(old, now)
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
