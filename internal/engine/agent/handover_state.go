package agent

// What an update takes along of the providers' side: each channel's source
// (its connection, or its place in an HLS playlist), the provider
// connections Main granted, and the channels' routes. With it the new
// process goes on reading without asking anybody and without a second
// connection at a provider.

import (
	"net/netip"
	"os"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/upgrade"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// carriedSource is channel.Carried in the state; its descriptor is a handed
// connection of its own (connMeta.Source).
type carriedSource struct {
	Source  int                 `json:"source"`
	Spec    string              `json:"spec"`
	Session *norm.Session       `json:"session,omitempty"`
	Handed  *source.HandedState `json:"handed,omitempty"`
}

// slotHandover is a provider connection Main granted.
type slotHandover struct {
	Provider int64             `json:"provider"`
	Account  int64             `json:"account"`
	URLs     map[string]string `json:"urls,omitempty"`
	// a title's
	Keep     time.Duration     `json:"keep,omitempty"`
	Line     uint64            `json:"line,omitempty"`
	Num      uint64            `json:"num,omitempty"`
	IP       netip.Addr        `json:"ip"`
	Src      *uplink.VODSource `json:"src,omitempty"`
	Playlist bool              `json:"playlist,omitempty"`
}

// routeHandover is a channel's route.
type routeHandover struct {
	Seed     bool      `json:"seed,omitempty"`
	Parent   *Upstream `json:"parent,omitempty"`
	Fallback bool      `json:"fallback,omitempty"`
	FellBack bool      `json:"fell_back,omitempty"`
}

// halt stops the channels for an update, all at once. With carry each one
// leaves its source to the next process: what goes as state is returned, the
// descriptors as connections.
func (a *Agent) halt(chs []*channel.Channel, carry bool) (map[string]carriedSource, []upgrade.HandedConn) {
	left := make([]*channel.Carried, len(chs))
	var wg sync.WaitGroup
	for i, c := range chs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if carry {
				left[i] = c.HandOver()
			} else {
				c.Halt()
			}
		}()
	}
	wg.Wait()
	srcs := map[string]carriedSource{}
	var conns []upgrade.HandedConn
	var handed []*source.Handed
	for i, l := range left {
		if l == nil {
			continue
		}
		id := chs[i].Config().ID
		s := carriedSource{Source: l.Source, Spec: l.Spec, Session: l.Session}
		if h := l.Handed; h != nil && h.File != nil {
			s.Handed = &h.State
			conns = append(conns, upgrade.HandedConn{Meta: connMeta{Source: id}.json(), File: h.File})
			h.File = nil // closed with the handoff
			handed = append(handed, h)
		}
		srcs[id] = s
	}
	a.ho.mu.Lock()
	a.ho.out = handed
	a.ho.mu.Unlock()
	return srcs, conns
}

// waitTails waits until this process has passed on what it still downloads
// for the sources that went to the next one, at most d, or until stop.
func (h *handover) waitTails(d time.Duration, stop <-chan struct{}) {
	h.mu.Lock()
	out := h.out
	h.out = nil
	h.mu.Unlock()
	late := time.After(d)
	over := false
	for _, s := range out {
		if s.Tail != nil && !over {
			select {
			case <-s.Tail:
			case <-stop:
				over = true
			case <-late:
				over = true
			}
		}
		s.Close()
	}
}

// SourcesLinger is the longest the old process stays for the HLS segments it
// was downloading: the next one plays them in real time, and a segment that
// does not come any more ends before by the source's own limits.
const SourcesLinger = 3 * time.Minute

// FinishSources waits until the old process has passed on what it still
// downloads for the sources that went to the next one, or until stop.
func (a *Agent) FinishSources(stop <-chan struct{}) {
	a.past.wait(10 * time.Second)
	a.ho.waitTails(SourcesLinger, stop)
}

