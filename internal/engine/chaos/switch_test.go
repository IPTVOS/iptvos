package chaos

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Updates of a stream server whose channels are read over plain HTTP and
// whose viewers come over TLS (docs/stream-engine.md, Phase 4).

func osExec(name string, args ...string) (string, error) {
	b, err := exec.Command(name, args...).Output()
	return string(b), err
}

// maxSwitchGap bounds what an update costs a viewer: far above what it
// costs (under 0.1 s), below the next keyframe or a reconnect to the source.
const maxSwitchGap = time.Second

// alive tells whether a process runs (not: exited and not waited for).
func alive(pid int) bool {
	st, err := osExec("ps", "-o", "stat=", "-p", strconv.Itoa(pid))
	return err == nil && !strings.HasPrefix(strings.TrimSpace(st), "Z")
}

func ends(t *testing.T, what string, pid int, d time.Duration) {
	t.Helper()
	eventually(t, what+" to end", d, func() bool { return !alive(pid) })
}

// previous is how many viewers the process before the update still serves.
func (r *rig) previous(t *testing.T) (pid, viewers int) {
	t.Helper()
	field := func(f string) int {
		out, err := r.run("status", "-config", r.cfg, "-field", f)
		if err != nil {
			t.Fatalf("status: %v\n%s", err, out)
		}
		n, _ := strconv.Atoi(strings.TrimSpace(out))
		return n
	}
	return field("previous.pid"), field("previous.viewers")
}

// whole checks a viewer's stream: every packet, every picture once.
func (p *player) whole(t *testing.T, name string) {
	t.Helper()
	data, _, _, _ := p.state()
	rep, err := tstest.Check(data, norm.OutFirstPID, 0x1B)
	if err != nil {
		t.Errorf("%s: %v", name, err)
	}
	for i := 1; i < len(rep.DTS); i++ {
		if d := rep.DTS[i] - rep.DTS[i-1]; d != 3600 {
			t.Errorf("%s: picture %d of %d comes %d after the one before", name, i, len(rep.DTS), d)
			return
		}
	}
}

// TestChaosSwitch: an update costs the viewers nothing they see, and the
// provider sees none, whether the source's body comes in chunks or ends with
// the connection. The viewers over TLS stay with the old process, which ends
// with the last of them; Main sees every viewer once all the time.
func TestChaosSwitch(t *testing.T) {
	for _, raw := range []bool{false, true} {
		name := map[bool]string{false: "chunked", true: "until close"}[raw]
		t.Run(name, func(t *testing.T) {
			src := newPlainSource(t, raw)
			hsrc, hurl := newHLSSource(t)
			m := newFakeMain(t)
			r := newLBRig(t, m, nil, src.srv.URL+"/ch.ts", hurl)
			all := map[string]*player{"plain": r.watchTS(t, false, 1, 101), "TLS": r.watchTS(t, true, 2, 101),
				"HLS source, plain": r.watchTS(t, false, 3, 102), "HLS source, TLS": r.watchTS(t, true, 4, 102)}
			was := m.sessions(t) // takes some seconds: they play
			for _, p := range all {
				p.resetGap()
			}
			old := r.cmd.Process.Pid
			before := rssMB(old)
			pid, took := r.upgrade(t)
			now := m.sessions(t)
			t.Logf("upgrade call %s; memory %.0f MB before, old %.0f MB + new %.0f MB after", took.Round(time.Millisecond), before, rssMB(old), rssMB(pid))
			for name, p := range all {
				_, conns, gap, gone := p.state()
				t.Logf("%-18s longest wait %s", name, gap.Round(time.Millisecond))
				if conns != 1 || gone != "" || gap > maxSwitchGap {
					t.Errorf("%s: %d connections, longest wait %s, %s", name, conns, gap, gone)
				}
				p.whole(t, name)
			}
			if c, n := src.conns.Load(), src.refused.Load(); c != 1 || n != 0 {
				t.Errorf("source connections %d, refused %d", c, n)
			}
			if twice := fetchedTwice(hsrc); len(twice) > 0 {
				t.Errorf("HLS segments read twice: %v", twice)
			}
			if p, n := r.previous(t); p != old || n != 2 {
				t.Errorf("status: the old process %d serves %d viewers", p, n)
			}
			for line, s := range now {
				if len(s) != 1 || s[0].Idle || len(was[line]) != 1 || s[0].Session != was[line][0].Session || s[0].Bytes <= was[line][0].Bytes {
					t.Errorf("line %d: Main sees %+v, before the update %+v", line, s, was[line])
				}
			}
			rep, _ := m.report()
			for _, cs := range rep.ChannelStates {
				if cs.Viewers != 2 {
					t.Errorf("channel %s has %d viewers in the report", cs.ID, cs.Viewers)
				}
			}
			if len(rep.Sessions) != 4 || rep.Viewers != 4 {
				t.Errorf("Main sees %d sessions, %d viewers", len(rep.Sessions), rep.Viewers)
			}
			all["TLS"].leave()
			all["HLS source, TLS"].leave()
			ends(t, "the old process without viewers", old, 15*time.Second)
			eventually(t, "the status to forget it", 5*time.Second, func() bool { p, _ := r.previous(t); return p == 0 })
			all["plain"].plays(t, "plain viewer after the old process ended")
			all["HLS source, plain"].plays(t, "the other plain viewer")
		})
	}
}

