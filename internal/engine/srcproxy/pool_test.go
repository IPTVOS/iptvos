package srcproxy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// srcURL is the source of the starts here.
const srcURL = "http://a.example/1.ts"

func testPool(n int) (*Pool, *time.Time) {
	p := NewPool()
	now := time.Unix(1_800_000_000, 0)
	p.now = func() time.Time { return now }
	p.Check = func(context.Context, Proxy) (Fault, string) { return FaultProxy, WhyUnreachable }
	var table []Proxy
	for i := 1; i <= n; i++ {
		table = append(table, Proxy{ID: int64(i), Kind: KindHTTP, Addr: fmt.Sprintf("192.0.2.%d:3128", i)})
	}
	p.SetTable(table, nil)
	return p, &now
}

func ids(n int) []int64 {
	out := make([]int64, n)
	for i := range out {
		out[i] = int64(i + 1)
	}
	return out
}

// start takes the first proxy of a start and returns its id (0: directly).
func start(t *testing.T, p *Pool, r Route, key string) *Lease {
	t.Helper()
	l, err := p.Start(r, key, srcURL).Next(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func id(l *Lease) int64 {
	if l.Proxy() == nil {
		return 0
	}
	return l.Proxy().ID
}

// A failed proxy is set aside for five minutes, then checked beside the
// starts: none of them waits for it or goes through it before it works again.
func TestAsideAndCheckedAgain(t *testing.T) {
	p, now := testPool(2)
	checks := make(chan Fault) // the check's end
	var asked atomic.Int32
	p.Check = func(_ context.Context, x Proxy) (Fault, string) {
		if x.ID != 1 {
			t.Errorf("proxy %d was checked", x.ID)
		}
		asked.Add(1)
		return <-checks, WhyLogin
	}
	settle := func() { // the check's goroutine is through
		t.Helper()
		for i := 0; i < 500; i++ {
			p.mu.Lock()
			busy := p.states[1].checked
			p.mu.Unlock()
			if !busy {
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
		t.Fatal("the check did not end")
	}
	r := Route{Group: 1, Proxies: ids(2)}
	l := start(t, p, r, "a")
	l.Failed(WhyLogin)
	l.Release()
	*now = now.Add(AsideFor - time.Second)
	if id(start(t, p, r, "b")) != 2 || asked.Load() != 0 {
		t.Fatal("tried or checked before its time")
	}
	*now = now.Add(2 * time.Second)
	for i := 0; i < 3; i++ {
		if id(start(t, p, r, fmt.Sprint("c", i))) != 2 {
			t.Fatal("a start went through a proxy that was not checked yet")
		}
	}
	checks <- FaultProxy // still broken: five more minutes, and set aside since the first time
	settle()
	if st := p.States()[0]; asked.Load() != 1 || !st.Aside || !st.Since.Equal(now.Add(-AsideFor-time.Second)) {
		t.Fatalf("%d checks, state after the second failure: %+v", asked.Load(), st)
	}
	if id(start(t, p, r, "f")) != 2 {
		t.Fatal("used right after it failed again")
	}
	*now = now.Add(AsideFor)
	start(t, p, r, "g")
	checks <- FaultNone
	settle()
	if id(start(t, p, r, "h")) != 1 || p.States()[0].Aside {
		t.Fatal("a proxy that works again is not back")
	}
}

// With every proxy set aside the one set aside the longest is used, and
// only that one; with the group's direct way, none.
func TestAllSetAside(t *testing.T) {
	p, now := testPool(3)
	r := Route{Group: 1, Proxies: ids(3)}
	for _, n := range []int64{2, 3, 1} {
		w := p.Start(Route{Proxies: []int64{n}}, "", srcURL)
		l, _ := w.Next(context.Background())
		l.Failed(WhyUnreachable)
		l.Release()
		*now = now.Add(time.Second)
	}
	w := p.Start(r, "a", srcURL)
	l, err := w.Next(context.Background())
	if err != nil || id(l) != 2 {
		t.Fatalf("not the one set aside the longest: %v %v", l, err)
	}
	if w.Failed(l, FaultProxy, WhyUnreachable, errors.New("still down")); true {
		if _, err := w.Next(context.Background()); err == nil || err.Error() != "still down" {
			t.Fatalf("another proxy that is set aside was tried: %v", err)
		}
	}
	r.Direct = true
	if l := start(t, p, r, "a"); l.Proxy() != nil {
		t.Fatal("the direct way is not taken when all are set aside")
	}
}

// The same channel prefers the proxy it used before; an evenly shared group
// gives a new channel the proxy with the fewest sources.
func TestStickyAndShared(t *testing.T) {
	p, _ := testPool(3)
	r := Route{Group: 4, Proxies: ids(3), Shared: true}
	used := map[string]int64{}
	count := map[int64]int{}
	var open []*Lease
	for i := 0; i < 30; i++ {
		k := fmt.Sprint("c", i)
		l := start(t, p, r, k)
		l.Answered()
		used[k] = id(l)
		count[id(l)]++
		open = append(open, l)
	}
	if count[1] != 10 || count[2] != 10 || count[3] != 10 {
		t.Fatalf("not evenly shared: %v", count)
	}
	for _, l := range open {
		l.Release()
	}
	for k, want := range used {
		l := start(t, p, r, k)
		if id(l) != want {
			t.Fatalf("%s used %d before and gets %d", k, want, id(l))
		}
		l.Release()
	}
	// the proxy it used is set aside: it goes to another one and stays there
	bad := start(t, p, r, "c0")
	first := id(bad)
	bad.Failed(WhyLogin)
	bad.Release()
	l := start(t, p, r, "c0")
	if id(l) == first {
		t.Fatal("a proxy set aside was preferred")
	}
	l.Answered()
	l.Release()
	p.Clear(first)
	if l2 := start(t, p, r, "c0"); id(l2) != id(l) {
		t.Fatal("the channel does not stay with the proxy it used last")
	}
	// in order: the first that works, whatever it carries
	o := Route{Group: 5, Proxies: ids(3)}
	for i := 0; i < 5; i++ {
		if id(start(t, p, o, fmt.Sprint("o", i))) != 1 {
			t.Fatal("an ordered group did not take its first proxy")
		}
	}
}

// A proxy's connection limit is never passed: full is not broken, so the
// next one takes the source, and with all full the start is refused, also
// when the group may go directly.
func TestConnectionLimit(t *testing.T) {
	p, _ := testPool(2)
	p.SetTable([]Proxy{{ID: 1, Kind: KindHTTP, Addr: "192.0.2.1:1"}, {ID: 2, Kind: KindHTTP, Addr: "192.0.2.2:1"}}, map[int64]int{1: 2, 2: 1})
	r := Route{Group: 1, Proxies: ids(2), Direct: true}
	var got []int64
	var leases []*Lease
	for i := 0; i < 3; i++ {
		l := start(t, p, r, fmt.Sprint(i))
		got = append(got, id(l))
		leases = append(leases, l)
	}
	if fmt.Sprint(got) != "[1 1 2]" {
		t.Fatalf("leases %v", got)
	}
	if _, err := p.Start(r, "x", srcURL).Next(context.Background()); !errors.Is(err, ErrFull) {
		t.Fatalf("over the limit: %v", err)
	}
	leases[0].Release()
	leases[0].Release() // twice counts once
	if id(start(t, p, r, "y")) != 1 {
		t.Fatal("a connection given back is not used")
	}
	if st := p.States(); st[0].Open != 2 || st[1].Open != 1 {
		t.Fatalf("counts %+v", st)
	}
}

// A proxy whose address or login changed is another one: it is not set
// aside for what the old one did. Ids that meet again after a restore too.
func TestChangedProxyStartsFresh(t *testing.T) {
	p, _ := testPool(1)
	r := Route{Proxies: ids(1)}
	l := start(t, p, r, "")
	l.Failed(WhyLogin)
	l.Release()
	p.SetTable([]Proxy{{ID: 1, Kind: KindHTTP, Addr: "192.0.2.1:3128", User: "u", Pass: "new"}}, nil)
	l = start(t, p, r, "")
	if st := p.States(); len(st) != 1 || st[0].Aside || st[0].Open != 1 {
		t.Fatalf("a new password did not clear the state: %+v", st)
	}
	l.Release()
}

// Each (a worker reads, the agent decides): an unclear failure tries the
// next proxy once, and the first is passed over for this source only when the
// next one got an answer.
func TestEachUnclear(t *testing.T) {
	p, _ := testPool(3)
	r := Route{Group: 1, Proxies: ids(3)}
	var tried []int64
	err := p.Each(context.Background(), r, "c", srcURL, func(via *Proxy, answered func()) (Fault, string, error) {
		tried = append(tried, via.ID)
		return FaultUnclear, WhySilent, errors.New("nothing came")
	})
	if err == nil || fmt.Sprint(tried) != "[1 2]" || len(p.States()) != 0 {
		t.Fatalf("a source that is down: tried %v, %v, %+v", tried, err, p.States())
	}
	tried = nil
	var wg sync.WaitGroup
	err = p.Each(context.Background(), r, "c", srcURL, func(via *Proxy, answered func()) (Fault, string, error) {
		tried = append(tried, via.ID)
		if via.ID == 1 {
			return FaultUnclear, WhySilent, errors.New("nothing came")
		}
		wg.Add(1)
		go func() { defer wg.Done(); answered() }() // as the worker's message comes: from another goroutine
		wg.Wait()
		return FaultNone, "", nil
	})
	if err != nil || fmt.Sprint(tried) != "[1 2]" {
		t.Fatalf("tried %v, %v", tried, err)
	}
	st := p.States()
	if len(st) != 2 || st[0].Aside || st[0].Refused != 1 || st[1].Aside || st[1].Open != 0 {
		t.Fatalf("states %+v", st)
	}
	// that is about this source alone
	if id(start(t, p, r, "another channel of it")) != 2 {
		t.Fatal("the next start of the source tried the proxy that did not reach it")
	}
	if l, err := p.Start(r, "", "http://b.example/1.ts").Next(context.Background()); err != nil || id(l) != 1 {
		t.Fatalf("another source does not go through the first proxy: %v", err)
	}
}

// A proxy's login is in none of its texts.
func TestLoginStaysOutOfTexts(t *testing.T) {
	x := Proxy{ID: 1, Kind: KindSOCKS5, Addr: "192.0.2.1:1080", User: "operator", Pass: "s3cret"}
	for _, s := range []string{fmt.Sprint(x), fmt.Sprintf("%+v", x), fmt.Sprintf("%v", &x), x.LogValue().String(),
		(&Error{Fault: FaultProxy, Why: WhyLogin, Status: 407}).Error()} {
		if strings.Contains(s, "s3cret") || strings.Contains(s, "operator") {
			t.Fatalf("the login shows in %q", s)
		}
	}
}

// One channel whose address the proxies refuse harms no other: they go on
// through the proxies, and nothing is read directly, its own source neither.
func TestRefusedSourceIsItsOwnMatter(t *testing.T) {
	p, now := testPool(3)
	r := Route{Group: 1, Proxies: ids(3), Direct: true}
	bad := "https://bad.example:9/x.ts"
	w := p.Start(r, "bad channel", bad)
	for want := int64(1); want <= 3; want++ { // a refusal is quick and certain: every proxy is asked
		l, err := w.Next(context.Background())
		if err != nil || id(l) != want {
			t.Fatalf("try %d: %v", want, err)
		}
		w.Failed(l, FaultTarget, WhyRefused, errors.New("refused"))
	}
	if _, err := w.Next(context.Background()); err == nil || err.Error() != "refused" {
		t.Fatalf("after the last proxy: %v", err)
	}
	for i := 0; i < 3; i++ { // its next starts try one proxy, never the direct way
		w := p.Start(r, "bad channel", bad)
		l, err := w.Next(context.Background())
		if err != nil || l.Proxy() == nil {
			t.Fatalf("the refused source is read directly: %v", err)
		}
		w.Failed(l, FaultTarget, WhyRefused, errors.New("refused"))
		if _, err := w.Next(context.Background()); err == nil {
			t.Fatal("more than one proxy was tried again")
		}
	}
	if id(start(t, p, r, "good channel")) != 1 {
		t.Fatal("another channel does not go through the first proxy")
	}
	for _, st := range p.States() {
		if st.Aside || st.Refused != 1 {
			t.Fatalf("states %+v", p.States())
		}
	}
	// five minutes later one start tries it again, the others do not wait for that
	*now = now.Add(AsideFor)
	first, _ := p.Start(r, "", bad).Next(context.Background())
	second, _ := p.Start(r, "", bad).Next(context.Background())
	if id(first) != 1 || id(second) != 2 {
		t.Fatalf("after five minutes: %d, %d", id(first), id(second))
	}
}

// The direct way is for a group whose proxies are all really down: not for
// one this process does not know yet, one it may not enter from here, or one
// that only failed to reach this source.
func TestDirectOnlyWhenAllAreDown(t *testing.T) {
	r := Route{Group: 1, Proxies: ids(2), Direct: true}
	if l, err := NewPool().Start(r, "a", srcURL).Next(context.Background()); !errors.Is(err, ErrNoProxy) {
		t.Fatalf("without a table: %v %v", l, err)
	}
	p, _ := testPool(1) // the second is unknown
	l := start(t, p, r, "a")
	l.Failed(WhyUnreachable)
	l.Release()
	if l, err := p.Start(r, "a", srcURL).Next(context.Background()); !errors.Is(err, ErrNoProxy) {
		t.Fatalf("one down, one unknown: %v %v", l, err)
	}
	for _, c := range []struct {
		why    string
		direct bool
	}{{WhyPrivate, false}, {WhySilent, true}} {
		p, _ = testPool(2)
		for i, why := range []string{WhyUnreachable, c.why} {
			l, _ := p.Start(Route{Proxies: []int64{int64(i + 1)}}, "", srcURL).Next(context.Background())
			l.Failed(why)
			l.Release()
		}
		l, err := p.Start(r, "a", srcURL).Next(context.Background())
		if err != nil || (l.Proxy() == nil) != c.direct {
			t.Fatalf("second proxy %s: %v, %v", c.why, l, err)
		}
	}
	// tried without an answer is not down either
	p, _ = testPool(2)
	l, _ = p.Start(Route{Proxies: []int64{2}}, "", srcURL).Next(context.Background())
	l.Failed(WhyUnreachable)
	l.Release()
	w := p.Start(r, "a", srcURL)
	l, _ = w.Next(context.Background())
	w.Failed(l, FaultUnclear, WhySilent, errors.New("nothing came"))
	if l, err := w.Next(context.Background()); err == nil {
		t.Fatalf("an unclear try led to %v", l.Proxy())
	}
}

// A break of this server's own network sets every proxy aside at once. Once it
// is back the next start finds them working and does not go directly. While
// the direct way does get answers the starts do not wait for such a look.
func TestDirectWayAfterABreakOfTheNetwork(t *testing.T) {
	p, now := testPool(2)
	r := Route{Group: 1, Proxies: ids(2), Direct: true}
	var looks atomic.Int32
	alive := atomic.Bool{}
	p.Check = func(context.Context, Proxy) (Fault, string) {
		looks.Add(1)
		if alive.Load() {
			return FaultNone, ""
		}
		return FaultProxy, WhyUnreachable
	}
	down := func() *Walk { // a start that meets two broken proxies and goes directly
		w := p.Start(r, "a", srcURL)
		for range 2 {
			l, err := w.Next(context.Background())
			if err != nil || l.Proxy() == nil {
				t.Fatalf("no proxy to try: %v", err)
			}
			w.Failed(l, FaultProxy, WhyUnreachable, errors.New("gone"))
		}
		return w
	}
	w := down()
	l, err := w.Next(context.Background())
	if err != nil || l.Proxy() != nil || looks.Load() != 0 {
		t.Fatalf("both seen down in this start: %v, %v, %d looks", l, err, looks.Load())
	}
	w.Failed(l, FaultNone, "", errors.New("network is unreachable")) // the direct way gets nothing either
	alive.Store(true)
	*now = now.Add(time.Second)
	if l := start(t, p, r, "a"); l.Proxy() == nil || looks.Load() != 2 {
		t.Fatalf("read directly after the network came back (%d looks)", looks.Load())
	}

	// really down: the first direct answer proves it for a while
	alive.Store(false)
	w = down()
	l, _ = w.Next(context.Background())
	w.Answered(l)
	looks.Store(0)
	*now = now.Add(downFor/3 - time.Second)
	for range 5 {
		if start(t, p, r, "b").Proxy() != nil {
			t.Fatal("not directly")
		}
	}
	if looks.Load() != 0 {
		t.Fatalf("%d looks while the direct way works", looks.Load())
	}
	*now = now.Add(downFor)
	if start(t, p, r, "b").Proxy() != nil || looks.Load() != 2 {
		t.Fatalf("half a minute later: %d looks", looks.Load())
	}
}

// A second proxy is tried however long the first one took; more only within
// the budget.
func TestSecondTryAfterTheBudget(t *testing.T) {
	p, now := testPool(3)
	w := p.Start(Route{Group: 1, Proxies: ids(3)}, "a", srcURL)
	l, _ := w.Next(context.Background())
	*now = now.Add(10 * time.Second)
	w.Failed(l, FaultUnclear, WhySilent, errors.New("nothing came"))
	l, err := w.Next(context.Background())
	if err != nil || id(l) != 2 {
		t.Fatalf("no second try: %v", err)
	}
	w.Failed(l, FaultProxy, WhyUnreachable, errors.New("gone"))
	if _, err := w.Next(context.Background()); err == nil {
		t.Fatal("a third try after the budget")
	}
}

// A start that finds this process's part of a limit in use asks for one more
// before it takes another proxy, in the group's order; refused, it takes the
// next one and does not ask again for a moment.
func TestAsksForAConnection(t *testing.T) {
	p, now := testPool(2)
	table, _ := p.Table()
	p.SetTable(table, map[int64]int{1: 0, 2: 1})
	free := 2
	var asked []string
	p.SetMore(func(_ context.Context, ids []int64) bool {
		asked = append(asked, fmt.Sprint(ids))
		if free == 0 {
			return false
		}
		free--
		_, limits := p.Table()
		p.Raise(1, limits[1]+1)
		return true
	})
	r := Route{Group: 1, Proxies: ids(2), Direct: true}
	var got []int64
	for i := 0; i < 3; i++ {
		got = append(got, id(start(t, p, r, fmt.Sprint(i))))
	}
	if fmt.Sprint(got, asked) != "[1 1 2] [[1] [1] [1]]" {
		t.Fatalf("leases %v, asked %v", got, asked)
	}
	if _, err := p.Start(r, "x", srcURL).Next(context.Background()); !errors.Is(err, ErrFull) || asked[3] != "[2]" {
		t.Fatalf("all full: %v, asked %v", err, asked)
	}
	n := len(asked)
	_, _ = p.Start(r, "x", srcURL).Next(context.Background())
	if len(asked) != n {
		t.Fatal("asked again at once")
	}
	*now = now.Add(fullFor)
	free = 1
	if id(start(t, p, r, "y")) != 1 {
		t.Fatal("a connection that became free is not used")
	}
}

// What a proxy with the old login does says nothing about the new one; its
// connections are counted until they end.
func TestOldLeaseOfAChangedProxy(t *testing.T) {
	p, _ := testPool(1)
	r := Route{Proxies: ids(1)}
	old := start(t, p, r, "")
	table := []Proxy{{ID: 1, Kind: KindHTTP, Addr: "192.0.2.1:3128", User: "u", Pass: "new"}}
	p.SetTable(table, nil)
	now := start(t, p, r, "")
	now.Failed(WhyLogin)
	now.Release()
	old.Answered()
	old.Failed(WhyUnreachable)
	if st := p.States()[0]; !st.Aside || st.Why != WhyLogin || st.Open != 1 {
		t.Fatalf("the old one's end changed the new one's state: %+v", st)
	}
	old.Release()
	if st := p.States()[0]; st.Open != 0 {
		t.Fatalf("still counted: %+v", st)
	}
}

// What the last process knew goes on in the next: the proxies set aside,
// unless they are others by now, and the sources that went on reading.
func TestKeepAndHold(t *testing.T) {
	p, now := testPool(3)
	for _, n := range []int64{1, 2} {
		l, _ := p.Start(Route{Proxies: []int64{n}}, "", srcURL).Next(context.Background())
		l.Failed(WhySilent)
		l.Release()
	}
	next, _ := testPool(3)
	next.now = func() time.Time { return *now }
	table, _ := p.Table()
	table[1].Pass = "changed meanwhile"
	next.SetTable(table, map[int64]int{3: 1})
	next.Restore(p.Keep())
	if st := next.States(); len(st) != 2 || st[0].ID != 1 || !st[0].Aside || st[0].Why != WhySilent || !st[1].Plain() || st[1].Conns != 1 {
		t.Fatalf("taken over: %+v", st)
	}
	r := Route{Group: 1, Proxies: ids(3)}
	l := next.Hold(r, 3, "c", srcURL)
	if st := next.States(); len(st) != 2 || st[1].ID != 3 || st[1].Open != 1 {
		t.Fatalf("a session that goes on: %+v", st)
	}
	l.Release()
	if id(start(t, next, r, "c")) != 3 {
		t.Fatal("the channel does not stay with its proxy")
	}
}
