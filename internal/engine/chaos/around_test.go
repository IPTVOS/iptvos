package chaos

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy/proxytest"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// What else goes on while a stream server's agent is updated: sources that
// are opened again, recordings, pushes, a new certificate, many channels and
// many viewers.

// TestChaosSwitchReopened: a source that cannot go to the next process (DASH,
// one behind an operator's proxy) is opened again. The viewers keep their
// connections, and the provider has one connection at a time.
func TestChaosSwitchReopened(t *testing.T) {
	look := func(t *testing.T, r *lbRig, most time.Duration) {
		t.Helper()
		all := map[string]*player{"plain": r.watchTS(t, false, 1, 101), "TLS": r.watchTS(t, true, 2, 101)}
		time.Sleep(4 * time.Second)
		for _, p := range all {
			p.resetGap()
		}
		r.upgrade(t)
		time.Sleep(6 * time.Second)
		for name, p := range all {
			p.plays(t, name)
			_, conns, gap, gone := p.state()
			t.Logf("%-5s longest wait %s", name, gap.Round(time.Millisecond))
			if conns != 1 || gone != "" || gap > most {
				t.Errorf("%s: %d connections, longest wait %s %s", name, conns, gap, gone)
			}
		}
	}
	t.Run("DASH", func(t *testing.T) {
		d := &tstest.DASH{Frame: 2000}
		mux := http.NewServeMux()
		d.Register(mux)
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		look(t, newLBRig(t, newFakeMain(t), nil, srv.URL+"/dash/time/1/manifest.mpd"), 4*time.Second)
	})
	t.Run("proxy", func(t *testing.T) {
		src := newPlainSource(t, false)
		via := proxytest.Start(t, "http")
		m := newFakeMain(t)
		r := newLBRig(t, m, map[string]any{"channels": []any{map[string]any{"id": "c101", "num": 101, "sources": []any{
			map[string]any{"url": src.srv.URL + "/ch.ts", "route": srcproxy.Route{Group: 1, Proxies: []int64{1}}}}}}})
		m.hub.Send(testLB, uplink.Message{Type: uplink.MsgSourceProxies, SourceProxies: &uplink.SourceProxies{
			List: []uplink.SourceProxy{{Proxy: srcproxy.Proxy{ID: 1, Kind: "http", Addr: via.Addr}}}}})
		time.Sleep(time.Second)
		look(t, r, 4*time.Second)
		if c, n := src.conns.Load(), src.refused.Load(); c != 2 || n != 0 || via.Through.Load() != 2 {
			t.Errorf("connections to the source: %d (%d refused), %d through the proxy", c, n, via.Through.Load())
		}
	})
}

// TestChaosSwitchRecording: a planned recording goes on over an update:
// nothing is missing, and nothing is in it twice. Over one that fails it
// misses what the source does not send while it is opened again.
func TestChaosSwitchRecording(t *testing.T) {
	src := newPlainSource(t, false)
	dir := t.TempDir()
	r := newLBRig(t, newFakeMain(t), map[string]any{"record": map[string]any{"dir": dir}, "channels": []any{map[string]any{"id": "c101", "num": 101,
		"sources": []any{map[string]any{"url": src.srv.URL + "/ch.ts"}}, "record": true, "timeshift_days": 1, "record_minutes": 90}}})
	over := r.watchTS(t, true, 1, 101) // it keeps the old process
	time.Sleep(5 * time.Second)
	failed := time.Now()
	r.broken(t)
	time.Sleep(5 * time.Second)
	at := time.Now()
	pid, _ := r.upgrade(t)
	time.Sleep(8 * time.Second)
	over.plays(t, "the viewer")
	_ = syscall.Kill(pid, syscall.SIGTERM)
	ends(t, "the agent", pid, 15*time.Second)
	st, err := record.Open(dir, record.Options{})
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.Archive("c101")
	if err != nil {
		t.Fatal(err)
	}
	recs, err := a.Range(0, time.Now().Add(time.Hour).UnixMilli())
	if err != nil || len(recs) < 6 {
		t.Fatalf("%d pieces: %v", len(recs), err)
	}
	// how far each piece begins from the end of the one before, by its pictures;
	// after the update that failed the source is opened again and begins with
	// its next keyframe
	for i := 1; i < len(recs); i++ {
		if d := recs[i].Start - recs[i-1].Start - recs[i-1].Media/90; d < -250 || d > 2250 || d > 250 && time.UnixMilli(recs[i].Start).Sub(failed).Abs() > 4500*time.Millisecond {
			t.Errorf("piece %d of %d begins %d ms after the one before (the update came %s after it)", i, len(recs), d, at.Sub(time.UnixMilli(recs[i-1].Start)))
		}
	}
	first, last, _ := a.Span()
	t.Logf("%d pieces over %s", len(recs), time.Duration(last-first)*time.Millisecond)
	if last-first < 12_000 || len(a.Status().Holes) > 0 {
		t.Errorf("span %d ms, holes %+v", last-first, a.Status().Holes)
	}
}

