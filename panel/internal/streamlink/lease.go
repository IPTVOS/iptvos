package streamlink

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
)

// RedisLease is seed.Lease on the panel's Redis: one key per channel holds
// "<token> <holder>" with the TTL (30 s), and a counter per channel (no TTL)
// gives the fencing tokens, so a token never goes back, also not after the
// panel restarts. Every operation is one Lua script (atomic).
type RedisLease struct {
	R      redis.Cmdable
	TTL    time.Duration // 30 s
	Prefix string        // "engine:lease:"
}

// NewRedisLease returns the lease on client with the default TTL.
func NewRedisLease(client redis.Cmdable) *RedisLease { return &RedisLease{R: client} }

func (l *RedisLease) ttl() time.Duration {
	if l.TTL <= 0 {
		return 30 * time.Second
	}
	return l.TTL
}

func (l *RedisLease) keys(ch string) []string {
	p := l.Prefix
	if p == "" {
		p = "engine:lease:"
	}
	return []string{p + ch, p + ch + ":token"}
}

// KEYS[1] the lease, KEYS[2] the token counter; ARGV[1] the holder, ARGV[2]
// the TTL in ms. Returns the token, or -1 when another holder is live.
var acquireScript = redis.NewScript(`
local cur = redis.call('GET', KEYS[1])
if cur then
	local sp = string.find(cur, ' ', 1, true)
	if string.sub(cur, sp + 1) ~= ARGV[1] then return -1 end
	redis.call('PEXPIRE', KEYS[1], ARGV[2])
	return tonumber(string.sub(cur, 1, sp - 1))
end
local tok = redis.call('INCR', KEYS[2])
redis.call('SET', KEYS[1], tok .. ' ' .. ARGV[1], 'PX', ARGV[2])
return tok`)

// KEYS[1] the lease; ARGV[1] "<token> <holder>", ARGV[2] the TTL in ms.
// Returns 1 when renewed, 0 when lost.
var renewScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
	redis.call('PEXPIRE', KEYS[1], ARGV[2])
	return 1
end
return 0`)

// KEYS[1] the lease; ARGV[1] "<token> <holder>".
var releaseScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then redis.call('DEL', KEYS[1]) end
return 0`)

func grantValue(g seed.Grant) string { return strconv.FormatUint(g.Token, 10) + " " + g.Holder }

// Acquire implements seed.Lease.
func (l *RedisLease) Acquire(ctx context.Context, ch, holder string) (seed.Grant, error) {
	ttl := l.ttl()
	now := time.Now()
	n, err := acquireScript.Run(ctx, l.R, l.keys(ch), holder, ttl.Milliseconds()).Int64()
	if err != nil {
		return seed.Grant{}, err
	}
	if n < 0 {
		return seed.Grant{}, seed.ErrHeld
	}
	return seed.Grant{Channel: ch, Holder: holder, Token: uint64(n), Expires: now.Add(ttl)}, nil
}

// Renew implements seed.Lease.
func (l *RedisLease) Renew(ctx context.Context, g seed.Grant) (seed.Grant, error) {
	ttl := l.ttl()
	now := time.Now()
	n, err := renewScript.Run(ctx, l.R, l.keys(g.Channel)[:1], grantValue(g), ttl.Milliseconds()).Int64()
	if err != nil {
		return seed.Grant{}, err
	}
	if n != 1 {
		return seed.Grant{}, seed.ErrLost
	}
	g.Expires = now.Add(ttl)
	return g, nil
}

// Release implements seed.Lease.
func (l *RedisLease) Release(ctx context.Context, g seed.Grant) error {
	err := releaseScript.Run(ctx, l.R, l.keys(g.Channel)[:1], grantValue(g)).Err()
	if errors.Is(err, redis.Nil) {
		return nil
	}
	return err
}

// Check implements seed.Lease.
func (l *RedisLease) Check(ctx context.Context, ch string, token uint64) error {
	cur, err := l.R.Get(ctx, l.keys(ch)[0]).Result()
	if errors.Is(err, redis.Nil) {
		return seed.ErrStale
	}
	if err != nil {
		return err
	}
	if tok, _, ok := strings.Cut(cur, " "); !ok || tok != strconv.FormatUint(token, 10) {
		return seed.ErrStale
	}
	return nil
}

var _ seed.Lease = (*RedisLease)(nil)
