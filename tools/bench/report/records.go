// Package report reads what a bench run wrote (the load generators' plays
// and ticks, the collectors' agent, process and network samples, the test
// sources' events), checks it against the acceptance criteria of plan 21
// §12 and writes report.md with PNG charts.
package report

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Every line of a result file is one JSON object; its "k" names the kind.

// Meta describes one load generator's run.
type Meta struct {
	K         string   `json:"k"` // "meta"
	Gen       string   `json:"gen"`
	Scenario  string   `json:"scenario"`
	Start     int64    `json:"t"`      // Unix ms
	Target    string   `json:"target"` // "panel" or "agent"
	Servers   []string `json:"servers"`
	Channels  int      `json:"channels"`
	Levels    []int    `json:"levels"`
	StepMS    int64    `json:"step_ms"`
	HLS       float64  `json:"hls"`
	Steady    float64  `json:"steady"`
	WatchMS   int64    `json:"watch_ms"`
	Zipf      float64  `json:"zipf"`
	JitterMS  int64    `json:"jitter_ms"`
	Version   string   `json:"version"`
	Lines     int      `json:"lines,omitempty"`
	CmdLine   string   `json:"cmdline"`
	StopT     int64    `json:"stop,omitempty"` // written at the end
	Unhealthy string   `json:"unhealthy,omitempty"`
}

// Play is one viewer on one channel: from the request to leaving it.
type Play struct {
	K          string     `json:"k"` // "play"
	Gen        string     `json:"gen"`
	Start      int64      `json:"t"`
	End        int64      `json:"end"`
	Step       int        `json:"step"`
	Ch         string     `json:"ch"`
	Fmt        string     `json:"fmt"`              // ts or hls
	Server     string     `json:"server,omitempty"` // host that served it (after redirects)
	Hot        bool       `json:"hot"`              // the channel was playing on that server already
	Steady     bool       `json:"steady,omitempty"` // a viewer that never zaps
	Status     int        `json:"status,omitempty"` // HTTP status of the first failed request
	TTFB       float64    `json:"ttfb_ms"`          // first byte of media; -1 none
	Zap        float64    `json:"zap_ms"`           // first keyframe; -1 none
	Watch      int64      `json:"watch_ms"`         // from the first keyframe to the end
	StallMS    int64      `json:"stall_ms"`
	StallN     int        `json:"stall_n"`
	Stalls     [][2]int64 `json:"stalls,omitempty"` // start (Unix ms), length (ms); the first 100
	Gaps       [][2]int64 `json:"gaps,omitempty"`   // TS: no data for ≥ 1 s: start, end (Unix ms); the first 100
	Bytes      int64      `json:"bytes"`
	Reconnects int        `json:"reconnects,omitempty"`
	Rejoins    int        `json:"rejoins,omitempty"` // HLS: back to the live edge
	Jumps      int        `json:"jumps,omitempty"`   // timestamp jumps over 5 s seen by the viewer
	Err        string     `json:"err,omitempty"`
	Fatal      bool       `json:"fatal,omitempty"`   // the viewer gave up (no data, playlist gone, sequence back)
	Aborted    bool       `json:"aborted,omitempty"` // the run ended before the first keyframe (not a failure)

	// bench zap: a player that holds some media before it plays
	Plays  float64 `json:"plays_ms,omitempty"`  // it held enough and plays; -1 never
	Behind float64 `json:"behind_ms,omitempty"` // its picture behind the live edge at the end
}

// Tick is a generator's state every few seconds.
type Tick struct {
	K       string `json:"k"` // "tick"
	Gen     string `json:"gen"`
	T       int64  `json:"t"`
	Step    int    `json:"step"`
	Target  int    `json:"target"`
	Viewers int    `json:"viewers"` // viewers running
	Playing int    `json:"playing"` // of them with a picture
	Started int    `json:"started"` // plays started in the interval
	Failed  int    `json:"failed"`  // plays that never got a picture, in the interval
	Bytes   int64  `json:"bytes"`   // received in the interval
	Ms      int64  `json:"ms"`      // interval length
}

// Event is something scripted during a run (an upgrade, a step).
type Event struct {
	K      string `json:"k"` // "event"
	T      int64  `json:"t"`
	Name   string `json:"name"` // exec_start, exec_done, step, upgrade_start, upgrade_done, …
	Detail string `json:"detail,omitempty"`
	Gen    string `json:"gen,omitempty"`
}

// ChanSample is one channel in an agent sample.
type ChanSample struct {
	ID         string `json:"id"`
	Running    bool   `json:"r,omitempty"`
	Viewers    int    `json:"v,omitempty"`
	InBytes    uint64 `json:"in,omitempty"`
	Stalls     uint64 `json:"st,omitempty"`
	Failures   uint64 `json:"f,omitempty"`
	LastFailed int64  `json:"lf,omitempty"` // Unix ms
	HLS        int    `json:"hls,omitempty"`
	Slate      bool   `json:"slate,omitempty"`
}

