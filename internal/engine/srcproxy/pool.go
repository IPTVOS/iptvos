package srcproxy

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"sync"
	"time"
)

// AsideFor is how long a proxy that failed is set aside before it is checked
// again, and how long a proxy is passed over for a source it did not reach.
const AsideFor = 5 * time.Minute

// Bounds of what the pool remembers.
const (
	maxSticky  = 200_000 // who used which proxy
	maxTargets = 2_000   // the sources one proxy is passed over for
)

// fullFor is how long a proxy without a free connection is passed over
// before it is asked for more again.
const fullFor = 2 * time.Second

// downFor is how long a proxy that was seen down counts as down for the
// direct way, while the direct way gets answers. Without that proof a start
// looks at the proxies itself: a break of this server's own network sets them
// all aside at once, and no source is read directly for that once the network
// is back.
const downFor = 30 * time.Second

// Pool is a process's knowledge of its proxies. The zero value is not
// usable; NewPool.
type Pool struct {
	// Budget is how long after a start began a third proxy and the ones
	// after it are still tried: the source start's time limit. Default 5 s.
	Budget time.Duration
	// OnAside is told when a proxy is set aside (not under the lock).
	OnAside func(p Proxy, why string)
	// Check looks whether a proxy that was set aside works again
	// (Dialer.Alive). Default: with a plain dialer.
	Check func(ctx context.Context, p Proxy) (Fault, string)
	// OnFree is told that a connection of a proxy with a limit was given
	// back (not under the lock).
	OnFree func()

	now func() time.Time

	mu     sync.Mutex
	more   func(ctx context.Context, ids []int64) bool // SetMore
	table  map[int64]Proxy
	limits map[int64]int // the connections this process may hold per proxy (absent: no limit)
	states map[int64]*state
	sticky map[string]int64 // group and key → the proxy used last
	turn   map[int64]uint64 // per shared group: whose turn it is among equals
	// directOK: the last direct start got an answer then (zero: it got none)
	directOK time.Time
}

type state struct {
	fp      string // the proxy the rest is about
	open    int
	aside   bool
	since   time.Time // set aside since
	retryAt time.Time // then it is checked again
	why     string
	checked bool          // that check is on its way
	looked  chan struct{} // closed at its end
	downAt  time.Time     // last seen failing
	lastOK  time.Time     // the last answer through it
	// refused: the sources (host:port) it is passed over for, since when
	refused map[string]time.Time
	// fullAt: no more connections were to be had then (more)
	fullAt time.Time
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
	p.setLimits(limits)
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
	p.setLimits(limits)
}

// SetWholeLimits is SetLimits for a process that nobody shares the limits
// out to (SetMore): it may use them whole.
func (p *Pool) SetWholeLimits(limits map[int64]int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.more == nil {
		p.setLimits(limits)
	}
}

func (p *Pool) setLimits(limits map[int64]int) {
	p.limits = make(map[int64]int, len(limits))
	for id, n := range limits {
		p.limits[id] = max(n, 0)
	}
}

// SetMore plugs in who shares out the connection limits: f asks for one more
// connection through one of ids, the first choice first. It raises the limit
// here (Raise) and returns true, or false: none is free. Without it the
// limits are what they are.
func (p *Pool) SetMore(f func(ctx context.Context, ids []int64) bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.more = f
}

// Raise sets this process's share of proxy id's connection limit to n when
// that is more than it has (the answer to more).
func (p *Pool) Raise(id int64, n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if old, ok := p.limits[id]; ok && n > old {
		p.limits[id] = n
	}
}

