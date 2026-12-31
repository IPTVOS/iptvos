package streamlink

import (
	"context"
	"errors"
	"net/netip"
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
)

// titleUse is who watches what on a slot.
type titleUse struct {
	line uint64
	ip   string
	num  uint64 // 0: not known (restored)
	n    int    // requests the panel passes on now (server 0)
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

// takeTitle takes a slot for a title and puts its account's login into src.
// pooled is false when the provider has no limit. It waits up to titleWait
// for a place, or for the servers' first reports after a start.
func (e *Engine) takeTitle(ctx context.Context, k slotKey, prov int64, use titleUse, src *vodremote.Source) (acct int64, pooled bool, err error) {
	deadline := time.Now().Add(titleWait)
	for {
		acct, u, pooled, err := e.tryTitle(k, prov, use, src.URL, time.Now())
		if err == nil {
			src.URL = u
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
					s.at = now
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
	acct, u, ok := e.pickAccount(prov, titleChannel, raw)
	if !ok {
		// the same viewer's older session of this title: the player opened
		// the title again to seek; its new session takes the place
		for old, s := range e.slots {
			if s.title == nil || s.prov != prov || use.num == 0 || s.title.num != use.num || s.title.line != use.line || s.title.ip != use.ip {
				continue
			}
			delete(e.slots, old)
			e.released[old] = now
			if acct, u, ok = e.pickAccount(prov, titleChannel, raw); ok {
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
	e.mu.Lock()
	for old, s := range e.slots { // the film this viewer read before, idle now
		if old.lb == 0 && old != k && s.title.n == 0 && s.title.line == uint64(line) && s.title.ip == ip {
			delete(e.slots, old)
		}
	}
	e.mu.Unlock()
	_, pooled, err := e.takeTitle(ctx, k, prov, titleUse{line: uint64(line), ip: ip, num: title}, src)
	if errors.Is(err, uplink.ErrSlotFull) {
		err = ErrProviderFull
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
