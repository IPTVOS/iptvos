package streamlink

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// zap plays channel one as a player does, leaves it and opens channel two;
// it returns how long that took and the status.
func (r *rig) zap(user, pass string, one, two int64) (time.Duration, int) {
	r.t.Helper()
	var to string
	waitUntil(r.t, "the first channel", 15*time.Second, func() bool {
		var c int
		c, to = r.panelPlay(user, pass, one, "127.0.0.1")
		return c == http.StatusFound
	})
	resp, err := http.Get(to)
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := io.ReadFull(resp.Body, make([]byte, 1<<16)); err != nil {
		r.t.Fatal(err)
	}
	waitUntil(r.t, "the session reported", 10*time.Second, func() bool { return len(r.e.Sessions()) == 1 })
	resp.Body.Close() // the player leaves the channel
	begin := time.Now()
	c, _ := r.panelPlay(user, pass, two, "127.0.0.1")
	return time.Since(begin), c
}

// A viewer who goes to another channel plays it, on a line with one
// connection too.
func TestNextChannelOnALineWithOneConnection(t *testing.T) {
	r := newRig(t)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close)
	one, two := r.tempChannel("zapone", src.URL, 0), r.tempChannel("zaptwo", src.URL, 0)
	r.line("zapper", "zapperpass", 1)
	r.addServer("zap-one")
	if d, c := r.zap("zapper", "zapperpass", one, two); c != http.StatusFound {
		t.Fatalf("the next channel: %d after %s", c, d)
	}
}

// And on a server that is full with the channel the viewer had before, when
// the line has more than one connection.
func TestNextChannelOnAFullServer(t *testing.T) {
	r := newRig(t)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close)
	one, two := r.tempChannel("fullone", src.URL, 0), r.tempChannel("fulltwo", src.URL, 0)
	r.line("fullzapper", "zapperpass", 3)
	lb := r.addServer("zap-full")
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE engine_servers SET capacity = 1 WHERE id = $1`, lb.id); err != nil {
		t.Fatal(err)
	}
	r.e.Refresh(r.ctx)
	if d, c := r.zap("fullzapper", "zapperpass", one, two); c != http.StatusFound {
		t.Fatalf("the next channel: %d after %s", c, d)
	}
}
