package chaos

import (
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// goesOn waits until the player gets data; why: what it is refused with.
func (p *player) goesOn(wait time.Duration) (ok bool, why string) {
	got := func() int64 { p.mu.Lock(); defer p.mu.Unlock(); return int64(p.bytes) }
	for from, until := got(), time.Now().Add(wait); time.Now().Before(until); time.Sleep(50 * time.Millisecond) {
		_, _, _, why = p.state()
		if why == "" && got() > from+50_000 {
			return true, ""
		}
		if strings.HasPrefix(why, "403") {
			return false, why
		}
	}
	return false, why
}

// TestChaosRandomKill: one of the two processes is killed at a random moment
// during or after an update, and the service manager does what it does. All
// viewers play again each time, and no processes pile up. IPTVOS_KILL_ROUNDS:
// how often.
func TestChaosRandomKill(t *testing.T) {
	rounds := load("IPTVOS_KILL_ROUNDS", 4)
	src := newPlainSource(t, false)
	hsrc, hurl := newHLSSource(t)
	hsrc.Segs = tstest.HLSSegments(&tstest.Gen{FPS: 25, GOP: 25, ADTS: true}, 1200, 50)
	r := newLBRig(t, newFakeMain(t), nil, src.srv.URL+"/ch.ts", hurl)
	type seat struct {
		tls bool
		ch  uint64
	}
	players := map[seat]*player{}
	line := uint64(0)
	sit := func(s seat) { line++; players[s] = r.watchTS(t, s.tls, line, s.ch) }
	for _, s := range []seat{{false, 101}, {true, 101}, {false, 102}, {true, 102}} {
		sit(s)
	}
	main := r.cmd.Process.Pid
	kinds, renewed, slowest := map[string]int{}, 0, time.Duration(0)
	for i := range rounds {
		killNew, during := rand.IntN(2) == 0, rand.IntN(3) != 0
		wait := time.Duration(rand.IntN(400)) * time.Millisecond
		type res struct {
			out string
			err error
		}
		call := make(chan res, 1)
		go func() { out, err := r.run("upgrade", "-config", r.cfg); call <- res{out, err} }()
		next, shot, kind := 0, 0, "none" // shot may stay a zombie
		kill := func(which string) {
			kind, shot = which, main
			if strings.HasPrefix(which, "new") {
				shot = next
			}
			_ = syscall.Kill(shot, syscall.SIGKILL)
		}
		if during {
			time.Sleep(wait)
			kids, _ := osExec("pgrep", "-P", strconv.Itoa(main), "iptv-agent")
			next, _ = strconv.Atoi(strings.Fields(kids + " 0")[0])
			if !killNew {
				kill("old")
			} else if next > 0 {
				kill("new")
			}
		}
		got := <-call
		if f := pidRe.FindStringSubmatch(got.out); got.err == nil && f != nil {
			next, _ = strconv.Atoi(f[1])
			if !during {
				time.Sleep(wait)
				if killNew {
					kill("new, serving")
				} else {
					kill("old, left")
				}
			} else if kind == "new" {
				kind = "new, serving"
			}
		}
		if next > 0 {
			r.adopt(next)
		}
		time.Sleep(100 * time.Millisecond)
		lives := func(pid int) bool { return pid > 0 && pid != shot && alive(pid) }
		if kind == "old" && got.err != nil && lives(next) { // it serves now, or gives up
			eventually(t, fmt.Sprintf("round %d: the next process to serve or to end", i), 20*time.Second, func() bool {
				resp, err := http.Get("http://" + r.addr + "/healthz")
				if err == nil {
					resp.Body.Close()
				}
				return err == nil || !alive(next)
			})
		}
		switch {
		case lives(next):
			main = next
		case kind == "new, serving":
			ends(t, fmt.Sprintf("round %d: the old process", i), main, 15*time.Second)
			fallthrough
		case !lives(main):
			r.start()
			main = r.cmd.Process.Pid
		}
		began := time.Now()
		for s, p := range players {
			ok, why := p.goesOn(25 * time.Second)
			if !ok && strings.HasPrefix(why, "403") { // a fresh process knows no session: the player asks Main again
				renewed++
				client := insecure()
				eventually(t, fmt.Sprintf("round %d (%s, %s): channel %d for a new viewer", i, kind, wait, s.ch), 30*time.Second, func() bool {
					resp, err := client.Get(fmt.Sprintf("https://%s/live/%d.ts?t=%s", r.play, s.ch, r.m.token(900, s.ch)))
					if err != nil {
						return false
					}
					_, _ = io.CopyN(io.Discard, resp.Body, 1)
					resp.Body.Close()
					return resp.StatusCode == 200
				})
				sit(s)
				ok, why = players[s].goesOn(25 * time.Second)
			}
			if !ok {
				t.Fatalf("round %d (%s, %s): %+v does not play: %q\n%s", i, kind, wait, s, why, got.out)
			}
		}
		slowest = max(slowest, time.Since(began))
		kinds[kind]++
		n := 0
		r.mu.Lock()
		for _, pid := range r.pids {
			if alive(pid) {
				n++
			}
		}
		r.mu.Unlock()
		if n > 2 {
			t.Errorf("round %d: %d processes", i, n)
		}
	}
	t.Logf("%d rounds, killed %v; all play again after %s at most, %d new sessions; connections to the source %d, refused %d",
		rounds, kinds, slowest.Round(time.Millisecond), renewed, src.conns.Load(), src.refused.Load())
}
