package srcproxy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func testPool(n int) (*Pool, *time.Time) {
	p := NewPool()
	now := time.Unix(1_800_000_000, 0)
	p.now = func() time.Time { return now }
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
	l, err := p.Start(r, key).Next()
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

// A failed proxy is set aside for five minutes, then tried again with one
// connection: the others go on as before until it answered.
func TestAsideAndOneConnectionToTryAgain(t *testing.T) {
	p, now := testPool(2)
	r := Route{Group: 1, Proxies: ids(2)}
	l := start(t, p, r, "a")
	l.Failed(WhyLogin)
	l.Release()
	for i := 0; i < 3; i++ {
		if l := start(t, p, r, fmt.Sprint("k", i)); id(l) != 2 {
			t.Fatalf("a proxy set aside was used: %d", id(l))
		}
	}
	*now = now.Add(AsideFor - time.Second)
	if id(start(t, p, r, "b")) != 2 {
		t.Fatal("tried again before its time")
	}
	*now = now.Add(2 * time.Second)
	probe := start(t, p, r, "c")
	if id(probe) != 1 {
		t.Fatal("not tried again after five minutes")
	}
	if id(start(t, p, r, "d")) != 2 || id(start(t, p, r, "e")) != 2 {
		t.Fatal("more than one connection tries a proxy that was set aside")
	}
	probe.Failed(WhyLogin) // still broken: five more minutes, and set aside since the first time
	probe.Release()
	if st := p.States()[0]; !st.Aside || !st.Since.Equal(now.Add(-AsideFor-time.Second)) {
		t.Fatalf("state after the second failure: %+v", st)
	}
	if id(start(t, p, r, "f")) != 2 {
		t.Fatal("used right after it failed again")
	}
	*now = now.Add(AsideFor)
	probe = start(t, p, r, "g")
	probe.Answered()
	if id(probe) != 1 || id(start(t, p, r, "h")) != 1 || p.States()[0].Aside {
		t.Fatal("a proxy that answered again is not back")
	}
}

// With every proxy set aside the one set aside the longest is used, and
// only that one; with the group's direct way, none.
func TestAllSetAside(t *testing.T) {
	p, now := testPool(3)
	r := Route{Group: 1, Proxies: ids(3)}
	for _, n := range []int64{2, 3, 1} {
		w := p.Start(Route{Proxies: []int64{n}}, "")
		l, _ := w.Next()
		l.Failed(WhyUnreachable)
		l.Release()
		*now = now.Add(time.Second)
	}
	w := p.Start(r, "a")
	l, err := w.Next()
	if err != nil || id(l) != 2 {
		t.Fatalf("not the one set aside the longest: %v %v", l, err)
	}
	if w.Failed(l, FaultProxy, WhyUnreachable, errors.New("still down")); true {
		if _, err := w.Next(); err == nil || err.Error() != "still down" {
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
	if _, err := p.Start(r, "x").Next(); !errors.Is(err, ErrFull) {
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
// next proxy once, and sets the first aside only when the next one got an
// answer.
func TestEachUnclear(t *testing.T) {
	p, _ := testPool(3)
	r := Route{Group: 1, Proxies: ids(3)}
	var tried []int64
	err := p.Each(context.Background(), r, "c", func(via *Proxy, answered func()) (Fault, string, error) {
		tried = append(tried, via.ID)
		return FaultUnclear, WhySilent, errors.New("nothing came")
	})
	if err == nil || fmt.Sprint(tried) != "[1 2]" || len(p.States()) != 0 {
		t.Fatalf("a source that is down: tried %v, %v, %+v", tried, err, p.States())
	}
	tried = nil
	var wg sync.WaitGroup
	err = p.Each(context.Background(), r, "c", func(via *Proxy, answered func()) (Fault, string, error) {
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
	if len(st) != 2 || !st[0].Aside || st[0].Why != WhyNoAnswer || st[1].Aside || st[1].Open != 0 {
		t.Fatalf("states %+v", st)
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
