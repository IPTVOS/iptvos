package streamlink

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
)

// TestRedisLease: one holder at a time, the same token while it holds,
// a higher token for the next holder after a release or the TTL, and the
// old token refused from then on.
func TestRedisLease(t *testing.T) {
	mr := miniredis.RunT(t)
	rc := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { rc.Close() })
	ctx := context.Background()
	l := &RedisLease{R: rc, TTL: 30 * time.Second}

	a, err := l.Acquire(ctx, "c1", "1")
	if err != nil || a.Token != 1 {
		t.Fatalf("acquire: %+v %v", a, err)
	}
	if again, err := l.Acquire(ctx, "c1", "1"); err != nil || again.Token != a.Token {
		t.Fatalf("acquire again: %+v %v", again, err)
	}
	if _, err := l.Acquire(ctx, "c1", "2"); !errors.Is(err, seed.ErrHeld) {
		t.Fatalf("second holder: %v", err)
	}
	if err := l.Check(ctx, "c1", a.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Renew(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := l.Release(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := l.Check(ctx, "c1", a.Token); !errors.Is(err, seed.ErrStale) {
		t.Fatalf("released token: %v", err)
	}
	b, err := l.Acquire(ctx, "c1", "2")
	if err != nil || b.Token != 2 {
		t.Fatalf("next holder: %+v %v", b, err)
	}
	if _, err := l.Renew(ctx, a); !errors.Is(err, seed.ErrLost) {
		t.Fatalf("renew a lost grant: %v", err)
	}
	if err := l.Release(ctx, a); err != nil { // the old grant: nothing happens
		t.Fatal(err)
	}
	if err := l.Check(ctx, "c1", b.Token); err != nil {
		t.Fatalf("the old holder's release took the new grant: %v", err)
	}

	// the TTL: the lease runs out, the next holder gets a higher token
	mr.FastForward(31 * time.Second)
	if err := l.Check(ctx, "c1", b.Token); !errors.Is(err, seed.ErrStale) {
		t.Fatalf("expired token: %v", err)
	}
	c, err := l.Acquire(ctx, "c1", "1")
	if err != nil || c.Token != 3 {
		t.Fatalf("after the TTL: %+v %v", c, err)
	}
	if other, err := l.Acquire(ctx, "c2", "1"); err != nil || other.Token != 1 {
		t.Fatalf("another channel: %+v %v", other, err)
	}
}
