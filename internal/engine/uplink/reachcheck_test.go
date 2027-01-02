package uplink

import (
	"context"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/reachcheck"
)

// Main takes what a server saw of play addresses only from a server it
// knows, with a reference, and no more results than it may have asked for.
func TestReachCheckAnswer(t *testing.T) {
	r := newRig(t)
	id, err := Enroll(context.Background(), r.enrollS.URL, r.enroll.NewCode(7), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{ID: id}
	ctx := context.Background()
	ans := ReachCheckAnswer{Ref: "r1", Results: []reachcheck.Result{{Target: reachcheck.Target{Host: "play.example", Port: 443, TLS: true}, DNS: reachcheck.NoName}}}
	if c.ReachCheck(ctx, ans) == nil {
		t.Fatal("a Main that takes none took it")
	}
	var got []ReachCheckAnswer
	r.hub.OnReachCheck = func(lb uint32, a ReachCheckAnswer) {
		if lb != 7 {
			t.Errorf("lb %d", lb)
		}
		got = append(got, a)
	}
	if err := c.ReachCheck(ctx, ans); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Ref != "r1" || len(got[0].Results) != 1 || got[0].Results[0].DNS != reachcheck.NoName || got[0].Results[0].Host != "play.example" {
		t.Fatalf("handed on: %+v", got)
	}
	if c.ReachCheck(ctx, ReachCheckAnswer{Results: ans.Results}) == nil {
		t.Error("an answer without a reference was taken")
	}
	if c.ReachCheck(ctx, ReachCheckAnswer{Ref: "r2", Results: make([]reachcheck.Result, reachcheck.MaxTargets+1)}) == nil {
		t.Error("more results than a request may name were taken")
	}
	r.reg.denied.Store(7)
	if c.ReachCheck(ctx, ans) == nil {
		t.Error("taken from a cancelled server")
	}
	if len(got) != 1 {
		t.Errorf("handed on: %d", len(got))
	}
}
