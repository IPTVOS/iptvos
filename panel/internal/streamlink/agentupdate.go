package streamlink

// Load balancers follow the panel's version (#181). After the panel was
// updated (its host command updated Main's agent, `iptvos agent-sync`) the
// panel asks every load balancer's agent, one after the other, to update
// itself to the panel's version (uplink.MsgAgentUpdate, protocol 20). The
// agent only writes the version for the updater the installer set up on its
// server (lbinstall.sh auto-update, a root service), which installs that
// signed release by handover – viewers stay connected – and refuses an
// update that would make them reconnect.
//
// Nothing is forced: a load balancer that is away, whose agent cannot
// update itself yet (before protocol 20, or installed before the updater
// existed), whose update would interrupt playback, or whose update failed
// keeps its version and shows "Update needed" with the reason; Servers ›
// Update agent (over SSH, install.go) stays the manual way. A failed load
// balancer never touches Main, and it stops the rollout while more servers
// failed than run the version (held): a release that does not work on the
// first server does not reach the next one. Away servers are updated when they are back;
// a failed one is not tried again for the same version.
//
// The state is in memory: after a restart of the panel the rollout starts
// over (servers already on the version are left alone).

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/updates"
)

// updateProtocol is the first protocol whose agents update themselves.
const updateProtocol = 20

// Default timing of the rollout (Options.UpdateDelay, UpdateEvery,
// UpdateTimeout shorten it in tests).
const (
	updateDelay   = 45 * time.Second // after the panel started: the servers reconnect first
	updateEvery   = time.Minute      // a round: servers that came back, a new version
	updateTimeout = 15 * time.Minute // one server: download, install, handover
	updatePoll    = 2 * time.Second
	updateSettle  = 15 * time.Second // the new agent stays connected this long before the next server's turn
	updateQuiet   = 5 * time.Second  // a failure reported this soon after the request is an old one
)

// States of a load balancer in the rollout (AgentUpdate.State).
const (
	UpdWaiting  = "waiting"  // its turn comes
	UpdUpdating = "updating" // asked; its updater runs
	UpdUpdated  = "updated"  // on the panel's version
	UpdSkipped  = "skipped"  // not now (Reason); tried again in a later round when that changes
	UpdFailed   = "failed"   // not tried again for this version (Reason, Detail)
)

// Why a load balancer was not updated by itself (AgentUpdate.Reason).
const (
	ReasonAutoOff        = "auto_off"        // Settings: automatic agent updates are off
	ReasonAway           = "away"            // not connected
	ReasonNoUpdater      = "no_updater"      // its agent cannot update itself yet: one Update agent over SSH
	ReasonWouldInterrupt = "would_interrupt" // the updater refused: viewers would reconnect
	ReasonUpdateFailed   = "failed"          // the updater failed (Detail)
	ReasonTimeout        = "timeout"         // no answer in time
	ReasonBusy           = "busy"            // an update over SSH runs
	ReasonTooOld         = "too_old"         // its protocol is before ViewerProtocol: it serves nothing until updated (K-251)
	ReasonProxyTooOld    = "proxy_too_old"   // a proxy server, or a stream server with proxies, before ProxyProtocol (#191)
	ReasonNotKept        = "not_kept"        // Main does not keep the release (yet): tried again in a later round
	ReasonHeld           = "held"            // the update failed on another server first: it waits until one works
)

// notPublishedCode is the updater's exit code when Main answered 404 for a
// release file (lbinstall.sh: "the panel keeps no such release file"). Main
// may get the file later (iptvos release-keep, the update's own keep), so the
// load balancer is skipped, not failed for this version.
const notPublishedCode = 23

// AgentUpdate is one load balancer in the rollout.
type AgentUpdate struct {
	ServerID uint32    `json:"server_id"`
	Name     string    `json:"name"`
	From     string    `json:"from"`
	State    string    `json:"state"`
	Reason   string    `json:"reason,omitempty"`
	Detail   string    `json:"detail,omitempty"`
	At       time.Time `json:"at"`
}

