// Package cache implements the Redis-backed hot path: user lookups,
// credential verification results, stream tokens, access decisions and
// concurrent-connection tracking.
package cache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

type Options struct {
	Addr       string
	Password   string
	DB         int
	TokenTTL   time.Duration
	UserTTL    time.Duration
	ConnWindow time.Duration
}

type Cache struct {
	rdb        *redis.Client
	tokenTTL   atomic.Int64 // time.Duration; changeable at runtime (Settings)
	userTTL    time.Duration
	connWindow time.Duration
}

func New(ctx context.Context, o Options) (*Cache, error) {
	rdb := redis.NewClient(&redis.Options{
		Addr:         o.Addr,
		Password:     o.Password,
		DB:           o.DB,
		PoolSize:     50,
		MinIdleConns: 5,
		DialTimeout:  3 * time.Second,
		ReadTimeout:  2 * time.Second,
		WriteTimeout: 2 * time.Second,
	})
	var err error
	for i := 0; i < 30; i++ {
		if err = rdb.Ping(ctx).Err(); err == nil {
			c := &Cache{rdb: rdb, userTTL: o.UserTTL, connWindow: o.ConnWindow}
			c.SetTokenTTL(o.TokenTTL)
			return c, nil
		}
		time.Sleep(time.Second)
	}
	rdb.Close()
	return nil, err
}

func (c *Cache) Ping(ctx context.Context) error { return c.rdb.Ping(ctx).Err() }

// Redis is the client (the stream engine keeps its source leases there).
func (c *Cache) Redis() *redis.Client { return c.rdb }

// SetTokenTTL changes the lifetime of newly issued / refreshed stream tokens.
func (c *Cache) SetTokenTTL(d time.Duration) {
	if d > 0 {
		c.tokenTTL.Store(int64(d))
	}
}

func (c *Cache) ttl() time.Duration { return time.Duration(c.tokenTTL.Load()) }
func (c *Cache) Close() error       { return c.rdb.Close() }

// ---- users ---------------------------------------------------------------

func userNameKey(name string) string { return "user:n:" + name }
func userIDKey(id int64) string      { return "user:i:" + strconv.FormatInt(id, 10) }

func (c *Cache) getUser(ctx context.Context, key string) (*store.User, error) {
	data, err := c.rdb.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var u store.User
	if err := json.Unmarshal(data, &u); err != nil {
		return nil, nil // treat corrupt entries as a miss
	}
	return &u, nil
}

// UserByName / UserByID return (nil, nil) on a cache miss.
func (c *Cache) UserByName(ctx context.Context, name string) (*store.User, error) {
	return c.getUser(ctx, userNameKey(name))
}

func (c *Cache) UserByID(ctx context.Context, id int64) (*store.User, error) {
	return c.getUser(ctx, userIDKey(id))
}

func (c *Cache) PutUser(ctx context.Context, u *store.User) error {
	data, err := json.Marshal(u)
	if err != nil {
		return err
	}
	pipe := c.rdb.Pipeline()
	pipe.Set(ctx, userNameKey(u.Username), data, c.userTTL)
	pipe.Set(ctx, userIDKey(u.ID), data, c.userTTL)
	_, err = pipe.Exec(ctx)
	return err
}

// DropUser removes only the cached profile so the next lookup reloads it.
func (c *Cache) DropUser(ctx context.Context, u *store.User) error {
	return c.rdb.Del(ctx, userNameKey(u.Username), userIDKey(u.ID)).Err()
}

// InvalidateUser drops cached profile, tokens and connection state.
func (c *Cache) InvalidateUser(ctx context.Context, u *store.User) error {
	keys := []string{userNameKey(u.Username), userIDKey(u.ID), connKey(u.ID)}
	// the unbound token plus every IP-bound one (utok:<id>:<ip>)
	tokKeys := []string{userTokenKey(u.ID, "")}
	iter := c.rdb.Scan(ctx, 0, userTokenKey(u.ID, "*"), 200).Iterator()
	for iter.Next(ctx) {
		tokKeys = append(tokKeys, iter.Val())
	}
	for _, k := range tokKeys {
		if tok, err := c.rdb.Get(ctx, k).Result(); err == nil {
			keys = append(keys, tokenKey(tok), k)
		}
	}
	return c.rdb.Del(ctx, keys...).Err()
}

// ---- credential verification ----------------------------------------------
// bcrypt is deliberately slow; players send credentials on every request, so
// a successful verification is remembered by fingerprint for a short time.

func (c *Cache) CredVerified(ctx context.Context, fingerprint string) bool {
	n, err := c.rdb.Exists(ctx, "cred:"+fingerprint).Result()
	return err == nil && n == 1
}

func (c *Cache) MarkCredVerified(ctx context.Context, fingerprint string) error {
	return c.rdb.Set(ctx, "cred:"+fingerprint, "1", 5*c.userTTL).Err()
}

