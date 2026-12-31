package streamlink

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// roundTrips counts the questions to Redis.
type roundTrips struct{ n atomic.Int64 }

func (r *roundTrips) DialHook(next redis.DialHook) redis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) { return next(ctx, network, addr) }
}

func (r *roundTrips) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error { r.n.Add(1); return next(ctx, cmd) }
}

func (r *roundTrips) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error { r.n.Add(1); return next(ctx, cmds) }
}

// planEngine is an engine with n channels on two usable servers.
func planEngine(lease seed.Lease, n int) *Engine {
	e := &Engine{live: map[uint32]*lbLive{}, servers: map[uint32]Server{}, plans: map[string]*chanPlan{}, seen: map[uint32]serverSeen{}, chanInfo: map[string]liveChannel{},
		confs: map[int64]chanConf{}, hops: map[string]*seed.HopHealth{}, hopSeen: map[hopKey]int{}, brokenAt: map[hopAt]time.Time{},
		lease: lease, leaseTTL: 30 * time.Second, log: slog.New(slog.DiscardHandler)}
	e.o.ListlessEverywhere = true
	for id := uint32(1); id <= 2; id++ {
		e.servers[id] = Server{ID: id, Role: RoleLB, Status: StatusActive}
		e.live[id] = &lbLive{connected: true, repAt: time.Now(), rep: uplink.Report{LB: id, Protocol: uplink.ProtocolVersion}}
	}
	for i := range n {
		id := fmt.Sprintf("c%d", i+1)
		e.chans = append(e.chans, uplink.Channel{ID: id, Sources: []uplink.Source{{URL: "http://h.example/1.ts"}}})
		e.chanInfo[id] = liveChannel{ID: int64(i + 1)}
	}
	return e
}

func (e *Engine) heldLeases() (held int, oldest time.Time) {
	for _, cp := range e.plans {
		if cp.held {
			held++
		}
		if oldest.IsZero() || cp.renewed.Before(oldest) {
			oldest = cp.renewed
		}
	}
	return held, oldest
}

// TestLeaseBatch: the leases of many channels take a handful of questions to
// Redis, the renewals spread over the ticks, and each channel still follows
// its own lease: one held by another Main keeps waiting, a lost one is taken
// again, and without Redis the plans in force stay.
func TestLeaseBatch(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
	t.Cleanup(func() { rc.Close() })
	var trips roundTrips
	rc.AddHook(&trips)
	ctx := context.Background()
	const n = 4000
	other := &RedisLease{R: rc}
	if _, err := other.Acquire(ctx, "c7", "99"); err != nil {
		t.Fatal(err)
	}
	e := planEngine(NewRedisLease(rc), n)
	count := func(what string, most int64) {
		t.Helper()
		if got := trips.n.Swap(0); got > most {
			t.Errorf("%s: %d questions to Redis, want at most %d", what, got, most)
		}
	}
	trips.n.Store(0)
	e.route(ctx)
	count("first plans", n/leaseChunk+2)
	if held, _ := e.heldLeases(); held != n-1 || e.plans["c7"].held || e.plans["c7"].plan != nil {
		t.Fatalf("%d leases held, c7 %+v", held, e.plans["c7"])
	}
	if e.plans["c8"].plan == nil || e.plans["c8"].grant.Token != 1 || e.plans["c8"].plan.Seed != e.plans["c8"].grant.Holder {
		t.Fatalf("c8: %+v", e.plans["c8"])
	}
	// all are due at once: a fifth per tick
	for _, cp := range e.plans {
		cp.renewed = cp.renewed.Add(-11 * time.Second)
	}
	due := time.Now().Add(-5 * time.Second)
	left := func() (n int) {
		for _, cp := range e.plans {
			if cp.held && cp.renewed.Before(due) {
				n++
			}
		}
		return n
	}
	trips.n.Store(0)
	e.route(ctx)
	count("a tick of renewals", 4)
	if got := left(); got != n-1-n/5 {
		t.Errorf("%d leases left to renew after a tick", got)
	}
	for range 4 {
		e.route(ctx)
	}
	if got := left(); got != 0 {
		t.Errorf("%d leases left to renew after five ticks", got)
	}
	// due for long: all of them, whatever their number
	for _, cp := range e.plans {
		cp.renewed = cp.renewed.Add(-16 * time.Second)
	}
	e.route(ctx)
	if got := left(); got != 0 {
		t.Errorf("%d late leases not renewed", got)
	}
	// c8's lease is gone (Redis lost it): taken again with a higher token
	mr.Del("engine:lease:c8")
	e.plans["c8"].renewed = time.Now().Add(-20 * time.Second)
	e.route(ctx)
	if cp := e.plans["c8"]; !cp.held || cp.grant.Token != 2 {
		t.Errorf("a lost lease: %+v", cp.grant)
	}
	// a channel moves to another source server: released and taken in one tick
	from := e.plans["c9"].grant.Holder
	to := map[string]uint32{"1": 2, "2": 1}[from]
	e.confs[9] = chanConf{Servers: []chanServer{{ID: to, Source: true}}}
	e.route(ctx)
	if cp := e.plans["c9"]; !cp.held || cp.grant.Holder != lbID(to) || cp.grant.Token != 2 || cp.plan.Seed != lbID(to) {
		t.Errorf("moved from %s to %d: %+v", from, to, cp.grant)
	}
	// Redis away: one question, the plans stay
	mr.Close()
	for _, cp := range e.plans {
		cp.renewed = cp.renewed.Add(-20 * time.Second)
	}
	trips.n.Store(0)
	e.route(ctx)
	count("Redis away", 4)
	if held, _ := e.heldLeases(); held != n-1 || e.plans["c8"].plan == nil {
		t.Errorf("without Redis: %d leases held", held)
	}
}

// BenchmarkRoute is a tick of the main loop over IPTVOS_BENCH_CHANNELS
// channels on the Redis at IPTVOS_BENCH_REDIS: "renew" with every lease due,
// "quiet" with none.
func BenchmarkRoute(b *testing.B) {
	addr := os.Getenv("IPTVOS_BENCH_REDIS")
	if addr == "" {
		b.Skip("IPTVOS_BENCH_REDIS is not set")
	}
	rc := redis.NewClient(&redis.Options{Addr: addr})
	defer rc.Close()
	for _, n := range []int{1000, 10000, 50000} {
		e := planEngine(&RedisLease{R: rc, Prefix: strings.ReplaceAll(b.Name(), "/", ":") + ":"}, n)
		start := time.Now()
		e.route(context.Background())
		b.Logf("%d channels: first plans %v", n, time.Since(start))
		for _, m := range []struct {
			name string
			back time.Duration
		}{{"renew", 11 * time.Second}, {"quiet", 0}} {
			b.Run(fmt.Sprintf("%s/%d", m.name, n), func(b *testing.B) {
				for range b.N {
					b.StopTimer()
					for _, cp := range e.plans {
						cp.renewed = time.Now().Add(-m.back)
					}
					b.StartTimer()
					e.route(context.Background())
				}
			})
		}
	}
}
