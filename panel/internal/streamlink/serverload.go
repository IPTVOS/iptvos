package streamlink

import (
	"context"
	"math"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// A server's load over the last day (#145, K-228): the main loop samples
// the fresh reports' HostLoad (protocol 17) with the statistics' samples
// (statmeter.go), averages them per server and minute, and writes one row
// per server and minute to engine_server_load; rows older than a day go.
// The server page draws its charts from them.

// loadKeep is how long the minutes are kept.
const loadKeep = 25 * time.Hour

// LoadPoint is one minute of a server's load.
type LoadPoint struct {
	T       time.Time `json:"t"`
	CPU     *float64  `json:"cpu"`     // % of all cores
	Mem     *float64  `json:"mem"`     // % of the memory in use
	Disk    *float64  `json:"disk"`    // % of its fullest disk (protocol 18)
	NetIn   *int64    `json:"net_in"`  // bits per second
	NetOut  *int64    `json:"net_out"` // bits per second
	Viewers int       `json:"viewers"`
}

type loadAcc struct {
	n                int
	cpu, mem         float64
	disk             float64
	disks            int
	in, out          int64
	viewers          int
	cpuSeen, netSeen int
	memSeen          int
}

// loadMeter is the minute in progress (e.mu held).
type loadMeter struct {
	minute  time.Time
	servers map[uint32]*loadAcc
	pruned  time.Time
	high    map[uint32]*highLoad // the servers whose CPU or memory is busy
}

// A busy processor or memory becomes a hint (IssueCPUBusy, IssueMemBusy) once
// the minutes' averages stayed high for busyAfter; it ends below busyEnd, so
// a load that swings around the limit is one hint.
const (
	busyFrom  = 90.0
	busyEnd   = 80.0
	busyAfter = 10 * time.Minute
)

// highLoad is since when a server's processor and memory are busy (zero:
// they are not) and the last minute's averages.
type highLoad struct {
	cpuSince, memSince time.Time
	cpu, mem           float64
}

// note takes the minutes that ended; a server without one starts afresh.
func (m *loadMeter) note(rows []loadRow) {
	next := map[uint32]*highLoad{}
	step := func(since *time.Time, last *float64, v *float64, t time.Time) {
		switch {
		case v == nil || *v < busyEnd:
			*since = time.Time{}
		case *v >= busyFrom && since.IsZero():
			*since = t
		}
		if v != nil {
			*last = *v
		}
	}
	for _, r := range rows {
		h := m.high[r.id]
		if h == nil {
			h = &highLoad{}
		}
		step(&h.cpuSince, &h.cpu, r.p.CPU, r.p.T)
		step(&h.memSince, &h.mem, r.p.Mem, r.p.T)
		if !h.cpuSince.IsZero() || !h.memSince.IsZero() {
			next[r.id] = h
		}
	}
	m.high = next
}

// issues are server id's hints now.
func (m *loadMeter) issues(id uint32, now time.Time) []ServerIssue {
	h := m.high[id]
	if h == nil {
		return nil
	}
	var out []ServerIssue
	add := func(kind string, since time.Time, pct float64) {
		if !since.IsZero() && now.Sub(since) >= busyAfter {
			out = append(out, ServerIssue{Kind: kind, Level: "warning", Since: &since, Args: map[string]string{"value": strconv.Itoa(int(pct))}})
		}
	}
	add(IssueCPUBusy, h.cpuSince, h.cpu)
	add(IssueMemBusy, h.memSince, h.mem)
	return out
}

// fullestDisk is the used share of the fullest of the disks (-1: none).
func fullestDisk(disks []uplink.HostDisk) float64 {
	pct := -1.0
	for _, d := range disks {
		if d.Total > 0 {
			pct = max(pct, 100*float64(d.Used)/float64(d.Total))
		}
	}
	return pct
}

// add takes one report's load.
func (a *loadAcc) add(h *uplink.HostLoad, viewers int, first bool) {
	a.n++
	a.viewers = max(a.viewers, viewers)
	if !first { // the first report after a start has no CPU figure and no rates yet
		a.cpu += h.CPUPct
		a.cpuSeen++
		a.in += h.NetInBps
		a.out += h.NetOutBps
		a.netSeen++
	}
	if h.MemTotal > 0 {
		a.mem += 100 * float64(h.MemUsed) / float64(h.MemTotal)
		a.memSeen++
	}
	if p := fullestDisk(h.Disks); p >= 0 {
		a.disk += p
		a.disks++
	}
}

func (a *loadAcc) point(t time.Time) LoadPoint {
	p := LoadPoint{T: t, Viewers: a.viewers}
	avg := func(sum float64, n int) *float64 {
		if n == 0 {
			return nil
		}
		v := math.Round(10*sum/float64(n)) / 10
		return &v
	}
	p.CPU, p.Mem, p.Disk = avg(a.cpu, a.cpuSeen), avg(a.mem, a.memSeen), avg(a.disk, a.disks)
	if a.netSeen > 0 {
		in, out := a.in/int64(a.netSeen), a.out/int64(a.netSeen)
		p.NetIn, p.NetOut = &in, &out
	}
	return p
}

type loadRow struct {
	id uint32
	p  LoadPoint
}

// loadSample adds the fresh reports' load to the minute in progress and
// returns the rows of a minute that has ended (e.mu held: the main loop,
// at the statistics' sampling interval).
func (e *Engine) loadSample(now time.Time) []loadRow {
	m := &e.load
	minute := now.Truncate(time.Minute)
	var done []loadRow
	if !m.minute.IsZero() && !minute.Equal(m.minute) {
		for id, a := range m.servers {
			if a.n > 0 {
				done = append(done, loadRow{id, a.point(m.minute)})
			}
		}
		m.note(done)
		m.servers = nil
	}
	m.minute = minute
	if m.servers == nil {
		m.servers = map[uint32]*loadAcc{}
	}
	for id, l := range e.live {
		if !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh || l.rep.Host == nil {
			continue
		}
		a := m.servers[id]
		if a == nil {
			a = &loadAcc{}
			m.servers[id] = a
		}
		a.add(l.rep.Host, l.rep.Viewers, l.rep.Host.CPUPct == 0 && l.rep.Host.NetInBps == 0 && l.rep.Host.NetOutBps == 0)
	}
	return done
}

// saveLoad writes the minutes that ended and, every ten minutes, deletes
// those older than loadKeep (e.mu not held).
func (e *Engine) saveLoad(ctx context.Context, rows []loadRow, now time.Time) {
	for _, r := range rows {
		if err := e.d.saveLoad(ctx, r.id, r.p); err != nil && ctx.Err() == nil {
			e.log.Warn("server load not saved", "lb", r.id, "err", err)
		}
	}
	e.mu.Lock()
	prune := now.Sub(e.load.pruned) >= 10*time.Minute
	if prune {
		e.load.pruned = now
	}
	e.mu.Unlock()
	if prune {
		if err := e.d.pruneLoad(ctx, now.Add(-loadKeep)); err != nil && ctx.Err() == nil {
			e.log.Warn("old server load not deleted", "err", err)
		}
	}
}

// LoadHistory is server id's load since since, a point per minute.
func (e *Engine) LoadHistory(ctx context.Context, id uint32, since time.Time) ([]LoadPoint, error) {
	return e.d.loadHistory(ctx, id, since)
}
