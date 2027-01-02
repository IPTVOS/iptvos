package streamlink

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math/rand"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// simServer is a stream server as far as the source proxies go: the real
// link to Main and the real pool, joined as the agent joins them
// (agent/sourceproxies.go), without streams.
type simServer struct {
	id uplink.Identity
	// channels with a proxy it was told of, and those of them that came
	// before the proxy's own entry
	routed, early atomic.Int32

	mu     sync.Mutex
	pool   *srcproxy.Pool
	client *uplink.Client
	life   context.Context // the sources it reads
	crash  context.CancelFunc
	cut    context.CancelFunc // its link to Main
}

func (r *rig) simServer(name string) *simServer {
	r.t.Helper()
	var out struct {
		Code string `json:"code"`
	}
	if c := r.call("POST", "/api/admin/engine/servers", map[string]any{"name": name, "play_url": "http://127.0.0.1:1", "relay_addr": "127.0.0.1:2"}, &out); c != http.StatusCreated {
		r.t.Fatalf("create server: %d", c)
	}
	id, err := uplink.Enroll(r.ctx, r.e.LinkURL()+"/lb/v1/enroll", out.Code, r.t.TempDir())
	if err != nil {
		r.t.Fatal(err)
	}
	s := &simServer{id: *id}
	s.boot(r.ctx)
	return s
}

// boot starts it with nothing known, as after a crash.
func (s *simServer) boot(ctx context.Context) {
	p, id := srcproxy.NewPool(), s.id
	c := &uplink.Client{ID: &id, ReportEvery: 300 * time.Millisecond, Silence: 2 * time.Second, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		OnMessage: func(m uplink.Message) {
			if m.Type == uplink.MsgChannels {
				s.channels(m.Channels, p)
			}
			if m.Type != uplink.MsgSourceProxies {
				return
			}
			var table []srcproxy.Proxy
			limits := map[int64]int{}
			for _, x := range m.SourceProxies.List {
				table = append(table, x.Proxy)
				if x.Limited {
					limits[x.ID] = x.Conns
				}
			}
			p.SetTable(table, limits)
		},
		Report: func() uplink.Report {
			return uplink.Report{Protocol: uplink.ProtocolVersion, SourceProxies: &uplink.SourceProxyReport{States: p.States()}}
		}}
	p.SetMore(func(ctx context.Context, ids []int64) bool {
		g, err := c.SourceProxy(ctx, ids)
		if err == nil {
			p.Raise(g.ID, g.Conns)
		}
		return err == nil
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	s.life, s.crash = context.WithCancel(ctx)
	s.pool, s.client = p, c
	s.connect()
}

func (s *simServer) channels(list []uplink.Channel, p *srcproxy.Pool) {
	table, _ := p.Table()
	for _, c := range list {
		for _, src := range c.Sources {
			if src.Via == nil {
				continue
			}
			s.routed.Add(1)
			for _, id := range src.Via.Proxies {
				if !slices.ContainsFunc(table, func(x srcproxy.Proxy) bool { return x.ID == id }) {
					s.early.Add(1)
				}
			}
		}
	}
}

func (s *simServer) connect() {
	ctx, cut := context.WithCancel(s.life)
	s.cut = cut
	go s.client.Run(ctx)
}

// now is its pool, and the context its sources end with.
func (s *simServer) now() (*srcproxy.Pool, context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pool, s.life
}

// TestProxyLimitUnderFaults: three servers and the panel start and stop
// sources through one proxy with a limit at random while links break, servers
// crash and Main starts anew. The limit is never passed, and in the end every
// connection can be had again, on one server.
func TestProxyLimitUnderFaults(t *testing.T) {
	for _, limit := range []int{1, 5} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) { simulate(t, limit, 8*time.Second, "link", "crash", "main") })
	}
}

