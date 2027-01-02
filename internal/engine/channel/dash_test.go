package channel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// TestDASHSource: a live DASH source behind a channel is a source like any
// other: the viewer's stream is whole across its periods (joints), and when
// its manifest stops the channel goes to the backup.
func TestDASHSource(t *testing.T) {
	t.Parallel()
	d := &tstest.DASH{SegDur: time.Second}
	mux := http.NewServeMux()
	d.Register(mux)
	main := httptest.NewServer(mux)
	defer main.Close()
	backup := httptest.NewServer(tstest.Serve(&tstest.Gen{Base: 5_000_000}, -1, 40*time.Millisecond))
	defer backup.Close()
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: main.URL + "/dash/periods/1/manifest.mpd"}, {URL: backup.URL}}},
		Timing{PrimaryRetry: time.Hour}, source.NewReader(), nil)
	defer c.Stop()
	r, release, err := c.Attach(context.Background(), 8*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	out := readFor(t, r, 8*time.Second)
	rep, err := tstest.Check(out, norm.OutFirstPID, 0x1B)
	if err != nil {
		t.Fatalf("the viewer's stream broke: %v", err)
	}
	st := c.Status()
	if st.ActiveSource != 0 || st.Joints < 1 || r.Skips != 0 || rep.Keyframes < 6 || len(rep.DTS) < 6*25 {
		t.Fatalf("source %d, %d joints, %d skips, %d keyframes, %d pictures: %s", st.ActiveSource, st.Joints, r.Skips, rep.Keyframes, len(rep.DTS), st.LastFailure)
	}
	d.Freeze()
	waitFor(t, "the backup", func() bool { return c.Status().ActiveSource == 1 })
	if st := c.Status(); !strings.Contains(st.SourceErrors[0], "stall") {
		t.Fatalf("the DASH source ended with %q", st.SourceErrors[0])
	}
}