// WorkerSample is one worker process in an agent sample.
type WorkerSample struct {
	PID      int `json:"pid"`
	Sessions int `json:"sessions"`
}

// AgentSample is one poll of an agent's status.json.
type AgentSample struct {
	K               string         `json:"k"` // "agent"
	Node            string         `json:"node"`
	T               int64          `json:"t"`
	Up              bool           `json:"up"`
	Err             string         `json:"err,omitempty"`
	Uptime          float64        `json:"uptime,omitempty"`
	ChannelsRunning int            `json:"running,omitempty"`
	Viewers         int64          `json:"viewers,omitempty"`
	BufferBytes     int            `json:"buffer,omitempty"`
	Refused         uint64         `json:"refused,omitempty"`
	Draining        bool           `json:"draining,omitempty"`
	Workers         []WorkerSample `json:"workers,omitempty"`
	Channels        []ChanSample   `json:"ch,omitempty"`
}

// ProcSample is one process from /proc.
type ProcSample struct {
	K       string  `json:"k"` // "proc"
	Node    string  `json:"node"`
	T       int64   `json:"t"`
	Name    string  `json:"name"`
	PID     int     `json:"pid"`
	CPU     float64 `json:"cpu"` // user + system seconds since start
	RSS     int64   `json:"rss"`
	Anon    int64   `json:"anon"`
	File    int64   `json:"file"`
	Shmem   int64   `json:"shmem"`
	FDs     int     `json:"fds"`
	Sockets int     `json:"sockets"`
	Threads int     `json:"threads"`
}

// NetSample is one network interface's counters.
type NetSample struct {
	K     string `json:"k"` // "net"
	Node  string `json:"node"`
	T     int64  `json:"t"`
	Iface string `json:"iface"`
	RX    uint64 `json:"rx"`
	TX    uint64 `json:"tx"`
}

// SrcEvent is one event of a test source (iptv-testsrc GET /events).
type SrcEvent struct {
	K     string `json:"k"` // "src"
	Seq   uint64 `json:"seq"`
	T     int64  `json:"t"`
	Ch    int    `json:"ch"`
	Route string `json:"route"`
	Kind  string `json:"kind"`
	Peer  string `json:"peer"`
}

// NodeInfo is a collector's node and its addresses (to match the test
// sources' peers to nodes).
type NodeInfo struct {
	K     string   `json:"k"` // "node"
	Node  string   `json:"node"`
	T     int64    `json:"t"`
	Addrs []string `json:"addrs"`
}

// Data is everything read from a run.
type Data struct {
	Metas   []Meta
	Plays   []Play
	Ticks   []Tick
	Events  []Event
	Agents  []AgentSample
	Procs   []ProcSample
	Nets    []NetSample
	Src     []SrcEvent
	Nodes   []NodeInfo
	Files   []string
	Skipped int // lines that were not understood (a cut-off last line, say)
}

// Load reads every *.jsonl and *.jsonl.gz file in the given files or
// directories (not recursively).
func Load(paths ...string) (*Data, error) {
	d := &Data{}
	var files []string
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !st.IsDir() {
			files = append(files, p)
			continue
		}
		ents, err := os.ReadDir(p)
		if err != nil {
			return nil, err
		}
		for _, e := range ents {
			if n := e.Name(); !e.IsDir() && (strings.HasSuffix(n, ".jsonl") || strings.HasSuffix(n, ".jsonl.gz")) {
				files = append(files, filepath.Join(p, n))
			}
		}
	}
	sort.Strings(files)
	for _, f := range files {
		if err := d.readFile(f); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		d.Files = append(d.Files, f)
	}
	// a generator writes its meta at the start and again with its stop time
	metas := d.Metas[:0]
	idx := map[[2]any]int{}
	for _, m := range d.Metas {
		k := [2]any{m.Gen, m.Start}
		if i, ok := idx[k]; ok {
			if m.StopT != 0 {
				metas[i] = m
			}
			continue
		}
		idx[k] = len(metas)
		metas = append(metas, m)
	}
	d.Metas = metas
	sort.Slice(d.Plays, func(i, j int) bool { return d.Plays[i].Start < d.Plays[j].Start })
	sort.Slice(d.Ticks, func(i, j int) bool { return d.Ticks[i].T < d.Ticks[j].T })
	sort.Slice(d.Events, func(i, j int) bool { return d.Events[i].T < d.Events[j].T })
	sort.SliceStable(d.Agents, func(i, j int) bool { return d.Agents[i].T < d.Agents[j].T })
	sort.SliceStable(d.Procs, func(i, j int) bool { return d.Procs[i].T < d.Procs[j].T })
	sort.SliceStable(d.Nets, func(i, j int) bool { return d.Nets[i].T < d.Nets[j].T })
	sort.SliceStable(d.Src, func(i, j int) bool { return d.Src[i].T < d.Src[j].T })
	return d, nil
}

