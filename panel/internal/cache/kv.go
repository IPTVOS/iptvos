package cache

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// Generic short-lived key/value helpers used by admin auth (sessions,
// one-time tokens, rate limits). Keys are namespaced by the caller.

func (c *Cache) KVSet(ctx context.Context, key, val string, ttl time.Duration) error {
	return c.rdb.Set(ctx, key, val, ttl).Err()
}

// KVGet returns ("", false, nil) when the key does not exist.
func (c *Cache) KVGet(ctx context.Context, key string) (string, bool, error) {
	v, err := c.rdb.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	return v, err == nil, err
}

// KVTake reads and deletes a key atomically (one-time tokens).
func (c *Cache) KVTake(ctx context.Context, key string) (string, bool, error) {
	v, err := c.rdb.GetDel(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	return v, err == nil, err
}

func (c *Cache) KVDel(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	return c.rdb.Del(ctx, keys...).Err()
}

func (c *Cache) KVExpire(ctx context.Context, key string, ttl time.Duration) error {
	return c.rdb.Expire(ctx, key, ttl).Err()
}

// KVTTL is the time a key has left (0 when it does not exist or has none).
func (c *Cache) KVTTL(ctx context.Context, key string) time.Duration {
	d, err := c.rdb.TTL(ctx, key).Result()
	if err != nil || d < 0 {
		return 0
	}
	return d
}

func (c *Cache) SetAdd(ctx context.Context, key, member string, ttl time.Duration) error {
	pipe := c.rdb.TxPipeline()
	pipe.SAdd(ctx, key, member)
	pipe.Expire(ctx, key, ttl)
	_, err := pipe.Exec(ctx)
	return err
}

func (c *Cache) SetMembers(ctx context.Context, key string) ([]string, error) {
	return c.rdb.SMembers(ctx, key).Result()
}

func (c *Cache) SetRem(ctx context.Context, key string, members ...string) error {
	if len(members) == 0 {
		return nil
	}
	args := make([]any, len(members))
	for i, m := range members {
		args[i] = m
	}
	return c.rdb.SRem(ctx, key, args...).Err()
}

// Hit counts an attempt in a fixed window and returns the count so far.
func (c *Cache) Hit(ctx context.Context, key string, window time.Duration) (int64, error) {
	pipe := c.rdb.TxPipeline()
	incr := pipe.Incr(ctx, key)
	pipe.ExpireNX(ctx, key, window)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, err
	}
	return incr.Val(), nil
}

// HitLeft is Hit, and tells how long the window still lasts.
func (c *Cache) HitLeft(ctx context.Context, key string, window time.Duration) (n int64, left time.Duration, err error) {
	pipe := c.rdb.TxPipeline()
	incr := pipe.Incr(ctx, key)
	pipe.ExpireNX(ctx, key, window)
	ttl := pipe.PTTL(ctx, key)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, 0, err
	}
	return incr.Val(), min(max(ttl.Val(), 0), window), nil
}

// Unhit takes one attempt of Hit back.
func (c *Cache) Unhit(ctx context.Context, key string, window time.Duration) error {
	pipe := c.rdb.TxPipeline()
	pipe.Decr(ctx, key)
	pipe.ExpireNX(ctx, key, window) // the window ended in between: this one ends too
	_, err := pipe.Exec(ctx)
	return err
}

// FlushAccessCache drops cached stream entitlements (after bouquet changes).
func (c *Cache) FlushAccessCache(ctx context.Context) {
	iter := c.rdb.Scan(ctx, 0, "acl:*", 1000).Iterator()
	var keys []string
	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
		if len(keys) >= 500 {
			c.rdb.Unlink(ctx, keys...)
			keys = keys[:0]
		}
	}
	if len(keys) > 0 {
		c.rdb.Unlink(ctx, keys...)
	}
}

// KVGetMany returns the values of keys ("" for missing ones).
func (c *Cache) KVGetMany(ctx context.Context, keys ...string) ([]string, error) {
	vals, err := c.rdb.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, err
	}
	out := make([]string, len(vals))
	for i, v := range vals {
		if s, ok := v.(string); ok {
			out[i] = s
		}
	}
	return out, nil
}

// FlushUserAccess drops the cached stream access decisions of one line.
func (c *Cache) FlushUserAccess(ctx context.Context, userID int64) {
	iter := c.rdb.Scan(ctx, 0, "acl:"+strconv.FormatInt(userID, 10)+":*", 1000).Iterator()
	var keys []string
	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
	}
	if len(keys) > 0 {
		c.rdb.Unlink(ctx, keys...)
	}
}

// KVSetNX sets key only when it does not exist; true when it was set.
func (c *Cache) KVSetNX(ctx context.Context, key, val string, ttl time.Duration) (bool, error) {
	return c.rdb.SetNX(ctx, key, val, ttl).Result()
}

// HashIncr adds n to a field of a hash and keeps the hash for ttl (counters).
func (c *Cache) HashIncr(ctx context.Context, key, field string, n int64, ttl time.Duration) {
	pipe := c.rdb.TxPipeline()
	pipe.HIncrBy(ctx, key, field, n)
	pipe.Expire(ctx, key, ttl)
	_, _ = pipe.Exec(ctx)
}

// HashSetNX sets a field that is not there yet (false: it is) and lets the
// hash live for ttl from now.
func (c *Cache) HashSetNX(ctx context.Context, key, field, val string, ttl time.Duration) (bool, error) {
	pipe := c.rdb.TxPipeline()
	set := pipe.HSetNX(ctx, key, field, val)
	pipe.Expire(ctx, key, ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, err
	}
	return set.Val(), nil
}

// HashGet returns ("", false, nil) when the field does not exist.
func (c *Cache) HashGet(ctx context.Context, key, field string) (string, bool, error) {
	v, err := c.rdb.HGet(ctx, key, field).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	return v, err == nil, err
}

// HashGetAll returns the fields of a hash (empty when missing).
func (c *Cache) HashGetAll(ctx context.Context, key string) map[string]string {
	m, err := c.rdb.HGetAll(ctx, key).Result()
	if err != nil {
		return map[string]string{}
	}
	return m
}