func simulate(t *testing.T, limit int, d time.Duration, faults ...string) {
	g := newProxyRig(t, srcproxy.KindHTTP, limit, false)
	g.message(g.channel(0, `{}`))
	var servers []*simServer
	for i := range 3 {
		servers = append(servers, g.simServer("sim"+strconv.Itoa(i)))
	}
	route := srcproxy.Route{Proxies: []int64{g.id}}
	has := func(s *simServer) func() bool {
		return func() bool { p, _ := s.now(); return p.Limited(g.id) }
	}
	for _, s := range servers {
		waitUntil(t, "the server has the proxy", 15*time.Second, has(s))
	}

	var open, peak, got, full atomic.Int64
	var slowest atomic.Int64
	use := func(ctx context.Context, p *srcproxy.Pool, r srcproxy.Route, d time.Duration) {
		began := time.Now()
		l, err := p.Start(r, "", g.src.URL).Next(ctx)
		if took := int64(time.Since(began)); took > slowest.Load() {
			slowest.Store(took)
		}
		if err != nil {
			if errors.Is(err, srcproxy.ErrFull) {
				full.Add(1)
			}
			return
		}
		got.Add(1)
		if n := open.Add(1); n > peak.Load() {
			peak.Store(n)
		}
		select {
		case <-time.After(d):
		case <-ctx.Done():
		}
		open.Add(-1)
		l.Release()
	}
	pause := func(most time.Duration) time.Duration { return time.Duration(rand.Int63n(int64(most))) }
	ctx, stop := context.WithTimeout(g.ctx, d)
	defer stop()
	var wg sync.WaitGroup
	for i := range 4 * len(servers) {
		wg.Go(func() {
			for ctx.Err() == nil {
				p, life := servers[i%len(servers)].now()
				uctx, end := context.WithCancel(life)
				unhook := context.AfterFunc(ctx, end)
				use(uctx, p, route, pause(time.Second))
				unhook()
				end()
				time.Sleep(pause(500 * time.Millisecond))
			}
		})
	}
	wg.Go(func() {
		r := route
		r.Table = []srcproxy.Proxy{{ID: g.id, Kind: g.proxy.Kind, Addr: g.proxy.Addr}}
		for ctx.Err() == nil {
			use(ctx, g.own, r, pause(200*time.Millisecond))
			time.Sleep(pause(time.Second))
		}
	})
	for len(faults) > 0 && ctx.Err() == nil {
		time.Sleep(pause(2 * time.Second))
		s := servers[rand.Intn(len(servers))]
		switch faults[rand.Intn(len(faults))] {
		case "link":
			s.mu.Lock()
			s.cut()
			s.mu.Unlock()
			time.Sleep(pause(3 * time.Second))
			s.mu.Lock()
			s.connect()
			s.mu.Unlock()
		case "crash":
			s.crash()
			time.Sleep(pause(time.Second))
			s.boot(g.ctx)
		case "main": // it knows nothing any more, the links break, and a report from before does not reach it
			g.e.mu.Lock()
			g.e.live, g.e.poolSince = map[uint32]*lbLive{}, time.Now().Add(300*time.Millisecond)
			g.e.mu.Unlock()
			for _, id := range g.e.hub.Connected() {
				g.e.hub.Drop(id)
			}
		}
	}
	wg.Wait()
	if peak.Load() > int64(limit) {
		t.Errorf("limit %d: %d connections at once", limit, peak.Load())
	}

	last, began := servers[0], time.Now()
	var held []*srcproxy.Lease
	waitUntil(t, "every connection on one server", 30*time.Second, func() bool {
		if p, _ := last.now(); has(last)() {
			if l, err := p.Start(route, "", g.src.URL).Next(g.ctx); err == nil {
				held = append(held, l)
			}
		}
		return len(held) == limit
	})
	t.Logf("limit %d, faults %v: %d starts got a connection, %d were refused, %d at once, the slowest start took %v; all on one server after %v",
		limit, faults, got.Load(), full.Load(), peak.Load(), time.Duration(slowest.Load()).Round(time.Millisecond), time.Since(began).Round(100*time.Millisecond))
}

// TestProxyEntryBeforeItsChannels: a server is told of a proxy before the
// first channel that goes through it, whether the channel or the server was
// there first. (Its pool would not read such a channel directly either, but
// the first start would fail.)
func TestProxyEntryBeforeItsChannels(t *testing.T) {
	g := newProxyRig(t, srcproxy.KindHTTP, 0, true)
	first := g.simServer("first")
	waitUntil(t, "connected", 10*time.Second, func() bool { return g.servers()[first.id.LB].Connected })
	g.message(g.channel(0, `{}`))
	for _, s := range []*simServer{first, g.simServer("second")} {
		waitUntil(t, "the channel on the server", 15*time.Second, func() bool { return s.routed.Load() > 0 })
		if n := s.early.Load(); n > 0 {
			t.Fatalf("%d channels came before their proxy", n)
		}
	}
}
