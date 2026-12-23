// Package sysmon samples resource usage for the admin panel:
//
//   - host: CPU, memory, load and uptime from /proc (inside a container these
//     files describe the whole Docker host / VM, not just this container),
//   - services: per-service CPU, memory and PIDs – natively from the systemd
//     units' cgroups (production), or per container from the Docker Engine API
//     through a read-only socket proxy (development),
//
// A background loop samples every interval and keeps a short history ring.
package sysmon

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Options struct {
	DockerURL string // e.g. http://iptv-docker-proxy:2375; "" disables container stats
	Project   string // docker compose project name (label filter)
	// Units: native installations – service name → systemd unit (e.g.
	// "core" → "iptvos-core.service"); used when DockerURL is empty.
	Units    map[string]string
	Interval time.Duration
	History  int // samples kept
	// DataDir: the disk holding the panel data is reported as the host's disk.
	DataDir string
}

type HostStats struct {
	Cores     int     `json:"cores"`
	CPUPct    float64 `json:"cpu_pct"` // 0-100 of all cores
	MemTotal  uint64  `json:"mem_total"`
	MemUsed   uint64  `json:"mem_used"`
	Load1     float64 `json:"load1"`
	Load5     float64 `json:"load5"`
	Load15    float64 `json:"load15"`
	UptimeSec float64 `json:"uptime_sec"`
	NetRxRate float64 `json:"net_rx_rate"` // bytes/s, all interfaces except loopback
	NetTxRate float64 `json:"net_tx_rate"`
	IOWaitPct float64 `json:"iowait_pct"` // 0-100 of all cores, time spent waiting for disks
	// The data disk (DataDir); zero when unknown.
	DiskPct   float64 `json:"disk_pct"`
	DiskUsed  uint64  `json:"disk_used"`
	DiskTotal uint64  `json:"disk_total"`
}

type ServiceStats struct {
	Service   string  `json:"service"`
	CPUPct    float64 `json:"cpu_pct"` // % of ONE core, like `docker stats`
	MemBytes  uint64  `json:"mem_bytes"`
	NetRxRate float64 `json:"net_rx_rate"` // bytes/s
	NetTxRate float64 `json:"net_tx_rate"`
	PIDs      int     `json:"pids"`
}

type Point struct {
	T   int64              `json:"t"` // unix ms
	CPU map[string]float64 `json:"cpu"`
	Mem map[string]uint64  `json:"mem"`
}

type Snapshot struct {
	Time time.Time `json:"time"`
	Host HostStats `json:"host"`
	// DockerAvailable: per-service figures exist (Docker, systemd units, or
	// at least this process itself – see Source).
	DockerAvailable bool           `json:"docker_available"`
	Source          string         `json:"source"` // docker | systemd | self
	Services        []ServiceStats `json:"services"`
	TotalCPUPct     float64        `json:"total_cpu_pct"`
	TotalMemBytes   uint64         `json:"total_mem_bytes"`
	IntervalSec     float64        `json:"interval_sec"`
	History         []Point        `json:"history"`
}

type Monitor struct {
	o      Options
	client *http.Client

	mu   sync.RWMutex
	snap Snapshot
	hist []Point

	host      HostSampler
	self      SelfSampler
	prevCont  map[string]contSample
	prevUnit  map[string]unitSample
	firstPass bool
}

func New(o Options) *Monitor {
	if o.Interval <= 0 {
		o.Interval = 5 * time.Second
	}
	if o.History <= 0 {
		o.History = 120
	}
	return &Monitor{o: o, client: &http.Client{Timeout: 4 * time.Second}, prevCont: map[string]contSample{}, prevUnit: map[string]unitSample{}, firstPass: true,
		host: HostSampler{DataDir: o.DataDir}}
}

// Snapshot returns the latest sample including history.
func (m *Monitor) Snapshot() Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := m.snap
	s.History = append([]Point(nil), m.hist...)
	return s
}

func (m *Monitor) Run(ctx context.Context) {
	t := time.NewTicker(m.o.Interval)
	defer t.Stop()
	m.sample(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.sample(ctx)
		}
	}
}

