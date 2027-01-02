package srcproxy

import (
	"context"
	"sort"
	"strconv"
	"sync"
	"time"
)

// AsideFor is how long a proxy that failed is set aside before it is tried
// again, with one connection.
const AsideFor = 5 * time.Minute

// maxSticky bounds what the pool remembers of who used which proxy.
const maxSticky = 200_000

// Pool is a process's knowledge of its proxies. The zero value is not
// usable; NewPool.
type Pool struct {
	// Budget is how long after a start began another proxy is still
	// tried: the source start's time limit. Default 5 s.
	Budget time.Duration
	// OnAside is told when a proxy is set aside (not under the lock).
	OnAside func(p Proxy, why string)

	now func() time.Time

	mu     sync.Mutex
	table  map[int64]Proxy
	limits map[int64]int // the connections this process may hold per proxy (absent: no limit)
	states map[int64]*state
	sticky map[string]int64 // group and key → the proxy used last
	turn   map[int64]uint64 // per shared group: whose turn it is among equals
}

type state struct {
	fp      string // the proxy the rest is about
	open    int
	aside   bool
	since   time.Time // set aside since
	retryAt time.Time
	why     string
	trying  bool      // the one connection that tries it again is on its way
	lastOK  time.Time // the last answer through it
}

// NewPool returns an empty pool.
func NewPool() *Pool {
	return &Pool{now: time.Now, table: map[int64]Proxy{}, limits: map[int64]int{}, states: map[int64]*state{},
		sticky: map[string]int64{}, turn: map[int64]uint64{}}
}

func (p *Pool) budget() time.Duration {
	if p.Budget > 0 {
		return p.Budget
	}
	return 5 * time.Second
}

// SetTable replaces the proxies this process knows and its share of their
// connection limits (a proxy not in limits has none here). What is known
// about a proxy is kept unless it became another one.
func (p *Pool) SetTable(list []Proxy, limits map[int64]int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.table = make(map[int64]Proxy, len(list))
	for _, x := range list {
		p.table[x.ID] = x
	}
	p.limits = make(map[int64]int, len(limits))
	for id, n := range limits {
		p.limits[id] = max(n, 0)
	}
	for id, st := range p.states { // forget what is gone and idle
		if _, ok := p.table[id]; !ok && st.open == 0 && !st.aside {
			delete(p.states, id)
		}
	}
}

// SetLimits replaces this process's share of the connection limits alone.
func (p *Pool) SetLimits(limits map[int64]int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.limits = make(map[int64]int, len(limits))
	for id, n := range limits {
		p.limits[id] = max(n, 0)
	}
}