// takeBack gives up the handed sources after a failed update: nothing may
// read a provider on when the channels open their sources again.
func (h *handover) takeBack() {
	h.mu.Lock()
	out := h.out
	h.out = nil
	h.mu.Unlock()
	for _, s := range out {
		s.Close()
	}
	late := time.After(time.Second)
	for _, s := range out {
		if s.Tail != nil {
			select {
			case <-s.Tail:
			case <-late:
				return
			}
		}
	}
}

// carryOn keeps what the old process left of the sources for the channels
// that start soon. It returns the channels that ran: they go on running, with
// or without a viewer.
func (h *handover) carryOn(srcs map[string]carriedSource, files map[string]*os.File, pasts *pastLoader) (soon []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.carried = map[string]*channel.Carried{}
	for id, s := range srcs {
		c := &channel.Carried{Source: s.Source, Spec: s.Spec, Session: s.Session}
		if f := files[id]; f != nil && s.Handed != nil {
			c.Handed = &source.Handed{State: *s.Handed, File: f}
			delete(files, id)
		}
		if pasts != nil {
			c.Past = pasts.get(id)
		}
		soon = append(soon, id)
		h.carried[id] = c
	}
	for _, f := range files {
		f.Close()
	}
	return soon
}

// from takes what the old process left of a channel that starts now.
func (h *handover) from(id string) (*norm.Timeline, *channel.Carried) {
	h.mu.Lock()
	defer h.mu.Unlock()
	tl, ok := h.tl[id]
	c := h.carried[id]
	delete(h.tl, id)
	delete(h.carried, id)
	if !time.Now().Before(h.tlUntil) {
		c.Close()
		return nil, nil
	}
	if !ok { // it had no output yet
		return nil, c
	}
	if c == nil { // nothing of its source, but its viewers go on with its first packet
		c = &channel.Carried{}
	}
	return &tl, c
}

func (h *handover) dropCarried(id string) {
	h.mu.Lock()
	c := h.carried[id]
	delete(h.carried, id)
	h.mu.Unlock()
	c.Close()
}

func (s *slotState) export() map[string]slotHandover {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]slotHandover, len(s.held))
	for holder, h := range s.held {
		o := slotHandover{Provider: h.prov, Account: h.acct, URLs: h.urls, Keep: h.keep, Line: h.line, Num: h.num, IP: h.ip, Playlist: h.playlist}
		if h.ip.IsValid() {
			src := h.src
			o.Src = &src
		}
		out[holder] = o
	}
	return out
}

// importSlots holds the old process's provider connections as if their last
// use had just ended: what goes on uses them again, the others go back.
func (a *Agent) importSlots(list map[string]slotHandover) {
	s := &a.slots
	s.mu.Lock()
	var release []func(bool)
	for holder, o := range list {
		if s.held == nil {
			s.held = map[string]*heldSlot{}
		}
		if s.held[holder] != nil {
			continue
		}
		h := &heldSlot{prov: o.Provider, acct: o.Account, urls: o.URLs, keep: o.Keep, line: o.Line, num: o.Num, ip: o.IP, playlist: o.Playlist}
		if h.urls == nil {
			h.urls = map[string]string{}
		}
		if o.Src != nil {
			h.src = *o.Src
		}
		s.held[holder] = h
		h.use()
		release = append(release, a.slotRelease(holder, h, false))
	}
	s.mu.Unlock()
	for _, f := range release {
		f(false)
	}
}

func (r *relayState) export() map[string]routeHandover {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]routeHandover{}
	for id, rt := range r.routes {
		if !rt.seed && !rt.relay {
			continue
		}
		o := routeHandover{Seed: rt.seed, Fallback: rt.fallback, FellBack: rt.fellBack}
		if rt.relay {
			p := rt.parent
			o.Parent = &p
		}
		out[id] = o
	}
	return out
}

// restore sets the old process's routes: Main sends its own in a moment, and
// one that is the same then changes nothing.
func (r *relayState) restore(list map[string]routeHandover) {
	for id, o := range list {
		r.set(id, o.Seed, o.Parent, o.Fallback)
		r.mu.Lock()
		r.get(id).fellBack = o.FellBack
		r.mu.Unlock()
	}
}
