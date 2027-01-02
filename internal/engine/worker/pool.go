package worker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Duration is a time.Duration written as "60m" in JSON.
type Duration time.Duration

// UnmarshalJSON reads "90s", "60m" and the like.
func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

// MarshalJSON writes the duration as a string.
func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(time.Duration(d).String()) }

// Config of the worker pool (the "workers" object of the agent config).
type Config struct {
	// Disabled reads TLS and RTSP sources in the agent's own process
	// (development only).
	Disabled bool `json:"disabled,omitempty"`
	// Binary is the worker program. Default: iptv-worker next to the agent's
	// executable.
	Binary string `json:"binary,omitempty"`
	// RuntimeDir holds the workers' sockets and pid files; tmpfs in
	// production. Default /run/iptvos/workers.
	RuntimeDir string `json:"runtime_dir,omitempty"`
	// PerWorker is the number of sessions per worker process. Default 50.
	PerWorker int `json:"per_worker,omitempty"`
	// OrphanTimeout: a worker without an agent this long exits. Default 60 min.
	OrphanTimeout Duration `json:"orphan_timeout,omitempty"`
	// RlimitASMB is the address-space limit of a worker (Linux). Default
	// 2048: a static Go worker maps about 1.3 GB of address space at start.
	RlimitASMB int `json:"rlimit_as_mb,omitempty"`
	// CAFile adds trusted root certificates (PEM) for the workers' TLS
	// (HTTPS and RTSPS).
	CAFile string `json:"ca_file,omitempty"`
}

// Rules of the pool; fixed by the 2.0 plan, variables for tests.
var (
	StopGrace       = 3 * time.Second  // SIGTERM, then SIGKILL
	CrashWindow     = 10 * time.Minute // crashes counted for quarantine
	CrashLimit      = 3                // crashes in CrashWindow that quarantine a channel
	WorkerIdle      = 30 * time.Second // an empty worker is stopped
	AdoptGrace      = 2 * time.Minute  // a session left by the last agent and not claimed is closed
	janitorInterval = time.Second
)

// Uses reports whether a source is read by a worker process: HTTPS, RTSP
// and RTSPS (an RTSP session cannot be handed over, so it must survive an
// agent restart); HLS over HTTPS too. Plain HTTP stays in the agent (an
// HLS playlist over HTTP that leads to HTTPS moves to a worker: Runner); an
// HTTPS file (MP4, FLV) goes to FFmpeg (source.ViaFFmpeg).
func Uses(spec source.Spec) bool {
	u, err := url.Parse(spec.URL)
	return err == nil && (u.Scheme == "https" || u.Scheme == "rtsp" || u.Scheme == "rtsps") && !source.ViaFFmpeg(spec)
}

// Pool starts, supervises and re-attaches worker processes (the agent's side).
type Pool struct {
	cfg Config
	log *slog.Logger

	spawnMu sync.Mutex
	mu      sync.Mutex
	workers map[string]*proc
	crashes map[string][]time.Time
	quar    map[string]bool
	memory  map[string][]byte // by source address: what its last session's reader remembers (Msg.Memory)
	gone    bool              // detached or shut down
	stop    chan struct{}
	stopped sync.Once
}

type proc struct {
	id, dir, dedicated string
	pid                int
	child              bool
	exited             chan struct{}
	ctl                *Conn
	ctlDone            chan struct{} // the control connection ended
	stopping           bool
	routes             bool                   // it reads through the proxies it is told (Msg.Routes)
	answered           map[string]func()      // session id → told when an answer came through its proxy
	events             map[string]chan Msg    // session id → its opened/ended messages
	sessions           map[string]string      // session id → channel, sessions of this agent
	adopted            map[string]SessionInfo // sessions left by the last agent, not claimed yet
	adoptedAt          time.Time
	emptySince         time.Time
	program            string    // the program it runs (program.go)
	outdated           time.Time // since when another one is installed; zero: it is this one
}

func (w *proc) load() int { return len(w.sessions) + len(w.adopted) }

// DefaultRuntimeDir is the workers' runtime directory by default.
const DefaultRuntimeDir = "/run/iptvos/workers"

