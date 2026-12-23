package ffsrc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// TestRlimitAS: every FFmpeg runs with the address-space limit.
func TestRlimitAS(t *testing.T) {
	r := testRunner(t)
	r.RlimitAS = 1536 << 20
	r.FFmpeg = fakeFFmpeg(t, "sleep 0.3\ngrep 'Max address space' /proc/$$/limits >&2\nexit 1")
	err := r.Run(context.Background(), source.Spec{URL: "rtmp://127.0.0.1:1/x"}, func() time.Duration { return 5 * time.Second }, func([]byte) {})
	if source.KindOf(err) != source.KindTransient || !strings.Contains(err.Error(), "1610612736") {
		t.Fatalf("limit not applied: %v", err)
	}
}