func (m *Monitor) sample(ctx context.Context) {
	now := time.Now()
	snap := Snapshot{Time: now, Host: m.hostStats(), IntervalSec: m.o.Interval.Seconds()}

	if m.o.DockerURL != "" {
		services, err := m.dockerStats(ctx, now)
		if err == nil {
			snap.DockerAvailable, snap.Source = true, "docker"
			snap.Services = services
		}
	} else if m.systemdAvailable() {
		snap.DockerAvailable, snap.Source = true, "systemd" // per-service stats from the units' cgroups
		snap.Services = m.systemdStats(now)
	}
	if !snap.DockerAvailable {
		// Neither Docker nor systemd units (a bare binary): at least this
		// process is known.
		if self, ok := m.self.Sample(now); ok {
			snap.DockerAvailable, snap.Source = true, "self"
			snap.Services = []ServiceStats{self}
		}
	}
	for _, s := range snap.Services {
		snap.TotalCPUPct += s.CPUPct
		snap.TotalMemBytes += s.MemBytes
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.snap = snap
	if snap.DockerAvailable && !m.firstPass { // first pass has no CPU deltas yet
		p := Point{T: now.UnixMilli(), CPU: map[string]float64{}, Mem: map[string]uint64{}}
		for _, s := range snap.Services {
			p.CPU[s.Service] = s.CPUPct
			p.Mem[s.Service] = s.MemBytes
		}
		m.hist = append(m.hist, p)
		if len(m.hist) > m.o.History {
			m.hist = m.hist[len(m.hist)-m.o.History:]
		}
	}
	m.firstPass = false
}

// ---- host (/proc) --------------------------------------------------------

type cpuTimes struct{ total, idle, iowait uint64 }

func readCPU() (cpuTimes, bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return cpuTimes{}, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return cpuTimes{}, false
	}
	fields := strings.Fields(sc.Text())
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuTimes{}, false
	}
	var t cpuTimes
	for i, v := range fields[1:] {
		n, _ := strconv.ParseUint(v, 10, 64)
		if i == 7 { // steal is counted; guest/guest_nice are already in user
			t.total += n
			break
		}
		t.total += n
		if i == 3 || i == 4 { // idle, iowait
			t.idle += n
		}
		if i == 4 {
			t.iowait = n
		}
	}
	return t, true
}

func (m *Monitor) hostStats() HostStats { return m.host.Sample() }

// HostSampler measures the machine from /proc; CPU and network rates are
// computed against the previous call. Used by the main server's monitor and
// by the node agent on every load balancer.
type HostSampler struct {
	// DataDir: the disk holding it is reported (DiskPct …); "" = none.
	DataDir string
	prevCPU cpuTimes
	prevRx  uint64
	prevTx  uint64
	prevAt  time.Time
}

func readNet() (rx, tx uint64) {
	b, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return 0, 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		rx += r
		tx += t
	}
	return rx, tx
}

func (s *HostSampler) Sample() HostStats {
	h := HostStats{Cores: runtime.NumCPU()}
	now := time.Now()
	if cur, ok := readCPU(); ok {
		if dt := cur.total - s.prevCPU.total; s.prevCPU.total > 0 && dt > 0 {
			h.CPUPct = 100 * float64(dt-(cur.idle-s.prevCPU.idle)) / float64(dt)
			if cur.iowait >= s.prevCPU.iowait {
				h.IOWaitPct = 100 * float64(cur.iowait-s.prevCPU.iowait) / float64(dt)
			}
		}
		s.prevCPU = cur
	}
	rx, tx := readNet()
	if sec := now.Sub(s.prevAt).Seconds(); !s.prevAt.IsZero() && sec > 0 && rx >= s.prevRx && tx >= s.prevTx {
		h.NetRxRate = float64(rx-s.prevRx) / sec
		h.NetTxRate = float64(tx-s.prevTx) / sec
	}
	s.prevRx, s.prevTx, s.prevAt = rx, tx, now
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		var total, avail uint64
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			v, _ := strconv.ParseUint(f[1], 10, 64)
			switch f[0] {
			case "MemTotal:":
				total = v * 1024
			case "MemAvailable:":
				avail = v * 1024
			}
		}
		h.MemTotal, h.MemUsed = total, total-avail
	}
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		f := strings.Fields(string(b))
		if len(f) >= 3 {
			h.Load1, _ = strconv.ParseFloat(f[0], 64)
			h.Load5, _ = strconv.ParseFloat(f[1], 64)
			h.Load15, _ = strconv.ParseFloat(f[2], 64)
		}
	}
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			h.UptimeSec, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	if used, total, ok := DiskUsage(s.DataDir); ok {
		h.DiskUsed, h.DiskTotal, h.DiskPct = used, total, 100*float64(used)/float64(total)
	}
	return h
}

