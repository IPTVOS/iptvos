package access

import (
	"crypto/rand"
	"encoding/base64"
	"net/netip"
	"sync"
	"time"
)

// SessionIdle ends a session without requests.
const SessionIdle = 60 * time.Second

// Session is one viewer on an LB.
type Session struct {
	Nonce    uint64
	ID       string
	Line     uint64
	Channel  uint64
	IP       netip.Addr
	Started  time.Time
	LastSeen time.Time
}

// Sessions holds the LB's sessions.
type Sessions struct {
	mu   sync.Mutex
	byID map[string]*Session
	now  func() time.Time
}

// NewSessions returns an empty store.
func NewSessions() *Sessions { return &Sessions{byID: map[string]*Session{}, now: time.Now} }

// Open starts a session for verified claims.
func (s *Sessions) Open(c Claims) *Session {
	var b [18]byte
	_, _ = rand.Read(b[:])
	now := s.now()
	ss := &Session{Nonce: c.Nonce, ID: base64.RawURLEncoding.EncodeToString(b[:]), Line: c.Line, Channel: c.Channel, IP: c.IP, Started: now, LastSeen: now}
	s.mu.Lock()
	s.byID[ss.ID] = ss
	s.mu.Unlock()
	return ss
}

// OpenIf opens a session only when admit allows it for the line's current
// live sessions on this LB; the count and the open happen under one lock,
// so two viewers of one line cannot both take the last place.
func (s *Sessions) OpenIf(c Claims, admit func(current int) bool) (*Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	current := 0
	for id, ss := range s.byID {
		if now.Sub(ss.LastSeen) > SessionIdle {
			delete(s.byID, id)
			continue
		}
		if ss.Line == c.Line {
			current++
		}
	}
	if !admit(current) {
		return nil, false
	}
	var b [18]byte
	_, _ = rand.Read(b[:])
	ss := &Session{Nonce: c.Nonce, ID: base64.RawURLEncoding.EncodeToString(b[:]), Line: c.Line, Channel: c.Channel, IP: c.IP, Started: now, LastSeen: now}
	s.byID[ss.ID] = ss
	return ss, true
}

// Touch finds a live session for id, from the same address and for the same
// channel, and extends it.
func (s *Sessions) Touch(id string, channel uint64, ip netip.Addr) (*Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, ok := s.byID[id]
	now := s.now()
	if !ok || now.Sub(ss.LastSeen) > SessionIdle {
		if ok {
			delete(s.byID, id)
		}
		return nil, false
	}
	if ss.Channel != channel || ss.IP != ip.Unmap() {
		return nil, false
	}
	ss.LastSeen = now
	cp := *ss
	return &cp, true
}

// Close ends a session.
func (s *Sessions) Close(id string) {
	s.mu.Lock()
	delete(s.byID, id)
	s.mu.Unlock()
}

// CloseLine ends every session of a line (revoked, or closed by Main).
func (s *Sessions) CloseLine(line uint64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for id, ss := range s.byID {
		if ss.Line == line {
			delete(s.byID, id)
			n++
		}
	}
	return n
}

// Count returns the live sessions per line and drops expired ones. This is
// the LB's own count, the one that counts (Main adds the LBs' counts up).
func (s *Sessions) Count() map[uint64]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out := map[uint64]int{}
	for id, ss := range s.byID {
		if now.Sub(ss.LastSeen) > SessionIdle {
			delete(s.byID, id)
			continue
		}
		out[ss.Line]++
	}
	return out
}

// Snapshot lists the live sessions (for reconciliation with Main) and
// drops expired ones.
func (s *Sessions) Snapshot() []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out := make([]Session, 0, len(s.byID))
	for id, ss := range s.byID {
		if now.Sub(ss.LastSeen) > SessionIdle {
			delete(s.byID, id)
			continue
		}
		out = append(out, *ss)
	}
	return out
}

// SessionNonce links a direct provider request to a viewer grant.
func (s *Sessions) SessionNonce(id string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.byID[id]; v != nil {
		return v.Nonce
	}
	return 0
}
