package streamlink

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeUpdater plays the root updater of a server (lbinstall.sh
// auto-update): it takes the agent's request and calls do with the version.
func fakeUpdater(t *testing.T, l *testLB, do func(version string)) {
	t.Helper()
	stop := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(stop) }) })
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(30 * time.Millisecond):
			}
			b, err := os.ReadFile(filepath.Join(l.updDir, "request"))
			if err != nil {
				continue
			}
			_ = os.Remove(filepath.Join(l.updDir, "request"))
			do(strings.TrimSpace(string(b)))
		}
	}()
}

func writeResult(t *testing.T, l *testLB, line string) {
	if err := os.WriteFile(filepath.Join(l.updDir, "result"), []byte(line+"\n"), 0o640); err != nil {
		t.Error(err)
	}
}

// After an update of the panel its load balancers follow, one after the
// other (#181): one that can hands over to the new version, one without an
// updater and one whose update would make viewers reconnect keep theirs and
// say why; Main is never touched.
func TestLoadBalancersFollowThePanelsVersion(t *testing.T) {
	var auto atomic.Bool
	auto.Store(true)
	r := newRig(t, func(o *Options) {
		o.Version = "2.1.0"
		o.AutoUpdateAgents = auto.Load
		o.UpdateDelay, o.UpdateEvery, o.UpdateTimeout = 100*time.Millisecond, 200*time.Millisecond, 10*time.Second
	})
	r.lbVersion, r.lbUpdater = "2.0.0", true
	ok := r.addServer("lb-ok")
	refuses := r.addServer("lb-refuses")
	r.lbUpdater = false
	old := r.addServer("lb-old")
	r.lbVersion = "2.1.0"
	current := r.addServer("lb-current")

	var mu sync.Mutex
	updating, maxAtOnce := 0, 0
	begin := func() {
		mu.Lock()
		updating++
		maxAtOnce = max(maxAtOnce, updating)
		mu.Unlock()
	}
	end := func() {
		mu.Lock()
		updating--
		mu.Unlock()
	}
	fakeUpdater(t, ok, func(v string) {
		begin()
		defer end()
		if v != "2.1.0" {
			t.Errorf("asked for %q", v)
		}
		writeResult(t, ok, "running "+v)
		time.Sleep(300 * time.Millisecond)
		// the handover: a new process of the new version takes over
		ok.kill()
		ok.version = v
		ok.restart()
		writeResult(t, ok, "done "+v+" updated")
	})
	fakeUpdater(t, refuses, func(v string) {
		begin()
		defer end()
		time.Sleep(300 * time.Millisecond)
		writeResult(t, refuses, "failed "+v+" 50 the agent would have to restart (new storage): viewers would reconnect")
	})

	waitUntil(t, "the rollout", 30*time.Second, func() bool {
		ro, err := r.e.AgentRollout(r.ctx)
		if err != nil {
			t.Fatal(err)
		}
		states := map[string]string{}
		for _, u := range ro.Updates {
			states[u.Name] = u.State + "/" + u.Reason
		}
		return states["lb-ok"] == UpdUpdated+"/" && states["lb-refuses"] == UpdFailed+"/"+ReasonWouldInterrupt &&
			states["lb-old"] == UpdSkipped+"/"+ReasonNoUpdater
	})
	mu.Lock()
	if maxAtOnce != 1 {
		t.Fatalf("%d servers updated at once", maxAtOnce)
	}
	mu.Unlock()

	ro, _ := r.e.AgentRollout(r.ctx)
	if ro.Total != 4 || ro.Current != 2 || ro.Target != "2.1.0" || !ro.Auto {
		t.Fatalf("rollout %+v", ro)
	}
	for _, u := range ro.Updates {
		if u.ServerID == current.id {
			t.Fatal("a server on the version was asked")
		}
	}
	log := strings.Join(ro.LogLines(), "\n")
	for _, want := range []string{"==> Load balancer lb-ok: agent updated to 2.1.0", "==> Load balancer lb-old: skipped: its agent cannot update itself yet",
		"==> Load balancer lb-refuses: update failed: viewers would reconnect"} {
		if !strings.Contains(log, want) {
			t.Fatalf("log without %q:\n%s", want, log)
		}
	}

	// the servers that keep their version say why, on the list and as an incident
	views := r.servers()
	issue := func(id uint32, kind string) *ServerIssue {
		for _, is := range views[id].Issues {
			if is.Kind == kind {
				return &is
			}
		}
		return nil
	}
	if is := issue(old.id, IssueUpdateNeeded); is == nil || is.Reason != ReasonNoUpdater || !is.Alarm {
		t.Fatalf("lb-old: %+v", views[old.id].Issues)
	}
	if is := issue(refuses.id, IssueUpdateFailed); is == nil || is.Reason != ReasonWouldInterrupt || !strings.Contains(is.Detail, "viewers would reconnect") {
		t.Fatalf("lb-refuses: %+v", views[refuses.id].Issues)
	}
	if len(views[ok.id].Issues) != 0 || views[ok.id].AgentVersion != "2.1.0" {
		t.Fatalf("lb-ok: %s %+v", views[ok.id].AgentVersion, views[ok.id].Issues)
	}
	alarms, err := r.e.ServerIssues(r.ctx)
	if err != nil || len(alarms) != 2 {
		t.Fatalf("alarms %+v %v", alarms, err)
	}
	d, err := r.e.Dashboard(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]int{}
	for _, p := range d.Problems {
		keys[p.Key]++
	}
	if keys[IssueKey(IssueUpdateNeeded)] != 1 || keys[IssueKey(IssueUpdateFailed)] != 1 || keys["admin.dash_p_agents_behind"] != 0 {
		t.Fatalf("dashboard problems %v", keys)
	}

	// a refused server is not asked again for this version
	time.Sleep(600 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(refuses.updDir, "request")); err == nil {
		t.Fatal("asked again")
	}

	// switched off: nothing is asked, the servers behind say so
	auto.Store(false)
	r.e.upd.mu.Lock()
	r.e.upd.target = "" // a new version's rollout
	r.e.upd.mu.Unlock()
	waitUntil(t, "auto off", 10*time.Second, func() bool {
		for _, is := range r.servers()[old.id].Issues {
			if is.Kind == IssueUpdateNeeded && is.Reason == ReasonAutoOff {
				return true
			}
		}
		return false
	})
}