func (d *Data) readFile(name string) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(name, ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		r = gz
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		d.line(sc.Bytes())
	}
	// a collector that was killed leaves a gzip stream without its end:
	// what was flushed before is kept
	if err := sc.Err(); err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	return nil
}

func (d *Data) line(b []byte) {
	var head struct {
		K string `json:"k"`
	}
	if json.Unmarshal(b, &head) != nil {
		d.Skipped++
		return
	}
	var err error
	switch head.K {
	case "meta":
		var v Meta
		if err = json.Unmarshal(b, &v); err == nil {
			d.Metas = append(d.Metas, v)
		}
	case "play":
		var v Play
		if err = json.Unmarshal(b, &v); err == nil {
			d.Plays = append(d.Plays, v)
		}
	case "tick":
		var v Tick
		if err = json.Unmarshal(b, &v); err == nil {
			d.Ticks = append(d.Ticks, v)
		}
	case "event":
		var v Event
		if err = json.Unmarshal(b, &v); err == nil {
			d.Events = append(d.Events, v)
		}
	case "agent":
		var v AgentSample
		if err = json.Unmarshal(b, &v); err == nil {
			d.Agents = append(d.Agents, v)
		}
	case "proc":
		var v ProcSample
		if err = json.Unmarshal(b, &v); err == nil {
			d.Procs = append(d.Procs, v)
		}
	case "net":
		var v NetSample
		if err = json.Unmarshal(b, &v); err == nil {
			d.Nets = append(d.Nets, v)
		}
	case "src":
		var v SrcEvent
		if err = json.Unmarshal(b, &v); err == nil {
			d.Src = append(d.Src, v)
		}
	case "node":
		var v NodeInfo
		if err = json.Unmarshal(b, &v); err == nil {
			d.Nodes = append(d.Nodes, v)
		}
	default:
		d.Skipped++
	}
	if err != nil {
		d.Skipped++
	}
}

// Normalize puts every channel id in the test sources' numbering, so
// plays, agent samples and source events meet: the agent's LB-mode ids
// ("c<stream id>") become the stream id, and with srcOf (channel or stream
// id -> iptv-testsrc channel number, from a -chmap file) both plays and
// samples are renamed. Without srcOf the ids must equal the source numbers
// (as in scripts/bench/local.sh).
func (d *Data) Normalize(srcOf map[string]string) {
	name := func(id string) string {
		if rest, ok := strings.CutPrefix(id, "c"); ok && rest != "" && strings.Trim(rest, "0123456789") == "" {
			id = rest
		}
		if n, ok := srcOf[id]; ok {
			return n
		}
		return id
	}
	for i := range d.Plays {
		d.Plays[i].Ch = name(d.Plays[i].Ch)
	}
	for i := range d.Agents {
		for j := range d.Agents[i].Channels {
			d.Agents[i].Channels[j].ID = name(d.Agents[i].Channels[j].ID)
		}
	}
}

// LoadChannelMap reads "channel-id testsrc-number" per line (# comments).
func LoadChannelMap(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for i, ln := range strings.Split(string(b), "\n") {
		if j := strings.IndexByte(ln, '#'); j >= 0 {
			ln = ln[:j]
		}
		f := strings.Fields(ln)
		if len(f) == 0 {
			continue
		}
		if len(f) != 2 {
			return nil, fmt.Errorf("%s:%d: want \"channel-id testsrc-number\"", path, i+1)
		}
		m[f[0]] = f[1]
	}
	return m, nil
}

// Span is the run's first and last time over all records (Unix ms).
func (d *Data) Span() (start, stop int64) {
	upd := func(t int64) {
		if t == 0 {
			return
		}
		if start == 0 || t < start {
			start = t
		}
		if t > stop {
			stop = t
		}
	}
	for _, m := range d.Metas {
		upd(m.Start)
		upd(m.StopT)
	}
	for _, p := range d.Plays {
		upd(p.Start)
		upd(p.End)
	}
	for _, t := range d.Ticks {
		upd(t.T)
	}
	return start, stop
}

// Scenario is the scenario the generators ran ("" without a meta record).
func (d *Data) Scenario() string {
	for _, m := range d.Metas {
		if m.Scenario != "" {
			return m.Scenario
		}
	}
	return ""
}
