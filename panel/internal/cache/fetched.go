package cache

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// What the lines fetched of the library's titles (package restream: a line
// that copies the library). One hash per line, five fields per title:
//
//	lf:<line>   <title>    bytes sent
//	            <title>:s  the title's size
//	            <title>:f  first fetched (unix seconds)
//	            <title>:l  last fetched
//	            <title>:p  which of the 64 parts of its file went out (a bit each)
//
// A title is "m<movie>" or "e<episode>". The hash is gone a day after the
// line's last fetch; reading it drops the titles older than asked for. It
// holds at most fetchedTitles titles: a line that touches more in a day is
// not counted beyond them. Only the panel's one process writes it, so the
// parts are read, joined and written back without a lock.

const (
	fetchedTTL    = 25 * time.Hour
	fetchedTitles = 512
)

func fetchedKey(line int64) string { return "lf:" + strconv.FormatInt(line, 10) }

// Fetched is what a line was sent of a title.
type Fetched struct {
	Line  int64
	Title string
	Bytes int64  // AddFetched: since the last call
	Size  int64  // 0: not known
	Parts uint64 // the parts of the file that went out (uplink.FileParts); AddFetched joins them
	First time.Time
	Last  time.Time
}

// AddFetched adds to what the lines fetched.
func (c *Cache) AddFetched(ctx context.Context, list []Fetched) error {
	if len(list) == 0 {
		return nil
	}
	// what is there of these titles, and how many titles each line has
	type have struct {
		n    *redis.IntCmd
		vals *redis.SliceCmd
	}
	byLine := map[int64][]Fetched{}
	for _, f := range list {
		byLine[f.Line] = append(byLine[f.Line], f)
	}
	p := c.rdb.Pipeline()
	old := make(map[int64]have, len(byLine))
	for line, fs := range byLine {
		fields := make([]string, 0, 2*len(fs))
		for _, f := range fs {
			fields = append(fields, f.Title+":f", f.Title+":p")
		}
		old[line] = have{p.HLen(ctx, fetchedKey(line)), p.HMGet(ctx, fetchedKey(line), fields...)}
	}
	if _, err := p.Exec(ctx); err != nil {
		return err
	}
	p = c.rdb.Pipeline()
	for line, fs := range byLine {
		k, h := fetchedKey(line), old[line]
		titles := int(h.n.Val()+4) / 5
		vals := h.vals.Val()
		for i, f := range fs {
			known := vals[2*i] != nil
			if !known {
				if titles >= fetchedTitles {
					continue
				}
				titles++
			}
			parts := f.Parts
			if s, ok := vals[2*i+1].(string); ok {
				n, _ := strconv.ParseUint(s, 10, 64)
				parts |= n
			}
			p.HIncrBy(ctx, k, f.Title, f.Bytes)
			if f.Size > 0 {
				p.HSet(ctx, k, f.Title+":s", f.Size)
			}
			p.HSetNX(ctx, k, f.Title+":f", f.First.Unix())
			p.HSet(ctx, k, f.Title+":l", f.Last.Unix(), f.Title+":p", strconv.FormatUint(parts, 10))
		}
		p.Expire(ctx, k, fetchedTTL)
	}
	_, err := p.Exec(ctx)
	return err
}

// FetchedSince returns what each of the lines fetched of the titles it
// started on since a time; older titles are forgotten.
func (c *Cache) FetchedSince(ctx context.Context, lines []int64, since time.Time) (map[int64][]Fetched, error) {
	out := map[int64][]Fetched{}
	if len(lines) == 0 {
		return out, nil
	}
	p := c.rdb.Pipeline()
	cmds := make(map[int64]interface{ Val() map[string]string }, len(lines))
	for _, l := range lines {
		cmds[l] = p.HGetAll(ctx, fetchedKey(l))
	}
	if _, err := p.Exec(ctx); err != nil {
		return nil, err
	}
	drop := c.rdb.Pipeline()
	for line, cmd := range cmds {
		m := cmd.Val()
		for field, v := range m {
			if strings.Contains(field, ":") {
				continue
			}
			num := func(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }
			parts, _ := strconv.ParseUint(m[field+":p"], 10, 64)
			f := Fetched{Line: line, Title: field, Bytes: num(v), Size: num(m[field+":s"]), Parts: parts,
				First: time.Unix(num(m[field+":f"]), 0), Last: time.Unix(num(m[field+":l"]), 0)}
			if f.First.Before(since) {
				drop.HDel(ctx, fetchedKey(line), field, field+":s", field+":f", field+":l", field+":p")
				continue
			}
			out[line] = append(out[line], f)
		}
	}
	if drop.Len() > 0 {
		_, _ = drop.Exec(ctx)
	}
	return out, nil
}