// TestChaosSwitchPush: a channel that is sent on to another platform connects
// there again, once.
func TestChaosSwitchPush(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	if out, err := exec.Command(ff, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25", "-f", "lavfi", "-i", "sine", "-t", "60",
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-b:v", "300k", "-c:a", "aac", "-f", "mpegts", dir+"/src.ts").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	ts, err := os.ReadFile(dir + "/src.ts")
	if err != nil {
		t.Fatal(err)
	}
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step := len(ts) / 600 / 188 * 188
		for i := 0; i < len(ts) && r.Context().Err() == nil; i += step {
			_, _ = w.Write(ts[i:min(i+step, len(ts))])
			_ = http.NewResponseController(w).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	}))
	t.Cleanup(src.Close)
	to := "rtmp://" + freePort(t) + "/live/key"
	var received atomic.Int32 // connections that brought something
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			file := filepath.Join(dir, "got"+strconv.Itoa(i)+".ts")
			cmd := exec.Command(ff, "-y", "-v", "error", "-listen", "1", "-i", to, "-c", "copy", "-f", "mpegts", file)
			if cmd.Start() != nil {
				return
			}
			done := make(chan struct{})
			go func() { _ = cmd.Wait(); close(done) }()
			select {
			case <-done:
				if st, err := os.Stat(file); err == nil && st.Size() > 20_000 {
					received.Add(1)
				}
			case <-stop:
				_ = cmd.Process.Kill()
				<-done
				return
			}
		}
	}()
	t.Cleanup(func() { close(stop); wg.Wait() })
	m := newFakeMain(t)
	r := newLBRig(t, m, nil, src.URL+"/ch.ts")
	send := func() {
		m.hub.Send(testLB, uplink.Message{Type: uplink.MsgPushes, Pushes: []uplink.PushTarget{{ID: 1, Channel: "c101", URL: to}}})
	}
	sending := func(more int64) func() bool {
		return func() bool {
			rep, _ := m.report()
			return len(rep.Pushes) == 1 && rep.Pushes[0].State == uplink.PushSending && rep.Pushes[0].Bytes > more
		}
	}
	send()
	eventually(t, "the push", 40*time.Second, sending(50_000))
	began := time.Now()
	r.upgrade(t)
	eventually(t, "the next process at Main", 15*time.Second, func() bool { return slices.Contains(m.hub.Connected(), testLB) })
	send() // as the panel does when a server connects
	eventually(t, "the push after the update", 60*time.Second, func() bool {
		st, err := os.Stat(filepath.Join(dir, "got1.ts"))
		return err == nil && st.Size() > 10_000
	})
	took := time.Since(began)
	t.Logf("the platform has it again after %s", took.Round(100*time.Millisecond))
	if received.Load() != 1 || took > 20*time.Second {
		t.Errorf("%d connections ended, back after %s", received.Load(), took)
	}
	eventually(t, "the report", 20*time.Second, sending(20_000))
}

// TestChaosSwitchCertificate: the play domain gets a new certificate while an
// old process still has viewers, and the next update keeps it.
func TestChaosSwitchCertificate(t *testing.T) {
	src := newPlainSource(t, false)
	r := newLBRig(t, newFakeMain(t), nil, src.srv.URL+"/ch.ts")
	serial := func() string {
		c, err := tls.Dial("tcp", r.play, &tls.Config{InsecureSkipVerify: true})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		return fmt.Sprint(c.ConnectionState().PeerCertificates[0].NotBefore.UnixNano(), c.ConnectionState().PeerCertificates[0].Signature[:8])
	}
	first := serial()
	kept := r.watchTS(t, true, 1, 101)
	pid, _ := r.upgrade(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(r.cfg), "state", "play", "play.pem"), playPEM(t), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = syscall.Kill(pid, syscall.SIGHUP)
	eventually(t, "the new certificate", 5*time.Second, func() bool { return serial() != first })
	second := serial()
	kept.plays(t, "the viewer in the old process")
	if _, conns, _, gone := kept.state(); conns != 1 || gone != "" {
		t.Errorf("the viewer needed %d connections %s", conns, gone)
	}
	r.upgrade(t)
	if got := serial(); got != second {
		t.Error("the next process has another certificate")
	}
	r.watchTS(t, true, 2, 101).plays(t, "a new viewer")
}

