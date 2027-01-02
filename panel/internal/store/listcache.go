package store

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// listCache keeps the visible stream lists in process memory for a short
// TTL. Players fetch full channel lists constantly (every app start, every
// category switch), and without this every request is a DB query. Lines with
// the same rights share one list. Any stream mutation bumps the generation,
// which invalidates all entries at once. Bouquet changes are picked up
// within the TTL.
type listCache struct {
	ttl    time.Duration
	gen    atomic.Uint64
	rights cached[int64, lineRights]
	lists  cached[string, []Stream] // by listKey
}

// lineRights is what decides which streams a line sees.
type lineRights struct {
	bouquets  []int32 // sorted; none: every channel
	hideAdult bool
}

func newListCache(ttl time.Duration) *listCache { return &listCache{ttl: ttl} }

func listKey(r lineRights, streamType string) string {
	return fmt.Sprint(r.bouquets, r.hideAdult, streamType)
}

func (c *listCache) invalidate() { c.gen.Add(1) }

// cached are values of a generation, each good for a while.
type cached[K comparable, V any] struct {
	mu    sync.RWMutex
	m     map[K]cachedValue[V]
	sweep time.Time // when the old ones are taken out next
}

type cachedValue[V any] struct {
	gen     uint64
	expires time.Time
	v       V
}

func (c *cached[K, V]) get(k K, gen uint64) (v V, ok bool) {
	c.mu.RLock()
	e, ok := c.m[k]
	c.mu.RUnlock()
	if !ok || e.gen != gen || time.Now().After(e.expires) {
		return v, false
	}
	return e.v, true
}

// put keeps v, read in generation gen, and takes out what is no longer good.
func (c *cached[K, V]) put(k K, gen uint64, ttl time.Duration, v V) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[K]cachedValue[V]{}
	}
	if now.After(c.sweep) {
		for k, e := range c.m {
			if e.gen != gen || now.After(e.expires) {
				delete(c.m, k)
			}
		}
		c.sweep = now.Add(ttl / 4)
	}
	c.m[k] = cachedValue[V]{gen: gen, expires: now.Add(ttl), v: v}
}

// lineRights reads what decides which streams line userID sees.
func (s *Store) lineRights(ctx context.Context, userID int64) (r lineRights, err error) {
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND adult_mode = 'hide'),
		ARRAY(SELECT bouquet_id FROM line_bouquets WHERE user_id = $1 ORDER BY bouquet_id)`, userID).Scan(&r.hideAdult, &r.bouquets)
	return r, err
}
