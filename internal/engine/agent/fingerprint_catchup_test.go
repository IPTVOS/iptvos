package agent

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// A catch-up viewer gets its line's mark as a live and a delayed viewer do,
// as MPEG-TS too.
func TestFingerprintMarksCatchup(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 7, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	r.a.RecordTuning = recTuning()
	if err := r.a.StartRecording(RecordConfig{Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	chs := r.a.tab().configs
	c := chs["demo"]
	c.Record, c.TimeshiftDays = true, 1
	list := []channel.Config{c}
	r.a.ApplyChannels(list)
	r.setFingerprint(t, true)
	began := time.Now().Add(time.Second).Truncate(time.Second)
	waitUntil(t, "recorded", 15*time.Second, func() bool {
		arch := r.a.recr().archive("demo")
		if arch == nil {
			return false
		}
		_, last, ok := arch.Span()
		return ok && last > began.Add(2*time.Second).UnixMilli()
	})
	u := fmt.Sprintf("%s/timeshift/-/-/1/%d/101.ts?t=%s", r.srv.URL, began.Unix(), m.token(7, 5, testNum, "127.0.0.1", true))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("catch-up: %d", resp.StatusCode)
	}
	b, _ := io.ReadAll(resp.Body)
	onlyLine(t, "catch-up viewer", scanMarks(b[:len(b)/ts.PacketSize*ts.PacketSize]), 7, 5)
}