// NewPool returns a pool; nothing starts until the first session.
func NewPool(cfg Config, log *slog.Logger) *Pool {
	if log == nil {
		log = slog.Default()
	}
	if cfg.RuntimeDir == "" {
		cfg.RuntimeDir = DefaultRuntimeDir
	}
	if cfg.PerWorker <= 0 {
		cfg.PerWorker = 50
	}
	if cfg.OrphanTimeout <= 0 {
		cfg.OrphanTimeout = Duration(60 * time.Minute)
	}
	if cfg.RlimitASMB <= 0 {
		cfg.RlimitASMB = 2048
	}
	if cfg.Binary == "" {
		if exe, err := os.Executable(); err == nil {
			cfg.Binary = filepath.Join(filepath.Dir(exe), "iptv-worker")
		}
	}
	p := &Pool{cfg: cfg, log: log.With("part", "workers"), workers: map[string]*proc{},
		crashes: map[string][]time.Time{}, quar: map[string]bool{}, memory: map[string][]byte{}, stop: make(chan struct{})}
	go programOf(cfg.Binary) // read before Adopt needs it
	go p.janitor()
	return p
}

// Config returns the pool's settings with defaults.
func (p *Pool) Config() Config { return p.cfg }

// Check reports a missing worker program or an unusable runtime directory.
func (p *Pool) Check() error {
	if p == nil {
		return nil
	}
	if st, err := os.Stat(p.cfg.Binary); err != nil || st.IsDir() {
		return fmt.Errorf("worker program %q not found", p.cfg.Binary)
	}
	if err := os.MkdirAll(p.cfg.RuntimeDir, 0o700); err != nil {
		return err
	}
	if len(p.cfg.RuntimeDir)+len("/w00000000/0000000000000000.sock") > 100 {
		return fmt.Errorf("runtime dir %q too long for Unix socket paths", p.cfg.RuntimeDir)
	}
	return nil
}

func randomID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Quarantined reports whether a channel runs on a worker of its own.
func (p *Pool) Quarantined(channel string) bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.quar[channel]
}

// WorkerInfo describes a worker process.
type WorkerInfo struct {
	ID        string
	PID       int
	Dedicated string
	Sessions  int
	Adopted   int
	Outdated  bool // another worker program is installed since: it gets no new session
	Channels  []string
}

// Workers lists the running workers.
func (p *Pool) Workers() []WorkerInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []WorkerInfo
	for _, w := range p.workers {
		if w.stopping {
			continue
		}
		wi := WorkerInfo{ID: w.id, PID: w.pid, Dedicated: w.dedicated, Sessions: len(w.sessions), Adopted: len(w.adopted), Outdated: !w.outdated.IsZero()}
		seen := map[string]bool{}
		for _, ch := range w.sessions {
			seen[ch] = true
		}
		for _, si := range w.adopted {
			seen[si.Channel] = true
		}
		for ch := range seen {
			wi.Channels = append(wi.Channels, ch)
		}
		sort.Strings(wi.Channels)
		out = append(out, wi)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Adopt re-attaches the workers a previous agent left in the runtime
// directory and collects the rest: a session whose channel and source are
// not in the configuration (known) is closed, a worker left without
// sessions is stopped, and a worker that does not answer is killed and its
// directory removed. It returns the channels that have sessions to resume.
func (p *Pool) Adopt(known func(channel, specHash string) bool) []string {
	entries, err := os.ReadDir(p.cfg.RuntimeDir)
	if err != nil {
		return nil
	}
	resume, program := map[string]bool{}, programOf(p.cfg.Binary)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(p.cfg.RuntimeDir, e.Name())
		w, hello, err := p.connect(dir, e.Name(), 2*time.Second)
		if err != nil {
			p.collectDead(dir)
			continue
		}
		w.pid, w.dedicated = hello.PID, hello.Dedicated
		w.exited = make(chan struct{})
		go pollExit(w.pid, w.exited)
		w.adoptedAt = time.Now()
		for _, si := range hello.Sessions {
			if known(si.Channel, si.SpecHash) && validID(si.ID) {
				w.adopted[si.ID] = si
				resume[si.Channel] = true
				continue
			}
			p.log.Info("closing a session not in the configuration", "worker", w.id, "channel", si.Channel)
			_ = w.ctl.Send(Msg{Op: OpClose, ID: si.ID})
		}
		p.look(w, program)
		p.mu.Lock()
		p.workers[w.id] = w
		adopted := len(w.adopted) // read before readCtl starts changing it
		empty := adopted == 0
		if w.dedicated != "" && !empty {
			p.quar[w.dedicated] = true
		}
		if empty {
			w.stopping = true
		}
		p.mu.Unlock()
		go p.readCtl(w)
		p.log.Info("worker re-attached", "worker", w.id, "pid", w.pid, "sessions", adopted)
		if empty {
			go p.stopProc(w)
		}
	}
	out := make([]string, 0, len(resume))
	for ch := range resume {
		out = append(out, ch)
	}
	sort.Strings(out)
	return out
}