// ---- stream tokens -------------------------------------------------------

func tokenKey(tok string) string { return "tok:" + tok }
func userTokenKey(id int64, ip string) string {
	k := "utok:" + strconv.FormatInt(id, 10)
	if ip != "" {
		k += ":" + ip
	}
	return k
}

// IssueToken returns the user's current stream token (refreshing its TTL) or
// mints a new one. One token per user keeps playlists stable across refreshes.
// With bindIP set, the token is per (user, IP) and only valid from that IP.
func (c *Cache) IssueToken(ctx context.Context, userID int64, bindIP string) (string, error) {
	ttl := c.ttl()
	if tok, err := c.rdb.Get(ctx, userTokenKey(userID, bindIP)).Result(); err == nil {
		if ok, _ := c.rdb.Expire(ctx, tokenKey(tok), ttl).Result(); ok {
			c.rdb.Expire(ctx, userTokenKey(userID, bindIP), ttl)
			return tok, nil
		}
	}
	buf := make([]byte, 20)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(buf)
	pipe := c.rdb.TxPipeline()
	val := strconv.FormatInt(userID, 10)
	if bindIP != "" {
		val += "|" + bindIP
	}
	pipe.Set(ctx, tokenKey(tok), val, ttl)
	pipe.Set(ctx, userTokenKey(userID, bindIP), tok, ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return "", err
	}
	return tok, nil
}

// ResolveToken returns the user ID bound to tok, or ok=false if unknown/expired.
func (c *Cache) ResolveToken(ctx context.Context, tok string) (int64, bool, error) {
	id, _, ok, err := c.ResolveTokenIP(ctx, tok)
	return id, ok, err
}

// ResolveTokenIP also returns the IP the token is bound to ("" = any IP).
func (c *Cache) ResolveTokenIP(ctx context.Context, tok string) (int64, string, bool, error) {
	if tok == "" || len(tok) > 128 {
		return 0, "", false, nil
	}
	v, err := c.rdb.Get(ctx, tokenKey(tok)).Result()
	if errors.Is(err, redis.Nil) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	idStr, ip, _ := strings.Cut(v, "|")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return 0, "", false, nil
	}
	return id, ip, true, nil
}

// ---- stream access decisions -----------------------------------------------

func accessKey(userID int64, slug string) string {
	return "acl:" + strconv.FormatInt(userID, 10) + ":" + slug
}

// Access returns (allowed, cached).
func (c *Cache) Access(ctx context.Context, userID int64, slug string) (bool, bool) {
	v, err := c.rdb.Get(ctx, accessKey(userID, slug)).Result()
	if err != nil {
		return false, false
	}
	return v == "1", true
}

func (c *Cache) PutAccess(ctx context.Context, userID int64, slug string, allowed bool) {
	v := "0"
	if allowed {
		v = "1"
	}
	c.rdb.Set(ctx, accessKey(userID, slug), v, c.userTTL)
}

// ---- connection tracking -------------------------------------------------
// A connection is a streaming-server session. Each user has a sorted set
// "conn:<id>" whose members are "<sessionID>|<clientIP>" scored by the last
// time the session was seen alive. The auth hook adds sessions (enforcing
// max_connections) and the session monitor refreshes live ones; members not
// refreshed within the window age out. Check-and-add runs atomically in Lua.

func connKey(userID int64) string { return "conn:" + strconv.FormatInt(userID, 10) }

// ARGV: now, window, member, max, "|<ip>" suffix.
// Returns {"1", replaced...} when allowed or {"0"} when the limit is reached.
// At the limit, the oldest sessions from the same IP are replaced first, so a
// device that switches channels is never locked out by its own old session.
var addConnScript = redis.NewScript(`
local key    = KEYS[1]
local now    = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
local member = ARGV[3]
local max    = tonumber(ARGV[4])
local suffix = ARGV[5]
redis.call('ZREMRANGEBYSCORE', key, '-inf', now - window)
local res = {'1'}
if not redis.call('ZSCORE', key, member) and max > 0 then
  local members = redis.call('ZRANGE', key, 0, -1)
  local n = #members
  for _, m in ipairs(members) do
    if n < max then break end
    if suffix == '*' or string.sub(m, -#suffix) == suffix then
      redis.call('ZREM', key, m)
      table.insert(res, m)
      n = n - 1
    end
  end
  if n >= max then
    return {'0'}
  end
end
redis.call('ZADD', key, now, member)
redis.call('PEXPIRE', key, window)
return res
`)

