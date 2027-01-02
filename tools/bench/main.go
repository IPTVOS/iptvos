// Command bench is the load and soak test tool of the stream engine
// (plan 21 §12 and §16, IPTVOS/iptvos#79).
//
// One command per scenario; each runs fake viewers (MPEG-TS and HLS) and
// writes their plays to a JSON lines file:
//
//	bench smoke   -agent http://lb1:8090,http://lb2:8090 -viewers 200 -duration 1h
//	bench ramp    -panel https://panel.example -lines lines.txt -from 100 -to 10000 -steps 6 -step 10m
//	bench soak    -panel https://panel.example -lines lines.txt -viewers 1000 -duration 72h
//	bench chaos   -agent http://lb1:8090 -viewers 200 -duration 15m
//	bench upgrade -agent http://lb1:8090 -viewers 200 -duration 10m -exec 'ssh lb1 iptv-agent upgrade' -exec-at 3m
//
// On each stream server, next to the agent:
//
//	bench collect -status http://127.0.0.1:8090/status.json -out collect-lb1.jsonl.gz
//
// And at the end, over every generator's and collector's file:
//
//	bench report -out report/ results/
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/tools/bench/report"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch cmd := os.Args[1]; cmd {
	case "smoke", "ramp", "soak", "chaos", "upgrade":
		err = runScenario(ctx, cmd, os.Args[2:])
	case "zap":
		err = runZap(ctx, os.Args[2:])
	case "collect":
		err = runCollect(ctx, os.Args[2:])
	case "report":
		err = runReport(os.Args[2:])
	case "event":
		err = runEvent(os.Args[2:])
	case "version":
		fmt.Println(version())
	default:
		usage()
	}
	if errors.Is(err, errFailed) {
		fmt.Fprintln(os.Stderr, "bench: some criteria failed")
		os.Exit(3)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

var errFailed = errors.New("criteria failed")

func usage() {
	fmt.Fprintln(os.Stderr, `usage: bench smoke|ramp|soak|chaos|upgrade [flags]   load scenarios (bench <scenario> -h)
       bench zap [flags]                               channel changes as a player that buffers sees them (bench zap -h)
       bench collect [flags]                           sample an agent, its processes and the network
       bench report -out DIR FILE|DIR...               report.md with charts and pass/fail per criterion
       bench event -out FILE NAME [DETAIL]             note a scripted action (upgrade_start, upgrade_done, …) for the report`)
	os.Exit(2)
}

// defaults per scenario: viewers, duration, steady share, mean watch time.
var scenarioDefaults = map[string]struct {
	viewers  int
	duration time.Duration
	steady   float64
	watch    time.Duration
	hls      float64
}{
	"smoke":   {200, time.Hour, 0.1, time.Minute, 0.2},
	"ramp":    {0, 0, 0.1, time.Minute, 0.2},
	"soak":    {1000, 72 * time.Hour, 0.2, 5 * time.Minute, 0.2},
	"chaos":   {200, 15 * time.Minute, 0.3, time.Minute, 0.2},
	"upgrade": {200, 10 * time.Minute, 1, time.Minute, 0.2},
}

func runScenario(ctx context.Context, scenario string, args []string) error {
	def := scenarioDefaults[scenario]
	fs := flag.NewFlagSet(scenario, flag.ExitOnError)
	panel := fs.String("panel", "", "panel base URL: viewers open its Xtream URLs /live/<user>/<pass>/<id>.ts and follow the redirects")
	linesFile := fs.String("lines", "", "with -panel: test lines, \"user password [max-connections]\" per line")
	agents := fs.String("agent", "", "engine only: agent base URLs, comma-separated (/live/<id>.ts on a random one)")
	channels := fs.String("channels", "auto", `channel ids in popularity order ("1-200", "1,5,9") or "auto" (the agents' status or the panel's player API)`)
	viewers := fs.Int("viewers", def.viewers, "viewers")
	duration := fs.Duration("duration", def.duration, "length of the run")
	from := fs.Int("from", 100, "ramp: first step's viewers")
	to := fs.Int("to", 10000, "ramp: last step's viewers")
	steps := fs.Int("steps", 6, "ramp: number of steps (geometric from -from to -to)")
	levels := fs.String("levels", "", "ramp: explicit viewers per step, comma-separated (overrides -from/-to/-steps)")
	step := fs.Duration("step", 10*time.Minute, "ramp: length of each step")
	hls := fs.Float64("hls", def.hls, "share of HLS viewers (the rest MPEG-TS)")
	steady := fs.Float64("steady", def.steady, "share of viewers that stay on one channel")
	watch := fs.Duration("watch", def.watch, "mean time on a channel before zapping (exponential, at least 5 s)")
	zipf := fs.Float64("zipf", 1.2, "Zipf exponent of channel popularity (> 1; 0: uniform)")
	jitter := fs.Duration("jitter", 500*time.Millisecond, "player jitter buffer before playback starts")
	joinRate := fs.Float64("join-rate", 50, "new viewers per second while ramping up")
	insecure := fs.Bool("insecure", false, "accept any TLS certificate (test setups)")
	out := fs.String("out", "", "result file (default bench-<scenario>-<name>.jsonl)")
	name := fs.String("name", "", "this generator's name in the results (default the host name)")
	execCmd := fs.String("exec", "", "shell command to run during the run (upgrade: the agent upgrade)")
	execAt := fs.Duration("exec-at", 3*time.Minute, "when to run -exec, from the start")
	cooldown := fs.Duration("line-cooldown", 65*time.Second, "with -panel: how long a line's slot stays taken after a play (the server keeps the session 60 s)")
	_ = fs.Parse(args)

	cfg := config{scenario: scenario, hls: *hls, steady: *steady, watch: *watch, zipf: *zipf, jitter: *jitter,
		joinRate: max(*joinRate, 0.1), insecure: *insecure, execCmd: *execCmd, execAt: *execAt,
		lineCooldown: *cooldown, tick: 5 * time.Second, cmdline: redactCmdline(os.Args)}
	cfg.name = *name
	if cfg.name == "" {
		cfg.name, _ = os.Hostname()
	}
	switch {
	case *panel != "" && *agents != "":
		return errors.New("-panel or -agent, not both")
	case *panel != "":
		if *linesFile == "" {
			return errors.New("-panel needs -lines")
		}
		p, err := loadLines(*linesFile)
		if err != nil {
			return err
		}
		cfg.panel, cfg.lines = strings.TrimRight(*panel, "/"), p
	case *agents != "":
		for _, a := range strings.Split(*agents, ",") {
			if a = strings.TrimRight(strings.TrimSpace(a), "/"); a != "" {
				cfg.agents = append(cfg.agents, a)
			}
		}
	default:
		return errors.New("-panel (with -lines) or -agent is required")
	}
	if *zipf > 0 && *zipf <= 1 {
		return errors.New("-zipf must be above 1 (or 0 for uniform)")
	}
	if scenario == "upgrade" && *execCmd == "" {
		fmt.Fprintln(os.Stderr, "bench: upgrade without -exec: the upgrade has to be started (and its events written) by the caller")
	}

	if scenario == "ramp" {
		ls, err := rampLevels(*levels, *from, *to, *steps)
		if err != nil {
			return err
		}
		cfg.levels, cfg.step = ls, *step
	} else {
		if *viewers < 1 || *duration <= 0 {
			return errors.New("-viewers and -duration must be positive")
		}
		cfg.levels, cfg.step = []int{*viewers}, *duration
	}

	g := newGen(cfg, nil)
	var err error
	switch {
	case *channels != "auto":
		cfg.channels, err = parseChannels(*channels)
	case cfg.panel != "":
		cfg.channels, err = panelChannels(ctx, g.client, cfg.panel, cfg.lines.lines[0])
	default:
		cfg.channels, err = agentChannels(ctx, g.client, cfg.agents)
	}
	if err != nil {
		return fmt.Errorf("channels: %w", err)
	}
	if len(cfg.channels) == 0 {
		return errors.New("no channels")
	}
	if cfg.panel != "" {
		peak := 0
		for _, l := range cfg.levels {
			peak = max(peak, l)
		}
		if c := cfg.lines.capacity(); c < peak {
			fmt.Fprintf(os.Stderr, "bench: the lines allow %d connections at once, fewer than %d viewers: viewers wait for a free line\n", c, peak)
		}
	}
	path := *out
	if path == "" {
		path = fmt.Sprintf("bench-%s-%s.jsonl", scenario, cfg.name)
	}
	w, err := newRecWriter(path, false)
	if err != nil {
		return err
	}
	g.cfg, g.out = cfg, w
	fmt.Fprintf(os.Stderr, "bench: %s, %d channels, viewers %v, writing %s\n", scenario, len(cfg.channels), cfg.levels, path)
	g.run(ctx)
	return w.close()
}

// rampLevels: explicit levels, or steps from..to spaced geometrically.
func rampLevels(explicit string, from, to, steps int) ([]int, error) {
	if explicit != "" {
		var out []int
		for _, s := range strings.Split(explicit, ",") {
			var n int
			if _, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n); err != nil || n < 1 {
				return nil, fmt.Errorf("bad level %q", s)
			}
			out = append(out, n)
		}
		return out, nil
	}
	if from < 1 || to < from || steps < 1 {
		return nil, errors.New("ramp: need 1 <= -from <= -to and -steps >= 1")
	}
	if steps == 1 {
		return []int{to}, nil
	}
	out := make([]int, steps)
	for i := range out {
		f := float64(from) * math.Pow(float64(to)/float64(from), float64(i)/float64(steps-1))
		out[i] = int(f + 0.5)
	}
	return out, nil
}

