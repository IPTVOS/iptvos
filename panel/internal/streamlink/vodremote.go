package streamlink

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
)

// Remote titles: a movie or an episode imported from a playlist plays from
// the stream servers it is assigned to. The server passes the source on
// (the agent's vodremote.go, protocol 26); it asks here where the title
// comes from, once per session. A title without a server, or whose servers
// cannot take a viewer now, is passed on by the panel itself.

// remoteProtocol is the first agent protocol that passes remote titles on.
const remoteProtocol = 26

// RemoteTitle is a title of a playlist as the panel knows it.
type RemoteTitle struct {
	ItemID    int64  // the movie, or the episode's series
	Servers   []int  // its stream servers (0: the panel itself)
	Provider  int64  // whose connections it uses (0: nobody's)
	Container string // mkv, mp4, m3u8, … ("": not known)
	// MeasuredMS: its length as measured on the file itself (0: not known,
	// or only a runtime somebody said); what it is paced by.
	MeasuredMS int64
	Source     func(context.Context) (vodremote.Source, error)
}

// ErrNoRemote: no such title, or it has no address.
var ErrNoRemote = errors.New("streamlink: no remote title")

// RemoteTitles finds a movie (itemID) or an episode (episodeID).
type RemoteTitles func(ctx context.Context, itemID, episodeID int64) (RemoteTitle, error)

// SetRemoteTitles plugs in the library. Call it before Start.
func (e *Engine) SetRemoteTitles(f RemoteTitles) { e.remoteTitles = f }

// SetPanelConnections plugs in the connections the panel itself holds open
// for a line from other addresses than ip (titles it passes on).
func (e *Engine) SetPanelConnections(f func(ctx context.Context, line int64, ip string) int) {
	e.panelConns = f
}

// panelConnections is asked before e.mu is taken.
func (e *Engine) panelConnections(ctx context.Context, line int64, maxConn int, ip string) int {
	if e.panelConns == nil || maxConn <= 0 {
		return 0
	}
	if e.holdForRule(ctx, line, ip) { // a line with a rule counts them itself (linerule.go)
		return 0
	}
	return e.panelConns(ctx, line, ip)
}

// LineConnectionsElsewhere counts a line's connections on the stream servers
// from other addresses than ip: what the panel adds to its own when it
// passes a title on itself.
func (e *Engine) LineConnectionsElsewhere(line int64, ip string) int {
	if a, err := netip.ParseAddr(ip); err == nil {
		ip = a.Unmap().String()
	}
	if line == PreviewLine {
		return 0
	}
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for k, u := range e.screens(uint64(line), now) {
		if k.ip != ip {
			n += u.connections()
		}
	}
	return n
}

var remoteExt = regexp.MustCompile(`^[a-z0-9]{1,5}$`)

