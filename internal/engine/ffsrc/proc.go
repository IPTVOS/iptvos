// Package ffsrc runs the live sources only FFmpeg reads: RTMP(S), SRT and
// MP4/FLV/MOV over HTTP(S) ("pull"), and playout lists (24/7 channels made
// of files). FFmpeg is an external program here, never linked; it only
// remuxes (-c copy) into MPEG-TS on a pipe, and the agent's normal path
// takes it from there (normalizer, breaker, backup sources).
//
// Every FFmpeg runs in its own process group with an address-space limit
// (RLIMIT_AS, Linux) and is stopped with SIGTERM to the group, SIGKILL 3 s
// later (2.0 plan §2). Each one has a file in the runtime directory naming
// the agent that started it and its command line; at start the agent
// collects the FFmpeg processes an agent that is gone left behind
// (Collect).
package ffsrc

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
)

// Config is the "ffmpeg" block of the agent config.
type Config struct {
	FFmpeg      string `json:"ffmpeg,omitempty"`       // path; default "ffmpeg" from PATH
	FFprobe     string `json:"ffprobe,omitempty"`      // path; default "ffprobe" from PATH
	RlimitASMB  int    `json:"rlimit_as_mb,omitempty"` // address-space limit per FFmpeg (Linux); default 2048, -1 none
	RuntimeDir  string `json:"runtime_dir,omitempty"`  // pid files; default: beside the workers' runtime directory, else /run/iptvos/ffmpeg
	PlayoutRoot string `json:"playout_root,omitempty"` // playout files given by path live under it; empty: none allowed
}

// DefaultRuntimeDir is where the pid files go by default.
const DefaultRuntimeDir = "/run/iptvos/ffmpeg"

// Runner starts FFmpeg sources; it satisfies channel.Runner for the specs
// source.ViaFFmpeg names. It is safe for concurrent use.
type Runner struct {
	FFmpeg, FFprobe string
	RlimitAS        uint64 // bytes, 0: none
	Dir             string // runtime directory; "" keeps no pid files
	Root            string // playout root; "" refuses playout paths
	Grace           time.Duration
	// Lead is how far ahead of real time paced output may go (files and
	// HTTP files are paced by their PCR). Default 1 s: it covers the start
	// of the next file's FFmpeg, so the output never waits for it.
	Lead time.Duration
	// Timeout is FFmpeg's network timeout (connect and read). Default 10 s.
	Timeout time.Duration
	// Library finds a file of this server's VOD library by id (nil: none).
	Library func(id string) (path string, ok bool)
	// Prepared finds the ready prepared copy key of a library file (nil: none).
	Prepared func(id, key string) (path string, ok bool)
	// Proxies knows the proxies of a source's route (source.Spec.Route).
	Proxies *srcproxy.Pool
	Log     *slog.Logger

	// slowAfter: packets wait for a transcode all the time for so long: the
	// server does not convert the channel as fast as it plays (30 s).
	slowAfter time.Duration

	hw        hardware                     // the graphics cards and the conversions that run (hardware.go)
	devRoot   string                       // where /dev and /sys are looked up ("/"; tests)
	nvidiaSMI string                       // NVIDIA's tool for the card's name and load
	cpuTicks  func(pid int) (uint64, bool) // the processor time of a process (tests)
	cores     float64                      // how many processors the shares are of (0: the server's; tests)
	overFor   time.Duration                // DefaultOverFor (tests)
	cardWait  time.Duration                // DefaultCardWait (tests)
	// encoderStart: DefaultEncoderStart (tests)
	encoderStart time.Duration

	probe  *ffx.Runner
	procs  atomic.Int64
	mu     sync.Mutex
	media  map[string]mediaInfo       // probes by path, size and mtime
	lists  map[string]*source.Playout // the keyed playout lists of now (SetPlayouts)
	live   map[*proc]struct{}         // running FFmpeg processes (StopAll)
	closed bool                       // StopAll ran: no new FFmpeg

	limitWarn, fileWarn sync.Once // said once, not for every FFmpeg
}

