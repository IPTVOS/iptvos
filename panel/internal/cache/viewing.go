package cache

import (
	"context"
	"strconv"
	"time"
)

// Viewing statistics in Redis: unique viewers per channel / title and day
// (HyperLogLog, a few KB each however many viewers), watch minutes per
// line and day and per line, thing and day (restream detection).

const (
	uniqueTTL = 100 * 24 * time.Hour
	watchTTL  = 10 * 24 * time.Hour
	playTTL   = 3 * time.Hour
)

// UniqueKey is the key of a thing's viewers on a day ("s:<slug>" or "v:<item>", day YYYYMMDD).
func UniqueKey(thing, day string) string { return "hu:" + thing + ":" + day }

// AddViewers records viewers of things on a day.
func (c *Cache) AddViewers(ctx context.Context, day string, viewers map[string][]int64) error {
	if len(viewers) == 0 {
		return nil
	}
	p := c.rdb.Pipeline()
	for thing, uids := range viewers {
		if len(uids) == 0 {
			continue
		}
		vals := make([]any, len(uids))
		for i, u := range uids {
			vals[i] = u
		}
		k := UniqueKey(thing, day)
		p.PFAdd(ctx, k, vals...)
		p.Expire(ctx, k, uniqueTTL)
	}
	_, err := p.Exec(ctx)
	return err
}

// UniqueViewers counts the distinct viewers of each thing over the days.
func (c *Cache) UniqueViewers(ctx context.Context, things []string, days []string) (map[string]int64, error) {
	p := c.rdb.Pipeline()
	cmds := make(map[string]interface{ Val() int64 }, len(things))
	for _, t := range things {
		keys := make([]string, len(days))
		for i, d := range days {
			keys[i] = UniqueKey(t, d)
		}
		cmds[t] = p.PFCount(ctx, keys...)
	}
	if _, err := p.Exec(ctx); err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(things))
	for t, cmd := range cmds {
		out[t] = cmd.Val()
	}
	return out, nil
}

func watchKey(day string) string { return "wl:" + day }

func streamKey(day string, uid int64) string { return "wt:" + day + ":" + strconv.FormatInt(uid, 10) }

// AddWatchMinutes adds a minute of watching to each line on a day, and a
// minute to each thing the line plays (a channel "s:<slug>", a movie
// "v:<item>", an episode "e:<item>:<episode>"; restream detection).
func (c *Cache) AddWatchMinutes(ctx context.Context, day string, watching map[int64][]string) error {
	if len(watching) == 0 {
		return nil
	}
	p := c.rdb.Pipeline()
	k := watchKey(day)
	for u, things := range watching {
		p.HIncrBy(ctx, k, strconv.FormatInt(u, 10), 1)
		if len(things) == 0 {
			continue
		}
		// a thing played on two connections at once is one minute of it:
		// its minutes stay within the line's own
		sk := streamKey(day, u)
		seen := make(map[string]bool, len(things))
		for _, t := range things {
			if seen[t] {
				continue
			}
			seen[t] = true
			p.HIncrBy(ctx, sk, t, 1)
		}
		p.Expire(ctx, sk, watchTTL)
	}
	p.Expire(ctx, k, watchTTL)
	_, err := p.Exec(ctx)
	return err
}

// WatchMinutes returns the minutes each line watched on a day.
func (c *Cache) WatchMinutes(ctx context.Context, day string) (map[int64]int, error) {
	m, err := c.rdb.HGetAll(ctx, watchKey(day)).Result()
	if err != nil {
		return nil, err
	}
	out := make(map[int64]int, len(m))
	for k, v := range m {
		id, err1 := strconv.ParseInt(k, 10, 64)
		n, err2 := strconv.Atoi(v)
		if err1 == nil && err2 == nil {
			out[id] = n
		}
	}
	return out, nil
}

// StreamMinutes is the thing a line played longest on a day.
type StreamMinutes struct {
	Thing   string // as AddWatchMinutes records it
	Minutes int
}

// TopStreams returns, for each of the lines, the thing it played longest on a
// day (lines that played nothing are left out).
func (c *Cache) TopStreams(ctx context.Context, day string, uids []int64) (map[int64]StreamMinutes, error) {
	out := map[int64]StreamMinutes{}
	if len(uids) == 0 {
		return out, nil
	}
	p := c.rdb.Pipeline()
	cmds := make(map[int64]interface{ Val() map[string]string }, len(uids))
	for _, u := range uids {
		cmds[u] = p.HGetAll(ctx, streamKey(day, u))
	}
	if _, err := p.Exec(ctx); err != nil {
		return nil, err
	}
	for u, cmd := range cmds {
		var top StreamMinutes
		for t, v := range cmd.Val() {
			n, err := strconv.Atoi(v)
			if err != nil {
				continue
			}
			if n > top.Minutes || (n == top.Minutes && t < top.Thing) {
				top = StreamMinutes{t, n}
			}
		}
		if top.Minutes > 0 {
			out[u] = top
		}
	}
	return out, nil
}

// FirstPlay reports whether a line starts a title for the first time within
// a few hours (seeking players request the title again and again).
func (c *Cache) FirstPlay(ctx context.Context, uid, item int64) bool {
	ok, err := c.rdb.SetNX(ctx, "vp:"+strconv.FormatInt(uid, 10)+":"+strconv.FormatInt(item, 10), 1, playTTL).Result()
	return err == nil && ok
}
