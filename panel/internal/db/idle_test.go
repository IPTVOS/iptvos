package db

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// testPool connects to IPTVOS_TEST_DATABASE_URL; the keeper stops with the test.
func testPool(t *testing.T, o PoolOptions) (context.Context, *pgxpool.Pool) {
	t.Helper()
	o.URL = os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if o.URL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithCancel(context.Background())
	pool, err := Connect(ctx, o)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); pool.Close() })
	return ctx, pool
}

// TestIdleConnsClose: after a burst the pool goes back to one connection
// while two jobs keep querying (IPT-313).
func TestIdleConnsClose(t *testing.T) {
	ctx, pool := testPool(t, PoolOptions{MaxConns: 4, MaxConnIdleTime: 400 * time.Millisecond})

	// four at once, each held until all four are in
	var held, done sync.WaitGroup
	held.Add(4)
	for range 4 {
		done.Add(1)
		go func() {
			defer done.Done()
			c, err := pool.Acquire(ctx)
			held.Done()
			if err != nil {
				t.Error(err)
				return
			}
			held.Wait()
			c.Release()
		}()
	}
	done.Wait()
	if n := pool.Stat().TotalConns(); n != 4 {
		t.Fatalf("after the burst: %d connections, want 4", n)
	}

	jobs, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for jobs.Err() == nil {
				if _, err := pool.Exec(jobs, "SELECT 1"); err != nil && jobs.Err() == nil {
					t.Error(err)
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
	}
	deadline := time.Now().Add(3 * time.Second)
	for pool.Stat().TotalConns() > 1 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	n := pool.Stat().TotalConns() // before stop: a cancelled query closes its connection
	stop()
	wg.Wait()
	if n != 1 {
		t.Fatalf("two jobs querying: %d connections, want 1", n)
	}
}

// TestAcquireWhileHeld: a second connection is handed out once the first
// stays in use past waitForConn (nested queries don't deadlock), and from
// then on without the wait.
func TestAcquireWhileHeld(t *testing.T) {
	ctx, pool := testPool(t, PoolOptions{MaxConns: 4, MaxConnIdleTime: time.Minute})
	outer, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer outer.Release()
	start := time.Now()
	if _, err := pool.Exec(ctx, "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < waitForConn {
		t.Errorf("nested query after %v, want a wait of %v first", d, waitForConn)
	}
	start = time.Now()
	if _, err := pool.Exec(ctx, "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d >= waitForConn {
		t.Errorf("second nested query after %v, want no wait", d)
	}
	if n := pool.Stat().TotalConns(); n != 2 {
		t.Errorf("%d connections, want 2", n)
	}
}

// TestAcquireReusesReleased: a connection back within waitForConn is reused,
// not joined by a new one.
func TestAcquireReusesReleased(t *testing.T) {
	ctx, pool := testPool(t, PoolOptions{MaxConns: 4, MaxConnIdleTime: time.Minute})
	held, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(10 * time.Millisecond); held.Release() }()
	if _, err := pool.Exec(ctx, "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	if n := pool.Stat().TotalConns(); n != 1 {
		t.Errorf("%d connections, want 1", n)
	}
}

// TestMinConnsKept: the keeper does not go below MinConns.
func TestMinConnsKept(t *testing.T) {
	ctx, pool := testPool(t, PoolOptions{MaxConns: 4, MinConns: 2, MaxConnIdleTime: 200 * time.Millisecond})
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := pool.Exec(ctx, "SELECT pg_sleep(0.1)"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	time.Sleep(time.Second)
	if n := pool.Stat().TotalConns(); n != 2 {
		t.Errorf("%d connections, want MinConns 2", n)
	}
}

// TestSessionName: the panel's sessions carry its name (the host command waits
// for its migrations by it, not for an operator's statements).
func TestSessionName(t *testing.T) {
	ctx, pool := testPool(t, PoolOptions{MaxConns: 1})
	var name string
	if err := pool.QueryRow(ctx, `SELECT current_setting('application_name')`).Scan(&name); err != nil || name != "iptv-core" {
		t.Fatalf("application_name = %q, %v", name, err)
	}
}
