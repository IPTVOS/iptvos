package cache

import (
	"context"
	"encoding/json"
	"strconv"
	"time"
)

// Why a line was refused lately (support: "why does it not play?"). The
// last 20 refusals per line, kept a week; the same reason counts once a minute.

type Denial struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
	IP     string    `json:"ip,omitempty"`
}

const (
	denialKeep = 20
	denialTTL  = 7 * 24 * time.Hour
)

func denialKey(id int64) string { return "deny:" + strconv.FormatInt(id, 10) }

// RecordDenial remembers a refusal of a line.
func (c *Cache) RecordDenial(ctx context.Context, userID int64, reason, ip string) {
	if c == nil || userID == 0 {
		return
	}
	once := "deny:once:" + strconv.FormatInt(userID, 10) + ":" + reason + ":" + ip
	if ok, err := c.rdb.SetNX(ctx, once, "1", time.Minute).Result(); err != nil || !ok {
		return
	}
	b, _ := json.Marshal(Denial{At: time.Now().UTC(), Reason: reason, IP: ip})
	pipe := c.rdb.TxPipeline()
	pipe.LPush(ctx, denialKey(userID), b)
	pipe.LTrim(ctx, denialKey(userID), 0, denialKeep-1)
	pipe.Expire(ctx, denialKey(userID), denialTTL)
	_, _ = pipe.Exec(ctx)
}

// Denials returns a line's recent refusals, newest first.
func (c *Cache) Denials(ctx context.Context, userID int64) []Denial {
	out := []Denial{}
	vals, err := c.rdb.LRange(ctx, denialKey(userID), 0, denialKeep-1).Result()
	if err != nil {
		return out
	}
	for _, v := range vals {
		var d Denial
		if json.Unmarshal([]byte(v), &d) == nil {
			out = append(out, d)
		}
	}
	return out
}