// Table is the proxies last set (the agent's handover).
func (p *Pool) Table() ([]Proxy, map[int64]int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	list := make([]Proxy, 0, len(p.table))
	for _, x := range p.table {
		list = append(list, x)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	limits := make(map[int64]int, len(p.limits))
	for id, n := range p.limits {
		limits[id] = n
	}
	return list, limits
}

// stateOf is x's state, fresh when x is another proxy than the one known
// by its id (p.mu held).
func (p *Pool) stateOf(x Proxy) *state {
	fp := x.fingerprint()
	st := p.states[x.ID]
	if st == nil {
		st = &state{fp: fp}
		p.states[x.ID] = st
	} else if st.fp != fp {
		*st = state{fp: fp, open: st.open}
	}
	return st
}

// resolve is the route's proxies this process knows, in order (p.mu held).
func (p *Pool) resolve(r Route) []Proxy {
	out := make([]Proxy, 0, len(r.Proxies))
	for _, id := range r.Proxies {
		found := false
		for _, x := range r.Table {
			if x.ID == id {
				out, found = append(out, x), true
				break
			}
		}
		if x, ok := p.table[id]; ok && !found {
			out = append(out, x)
		}
	}
	return out
}

// Lease is one source's use of a proxy (or of none: Proxy is nil, the
// route's direct way). It counts as a connection of the proxy until
// Release.
type Lease struct {
	p     *Pool
	proxy *Proxy
	sk    string
	probe bool // the one connection that tries a proxy set aside again
	once  sync.Once
	done  bool // a verdict was given (p.mu)
}

// Proxy is the proxy to go through; nil: directly.
func (l *Lease) Proxy() *Proxy { return l.proxy }

// Answered: an answer came through the proxy. It works; the key's next
// start prefers it.
func (l *Lease) Answered() {
	if l.proxy == nil {
		return
	}
	p := l.p
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.stateOf(*l.proxy)
	st.lastOK = p.now()
	if l.done {
		return
	}
	l.done = true
	if l.probe {
		st.trying = false
	}
	st.aside, st.why = false, ""
	if l.sk != "" {
		if len(p.sticky) >= maxSticky {
			p.sticky = map[string]int64{}
		}
		p.sticky[l.sk] = l.proxy.ID
	}
}

// Failed: the proxy failed, and it is its fault. It is set aside.
func (l *Lease) Failed(why string) {
	if l.proxy == nil {
		return
	}
	p := l.p
	p.mu.Lock()
	st := p.stateOf(*l.proxy)
	now := p.now()
	fresh := !st.aside
	if fresh {
		st.aside, st.since = true, now
	}
	st.retryAt, st.why = now.Add(AsideFor), why
	if l.probe && !l.done {
		st.trying = false
	}
	l.done = true
	on := p.OnAside
	p.mu.Unlock()
	if fresh && on != nil {
		on(*l.proxy, why)
	}
}

// Release ends the use.
func (l *Lease) Release() {
	l.once.Do(func() {
		if l.proxy == nil {
			return
		}
		p := l.p
		p.mu.Lock()
		defer p.mu.Unlock()
		st := p.stateOf(*l.proxy)
		if st.open > 0 {
			st.open--
		}
		if l.probe && !l.done { // it ended without a verdict: the next one tries
			st.trying = false
		}
	})
}

func stickyKey(r Route, key string) string {
	if key == "" {
		return ""
	}
	g := r.Group
	if g == 0 && len(r.Proxies) == 1 {
		return "" // one proxy: nothing to remember
	}
	return strconv.FormatInt(g, 10) + "\x00" + key
}

// pick leases the proxy the next try of a start goes through. tried: the
// proxies this start tried already. forced tells that every proxy is set
// aside and the one set aside the longest was taken.
func (p *Pool) pick(r Route, key string, tried map[int64]bool) (l *Lease, forced bool, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	sk := stickyKey(r, key)
	var free []Proxy
	var longest *Proxy
	var longestSince time.Time
	full, left := false, 0
	for _, x := range p.resolve(r) {
		if tried[x.ID] {
			continue
		}
		left++
		st := p.stateOf(x)
		if limit, ok := p.limits[x.ID]; ok && st.open >= limit {
			full = full || !st.aside
			continue
		}
		if st.aside && (now.Before(st.retryAt) || st.trying) {
			if longest == nil || st.since.Before(longestSince) {
				x := x
				longest, longestSince = &x, st.since
			}
			continue
		}
		free = append(free, x)
	}
	lease := func(x Proxy) *Lease {
		st := p.stateOf(x)
		st.open++
		l := &Lease{p: p, proxy: &x, sk: sk, probe: st.aside && !st.trying}
		if l.probe {
			st.trying = true
		}
		return l
	}
	if len(free) > 0 {
		choice := free[0]
		if id, ok := p.sticky[sk]; ok && sk != "" {
			for _, x := range free {
				if x.ID == id {
					return lease(x), false, nil
				}
			}
		}
		if r.Shared {
			// the fewest sources; among equals they take turns
			n := p.turn[r.Group]
			p.turn[r.Group] = n + 1
			best := -1
			for i := range free {
				x := free[(int(n%uint64(len(free)))+i)%len(free)]
				if o := p.stateOf(x).open; best < 0 || o < best {
					best, choice = o, x
				}
			}
		}
		return lease(choice), false, nil
	}
	switch {
	case full:
		return nil, false, ErrFull // a limit is never passed, and full is not broken: not directly either
	case r.Direct:
		return &Lease{p: p}, false, nil
	case longest != nil && len(tried) == 0:
		return lease(*longest), true, nil
	case left == 0 && len(tried) == 0:
		return nil, false, ErrNoProxy
	}
	return nil, false, errNoMore
}

// errNoMore ends a start: the proxies left are set aside.
var errNoMore = &Error{Fault: FaultProxy, Why: WhyUnreachable}

// Walk is one start of a source: the proxies it tries, one after another.
type Walk struct {
	p       *Pool
	r       Route
	key     string
	began   time.Time
	tried   map[int64]bool
	unclear []*Lease // tried without an answer, and nobody knows whose fault it was
	forced  bool
	last    error
}

// Start begins a start of key (what remembers its proxy: a channel, a
// title, a provider) through r.
func (p *Pool) Start(r Route, key string) *Walk {
	return &Walk{p: p, r: r, key: key, began: p.now(), tried: map[int64]bool{}}
}

// Next leases the proxy to try now. An error ends the start: the last
// try's own error when there was one, else why no proxy can be used.
func (w *Walk) Next() (*Lease, error) {
	if len(w.tried) > 0 && (w.forced || len(w.unclear) >= 2 || w.p.now().Sub(w.began) >= w.p.budget()) {
		return nil, w.last
	}
	l, forced, err := w.p.pick(w.r, w.key, w.tried)
	if err != nil {
		if w.last != nil {
			return nil, w.last
		}
		return nil, err
	}
	w.forced = forced
	if l.proxy != nil {
		w.tried[l.proxy.ID] = true
	}
	return l, nil
}

// Answered: the try through l got an answer. The start is over; a proxy
// that got none just before is set aside, as another one reached the source.
func (w *Walk) Answered(l *Lease) {
	l.Answered()
	for _, u := range w.unclear {
		u.Failed(WhyNoAnswer)
	}
	w.unclear = nil
}

// Failed: the try through l ended without an answer. It returns whether
// another proxy may be tried (then l is released here).
func (w *Walk) Failed(l *Lease, f Fault, why string, err error) bool {
	w.last = err
	switch {
	case l.proxy == nil || f == FaultNone:
		return false
	case f == FaultProxy:
		l.Failed(why)
	default:
		w.unclear = append(w.unclear, l)
	}
	l.Release()
	return true
}

// Each runs a start whose tries are made elsewhere (a worker process): try
// reads the source through via (nil: directly) until its session ends,
// calls answered once an answer came through, and returns how it ended.
func (p *Pool) Each(ctx context.Context, r Route, key string, try func(via *Proxy, answered func()) (Fault, string, error)) error {
	w := p.Start(r, key)
	for {
		l, err := w.Next()
		if err != nil {
			return err
		}
		var mu sync.Mutex // answered comes from another goroutine, perhaps late
		got, over := false, false
		f, why, err := try(l.Proxy(), func() {
			mu.Lock()
			defer mu.Unlock()
			if !got && !over {
				got = true
				w.Answered(l)
			}
		})
		mu.Lock()
		over = true
		mu.Unlock()
		if got || ctx.Err() != nil {
			if f == FaultProxy {
				l.Failed(why) // it broke later: the next start goes elsewhere
			}
			l.Release()
			return err
		}
		if !w.Failed(l, f, why, err) {
			l.Release()
			return err
		}
	}
}

// Only is r with its proxies of kind alone, and never the direct way: for a
// reader that can use no other kind (FFmpeg: HTTP).
func (p *Pool) Only(r Route, kind string) Route {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := Route{Group: r.Group, Shared: r.Shared, Table: r.Table}
	for _, x := range p.resolve(r) {
		if x.Kind == kind {
			out.Proxies = append(out.Proxies, x.ID)
		}
	}
	return out
}

// State is what the pool knows about a proxy.
type State struct {
	ID     int64     `json:"id"`
	Open   int       `json:"open,omitempty"`   // sources reading through it now
	Aside  bool      `json:"aside,omitempty"`  // set aside
	Since  time.Time `json:"since,omitzero"`   // since when
	Why    string    `json:"why,omitempty"`    // Why… of its last failure
	LastOK time.Time `json:"last_ok,omitzero"` // the last answer through it
}

// States lists the proxies in use or set aside, by id.
func (p *Pool) States() []State {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]State, 0, len(p.states))
	for id, st := range p.states {
		if st.open == 0 && !st.aside && st.lastOK.IsZero() {
			continue
		}
		s := State{ID: id, Open: st.open, Aside: st.aside, LastOK: st.lastOK}
		if st.aside {
			s.Since, s.Why = st.since, st.why
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Clear forgets that proxy id was set aside (the operator changed or
// checked it).
func (p *Pool) Clear(id int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if st := p.states[id]; st != nil {
		st.aside, st.why, st.trying = false, "", false
	}
}