// ---- containers (Docker Engine API) ----------------------------------------

type contSample struct {
	at       time.Time
	cpu, sys uint64
	rx, tx   uint64
}

type dockerContainer struct {
	ID     string            `json:"Id"`
	State  string            `json:"State"`
	Labels map[string]string `json:"Labels"`
}

type dockerStats struct {
	CPU struct {
		Usage struct {
			Total uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		System uint64 `json:"system_cpu_usage"`
		Online int    `json:"online_cpus"`
	} `json:"cpu_stats"`
	Memory struct {
		Usage uint64            `json:"usage"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
	Networks map[string]struct {
		Rx uint64 `json:"rx_bytes"`
		Tx uint64 `json:"tx_bytes"`
	} `json:"networks"`
	PIDs struct {
		Current int `json:"current"`
	} `json:"pids_stats"`
}

func (m *Monitor) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.o.DockerURL+path, nil)
	if err != nil {
		return err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("docker %s: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (m *Monitor) dockerStats(ctx context.Context, now time.Time) ([]ServiceStats, error) {
	filter, _ := json.Marshal(map[string][]string{"label": {"com.docker.compose.project=" + m.o.Project}})
	var list []dockerContainer
	if err := m.get(ctx, "/containers/json?filters="+url.QueryEscape(string(filter)), &list); err != nil {
		return nil, err
	}

	type result struct {
		svc ServiceStats
		ok  bool
	}
	results := make([]result, len(list))
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i, c := range list {
		wg.Add(1)
		go func(i int, c dockerContainer) {
			defer wg.Done()
			svcName := c.Labels["com.docker.compose.service"]
			var st dockerStats
			if err := m.get(ctx, "/containers/"+c.ID+"/stats?stream=false&one-shot=true", &st); err != nil {
				return
			}
			s := ServiceStats{Service: svcName, PIDs: st.PIDs.Current}
			// Same formula as `docker stats`: working set excludes reclaimable page cache.
			inactive := st.Memory.Stats["inactive_file"]
			if inactive == 0 {
				inactive = st.Memory.Stats["total_inactive_file"]
			}
			if st.Memory.Usage > inactive {
				s.MemBytes = st.Memory.Usage - inactive
			}
			var rx, tx uint64
			for _, n := range st.Networks {
				rx += n.Rx
				tx += n.Tx
			}
			cur := contSample{at: now, cpu: st.CPU.Usage.Total, sys: st.CPU.System, rx: rx, tx: tx}

			mu.Lock()
			prev, had := m.prevCont[c.ID]
			m.prevCont[c.ID] = cur
			mu.Unlock()
			if had {
				if dSys := cur.sys - prev.sys; dSys > 0 && cur.cpu >= prev.cpu {
					online := st.CPU.Online
					if online == 0 {
						online = runtime.NumCPU()
					}
					s.CPUPct = float64(cur.cpu-prev.cpu) / float64(dSys) * float64(online) * 100
				}
				if secs := cur.at.Sub(prev.at).Seconds(); secs > 0 {
					if cur.rx >= prev.rx {
						s.NetRxRate = float64(cur.rx-prev.rx) / secs
					}
					if cur.tx >= prev.tx {
						s.NetTxRate = float64(cur.tx-prev.tx) / secs
					}
				}
			}
			results[i] = result{svc: s, ok: true}

		}(i, c)
	}
	wg.Wait()

	services := make([]ServiceStats, 0, len(results))
	for _, r := range results {
		if r.ok {
			services = append(services, r.svc)
		}
	}
	sort.Slice(services, func(i, j int) bool { return services[i].Service < services[j].Service })
	return services, nil
}
