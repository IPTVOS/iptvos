package admin

import (
	"context"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Without a stream engine a start has no server: a reason of its own.
func TestWarmStartNoEngine(t *testing.T) {
	h := &Handler{cfg: &config.Config{}}
	a := h.warmStart(context.Background(), 1, &store.Stream{ID: 42, Slug: "ch", StreamType: "live"})
	if a.OK || a.Reason != store.StartNoServer || a.StreamID != 42 || a.At.IsZero() {
		t.Fatalf("result %+v", a)
	}
}

// A bulk start's pass counts the channels that are over, those that came up
// and why the others did not (IPT-152).
func TestStartPass(t *testing.T) {
	var p startPasses
	pass := p.newPass(3, time.Now().Add(time.Minute))
	pass.add(&store.StartAttempt{StreamID: 1, OK: true})
	pass.add(&store.StartAttempt{StreamID: 2, Server: 4, Reason: store.StartProviderLimit})
	pass.add(nil) // not always on any more
	got := p.get(pass.ID)
	if got == nil || got.Done != 3 || got.OK != 1 || len(got.Failed) != 1 || got.Failed[0].Reason != store.StartProviderLimit {
		t.Fatalf("%+v", got)
	}
	if r := pass.ref(); r.ID != pass.ID || r.Total != 3 {
		t.Fatalf("ref %+v", r)
	}
	var none *startPass
	none.add(nil) // a start nobody follows
	if none.ref() != nil || p.get("nope") != nil {
		t.Fatal("unknown pass")
	}
}