// load is a number from the environment, for runs by hand.
func load(name string, usual int) int {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return n
	}
	return usual
}

// counter is a viewer who only counts.
type counter struct {
	last  atomic.Int64
	gap   atomic.Int64
	bytes atomic.Int64
	gone  atomic.Bool
}

func (l *lbRig) count(t *testing.T, client *http.Client, overTLS bool, line, num uint64) *counter {
	t.Helper()
	base := "http://" + l.web
	if overTLS {
		base = "https://" + l.play
	}
	resp, err := client.Get(fmt.Sprintf("%s/live/%d.ts?t=%s", base, num, l.m.token(line, num)))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("viewer %d: %s", line, resp.Status)
	}
	c := &counter{}
	t.Cleanup(func() { resp.Body.Close() })
	go func() {
		b := make([]byte, 32<<10)
		for {
			n, err := resp.Body.Read(b)
			now := time.Now().UnixNano()
			if was := c.last.Swap(now); was != 0 {
				c.gap.Store(max(c.gap.Load(), now-was))
			}
			c.bytes.Add(int64(n))
			if err != nil {
				c.gone.Store(true)
				return
			}
		}
	}()
	return c
}

func counted(all []*counter) (worst time.Duration, gone int) {
	for _, c := range all {
		worst = max(worst, time.Duration(c.gap.Load()), time.Duration(time.Now().UnixNano()-c.last.Load()))
		if c.gone.Load() {
			gone++
		}
	}
	return worst, gone
}

// cpu is the processor time a process has used.
func cpu(pid int) time.Duration {
	out, _ := osExec("ps", "-o", "time=", "-p", strconv.Itoa(pid))
	var d time.Duration
	for _, f := range strings.Split(strings.TrimSpace(out), ":") {
		s, _ := strconv.ParseFloat(strings.Replace(f, ",", ".", 1), 64)
		d = d*60 + time.Duration(s*float64(time.Second))
	}
	return d
}

// TestChaosSwitchMany: many channels at once, each from a provider that allows
// one connection, with a viewer over HTTP and one over HTTPS.
// IPTVOS_LOAD_CHANNELS: how many.
func TestChaosSwitchMany(t *testing.T) {
	n := load("IPTVOS_LOAD_CHANNELS", 60)
	g := &tstest.Gen{FPS: 25, GOP: 50, KeySize: 8000, FrameSize: 800, ADTS: true}
	var pics [][]byte
	for range 25 * 120 {
		pics = append(pics, bytes.Clone(g.Next()))
	}
	open := make([]atomic.Int32, n)
	var conns, refused atomic.Int32
	start := time.Now()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i, _ := strconv.Atoi(strings.Trim(r.URL.Path, "/chts."))
		defer open[i].Add(-1)
		if open[i].Add(1) > 1 {
			refused.Add(1)
			http.Error(w, "one connection only", http.StatusForbidden)
			return
		}
		conns.Add(1)
		for at := int(time.Since(start) / (40 * time.Millisecond)); ; at++ {
			time.Sleep(time.Until(start.Add(time.Duration(at) * 40 * time.Millisecond)))
			if _, err := w.Write(pics[at%len(pics)]); err != nil || r.Context().Err() != nil {
				return
			}
			_ = http.NewResponseController(w).Flush()
		}
	}))
	t.Cleanup(srv.Close)
	var urls []string
	for i := range n {
		urls = append(urls, fmt.Sprintf("%s/ch%d.ts", srv.URL, i))
	}
	r := newLBRig(t, newFakeMain(t), map[string]any{"buffer_budget_mb": 4096}, urls...)
	var all []*counter
	client := insecure()
	for i := range n {
		all = append(all, r.count(t, client, false, uint64(1000+i), uint64(101+i)), r.count(t, client, true, uint64(5000+i), uint64(101+i)))
	}
	time.Sleep(3 * time.Second)
	before, _ := counted(all)
	for _, c := range all {
		c.gap.Store(0)
	}
	old := r.cmd.Process.Pid
	mb := rssMB(old)
	pid, took := r.upgrade(t)
	time.Sleep(5 * time.Second)
	worst, gone := counted(all)
	t.Logf("%d channels, %d viewers: upgrade call %s, longest wait %s (before %s), %d ended; %.0f MB before, then %.0f + %.0f MB", n, len(all),
		took.Round(time.Millisecond), worst.Round(time.Millisecond), before.Round(time.Millisecond), gone, mb, rssMB(old), rssMB(pid))
	if gone > 0 || worst > 3*time.Second || int(conns.Load()) != n || refused.Load() != 0 {
		t.Errorf("connections to the sources: %d (%d refused)", conns.Load(), refused.Load())
	}
}