// collectDead removes the directory of a worker that does not answer,
// killing it first when it still runs.
func (p *Pool) collectDead(dir string) {
	b, _ := os.ReadFile(filepath.Join(dir, pidName))
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if pid > 0 && alive(pid) {
		if isWorker(pid, dir) {
			p.log.Warn("killing a worker that does not answer", "pid", pid, "dir", dir)
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		} else {
			p.log.Warn("a pid file names a process that is not a worker of this directory; left alone", "pid", pid, "dir", dir)
		}
	}
	_ = os.RemoveAll(dir)
}

// connect dials a worker's control socket and says hello.
func (p *Pool) connect(dir, id string, wait time.Duration) (*proc, Msg, error) {
	c, err := net.DialTimeout("unix", filepath.Join(dir, ctlName), wait)
	if err != nil {
		return nil, Msg{}, err
	}
	conn := NewConn(c)
	if err := conn.Send(Msg{Op: OpHello, Version: Version, Counts: true}); err != nil {
		c.Close()
		return nil, Msg{}, err
	}
	_ = c.SetReadDeadline(time.Now().Add(wait))
	var m Msg
	for {
		if m, err = conn.Recv(); err != nil {
			c.Close()
			return nil, Msg{}, err
		}
		if m.Op == OpHello {
			break
		}
	}
	_ = c.SetReadDeadline(time.Time{})
	if m.Version != Version {
		c.Close()
		return nil, Msg{}, fmt.Errorf("worker protocol %d, want %d", m.Version, Version)
	}
	w := &proc{id: id, dir: dir, ctl: conn, ctlDone: make(chan struct{}), events: map[string]chan Msg{}, routes: m.Routes, answered: map[string]func(){},
		sessions: map[string]string{}, adopted: map[string]SessionInfo{}, emptySince: time.Now()}
	w.program = readMark(dir, programName)
	return w, m, nil
}