// paused is a player over plain HTTP that stays connected and reads nothing.
func (l *lbRig) paused(t *testing.T, line, num uint64) {
	t.Helper()
	get := func(path string) (c net.Conn, head string) {
		c, err := net.Dial("tcp", l.web)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		_ = c.(*net.TCPConn).SetReadBuffer(4096)
		fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: x\r\n\r\n", path)
		b := make([]byte, 600)
		n, _ := c.Read(b)
		return c, string(b[:n])
	}
	_, head := get(fmt.Sprintf("/live/%d.ts?t=%s", num, l.m.token(line, num)))
	_, loc, _ := strings.Cut(head, "Location: ")
	loc, _, _ = strings.Cut(loc, "\r\n")
	if _, head = get(loc); !strings.HasPrefix(head, "HTTP/1.1 200") {
		t.Fatalf("the paused viewer: %s", head)
	}
}

// TestChaosSwitchPaused: a paused player does not hold up the others.
func TestChaosSwitchPaused(t *testing.T) {
	src := newPlainSource(t, false)
	r := newLBRig(t, newFakeMain(t), nil, src.srv.URL+"/ch.ts")
	all := map[string]*player{"plain": r.watchTS(t, false, 1, 101), "TLS": r.watchTS(t, true, 2, 101)}
	r.paused(t, 3, 101)
	time.Sleep(16 * time.Second) // the sockets are full
	for _, p := range all {
		p.resetGap()
	}
	r.upgrade(t)
	for name, p := range all {
		p.plays(t, name)
		_, conns, gap, gone := p.state()
		t.Logf("%-6s longest wait %s", name, gap.Round(time.Millisecond))
		if conns != 1 || gone != "" || gap > maxSwitchGap {
			t.Errorf("%s: %d connections, longest wait %s, %s", name, conns, gap, gone)
		}
		p.whole(t, name)
	}
	if c, n := src.conns.Load(), src.refused.Load(); c != 1 || n != 0 {
		t.Errorf("source connections %d, refused %d", c, n)
	}
}

