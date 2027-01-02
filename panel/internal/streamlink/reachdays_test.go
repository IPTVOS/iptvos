package streamlink

import (
	"fmt"
	"math"
	"math/rand"
	"net/netip"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Simulated days: viewers who come and go with the hour of the day, watch for
// a while, zap, and whose player tries four times and gives up for some
// minutes when it does not arrive. Unlike the evenings of reachevening_test.go
// a part of every network always fails, and most lines start nothing for many
// minutes: what an outage looks like in the numbers depends on who zaps.

type dayNet struct {
	asn     int64
	cc      string
	viewers int
	lost    float64 // the share of its attempts that usually fails
}

type dayViewer struct {
	net         int
	line        uint64
	ip          netip.Addr
	on          uint32 // watches there
	until, next int64
	tries       int
}

type days struct {
	e       *Engine
	rnd     *rand.Rand
	nets    []dayNet
	viewers []dayViewer
	now, t0 int64 // Unix seconds
	servers int
	nonce   uint64
	// fails is the share of a network's attempts at a server that fails at
	// the hour h of the simulation (ok false: what is usual).
	fails func(h float64, net int, lb uint32) (share float64, ok bool)
	// away: the server is not there at all.
	away  func(h float64, lb uint32) bool
	log   []string
	found []dayFound
}

type dayFound struct {
	h     float64
	key   reachPairKey
	ended string
}

// dayActive is how many of the viewers are active, by hour of the day.
var dayActive = []float64{.25, .12, .06, .04, .03, .03, .05, .1, .15, .2, .25, .3, .35, .35, .35, .4, .5, .6, .75, .9, 1, 1, .8, .5}

func newDays(t *testing.T, seed int64, servers int, from float64, nets ...dayNet) *days {
	e := pickRig(t)
	t0 := int64(1_800_000_000) / 86400 * 86400
	d := &days{e: e, rnd: rand.New(rand.NewSource(seed)), nets: nets, servers: servers, t0: t0, now: t0 + int64(from*3600)}
	of := func(ip string) dayNet { return nets[netip.MustParseAddr(ip).As4()[1]] }
	for i, n := range nets {
		for k := range n.viewers {
			d.viewers = append(d.viewers, dayViewer{net: i, line: uint64(i+1)*100000 + uint64(k), ip: simIP(i, k), next: d.now + d.rnd.Int63n(7200)})
		}
	}
	e.o.Country = func(ip string) string { return of(ip).cc }
	e.o.ASN = func(ip string) (int64, string) { n := of(ip); return n.asn, fmt.Sprint("Example Net ", n.asn) }
	for lb := uint32(1); lb <= uint32(servers); lb++ {
		e.live[lb], e.servers[lb] = &lbLive{connected: true}, Server{ID: lb, Status: StatusActive}
	}
	return d
}

func (d *days) h() float64 { return float64(d.now-d.t0) / 3600 }

func (d *days) after(mean float64) int64 { return d.now + 1 + int64(-mean*math.Log(1-d.rnd.Float64())) }

// start is a viewer's moment: it begins, zaps, tries again or stops.
func (d *days) start(v *dayViewer, came map[uint32][]uplink.Arrival) {
	if v.tries == 0 {
		switch {
		case v.on == 0 && d.rnd.Float64() > dayActive[d.now%86400/3600]/2: // not now
			v.next = d.after(1200)
			return
		case v.on != 0 && d.now > v.until: // enough for today
			v.on, v.next = 0, d.after(3600)
			return
		}
	}
	lb := uint32(1 + d.rnd.Intn(d.servers))
	d.nonce++
	d.e.tokens = append(d.e.tokens, issued{line: v.line, ch: 1, nonce: d.nonce, lb: lb, ip: v.ip, at: time.Unix(d.now, 0)})
	p := d.nets[v.net].lost
	if d.fails != nil {
		if x, ok := d.fails(d.h(), v.net, lb); ok {
			p = x
		}
	}
	if d.rnd.Float64() >= p && !d.isAway(lb) {
		came[lb] = append(came[lb], uplink.Arrival{Nonce: d.nonce, MS: 150})
		if v.on == 0 {
			v.until = d.after(5400)
		}
		v.on, v.tries, v.next = lb, 0, d.after(600)
		return
	}
	v.on, v.next = 0, d.now+8
	if v.tries++; v.tries == 4 { // gives up for a while
		v.tries, v.next = 0, d.after(480)+120
	}
}

func (d *days) isAway(lb uint32) bool { return d.away != nil && d.away(d.h(), lb) }

func (d *days) run(hours float64) *days {
	e, r := d.e, &d.e.reach
	names := map[uint32]string{}
	for lb := range e.servers {
		names[lb] = fmt.Sprint("edge ", lb)
	}
	came := map[uint32][]uplink.Arrival{}
	for end := d.now + int64(hours*3600); d.now < end; d.now += 5 {
		now := time.Unix(d.now, 0)
		for i := range d.viewers {
			if v := &d.viewers[i]; d.now >= v.next {
				d.start(v, came)
			}
		}
		for lb := uint32(1); lb <= uint32(d.servers); lb++ {
			if d.isAway(lb) {
				came[lb] = nil
				continue
			}
			rep := uplink.Report{LB: lb, Protocol: uplink.ProtocolVersion, TellsArrivals: true, Arrivals: came[lb], Host: &uplink.HostLoad{}}
			came[lb] = nil
			if d.now%10 == 0 {
				for i := range d.viewers {
					if v := &d.viewers[i]; v.on == lb {
						rep.Sessions = append(rep.Sessions, uplink.ReportSession{Line: v.line, IP: v.ip.String()})
					}
				}
			}
			e.live[lb].rep, e.live[lb].repAt = rep, now
			e.reachSeen(lb, rep, 0, now)
		}
		keep := e.tokens[:0]
		for _, t := range e.tokens {
			if now.Sub(t.at) < grantWindow {
				keep = append(keep, t)
			}
		}
		e.tokens = keep
		if d.now%10 == 0 {
			e.reachRecord(e.reachSample(now))
		}
		if d.now%60 != 0 {
			continue
		}
		r.mu.Lock()
		r.reachClose(now)
		r.grow(r.pending)
		r.pending = nil
		out := r.look(now, DefaultReach, names)
		r.mu.Unlock()
		for _, f := range out.opened {
			d.found = append(d.found, dayFound{h: d.h(), key: f.key})
			f.id = int64(len(d.found))
			d.log = append(d.log, fmt.Sprintf("%.2f h: %d at %d %s, %d of %d arrived", d.h(), f.key.net.asn, f.key.lb, f.state, f.arrived, f.sent))
		}
		for _, x := range out.ended {
			d.found[x.f.id-1].ended = x.why
			d.log = append(d.log, fmt.Sprintf("%.2f h: %d at %d over: %s", d.h(), x.f.key.net.asn, x.f.key.lb, x.why))
		}
	}
	return d
}

// blocked: nobody of these networks arrives from the hour from until to.
func blocked(from, to float64, nets ...int) func(float64, int, uint32) (float64, bool) {
	return func(h float64, n int, _ uint32) (float64, bool) {
		for _, x := range nets {
			if x == n && h >= from && h < to {
				return 1, true
			}
		}
		return 0, false
	}
}

// equalNets are n networks of one country of size/2 to size*3/2 viewers.
func equalNets(n, size int) (out []dayNet) {
	for i := range n {
		out = append(out, dayNet{int64(i + 1), "DE", size/2 + i*size/n, .02 + float64(i%5)*.01})
	}
	return out
}

func twoCountries() []dayNet {
	return []dayNet{{1, "ES", 100, .02}, {2, "ES", 80, .02}, {3, "ES", 60, .02}, {4, "DE", 100, .02}, {5, "DE", 80, .02}, {6, "DE", 60, .02}}
}

// seeds runs f for a few seeds at once.
func seeds(t *testing.T, n int64, f func(t *testing.T, seed int64)) {
	for seed := range n {
		t.Run(fmt.Sprint("seed ", seed+1), func(t *testing.T) { t.Parallel(); f(t, seed+1) })
	}
}

// All networks of a country stop at once while another country goes on: each
// of them is found, soon.
func TestDaysCountryStops(t *testing.T) {
	seeds(t, 5, func(t *testing.T, seed int64) {
		d := newDays(t, seed, 1, 16, twoCountries()...)
		d.fails = blocked(19, 24, 0, 1, 2)
		d.run(4)
		got := map[int64]bool{}
		for _, f := range d.found {
			if f.key.net.cc != "ES" || f.h < 19 || f.h > 19.25 {
				t.Errorf("not one of the three within 15 minutes: %+v", f)
			}
			got[f.key.net.asn] = true
		}
		if len(got) != 3 || len(d.found) != 3 {
			t.Errorf("%d findings of %d networks, want 3: %q", len(d.found), len(got), d.log)
		}
	})
}

// Some networks of many, of one country: the others show that it is not the
// server.
func TestDaysSomeStop(t *testing.T) {
	for _, bad := range [][]int{{1}, {1, 2}, {1, 2, 3}, {2, 3, 4, 5, 6, 7}} {
		d := newDays(t, 5, 1, 16, equalNets(8, 120)...)
		d.fails = blocked(19, 24, bad...)
		if d.run(3.5); len(d.found) != len(bad) {
			t.Errorf("%d of 8 stop: %q", len(bad), d.log)
		}
	}
}

// Trouble for everybody is no finding, however it comes: the port is dead
// again and again, for half an hour or for some minutes, or a part of all
// starts fails.
func TestDaysEverybody(t *testing.T) {
	mixed := []dayNet{} // a few large ones, many small
	for i := range 40 {
		n := dayNet{int64(i + 1), []string{"DE", "ES", "FR"}[i%3], 4 + i%12, .02}
		if i%10 == 0 {
			n.viewers = 80
		}
		mixed = append(mixed, n)
	}
	minutes := func(bad, good int) func(h float64) float64 {
		return func(h float64) float64 {
			if int(h*60)%(bad+good) < bad {
				return 1
			}
			return .02
		}
	}
	for _, c := range []struct {
		name string
		n    int64
		lost func(h float64) float64
	}{
		{"half an hour", 4, minutes(30, 30)},
		{"ten minutes", 2, minutes(10, 10)},
		{"three minutes", 2, minutes(3, 3)},
		{"half of all starts", 2, func(float64) float64 { return .5 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			seeds(t, c.n, func(t *testing.T, seed int64) {
				for _, nets := range [][]dayNet{equalNets(12, 100), mixed} {
					d := newDays(t, seed, 1, 17, nets...)
					d.fails = func(h float64, _ int, _ uint32) (float64, bool) { return c.lost(h), h >= 19 }
					if d.run(6); len(d.found) != 0 {
						t.Errorf("%d findings, want none: %q", len(d.found), d.log)
					}
				}
			})
		})
	}
}

// Two normal evenings with three servers: nothing.
func TestDaysNormal(t *testing.T) {
	seeds(t, 2, func(t *testing.T, seed int64) {
		if d := newDays(t, seed, 3, 16, equalNets(30, 60)...).run(8); len(d.found) != 0 {
			t.Errorf("a normal evening: %q", d.log)
		}
	})
}

// A server with a finding is away for over an hour, and the network still
// does not arrive when it is back: that is one finding, not two.
func TestDaysAwayInFinding(t *testing.T) {
	d := newDays(t, 4, 1, 17, equalNets(6, 120)...)
	d.fails = blocked(19, 24, 2)
	d.away = func(h float64, _ uint32) bool { return h >= 20 && h < 21.3 }
	d.run(5.5)
	if len(d.found) != 1 || d.found[0].ended != "" {
		t.Errorf("%q", d.log)
	}
	d.viewers, d.away = nil, func(float64, uint32) bool { return true } // and for good
	if d.run(24.5); d.found[0].ended != "" {
		t.Errorf("away for a day: %q", d.log)
	}
	if d.run(1); d.found[0].ended != "quiet" {
		t.Errorf("away for longer: %q", d.log)
	}
}
