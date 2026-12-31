package streamlink

import (
	"encoding/json"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"net/netip"
	"os"
	"path/filepath"
	"time"
)

// A short-lived encrypted checkpoint keeps the last confirmed bindings
// through Main restarts. The next report must match the same enrollment.
type grantCheckpoint struct {
	At      time.Time
	Servers map[uint32]*serverGrants
}
type serverGrants struct {
	Fingerprint string
	Sessions    []uplink.ReportSession
	Slots       []savedSlot
	Pending     []savedGrant
	Parked      []savedParked
}
type savedParked struct {
	Session uplink.ReportSession
	At      time.Time
}
type savedSlot struct {
	Holder, Channel   string
	Provider, Account int64
	Line              uint64 `json:",omitempty"` // a title's viewer
	IP                string `json:",omitempty"`
}
type savedGrant struct {
	Line, Channel, Nonce uint64
	IP                   string
	At                   time.Time
}

func (e *Engine) saveGrants() {
	if e.o.DataDir == "" || e.o.Box == nil {
		return
	}
	sealed := e.sealGrants()
	if sealed == "" {
		return
	}
	e.writeGrants(sealed)
}
func (e *Engine) sealGrants() string {
	if e.o.Box == nil {
		return ""
	}
	c := grantCheckpoint{time.Now(), map[uint32]*serverGrants{}}
	e.mu.Lock()
	for id, l := range e.live {
		s := e.servers[id]
		if s.Status != StatusActive || s.CertFP == "" || time.Since(l.repAt) > uplink.MaxBridge+reportFresh {
			continue
		}
		b := &serverGrants{Fingerprint: s.CertFP}
		for _, v := range l.rep.Sessions {
			v.UserAgent = ""
			b.Sessions = append(b.Sessions, v)
		}
		for _, p := range l.parked {
			p.s.UserAgent = ""
			b.Parked = append(b.Parked, savedParked{p.s, p.at})
		}
		c.Servers[id] = b
	}
	for k, s := range e.slots {
		if b := c.Servers[k.lb]; b != nil {
			b.Slots = append(b.Slots, s.saved(k.holder))
		}
	}
	for _, t := range e.tokens {
		if b := c.Servers[t.lb]; b != nil && !t.spent && time.Since(t.at) < grantWindow {
			b.Pending = append(b.Pending, savedGrant{t.line, t.ch, t.nonce, t.ip.String(), t.at})
		}
	}
	e.mu.Unlock()
	raw, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return e.o.Box.Seal(string(raw))
}
func (e *Engine) writeGrants(sealed string) {
	dst := filepath.Join(e.o.DataDir, "playback-grants.sealed")
	f, err := os.CreateTemp(e.o.DataDir, ".playback-*")
	if err == nil {
		defer os.Remove(f.Name())
		_, err = f.WriteString(sealed)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err == nil {
			err = os.Rename(f.Name(), dst)
		}
	}
	if err != nil {
		e.log.Warn("playback checkpoint not saved", "err", err)
	}
}

func (e *Engine) restoreGrants() {
	if e.o.DataDir == "" || e.o.Box == nil {
		return
	}
	data, err := os.ReadFile(filepath.Join(e.o.DataDir, "playback-grants.sealed"))
	if err != nil {
		return
	}
	e.openGrants(string(data))
}
func (e *Engine) openGrants(sealed string) {
	if e.o.Box == nil {
		return
	}
	raw, err := e.o.Box.Open(sealed)
	var c grantCheckpoint
	if err != nil || json.Unmarshal([]byte(raw), &c) != nil || time.Since(c.At) > uplink.MaxBridge+reportFresh || time.Since(c.At) < 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, b := range c.Servers {
		s := e.servers[id]
		if b == nil || s.Status != StatusActive || s.CertFP == "" || s.CertFP != b.Fingerprint {
			continue
		}
		l := e.lb(id)
		l.rep.Sessions = b.Sessions
		for _, p := range b.Parked {
			if l.parked == nil {
				l.parked = map[string]parkedSession{}
			}
			l.parked[p.Session.Session] = parkedSession{p.Session, p.At}
		}
		for _, v := range b.Slots {
			e.slots[slotKey{id, v.Holder}] = v.restored()
		}
		for _, t := range b.Pending {
			if ip, err := netip.ParseAddr(t.IP); err == nil && time.Since(t.At) < grantWindow {
				e.tokens = append(e.tokens, issued{line: t.Line, ch: t.Channel, nonce: t.Nonce, ip: ip, at: t.At, lb: id})
			}
		}
	}
}