// spawn starts a worker process.
func (p *Pool) spawn(dedicated string) (*proc, error) {
	if err := p.Check(); err != nil {
		return nil, err
	}
	id := "w" + randomID(4)
	dir := filepath.Join(p.cfg.RuntimeDir, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	logf, err := os.OpenFile(filepath.Join(dir, logName), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	defer logf.Close()
	args := []string{"-dir", dir, "-id", id, "-orphan", time.Duration(p.cfg.OrphanTimeout).String(),
		"-rlimit-as-mb", strconv.Itoa(p.cfg.RlimitASMB)}
	if dedicated != "" {
		args = append(args, "-dedicated", dedicated)
	}
	if p.cfg.CAFile != "" {
		args = append(args, "-ca-file", p.cfg.CAFile)
	}
	if err := os.WriteFile(filepath.Join(dir, programName), []byte(programOf(p.cfg.Binary)), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	cmd := exec.Command(p.cfg.Binary, args...)
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // survives the agent's process group
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		w, hello, err := p.connect(dir, id, time.Second)
		if err == nil {
			w.pid, w.child, w.exited, w.dedicated = cmd.Process.Pid, true, exited, hello.Dedicated
			go p.readCtl(w)
			p.log.Info("worker started", "worker", id, "pid", w.pid, "dedicated", dedicated)
			return w, nil
		}
		select {
		case <-exited:
			_ = os.RemoveAll(dir)
			return nil, fmt.Errorf("worker exited at start (see %s): %w", filepath.Join(dir, logName), err)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-exited
			_ = os.RemoveAll(dir)
			return nil, fmt.Errorf("worker did not start: %w", err)
		}
	}
}

// readCtl dispatches a worker's messages; when the connection ends without
// the pool stopping the worker, the worker crashed.
func (p *Pool) readCtl(w *proc) {
	for {
		m, err := w.ctl.Recv()
		if err != nil {
			break
		}
		if m.Op == OpAnswered {
			p.mu.Lock()
			f := w.answered[m.ID]
			p.mu.Unlock()
			if f != nil {
				f()
			}
			continue
		}
		if m.Op != OpOpened && m.Op != OpEnded {
			continue
		}
		p.mu.Lock()
		ev := w.events[m.ID]
		if m.Op == OpEnded {
			delete(w.adopted, m.ID)
		}
		p.mu.Unlock()
		if ev != nil {
			select {
			case ev <- m:
			default:
			}
		}
	}
	w.ctl.Close()
	p.mu.Lock()
	crashed := !w.stopping && !p.gone
	w.stopping = true // no new session goes to it
	close(w.ctlDone)
	var blamed []string
	if crashed {
		b, _ := os.ReadFile(filepath.Join(w.dir, crashName))
		if ch := strings.TrimSpace(string(b)); ch != "" {
			blamed = []string{ch}
		} else { // no session named itself: every channel on it counts
			seen := map[string]bool{}
			for _, ch := range w.sessions {
				seen[ch] = true
			}
			for _, si := range w.adopted {
				seen[si.Channel] = true
			}
			for ch := range seen {
				blamed = append(blamed, ch)
			}
		}
		now := time.Now()
		for _, ch := range blamed {
			ts := append(p.crashes[ch], now)
			for len(ts) > 0 && now.Sub(ts[0]) > CrashWindow {
				ts = ts[1:]
			}
			p.crashes[ch] = ts
			if len(ts) >= CrashLimit && !p.quar[ch] {
				p.quar[ch] = true
				p.log.Warn("channel quarantined: it crashed its worker too often", "channel", ch, "crashes", len(ts), "within", CrashWindow)
			}
		}
	}
	p.mu.Unlock()
	if crashed {
		p.log.Error("worker crashed", "worker", w.id, "pid", w.pid, "blamed", blamed)
		go p.stopProc(w) // kills what is left of it and removes its directory
	}
}

// stopProc stops a worker: SIGTERM to its process group, SIGKILL after
// StopGrace; then its directory is removed.
func (p *Pool) stopProc(w *proc) {
	p.mu.Lock()
	w.stopping = true
	p.mu.Unlock()
	select {
	case <-w.exited:
	default:
		_ = syscall.Kill(-w.pid, syscall.SIGTERM)
		select {
		case <-w.exited:
		case <-time.After(StopGrace):
			p.log.Warn("worker did not stop in time, killing it", "worker", w.id, "pid", w.pid)
			_ = syscall.Kill(-w.pid, syscall.SIGKILL)
			select {
			case <-w.exited:
			case <-time.After(5 * time.Second):
			}
		}
	}
	w.ctl.Close()
	_ = os.RemoveAll(w.dir)
	p.mu.Lock()
	if p.workers[w.id] == w {
		delete(p.workers, w.id)
	}
	p.mu.Unlock()
}

// pollExit closes exited when pid is gone (a worker that is not our child).
func pollExit(pid int, exited chan struct{}) {
	for alive(pid) {
		time.Sleep(100 * time.Millisecond)
	}
	close(exited)
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	// a zombie answers kill(0) but is gone (Linux: state Z in /proc)
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		if i := strings.LastIndexByte(string(b), ')'); i >= 0 && i+2 < len(b) && b[i+2] == 'Z' {
			return false
		}
	}
	return true
}

// isWorker checks (Linux) that pid runs a worker for dir; elsewhere it
// cannot tell and says no, so an unknown process is never killed.
func isWorker(pid int, dir string) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	args := strings.Split(string(b), "\x00")
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-dir" && args[i+1] == dir {
			return true
		}
	}
	return false
}

