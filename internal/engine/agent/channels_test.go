package agent

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestLBChannelsFromMain: Main's channel list replaces the config file's;
// a new channel plays with a token, a removed one ends its viewers and is
// unknown, a broken entry is left out.
func TestLBChannelsFromMain(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 9, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)

	send := func(list []uplink.Channel) {
		t.Helper()
		if !m.hub.Send(9, uplink.Message{Type: uplink.MsgChannels, Channels: list}) {
			t.Fatal("not sent")
		}
	}
	send([]uplink.Channel{
		{ID: "c202", Num: 202, Sources: []uplink.Source{{URL: src.URL}}},
		{ID: "bad/id", Num: 203, Sources: []uplink.Source{{URL: src.URL}}},
		{ID: "c204", Num: 204}, // no source
	})
	waitUntil(t, "list applied", 5*time.Second, func() bool { _, ok := r.a.tab().configs["c202"]; return ok })
	if n := len(r.a.tab().configs); n != 1 {
		t.Fatalf("channels: %d, want 1 (the broken ones left out, the config file's replaced)", n)
	}
	v := play(t, r.srv.URL+"/live/202.ts?t="+m.token(9, 1, 202, "127.0.0.1"))
	if c := status(t, r.srv.URL+"/live/101.ts?t="+m.token(9, 1, testNum, "127.0.0.1")); c != http.StatusNotFound {
		t.Fatalf("the config file's channel after Main's list: %d", c)
	}

	// a changed source restarts the channel; a removed channel ends its viewer
	send(nil)
	v.waitEnded(t, 5*time.Second)
	if c := status(t, r.srv.URL+"/live/202.ts?t="+m.token(9, 1, 202, "127.0.0.1")); c != http.StatusNotFound {
		t.Fatalf("removed channel: %d", c)
	}
	if got := r.a.mainChannels(); got == nil || len(got) != 0 {
		t.Fatalf("Main's list: %v", got)
	}
}