// remotePlayURL is VODPlayURL for a title of a playlist. found is false when
// the panel passes it on.
func (e *Engine) remotePlayURL(ctx context.Context, lineID int64, maxConn, others int, addr netip.Addr, num uint64, itemID, episodeID int64) (dest string, limited, found bool, err error) {
	if e.remoteTitles == nil {
		return "", false, false, nil
	}
	t, err := e.remoteTitles(ctx, itemID, episodeID)
	if err != nil {
		return "", false, false, nil // the panel's own path says what is wrong
	}
	if !slices.ContainsFunc(t.Servers, func(id int) bool { return id > 0 }) {
		return "", false, false, nil
	}
	ch := uplink.VODChannel(num)
	now := time.Now()
	ln := uint64(lineID)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pruneTokens(now)
	country, who := e.viewerOf(lineID, addr, false).country, viewerFor(ln, addr, int64(ch))
	from := e.placeOfViewer(lineID, country, addr)
	limited, old := e.overLimit(ln, addr, int64(ch), maxConn-others, now)
	var targets []seed.Target
	for _, sid := range t.Servers {
		id := uint32(sid)
		l, s := e.live[id], e.servers[id]
		if sid <= 0 || !e.usable(id, now) || s.PlayURL == "" || l.rep.Protocol < remoteProtocol || e.busyFor(id, who) || !e.reachable(id, country, now) || !e.takes(id, from) {
			continue
		}
		targets = append(targets, seed.Target{ID: lbID(id), Healthy: true, Capacity: e.capacity(s), Viewers: e.viewersBeside(id, who, old, now)})
	}
	if len(targets) == 0 {
		return "", false, false, nil // none can take it now: better from the panel than not at all
	}
	if maxConn > 0 && (others >= maxConn || limited) {
		return "", true, true, nil
	}
	if e.titlesFull(t.Provider, ln, addr.String(), now) {
		return "", false, true, ErrProviderFull
	}
	lb, ok := e.pickServer(seed.Distribution(e.dist), targets, ch, from)
	if !ok { // all full: better from the panel than not at all
		return "", false, false, nil
	}
	base, ok := e.playBase(ctx, lb, e.viewerOf(lineID, addr, false), now)
	if !ok {
		return "", false, false, nil
	}
	tok := e.sign(ln, int64(ch), lb, addr, now)
	if playscheme.IsProbe(ctx) {
		e.tokens[len(e.tokens)-1].probe = true
	} else {
		e.placed(lineAt{ln, addr}, now)
		e.replaceSessions(old, now)
	}
	e.nameRemote(num, t.ItemID)
	ext := strings.ToLower(t.Container)
	if !remoteExt.MatchString(ext) {
		ext = "mp4"
	}
	return base + "/vod/remote/" + strconv.FormatUint(num, 10) + "." + ext + "?t=" + url.QueryEscape(tok), false, true, nil
}

func (e *Engine) capacity(s Server) int {
	if s.Capacity <= 0 {
		return 1 << 30
	}
	return s.Capacity
}

// onVODSource answers a server's question for a remote title's source: only
// for a title this server has a viewer for, by a token issued to it.
func (e *Engine) onVODSource(ctx context.Context, lb uint32, req uplink.VODSourceRequest) (uplink.VODSource, error) {
	var none uplink.VODSource
	num := req.Channel &^ uplink.VODChannel(0)
	if req.Channel&uplink.VODChannel(0) == 0 || e.remoteTitles == nil || !e.remoteGrant(lb, req, time.Now()) {
		return none, uplink.ErrNoTitle
	}
	var itemID, episodeID int64
	switch n := int64(num); {
	case n >= vodEpisodeOffset:
		episodeID = n - vodEpisodeOffset
	case n >= vodMovieOffset:
		itemID = n - vodMovieOffset
	default:
		return none, uplink.ErrNoTitle
	}
	t, err := e.remoteTitles(ctx, itemID, episodeID)
	if errors.Is(err, ErrNoRemote) {
		return none, uplink.ErrNoTitle
	}
	if err != nil {
		return none, err
	}
	src, err := t.Source(ctx)
	if err != nil {
		e.log.Warn("remote title without a source", "title", num, "err", err)
		return none, uplink.ErrNoTitle
	}
	if !e.titleRoute(lb, &src) { // never past its provider's proxies
		e.log.Warn("a title's proxies cannot be used by a server that knows none", "title", num, "server", lb)
		return none, uplink.ErrNoTitle
	}
	line, ip := e.viewerOfSession(lb, req)
	holder := titleHolder(t.Provider, req.Session)
	acct, pooled, err := e.takeTitle(ctx, slotKey{lb, holder}, t.Provider, titleUse{line: line, ip: ip, num: num}, &src)
	if err != nil {
		return none, err
	}
	if !pooled {
		return uplink.VODSource{Source: src, DurationMS: t.MeasuredMS}, nil
	}
	return uplink.VODSource{Source: src, Holder: holder, Provider: t.Provider, Account: acct, DurationMS: t.MeasuredMS}, nil
}

