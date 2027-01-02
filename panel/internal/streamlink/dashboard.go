package streamlink

import (
	"context"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/updates"
)

// The 2.0 dashboard, the channel states and the process view (#73, plan 21
// §9): a few numbers from the servers' reports, the problems with a link to
// the page that fixes them, and per server what runs there.
//
//	GET /api/admin/engine/dashboard            Dashboard
//	GET /api/admin/engine/states               the channels that are not idle, by stream id ("unknown": nobody could tell yet)
//	GET /api/admin/engine/servers/{id}/processes ProcessView

// detailProtocol is the first protocol whose reports carry the channel
// states, processes and rates.
const detailProtocol = 6

// Server states on the dashboard.
const (
	dashUp        = "up"
	dashAway      = "away"
	dashDraining  = "draining"
	dashPending   = "pending"
	dashCancelled = "cancelled"
)

// Channel states and reasons beyond the agents' (uplink.Channel*, Reason*).
const (
	ChannelIdle                = "idle"                  // no server runs it: it starts when a viewer opens it
	ChannelUnknown             = "unknown"               // no server that carries it could tell: the panel just started, or only old agents
	ReasonNoServer             = "no_server"             // no server can take its viewers (away, draining, an old agent)
	ReasonUpdateAgent          = "update_agent"          // the same, and a server of its own is there whose agent is too old to read its source
	ReasonProviderDisabled     = "provider_disabled"     // every source is a disabled provider's
	ReasonServerFull           = uplink.ReasonServerFull // Live, and its server has no room for it
	ReasonNotRunning           = "not_running"           // it has catch-up, so it runs all the time, and does not
	diskOK, diskWarn, diskFull = "ok", "warn", "full"
)

// DashServer is a server on the dashboard and atop its process view.
type DashServer struct {
	ID              uint32     `json:"id"`
	Name            string     `json:"name"`
	Role            string     `json:"role"`
	State           string     `json:"state"` // up | away | draining | pending | cancelled
	Viewers         int        `json:"viewers"`
	ChannelsRunning int        `json:"channels_running"`
	InBps           *int64     `json:"in_bps"`   // nil: an agent before protocol 6
	OutBps          *int64     `json:"out_bps"`  // nil: as InBps
	Disk            string     `json:"disk"`     // "" (not measured), ok, warn, full
	DiskPct         *float64   `json:"disk_pct"` // the fullest of its disks
	AgentVersion    string     `json:"agent_version"`
	Protocol        int        `json:"protocol"`
	Behind          bool       `json:"behind"` // its agent is older than the panel's
	LastReportAt    *time.Time `json:"last_report_at"`
}

// ChannelCounts are the channels by state.
type ChannelCounts struct {
	Running  int `json:"running"`
	Starting int `json:"starting"`
	Down     int `json:"down"`
	Idle     int `json:"idle"`
	Unknown  int `json:"unknown"` // only old agents could tell
}

// Problem is a line of the dashboard's problem list: an i18n key with its
// arguments and the page that fixes it.
type Problem struct {
	Level string            `json:"level"` // critical | warning
	Key   string            `json:"key"`
	Args  map[string]string `json:"args,omitempty"`
	Link  string            `json:"link"`
}

// Dashboard is the 2.0 dashboard.
type Dashboard struct {
	ServersUp      int           `json:"servers_up"`
	ServersTotal   int           `json:"servers_total"`   // enrolled, not cancelled
	ServersWaiting int           `json:"servers_waiting"` // added, waiting for their enrollment (Main included)
	Servers        []DashServer  `json:"servers"`
	Channels       ChannelCounts `json:"channels"`
	Viewers        int           `json:"viewers"`
	InBps          int64         `json:"in_bps"`
	OutBps         int64         `json:"out_bps"`
	RatesKnown     bool          `json:"rates_known"`    // a server up reports its rates
	CertDaysLeft   *int          `json:"cert_days_left"` // nil: no play certificate set up
	AgentsBehind   int           `json:"agents_behind"`
	Problems       []Problem     `json:"problems"`
}

// ChannelView is a channel's state over its servers.
type ChannelView struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	State   string `json:"state"` // running | starting | down | idle | unknown
	Reason  string `json:"reason,omitempty"`
	Viewers int    `json:"viewers"`
}