// ServerVersion is a server's agent version against the panel's.
type ServerVersion struct {
	ID        uint32 `json:"id"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	Version   string `json:"version"` // "" before its first report
	Connected bool   `json:"connected"`
	Behind    bool   `json:"behind"`
}

// Rollout is the agents' update to the panel's version (Maintenance ›
// Updates, the update's terminal).
type Rollout struct {
	Target  string          `json:"target"` // the panel's version ("": a development build, nothing is updated)
	Auto    bool            `json:"auto"`   // Settings: auto_update_agents
	Running bool            `json:"running"`
	Started *time.Time      `json:"started,omitempty"`
	Updates []AgentUpdate   `json:"updates"` // the load balancers this version's rollout touched, in order
	Servers []ServerVersion `json:"servers"` // every enrolled server now (Main included)
	Total   int             `json:"total"`
	Current int             `json:"current"` // of Total on the panel's version
}

// updState is the rollout (its own lock: never held while e.mu is taken).
type updState struct {
	mu      sync.Mutex
	target  string
	started time.Time
	running bool
	order   []uint32
	rec     map[uint32]*AgentUpdate
}

// releaseTarget is the panel's version when it is a release ("" else): one
// of any channel (2.0.1-dev.3 from the dev channel too), never a
// development build ("dev", "…-dev": nothing is published for it).
func (e *Engine) releaseTarget() string {
	v := strings.TrimPrefix(strings.TrimSpace(e.o.Version), "v")
	if !semverRe.MatchString(v) || updates.IsDev(v) {
		return ""
	}
	return v
}

func (e *Engine) autoUpdate() bool {
	return e.o.AutoUpdateAgents == nil || e.o.AutoUpdateAgents()
}

func (e *Engine) agentUpdateLoop(ctx context.Context) {
	delay, every := e.o.UpdateDelay, e.o.UpdateEvery
	if delay <= 0 {
		delay = updateDelay
	}
	if every <= 0 {
		every = updateEvery
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(delay):
	}
	for {
		e.agentUpdateRound(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// lbNow is a load balancer as the rollout sees it (a copy taken under e.mu).
type lbNow struct {
	s         Server
	connected bool
	fresh     bool
	rep       uplink.Report
	repAt     time.Time
	up        time.Time // since when its control stream stands
}

// lbOf is a load balancer with what its control stream says (e.mu held).
func lbOf(s Server, l *lbLive, now time.Time) lbNow {
	return lbNow{s: s, connected: l.connected, rep: l.rep, repAt: l.repAt, up: l.upSince,
		fresh: l.connected && !l.repAt.IsZero() && now.Sub(l.repAt) <= reportFresh}
}

// updateSettled is how long a new agent stays up before it counts.
func (e *Engine) updateSettled() time.Duration {
	if t := e.o.UpdateTimeout; t > 0 {
		return min(updateSettle, t/20)
	}
	return updateSettle
}

// settled: the server is here, and has been for updateSettled.
func (e *Engine) settled(n lbNow) bool {
	return n.fresh && !n.up.IsZero() && time.Since(n.up) >= e.updateSettled()
}

// lbsNow lists the active, enrolled load balancers in the operator's order.
func (e *Engine) lbsNow(ctx context.Context) ([]lbNow, error) {
	list, err := e.d.servers(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []lbNow
	for _, s := range list {
		if (s.Role != RoleLB && s.Role != RoleProxy) || s.Status != StatusActive || s.CertFP == "" {
			continue
		}
		n := lbNow{s: s}
		if l := e.live[s.ID]; l != nil {
			n = lbOf(s, l, now)
		}
		out = append(out, n)
	}
	return out, nil
}

// lbOne is one load balancer now (false: gone or not active).
func (e *Engine) lbOne(id uint32) (lbNow, bool) {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.servers[id]
	if !ok || s.Status != StatusActive {
		return lbNow{}, false
	}
	n := lbNow{s: s}
	if l := e.live[id]; l != nil {
		n = lbOf(s, l, now)
	}
	return n, true
}

// version is the agent's version: its report's, else the stored one.
func (n lbNow) version() string {
	if !n.repAt.IsZero() && n.rep.AgentVersion != "" {
		return n.rep.AgentVersion
	}
	return n.s.AgentVersion
}

// record returns the rollout's record of a server, made on first sight
// (upd.mu held).
func (u *updState) record(n lbNow) *AgentUpdate {
	r := u.rec[n.s.ID]
	if r == nil {
		r = &AgentUpdate{ServerID: n.s.ID, Name: n.s.Name, From: n.version(), State: UpdWaiting, At: time.Now()}
		u.rec[n.s.ID] = r
		u.order = append(u.order, n.s.ID)
	}
	r.Name = n.s.Name
	return r
}

func (u *updState) set(id uint32, state, reason, detail string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if r := u.rec[id]; r != nil {
		r.State, r.Reason, r.Detail, r.At = state, reason, detail, time.Now()
	}
}

// agentUpdateRound updates the load balancers behind the panel's version,
// one after the other.
func (e *Engine) agentUpdateRound(ctx context.Context) {
	target := e.releaseTarget()
	if target == "" {
		return
	}
	lbs, err := e.lbsNow(ctx)
	if err != nil {
		if ctx.Err() == nil {
			e.log.Warn("agent updates: servers not read", "err", err)
		}
		return
	}
	auto, held := e.autoUpdate(), e.rolloutHeld(target)
	u := &e.upd
	u.mu.Lock()
	if u.target != target { // a new version: a new rollout
		u.target, u.started, u.order, u.rec = target, time.Time{}, nil, map[uint32]*AgentUpdate{}
		held = false
	}
	if u.running {
		u.mu.Unlock()
		return
	}
	var todo []uint32
	for _, n := range lbs {
		v := n.version()
		behind := v != "" && versionLess(v, target)
		r := u.rec[n.s.ID]
		if !behind {
			// updated by hand, or it came back updated; one that failed has to stay up first
			if r != nil && r.State != UpdUpdated && v != "" && (r.State != UpdFailed || e.settled(n)) {
				r.State, r.Reason, r.Detail, r.At = UpdUpdated, "", "", time.Now()
			}
			continue
		}
		r = u.record(n)
		if r.State == UpdFailed || r.State == UpdUpdating {
			continue // not again for this version (Update agent by hand)
		}
		reason := ""
		switch {
		case !auto:
			reason = ReasonAutoOff
		case !n.fresh:
			reason = ReasonAway
		case n.rep.Protocol < updateProtocol || n.rep.Update == nil:
			reason = ReasonNoUpdater
		case e.installBusy(n.s.SSHHost):
			reason = ReasonBusy
		case held:
			reason = ReasonHeld
		}
		if reason != "" {
			if r.State != UpdSkipped || r.Reason != reason {
				r.State, r.Reason, r.Detail, r.At = UpdSkipped, reason, "", time.Now()
			}
			continue
		}
		r.State, r.Reason, r.Detail, r.At = UpdWaiting, "", "", time.Now()
		todo = append(todo, n.s.ID)
	}
	if len(todo) > 0 {
		u.running = true
		if u.started.IsZero() {
			u.started = time.Now()
		}
	}
	u.mu.Unlock()
	if len(todo) == 0 {
		return
	}
	defer func() {
		u.mu.Lock()
		u.running = false
		u.mu.Unlock()
	}()
	for _, id := range todo {
		if ctx.Err() != nil {
			return
		}
		if e.rolloutHeld(target) {
			u.set(id, UpdSkipped, ReasonHeld, "")
			continue
		}
		e.updateOne(ctx, id, target)
	}
}

// rolloutHeld tells whether the rollout stands still: the update failed on
// more servers than run the version. Updating one of them by hand lets it go
// on (a round looks every updateEvery). A server that only refused (its
// viewers would reconnect) or that Main has no release for is no failure, and
// one whose new agent came up and died runs nothing: only a server that is
// here counts.
func (e *Engine) rolloutHeld(target string) bool {
	e.mu.Lock()
	var lbs []lbNow
	for id, s := range e.servers {
		if (s.Role == RoleLB || s.Role == RoleProxy) && s.Status == StatusActive {
			n := lbNow{s: s}
			if l := e.live[id]; l != nil {
				n = lbOf(s, l, time.Now())
			}
			lbs = append(lbs, n)
		}
	}
	e.mu.Unlock()
	e.upd.mu.Lock()
	defer e.upd.mu.Unlock()
	failed, current := 0, 0
	for _, n := range lbs {
		r := e.upd.rec[n.s.ID]
		switch {
		case r != nil && r.State == UpdFailed:
			if r.Reason == ReasonUpdateFailed || r.Reason == ReasonTimeout {
				failed++
			}
		case r != nil && r.State == UpdUpdating:
		case n.version() != "" && !versionLess(n.version(), target) && e.settled(n):
			current++
		}
	}
	return failed > current
}

// updateOne asks one load balancer to update and waits for the outcome.
func (e *Engine) updateOne(ctx context.Context, id uint32, target string) {
	u := &e.upd
	n, ok := e.lbOne(id)
	switch {
	case !ok:
		u.set(id, UpdSkipped, ReasonAway, "")
		return
	case !n.fresh:
		u.set(id, UpdSkipped, ReasonAway, "")
		return
	case !versionLess(n.version(), target):
		u.set(id, UpdUpdated, "", "")
		return
	}
	u.set(id, UpdUpdating, "", "")
	sent := time.Now()
	if !e.hub.Send(id, uplink.Message{Type: uplink.MsgAgentUpdate, Version: target}) {
		u.set(id, UpdSkipped, ReasonAway, "")
		return
	}
	e.log.Info("agent update asked for", "lb", id, "server", n.s.Name, "from", n.version(), "to", target)
	timeout := e.o.UpdateTimeout
	if timeout <= 0 {
		timeout = updateTimeout
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	poll := time.NewTicker(min(updatePoll, timeout/4))
	defer poll.Stop()
	settle := e.updateSettled()
	var upAt time.Time // since when the new agent is here without a break
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			u.set(id, UpdFailed, ReasonTimeout, "")
			e.log.Warn("agent update: no answer in time", "lb", id, "to", target)
			return
		case <-poll.C:
		}
		n, ok := e.lbOne(id)
		if !ok {
			u.set(id, UpdSkipped, ReasonAway, "")
			return
		}
		if !n.fresh {
			upAt = time.Time{}
		}
		if !n.repAt.After(sent) {
			continue
		}
		if v := n.rep.AgentVersion; v != "" && !versionLess(v, target) {
			// an agent that starts and dies again is no success
			if upAt.IsZero() && n.fresh {
				upAt = time.Now()
			}
			if upAt.IsZero() || time.Since(upAt) < settle {
				continue
			}
			u.set(id, UpdUpdated, "", "")
			e.log.Info("agent updated", "lb", id, "server", n.s.Name, "version", v)
			return
		}
		st := n.rep.Update
		if st == nil || st.State != uplink.UpdateFailed || st.Version != target || time.Since(sent) < updateQuiet {
			continue
		}
		if st.Code == notPublishedCode {
			u.set(id, UpdSkipped, ReasonNotKept, st.Error)
			e.log.Warn("agent update: Main does not keep the release, tried again later", "lb", id, "to", target, "error", st.Error)
			return
		}
		reason := ReasonUpdateFailed
		if st.Code == uplink.UpdateRestartCode {
			reason = ReasonWouldInterrupt
		}
		u.set(id, UpdFailed, reason, st.Error)
		e.log.Warn("agent update refused or failed", "lb", id, "to", target, "code", st.Code, "error", st.Error)
		return
	}
}

// installBusy tells whether an update over SSH runs on host.
func (e *Engine) installBusy(host string) bool {
	if host == "" {
		return false
	}
	in := e.inst()
	in.mu.Lock()
	defer in.mu.Unlock()
	id, ok := in.byHost[host]
	return ok && in.jobs[id] != nil && in.jobs[id].Status == JobRunning
}

// updateRecord is a server's record in this version's rollout (e.mu may
// be held: upd.mu is taken under it, never the other way round).
func (e *Engine) updateRecord(id uint32) (AgentUpdate, bool) {
	e.upd.mu.Lock()
	defer e.upd.mu.Unlock()
	if r := e.upd.rec[id]; r != nil && e.upd.target == e.releaseTarget() {
		return *r, true
	}
	return AgentUpdate{}, false
}

// AgentRollout is the rollout and every server's version now.
func (e *Engine) AgentRollout(ctx context.Context) (Rollout, error) {
	out := Rollout{Target: e.releaseTarget(), Auto: e.autoUpdate(), Updates: []AgentUpdate{}, Servers: []ServerVersion{}}
	list, err := e.d.servers(ctx)
	if err != nil {
		return out, err
	}
	e.mu.Lock()
	for _, s := range list {
		if s.Status != StatusActive || s.CertFP == "" {
			continue
		}
		v := ServerVersion{ID: s.ID, Name: s.Name, Role: s.Role, Version: s.AgentVersion}
		if l := e.live[s.ID]; l != nil {
			v.Connected = l.connected
			if !l.repAt.IsZero() && l.rep.AgentVersion != "" {
				v.Version = l.rep.AgentVersion
			}
		}
		v.Behind = out.Target != "" && v.Version != "" && versionLess(v.Version, out.Target)
		out.Total++
		if out.Target != "" && v.Version != "" && !v.Behind {
			out.Current++
		}
		out.Servers = append(out.Servers, v)
	}
	e.mu.Unlock()
	u := &e.upd
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.target == out.Target && out.Target != "" {
		out.Running = u.running
		if !u.started.IsZero() {
			t := u.started
			out.Started = &t
		}
		for _, id := range u.order {
			out.Updates = append(out.Updates, *u.rec[id])
		}
	}
	return out, nil
}

// reasonText is a reason in the update's log (the host's log is English).
var reasonText = map[string]string{
	ReasonAutoOff:        "automatic agent updates are off (Maintenance › Updates)",
	ReasonAway:           "not connected; it is updated when it is back",
	ReasonNoUpdater:      "its agent cannot update itself yet: press Update agent on its server page once",
	ReasonWouldInterrupt: "viewers would reconnect; press Update agent on its server page when it suits",
	ReasonUpdateFailed:   "the update failed",
	ReasonTimeout:        "no answer within 15 minutes",
	ReasonBusy:           "an update over SSH runs",
	ReasonNotKept:        "Main does not keep this release for load balancers yet (sudo iptvos release-keep on Main); tried again in a minute",
	ReasonHeld:           "the update failed on another server; it waits until at least as many servers run it as failed (press Update agent on a server page to go on)",
}

// LogLines are the rollout's lines for the update's terminal, in the host
// command's style ("==> …").
func (r Rollout) LogLines() []string {
	if len(r.Updates) == 0 {
		return nil
	}
	out := []string{fmt.Sprintf("==> Load balancers: updating their agents to %s, one after the other", r.Target)}
	for _, u := range r.Updates {
		var l string
		switch u.State {
		case UpdWaiting:
			l = fmt.Sprintf("==> Load balancer %s: waiting to update its agent (%s -> %s)", u.Name, u.From, r.Target)
		case UpdUpdating:
			l = fmt.Sprintf("==> Load balancer %s: updating agent %s -> %s", u.Name, u.From, r.Target)
		case UpdUpdated:
			l = fmt.Sprintf("==> Load balancer %s: agent updated to %s", u.Name, r.Target)
		case UpdSkipped:
			l = fmt.Sprintf("==> Load balancer %s: skipped: %s", u.Name, reasonText[u.Reason])
		case UpdFailed:
			l = fmt.Sprintf("==> Load balancer %s: update failed: %s", u.Name, reasonText[u.Reason])
			if u.Detail != "" {
				l += " (" + u.Detail + ")"
			}
		}
		out = append(out, l)
	}
	return out
}
