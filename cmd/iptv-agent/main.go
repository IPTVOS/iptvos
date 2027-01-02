// Command iptv-agent is the 2.0 stream agent: it reads the configured
// channels' sources on demand (TLS sources through iptv-worker processes,
// which outlive an agent restart) and serves them as MPEG-TS and HLS.
//
//	iptv-agent -config /etc/iptvos/agent.json [-state /var/lib/iptvos/agent]
//	iptv-agent enroll -url https://main.example:8443/lb/v1/enroll -code <code|-> -state /var/lib/iptvos/agent   (-: the code on standard input)
//	iptv-agent upgrade -config /etc/iptvos/agent.json   hand over to the agent binary now on disk
//	iptv-agent drain -config … [-then restart] [-off]    no new viewers (before a worker update)
//	iptv-agent storage-setup -config … -state … [-owner iptvos]  the default storage: VOD, Watch Folders, recordings (installers, storagesetup.go)
//	iptv-agent status -config … [-json] [-field NAME] [-channel ID]  the running agent's state (the iptvos command, statuscmd.go)
//
// With a state directory (-state or "main.state_dir" in the config) the
// agent runs in LB mode: it connects to Main with the identity written by
// enroll and admits viewers only with Main's tokens (docs/stream-engine.md).
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	_ "time/tzdata" // the fixed times of 24/7 channels on a server without zoneinfo

	"github.com/IPTVOS/iptvos/internal/engine/agent"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/logring"
	"github.com/IPTVOS/iptvos/internal/engine/logsafe"
	"github.com/IPTVOS/iptvos/internal/engine/upgrade"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// version is set at build time (-ldflags "-X main.version=…").
