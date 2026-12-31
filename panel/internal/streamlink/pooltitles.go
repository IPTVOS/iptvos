package streamlink

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
)

// Movies and episodes in the provider account pool (pool.go). A title of a
// provider with an enforced limit takes a connection of the pool while it is
// read, like a channel's source: on a stream server the slot comes with the
// answer to its question for the source (onVODSource) and is kept by the
// server's reports; for a title the panel passes on (server 0) the panel
// holds it itself. Channels and titles share the same connections.

const (
	// titleChannel is the "channel" of the slots of titles; their holder is
	// "vod/<provider>/<session>".
	titleChannel = "vod"
	// titleLinger is how long the panel keeps a slot between two requests of
	// a player (as the servers do).
	titleLinger = 10 * time.Second
	// titleWait is how long a title waits for a connection to come back: the
	// viewer's film before it may just be ending.
	titleWait = 3 * time.Second
	// titleWaitOwn: the same when the viewer still has a film of the provider
	// on a server, which says with its next report that nobody
	// reads it, or for an HLS title gives the slot back after titleLinger.
	titleWaitOwn = titleLinger + time.Second
)

// titleUse is who watches what on a slot.
type titleUse struct {
	line uint64
	ip   string
	num  uint64 // 0: not known (restored)
	n    int    // requests the panel passes on now (server 0)
	idle bool   // a server's: nobody reads it now, by its last report
	hls  bool   // the panel's: its player pauses between two segments
}

func titleHolder(prov int64, session string) string {
	return stickyKey(titleChannel, prov) + "/" + session
}

func (s *poolSlot) saved(holder string) savedSlot {
	v := savedSlot{Holder: holder, Channel: s.ch, Provider: s.prov, Account: s.acct}
	if s.title != nil {
		v.Line, v.IP = s.title.line, s.title.ip
	}
	return v
}

func (v savedSlot) restored() *poolSlot {
	s := &poolSlot{ch: v.Channel, prov: v.Provider, acct: v.Account, at: time.Now()}
	if v.Channel == titleChannel {
		s.title = &titleUse{line: v.Line, ip: v.IP}
	}
	return s
}

// titlesOn counts the titles on provider prov's accounts (e.mu held).
func (e *Engine) titlesOn(prov int64) int {
	n := 0
	for _, s := range e.slots {
		if s.title != nil && s.prov == prov {
			n++
		}
	}
	return n
}

// ProviderTitles counts the movies and episodes read from provider prov now.
func (e *Engine) ProviderTitles(prov int64) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.titlesOn(prov)
}

// titlesFull: a viewer's title could not get a connection of provider prov.
// One who already watches a title of it is let through: a seek or the next
// film takes the place of the one before (e.mu held).
func (e *Engine) titlesFull(prov int64, line uint64, ip string, now time.Time) bool {
	p := e.pools[prov]
	if p == nil || !e.poolReady() {
		return false
	}
	e.slotTick(now)
	for _, a := range p.accounts {
		if (a.id == 0 || p.lineUser != "") && e.slotsOn(prov, a.id) < e.capOf(prov, p, a) {
			return false
		}
	}
	for _, s := range e.slots {
		if s.title != nil && s.prov == prov && s.title.line == line && s.title.ip == ip {
			return false
		}
	}
	return true
}

// titleGap is the pause between two segments of an HLS title.
const titleGap = 6 * time.Second

// free: the viewer's next film can have the connection of slot s on server
// lb (e.mu held).
func (s *poolSlot) free(lb uint32, now time.Time) bool {
	if lb != 0 {
		return s.title.idle
	}
	return s.title.n == 0 && (!s.title.hls || now.Sub(s.at) > titleGap)
}

