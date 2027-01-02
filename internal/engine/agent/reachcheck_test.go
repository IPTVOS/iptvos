package agent

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/reachcheck"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Main asks about several servers at the same moment (each has a finding):
// every one is looked at, one after another, and no more than a few wait.
func TestReachCheckQueue(t *testing.T) {
	var now, most, looked atomic.Int32
	hold := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		most.Store(max(most.Load(), now.Add(1)))
		<-hold
		now.Add(-1)
		looked.Add(1)
	}))
	defer srv.Close()
	l := &LB{client: &uplink.Client{ID: &uplink.Identity{MainURL: "https://127.0.0.1:1"}}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ask := func(own ...string) {
		l.answerReachCheck(&uplink.ReachCheckRequest{Ref: "r", Own: own,
			Targets: []reachcheck.Target{{Host: "127.0.0.1", Port: srv.Listener.Addr().(*net.TCPAddr).Port}}})
	}
	for range maxReachWait + 3 {
		ask("127.0.0.1")
	}
	if n := l.reachWait.Load(); n != maxReachWait {
		t.Errorf("%d run or wait, want %d", n, maxReachWait)
	}
	close(hold)
	for end := time.Now().Add(10 * time.Second); l.reachWait.Load() > 0 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	if looked.Load() != maxReachWait || most.Load() != 1 {
		t.Errorf("looked %d times, %d at once; want %d, 1", looked.Load(), most.Load(), maxReachWait)
	}
	ask() // not its own: no connection
	for end := time.Now().Add(10 * time.Second); l.reachWait.Load() > 0 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	if looked.Load() != maxReachWait {
		t.Error("an internal address that is not the server's own was connected to")
	}
}