// TestChaosSwitchMemory: many viewers over HTTPS stay with the old process.
// IPTVOS_LOAD_VIEWERS: how many (only then).
func TestChaosSwitchMemory(t *testing.T) {
	n := load("IPTVOS_LOAD_VIEWERS", 0)
	if n == 0 {
		t.Skip("IPTVOS_LOAD_VIEWERS is not set")
	}
	src := newPlainSource(t, false)
	r := newLBRig(t, newFakeMain(t), nil, src.srv.URL+"/ch.ts")
	client := insecure()
	all := make([]*counter, n)
	for i := range n {
		all[i] = r.count(t, client, true, uint64(1000+i), 101)
	}
	time.Sleep(5 * time.Second)
	old := r.cmd.Process.Pid
	busy := func(d time.Duration, pids ...int) (out []string) {
		was := make([]time.Duration, len(pids))
		for i, p := range pids {
			was[i] = cpu(p)
		}
		time.Sleep(d)
		for i, p := range pids {
			out = append(out, fmt.Sprintf("%.0f%%", 100*float64(cpu(p)-was[i])/float64(d)))
		}
		return out
	}
	t.Logf("before: %.0f MB, processor %v", rssMB(old), busy(10*time.Second, old))
	for _, c := range all {
		c.gap.Store(0)
	}
	pid, took := r.upgrade(t)
	time.Sleep(3 * time.Second)
	worst, gone := counted(all)
	t.Logf("%d viewers: upgrade call %s, longest wait %s, %d ended; old %.0f MB + new %.0f MB", n, took.Round(time.Millisecond), worst.Round(time.Millisecond), gone, rssMB(old), rssMB(pid))
	t.Logf("processor old, new %v; after that old %.0f MB + new %.0f MB", busy(20*time.Second, old, pid), rssMB(old), rssMB(pid))
	if gone > 0 {
		t.Error("viewers ended")
	}
}

// TestChaosIdle measures an agent that is left alone: IPTVOS_LOAD_IDLE
// channels with a viewer each, for 40 s (only then). IPTVOS_OLD_AGENT: the
// same with that program.
func TestChaosIdle(t *testing.T) {
	n := load("IPTVOS_LOAD_IDLE", 0)
	if n == 0 {
		t.Skip("IPTVOS_LOAD_IDLE is not set")
	}
	g := &tstest.Gen{FPS: 25, GOP: 50, KeySize: 60000, FrameSize: 9000, ADTS: true}
	var pics [][]byte
	for range 25 * 120 {
		pics = append(pics, bytes.Clone(g.Next()))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i := 0; r.Context().Err() == nil; i++ {
			_, _ = w.Write(pics[i%len(pics)])
			_ = http.NewResponseController(w).Flush()
			time.Sleep(40 * time.Millisecond)
		}
	}))
	t.Cleanup(srv.Close)
	var urls []string
	for i := range n {
		urls = append(urls, fmt.Sprintf("%s/ch%d.ts", srv.URL, i))
	}
	for _, prog := range []string{binDirAgent(), os.Getenv("IPTVOS_OLD_AGENT")} {
		if prog == "" {
			continue
		}
		r := newLBRig(t, newFakeMain(t), map[string]any{"buffer_budget_mb": 4096}, urls...)
		if prog != binDirAgent() {
			_ = r.cmd.Process.Signal(syscall.SIGTERM)
			<-r.done
			copyFile(t, prog, r.exe)
			r.start()
			eventually(t, "the link", 20*time.Second, func() bool { rep, _ := r.m.report(); return rep.Viewers == 0 && len(rep.ChannelStates) == 0 })
		}
		client := insecure()
		for i := range n {
			r.count(t, client, i%2 == 0, uint64(1000+i), uint64(101+i))
		}
		time.Sleep(5 * time.Second)
		was := cpu(r.cmd.Process.Pid)
		time.Sleep(40 * time.Second)
		t.Logf("%s: processor %.1f%%, %.0f MB", prog, float64(cpu(r.cmd.Process.Pid)-was)/float64(40*time.Second)*100, rssMB(r.cmd.Process.Pid))
		r.cleanup()
	}
}
