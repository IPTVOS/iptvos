package streamlink

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// hlsPlayer plays channels as an HLS player does: the playlist again and
// again, and what is in it.
type hlsPlayer struct {
	r          *rig
	user, pass string
	list       string // the media playlist it plays
}

func (p *hlsPlayer) get(u string) (int, []byte, string) {
	p.r.t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		p.r.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b, resp.Request.URL.String()
}

// first is the first address in a playlist.
func first(base string, playlist []byte) string {
	for _, l := range strings.Split(string(playlist), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			b, _ := url.Parse(base)
			u, err := b.Parse(l)
			if err != nil {
				return ""
			}
			return u.String()
		}
	}
	return ""
}

// zap opens channel ch and reads its first segment; it returns how long the
// panel took to answer, and how long it was until the picture.
func (p *hlsPlayer) zap(ch int64) (panel, picture time.Duration, code int) {
	t := p.r.t
	t.Helper()
	begin := time.Now()
	req := httptest.NewRequest("GET", fmt.Sprintf("/live/%s/%s/%d.m3u8", p.user, p.pass, ch), nil)
	req.RemoteAddr = net.JoinHostPort("127.0.0.1", "40000")
	w := httptest.NewRecorder()
	p.r.xc.ServeHTTP(w, req)
	panel = time.Since(begin)
	if w.Code != http.StatusFound {
		return panel, 0, w.Code
	}
	for u := w.Header().Get("Location"); time.Since(begin) < 30*time.Second; {
		c, b, at := p.get(u)
		if c != http.StatusOK || !strings.HasPrefix(string(b), "#EXTM3U") {
			t.Fatalf("playlist: %d %.200q", c, b)
		}
		next := first(at, b)
		if next == "" {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if strings.Contains(string(b), "#EXT-X-STREAM-INF") {
			u = next
			continue
		}
		p.list = at
		if c, b, _ := p.get(next); c == http.StatusOK && len(b) > 0 {
			return panel, time.Since(begin), http.StatusFound
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("no picture")
	return
}

// Over HLS too, on a line with one connection, the next channel plays at
// once, and the one before is over.
func TestZapOverHLS(t *testing.T) {
	r := newRig(t)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close)
	var chans []int64
	for i := range 4 {
		chans = append(chans, r.tempChannel(fmt.Sprintf("hlszap%d", i), src.URL, 0))
	}
	r.line("hlszapper", "zapperpass", 1)
	r.addServer("zap-hls")
	p := &hlsPlayer{r: r, user: "hlszapper", pass: "zapperpass"}
	waitUntil(t, "the first channel", 15*time.Second, func() bool { _, _, c := p.zap(chans[0]); return c == http.StatusFound })
	waitUntil(t, "the session reported", 10*time.Second, func() bool { return len(r.e.Sessions()) == 1 })
	last := p.list
	for _, ch := range append(chans[1:], chans[0]) {
		panel, picture, c := p.zap(ch)
		t.Logf("channel %d: panel %s, picture %s", ch, panel, picture)
		if c != http.StatusFound || panel > 3*time.Second {
			t.Fatalf("the next channel: %d after %s", c, panel)
		}
	}
	waitUntil(t, "the first channel is over", 5*time.Second, func() bool { c, _, _ := p.get(last); return c != http.StatusOK })
	waitUntil(t, "one session", 10*time.Second, func() bool { return len(r.e.Sessions()) == 1 })
	time.Sleep(time.Second)
	if c, _, _ := p.get(p.list); c != http.StatusOK {
		t.Fatalf("the channel that plays was ended: %d", c)
	}
	waitUntil(t, "the time of its last request", 10*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		for _, l := range r.e.live {
			for _, s := range l.rep.Sessions {
				if s.QuietMS > 1000 && !s.Idle {
					return true
				}
			}
		}
		return false
	})
}

// Two sets of a household on a line with two connections: one goes on to
// other channels, the other one plays on.
func TestZapBesideAnotherSet(t *testing.T) {
	r := newRig(t)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close)
	var chans []int64
	for i := range 5 {
		chans = append(chans, r.tempChannel(fmt.Sprintf("twosets%d", i), src.URL, 0))
	}
	r.line("twosets", "zapperpass", 2)
	r.addServer("zap-sets")
	a, b := &hlsPlayer{r: r, user: "twosets", pass: "zapperpass"}, &hlsPlayer{r: r, user: "twosets", pass: "zapperpass"}
	waitUntil(t, "the first channel", 15*time.Second, func() bool { _, _, c := a.zap(chans[0]); return c == http.StatusFound })
	if _, _, c := b.zap(chans[1]); c != http.StatusFound {
		t.Fatal(c)
	}
	waitUntil(t, "both reported", 10*time.Second, func() bool { return len(r.e.Sessions()) == 2 })
	for _, ch := range []int64{chans[2], chans[3], chans[4], chans[0]} {
		panel, picture, c := a.zap(ch)
		t.Logf("channel %d: panel %s, picture %s", ch, panel, picture)
		if c != http.StatusFound || panel > 3*time.Second {
			t.Fatalf("the next channel: %d after %s", c, panel)
		}
		if c, _, _ := b.get(b.list); c != http.StatusOK {
			t.Fatalf("the other set was cut: %d", c)
		}
	}
}

