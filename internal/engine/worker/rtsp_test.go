package worker

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func rtspSource(t *testing.T, o tstest.RTSPOptions) *tstest.RTSPServer {
	t.Helper()
	s, err := tstest.StartRTSP(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestUsesRTSP(t *testing.T) {
	for u, want := range map[string]bool{"rtsp://cam/a": true, "rtsps://cam/a": true, "https://a/b": true, "http://a/b": false} {
		if Uses(source.Spec{URL: u}) != want {
			t.Errorf("%s: %v", u, !want)
		}
	}
}

// TestPoolRTSPS: an RTSPS source goes to a worker process (trusting the
// configured CA file) and comes back as MPEG-TS with the video on 0x100.
// The agent side then restarts; the RTSP session stays.
func TestPoolRTSPS(t *testing.T) {
	cert := newTLSSource(t, http.NotFoundHandler()) // only for its certificate and CA file
	src := rtspSource(t, tstest.RTSPOptions{TLS: &tls.Config{Certificates: cert.TLS.Certificates}, User: "u", Pass: "p"})
	cfg := Config{CAFile: cert.caFile, RuntimeDir: shortDir(t)}
	spec := source.Spec{URL: src.URL("u:p", "live")}

	p1 := testPool(t, cfg)
	var c1 collector
	done1 := run(p1, context.Background(), "ch1", spec, &c1)
	waitFor(t, 10*time.Second, "data through the worker", func() bool { return c1.len() > 300*188 })
	if w, ok := workerOf(p1, "ch1"); !ok || w.Sessions != 1 {
		t.Fatalf("not in a worker: %+v", p1.Workers())
	}
	rep, err := tstest.Check(c1.bytes(), 0x100, 0x1B)
	if err != nil {
		t.Fatal(err)
	}
	if rep.PIDs[0x101] == 0 || rep.Keyframes == 0 {
		t.Fatalf("pids %v, keyframes %d", rep.PIDs, rep.Keyframes)
	}

	p1.Detach()
	select {
	case err := <-done1:
		if source.KindOf(err) != source.KindStopped {
			t.Fatalf("first agent's session: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first agent's session did not end")
	}
	p2 := testPool(t, cfg)
	if resume := p2.Adopt(func(ch, hash string) bool { return ch == "ch1" && hash == SpecHash(spec) }); !slices.Equal(resume, []string{"ch1"}) {
		t.Fatalf("resume %v", resume)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var c2 collector
	done2 := run(p2, ctx, "ch1", spec, &c2)
	waitFor(t, 10*time.Second, "data through the second agent", func() bool { return c2.len() > 300*188 })
	if _, err := tstest.Check(c2.bytes(), 0x100, 0x1B); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done2; source.KindOf(err) != source.KindStopped {
		t.Fatalf("second session: %v", err)
	}
	if n := src.Describes(); n != 2 { // one 401 challenge and one with credentials
		t.Fatalf("DESCRIBE requests %d, want 2 (one RTSP session)", n)
	}
}

func TestServerRTSPDeadAndStall(t *testing.T) {
	src := rtspSource(t, tstest.RTSPOptions{Status: map[string]int{"gone": 404}})
	s, _ := startServer(t, source.NewReader(), time.Minute)
	ctl := dialCtl(t, s)
	open := func(path string, stallMS int64) net.Conn {
		t.Helper()
		ctl.Send(Msg{Op: OpOpen, ID: sid, Channel: "ch1", Spec: &source.Spec{URL: src.URL("", path)}, StallMS: stallMS})
		recvOp(t, ctl, OpOpened)
		d, err := net.Dial("unix", filepath.Join(s.Dir, sid+".sock"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d
	}
	open("gone", 2000)
	if m := recvOp(t, ctl, OpEnded); m.Kind != "dead" || m.Status != 404 {
		t.Fatalf("404: %+v", m)
	}
	d := open("live", 2000)
	got := readTS(t, d, 200*188)
	if _, err := tstest.Check(got, 0x100, 0x1B); err != nil {
		t.Fatal(err)
	}
	src.Pause(true)
	start := time.Now()
	ctl.Send(Msg{Op: OpStall, ID: sid, StallMS: 300})
	go func() {
		b := make([]byte, 4096)
		for {
			if _, err := d.Read(b); err != nil {
				return
			}
		}
	}()
	if m := recvOp(t, ctl, OpEnded); m.Kind != "stall" {
		t.Fatalf("ended %+v", m)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("stall noticed late")
	}
}
