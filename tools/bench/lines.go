package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
)

// line is one test line of the panel and its connection limit.
type line struct {
	user, pass string
	max        int
}

// linePool hands out lines so that no line goes over its limit: each line
// has max slots, a slot is a token in one queue, and a slot comes back only
// a cooldown after its play ended (the server keeps the session for 60 s
// after the last request, and the panel counts it). Waiting viewers take
// slots in order, without polling.
type linePool struct {
	lines []*line
	slots chan *line
}

// loadLines reads "user password [max-connections]" per line; # starts a
// comment. The default limit is 1.
func loadLines(path string) (*linePool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseLines(f)
}

func parseLines(r io.Reader) (*linePool, error) {
	p := &linePool{}
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		ln := strings.TrimSpace(sc.Text())
		if i := strings.IndexByte(ln, '#'); i >= 0 {
			ln = strings.TrimSpace(ln[:i])
		}
		if ln == "" {
			continue
		}
		f := strings.Fields(ln)
		if len(f) < 2 || len(f) > 3 {
			return nil, fmt.Errorf("lines file, line %d: want \"user password [max-connections]\"", n)
		}
		l := &line{user: f[0], pass: f[1], max: 1}
		if len(f) == 3 {
			m, err := strconv.Atoi(f[2])
			if err != nil || m < 1 || m > 10_000 {
				return nil, fmt.Errorf("lines file, line %d: bad connection limit", n)
			}
			l.max = m
		}
		p.lines = append(p.lines, l)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(p.lines) == 0 {
		return nil, errors.New("lines file: no lines")
	}
	p.slots = make(chan *line, p.capacity())
	// round robin over the lines: the first slot of every line, then the second, …
	for k := 0; len(p.slots) < cap(p.slots); k++ {
		for _, l := range p.lines {
			if k < l.max {
				p.slots <- l
			}
		}
	}
	return p, nil
}

func (p *linePool) size() int {
	if p == nil {
		return 0
	}
	return len(p.lines)
}

// capacity is the number of slots of all lines.
func (p *linePool) capacity() int {
	n := 0
	for _, l := range p.lines {
		n += l.max
	}
	return n
}

// tryAcquire takes a free slot, or returns nil.
func (p *linePool) tryAcquire() *line {
	select {
	case l := <-p.slots:
		return l
	default:
		return nil
	}
}

// acquire waits for a free slot.
func (p *linePool) acquire(ctx context.Context) (*line, error) {
	select {
	case l := <-p.slots:
		return l, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// release gives the slot back after cooldown.
func (p *linePool) release(l *line, cooldown time.Duration) {
	if cooldown <= 0 {
		p.slots <- l
		return
	}
	time.AfterFunc(cooldown, func() { p.slots <- l })
}

// parseChannels reads "1-200", "1,4,9" or a mix of both.
func parseChannels(s string) ([]string, error) {
	var out []string
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if a, b, ok := strings.Cut(part, "-"); ok {
			from, err1 := strconv.Atoi(a)
			to, err2 := strconv.Atoi(b)
			if err1 != nil || err2 != nil || to < from || to-from > 1_000_000 {
				return nil, fmt.Errorf("bad channel range %q", part)
			}
			for i := from; i <= to; i++ {
				out = append(out, strconv.Itoa(i))
			}
			continue
		}
		out = append(out, part)
	}
	if len(out) == 0 {
		return nil, errors.New("no channels")
	}
	return out, nil
}

// agentChannels lists the channels of the agents' status.json (union),
// numbers first in numeric order.
func agentChannels(ctx context.Context, c *http.Client, agents []string) ([]string, error) {
	seen := map[string]bool{}
	for _, a := range agents {
		var st agent.StatusView
		if err := getJSON(ctx, c, a+"/status.json", &st); err != nil {
			return nil, fmt.Errorf("%s: %w", a, err)
		}
		for _, ch := range st.Channels {
			seen[ch.ID] = true
		}
	}
	return sortIDs(seen), nil
}

// panelChannels lists the live streams of the first line through the
// panel's player API.
func panelChannels(ctx context.Context, c *http.Client, panel string, l *line) ([]string, error) {
	q := url.Values{"username": {l.user}, "password": {l.pass}, "action": {"get_live_streams"}}
	var streams []struct {
		ID json.Number `json:"stream_id"`
	}
	if err := getJSON(ctx, c, panel+"/player_api.php?"+q.Encode(), &streams); err != nil {
		return nil, errors.New("player API: " + shortErr(err))
	}
	seen := map[string]bool{}
	for _, s := range streams {
		if s.ID != "" {
			seen[s.ID.String()] = true
		}
	}
	return sortIDs(seen), nil
}

func sortIDs(seen map[string]bool) []string {
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool {
		a, ea := strconv.Atoi(out[i])
		b, eb := strconv.Atoi(out[j])
		if ea == nil && eb == nil {
			return a < b
		}
		if (ea == nil) != (eb == nil) {
			return ea == nil
		}
		return out[i] < out[j]
	})
	return out
}

func getJSON(ctx context.Context, c *http.Client, u string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(v)
}