var version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "enroll":
			os.Exit(enroll(os.Args[2:]))
		case "main-address": // Main moved to another server (#147): the operator's iptvos main-address
			os.Exit(mainAddress(os.Args[2:]))
		case "upgrade":
			os.Exit(upgradeCmd(os.Args[2:]))
		case "drain":
			os.Exit(drainCmd(os.Args[2:]))
		case "storage-setup", "vod-setup": // vod-setup: its first name (#71)
			os.Exit(storageSetupCmd(os.Args[1], os.Args[2:]))
		case "status": // the operator's iptvos command on a load balancer (statuscmd.go, #186)
			os.Exit(statusCmd(os.Args[2:]))
		case "version": // the updater compares it (lbinstall.sh auto-update, #181)
			fmt.Println(version)
			os.Exit(0)
		}
	}
	path := flag.String("config", os.Getenv("IPTV_AGENT_CONFIG"), "agent config (JSON)")
	state := flag.String("state", "", "LB mode: the state directory written by `iptv-agent enroll` (overrides main.state_dir)")
	flag.Parse()
	// the last lines also stay in memory, for the panel's Logs page
	ring := logring.New(0)
	log := slog.New(logring.Handler(logsafe.New(os.Stderr).Handler(), ring))
	// started by an older agent handing over (iptv-agent upgrade, SIGUSR2)
	child, err := upgrade.FromEnv()
	if err != nil {
		log.Error("handover", "err", err)
		os.Exit(2)
	}
	fail := func(code int, msg string, args ...any) {
		log.Error(msg, args...)
		if child != nil {
			child.Abort(fmt.Errorf("%s", msg))
		}
		os.Exit(code)
	}
	exe := executable()
	if *path == "" {
		fail(2, "no config: -config or IPTV_AGENT_CONFIG")
	}
	cfg, err := agent.LoadConfig(*path)
	if err != nil {
		fail(2, "config", "err", err)
	}
	if *state != "" {
		if cfg.Main == nil {
			cfg.Main = &agent.MainConfig{PlayListen: ":443", HTTPListen: ":80"}
		}
		cfg.Main.StateDir = *state
	}
	a := agent.New(cfg, channel.Timing{}, log)
	a.SetLogRing(ring)
	if err := a.CheckWorkers(); err != nil {
		fail(2, "workers (TLS sources)", "err", err)
	}
	if err := a.CheckFFmpeg(); err != nil {
		fail(2, "ffmpeg (RTMP, SRT, HTTP file and playout sources)", "err", err)
	}

	// signals first: a SIGHUP from a certificate hook during the start must not end the agent
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGUSR2)
	if cfg.Main != nil && cfg.Main.StateDir == "" {
		fail(2, `config has "main" but no state_dir (or -state): refusing to run standalone by mistake`)
	}
	var lb *agent.LB
	var id *uplink.Identity
	if m := cfg.Main; m != nil && m.StateDir != "" {
		id, err = uplink.LoadIdentity(m.StateDir)
		if err != nil {
			fail(2, "LB mode: no enrolled identity (run `iptv-agent enroll`)", "state", m.StateDir, "err", err)
		}
		lb, err = a.EnableLB(agent.LBOptions{RequirePeerPins: true, Identity: id, CertDir: filepath.Join(m.StateDir, "play"),
			UpdateDir: filepath.Join(m.StateDir, "update"), StateDir: m.StateDir, PlayNames: m.PlayNames, Proxied: m.ProxyListen != "", Version: version})
		if err != nil {
			fail(2, "LB mode", "err", err)
		}
	}

	// everything that touches what the old process still owns comes after
	// the handoff: workers, HLS files, the recording and VOD directories
	a.CollectFFmpeg() // FFmpeg processes of an agent that crashed (an old process during a handover stops its own)
	var handoff *upgrade.Handoff
	if child != nil {
		if err := child.Hello(version, agent.CapSources, agent.CapViewers, agent.CapPast, agent.CapIngest, agent.CapWorkers); err != nil {
			fail(1, "handover: hello", "err", err)
		}
		handoff, err = child.Receive(time.Minute)
		if err != nil {
			fail(1, "handover: receive", "err", err)
		}
		n := len(handoff.Conns)
		if err := a.ResumeFrom(handoff.State, handoff.Conns); err != nil {
			log.Warn("handover state not used", "err", err)
		}
		handoff.Conns = nil // the agent's now: a channel may take its source a moment later
		log.Info("took over from the old agent", "connections", n, "listeners", len(handoff.Listeners))
	} else {
		a.Resume() // re-attach the workers a previous agent left running
	}
	if err := startRecording(a, cfg, log); err != nil { // after EnableLB (the node name defaults to the LB id), before serving
		fail(2, "recording", "err", err)
	}

	errc := make(chan error, 4)
	var ls []*listener
	if m := cfg.Main; lb != nil {
		play := lb.PlayServer(m.PlayListen)
		// relays of the seed tree and VOD origin requests between LBs: the
		// link certificate on the play port, picked by the relay server
		// name (mutual TLS)
		a.SetRelayIdentity(id.LB, id.TLS, id.CAs)
		play.TLSConfig = a.RelayTLSConfig(play.TLSConfig)
		port80 := &http.Server{Handler: lb.HTTPHandler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
		ls = append(ls, &listener{name: "play", addr: m.PlayListen, srv: play, tls: true},
			&listener{name: "http", addr: m.HTTPListen, srv: port80})
		if m.ProxyListen != "" { // Caddy on the panel's own server forwards its viewers (#69)
			ls = append(ls, &listener{name: "proxy", addr: m.ProxyListen, srv: lb.ProxyServer(m.ProxyListen)})
		}
	}
	srv := &http.Server{Handler: a.Handler(), ReadHeaderTimeout: 5 * time.Second}
	ls = append(ls, &listener{name: "status", addr: cfg.Listen, srv: srv})
	// drain and upgrade: root and the agent's user only (#129)
	adminSrv := &http.Server{Handler: a.AdminHandler(), ReadHeaderTimeout: 5 * time.Second, ConnContext: agent.AdminConnContext}
	ls = append(ls, &listener{name: "admin", addr: cfg.AdminSocketPath(), srv: adminSrv, unix: true})
	var upgraded atomic.Bool
	closeAgent := sync.OnceFunc(a.Close)
	for _, l := range ls {
		l.srv.RegisterOnShutdown(func() {
			if !upgraded.Load() {
				closeAgent() // ends the viewers' long requests at once
			}
		})
		if err := l.open(handoff); err != nil {
			if l.unix { // viewers do not depend on it: upgrades go by SIGUSR2 then
				log.Error("admin socket: no drain or upgrade calls", "path", l.addr, "err", err)
				continue
			}
			fail(1, "listen", "name", l.name, "addr", l.addr, "err", err)
		}
		l.serve(errc)
	}
	ls = slices.DeleteFunc(ls, func(l *listener) bool { return l.ln == nil })
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	lbStop := func() {}
	runLB := func() {
		if lb != nil {
			lctx, cancel := context.WithCancel(ctx)
			lbStop = cancel
			go lb.Run(lctx)
		}
	}
	runLB()
	if child != nil {
		if err := child.Ready(); err != nil {
			log.Warn("handover: ready not sent", "err", err)
		}
		handoff.Close()
	}
	if err := upgrade.NotifyReady(); err != nil {
		log.Warn("systemd notify", "err", err)
	}
	if lb != nil {
		log.Info("LB mode", "lb", id.LB, "main", id.MainURL, "play", cfg.Main.PlayListen, "http", cfg.Main.HTTPListen,
			"proxy", cfg.Main.ProxyListen)
	}
	log.Info("stream agent listening", "addr", cfg.Listen, "channels", len(cfg.Channels), "version", version, "pid", os.Getpid())

	// upgrade: POST /admin/upgrade on the admin socket (iptv-agent upgrade),
	// SIGUSR2, or a drain with then=restart
	type upgradeReq struct {
		stopWorkers bool
		reply       chan upgradeRes
	}
	reqs := make(chan upgradeReq)
	quit := make(chan struct{}) // the agent is exiting: no more upgrades
	a.OnUpgrade(func(stopWorkers bool) (upgrade.Result, error) {
		r := upgradeReq{stopWorkers: stopWorkers, reply: make(chan upgradeRes, 1)}
		select {
		case reqs <- r:
		case <-quit:
			return upgrade.Result{}, errors.New("the agent is stopping or was upgraded already")
		}
		res := <-r.reply
		return res.res, res.err
	})
	doUpgrade := func(stopWorkers bool) (upgrade.Result, error) {
		log.Info("upgrade: starting the new agent", "binary", exe, "stop_workers", stopWorkers)
		var lbStopped, frozen bool // how far the commit got: the rollback undoes only that
		next := agent.Freezing{StopWorkers: stopWorkers}
		return upgrade.Run(ctx, upgrade.Options{Binary: exe, Args: os.Args[1:], Log: log, ReadyTimeout: time.Minute},
			func(h upgrade.Hello) error {
				next.Sources, next.Past, next.Ingest, next.Workers = h.Can(agent.CapSources), h.Can(agent.CapPast), h.Can(agent.CapIngest), h.Can(agent.CapWorkers)
				if h.Can(agent.CapViewers) {
					next.Keep = cfg.UpgradeKeep()
				}
				return nil
			},
			func() (*upgrade.Handoff, error) {
				h := &upgrade.Handoff{}
				for _, l := range ls {
					f, err := l.handOff()
					if err != nil {
						return h, err
					}
					h.Listeners = append(h.Listeners, upgrade.Listener{Name: l.name, Addr: l.addr, File: f})
				}
				lbStop()
				lbStopped = true
				fr, err := a.Freeze(next)
				frozen = true
				if err != nil {
					return h, err
				}
				h.Conns, h.State = fr.Conns, fr.State
				log.Info("upgrade: handing over", "viewers", fr.Viewers, "sources", len(fr.Conns)-fr.Viewers, "staying", fr.Kept, "tls_viewers_reconnecting", fr.TLSLeft, "channels", fr.Channels)
				return h, nil
			},
			func(h *upgrade.Handoff) {
				log.Error("upgrade failed after the handoff: serving again")
				for _, c := range h.Conns {
					c.File.Close()
				}
				h.Conns = nil
				if frozen {
					a.Thaw()
					if err := startRecording(a, cfg, log); err != nil {
						log.Error("recording not restarted", "err", err)
					}
				}
				for _, l := range ls {
					if h.Listener(l.name) == nil {
						continue // not handed: it still serves
					}
					if err := l.takeBack(h); err != nil {
						log.Error("listener not taken back", "name", l.name, "err", err)
						continue
					}
					l.serve(errc)
				}
				h.Close()
				if lbStopped {
					runLB()
				}
			})
	}

	exit := 0
wait:
	for {
		var r upgradeReq
		select {
		case err := <-errc:
			if !errors.Is(err, http.ErrServerClosed) {
				log.Error("listen", "err", err)
				exit = 1
			}
			break wait
		case s := <-sig:
			switch s {
			case syscall.SIGHUP:
				if lb != nil {
					if err := lb.ReloadCert(); err != nil {
						log.Warn("play certificate not reloaded", "err", err)
					} else {
						log.Info("play certificate reloaded")
					}
				}
				continue
			case syscall.SIGUSR2:
				r = upgradeReq{}
			default:
				log.Info("stopping", "signal", s.String())
				break wait
			}
		case r = <-reqs:
		}
		res, err := doUpgrade(r.stopWorkers)
		if r.reply != nil {
			r.reply <- upgradeRes{res, err}
		}
		if err != nil {
			log.Error("upgrade failed; this agent goes on", "err", err)
			continue
		}
		log.Info("upgrade done: the new agent serves; finishing what is in flight", "pid", res.PID, "version", res.Version)
		upgraded.Store(true)
		a.HandedOver()
		debug.FreeOSMemory() // what the channels held
		break wait
	}
	close(quit)
	stop()
	sctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	grace := time.AfterFunc(5*time.Second, cancel)
	stopped := make(chan struct{}) // by a signal, after an update
	if upgraded.Load() {
		grace.Stop()
		go func() {
			for s := range sig {
				if s == syscall.SIGTERM || s == syscall.SIGINT {
					close(stopped)
					return
				}
			}
		}()
		go func() {
			defer cancel()
			finish(a, stopped)
		}()
	}
	var wg sync.WaitGroup
	for _, l := range ls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := l.srv.Shutdown(sctx); err != nil {
				_ = l.srv.Close()
			}
		}()
	}
	wg.Wait()
	if !upgraded.Load() { // the new process serves the admin socket after an upgrade
		for _, l := range ls {
			if l.unix {
				os.Remove(l.addr)
			}
		}
	}
	if upgraded.Load() {
		a.FinishSources(stopped)
	}
	closeAgent()
	cancel()
	os.Exit(exit)
}