// A load balancer whose updater found no release file on Main (exit 23:
// Main did not keep that version, or not yet for its architecture) is
// skipped, not failed for the version: a later round asks it again, and
// once Main has the file it updates.
func TestRolloutRetriesWhenMainLacksTheRelease(t *testing.T) {
	r := newRig(t, func(o *Options) {
		o.Version = "2.1.0"
		o.UpdateDelay, o.UpdateEvery, o.UpdateTimeout = 100*time.Millisecond, 200*time.Millisecond, 10*time.Second
	})
	r.lbVersion, r.lbUpdater = "2.0.0", true
	lb := r.addServer("lb-arm")
	var asked atomic.Int32
	fakeUpdater(t, lb, func(v string) {
		if asked.Add(1) == 1 {
			time.Sleep(updateQuiet + 200*time.Millisecond)
			writeResult(t, lb, "failed "+v+" 23 the panel keeps no such release file: iptvos-panel-"+v+"-linux-arm64.tar.gz")
			return
		}
		lb.kill()
		lb.version = v
		lb.restart()
		writeResult(t, lb, "done "+v+" updated")
	})
	waitUntil(t, "skipped, not failed", 20*time.Second, func() bool {
		ro, _ := r.e.AgentRollout(r.ctx)
		for _, u := range ro.Updates {
			if u.Name == "lb-arm" && u.State == UpdFailed {
				t.Fatalf("failed for good: %+v", u)
			}
		}
		return asked.Load() >= 2
	})
	waitUntil(t, "updated on a later round", 20*time.Second, func() bool {
		ro, _ := r.e.AgentRollout(r.ctx)
		for _, u := range ro.Updates {
			if u.Name == "lb-arm" {
				return u.State == UpdUpdated
			}
		}
		return false
	})
}