// adoptTitle counts a connection a server holds for a title that Main lost
// sight of (the server was away for a while), when the session is one Main
// knows (e.mu held).
func (e *Engine) adoptTitle(l *lbLive, k slotKey, s uplink.SlotHeld, now time.Time) bool {
	p := e.pools[s.Provider]
	if p == nil || s.Idle || now.Sub(e.released[k]) <= releasedFor || !slices.ContainsFunc(p.accounts, func(a poolAccount) bool { return a.id == s.Account }) {
		return false
	}
	id, ok := strings.CutPrefix(s.Holder, titleHolder(s.Provider, ""))
	if !ok {
		return false
	}
	v, ok := l.parked[id] // its session is over, another one of the viewer reads on
	if i := slices.IndexFunc(l.rep.Sessions, func(r uplink.ReportSession) bool { return r.Session == id }); i >= 0 {
		v.s, ok = l.rep.Sessions[i], true
	}
	if !ok || !isTitle(v.s.Channel) {
		return false
	}
	e.slots[k] = &poolSlot{ch: titleChannel, prov: s.Provider, acct: s.Account, at: now, title: &titleUse{line: v.s.Line, ip: v.s.IP, num: v.s.Channel &^ uplink.VODChannel(0)}}
	return true
}

// lastAccount notes the account a session's title was read with: the links
// of an HLS title belong to it (e.mu held).
func (e *Engine) lastAccount(k slotKey, acct int64, now time.Time) {
	if e.titleAcct == nil {
		e.titleAcct = map[slotKey]lastAcct{}
	}
	if len(e.titleAcct) >= 20_000 {
		for old, v := range e.titleAcct {
			if now.Sub(v.at) > time.Hour {
				delete(e.titleAcct, old)
			}
		}
		if len(e.titleAcct) >= 20_000 {
			clear(e.titleAcct)
		}
	}
	e.titleAcct[k] = lastAcct{acct, now}
}

type lastAcct struct {
	acct int64
	at   time.Time
}

// pickTitle is pickAccount with the session's last account first (e.mu held).
func (e *Engine) pickTitle(k slotKey, prov int64, raw string) (int64, string, bool) {
	p := e.pools[prov]
	if last, ok := e.titleAcct[k]; ok && p != nil {
		for _, a := range p.accounts {
			if a.id == last.acct && e.slotsOn(prov, a.id) < e.capOf(prov, p, a) {
				if u, ok := p.accountURL(raw, a); ok {
					return a.id, u, true
				}
			}
		}
	}
	return e.pickAccount(prov, titleChannel, raw)
}

// sourceLogin names the login in src's address when the provider has other
// accounts whose login may take its place.
func (e *Engine) sourceLogin(prov, acct int64, src *vodremote.Source) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.pools[prov]
	if p == nil || p.lineUser == "" {
		return
	}
	for _, a := range p.accounts {
		if a.id == acct && a.id != 0 {
			src.User, src.Pass = a.user, a.pass
			return
		}
	}
	if u, p, ok := xtreamLogin(src.URL); ok { // the provider's own line
		src.User, src.Pass = u, p
	}
}

// panelShares is how many requests of a viewer the panel passes on for a
// title on one connection of a provider that has no free one.
const panelShares = 3

