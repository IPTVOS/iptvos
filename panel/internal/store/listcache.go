package store

import (
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// listCache keeps each user's visible stream list in process memory for a
// short TTL. Players fetch full channel lists constantly (every app start,
// every category switch), and without this every request is a DB query.
// Any stream mutation bumps the generation, which invalidates all entries at
// once. Bouquet changes are picked up within the TTL.
type listCache struct {
	ttl time.Duration
	gen atomic.Uint64
	mu  sync.RWMutex
	m   map[string]listEntry
}

type listEntry struct {
	gen     uint64
	expires time.Time
	streams []Stream
}

const maxListEntries = 50000

func newListCache(ttl time.Duration) *listCache {
	return &listCache{ttl: ttl, m: map[string]listEntry{}}
}

func listKey(userID int64, streamType string) string {
	return strconv.FormatInt(userID, 10) + ":" + streamType
}

func (c *listCache) get(userID int64, streamType string) ([]Stream, bool) {
	c.mu.RLock()
	e, ok := c.m[listKey(userID, streamType)]
	c.mu.RUnlock()
	if !ok || e.gen != c.gen.Load() || time.Now().After(e.expires) {
		return nil, false
	}
	return e.streams, true
}

func (c *listCache) put(userID int64, streamType string, gen uint64, streams []Stream) {
	c.mu.Lock()
	if len(c.m) >= maxListEntries {
		c.m = map[string]listEntry{} // crude bound; entries are cheap to rebuild
	}
	c.m[listKey(userID, streamType)] = listEntry{gen: gen, expires: time.Now().Add(c.ttl), streams: streams}
	c.mu.Unlock()
}

func (c *listCache) invalidate() { c.gen.Add(1) }