// finish returns when the old process has to end after an update: nobody is
// left whom only it can serve (agent.Stay), and the other requests had their
// time. A signal to stop ends it at once.
func finish(a *agent.Agent, stop <-chan struct{}) {
	others := time.After(agent.UpgradeLinger)
	if a.Stay(stop) {
		time.Sleep(2 * time.Second) // the last answers end properly
		return
	}
	select {
	case <-others:
	case <-stop:
	}
}

type upgradeRes struct {
	res upgrade.Result
	err error
}

// startRecording starts the node's recordings (catch-up, Minute Delay), then
// VOD, whose import pauses while the recording store says the disk is full.
// VOD that cannot start stays off and the report says why (#71): live
// viewers never depend on the VOD library's disk.
func startRecording(a *agent.Agent, cfg agent.Config, log *slog.Logger) error {
	a.StartPushes()
	if err := a.StartRecording(cfg.Record); err != nil {
		return fmt.Errorf("recording: %w", err)
	}
	if cfg.VOD != nil {
		if cfg.Main != nil {
			cfg.VOD.KeepDir = cfg.Main.StateDir // the library's disk may be away, this one is not
		}
		if err := a.EnableVOD(*cfg.VOD); err != nil {
			log.Error("vod is off: it could not start (the report tells Main why)", "err", err)
		}
	}
	return nil
}