// AddConnection registers session sessionID from ip for the user. It returns
// whether it fits within maxConns (0 = unlimited) and the IDs of older
// sessions that were replaced and should be kicked: same-IP ones, or with
// anyIP the oldest from anywhere (a set-top box line has one screen, and
// portal apps probe a link from their servers before the TV plays it).
// Without replace (restream lines: many channels from one server) nothing
// is replaced: over the limit the new session is refused.
func (c *Cache) AddConnection(ctx context.Context, userID int64, sessionID, ip string, maxConns int, replace, anyIP bool) (bool, []string, error) {
	suffix := "|" + ip
	match := suffix
	if !replace {
		match = "|\x00" // matches no member
	} else if anyIP {
		match = "*"
	}
	res, err := addConnScript.Run(ctx, c.rdb, []string{connKey(userID)},
		time.Now().UnixMilli(), c.connWindow.Milliseconds(), sessionID+suffix, maxConns, match).StringSlice()
	if err != nil {
		return false, nil, err
	}
	if len(res) == 0 || res[0] != "1" {
		return false, nil, nil
	}
	var replaced []string
	for _, m := range res[1:] {
		if tag := VODTagOf(m); tag != "" {
			// a film or episode the device played before: it ends (its agent stops delivering)
			_ = c.EndVODSession(ctx, tag)
			continue
		}
		if i := strings.LastIndex(m, "|"); i >= 0 {
			m = m[:i]
		}
		replaced = append(replaced, m)
	}
	return true, replaced, nil
}

// RefreshConnection marks a live session as still active.
func (c *Cache) RefreshConnection(ctx context.Context, userID int64, member string) error {
	pipe := c.rdb.Pipeline()
	pipe.ZAdd(ctx, connKey(userID), redis.Z{Score: float64(time.Now().UnixMilli()), Member: member})
	pipe.PExpire(ctx, connKey(userID), c.connWindow)
	_, err := pipe.Exec(ctx)
	return err
}

// ConnectionsElsewhere counts the user's live sessions from other IPs than
// ip (sessions from ip itself are replaced by a new one, never refused).
func (c *Cache) ConnectionsElsewhere(ctx context.Context, userID int64, ip string) (int, error) {
	min := strconv.FormatInt(time.Now().Add(-c.connWindow).UnixMilli(), 10)
	members, err := c.rdb.ZRangeByScore(ctx, connKey(userID), &redis.ZRangeBy{Min: min, Max: "+inf"}).Result()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, m := range members {
		if !strings.HasSuffix(m, "|"+ip) {
			n++
		}
	}
	return n, nil
}

func (c *Cache) ActiveConnections(ctx context.Context, userID int64) (int, error) {
	min := strconv.FormatInt(time.Now().Add(-c.connWindow).UnixMilli(), 10)
	n, err := c.rdb.ZCount(ctx, connKey(userID), min, "+inf").Result()
	return int(n), err
}

// AllActiveConnections returns live viewer counts for every user that has any.
func (c *Cache) AllActiveConnections(ctx context.Context) (map[int64]int, error) {
	out := map[int64]int{}
	min := strconv.FormatInt(time.Now().Add(-c.connWindow).UnixMilli(), 10)
	var cursor uint64
	for {
		keys, next, err := c.rdb.Scan(ctx, cursor, "conn:*", 500).Result()
		if err != nil {
			return nil, err
		}
		counts := map[int64]*redis.IntCmd{}
		if _, err := c.rdb.Pipelined(ctx, func(p redis.Pipeliner) error { // one round trip for all of them
			for _, key := range keys {
				if id, err := strconv.ParseInt(strings.TrimPrefix(key, "conn:"), 10, 64); err == nil {
					counts[id] = p.ZCount(ctx, key, min, "+inf")
				}
			}
			return nil
		}); err != nil {
			return nil, err
		}
		for id, n := range counts {
			if n.Val() > 0 {
				out[id] = int(n.Val())
			}
		}
		if cursor = next; cursor == 0 {
			return out, nil
		}
	}
}

// RemoveConnection drops a session from the user's connection set (on kick).
func (c *Cache) RemoveConnection(ctx context.Context, userID int64, member string) error {
	return c.rdb.ZRem(ctx, connKey(userID), member).Err()
}

// RedisInfo: the cache server's state for Settings › System.
type RedisInfo struct {
	Version    string `json:"version"`
	UsedMemory int64  `json:"used_memory"`
	Keys       int64  `json:"keys"`
	UptimeSec  int64  `json:"uptime_sec"`
}

func (c *Cache) Info(ctx context.Context) (*RedisInfo, error) {
	raw, err := c.rdb.Info(ctx, "server", "memory").Result()
	if err != nil {
		return nil, err
	}
	out := &RedisInfo{}
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		switch k {
		case "redis_version":
			out.Version = v
		case "used_memory":
			out.UsedMemory, _ = strconv.ParseInt(v, 10, 64)
		case "uptime_in_seconds":
			out.UptimeSec, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	out.Keys, _ = c.rdb.DBSize(ctx).Result()
	return out, nil
}