func (p *Pool) janitor() {
	t := time.NewTicker(janitorInterval)
	defer t.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-t.C:
		}
		now, program := time.Now(), programOf(p.cfg.Binary)
		for _, w := range p.list() {
			p.look(w, program)
		}
		var idle []*proc
		type closeReq struct {
			w  *proc
			id string
		}
		var closes []closeReq
		p.mu.Lock()
		for _, w := range p.workers {
			if w.stopping {
				continue
			}
			if len(w.adopted) > 0 && now.Sub(w.adoptedAt) >= AdoptGrace {
				for id, si := range w.adopted {
					p.log.Info("closing a session the last agent left and no channel took", "worker", w.id, "channel", si.Channel)
					closes = append(closes, closeReq{w, id})
					delete(w.adopted, id)
				}
			}
			if w.load() > 0 {
				w.emptySince = now
			} else if now.Sub(w.emptySince) >= WorkerIdle || !w.outdated.IsZero() {
				w.stopping = true
				idle = append(idle, w)
			}
		}
		p.mu.Unlock()
		for _, c := range closes { // outside the lock: a stuck worker must not block the pool
			_ = c.w.ctl.Send(Msg{Op: OpClose, ID: c.id})
		}
		for _, w := range idle {
			p.log.Info("stopping an idle worker", "worker", w.id)
			go p.stopProc(w)
		}
	}
}

// LetGo is the first half of Detach: no session is closed any more, those that
// are read can still be handed over.
func (p *Pool) LetGo() {
	if p == nil {
		return
	}
	p.stopped.Do(func() { close(p.stop) })
	p.mu.Lock()
	p.gone = true
	p.mu.Unlock()
}

// Detach lets go of the workers without stopping them or their sessions,
// as when the agent exits for an upgrade: the next agent re-attaches.
func (p *Pool) Detach() {
	if p == nil {
		return
	}
	p.LetGo()
	p.mu.Lock()
	ws := make([]*proc, 0, len(p.workers))
	for _, w := range p.workers {
		ws = append(ws, w)
	}
	p.mu.Unlock()
	for _, w := range ws {
		w.ctl.Close()
	}
}

// Shutdown stops every worker and its sessions.
func (p *Pool) Shutdown() {
	if p == nil {
		return
	}
	p.stopped.Do(func() { close(p.stop) })
	p.mu.Lock()
	p.gone = true
	ws := make([]*proc, 0, len(p.workers))
	for _, w := range p.workers {
		ws = append(ws, w)
	}
	p.mu.Unlock()
	var wg sync.WaitGroup
	for _, w := range ws {
		wg.Add(1)
		go func() { defer wg.Done(); p.stopProc(w) }()
	}
	wg.Wait()
}

// place finds a worker with room for a session of channel and reserves the
// slot, starting a worker when none has room. A quarantined channel gets a
// worker of its own.
func (p *Pool) place(channel, id string, ev chan Msg, routed bool) (*proc, error) {
	find := func() *proc {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.gone {
			return nil
		}
		ded := ""
		if p.quar[channel] {
			ded = channel
		}
		var best *proc
		for _, w := range p.workers {
			if w.stopping || !w.outdated.IsZero() || w.dedicated != ded || w.load() >= p.cfg.PerWorker || (routed && !w.routes) {
				continue // a worker of before the proxies would read a routed source directly
			}
			if best == nil || w.load() > best.load() || (w.load() == best.load() && w.id < best.id) { // fill the fullest first
				best = w
			}
		}
		if best != nil {
			best.sessions[id] = channel
			best.events[id] = ev
		}
		return best
	}
	if w := find(); w != nil {
		return w, nil
	}
	p.spawnMu.Lock()
	defer p.spawnMu.Unlock()
	if w := find(); w != nil {
		return w, nil
	}
	if p.isGone() {
		return nil, errors.New("worker pool closed")
	}
	ded := ""
	if p.Quarantined(channel) {
		ded = channel
	}
	w, err := p.spawn(ded)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	if p.gone || w.stopping || (routed && !w.routes) { // closed meanwhile, the new worker died at once, or it is an old binary
		p.mu.Unlock()
		go p.stopProc(w)
		return nil, errors.New("worker pool closed, worker died at start or cannot use proxies")
	}
	p.workers[w.id] = w
	w.sessions[id] = channel
	w.events[id] = ev
	p.mu.Unlock()
	return w, nil
}