// ProcChannel is a channel in the process view.
type ProcChannel struct {
	uplink.ChannelState
	StreamID int64  `json:"stream_id"`
	Name     string `json:"name"`
}

// ProcessView is what runs on one server.
type ProcessView struct {
	Server    DashServer            `json:"server"`
	Detail    bool                  `json:"detail"` // its report has the channel states (protocol 6)
	Channels  []ProcChannel         `json:"channels"`
	Processes []uplink.ProcessState `json:"processes"`
	Jobs      []uplink.VODJob       `json:"jobs"` // the VOD import queue (FFmpeg)
}

// dashLive is a server with its link state (a copy taken under e.mu).
type dashLive struct {
	s         Server
	connected bool
	rep       uplink.Report
	repAt     time.Time
}

// dashChannel is a channel of the panel with whether a server can take its
// viewers now.
type dashChannel struct {
	key      string // the agents' id, "c<id>"
	id       int64
	name     string
	servable bool
	update   bool // not servable, and a connected server of its own has an agent too old for its sources
	off      bool // its sources are all of disabled providers: it does not run
	always   bool // it has catch-up or is kept running: it runs without a viewer too
	old      bool // a server with an agent before protocol 6 carries it: its state is unknown when no other reports it
}

type dashInput struct {
	now          time.Time
	servers      []dashLive
	channels     []dashChannel
	cert         CertStatus
	panelVersion string
	starting     bool // the panel just started: the servers' reports are on their way
}

// fresh tells whether the server's report counts now.
func (l dashLive) fresh(now time.Time) bool {
	return l.connected && !l.repAt.IsZero() && now.Sub(l.repAt) <= reportFresh
}

func (l dashLive) detail(now time.Time) bool { return l.fresh(now) && l.rep.Protocol >= detailProtocol }

// dashServer sums up one server.
func dashServer(l dashLive, now time.Time, panelVersion string) DashServer {
	d := DashServer{ID: l.s.ID, Name: l.s.Name, Role: l.s.Role, AgentVersion: l.s.AgentVersion, Protocol: l.s.Protocol, LastReportAt: l.s.LastReportAt}
	if !l.repAt.IsZero() {
		at := l.repAt
		d.AgentVersion, d.Protocol, d.LastReportAt = l.rep.AgentVersion, max(l.rep.Protocol, 1), &at
	}
	switch {
	case l.s.Status == StatusCancelled:
		d.State = dashCancelled
	case l.s.Status != StatusActive || l.s.CertFP == "":
		d.State = dashPending
	case !l.fresh(now):
		d.State = dashAway
	case l.rep.Draining || l.s.Drain: // the agent's own drain (a restart) or the operator's (#145)
		d.State = dashDraining
	default:
		d.State = dashUp
	}
	if d.State != dashUp && d.State != dashDraining {
		return d
	}
	d.Viewers, d.ChannelsRunning = l.rep.Viewers, l.rep.ChannelsRunning
	d.Behind = d.Protocol < uplink.ProtocolVersion || versionLess(d.AgentVersion, panelVersion)
	if l.detail(now) {
		in, out := l.rep.InBps, l.rep.OutBps
		d.InBps, d.OutBps = &in, &out
	}
	pct, level := -1.0, ""
	if r := l.rep.Record; r != nil && r.Disk != "" {
		pct = r.UsedPct
		switch r.Disk {
		case "ok":
			level = diskOK
		case "stop":
			level = diskFull
		default: // warn, prune
			level = diskWarn
		}
	}
	if v := l.rep.VOD; v != nil && v.Capacity > 0 {
		p := 100 * float64(v.Capacity-v.Free) / float64(v.Capacity)
		pct = max(pct, p)
		lv := diskOK
		if p >= 97 {
			lv = diskFull
		} else if p >= 85 {
			lv = diskWarn
		}
		level = worseDisk(level, lv)
	}
	if level != "" {
		d.Disk, d.DiskPct = level, &pct
	}
	return d
}

