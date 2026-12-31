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

// ParkFor is how long the session of a movie or an episode can be taken up
// again after it went idle: the film was paused and the player goes on with
// the address it has. Meanwhile it is no connection of the line.
const ParkFor = 4 * time.Hour

// fileChannel marks the channel numbers of files (uplink.VODChannel).
const fileChannel = 1 << 63

// Session is one viewer on an LB.
type Session struct {
	Nonce    uint64
	ID       string
	Line     uint64
	Channel  uint64
	IP       netip.Addr
	Peer     netip.Addr // the viewer's address of the other family it plays from (Claims.Peer)
	Started  time.Time
	Issued   time.Time // of the token it was opened with (zero: from an agent before 2.0.4)
	LastSeen time.Time
}

// from: the session's requests come from its address, or from the viewer's
// other one.
func (s *Session) from(ip netip.Addr) bool {
	return ip == s.IP || s.Peer.IsValid() && ip == s.Peer
}

// Sessions holds the LB's sessions.
type Sessions struct {
	mu   sync.Mutex
	byID map[string]*Session
	// parked: idle sessions of files, for ParkFor
	parked map[string]*Session
	now    func() time.Time
}

// NewSessions returns an empty store.
func NewSessions() *Sessions {
	return &Sessions{byID: map[string]*Session{}, parked: map[string]*Session{}, now: time.Now}
}

func (c Claims) issued() time.Time {
	if c.Expires.IsZero() {
		return time.Time{}
	}
	return c.Expires.Add(-TokenTTL)
}

// RevokedBy tells whether a revocation of the session's line at that time
// ends it: it was opened with a token issued before (as Verifier.Verify
// refuses one). A repeated revocation ends nothing that came after it.
func (s *Session) RevokedBy(at time.Time) bool {
	if s.Issued.IsZero() {
		return s.Started.Before(at.Add(TokenTTL + ClockSkew))
	}
	return !s.Issued.After(at)
}

// Open starts a session for verified claims.
func (s *Sessions) Open(c Claims) *Session {
	var b [18]byte
	_, _ = rand.Read(b[:])
	now := s.now()
	ss := &Session{Nonce: c.Nonce, ID: base64.RawURLEncoding.EncodeToString(b[:]), Line: c.Line, Channel: c.Channel, IP: c.IP, Peer: c.Peer, Started: now, Issued: c.issued(), LastSeen: now}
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
			s.expire(id, ss)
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
	ss := &Session{Nonce: c.Nonce, ID: base64.RawURLEncoding.EncodeToString(b[:]), Line: c.Line, Channel: c.Channel, IP: c.IP, Peer: c.Peer, Started: now, Issued: c.issued(), LastSeen: now}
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
	if ok && now.Sub(ss.LastSeen) > SessionIdle {
		s.expire(id, ss)
		ok = false
	}
	if !ok {
		if ss = s.parked[id]; ss == nil || now.Sub(ss.LastSeen) > ParkFor {
			delete(s.parked, id)
			return nil, false
		}
	}
	if ss.Channel != channel || !ss.from(ip.Unmap()) {
		return nil, false
	}
	if !ok { // a paused film goes on; as a new viewer when the line's connections are counted
		delete(s.parked, id)
		s.byID[id] = ss
		ss.Started = now
	}
	ss.LastSeen = now
	cp := *ss
	return &cp, true
}

// expire takes out a session without requests (s.mu held).
func (s *Sessions) expire(id string, ss *Session) {
	delete(s.byID, id)
	if ss.Channel&fileChannel != 0 && s.now().Sub(ss.LastSeen) <= ParkFor {
		s.parked[id] = ss
	}
}

// Parked lists the idle sessions of files that can still be taken up again,
// and forgets the others.
func (s *Sessions) Parked() []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out := make([]Session, 0, len(s.parked))
	for id, ss := range s.parked {
		if now.Sub(ss.LastSeen) > ParkFor {
			delete(s.parked, id)
			continue
		}
		out = append(out, *ss)
	}
	return out
}

// Close ends a session for good.
func (s *Sessions) Close(id string) {
	s.mu.Lock()
	delete(s.byID, id)
	delete(s.parked, id)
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
	for id, ss := range s.parked {
		if ss.Line == line {
			delete(s.parked, id)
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
			s.expire(id, ss)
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
			s.expire(id, ss)
			continue
		}
		out = append(out, *ss)
	}
	return out
}

// ByNonce is the session opened with the token of this nonce ("": none).
func (s *Sessions) ByNonce(nonce uint64) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, v := range s.byID {
		if nonce != 0 && v.Nonce == nonce {
			return id
		}
	}
	return ""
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