// New applies the config's defaults.
func New(c Config, log *slog.Logger) *Runner {
	if log == nil {
		log = slog.Default()
	}
	r := &Runner{FFmpeg: c.FFmpeg, FFprobe: c.FFprobe, Dir: c.RuntimeDir, Root: c.PlayoutRoot, Grace: 3 * time.Second,
		slowAfter: 30 * time.Second, devRoot: "/", nvidiaSMI: "nvidia-smi", cpuTicks: procTicks, overFor: DefaultOverFor, cardWait: DefaultCardWait, encoderStart: DefaultEncoderStart, Lead: time.Second, Timeout: 10 * time.Second, Log: log, media: map[string]mediaInfo{}, live: map[*proc]struct{}{}}
	if r.FFmpeg == "" {
		r.FFmpeg = "ffmpeg"
	}
	if r.FFprobe == "" {
		r.FFprobe = "ffprobe"
	}
	if r.Dir == "" {
		r.Dir = DefaultRuntimeDir
	}
	switch {
	case c.RlimitASMB == 0:
		r.RlimitAS = 2048 << 20
	case c.RlimitASMB > 0:
		r.RlimitAS = uint64(c.RlimitASMB) << 20
	}
	r.probe = ffx.NewRunner(ffx.Config{FFprobe: r.FFprobe, FFmpeg: r.FFmpeg, RlimitASMB: max(c.RlimitASMB, -1)}, log)
	return r
}

// Procs is the number of FFmpeg processes running now.
func (r *Runner) Procs() int { return int(r.procs.Load()) }

// Check reports a setup that cannot work: FFmpeg missing, or a runtime
// directory that cannot be made.
func (r *Runner) Check() error {
	if _, err := exec.LookPath(r.FFmpeg); err != nil {
		return fmt.Errorf("ffmpeg: %w", err)
	}
	if r.Dir != "" {
		if err := os.MkdirAll(r.Dir, 0o700); err != nil {
			return fmt.Errorf("ffmpeg runtime dir: %w", err)
		}
	}
	return nil
}

// pidFile is what the runtime directory keeps per FFmpeg.
type pidFile struct {
	Owner int      `json:"owner"` // the agent's pid
	Args  []string `json:"args"`  // the command line, argv[0] first
}

// proc is one running FFmpeg.
type proc struct {
	r      *Runner
	cmd    *exec.Cmd
	out    *os.File // its stdout (MPEG-TS)
	in     *os.File // its stdin (a filter's input); nil for a source
	done   chan struct{}
	err    error // set before done closes
	stderr tail
	once   sync.Once
	hard   bool // stop kills it at once; set before anything stops it
}

// start runs FFmpeg with args; its stdout is p.out.
func (r *Runner) start(args []string) (*proc, error) { return r.startIO(args, false, 0, r.RlimitAS) }

// proxyEnv is the environment of an FFmpeg that reads through the HTTP proxy
// raw. A no_proxy of the agent's would lead past it.
func proxyEnv(env []string, raw string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); !strings.EqualFold(k, "http_proxy") && !strings.EqualFold(k, "no_proxy") {
			out = append(out, kv)
		}
	}
	return append(out, "http_proxy="+raw)
}

// startIO runs FFmpeg with args; its stdout is p.out and, with stdin, its
// stdin p.in. nice lowers its priority (0: unchanged), as is its address-space
// limit in bytes (0: none).
func (r *Runner) startIO(args []string, stdin bool, nice int, as uint64) (*proc, error) {
	return r.startEnv(args, nil, stdin, nice, as)
}

// startEnv is startIO with FFmpeg's environment (nil: the agent's).
func (r *Runner) startEnv(args, env []string, stdin bool, nice int, as uint64) (*proc, error) {
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	var ir, iw *os.File
	if stdin {
		if ir, iw, err = os.Pipe(); err != nil {
			pr.Close()
			pw.Close()
			return nil, err
		}
	}
	closeAll := func() {
		for _, f := range []*os.File{pr, pw, ir, iw} {
			if f != nil {
				f.Close()
			}
		}
	}
	cmd := exec.Command(r.FFmpeg, args...)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // stopped as a group
	cmd.WaitDelay = time.Second                           // a child left holding stderr does not hold up Wait
	p := &proc{r: r, cmd: cmd, out: pr, in: iw, done: make(chan struct{})}
	cmd.Stdout, cmd.Stderr = pw, &p.stderr
	if ir != nil {
		cmd.Stdin = ir
	}
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	if closed {
		closeAll()
		return nil, errClosed
	}
	if err := cmd.Start(); err != nil {
		closeAll()
		return nil, err
	}
	pw.Close() // the child has it: EOF once FFmpeg is gone
	if ir != nil {
		ir.Close()
	}
	pid := cmd.Process.Pid
	// right after the start, before FFmpeg opened its input (ffx.Limit)
	if err := ffx.Limit(pid, as, nice); err != nil {
		r.limitWarn.Do(func() { r.Log.Warn("ffmpeg: limits not applied", "err", err) })
	}
	r.procs.Add(1)
	r.mu.Lock()
	r.live[p] = struct{}{}
	r.mu.Unlock()
	file := ""
	if r.Dir != "" {
		file = filepath.Join(r.Dir, strconv.Itoa(pid))
		b, _ := json.Marshal(pidFile{Owner: os.Getpid(), Args: cmd.Args})
		if err := os.MkdirAll(r.Dir, 0o700); err != nil || os.WriteFile(file, b, 0o600) != nil {
			r.fileWarn.Do(func() {
				r.Log.Warn("ffmpeg: pid file not written; a crash of the agent would leave this FFmpeg", "dir", r.Dir)
			})
			file = ""
		}
	}
	go func() {
		p.err = cmd.Wait()
		_ = syscall.Kill(-pid, syscall.SIGKILL) // anything it left in its group
		if file != "" {
			_ = os.Remove(file)
		}
		r.procs.Add(-1)
		r.mu.Lock()
		delete(r.live, p)
		r.mu.Unlock()
		close(p.done)
	}()
	return p, nil
}