// A provider with one connection: the next channel gets it at once from the
// channel the viewer left, and from one that nobody watches any more, though
// both would keep it for a minute. A channel somebody watches keeps it.
func TestZapTakesTheProvidersConnection(t *testing.T) {
	r := newRig(t)
	r.report = 5 * time.Second // as in use: channels are left before a report shows them
	src := newLoginSource(t, map[string]string{"u": "p"})
	var prov int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO providers (name, url_enc, max_connections, enforce_limit) VALUES ($1, $2, 1, true) RETURNING id`,
		fmt.Sprintf("zapprov-%d", time.Now().UnixNano()), r.box.Seal(src.URL+"/get.php?username=u&password=p&type=m3u_plus")).Scan(&prov); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM providers WHERE id = $1`, prov) })
	var chans []int64
	for i := range 4 {
		ch := r.tempChannel(fmt.Sprintf("provzap%d", i), fmt.Sprintf("%s/live/u/p/%d.ts", src.URL, i), 0)
		if _, err := r.st.Pool().Exec(r.ctx, `UPDATE streams SET provider_id = $2 WHERE id = $1`, ch, prov); err != nil {
			t.Fatal(err)
		}
		chans = append(chans, ch)
	}
	r.line("provzapper", "zapperpass", 1)
	r.line("provother", "zapperpass", 1)
	r.e.Refresh(r.ctx)
	r.addServer("zap-prov")
	a, b := &hlsPlayer{r: r, user: "provzapper", pass: "zapperpass"}, &hlsPlayer{r: r, user: "provother", pass: "zapperpass"}
	waitUntil(t, "the first channel", 15*time.Second, func() bool { _, _, c := a.zap(chans[0]); return c == http.StatusFound })
	waitUntil(t, "reported", 10*time.Second, func() bool { return len(r.e.Sessions()) == 1 })
	if len(r.e.ProviderPool(prov)) == 0 {
		t.Fatal("the provider's limit is not enforced")
	}
	for _, ch := range chans[1:3] {
		panel, picture, c := a.zap(ch)
		t.Logf("channel %d: panel %s, picture %s", ch, panel, picture)
		if c != http.StatusFound || panel > 3*time.Second {
			t.Fatalf("the next channel: %d after %s", c, panel)
		}
	}
	if n := src.peakOf("u"); n != 1 {
		t.Fatalf("%d connections at the provider", n)
	}
	if panel, _, c := b.zap(chans[3]); c != http.StatusServiceUnavailable || panel > 3*time.Second {
		t.Fatalf("a watched channel's connection: %d after %s", c, panel)
	}
	if c, _, _ := a.get(a.list); c != http.StatusOK {
		t.Fatalf("the watched channel was ended: %d", c)
	}
}
