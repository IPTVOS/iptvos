package streamlink

// Every error of a server is visible (#183): the Servers list's attention
// mark, the server page's error list (when it began, the step to take), the
// dashboard's Needs attention, and – through the panel's health watcher
// (admin.HealthIssues, notify.WatchHealth) – an incident with its
// notifications that resolves itself when the error ends. No error is only
// in a log file.
//
// What the panel can see of a server today: its agent away, its update
// (agentupdate.go) needed, refused or failed (also an Update agent over SSH),
// its certificate failed or running out (the play domain's, or the one for
// its address, ipcert.go), a full disk, a busy network card, channels whose
// sources fail there, relays to its parent server that do not connect, and its play port not
// reachable from the panel (checked every two minutes from outside), and its
// clock (clock.go).

import (
	"context"
	"crypto/x509"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Kinds of server issues (ServerIssue.Kind; the panel words each one).
const (
	IssueAway         = "away"
	IssueUpdateNeeded = "update_needed"
	IssueUpdateFailed = "update_failed"
	IssueCertFailed   = "cert_failed"
	IssueCertExpiring = "cert_expiring"
	IssueDiskFull     = "disk_full"
	IssueSourcesDown  = "sources_down"
	IssueRelay        = "relay_unreachable"
	IssuePort         = "port_unreachable"
	IssueAddress      = "address_failed"    // a play address fails its check (#190, addrhealth.go)
	IssueProxyUp      = "proxy_unreachable" // a proxy server does not reach a stream server behind it (#191)
	IssueNICBusy      = "nic_busy"          // its network card is nicFullPct busy: a warning only, viewers are not limited
	IssueCPUBusy      = "cpu_busy"          // its processor is busy for a while (serverload.go): a warning only
	IssueMemBusy      = "mem_busy"          // its memory likewise
)

// Thresholds of the issues.
const (
	diskFullPct     = 95.0             // the crit level of docs/design.md § 5
	relayFailures   = 3                // relay attempts in a row that did not reach the parent
	portFailures    = 2                // play port checks in a row that failed
	portEvery       = 2 * time.Minute  // the play port check
	portTimeout     = 5 * time.Second  // one check
	sshJobIssueKeep = 24 * time.Hour   // a failed update over SSH stays an issue this long (its job is kept as long)
	awayGrace       = 30 * time.Second // a reconnect (an agent's handover) is not an issue
)

// ServerIssue is one error of a server.
type ServerIssue struct {
	Kind   string     `json:"kind"`
	Level  string     `json:"level"` // warning | critical
	Since  *time.Time `json:"since,omitempty"`
	Reason string     `json:"reason,omitempty"` // update_needed, update_failed: why (agentupdate.go's reasons)
	Detail string     `json:"detail,omitempty"` // what the server, the CA or the network said
	// Args are the figures of its text ("value" is the one that changes
	// while the problem lasts: a percentage, days, a count; the health
	// watcher leaves it out of the problem's identity).
	Args map[string]string `json:"args,omitempty"`
	// Alarm: the health watcher raises an incident for it; false when
	// another alarm covers it (the play certificate's, the channels' digest).
	Alarm bool `json:"-"`
}

// CertView is the certificate a server serves on its TLS port (#182).
type CertView struct {
	Kind        string     `json:"kind"`             // play (the play domain's) | ip (one for its address) | none
	Names       []string   `json:"names"`            // what it must name
	Issuer      string     `json:"issuer,omitempty"` // of the stored certificate
	IssuedAt    *time.Time `json:"issued_at,omitempty"`
	NotAfter    *time.Time `json:"not_after,omitempty"`
	State       string     `json:"state,omitempty"` // off | waiting | ok | failed
	LastAttempt *time.Time `json:"last_attempt,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
	// Served is what the agent reports it serves (protocol 20; nil: none
	// or an older agent).
	Served *uplink.CertInfo `json:"served,omitempty"`
}

func (v *CertView) fill(leaf *x509.Certificate) {
	if leaf == nil {
		return
	}
	nb, na := leaf.NotBefore, leaf.NotAfter
	v.IssuedAt, v.NotAfter, v.Issuer = &nb, &na, issuerName(leaf)
}

// issuerName is a certificate issuer's name: its common name, else its
// organization.
func issuerName(leaf *x509.Certificate) string {
	if leaf.Issuer.CommonName != "" {
		return leaf.Issuer.CommonName
	}
	if len(leaf.Issuer.Organization) > 0 {
		return leaf.Issuer.Organization[0]
	}
	return ""
}

// expiring tells whether a certificate is close to its end: less than a
// quarter of its life left (21 days of 90, about 40 hours of 160), at most
// 21 days.
func expiring(nb, na, now time.Time) bool {
	life := na.Sub(nb)
	return na.Sub(now) < min(life/4, alarmAt)
}

// playSnap is the play certificate's state for the views (taken under
// certMu before e.mu: the two are never held together).
type playSnap struct {
	domains []string
	state   string
	lastErr string
	lastAt  time.Time
	leaf    *x509.Certificate
}

func (e *Engine) playSnap() playSnap {
	e.certMu.Lock()
	defer e.certMu.Unlock()
	p := playSnap{domains: append([]string(nil), e.cs.domains...), state: e.cs.state, lastErr: e.cs.lastErr, lastAt: e.cs.lastAt}
	if e.cs.cur != nil {
		p.leaf = e.cs.cur.leaf
	}
	return p
}

// certView is a server's certificate (e.mu held).
func (e *Engine) certView(s Server, l *lbLive, pc playSnap) CertView {
	v, ok := e.ipCertView(s.ID)
	if !ok {
		v = CertView{Kind: "none", Names: []string{}}
		if len(pc.domains) > 0 && takesPart(s) {
			v = CertView{Kind: "play", Names: pc.domains, State: pc.state, LastError: pc.lastErr}
			v.fill(pc.leaf)
			if !pc.lastAt.IsZero() {
				at := pc.lastAt
				v.LastAttempt = &at
			}
		}
	}
	if l != nil && !l.repAt.IsZero() {
		v.Served = l.rep.Cert
	}
	return v
}

// ---- the play port, from outside ---------------------------------------------------

type portState struct {
	fails int
	since time.Time
	addr  string
	err   string
}

// portProbes is the play port check's state (its own lock: taken under
// e.mu, never e.mu under it).
type portProbes struct {
	mu sync.Mutex
	by map[uint32]*portState
}

// playPort is where a server's viewers connect: the host of its play
// address (the address its control stream comes from when that is a name:
// round-robin DNS may name many) and its port.
func playPort(s Server, control string) string {
	u, err := url.Parse(s.PlayURL)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = "443"
		if u.Scheme == "http" {
			port = "80"
		}
	}
	host := u.Hostname()
	if net.ParseIP(host) == nil {
		if control == "" {
			return ""
		}
		host = control
	}
	return net.JoinHostPort(host, port)
}

func (e *Engine) portLoop(ctx context.Context) {
	every := e.o.PortEvery
	if every <= 0 {
		every = portEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		e.portRound(ctx)
	}
}

// portRound checks every connected load balancer's play port.
func (e *Engine) portRound(ctx context.Context) {
	type target struct {
		id   uint32
		addr string
	}
	var todo []target
	e.mu.Lock()
	for id, s := range e.servers {
		l := e.live[id]
		if (s.Role != RoleLB && s.Role != RoleProxy) || s.Status != StatusActive || l == nil || !l.connected {
			continue
		}
		if a := playPort(s, e.hub.Addr(id)); a != "" {
			todo = append(todo, target{id, a})
		}
	}
	e.mu.Unlock()
	seen := map[uint32]bool{}
	var wg sync.WaitGroup
	results := make([]error, len(todo))
	for i, t := range todo {
		seen[t.id] = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := net.Dialer{Timeout: portTimeout}
			c, err := d.DialContext(ctx, "tcp", t.addr)
			if err == nil {
				c.Close()
			}
			results[i] = err
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	p := &e.ports
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.by == nil {
		p.by = map[uint32]*portState{}
	}
	for i, t := range todo {
		st := p.by[t.id]
		if results[i] == nil {
			delete(p.by, t.id)
			continue
		}
		if st == nil {
			st = &portState{since: time.Now()}
			p.by[t.id] = st
		}
		st.fails++
		st.addr, st.err = t.addr, plainNetErr(results[i])
	}
	for id := range p.by {
		if !seen[id] { // away (its own issue) or gone
			delete(p.by, id)
		}
	}
}

// ---- the issues ---------------------------------------------------------------------

// issuesOf lists a server's issues now (e.mu held).
func (e *Engine) issuesOf(s Server, l *lbLive, pc playSnap, now time.Time) []ServerIssue {
	out := []ServerIssue{}
	if s.Status != StatusActive || s.CertFP == "" { // waiting for its enrollment, or cancelled
		return out
	}
	at := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	connected := l != nil && l.connected
	fresh := connected && !l.repAt.IsZero() && now.Sub(l.repAt) <= reportFresh
	if !connected {
		since := time.Time{}
		if l != nil {
			since = l.lostAt
		}
		if since.IsZero() && s.LastReportAt != nil {
			since = *s.LastReportAt
		}
		if since.IsZero() || now.Sub(since) >= awayGrace {
			out = append(out, ServerIssue{Kind: IssueAway, Level: "critical", Since: at(since), Alarm: true})
		}
	}

	// the version and its update
	version := s.AgentVersion
	if l != nil && !l.repAt.IsZero() && l.rep.AgentVersion != "" {
		version = l.rep.AgentVersion
	}
	target := e.releaseTarget()
	behind := target != "" && version != "" && versionLess(version, target)
	is := e.updateIssue(s, l, version, target, behind)
	// an agent before K-251's protocol gets no channels and no viewers
	// (ViewerProtocol): its update is critical, whatever the rollout says
	if l != nil && !l.repAt.IsZero() && l.rep.Protocol < ViewerProtocol {
		if is == nil || is.Kind != IssueUpdateFailed {
			is = &ServerIssue{Kind: IssueUpdateNeeded, Args: map[string]string{"version": version, "panel": target}}
		}
		is.Level, is.Reason, is.Alarm = "critical", ReasonTooOld, true
	} else if l != nil && !l.repAt.IsZero() && l.rep.Protocol < ProxyProtocol && (s.Role == RoleProxy || len(e.proxies[s.ID]) > 0) {
		// a proxy server, or a stream server with proxies, before the
		// proxies' protocol: it takes no proxied viewers, and viewers a
		// proxy is meant for do not come directly unless the operator
		// allows it (K-252)
		if is == nil || is.Kind != IssueUpdateFailed {
			is = &ServerIssue{Kind: IssueUpdateNeeded, Args: map[string]string{"version": version, "panel": target}}
		}
		is.Level, is.Reason, is.Alarm = "critical", ReasonProxyTooOld, true
		if s.Role != RoleProxy && s.ProxyDirect {
			is.Level = "warning" // its viewers come directly meanwhile
		}
	}
	if is != nil {
		out = append(out, *is)
	}

	// the certificate
	cv := e.certView(s, l, pc)
	switch {
	case cv.Kind == "none":
	case cv.State == "failed" && (cv.NotAfter == nil || cv.NotAfter.Before(now.Add(alarmAt))):
		// a failed renewal with time left is not an error yet: the next check tries again
		out = append(out, ServerIssue{Kind: IssueCertFailed, Level: "critical", Since: cv.LastAttempt, Detail: cv.LastError,
			Args: map[string]string{"names": strings.Join(cv.Names, ", ")}, Alarm: cv.Kind == "ip"})
	case cv.NotAfter != nil && cv.IssuedAt != nil && expiring(*cv.IssuedAt, *cv.NotAfter, now):
		days := max(int(cv.NotAfter.Sub(now).Hours()/24), 0)
		lvl := "warning"
		if cv.NotAfter.Sub(now) < 3*24*time.Hour && cv.Kind == "play" || cv.NotAfter.Sub(now) < 24*time.Hour {
			lvl = "critical"
		}
		out = append(out, ServerIssue{Kind: IssueCertExpiring, Level: lvl, Detail: cv.LastError,
			Args: map[string]string{"value": strconv.Itoa(days), "names": strings.Join(cv.Names, ", ")}, Alarm: cv.Kind == "ip"})
	}

	if fresh {
		out = append(out, reportIssues(s, e.withoutChecks(l.rep, now), e.serverNames())...)
		if s.Role != RoleMain { // the panel rates its own machine (admin/health.go)
			out = append(out, e.load.issues(s.ID, now)...)
		}
		if is := l.clock.issue(); is != nil {
			out = append(out, *is)
		}
	}

	// a link that keeps dropping (#188)
	if is := flapIssueOf(l, now); is != nil {
		out = append(out, *is)
	}

	// its play addresses (#190): each one that fails its check
	for _, a := range e.addrs[s.ID] {
		if a.Enabled && a.State == AddrFailed {
			out = append(out, ServerIssue{Kind: IssueAddress, Level: "warning", Since: a.FailingSince, Detail: a.LastError,
				Args: map[string]string{"addr": a.URL, "step": a.FailedStep}, Alarm: true})
		}
	}
	// Main's certificates from Caddy (its names', the IP-only panel's, #198)
	if s.Role == RoleMain {
		out = append(out, e.mainCertIssues(now)...)
	}
	// a proxy server that does not reach a stream server behind it (#191)
	if fresh && l.rep.Proxy != nil {
		for _, u := range l.rep.Proxy.Upstreams {
			if u.Failures >= proxyUpFailures {
				name := e.servers[u.LB].Name
				if name == "" {
					name = "#" + strconv.FormatUint(uint64(u.LB), 10)
				}
				out = append(out, ServerIssue{Kind: IssueProxyUp, Level: "warning", Detail: u.LastError,
					Args: map[string]string{"upstream": name, "value": strconv.Itoa(u.Failures)}, Alarm: true})
			}
		}
	}

	// the play port from outside
	e.ports.mu.Lock()
	if st := e.ports.by[s.ID]; st != nil && st.fails >= portFailures && connected {
		out = append(out, ServerIssue{Kind: IssuePort, Level: "critical", Since: at(st.since), Detail: st.err,
			Args: map[string]string{"addr": st.addr}, Alarm: true})
	}
	e.ports.mu.Unlock()
	return out
}

// serverNames maps the servers' ids to their names (e.mu held).
func (e *Engine) serverNames() map[uint32]string {
	m := make(map[uint32]string, len(e.servers))
	for id, s := range e.servers {
		m[id] = s.Name
	}
	return m
}

// reportIssues are the issues a server's own report shows.
func reportIssues(s Server, rep uplink.Report, names map[uint32]string) []ServerIssue {
	var out []ServerIssue
	// a full disk: its fullest disk, the recording disk stopped, the VOD disk
	full, mount := -1.0, ""
	if h := rep.Host; h != nil {
		for _, d := range h.Disks {
			if d.Total > 0 {
				if p := 100 * float64(d.Used) / float64(d.Total); p > full {
					full, mount = p, d.Mount
				}
			}
		}
	}
	if r := rep.Record; r != nil && r.Disk == "stop" && r.UsedPct > full {
		full, mount = max(r.UsedPct, diskFullPct), "recordings"
	}
	if v := rep.VOD; v != nil && v.Capacity > 0 {
		if p := 100 * float64(v.Capacity-v.Free) / float64(v.Capacity); p >= 97 && p > full {
			full, mount = p, "VOD"
		}
	}
	if full >= diskFullPct {
		out = append(out, ServerIssue{Kind: IssueDiskFull, Level: "critical",
			Args: map[string]string{"value": strconv.Itoa(int(full)), "mount": mount}, Alarm: s.Role != RoleMain}) // Main's own health check has its disk
	}
	// a busy network card: a warning for the admins on its page and the
	// dashboard, no incident; it takes viewers all the same (owner, 20 Dec 2026)
	if pct, ok := nicBusyPct(s, rep); ok && pct >= nicFullPct {
		nic, _ := nicSpeed(s, rep)
		out = append(out, ServerIssue{Kind: IssueNICBusy, Level: "warning",
			Args: map[string]string{"value": strconv.Itoa(int(pct)), "speed": strconv.Itoa(nic)}})
	}
	// channels whose sources fail here (the channels' digest alarms them)
	down := 0
	for _, c := range rep.ChannelStates {
		if c.State == uplink.ChannelDown {
			down++
		}
	}
	if down > 0 {
		out = append(out, ServerIssue{Kind: IssueSourcesDown, Level: "warning", Args: map[string]string{"n": strconv.Itoa(down)}})
	}
	// relays to a parent server that do not connect
	type relay struct {
		n    int
		last string
	}
	parents := map[uint32]*relay{}
	for _, h := range rep.Relays {
		if h.Unreachable >= relayFailures {
			r := parents[h.ParentLB]
			if r == nil {
				r = &relay{}
				parents[h.ParentLB] = r
			}
			r.n++
			if h.LastError != "" {
				r.last = h.LastError
			}
		}
	}
	ids := make([]uint32, 0, len(parents))
	for id := range parents {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		name := names[id]
		if name == "" {
			name = "#" + strconv.FormatUint(uint64(id), 10)
		}
		out = append(out, ServerIssue{Kind: IssueRelay, Level: "warning", Detail: parents[id].last,
			Args: map[string]string{"parent": name, "value": strconv.Itoa(parents[id].n)}, Alarm: true})
	}
	return out
}

// updateIssue is a server's update issue (nil: none; e.mu held).
func (e *Engine) updateIssue(s Server, l *lbLive, version, target string, behind bool) *ServerIssue {
	// an update over SSH that failed (newer than the rollout's outcome)
	job, jobOK := e.lastJob(s.ID)
	rec, recOK := e.updateRecord(s.ID)
	if jobOK && job.Status == JobFailed && job.Finished != nil && time.Since(*job.Finished) < sshJobIssueKeep &&
		(!recOK || rec.At.Before(*job.Finished)) && (behind || target == "") {
		f := *job.Finished
		d := job.Error
		if job.Detail != "" {
			d += ": " + lastLines(job.Detail, 1)
		}
		return &ServerIssue{Kind: IssueUpdateFailed, Level: "warning", Since: &f, Reason: ReasonUpdateFailed, Detail: d, Alarm: true}
	}
	if !behind {
		return nil
	}
	args := map[string]string{"version": version, "panel": target}
	if s.Role == RoleMain { // the host command updates it (iptvos agent-sync)
		return &ServerIssue{Kind: IssueUpdateNeeded, Level: "warning", Reason: "main", Args: args, Alarm: true}
	}
	if recOK {
		at := rec.At
		switch rec.State {
		case UpdFailed:
			return &ServerIssue{Kind: IssueUpdateFailed, Level: "warning", Since: &at, Reason: rec.Reason, Detail: rec.Detail, Args: args, Alarm: true}
		case UpdSkipped:
			if rec.Reason == ReasonAway || rec.Reason == ReasonBusy {
				return nil // its own issue (away), or an update runs
			}
			return &ServerIssue{Kind: IssueUpdateNeeded, Level: "warning", Since: &at, Reason: rec.Reason, Args: args, Alarm: true}
		default: // waiting, updating: the rollout does it
			return nil
		}
	}
	// the rollout has not looked at it yet (the panel just started)
	switch {
	case !e.autoUpdate():
		return &ServerIssue{Kind: IssueUpdateNeeded, Level: "warning", Reason: ReasonAutoOff, Args: args, Alarm: true}
	case l != nil && !l.repAt.IsZero() && (l.rep.Protocol < updateProtocol || l.rep.Update == nil):
		return &ServerIssue{Kind: IssueUpdateNeeded, Level: "warning", Reason: ReasonNoUpdater, Args: args, Alarm: true}
	}
	return nil
}

// lastJob is a server's newest install or update job over SSH.
func (e *Engine) lastJob(id uint32) (InstallJob, bool) {
	in := e.inst()
	in.mu.Lock()
	defer in.mu.Unlock()
	var best *InstallJob
	for _, j := range in.jobs {
		if j.ServerID == id && (best == nil || j.Started.After(best.Started)) {
			best = j
		}
	}
	if best == nil {
		return InstallJob{}, false
	}
	return *best, true
}

// ServerIssueOf is a server's issue with the server's name (the health
// watcher's input).
type ServerIssueOf struct {
	ServerID uint32
	Server   string
	Role     string
	ServerIssue
}

// ServerIssues lists every server's issues that raise an incident.
func (e *Engine) ServerIssues(ctx context.Context) ([]ServerIssueOf, error) {
	return e.serverIssues(ctx, true)
}

// serverIssues lists the servers' issues (alarms: only those that raise an
// incident).
func (e *Engine) serverIssues(ctx context.Context, alarms bool) ([]ServerIssueOf, error) {
	list, err := e.d.servers(ctx)
	if err != nil {
		return nil, err
	}
	pc := e.playSnap()
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []ServerIssueOf
	for _, s := range list {
		for _, is := range e.issuesOf(s, e.live[s.ID], pc, now) {
			if is.Alarm || !alarms {
				out = append(out, ServerIssueOf{ServerID: s.ID, Server: s.Name, Role: s.Role, ServerIssue: is})
			}
		}
	}
	return out, nil
}

// IssueKey is the panel's text of a server issue with the server's name
// (the dashboard, the health page and its notifications: notify.health_…).
func IssueKey(kind string) string { return "admin.issue_srv_" + kind }

// IssueArgs are the text's arguments: the server's name, the issue's
// figures, the reason, and the detail as "error" (a changing detail is the
// same problem to the health watcher).
func IssueArgs(i ServerIssueOf) map[string]string {
	args := map[string]string{"server": i.Server}
	for k, v := range i.Args {
		args[k] = v
	}
	if i.Reason != "" {
		args["reason"] = i.Reason
	}
	if i.Detail != "" {
		args["error"] = i.Detail
	}
	return args
}

// withIssues adds the servers' issues to the dashboard's problems: those it
// does not show yet (a server away, channels down, a disk the recording or
// VOD check already named and the play certificate are there), and each
// server's update instead of the count of agents behind.
func withIssues(problems []Problem, issues []ServerIssueOf) []Problem {
	diskShown := map[string]bool{}
	for _, p := range problems {
		if p.Key == "admin.dash_p_disk_warn" || p.Key == "admin.dash_p_disk_full" {
			diskShown[p.Args["server"]] = true
		}
	}
	var add []Problem
	updates := false
	for _, i := range issues {
		switch {
		case i.Kind == IssueAway, i.Kind == IssueSourcesDown:
			continue
		case (i.Kind == IssueCertFailed || i.Kind == IssueCertExpiring) && !i.Alarm: // the play certificate's own line
			continue
		case i.Kind == IssueDiskFull && diskShown[i.Server]:
			continue
		case i.Kind == IssueUpdateNeeded || i.Kind == IssueUpdateFailed:
			updates = true
		}
		add = append(add, Problem{Level: i.Level, Key: IssueKey(i.Kind), Args: IssueArgs(i), Link: "/servers/" + strconv.FormatUint(uint64(i.ServerID), 10)})
	}
	out := make([]Problem, 0, len(problems)+len(add))
	for _, p := range problems {
		if updates && p.Key == "admin.dash_p_agents_behind" {
			continue
		}
		out = append(out, p)
	}
	// critical first, then in the servers' order
	sort.SliceStable(add, func(a, b int) bool { return add[a].Level == "critical" && add[b].Level != "critical" })
	return append(out, add...)
}
