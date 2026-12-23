package main

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
	"github.com/IPTVOS/iptvos/tools/bench/report"
)

// collector samples agents (status.json), processes (/proc) and the network
// interfaces of the machine it runs on, and the test sources' events.
type collector struct {
	node     string
	status   []string // status.json URLs
	events   string   // iptv-testsrc /events URL
	procRoot string   // "" or a /proc directory
	procs    []string // process name prefixes
	client   *http.Client
	enc      *json.Encoder
	flush    func() error
	srcSeq   uint64
	clkTck   float64
}

func (c *collector) run(ctx context.Context, every time.Duration) {
	c.write(report.NodeInfo{K: "node", Node: c.node, T: time.Now().UnixMilli(), Addrs: localAddrs()})
	for {
		now := time.Now()
		c.sample(ctx, now.UnixMilli())
		_ = c.flush()
		next := time.Now().Truncate(every).Add(every)
		if !sleep(ctx, time.Until(next)) {
			return
		}
	}
}

func (c *collector) write(v any) { _ = c.enc.Encode(v) }

func (c *collector) sample(ctx context.Context, t int64) {
	for i, u := range c.status {
		node := c.node
		if len(c.status) > 1 {
			node += "-" + strconv.Itoa(i+1)
		}
		c.write(c.agentSample(ctx, node, u, t))
	}
	if c.procRoot != "" {
		for _, p := range c.procSamples(t) {
			c.write(p)
		}
		for _, n := range netSamples(c.procRoot, c.node, t) {
			c.write(n)
		}
	}
	if c.events != "" {
		c.sourceEvents(ctx)
	}
}

func (c *collector) agentSample(ctx context.Context, node, u string, t int64) report.AgentSample {
	s := report.AgentSample{K: "agent", Node: node, T: t}
	var st agent.StatusView
	if err := getJSON(ctx, c.client, u, &st); err != nil {
		s.Err = shortErr(err)
		return s
	}
	s.Up, s.Uptime, s.ChannelsRunning, s.Viewers = true, st.UptimeSeconds, st.ChannelsRunning, st.Viewers
	s.BufferBytes, s.Refused, s.Draining = st.BufferBytes, st.Refused, st.Draining
	for _, w := range st.Workers {
		s.Workers = append(s.Workers, report.WorkerSample{PID: w.PID, Sessions: w.Sessions})
	}
	for _, ch := range st.Channels {
		if !ch.Running && ch.Viewers == 0 && ch.HLS == nil && ch.LastFailedAt == nil {
			continue // never started: left out to keep the file small
		}
		cs := report.ChanSample{ID: ch.ID, Running: ch.Running, Viewers: ch.Viewers, InBytes: ch.InBytes,
			Stalls: ch.Stalls, Failures: ch.Failures}
		if ch.LastFailedAt != nil {
			cs.LastFailed = ch.LastFailedAt.UnixMilli()
		}
		if ch.HLS != nil {
			cs.HLS, cs.Slate = ch.HLS.Sessions, ch.HLS.Slate
		}
		s.Channels = append(s.Channels, cs)
	}
	return s
}

func (c *collector) sourceEvents(ctx context.Context) {
	var r struct {
		Next   uint64            `json:"next"`
		Events []report.SrcEvent `json:"events"`
	}
	if err := getJSON(ctx, c.client, c.events+"?since="+strconv.FormatUint(c.srcSeq, 10), &r); err != nil {
		return
	}
	for _, e := range r.Events {
		e.K = "src"
		c.write(e)
	}
	c.srcSeq = r.Next
}

// procSamples reads every process whose name starts with one of c.procs.
func (c *collector) procSamples(t int64) []report.ProcSample {
	ents, err := os.ReadDir(c.procRoot)
	if err != nil {
		return nil
	}
	var out []report.ProcSample
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join(c.procRoot, e.Name())
		comm, err := os.ReadFile(filepath.Join(dir, "comm"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(comm))
		if !hasPrefix(name, c.procs) {
			continue
		}
		p := report.ProcSample{K: "proc", Node: c.node, T: t, Name: name, PID: pid}
		if b, err := os.ReadFile(filepath.Join(dir, "status")); err == nil {
			parseProcStatus(string(b), &p)
		}
		if b, err := os.ReadFile(filepath.Join(dir, "stat")); err == nil {
			p.CPU = parseProcCPU(string(b), c.clkTck)
		}
		if fds, err := os.ReadDir(filepath.Join(dir, "fd")); err == nil {
			p.FDs = len(fds)
			for _, fd := range fds {
				if l, err := os.Readlink(filepath.Join(dir, "fd", fd.Name())); err == nil && strings.HasPrefix(l, "socket:") {
					p.Sockets++
				}
			}
		}
		out = append(out, p)
	}
	return out
}

func hasPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if p != "" && strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// parseProcStatus reads VmRSS, RssAnon, RssFile, RssShmem (kB) and Threads.
func parseProcStatus(s string, p *report.ProcSample) {
	for _, ln := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(ln, ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		n, err := strconv.ParseInt(f[0], 10, 64)
		if err != nil {
			continue
		}
		switch k {
		case "VmRSS":
			p.RSS = n << 10
		case "RssAnon":
			p.Anon = n << 10
		case "RssFile":
			p.File = n << 10
		case "RssShmem":
			p.Shmem = n << 10
		case "Threads":
			p.Threads = int(n)
		}
	}
}

// parseProcCPU reads utime + stime (fields 14 and 15 of /proc/<pid>/stat)
// in seconds. The command name (field 2) may hold spaces and parentheses.
func parseProcCPU(s string, clkTck float64) float64 {
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0
	}
	f := strings.Fields(s[i+1:]) // f[0] is field 3 (state)
	if len(f) < 13 {
		return 0
	}
	u, _ := strconv.ParseFloat(f[11], 64)
	sy, _ := strconv.ParseFloat(f[12], 64)
	return (u + sy) / clkTck
}

// netSamples reads <proc>/net/dev.
func netSamples(procRoot, node string, t int64) []report.NetSample {
	b, err := os.ReadFile(filepath.Join(procRoot, "net", "dev"))
	if err != nil {
		return nil
	}
	return parseNetDev(string(b), node, t)
}

func parseNetDev(s, node string, t int64) []report.NetSample {
	var out []report.NetSample
	for _, ln := range strings.Split(s, "\n") {
		name, rest, ok := strings.Cut(ln, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		f := strings.Fields(rest)
		if len(f) < 9 || name == "lo" {
			continue
		}
		rx, err1 := strconv.ParseUint(f[0], 10, 64)
		tx, err2 := strconv.ParseUint(f[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		out = append(out, report.NetSample{K: "net", Node: node, T: t, Iface: name, RX: rx, TX: tx})
	}
	return out
}

func localAddrs() []string {
	var out []string
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() {
			out = append(out, ipn.IP.String())
		}
	}
	return out
}

// openOut opens a result file; a name ending in .gz is gzip-compressed
// (flushed after every sample, so a killed collector leaves what it had).
func openOut(path string) (io.Writer, func() error, func() error, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, nil, nil, err
	}
	bw := bufio.NewWriterSize(f, 256<<10)
	if !strings.HasSuffix(path, ".gz") {
		return bw, bw.Flush, func() error { bw.Flush(); return f.Close() }, nil
	}
	gz := gzip.NewWriter(bw)
	flush := func() error {
		if err := gz.Flush(); err != nil {
			return err
		}
		return bw.Flush()
	}
	closeFn := func() error {
		gz.Close()
		bw.Flush()
		return f.Close()
	}
	return gz, flush, closeFn, nil
}
