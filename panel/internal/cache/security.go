package cache

import (
	"context"
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"sort"
	"strings"
	"time"
)

// Temporary IP bans (brute-force protection of the player API / playlists).

func banKey(ip string) string { return "ban:" + ip }

func (c *Cache) BanIP(ctx context.Context, ip, reason string, d time.Duration) error {
	return c.rdb.Set(ctx, banKey(ip), reason, d).Err()
}

func (c *Cache) IPBanned(ctx context.Context, ip string) bool {
	n, err := c.rdb.Exists(ctx, banKey(ip)).Result()
	return err == nil && n > 0
}

// BanTTL returns how long an IP stays banned (false = not banned).
func (c *Cache) BanTTL(ctx context.Context, ip string) (time.Duration, bool) {
	ttl, err := c.rdb.TTL(ctx, banKey(ip)).Result()
	if err != nil || ttl <= 0 {
		return 0, false
	}
	return ttl, true
}

func (c *Cache) UnbanIP(ctx context.Context, ip string) error {
	return c.rdb.Del(ctx, banKey(ip), "bf:"+clientip.RateKey(ip), "bfstb:"+clientip.RateKey(ip)).Err()
}

type Ban struct {
	IP        string `json:"ip"`
	Reason    string `json:"reason"`
	ExpiresIn int    `json:"expires_in"` // seconds
}

// Bans lists the active bans (newest expiry first).
func (c *Cache) Bans(ctx context.Context) ([]Ban, error) {
	out := []Ban{}
	iter := c.rdb.Scan(ctx, 0, "ban:*", 500).Iterator()
	for iter.Next(ctx) {
		k := iter.Val()
		reason, _ := c.rdb.Get(ctx, k).Result()
		ttl, _ := c.rdb.TTL(ctx, k).Result()
		out = append(out, Ban{IP: strings.TrimPrefix(k, "ban:"), Reason: reason, ExpiresIn: int(ttl.Seconds())})
		if len(out) >= 1000 {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ExpiresIn > out[j].ExpiresIn })
	return out, iter.Err()
}