func worseDisk(a, b string) string {
	rank := map[string]int{"": 0, diskOK: 1, diskWarn: 2, diskFull: 3}
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// versionLess: a is an older release than b (semver, a leading "v"
// ignored). Pre-releases count: 2.0.0-beta.1 < 2.0.0-beta.2 < 2.0.0-dev.1 <
// 2.0.0, so a load balancer on 2.0.0-beta.1 is behind a panel on
// 2.0.0-beta.2 (#195). False when either is not a version, or is a
// development build (updates.IsDev: "dev", "2.0.1-dev"): a panel built
// from a working tree never marks its load balancers as behind, and an
// agent built so is never behind either. Releases of the dev channel
// (2.0.1-dev.3) are versions like any other.
func versionLess(a, b string) bool {
	a, b = strings.TrimPrefix(strings.TrimSpace(a), "v"), strings.TrimPrefix(strings.TrimSpace(b), "v")
	if updates.IsDev(a) || updates.IsDev(b) {
		return false
	}
	return updates.Newer(b, a)
}

// channelStates puts each channel's state together from the servers that
// report it: running on any server wins, then starting, then down; a
// channel no server reports is idle, or down when it has catch-up (it runs all
// the time) or no server can take its viewers. Unknown while only old agents
// could tell, and just after the panel's start.
func channelStates(in dashInput) []ChannelView {
	type agg struct {
		running, starting, down, breaker, full bool
		viewers                                int
	}
	byID := map[string]*agg{}
	detail := false
	for _, l := range in.servers {
		if !l.detail(in.now) {
			continue
		}
		detail = true
		for _, cs := range l.rep.ChannelStates {
			a := byID[cs.ID]
			if a == nil {
				a = &agg{breaker: true}
				byID[cs.ID] = a
			}
			if l.rep.Protocol < idleProtocol {
				a.viewers += cs.Viewers
			}
			switch cs.State {
			case uplink.ChannelRunning:
				a.running = true
			case uplink.ChannelStarting:
				a.starting = true
			case uplink.ChannelDown:
				a.down = true
				a.breaker = a.breaker && cs.Reason == uplink.ReasonBreakerOpen
				a.full = a.full || cs.Reason == ReasonServerFull
			}
		}
	}
	// the viewers are the sessions that are read: a channel's own count also
	// holds the relays that pull it from there
	for _, l := range in.servers {
		if !l.detail(in.now) || l.rep.Protocol < idleProtocol {
			continue
		}
		for _, s := range l.rep.Sessions {
			if a := byID[chanID(int64(s.Channel))]; a != nil && !isTitle(s.Channel) && s.Line != PreviewLine && !s.Idle {
				a.viewers++
			}
		}
	}
	out := make([]ChannelView, 0, len(in.channels))
	for _, c := range in.channels {
		v := ChannelView{ID: c.id, Name: c.name}
		a := byID[c.key]
		switch {
		case a != nil && a.running:
			v.State = uplink.ChannelRunning
		case c.off:
			v.State, v.Reason = uplink.ChannelDown, ReasonProviderDisabled
		case a != nil && a.starting:
			v.State = uplink.ChannelStarting
		case a != nil && a.down:
			v.State, v.Reason = uplink.ChannelDown, uplink.ReasonSourceFailed
			if a.breaker {
				v.Reason = uplink.ReasonBreakerOpen
			}
			if a.full {
				v.Reason = ReasonServerFull
			}
		case c.old, in.starting && !c.servable:
			v.State = ChannelUnknown // an old agent may run it, or its servers have not reported yet
		case !c.servable:
			v.State, v.Reason = uplink.ChannelDown, ReasonNoServer
			if c.update {
				v.Reason = ReasonUpdateAgent
			}
		case !detail:
			v.State = ChannelUnknown
		case c.always:
			v.State, v.Reason = uplink.ChannelDown, ReasonNotRunning
		default:
			v.State = ChannelIdle
		}
		if a != nil {
			v.Viewers = a.viewers
		}
		out = append(out, v)
	}
	return out
}

// buildDashboard makes the dashboard from a snapshot.
func buildDashboard(in dashInput) Dashboard {
	d := Dashboard{Servers: []DashServer{}, Problems: []Problem{}}
	var away, mainWaiting, disk []Problem
	for _, l := range in.servers {
		s := dashServer(l, in.now, in.panelVersion)
		d.Servers = append(d.Servers, s)
		link := "/servers/" + strconv.FormatUint(uint64(s.ID), 10)
		if s.State == dashPending {
			d.ServersWaiting++
			if s.Role == RoleMain { // the host command enrolls it, not a code from the Servers page
				mainWaiting = append(mainWaiting, Problem{Level: "warning", Key: "admin.dash_p_main_waiting", Args: map[string]string{"server": s.Name}, Link: link})
			}
			continue
		}
		if s.State == dashCancelled {
			continue
		}
		d.ServersTotal++
		if s.State == dashAway {
			away = append(away, Problem{Level: "critical", Key: "admin.dash_p_server_away", Args: map[string]string{"server": s.Name}, Link: link})
			continue
		}
		d.ServersUp++
		d.Viewers += s.Viewers
		if s.InBps != nil {
			d.InBps += *s.InBps
			d.OutBps += *s.OutBps
			d.RatesKnown = true
		}
		if s.Behind {
			d.AgentsBehind++
		}
		if s.Disk == diskWarn || s.Disk == diskFull {
			p := Problem{Level: "warning", Key: "admin.dash_p_disk_warn", Link: link,
				Args: map[string]string{"server": s.Name, "pct": strconv.Itoa(int(*s.DiskPct))}}
			if s.Disk == diskFull {
				p.Level, p.Key = "critical", "admin.dash_p_disk_full"
			}
			disk = append(disk, p)
		}
	}
	d.Problems = append(d.Problems, away...)
	d.Problems = append(d.Problems, mainWaiting...)

	down := map[string][]string{}
	for _, c := range channelStates(in) {
		switch c.State {
		case uplink.ChannelRunning:
			d.Channels.Running++
		case uplink.ChannelStarting:
			d.Channels.Starting++
		case uplink.ChannelDown:
			d.Channels.Down++
			down[c.Reason] = append(down[c.Reason], c.Name)
		case ChannelIdle:
			d.Channels.Idle++
		default:
			d.Channels.Unknown++
		}
	}
	for _, r := range []string{uplink.ReasonSourceFailed, uplink.ReasonBreakerOpen, ReasonServerFull, ReasonNotRunning, ReasonNoServer, ReasonUpdateAgent, ReasonProviderDisabled} {
		names := down[r]
		if len(names) == 0 {
			continue
		}
		sort.Strings(names)
		shown := strings.Join(names[:min(3, len(names))], ", ")
		if len(names) > 3 {
			shown += ", …"
		}
		level := "critical"
		if r == ReasonProviderDisabled { // the operator's own choice
			level = "warning"
		}
		d.Problems = append(d.Problems, Problem{Level: level, Key: "admin.dash_p_down_" + r, Link: "/channels?state=down",
			Args: map[string]string{"n": strconv.Itoa(len(names)), "names": shown}})
	}
	d.Problems = append(d.Problems, disk...)

	if len(in.cert.Domains) > 0 {
		switch {
		case in.cert.NotAfter != nil:
			days := int(in.cert.NotAfter.Sub(in.now).Hours() / 24)
			d.CertDaysLeft = &days
			if days < 30 {
				p := Problem{Level: "warning", Key: "admin.dash_p_cert_days", Link: "/settings#streaming", Args: map[string]string{"n": strconv.Itoa(days)}}
				if days < 21 {
					p.Level = "critical"
				}
				d.Problems = append(d.Problems, p)
			}
		case in.cert.State == "failed":
			d.Problems = append(d.Problems, Problem{Level: "critical", Key: "admin.dash_p_cert_none", Link: "/settings#streaming"})
		}
	}
	if d.AgentsBehind > 0 {
		d.Problems = append(d.Problems, Problem{Level: "warning", Key: "admin.dash_p_agents_behind", Link: "/servers",
			Args: map[string]string{"n": strconv.Itoa(d.AgentsBehind)}})
	}
	return d
}

// processView is one server's view from a snapshot.
func processView(l dashLive, names map[string]dashChannel, now time.Time, panelVersion string) ProcessView {
	v := ProcessView{Server: dashServer(l, now, panelVersion), Channels: []ProcChannel{}, Processes: []uplink.ProcessState{}, Jobs: []uplink.VODJob{}}
	if !l.fresh(now) {
		return v
	}
	v.Detail = l.rep.Protocol >= detailProtocol
	for _, cs := range l.rep.ChannelStates {
		pc := ProcChannel{ChannelState: cs, Name: cs.ID}
		if c, ok := names[cs.ID]; ok {
			pc.StreamID, pc.Name = c.id, c.name
		}
		v.Channels = append(v.Channels, pc)
	}
	sort.Slice(v.Channels, func(i, j int) bool { return v.Channels[i].Name < v.Channels[j].Name })
	v.Processes = append(v.Processes, l.rep.Processes...)
	if l.rep.VOD != nil {
		v.Jobs = append(v.Jobs, l.rep.VOD.Queue...)
	}
	return v
}

// dashSnapshot copies what the views need.
func (e *Engine) dashSnapshot(ctx context.Context) (dashInput, error) {
	list, err := e.d.servers(ctx)
	if err != nil {
		return dashInput{}, err
	}
	cert, err := e.CertStatus(ctx)
	if err != nil {
		return dashInput{}, err
	}
	in := dashInput{now: time.Now(), cert: cert, panelVersion: e.o.Version}
	e.mu.Lock()
	defer e.mu.Unlock()
	in.starting = in.now.Sub(e.poolSince) < reportFresh
	for _, s := range list {
		l := dashLive{s: s}
		if lv := e.live[s.ID]; lv != nil {
			l.connected, l.rep, l.repAt = lv.connected, lv.rep, lv.repAt
		}
		in.servers = append(in.servers, l)
	}
	for key, c := range e.chanInfo {
		if len(e.chanSrc[key]) == 0 { // in provOff below
			continue
		}
		dc := dashChannel{key: key, id: c.ID, name: c.Name, always: c.Rec.Days > 0 || e.kept[key]}
		for _, id := range e.orders[key] {
			if e.servable(id, key, in.now) {
				dc.servable = true
				dc.old = dc.old || e.live[id].rep.Protocol < detailProtocol
			}
		}
		dc.update = !dc.servable && e.agentTooOld(key)
		in.channels = append(in.channels, dc)
	}
	for _, c := range e.provOff {
		in.channels = append(in.channels, dashChannel{key: chanID(c.ID), id: c.ID, name: c.Name, off: true})
	}
	sort.Slice(in.channels, func(i, j int) bool { return in.channels[i].id < in.channels[j].id })
	return in, nil
}

// agentTooOld: a connected server of channel key's own has an agent that
// reads none of its sources (sources.go; e.mu held).
func (e *Engine) agentTooOld(key string) bool {
	need := needProtocol(uplink.Channel{Sources: e.chanSrc[key]})
	return slices.ContainsFunc(e.orders[key], func(id uint32) bool {
		l := e.live[id]
		return l != nil && l.connected && l.rep.Protocol >= ViewerProtocol && l.rep.Protocol < need
	})
}

// Dashboard is the 2.0 dashboard now.
func (e *Engine) Dashboard(ctx context.Context) (Dashboard, error) {
	in, err := e.dashSnapshot(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	d := buildDashboard(in)
	d.Problems = append(noServerProblem(e.NoServerChannels()), d.Problems...)
	// every error of a server (#183): what the problems above do not show yet
	if iss, err := e.serverIssues(ctx, false); err == nil {
		d.Problems = withIssues(d.Problems, iss)
	}
	return d, nil
}

func (a api) registerDashboard(mux *http.ServeMux, protect func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/admin/engine/dashboard", protect(a.dashboard))
	mux.HandleFunc("GET /api/admin/engine/states", protect(a.states))
	mux.HandleFunc("GET /api/admin/engine/servers/{id}/processes", protect(a.processes))
}

func (a api) dashboard(w http.ResponseWriter, r *http.Request) {
	d, err := a.e.Dashboard(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, d)
}

func (a api) states(w http.ResponseWriter, r *http.Request) {
	in, err := a.e.dashSnapshot(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out := map[string]ChannelView{}
	for _, c := range channelStates(in) {
		if c.State != ChannelIdle {
			out[strconv.FormatInt(c.ID, 10)] = c
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"channels": out})
}

func (a api) processes(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	in, err := a.e.dashSnapshot(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	names := make(map[string]dashChannel, len(in.channels))
	for _, c := range in.channels {
		names[c.key] = c
	}
	for _, l := range in.servers {
		if l.s.ID == id {
			httpx.JSON(w, http.StatusOK, processView(l, names, in.now, in.panelVersion))
			return
		}
	}
	a.fail(w, r, errNotFound)
}