// claim takes a session the last agent left for channel and spec.
func (p *Pool) claim(channel, specHash string, ev chan Msg) (*proc, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, w := range p.workers {
		if w.stopping {
			continue
		}
		for id, si := range w.adopted {
			if si.Channel == channel && si.SpecHash == specHash {
				delete(w.adopted, id)
				w.sessions[id] = channel
				w.events[id] = ev
				return w, id
			}
		}
	}
	return nil, ""
}

// leftWith is the proxy of a session the last agent left for channel and
// spec (0: it has none); false: there is no such session.
func (p *Pool) leftWith(channel, specHash string) (proxy int64, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, w := range p.workers {
		for _, si := range w.adopted {
			if !w.stopping && si.Channel == channel && si.SpecHash == specHash {
				return si.Proxy, true
			}
		}
	}
	return 0, false
}

func (p *Pool) release(w *proc, id string) {
	p.mu.Lock()
	delete(w.sessions, id)
	delete(w.events, id)
	delete(w.answered, id)
	if w.load() == 0 {
		w.emptySince = time.Now()
	}
	p.mu.Unlock()
}

func (p *Pool) isGone() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.gone
}

// Run reads one source session of channel in a worker process, with the
// same contract as source.Reader.Run.
func (p *Pool) Run(ctx context.Context, channel string, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
	return p.run(ctx, channel, spec, nil, false, nil, stall, sink)
}