// TestChaosSwitchSegments: an HLS source with long segments and no viewer who
// stays with the old process: it passes on what it was downloading to the end.
func TestChaosSwitchSegments(t *testing.T) {
	const secs = 20
	for _, at := range []int{1, 7, 13} { // seconds into a segment
		t.Run(strconv.Itoa(at), func(t *testing.T) {
			t.Parallel()
			h := &tstest.HLS{Segs: tstest.HLSSegments(&tstest.Gen{FPS: 25, GOP: 50, KeySize: 100000, FrameSize: 30000, ADTS: true}, 9, 25*secs),
				Window: 5, Initial: 5, Target: secs, Start: time.Now()}
			srv := httptest.NewServer(h)
			t.Cleanup(srv.Close)
			r := newLBRig(t, newFakeMain(t), nil, srv.URL+"/live/index.m3u8")
			p := r.watchTS(t, false, 1, 101)
			time.Sleep(time.Duration(at) * time.Second)
			p.resetGap()
			old := r.cmd.Process.Pid
			r.upgrade(t)
			ends(t, "the old process", old, 60*time.Second)
			time.Sleep(3 * time.Second)
			_, conns, gap, gone := p.state()
			st := r.status(t)
			if conns != 1 || gone != "" || gap > maxSwitchGap || len(st.Channels) != 1 || st.Channels[0].Joints != 0 {
				t.Errorf("%d connections, longest wait %s %s; channels %+v", conns, gap, gone, st.Channels)
			}
			p.whole(t, "the viewer")
			if twice := fetchedTwice(h); len(twice) > 0 {
				t.Errorf("segments read twice: %v", twice)
			}
		})
	}
}

// TestChaosSwitchKick: what Main says of a viewer holds although another
// process serves it: a kick, a revoked line, and the same session opened
// again end its old connection.
func TestChaosSwitchKick(t *testing.T) {
	src := newPlainSource(t, false)
	m := newFakeMain(t)
	r := newLBRig(t, m, nil, src.srv.URL+"/ch.ts")
	kicked, revoked, stays := r.watchTS(t, true, 1, 101), r.watchTS(t, true, 2, 101), r.watchTS(t, true, 3, 101)
	old := r.cmd.Process.Pid
	r.upgrade(t)
	stays.plays(t, "the viewer over TLS")
	if _, n := r.previous(t); n != 3 {
		t.Fatalf("%d viewers in the old process", n)
	}
	eventually(t, "the new process at Main", 10*time.Second, func() bool {
		return m.hub.Send(testLB, uplink.Message{Type: uplink.MsgClose, Close: []uplink.SessionClose{{Session: kicked.session(), At: time.Now()}}})
	})
	eventually(t, "the kicked viewer to go", 5*time.Second, func() bool { _, _, _, gone := kicked.state(); return strings.HasPrefix(gone, "403") })
	m.hub.Send(testLB, uplink.Message{Type: uplink.MsgRevoke, Revoke: map[uint64]time.Time{2: time.Now()}})
	eventually(t, "the expired line to go", 5*time.Second, func() bool { _, _, _, gone := revoked.state(); return strings.HasPrefix(gone, "403") })
	if got := m.sessions(t); len(got) != 1 || len(got[3]) != 1 {
		t.Fatalf("Main sees %+v", got)
	}
	if _, conns, _, _ := stays.state(); conns != 1 {
		t.Fatalf("the other viewer needed %d connections", conns)
	}
	if _, n := r.previous(t); n != 1 {
		t.Fatalf("%d viewers in the old process", n)
	}
	// the same session on a second connection: the first one ends
	req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("https://%s/live/101.ts?s=%s", r.play, stays.session()), nil)
	resp, err := insecure().Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("the session again: %v %v", resp, err)
	}
	defer resp.Body.Close()
	ends(t, "the old process without viewers", old, 15*time.Second)
	if got := m.sessions(t); len(got) != 1 || len(got[3]) != 1 {
		t.Fatalf("Main sees %+v", got)
	}
}