// codeArg is the enrollment code: "-" reads it from in (its first line), so
// it is not on the command line (the process list); else the flag's value.
func codeArg(flag string, in io.Reader) (string, error) {
	if flag != "-" {
		return flag, nil
	}
	line, err := bufio.NewReader(io.LimitReader(in, 512)).ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// mainAddress points this server's identity at another Main (#147): the
// new address must answer with a certificate of the link CA this server
// already trusts, so only a Main restored from this panel's backup is
// taken. The agent connects there after its next start.
func mainAddress(args []string) int {
	fs := flag.NewFlagSet("main-address", flag.ContinueOnError)
	u := fs.String("url", "", "the new Main's control endpoint: https://host[:port] (port 8444 when none)")
	state := fs.String("state", "", "the state directory with the identity")
	show := fs.Bool("show", false, "print the address in use and change nothing")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *state == "" || (*u == "" && !*show) {
		fmt.Fprintln(os.Stderr, "usage: iptv-agent main-address -state <dir> -url https://<host>[:port] | -show")
		return 2
	}
	if *show {
		id, err := uplink.LoadIdentity(*state)
		if err != nil {
			fmt.Fprintln(os.Stderr, "main-address:", err)
			return 1
		}
		fmt.Println(id.MainURL)
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	got, err := uplink.Repoint(ctx, *state, *u)
	if err != nil {
		fmt.Fprintln(os.Stderr, "main-address:", err)
		return 1
	}
	fmt.Printf("Main's address: %s (its certificate chains to this server's link CA)\n", got)
	return 0
}

// enroll registers this server with Main and writes its identity.
func enroll(args []string) int {
	fs := flag.NewFlagSet("enroll", flag.ContinueOnError)
	u := fs.String("url", "", "Main's enrollment URL (https)")
	code := fs.String("code", "", "the one-time code from the panel (-: read from standard input, off the command line)")
	state := fs.String("state", "", "state directory for the identity")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c, err := codeArg(*code, os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "enroll: reading the code:", err)
		return 2
	}
	*code = c
	if *u == "" || *code == "" || *state == "" {
		fmt.Fprintln(os.Stderr, "usage: iptv-agent enroll -url <enroll URL> -code <code|-> -state <dir>")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id, err := uplink.Enroll(ctx, *u, *code, *state)
	if err != nil {
		fmt.Fprintln(os.Stderr, "enroll:", err)
		return 1
	}
	fmt.Printf("enrolled as LB %d; Main %s; identity in %s\n", id.LB, id.MainURL, *state)
	return 0
}