func runCollect(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("collect", flag.ExitOnError)
	host, _ := os.Hostname()
	name := fs.String("name", host, "this node's name in the results")
	status := fs.String("status", "http://127.0.0.1:8090/status.json", "the agent's status.json (comma-separated for several; \"\": none)")
	events := fs.String("events", "", "an iptv-testsrc /events URL to record (on one collector only)")
	procRoot := fs.String("proc", "/proc", "proc file system (\"\": no process and network samples)")
	procs := fs.String("procs", "iptv-agent,iptv-worker", "process name prefixes to sample")
	every := fs.Duration("every", 5*time.Second, "sample interval")
	out := fs.String("out", "", "result file (default collect-<name>.jsonl.gz)")
	_ = fs.Parse(args)
	if *procRoot != "" {
		if _, err := os.Stat(*procRoot + "/self"); err != nil {
			fmt.Fprintf(os.Stderr, "bench: %s is not a proc file system: process and network samples off\n", *procRoot)
			*procRoot = ""
		}
	}
	path := *out
	if path == "" {
		path = "collect-" + *name + ".jsonl.gz"
	}
	w, flush, closeFn, err := openOut(path)
	if err != nil {
		return err
	}
	c := &collector{node: *name, events: *events, procRoot: *procRoot, procs: strings.Split(*procs, ","),
		client: &http.Client{Timeout: 4 * time.Second}, flush: flush, clkTck: 100}
	c.enc = json.NewEncoder(w)
	for _, s := range strings.Split(*status, ",") {
		if s = strings.TrimSpace(s); s != "" {
			c.status = append(c.status, s)
		}
	}
	fmt.Fprintf(os.Stderr, "bench: collecting every %s into %s\n", *every, path)
	c.run(ctx, *every)
	return closeFn()
}

