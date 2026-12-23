package seed

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Lease errors.
var (
	ErrHeld  = errors.New("seed: the channel has another live seed")
	ErrLost  = errors.New("seed: the lease is lost")
	ErrStale = errors.New("seed: stale fencing token")
)

// Grant is one holder's lease on a channel's seed role.
type Grant struct {
	Channel string
	Holder  string
	Token   uint64 // fencing token: higher for every new holding of the channel
	Expires time.Time
}

// Lease makes sure a channel has at most one seed at a time. A holder must
// renew before the TTL (30 s) ends; a lease that ran out can be taken by
// another server with a higher fencing token, and Check refuses the old
// token from then on, so a seed that was cut off and comes back cannot act
// as the seed any more. Main's Redis implementation comes later; MemLease
// is the in-memory one (one Main process, tests).
type Lease interface {
	// Acquire takes the channel's lease for holder. Taking it again while
	// holding it extends it and keeps the token. Another live holder:
	// ErrHeld.
	Acquire(ctx context.Context, channel, holder string) (Grant, error)
	// Renew extends a grant. ErrLost when it ran out and another holder
	// took it, or when it was released.
	Renew(ctx context.Context, g Grant) (Grant, error)
	// Release gives a grant up (no error when it is already gone).
	Release(ctx context.Context, g Grant) error
	// Check reports nil when token is the channel's live token.
	Check(ctx context.Context, channel string, token uint64) error
}

// MemLease is an in-memory Lease.
type MemLease struct {
	TTL time.Duration    // 30 s
	Now func() time.Time // time.Now

	mu    sync.Mutex
	state map[string]*memEntry
}

type memEntry struct {
	holder  string
	token   uint64 // last token given for the channel
	expires time.Time
	live    bool
}

func (m *MemLease) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *MemLease) ttl() time.Duration {
	if m.TTL <= 0 {
		return 30 * time.Second
	}
	return m.TTL
}

func (m *MemLease) entry(ch string) *memEntry {
	if m.state == nil {
		m.state = map[string]*memEntry{}
	}
	e := m.state[ch]
	if e == nil {
		e = &memEntry{}
		m.state[ch] = e
	}
	if e.live && !m.now().Before(e.expires) {
		e.live = false
	}
	return e
}

// Acquire implements Lease.
func (m *MemLease) Acquire(_ context.Context, ch, holder string) (Grant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entry(ch)
	if e.live && e.holder != holder {
		return Grant{}, ErrHeld
	}
	if !e.live {
		e.token++
		e.holder, e.live = holder, true
	}
	e.expires = m.now().Add(m.ttl())
	return Grant{Channel: ch, Holder: holder, Token: e.token, Expires: e.expires}, nil
}

// Renew implements Lease.
func (m *MemLease) Renew(_ context.Context, g Grant) (Grant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entry(g.Channel)
	if !e.live || e.holder != g.Holder || e.token != g.Token {
		return Grant{}, ErrLost
	}
	e.expires = m.now().Add(m.ttl())
	g.Expires = e.expires
	return g, nil
}

// Release implements Lease.
func (m *MemLease) Release(_ context.Context, g Grant) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entry(g.Channel)
	if e.live && e.holder == g.Holder && e.token == g.Token {
		e.live = false
	}
	return nil
}

// Check implements Lease.
func (m *MemLease) Check(_ context.Context, ch string, token uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entry(ch)
	if !e.live || e.token != token {
		return ErrStale
	}
	return nil
}
