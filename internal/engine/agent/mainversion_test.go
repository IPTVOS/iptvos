package agent

import (
	"log/slog"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Main's release comes with its policy (#186): the operator's `iptvos
// update` on a load balancer asks the updater for it. Only a release version
// is kept; a development build's "" or a bad value is not.
func TestPolicyMainVersion(t *testing.T) {
	l := &LB{a: New(Config{}, channel.Timing{}, nil), log: slog.New(slog.DiscardHandler)}
	sec := 60
	l.onMessage(uplink.Message{Type: uplink.MsgPolicy, BridgeSeconds: &sec, MainVersion: "2.1.0"})
	if v, _ := l.mainVersion.Load().(string); v != "2.1.0" {
		t.Fatalf("main version %q", v)
	}
	for _, bad := range []string{"", "dev", "2.1.0; rm -rf /"} {
		l.onMessage(uplink.Message{Type: uplink.MsgPolicy, BridgeSeconds: &sec, MainVersion: bad})
		if v, _ := l.mainVersion.Load().(string); v != "2.1.0" {
			t.Fatalf("%q replaced the version: %q", bad, v)
		}
	}
}