// takeTitle takes a slot for a title and puts its account's login into src.
// pooled is false when the provider has no limit. It waits up to titleWait
// for a place, or for the servers' first reports after a start.
func (e *Engine) takeTitle(ctx context.Context, k slotKey, prov int64, use titleUse, src *vodremote.Source) (acct int64, pooled bool, err error) {
	wait := titleWait
	e.mu.Lock()
	for old, s := range e.slots {
		if old != k && s.title != nil && s.prov == prov && s.title.line == use.line && s.title.ip == use.ip {
			if old.lb == k.lb && s.title.num == use.num && !s.free(old.lb, time.Now()) {
				wait = 0 // the same title: this request may share its connection
				break
			}
			wait = titleWaitOwn
		}
	}
	deadline := time.Now().Add(wait)
	e.mu.Unlock()
	for {
		acct, u, pooled, err := e.tryTitle(k, prov, use, src.URL, time.Now())
		if err == nil {
			src.URL = u
			e.sourceLogin(prov, acct, src)
			return acct, pooled, nil
		}
		if time.Now().After(deadline) {
			if errors.Is(err, uplink.ErrSlotFull) {
				e.log.Warn("provider connection refused: every account of the provider is full", "provider", prov, "title", use.num, "lb", k.lb)
			}
			return 0, false, err
		}
		select {
		case <-ctx.Done():
			return 0, false, err
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (e *Engine) tryTitle(k slotKey, prov int64, use titleUse, raw string, now time.Time) (acct int64, u string, pooled bool, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.pools[prov]
	if p == nil {
		return 0, raw, false, nil
	}
	if s := e.slots[k]; s != nil && s.title != nil {
		for _, a := range p.accounts {
			if a.id == s.acct {
				if u, ok := p.accountURL(raw, a); ok {
					s.at, s.title.idle, s.title.hls = now, false, s.title.hls || use.hls
					if k.lb == 0 {
						s.title.n++
					}
					return a.id, u, true, nil
				}
			}
		}
		delete(e.slots, k) // its account is gone: a new pick
	}
	if !e.poolReady() {
		return 0, "", false, errPoolNotReady
	}
	e.slotTick(now)
	acct, u, ok := e.pickTitle(k, prov, raw)
	if !ok {
		// a film the same viewer read before and nobody reads now
		for old, s := range e.slots {
			if s.title == nil || s.prov != prov || s.title.line != use.line || s.title.ip != use.ip || !s.free(old.lb, now) {
				continue
			}
			delete(e.slots, old)
			e.released[old] = now
			if acct, u, ok = e.pickTitle(k, prov, raw); ok {
				break
			}
		}
	}
	if !ok {
		return 0, "", false, uplink.ErrSlotFull
	}
	use.n = 0
	if k.lb == 0 {
		use.n = 1
	}
	e.slots[k] = &poolSlot{ch: titleChannel, prov: prov, acct: acct, at: now, title: &use}
	delete(e.released, k)
	e.lastAccount(k, acct, now)
	return acct, u, true, nil
}

// PanelTitle takes a provider connection for a title the panel passes on
// itself: session names the viewer's use of it, release ends this request.
// ErrProviderFull: every connection is in use.
func (e *Engine) PanelTitle(ctx context.Context, line int64, ip, session string, title uint64, prov int64, src *vodremote.Source) (release func(), err error) {
	if a, err := netip.ParseAddr(ip); err == nil {
		ip = a.Unmap().String()
	}
	k := slotKey{0, titleHolder(prov, session)}
	use := titleUse{line: uint64(line), ip: ip, num: title}
	if vodremote.InPlaylist(ctx) {
		use.hls = true
	} else if u, err := url.Parse(src.URL); err == nil {
		use.hls = strings.HasSuffix(strings.ToLower(u.Path), ".m3u8")
	}
	_, pooled, err := e.takeTitle(ctx, k, prov, use, src)
	if errors.Is(err, uplink.ErrSlotFull) {
		err = ErrProviderFull
		e.mu.Lock()
		for old, s := range e.slots { // the same title in another request of this viewer
			if old.lb == 0 && s.prov == prov && s.title.n > 0 && s.title.n < panelShares && s.title.line == uint64(line) && s.title.ip == ip && s.title.num == title {
				k = old
				break
			}
		}
		shared := e.slots[k] != nil
		e.mu.Unlock()
		if shared {
			_, pooled, err = e.takeTitle(ctx, k, prov, use, src)
		}
	}
	if err != nil || !pooled {
		return func() {}, err
	}
	e.mu.Lock()
	mine := e.slots[k]
	e.mu.Unlock()
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if s := e.slots[k]; s != nil && s == mine {
			s.title.n--
			s.at = time.Now()
		}
	}, nil
}

// viewerOfSession is the line and the address behind a server's question
// (remoteGrant allowed it).
func (e *Engine) viewerOfSession(lb uint32, req uplink.VODSourceRequest) (uint64, string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if l := e.live[lb]; l != nil {
		for _, s := range l.rep.Sessions {
			if s.Session == req.Session {
				return s.Line, s.IP
			}
		}
		if p, ok := l.parked[req.Session]; ok {
			return p.s.Line, p.s.IP
		}
	}
	for _, t := range e.tokens {
		if t.lb == lb && t.holder == req.Session && t.nonce == req.Nonce {
			return t.line, t.ip.String()
		}
	}
	return 0, ""
}