// StopAll stops every running FFmpeg and waits for them (the agent's
// Close: a stopped channel leaves its source's end to the background).
func (r *Runner) StopAll() {
	r.mu.Lock()
	r.closed = true
	ps := make([]*proc, 0, len(r.live))
	for p := range r.live {
		ps = append(ps, p)
	}
	r.mu.Unlock()
	var wg sync.WaitGroup
	for _, p := range ps {
		wg.Add(1)
		go func() { defer wg.Done(); p.stop() }()
	}
	wg.Wait()
}

// stop ends FFmpeg: SIGTERM to its group, SIGKILL after the grace time.
// It waits until the process is gone.
func (p *proc) stop() {
	p.once.Do(func() {
		pid := p.cmd.Process.Pid
		select {
		case <-p.done:
		default:
			if p.hard {
				_ = syscall.Kill(-pid, syscall.SIGKILL)
				<-p.done
				break
			}
			_ = syscall.Kill(-pid, syscall.SIGTERM)
			grace := p.r.Grace
			if grace <= 0 {
				grace = 3 * time.Second
			}
			t := time.NewTimer(grace)
			select {
			case <-p.done:
				t.Stop()
			case <-t.C:
				_ = syscall.Kill(-pid, syscall.SIGKILL)
				<-p.done
			}
		}
		p.out.Close()
		if p.in != nil {
			p.in.Close()
		}
	})
}

// wait waits up to d for the process to end and returns its error;
// errNotEnded when it is still running.
func (p *proc) wait(d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-p.done:
		return p.err
	case <-t.C:
		return errNotEnded
	}
}

var (
	errNotEnded = errors.New("ffmpeg still running")
	errClosed   = errors.New("the agent is stopping")
)

const tailSize = 2048

// tail keeps the end of FFmpeg's error output.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.b = append(t.b, p...)
	if len(t.b) > tailSize {
		t.b = append(t.b[:0], t.b[len(t.b)-tailSize:]...)
	}
	t.mu.Unlock()
	return len(p), nil
}

// String is the last line of the error output.
func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := strings.TrimSpace(string(t.b))
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return s
}

func (t *tail) all() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

var _ io.Writer = (*tail)(nil)

// Collect stops the FFmpeg processes that an agent which is no longer
// running left in dir, and removes their pid files. A process is killed
// only when its command line is the one recorded (a reused pid is left
// alone). It returns how many it stopped.
func Collect(dir string, log *slog.Logger) int {
	if log == nil {
		log = slog.Default()
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 1 {
			continue
		}
		file := filepath.Join(dir, e.Name())
		b, err := os.ReadFile(file)
		var pf pidFile
		if err != nil || json.Unmarshal(b, &pf) != nil {
			_ = os.Remove(file)
			continue
		}
		if pf.Owner == os.Getpid() || (pf.Owner > 1 && alive(pf.Owner)) {
			continue // its agent still runs (an upgrade's old process): it stops its own
		}
		if alive(pid) && sameCmdline(pid, pf.Args) {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			_ = syscall.Kill(pid, syscall.SIGKILL)
			n++
			log.Info("orphaned ffmpeg stopped", "pid", pid)
		}
		_ = os.Remove(file)
	}
	return n
}

// alive: the process exists (EPERM: it exists, another user's).
func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
