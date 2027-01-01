package cache

import (
	"context"
	"strconv"
	"time"
)

// Uses of something per day (UTC), so the operator sees whether anybody still
// needs it. The days are kept a little longer than they are shown; a cache
// that was emptied starts at nothing.

const usageKept = 32 * 24 * time.Hour

func usageKey(name string, day time.Time) string {
	return "use:" + name + ":" + day.UTC().Format("20060102")
}

// CountUse counts one use of name now.
func (c *Cache) CountUse(ctx context.Context, name string, now time.Time) {
	_, _ = c.Hit(ctx, usageKey(name, now), usageKept)
}

// Uses is how often name was used in the last days days, today included.
func (c *Cache) Uses(ctx context.Context, name string, days int, now time.Time) (int64, error) {
	keys := make([]string, days)
	for i := range keys {
		keys[i] = usageKey(name, now.AddDate(0, 0, -i))
	}
	vals, err := c.rdb.MGet(ctx, keys...).Result()
	if err != nil {
		return 0, err
	}
	var sum int64
	for _, v := range vals {
		if s, ok := v.(string); ok {
			n, _ := strconv.ParseInt(s, 10, 64)
			sum += n
		}
	}
	return sum, nil
}