func runReport(args []string) error {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	out := fs.String("out", "report", "output directory")
	title := fs.String("title", "", "report title")
	chmap := fs.String("chmap", "", "file of \"channel-id testsrc-number\" lines, when the panel's stream ids are not the test sources' numbers")
	_ = fs.Parse(args)
	if fs.NArg() == 0 {
		return errors.New("report: give the result files or directories")
	}
	d, err := report.Load(fs.Args()...)
	if err != nil {
		return err
	}
	var m map[string]string
	if *chmap != "" {
		if m, err = report.LoadChannelMap(*chmap); err != nil {
			return err
		}
	}
	d.Normalize(m)
	rows, err := report.Write(d, *out, *title)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "bench: %s/report.md (%d plays, %d agent samples)\n", *out, len(d.Plays), len(d.Agents))
	for _, r := range rows {
		fmt.Fprintf(os.Stderr, "  %-14s %s: %s\n", r.Status, r.Criterion, r.Measured)
		if r.Status == report.Fail {
			err = errFailed
		}
	}
	return err
}

// runEvent appends one event record (wall clock now) to a result file, for
// actions a script takes outside the generator (an upgrade, a kill).
func runEvent(args []string) error {
	fs := flag.NewFlagSet("event", flag.ExitOnError)
	out := fs.String("out", "events.jsonl", "result file to append to")
	_ = fs.Parse(args)
	if fs.NArg() < 1 {
		return errors.New("event: give a name")
	}
	w, err := newRecWriter(*out, true)
	if err != nil {
		return err
	}
	w.write(report.Event{K: "event", T: time.Now().UnixMilli(), Name: fs.Arg(0), Detail: strings.Join(fs.Args()[1:], " ")})
	return w.close()
}

func version() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	rev, dirty := "", false
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if dirty {
		rev += "+dirty"
	}
	return rev
}

// redactCmdline keeps the command line for the record without what follows
// -exec (it may hold host names or credentials).
func redactCmdline(args []string) string {
	var out []string
	skip := false
	for _, a := range args {
		if skip {
			out = append(out, "…")
			skip = false
			continue
		}
		if u, err := url.Parse(a); err == nil && u.User != nil {
			a = u.Redacted()
		}
		if a == "-exec" || a == "--exec" {
			skip = true
		} else if strings.HasPrefix(a, "-exec=") || strings.HasPrefix(a, "--exec=") {
			a = "-exec=…"
		}
		out = append(out, a)
	}
	return strings.Join(out, " ")
}