// Limited tells whether proxy id has a connection limit here.
func (p *Pool) Limited(id int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.limits[id]
	return ok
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

// passedOver: the proxy did not reach target lately (p.mu held).
func (st *state) passedOver(target string, now time.Time) bool {
	at, ok := st.refused[target]
	return ok && now.Sub(at) < AsideFor
}

// Lease is one source's use of a proxy (or of none: Proxy is nil, the
// route's direct way). It counts as a connection of the proxy until
// Release.
type Lease struct {
	p      *Pool
	proxy  *Proxy
	fp     string
	sk     string
	target string
	once   sync.Once
}

// Proxy is the proxy to go through; nil: directly.
func (l *Lease) Proxy() *Proxy { return l.proxy }

// state is what the pool knows about the lease's proxy (nil: it has
// another address or login by now, and what this one does says nothing
// about it; p.mu held).
func (l *Lease) state() *state {
	if st := l.p.states[l.proxy.ID]; st != nil && st.fp == l.fp {
		return st
	}
	return nil
}

// Answered: an answer came through the proxy. It works; the key's next
// start prefers it.
func (l *Lease) Answered() {
	p := l.p
	p.mu.Lock()
	defer p.mu.Unlock()
	if l.proxy == nil {
		p.directOK = p.now()
		return
	}
	st := l.state()
	if st == nil {
		return
	}
	st.lastOK, st.aside, st.why = p.now(), false, ""
	delete(st.refused, l.target)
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
	st := l.state()
	if st == nil {
		p.mu.Unlock()
		return
	}
	now := p.now()
	fresh := !st.aside
	if fresh {
		st.aside, st.since = true, now
	}
	st.retryAt, st.why, st.downAt = now.Add(AsideFor), why, now
	on := p.OnAside
	p.mu.Unlock()
	if fresh && on != nil {
		on(*l.proxy, why)
	}
}

// PassOver: the proxy did not reach this source. It is passed over for the
// source's address and used for everything else.
func (l *Lease) PassOver() {
	if l.proxy == nil || l.target == "" {
		return
	}
	p := l.p
	p.mu.Lock()
	defer p.mu.Unlock()
	st := l.state()
	if st == nil {
		return
	}
	now := p.now()
	if len(st.refused) >= maxTargets {
		for t, at := range st.refused {
			if now.Sub(at) >= AsideFor {
				delete(st.refused, t)
			}
		}
		if len(st.refused) >= maxTargets {
			st.refused = nil
		}
	}
	if st.refused == nil {
		st.refused = map[string]time.Time{}
	}
	st.refused[l.target] = now
}

// Release ends the use.
func (l *Lease) Release() {
	l.once.Do(func() {
		if l.proxy == nil {
			return
		}
		p := l.p
		p.mu.Lock()
		if st := p.states[l.proxy.ID]; st != nil && st.open > 0 { // also of a proxy that was changed meanwhile
			st.open--
		}
		_, limited := p.limits[l.proxy.ID]
		on := p.OnFree
		p.mu.Unlock()
		if limited && on != nil {
			on()
		}
	})
}

// lease counts a use of x (p.mu held).
func (p *Pool) lease(x Proxy, sk, target string) *Lease {
	st := p.stateOf(x)
	st.open++
	if at, ok := st.refused[target]; ok && p.now().Sub(at) >= AsideFor {
		st.refused[target] = p.now().Add(30*time.Second - AsideFor) // this start tries it again, the others half a minute later
	}
	return &Lease{p: p, proxy: &x, fp: st.fp, sk: sk, target: target}
}

// Hold counts a source that reads through proxy id already: a session that a
// worker kept over the agent's restart. The key's next start prefers that
// proxy. An id the table does not have (any more) is counted too.
func (p *Pool) Hold(r Route, id int64, key, rawURL string) *Lease {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := Proxy{ID: id}
	for _, k := range p.resolve(Route{Proxies: []int64{id}, Table: r.Table}) {
		x = k
	}
	sk := stickyKey(r, key)
	if sk != "" {
		p.sticky[sk] = id
	}
	return p.lease(x, sk, Target(rawURL))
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

// look begins a check whether x, which was set aside, works again, unless one
// is on its way. The channel is closed at its end (p.mu held).
func (p *Pool) look(x Proxy, st *state) <-chan struct{} {
	if !st.checked {
		st.checked, st.looked = true, make(chan struct{})
		go p.recheck(x, st.fp, st.looked)
	}
	return st.looked
}

// recheck looks whether a proxy that was set aside works again. Meanwhile
// the sources go elsewhere: none of them waits for it, except before the
// direct way (confirm).
func (p *Pool) recheck(x Proxy, fp string, done chan struct{}) {
	defer close(done)
	check := p.Check
	if check == nil {
		check = (&Dialer{}).Alive
	}
	f, why := check(context.Background(), x)
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.states[x.ID]
	if st == nil || st.fp != fp {
		return
	}
	st.checked = false
	if !st.aside {
		return
	}
	if f == FaultProxy {
		st.retryAt, st.why, st.downAt = p.now().Add(AsideFor), why, p.now()
		return
	}
	st.aside, st.why = false, ""
}

// downSince is since when a proxy must have been seen down to count as down
// for the direct way of a start that began then (p.mu held).
func (p *Pool) downSince(began time.Time) time.Time {
	if at := p.now().Add(-downFor); p.directOK.After(at) && at.Before(began) {
		return at
	}
	return began
}

// confirm looks again at the proxies of r that were not seen down lately,
// all at once: the direct way is taken only when they still are.
func (p *Pool) confirm(ctx context.Context, r Route, began time.Time) {
	var wait []<-chan struct{}
	p.mu.Lock()
	for _, x := range p.resolve(r) {
		if st := p.stateOf(x); st.aside && st.downAt.Before(p.downSince(began)) {
			wait = append(wait, p.look(x, st))
		}
	}
	p.mu.Unlock()
	for _, done := range wait {
		select {
		case <-done:
		case <-ctx.Done():
			return
		}
	}
}

// pick leases the proxy the next try of a start goes through. tried: the
// proxies this start tried already. forced tells that no proxy was left that
// should work and one of the others was taken. ask, when not empty: these
// proxies come first and this process has no connection of theirs left;
// whoever shares them out is asked before another one is taken.
func (p *Pool) pick(r Route, key, target string, began time.Time, tried map[int64]bool) (l *Lease, forced bool, ask []int64, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	sk := stickyKey(r, key)
	known := p.resolve(r)
	type candidate struct {
		x    Proxy
		open int
		room bool
	}
	var usable []candidate
	var over, aside *Proxy // the ones passed over and set aside the longest
	var overAt, asideAt time.Time
	full, down, stale := false, 0, false
	for _, x := range known {
		st := p.stateOf(x)
		if st.aside && !now.Before(st.retryAt) {
			p.look(x, st)
		}
		if st.aside && st.why != WhyPrivate { // one in a private network may well work, only not from here
			down++
			stale = stale || st.downAt.Before(p.downSince(began))
		}
		if tried[x.ID] {
			continue
		}
		limit, limited := p.limits[x.ID]
		room := !limited || st.open < limit
		switch {
		case st.aside:
			if room && (aside == nil || st.since.Before(asideAt)) {
				aside, asideAt = &x, st.since
			}
		case st.passedOver(target, now):
			if at := st.refused[target]; room && (over == nil || at.Before(overAt)) {
				over, overAt = &x, at
			}
		case room || (p.more != nil && now.Sub(st.fullAt) >= fullFor):
			usable = append(usable, candidate{x, st.open, room})
		default:
			full = true
		}
	}
	if r.Shared && len(usable) > 1 {
		// the fewest sources first; equals take turns
		n := p.turn[r.Group]
		p.turn[r.Group] = n + 1
		k := int(n % uint64(len(usable)))
		usable = append(usable[k:len(usable):len(usable)], usable[:k]...)
		sort.SliceStable(usable, func(i, j int) bool { return usable[i].open < usable[j].open })
	}
	if id, ok := p.sticky[sk]; ok && sk != "" {
		sort.SliceStable(usable, func(i, j int) bool { return usable[i].x.ID == id && usable[j].x.ID != id })
	}
	for _, c := range usable {
		if c.room {
			if len(ask) > 0 {
				return nil, false, ask, nil
			}
			return p.lease(c.x, sk, target), false, nil, nil
		}
		ask = append(ask, c.x.ID)
	}
	switch {
	case len(ask) > 0:
		return nil, false, ask, nil
	case over != nil: // it works for others: better than nothing, and than going past the proxies
		return p.lease(*over, sk, target), true, nil, nil
	case full:
		return nil, false, nil, ErrFull // a limit is never passed, and full is not broken: not directly either
	case len(known) < len(r.Proxies):
		return nil, false, nil, ErrNoProxy // the table has not come yet, or the proxy cannot be used: that is not "down"
	case r.Direct && down == len(known) && stale:
		return nil, false, nil, errStale
	case r.Direct && down == len(known):
		for _, x := range known { // the next start, while somebody is zapping, does not wait for it
			if st := p.stateOf(x); now.Sub(st.downAt) >= downFor/3 {
				p.look(x, st)
			}
		}
		return &Lease{p: p}, false, nil, nil
	case aside != nil && len(tried) == 0:
		return p.lease(*aside, sk, target), true, nil, nil
	case len(tried) == 0 && len(known) == 0:
		return nil, false, nil, ErrNoProxy
	case len(tried) == 0:
		return nil, false, nil, ErrFull // set aside, and without a connection left
	}
	return nil, false, nil, errNoMore
}

// noMore notes that none of ids had a connection to give.
func (p *Pool) noMore(ids []int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, id := range ids {
		if st := p.states[id]; st != nil {
			st.fullAt = p.now()
		}
	}
}

// errStale: every proxy is set aside, and not all were seen down lately.
var errStale = errors.New("the proxies must be looked at again")

// errNoMore ends a start: the proxies left are set aside.
var errNoMore = &Error{Fault: FaultProxy, Why: WhyUnreachable}

// Walk is one start of a source: the proxies it tries, one after another.
type Walk struct {
	p       *Pool
	r       Route
	key     string
	target  string
	began   time.Time
	tried   map[int64]bool
	unclear []*Lease // tried without an answer, and nobody knows whose fault it was
	forced  bool
	last    error
}

// Start begins a start of key (what remembers its proxy: a channel, a
// title, a provider) through r. rawURL is the source's address.
func (p *Pool) Start(r Route, key, rawURL string) *Walk {
	return &Walk{p: p, r: r, key: key, target: Target(rawURL), began: p.now(), tried: map[int64]bool{}}
}

// Next leases the proxy to try now. An error ends the start: the last
// try's own error when there was one, else why no proxy can be used. A
// second proxy is always tried; the ones after it while the budget lasts.
func (w *Walk) Next(ctx context.Context) (*Lease, error) {
	if n := len(w.tried); n > 0 && (w.forced || len(w.unclear) >= 2 || (n >= 2 && w.p.now().Sub(w.began) >= w.p.budget())) {
		return nil, w.last
	}
	for n := 1; ; n++ {
		l, forced, ask, err := w.p.pick(w.r, w.key, w.target, w.began, w.tried)
		if err == errStale {
			w.p.confirm(ctx, w.r, w.began)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue // they are down, or one of them works
		}
		if len(ask) > 0 {
			w.p.mu.Lock()
			more := w.p.more
			w.p.mu.Unlock()
			if !more(ctx, ask) || n >= 3 { // three times another start was quicker to take it
				w.p.noMore(ask)
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue // one of them has room now, or all are passed over for a moment
		}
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
}

// Answered: the try through l got an answer. The start is over; a proxy
// that got none just before is passed over for this source, as another one
// reached it.
func (w *Walk) Answered(l *Lease) {
	l.Answered()
	for _, u := range w.unclear {
		u.PassOver()
	}
	w.unclear = nil
}

// Failed: the try through l ended without an answer. It returns whether
// another proxy may be tried (then l is released here).
func (w *Walk) Failed(l *Lease, f Fault, why string, err error) bool {
	w.last = err
	if l.proxy == nil {
		w.p.mu.Lock()
		w.p.directOK = time.Time{}
		w.p.mu.Unlock()
	}
	if l.proxy == nil || f == FaultNone {
		return false
	}
	if f == FaultUnclear {
		w.unclear = append(w.unclear, l)
	} else {
		l.Broke(f, why)
	}
	l.Release()
	return true
}

// Broke takes a fault of the proxy, its own or with this source.
func (l *Lease) Broke(f Fault, why string) {
	switch f {
	case FaultProxy:
		l.Failed(why)
	case FaultTarget:
		l.PassOver()
	}
}

// Each runs a start whose tries are made elsewhere (a worker process,
// FFmpeg): try reads the source rawURL through via (nil: directly) until its
// session ends, calls answered once an answer came through, and returns how
// it ended.
func (p *Pool) Each(ctx context.Context, r Route, key, rawURL string, try func(via *Proxy, answered func()) (Fault, string, error)) error {
	w := p.Start(r, key, rawURL)
	for {
		l, err := w.Next(ctx)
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
			l.Broke(f, why) // it broke later: the next start goes elsewhere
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
	// Refused is how many source addresses it is passed over for.
	Refused int `json:"refused,omitempty"`
	// Conns is the part of its connection limit this process may use without
	// asking (0: no limit, or none).
	Conns int `json:"conns,omitempty"`
}

// Plain: there is nothing to say about the proxy but the part of its limit.
func (s State) Plain() bool {
	return s.Open == 0 && !s.Aside && s.LastOK.IsZero() && s.Refused == 0
}

// States lists the proxies in use, set aside or with a part of their limit
// here, by id.
func (p *Pool) States() []State {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	out := make([]State, 0, len(p.states))
	for id, n := range p.limits {
		if n > 0 && p.states[id] == nil {
			out = append(out, State{ID: id, Conns: n})
		}
	}
	for id, st := range p.states {
		s := State{ID: id, Open: st.open, Aside: st.aside, LastOK: st.lastOK, Conns: p.limits[id]}
		for _, at := range st.refused {
			if now.Sub(at) < AsideFor {
				s.Refused++
			}
		}
		if s.Plain() && s.Conns == 0 {
			continue
		}
		if st.aside {
			s.Since, s.Why = st.since, st.why
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Kept is a proxy set aside, as one process hands it to the next. FP names
// the proxy it is about (its address and login, hashed).
type Kept struct {
	ID      int64     `json:"id"`
	FP      string    `json:"fp"`
	Since   time.Time `json:"since"`
	RetryAt time.Time `json:"retry_at"`
	Why     string    `json:"why"`
}

// Keep lists the proxies set aside, for the next process (Restore).
func (p *Pool) Keep() []Kept {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []Kept
	for id, st := range p.states {
		if st.aside {
			out = append(out, Kept{id, st.fp, st.since, st.retryAt, st.why})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Restore takes what the last process knew, after its table (SetTable).
func (p *Pool) Restore(list []Kept) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, k := range list {
		x, ok := p.table[k.ID]
		if !ok || x.fingerprint() != k.FP {
			continue
		}
		st := p.stateOf(x)
		st.aside, st.since, st.retryAt, st.why = true, k.Since, k.RetryAt, k.Why
	}
}

// Clear forgets that proxy id was set aside or passed over (the operator
// changed or checked it).
func (p *Pool) Clear(id int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if st := p.states[id]; st != nil {
		st.aside, st.why, st.refused = false, "", nil
	}
}