// TestChaosSwitchChain updates again and again while viewers over TLS stay:
// never more than two processes last, a viewer comes back at most once per
// update, and the provider sees one connection.
func TestChaosSwitchChain(t *testing.T) {
	src := newPlainSource(t, false)
	m := newFakeMain(t)
	r := newLBRig(t, m, nil, src.srv.URL+"/ch.ts")
	first, plain := r.watchTS(t, true, 1, 101), r.watchTS(t, false, 2, 101)
	pids := []int{r.cmd.Process.Pid}
	var later []*player
	for i := range 3 {
		pid, _ := r.upgrade(t)
		pids = append(pids, pid)
		if i > 0 {
			ends(t, "the process before the last one", pids[i-1], 10*time.Second)
		}
		first.plays(t, "the viewer over TLS")
		for _, p := range later {
			p.plays(t, "a later viewer over TLS")
		}
		later = append(later, r.watchTS(t, true, uint64(10+i), 101)) // of the newest process
		if p, n := r.previous(t); p != pids[i] || n == 0 {
			t.Fatalf("after update %d: process %d serves %d viewers", i+1, p, n)
		}
	}
	if _, conns, _, gone := first.state(); conns > 2 || gone != "" {
		// it stays at the first update, comes back at the second (to the newest
		// process) and stays at the third
		t.Errorf("the viewer needed %d connections %s", conns, gone)
	}
	if _, conns, gap, _ := plain.state(); conns != 1 || gap > maxSwitchGap {
		t.Errorf("the plain viewer needed %d connections, longest wait %s", conns, gap)
	}
	plain.whole(t, "plain")
	if c, n := src.conns.Load(), src.refused.Load(); c != 1 || n != 0 {
		t.Errorf("source connections %d, refused %d", c, n)
	}
	if got := m.sessions(t); len(got) != 5 {
		t.Errorf("Main sees %+v", got)
	}
}