// run is Run; a source with a route goes through via (direct: directly),
// and answered is told when an answer came through the proxy. A session the
// last agent left is taken over as it is, through the proxy it has.
func (p *Pool) run(ctx context.Context, channel string, spec source.Spec, via *srcproxy.Proxy, direct bool, answered func(), stall func() time.Duration, sink func([]byte)) error {
	if err := spec.Validate(); err != nil {
		return &source.Error{Kind: source.KindDead, Err: err}
	}
	ev := make(chan Msg, 4)
	hash, h := SpecHash(spec), source.HandoffOf(ctx)
	w, id, dc, rest := p.goOn(h.TakeWorker(hash), channel, ev)
	if w == nil {
		w, id = p.claim(channel, hash, ev)
	}
	if w == nil {
		id = randomID(8)
		var err error
		if w, err = p.place(channel, id, ev, source.Routed(spec)); err != nil {
			if ctx.Err() != nil || p.isGone() {
				return &source.Error{Kind: source.KindStopped, Err: context.Canceled}
			}
			p.log.Error("no worker for a session", "channel", channel, "err", err)
			return &source.Error{Kind: source.KindTransient, Err: err}
		}
		defer p.release(w, id)
		if answered != nil {
			p.mu.Lock()
			w.answered[id] = answered
			p.mu.Unlock()
		}
		cur := stall()
		if err := w.ctl.Send(Msg{Op: OpOpen, ID: id, Channel: channel, Spec: &spec, Via: via, Direct: direct, StallMS: cur.Milliseconds(), Memory: p.remembered(spec.URL)}); err != nil {
			return &source.Error{Kind: source.KindTransient, Err: fmt.Errorf("worker: %w", err)}
		}
		select {
		case m := <-ev:
			if m.Op == OpEnded {
				p.remember(spec.URL, m)
				return endError(m)
			}
		case <-w.ctlDone:
			return p.lost(ctx)
		case <-ctx.Done():
			p.closeSession(w, id)
			return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
		case <-time.After(5 * time.Second):
			p.closeSession(w, id)
			return &source.Error{Kind: source.KindTransient, Err: errors.New("worker: no answer to open")}
		}
	} else {
		defer p.release(w, id)
		p.log.Info("session re-attached", "channel", channel, "worker", w.id, "session", id)
	}

	if dc != nil {
		h.Went()
	} else {
		var err error
		if dc, err = net.DialTimeout("unix", filepath.Join(w.dir, id+".sock"), 2*time.Second); err != nil {
			p.closeSession(w, id)
			return &source.Error{Kind: source.KindTransient, Err: fmt.Errorf("worker data socket: %w", err)}
		}
	}
	defer dc.Close()
	var leaves atomic.Bool
	h.Offer(func() bool {
		leaves.Store(true)
		_ = dc.SetReadDeadline(time.Now()) // what was not read stays in the socket
		return true
	})
	defer h.Offer(nil)
	stopRead := context.AfterFunc(ctx, func() { dc.Close() })
	defer stopRead()

	done := make(chan struct{})
	defer close(done)
	go func() { // the stall time follows the channel (stricter with viewers)
		last := stall()
		_ = w.ctl.Send(Msg{Op: OpStall, ID: id, StallMS: last.Milliseconds()})
		t := time.NewTicker(200 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-w.ctlDone: // the worker crashed or the agent detaches
				dc.Close()
				return
			case <-t.C:
				if cur := stall(); cur != last {
					last = cur
					_ = w.ctl.Send(Msg{Op: OpStall, ID: id, StallMS: cur.Milliseconds()})
				}
			}
		}
	}()

	const batchN = 64
	in := source.CountersOf(ctx)
	buf := make([]byte, batchN*ts.PacketSize)
	have := copy(buf, rest)
	for {
		n, rerr := dc.Read(buf[have:])
		have += n
		if whole := have / ts.PacketSize * ts.PacketSize; whole > 0 {
			from := 0
			for i := 0; i < whole; i += ts.PacketSize { // joints and the reader's counts come as marker packets
				if buf[i+1] != 0x1F || buf[i+2] != 0xFF {
					continue
				}
				joint := source.IsJoinMark(buf[i:])
				f, counts := source.IsInputMark(buf[i:])
				if !joint && !counts {
					continue
				}
				if i > from {
					sink(append(source.GetBatch(batchN), buf[from:i]...))
				}
				if joint {
					sink(source.GetBatch(1))
				} else if in != nil {
					in.Tell(f)
				}
				from = i + ts.PacketSize
			}
			if whole > from {
				sink(append(source.GetBatch(batchN), buf[from:whole]...))
			}
			have = copy(buf, buf[whole:have])
		}
		if rerr != nil {
			break
		}
	}
	if leaves.Load() && ctx.Err() == nil {
		if out := handed(dc, w.id, id, hash, buf[:have]); out != nil {
			h.Give(out)
			return source.ErrHanded
		}
	}
	if ctx.Err() != nil {
		p.closeSession(w, id)
		return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
	}
	select { // the data socket closed: the worker says why
	case m := <-ev:
		for m.Op != OpEnded {
			select {
			case m = <-ev:
			case <-w.ctlDone:
				return p.lost(ctx)
			case <-time.After(5 * time.Second):
				p.closeSession(w, id)
				return &source.Error{Kind: source.KindTransient, Err: errors.New("worker: session end not reported")}
			}
		}
		p.remember(spec.URL, m)
		return endError(m)
	case <-w.ctlDone:
		return p.lost(ctx)
	case <-ctx.Done():
		p.closeSession(w, id)
		return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
	case <-time.After(5 * time.Second):
		p.closeSession(w, id)
		return &source.Error{Kind: source.KindTransient, Err: errors.New("worker: session end not reported")}
	}
}

// remember keeps what a session that ended leaves for the source's next one,
// which may be another worker's.
func (p *Pool) remember(url string, m Msg) {
	if len(m.Memory) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, known := p.memory[url]; !known && len(p.memory) >= 4096 {
		for k := range p.memory { // any one: what it loses is a few seconds played again
			delete(p.memory, k)
			break
		}
	}
	p.memory[url] = m.Memory
}

func (p *Pool) remembered(url string) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.memory[url]
}

