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
// panel restarts. Every operation is one Lua script (atomic), which takes many
// channels at once: a panel with tens of thousands of them renews every one
// every ten seconds.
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

// leaseBatch is a seed.Lease that takes many channels at once. The results
// are in the order of the grants, each with its own error (seed.ErrHeld,
// seed.ErrLost). Acquire reads Channel and Holder of a grant.
type leaseBatch interface {
	AcquireMany(ctx context.Context, gs []seed.Grant) ([]seed.Grant, []error)
	RenewMany(ctx context.Context, gs []seed.Grant) ([]seed.Grant, []error)
	ReleaseMany(ctx context.Context, gs []seed.Grant) []error
}

// The scripts take a batch of leases each. Per lease i KEYS[2i-1] is the
// lease and KEYS[2i] its token counter, ARGV[i+1] the holder or the grant's
// "<token> <holder>"; ARGV[1] is the TTL in ms. They return a number per
// lease: the token, or -1 when another holder is live (acquire); 1 when
// renewed, 0 when lost (renew).
var acquireScript = redis.NewScript(`
local out = {}
for i = 1, #KEYS / 2 do
	local key, holder = KEYS[2 * i - 1], ARGV[i + 1]
	local cur = redis.call('GET', key)
	if cur then
		local sp = string.find(cur, ' ', 1, true)
		if string.sub(cur, sp + 1) ~= holder then
			out[i] = -1
		else
			redis.call('PEXPIRE', key, ARGV[1])
			out[i] = tonumber(string.sub(cur, 1, sp - 1))
		end
	else
		local tok = redis.call('INCR', KEYS[2 * i])
		redis.call('SET', key, tok .. ' ' .. holder, 'PX', ARGV[1])
		out[i] = tok
	end
end
return out`)

var renewScript = redis.NewScript(`
local out = {}
for i = 1, #KEYS / 2 do
	out[i] = 0
	if redis.call('GET', KEYS[2 * i - 1]) == ARGV[i + 1] then
		redis.call('PEXPIRE', KEYS[2 * i - 1], ARGV[1])
		out[i] = 1
	end
end
return out`)

var releaseScript = redis.NewScript(`
local out = {}
for i = 1, #KEYS / 2 do
	out[i] = 0
	if redis.call('GET', KEYS[2 * i - 1]) == ARGV[i + 1] then out[i] = redis.call('DEL', KEYS[2 * i - 1]) end
end
return out`)

func grantValue(g seed.Grant) string { return strconv.FormatUint(g.Token, 10) + " " + g.Holder }

// leaseChunk is how many leases one script call takes: few enough that it
// does not hold up the panel's other Redis commands.
const leaseChunk = 500

// run calls script for gs in chunks and hands each lease's number to set.
// When Redis fails, the rest is not tried: every one left gets the error.
func (l *RedisLease) run(ctx context.Context, script *redis.Script, gs []seed.Grant, arg func(seed.Grant) string, set func(i int, n int64), errs []error) {
	for from := 0; from < len(gs); from += leaseChunk {
		part := gs[from:min(from+leaseChunk, len(gs))]
		keys, args := make([]string, 0, 2*len(part)), make([]any, 1, 1+len(part))
		args[0] = l.ttl().Milliseconds()
		for _, g := range part {
			keys = append(keys, l.keys(g.Channel)...)
			args = append(args, arg(g))
		}
		ns, err := script.Run(ctx, l.R, keys, args...).Int64Slice()
		if err == nil && len(ns) != len(part) {
			err = errors.New("unexpected answer to a lease script")
		}
		if err != nil {
			for i := from; i < len(gs); i++ {
				errs[i] = err
			}
			return
		}
		for i, n := range ns {
			set(from+i, n)
		}
	}
}

// AcquireMany implements leaseBatch.
func (l *RedisLease) AcquireMany(ctx context.Context, gs []seed.Grant) ([]seed.Grant, []error) {
	out, errs, expires := make([]seed.Grant, len(gs)), make([]error, len(gs)), time.Now().Add(l.ttl())
	l.run(ctx, acquireScript, gs, func(g seed.Grant) string { return g.Holder }, func(i int, n int64) {
		if n < 0 {
			errs[i] = seed.ErrHeld
			return
		}
		out[i] = seed.Grant{Channel: gs[i].Channel, Holder: gs[i].Holder, Token: uint64(n), Expires: expires}
	}, errs)
	return out, errs
}

// RenewMany implements leaseBatch.
func (l *RedisLease) RenewMany(ctx context.Context, gs []seed.Grant) ([]seed.Grant, []error) {
	out, errs, expires := make([]seed.Grant, len(gs)), make([]error, len(gs)), time.Now().Add(l.ttl())
	l.run(ctx, renewScript, gs, grantValue, func(i int, n int64) {
		if n != 1 {
			errs[i] = seed.ErrLost
			return
		}
		out[i] = gs[i]
		out[i].Expires = expires
	}, errs)
	return out, errs
}

// ReleaseMany implements leaseBatch.
func (l *RedisLease) ReleaseMany(ctx context.Context, gs []seed.Grant) []error {
	errs := make([]error, len(gs))
	l.run(ctx, releaseScript, gs, grantValue, func(int, int64) {}, errs)
	return errs
}

// Acquire implements seed.Lease.
func (l *RedisLease) Acquire(ctx context.Context, ch, holder string) (seed.Grant, error) {
	gs, errs := l.AcquireMany(ctx, []seed.Grant{{Channel: ch, Holder: holder}})
	return gs[0], errs[0]
}

// Renew implements seed.Lease.
func (l *RedisLease) Renew(ctx context.Context, g seed.Grant) (seed.Grant, error) {
	gs, errs := l.RenewMany(ctx, []seed.Grant{g})
	return gs[0], errs[0]
}

// Release implements seed.Lease.
func (l *RedisLease) Release(ctx context.Context, g seed.Grant) error {
	return l.ReleaseMany(ctx, []seed.Grant{g})[0]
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

var _ interface {
	seed.Lease
	leaseBatch
} = (*RedisLease)(nil)

// oneByOne is the batch of a lease that has none (seed.MemLease).
type oneByOne struct{ seed.Lease }

func (l oneByOne) AcquireMany(ctx context.Context, gs []seed.Grant) ([]seed.Grant, []error) {
	out, errs := make([]seed.Grant, len(gs)), make([]error, len(gs))
	for i, g := range gs {
		out[i], errs[i] = l.Acquire(ctx, g.Channel, g.Holder)
	}
	return out, errs
}

func (l oneByOne) RenewMany(ctx context.Context, gs []seed.Grant) ([]seed.Grant, []error) {
	out, errs := make([]seed.Grant, len(gs)), make([]error, len(gs))
	for i, g := range gs {
		out[i], errs[i] = l.Renew(ctx, g)
	}
	return out, errs
}

func (l oneByOne) ReleaseMany(ctx context.Context, gs []seed.Grant) []error {
	errs := make([]error, len(gs))
	for i, g := range gs {
		errs[i] = l.Release(ctx, g)
	}
	return errs
}

func batchOf(l seed.Lease) leaseBatch {
	if b, ok := l.(leaseBatch); ok {
		return b
	}
	return oneByOne{l}
}