// A release that fails on the first server does not reach the next one; once
// a server runs it (updated by hand), the rollout goes on.
func TestRolloutStopsAtAFailure(t *testing.T) {
	r := newRig(t, func(o *Options) {
		o.Version = "2.1.0"
		o.UpdateDelay, o.UpdateEvery, o.UpdateTimeout = 2*time.Second, 200*time.Millisecond, 20*time.Second
	})
	r.lbVersion, r.lbUpdater = "2.0.0", true
	lbs := map[string]*testLB{}
	var fails, asked atomic.Int32
	var broken atomic.Value
	for _, name := range []string{"lb-1", "lb-2", "lb-3"} {
		lb := r.addServer(name)
		lbs[name] = lb
		fakeUpdater(t, lb, func(v string) {
			asked.Add(1)
			if fails.Add(1) == 1 {
				broken.Store(name)
				time.Sleep(updateQuiet + 200*time.Millisecond)
				writeResult(t, lb, "failed "+v+" 1 the new agent did not start")
				return
			}
			lb.kill()
			lb.version = v
			lb.restart()
			writeResult(t, lb, "done "+v+" updated")
		})
	}
	states := func() map[string]string {
		ro, err := r.e.AgentRollout(r.ctx)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]string{}
		for _, u := range ro.Updates {
			m[u.Name] = u.State + "/" + u.Reason
		}
		return m
	}
	count := func(state string) (n int) {
		for _, s := range states() {
			if s == state {
				n++
			}
		}
		return n
	}
	waitUntil(t, "one failed, two held", 30*time.Second, func() bool {
		return count(UpdFailed+"/"+ReasonUpdateFailed) == 1 && count(UpdSkipped+"/"+ReasonHeld) == 2
	})
	time.Sleep(time.Second)
	if n := asked.Load(); n != 1 {
		t.Fatalf("%d servers were asked", n)
	}
	held := ""
	for name, s := range states() {
		if s == UpdSkipped+"/"+ReasonHeld {
			held = name
		}
	}
	var is *ServerIssue
	for _, x := range r.servers()[lbs[held].id].Issues {
		if x.Kind == IssueUpdateNeeded {
			is = &x
		}
	}
	if is == nil || is.Reason != ReasonHeld {
		t.Fatalf("a held server says %+v", is)
	}
	// the failed one is updated by hand
	lb := lbs[broken.Load().(string)]
	lb.kill()
	lb.version = "2.1.0"
	lb.restart()
	waitUntil(t, "the rest follows", 40*time.Second, func() bool { return count(UpdUpdated+"/") == 3 })
}

// An agent that comes up on the new version, reports and dies is a failure,
// and stays one: the next server is not asked.
func TestRolloutStopsWhenTheNewAgentDies(t *testing.T) {
	r := newRig(t, func(o *Options) {
		o.Version = "2.1.0"
		o.UpdateDelay, o.UpdateEvery, o.UpdateTimeout = 2*time.Second, 200*time.Millisecond, 20*time.Second
	})
	r.lbVersion, r.lbUpdater = "2.0.0", true
	var asked atomic.Int32
	for _, name := range []string{"lb-1", "lb-2"} {
		lb := r.addServer(name)
		fakeUpdater(t, lb, func(v string) {
			asked.Add(1)
			lb.kill()
			lb.version = v
			lb.restart()
			waitUntil(t, "its first report", 10*time.Second, func() bool {
				n, _ := r.e.lbOne(lb.id)
				return n.rep.AgentVersion == v
			})
			lb.kill()
		})
	}
	states := func() string {
		ro, err := r.e.AgentRollout(r.ctx)
		if err != nil {
			t.Fatal(err)
		}
		var l []string
		for _, u := range ro.Updates {
			l = append(l, u.State+"/"+u.Reason)
		}
		sort.Strings(l)
		return strings.Join(l, " ")
	}
	want := UpdFailed + "/" + ReasonTimeout + " " + UpdSkipped + "/" + ReasonHeld
	waitUntil(t, "one failed, one held", 40*time.Second, func() bool { return states() == want })
	time.Sleep(2 * time.Second)
	if s := states(); s != want || asked.Load() != 1 {
		t.Fatalf("%d asked, %s", asked.Load(), s)
	}
}