// lost is the end of a session whose worker went away.
func (p *Pool) lost(ctx context.Context) error {
	if ctx.Err() != nil || p.isGone() {
		return &source.Error{Kind: source.KindStopped, Err: context.Canceled}
	}
	return &source.Error{Kind: source.KindTransient, Err: errors.New("worker exited")}
}

// closeSession asks the worker to end a session, unless the agent is
// detaching (then the session survives for the next agent).
func (p *Pool) closeSession(w *proc, id string) {
	if p.isGone() {
		return
	}
	_ = w.ctl.Send(Msg{Op: OpClose, ID: id})
}

// Runner binds the pool to one channel: sources that Uses reports go to a
// worker, the others to local. A nil pool reads everything locally.
func (p *Pool) Runner(channel string, local *source.Reader) *Runner {
	return &Runner{pool: p, channel: channel, local: local}
}

// Runner reads one channel's sources; it satisfies channel.Runner.
type Runner struct {
	pool    *Pool
	channel string
	local   *source.Reader
}

// Run reads one source session. An HLS source over HTTP that leads to
// HTTPS (source.ErrNeedsWorker; the local reader has HLSTLSInWorker set)
// moves to a worker within the same session, after a joint when the local
// reader handed on packets already; its later sessions start there.
func (r *Runner) Run(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
	if r.pool != nil && (Uses(spec) || r.local.NeedsWorker(spec) || source.HandoffOf(ctx).FromWorker()) {
		return r.inWorker(ctx, spec, stall, sink)
	}
	sent := false
	err := r.local.Run(ctx, spec, stall, func(b []byte) { sent = sent || len(b) > 0; sink(b) })
	if r.pool != nil && errors.Is(err, source.ErrNeedsWorker) && ctx.Err() == nil {
		if sent {
			sink(source.GetBatch(1))
		}
		return r.inWorker(ctx, spec, stall, sink)
	}
	return err
}

// inWorker reads a session in a worker process. The proxies' state is the
// agent's (the local reader's pool): it chooses the proxy of a source with a
// route, the worker reads through that one and says how it went, and the
// next one is tried here.
func (r *Runner) inWorker(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
	if !source.Routed(spec) {
		return r.pool.Run(ctx, r.channel, spec, stall, sink)
	}
	if r.local.Proxies == nil {
		return &source.Error{Kind: source.KindTransient, Err: srcproxy.ErrNoProxy}
	}
	if id, ok := r.pool.leftWith(r.channel, SpecHash(spec)); ok {
		// a session of the last agent: it goes on, and counts on the proxy it has
		var l *srcproxy.Lease
		if id != 0 {
			l = r.local.Proxies.Hold(*spec.Route, id, spec.RouteKey, spec.URL)
			defer l.Release()
		}
		err := r.pool.run(ctx, r.channel, spec, nil, false, nil, stall, sink)
		var e *source.Error
		if l != nil && errors.As(err, &e) {
			l.Broke(e.ProxyFault, e.ProxyWhy)
		}
		return err
	}
	err := r.local.Proxies.Each(ctx, *spec.Route, spec.RouteKey, spec.URL, func(via *srcproxy.Proxy, answered func()) (srcproxy.Fault, string, error) {
		var once sync.Once
		told := func() { once.Do(answered) }
		out := sink
		if via == nil { // no proxy whose answer the worker could tell of: the data does
			out = func(b []byte) {
				if len(b) > 0 {
					told()
				}
				sink(b)
			}
		}
		err := r.pool.run(ctx, r.channel, spec, via, via == nil, told, stall, out)
		var e *source.Error
		if !errors.As(err, &e) {
			return srcproxy.FaultNone, "", err
		}
		if e.ProxyAnswered {
			told() // its message may have been lost
		}
		return e.ProxyFault, e.ProxyWhy, err
	})
	var e *source.Error
	if err != nil && !errors.As(err, &e) {
		return &source.Error{Kind: source.KindTransient, Err: err}
	}
	return err
}

// Quarantined reports whether the channel runs on a worker of its own.
func (r *Runner) Quarantined() bool { return r.pool.Quarantined(r.channel) }
