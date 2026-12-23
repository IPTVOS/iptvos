package db

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A quiet service settles on one connection (IPT-313).
//
// pgxpool's health check takes every idle connection and puts them back in
// reverse order, so after each check the longest unused one is handed out
// first: with the background jobs querying every few seconds no connection
// stayed unused for MaxConnIdleTime and the pool kept MaxConns open. The
// health check now runs once per MaxConnLifetime (MinConns, expired
// connections); the keeper closes the idle connections and puts the others
// back most recently used on top, so the pool keeps reusing the same one.
//
// The jobs' tickers also fire together (all started at boot), and each took
// a connection of its own at the same moment, keeping several in use. Only
// warm connections are handed out at once; past that an Acquire waits up to
// waitForConn for one to come back (the jobs' queries take a few
// milliseconds), and only if none does is warm raised. On every reap warm
// goes back to the most connections in use since the last one, one fewer if
// no Acquire had to raise it: two jobs that sometimes overlap would else keep
// two connections for good.

// waitForConn is how long an Acquire waits for a connection in use before
// the pool hands out another.
const waitForConn = 50 * time.Millisecond

type keeper struct {
	maxIdle  time.Duration
	minConns int32
	maxConns int32

	mu       sync.Mutex
	lastUsed map[*pgx.Conn]time.Time
	putBack  map[*pgx.Conn]bool // released by reap: not a use
	inUse    int32              // handed out by Acquire, not yet released
	pending  int32              // let through, Acquire not done yet
	warm     int32              // how many may be in use before an Acquire waits
	peak     int32              // most in use since the last reap
	raised   bool               // warm raised since the last reap
}

func newKeeper(maxIdle time.Duration, minConns, maxConns int32) *keeper {
	return &keeper{maxIdle: maxIdle, minConns: minConns, maxConns: max(maxConns, 1), warm: 1,
		lastUsed: map[*pgx.Conn]time.Time{}, putBack: map[*pgx.Conn]bool{}}
}

// reapEvery: idle connections are closed between maxIdle and maxIdle + a quarter.
func (k *keeper) reapEvery() time.Duration {
	return min(max(k.maxIdle/4, 100*time.Millisecond), 30*time.Second)
}

func (k *keeper) run(ctx context.Context, p *pgxpool.Pool) {
	t := time.NewTicker(k.reapEvery())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			k.reap(p)
		}
	}
}

// reap closes the connections unused for maxIdle (down to minConns) and puts
// the others back oldest first, the most recently used on top.
func (k *keeper) reap(p *pgxpool.Pool) {
	k.mu.Lock()
	if k.raised {
		k.warm = max(k.peak, 1)
	} else {
		k.warm = max(k.peak-1, 1)
	}
	k.peak, k.raised = k.inUse, false
	k.mu.Unlock()
	conns := p.AcquireAllIdle(context.Background())
	if len(conns) == 0 {
		return
	}
	now := time.Now()
	total := p.Stat().TotalConns()
	k.mu.Lock()
	for _, c := range conns {
		if _, ok := k.lastUsed[c.Conn()]; !ok { // opened for MinConns, never used
			k.lastUsed[c.Conn()] = now
		}
	}
	sort.SliceStable(conns, func(i, j int) bool { return k.lastUsed[conns[i].Conn()].Before(k.lastUsed[conns[j].Conn()]) })
	var closing []*pgx.Conn
	kept := conns[:0]
	for _, c := range conns {
		if now.Sub(k.lastUsed[c.Conn()]) > k.maxIdle && total > k.minConns {
			total--
			delete(k.lastUsed, c.Conn())
			closing = append(closing, c.Hijack())
			continue
		}
		k.putBack[c.Conn()] = true
		kept = append(kept, c)
	}
	k.mu.Unlock()
	for _, c := range kept {
		c.Release()
	}
	for _, c := range closing {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = c.Close(ctx)
		}()
	}
}

// TraceAcquireStart lets an Acquire through while fewer than warm
// connections are in use; past that it waits up to waitForConn for one to
// come back, and if none does the pool may use one more from then on.
// Release reports a connection before it is idle again, so up to warm the
// Acquire still waits for an idle one nobody else was let through for,
// unless the pool has fewer than warm.
func (k *keeper) TraceAcquireStart(ctx context.Context, p *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	deadline := time.Now().Add(waitForConn)
	k.mu.Lock()
	defer k.mu.Unlock()
	for {
		s := p.Stat()
		if k.inUse < k.warm && (s.IdleConns() > k.pending || s.TotalConns() < k.warm) {
			break
		}
		if !time.Now().Before(deadline) || ctx.Err() != nil {
			if k.inUse >= k.warm {
				k.warm = min(k.inUse+1, k.maxConns)
				k.raised = true
			}
			break
		}
		k.mu.Unlock()
		time.Sleep(time.Millisecond)
		k.mu.Lock()
	}
	k.inUse++
	k.pending++
	k.peak = max(k.peak, k.inUse)
	return ctx
}

func (k *keeper) TraceAcquireEnd(_ context.Context, _ *pgxpool.Pool, d pgxpool.TraceAcquireEndData) {
	k.mu.Lock()
	k.pending--
	if d.Err != nil {
		k.inUse--
	}
	k.mu.Unlock()
}

func (k *keeper) TraceRelease(_ *pgxpool.Pool, d pgxpool.TraceReleaseData) {
	k.mu.Lock()
	if k.putBack[d.Conn] {
		delete(k.putBack, d.Conn)
	} else {
		k.lastUsed[d.Conn] = time.Now()
		k.inUse--
	}
	k.mu.Unlock()
}

// forget is the pool's BeforeClose.
func (k *keeper) forget(c *pgx.Conn) {
	k.mu.Lock()
	delete(k.lastUsed, c)
	delete(k.putBack, c)
	k.mu.Unlock()
}

// The pool takes its acquire and release tracers from ConnConfig.Tracer, a
// QueryTracer.
func (k *keeper) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}

func (k *keeper) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}