// TestChaosSwitchBroken: a new program that does not start, and one that
// fails after the handoff, change nothing for a viewer over TLS; the update
// that follows works.
func TestChaosSwitchBroken(t *testing.T) {
	src := newPlainSource(t, false)
	m := newFakeMain(t)
	r := newLBRig(t, m, nil, src.srv.URL+"/ch.ts")
	over := r.watchTS(t, true, 1, 101)
	if err := os.WriteFile(r.exe+".broken", []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(r.exe+".broken", r.exe); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(binDirAgent(), "upgrade", "-config", r.cfg).CombinedOutput(); err == nil {
		t.Fatalf("upgrade to a broken program succeeded: %s", out)
	}
	over.plays(t, "the viewer after the broken program")
	if c := src.conns.Load(); c != 1 {
		t.Fatalf("source connections %d", c)
	}
	over.whole(t, "after the broken program")

	copyFile(t, binDirAgent(), r.exe)
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	good, _ := os.ReadFile(r.cfg)
	if err := os.WriteFile(r.cfg, []byte(strings.Replace(string(good), r.addr, taken.Addr().String(), 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if out, err := r.run("upgrade", "-config", r.cfg); err == nil || !strings.Contains(out, "rolled back") {
			t.Fatalf("upgrade: %v\n%s", err, out)
		}
		over.plays(t, "the viewer after the rollback")
	}
	if _, conns, gap, gone := over.state(); conns != 1 || gone != "" {
		t.Fatalf("the viewer needed %d connections, longest wait %s %s", conns, gap, gone)
	}
	// each rollback closed the source's connection, then opened it once
	if c := src.conns.Load(); c != 3 {
		t.Errorf("source connections %d", c)
	}
	if got := m.sessions(t); len(got) != 1 || got[1][0].Idle {
		t.Errorf("Main sees %+v", got)
	}

	if err := os.WriteFile(r.cfg, good, 0o600); err != nil {
		t.Fatal(err)
	}
	r.upgrade(t)
	over.plays(t, "the viewer after the update")
	if _, conns, _, _ := over.state(); conns != 1 {
		t.Errorf("the viewer needed %d connections", conns)
	}
	if c := src.conns.Load(); c != 3 {
		t.Errorf("source connections %d", c)
	}
}

// TestChaosSwitchStop stops the service while two processes run: systemd
// signals the main one only, and both end. The same when the main process
// dies.
func TestChaosSwitchStop(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		t.Run(sig.String(), func(t *testing.T) {
			src := newPlainSource(t, false)
			r := newLBRig(t, newFakeMain(t), nil, src.srv.URL+"/ch.ts")
			over := r.watchTS(t, true, 1, 101)
			old := r.cmd.Process.Pid
			pid, _ := r.upgrade(t)
			over.plays(t, "the viewer over TLS")
			if err := syscall.Kill(pid, sig); err != nil {
				t.Fatal(err)
			}
			ends(t, "the new process", pid, 10*time.Second)
			ends(t, "the old process", old, 10*time.Second)
			if left, _ := filepath.Glob(filepath.Join(r.hlsDir, "*")); sig == syscall.SIGTERM && len(left) > 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

// TestChaosSwitchTime: the old process ends its viewers when their time is
// over, also when it is switched off; they come back with their session.
func TestChaosSwitchTime(t *testing.T) {
	for _, keep := range []int{4, -1} {
		t.Run(strconv.Itoa(keep), func(t *testing.T) {
			src := newPlainSource(t, false)
			m := newFakeMain(t)
			r := newLBRig(t, m, map[string]any{"upgrade_keep_seconds": keep}, src.srv.URL+"/ch.ts")
			over := r.watchTS(t, true, 1, 101)
			sid := over.session()
			old := r.cmd.Process.Pid
			r.upgrade(t)
			if _, n := r.previous(t); n != map[int]int{4: 1, -1: 0}[keep] {
				t.Errorf("%d viewers in the old process", n)
			}
			ends(t, "the old process", old, 20*time.Second)
			over.plays(t, "the viewer that came back")
			_, conns, _, gone := over.state()
			if got := m.sessions(t); conns != 2 || gone != "" || len(got[1]) != 1 || got[1][0].Session != sid {
				t.Errorf("%d connections %s, Main sees %+v", conns, gone, got)
			}
			if c, n := src.conns.Load(), src.refused.Load(); c != 1 || n != 0 {
				t.Errorf("source connections %d, refused %d", c, n)
			}
		})
	}
}

// TestChaosSwitchOldVersion updates from an older release's agent to this one
// and back. IPTVOS_OLD_AGENT is that program (with its worker beside it);
// without it the test is skipped: the units of the handover cover the fields
// an older agent does not know.
func TestChaosSwitchOldVersion(t *testing.T) {
	prev := os.Getenv("IPTVOS_OLD_AGENT")
	if prev == "" {
		t.Skip("IPTVOS_OLD_AGENT is not set")
	}
	src := newPlainSource(t, false)
	m := newFakeMain(t)
	r := newLBRig(t, m, nil, src.srv.URL+"/ch.ts")
	plain, over := r.watchTS(t, false, 1, 101), r.watchTS(t, true, 2, 101)
	swap := func(prog string) {
		t.Helper()
		before := []int{}
		r.mu.Lock()
		before = slices.Clone(r.pids)
		r.mu.Unlock()
		copyFile(t, prog, r.exe)
		out, err := r.run("upgrade", "-config", r.cfg)
		got := pidRe.FindStringSubmatch(out)
		if err != nil || got == nil {
			t.Fatalf("upgrade: %v\n%s", err, out)
		}
		pid, _ := strconv.Atoi(got[1])
		r.adopt(pid)
		plain.plays(t, "the plain viewer")
		over.plays(t, "the viewer over TLS")
		ends(t, "the process before", before[len(before)-1], 70*time.Second)
		t.Logf("to %s: source connections %d", prog, src.conns.Load())
	}
	swap(prev)
	swap(binDirAgent())
	if _, conns, _, gone := plain.state(); conns != 1 || gone != "" {
		t.Errorf("the plain viewer needed %d connections %s", conns, gone)
	}
	if _, conns, _, gone := over.state(); conns != 3 || gone != "" {
		t.Errorf("the viewer over TLS needed %d connections %s", conns, gone)
	}
	if got := m.sessions(t); len(got) != 2 {
		t.Errorf("Main sees %+v", got)
	}
}
