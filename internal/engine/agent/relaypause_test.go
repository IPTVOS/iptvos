package agent

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestRelayPauseRepeatsNothing: while the parent's source pauses, viewers of
// the server behind it wait too. They are not shown its last seconds again.
func TestRelayPauseRepeatsNothing(t *testing.T) {
	var paused atomic.Bool
	g := &tstest.Gen{}
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		for r.Context().Err() == nil {
			time.Sleep(40 * time.Millisecond)
			if paused.Load() {
				continue
			}
			if _, err := w.Write(g.Next()); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}))
	t.Cleanup(src.Close)
	ca, err := uplink.NewCA("x")
	if err != nil {
		t.Fatal(err)
	}
	a, b := startLB(t, ca, 1, src.URL), startLB(t, ca, 2, src.URL)
	a.a.AssignSeed("ch")
	b.a.AssignParent("ch", a.up())
	v := watchTS(t, b.view.URL)
	frames := func() int {
		rep, _ := tstest.Check(v.bytes(), norm.OutFirstPID, 0x1B)
		return len(rep.DTS)
	}
	for end := time.Now().Add(10 * time.Second); frames() < 25; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the channel does not play")
		}
	}
	paused.Store(true)
	time.Sleep(500 * time.Millisecond)
	had := frames()
	time.Sleep(3 * time.Second)
	if n := frames(); n > had {
		t.Errorf("%d frames were shown again during the pause", n-had)
	}
	paused.Store(false)
	for end := time.Now().Add(10 * time.Second); frames() < had+25; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the channel does not go on")
		}
	}
}