func (e *Engine) remoteGrant(lb uint32, req uplink.VODSourceRequest, now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	l := e.live[lb]
	if l == nil || !l.connected || e.servers[lb].Status != StatusActive {
		return false
	}
	for _, s := range l.rep.Sessions {
		if s.Session == req.Session && s.Channel == req.Channel && s.Nonce == req.Nonce {
			return true
		}
	}
	if p, ok := l.parked[req.Session]; ok && p.s.Channel == req.Channel && p.s.Nonce == req.Nonce && now.Sub(p.at) <= parkedFor {
		return true
	}
	for i := range e.tokens { // the session is not in a report yet
		t := &e.tokens[i]
		if t.lb == lb && t.ch == req.Channel && t.nonce == req.Nonce && now.Sub(t.at) <= grantWindow && (t.holder == "" || t.holder == req.Session) {
			t.holder = req.Session
			return true
		}
	}
	return false
}

// parkedFor: how long a paused film's session is known (a little longer than
// the servers keep it).
const parkedFor = access.ParkFor + 5*time.Minute

// parkedPerLine bounds the paused films of one line on a server (a line may
// have many viewers).
const parkedPerLine = 64

type parkedSession struct {
	s  uplink.ReportSession
	at time.Time
}

// park keeps the VOD sessions that left a server's report: the server takes
// one up again when its player goes on (access.ParkFor), and it is granted
// then without a new token (e.mu held).
func (e *Engine) park(l *lbLive, reported []uplink.ReportSession, now time.Time) {
	in := make(map[string]bool, len(reported))
	for _, s := range reported {
		in[s.Session] = true
		l.unpark(s.Session)
	}
	for _, s := range l.rep.Sessions {
		if !isTitle(s.Channel) || in[s.Session] || e.ended(s.Session, now) || now.Before(e.closing[s.Session]) {
			continue // a channel, or it goes on, or it was ended for good
		}
		if at, ok := e.revoked[s.Line]; ok && s.Started.Before(at) {
			continue
		}
		l.keepParked(parkedSession{s, now})
	}
	if now.Sub(l.parkedSwept) < time.Minute {
		return
	}
	l.parkedSwept = now
	for id, p := range l.parked {
		if now.Sub(p.at) > parkedFor {
			l.unpark(id)
		}
	}
}

func (l *lbLive) keepParked(p parkedSession) {
	if l.parked == nil {
		l.parked, l.parkedOf = map[string]parkedSession{}, map[uint64]map[string]bool{}
	}
	mine := l.parkedOf[p.s.Line]
	if mine == nil {
		mine = map[string]bool{}
		l.parkedOf[p.s.Line] = mine
	}
	if len(mine) >= parkedPerLine {
		oldest := ""
		for id := range mine {
			if oldest == "" || l.parked[id].at.Before(l.parked[oldest].at) {
				oldest = id
			}
		}
		delete(l.parked, oldest)
		delete(mine, oldest)
	}
	l.parked[p.s.Session] = p
	mine[p.s.Session] = true
}

func (l *lbLive) unpark(id string) {
	p, ok := l.parked[id]
	if !ok {
		return
	}
	delete(l.parked, id)
	if mine := l.parkedOf[p.s.Line]; len(mine) > 1 {
		delete(mine, id)
	} else {
		delete(l.parkedOf, p.s.Line)
	}
}

// seriesOf names the series of episodes no file on the servers names: the
// titles of playlists.
func (e *Engine) seriesOf(num uint64) int64 {
	e.mu.Lock()
	id, ok := e.remoteItems[num]
	e.mu.Unlock()
	if ok || num < vodEpisodeOffset || e.d.pool == nil {
		return id
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := e.d.pool.QueryRow(ctx, `SELECT COALESCE((SELECT item_id FROM vod_episodes WHERE id = $1), 0)`, int64(num-vodEpisodeOffset)).Scan(&id); err != nil {
		return 0
	}
	e.mu.Lock()
	e.nameRemote(num, id)
	e.mu.Unlock()
	return id
}

// nameRemote (e.mu held).
func (e *Engine) nameRemote(num uint64, item int64) {
	if e.remoteItems == nil || len(e.remoteItems) > 100_000 {
		e.remoteItems = map[uint64]int64{}
	}
	e.remoteItems[num] = item
}
