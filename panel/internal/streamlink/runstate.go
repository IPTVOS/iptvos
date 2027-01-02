package streamlink

import (
	"slices"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// What a live channel does now, run_state in the API.
const (
	RunRunning  = "running"  // a source plays on a server, with or without viewers
	RunStarting = "starting" // also a Live channel that waits for its turn
	RunDown     = "down"     // with the reason (Reason…, as on the dashboard)
	RunIdle     = "idle"     // on demand, nobody watches
	RunStopped  = "stopped"
)

// RunState is a channel's state and, for some, why.
type RunState struct{ State, Reason string }

// RunStates is what every enabled live channel does now, by stream id, put
// together from all servers that report it: a source that plays on any of
// them wins (a relay plays what its source server reads), then the source
// server's word, then the others'. A channel the servers have not told yet
// (the panel just started) is missing.
func (e *Engine) RunStates() map[int64]RunState { return e.runStates(0) }

// RunStateOf is RunStates of one channel (State "": not told, or not in the list).
func (e *Engine) RunStateOf(id int64) RunState { return e.runStates(id)[id] }

// runStates: of one channel only (0: of all).
func (e *Engine) runStates(only int64) map[int64]RunState {
	now := time.Now()
	type server struct {
		id       uint32
		carry    map[string]bool
		states   []uplink.ChannelState
		protocol int
		good     bool // it can run a channel
	}
	// these maps and lists are replaced, never changed: with many channels the
	// states are put together without holding up the viewers' starts
	e.mu.Lock()
	chans, sources, pushTo, provOff, stopped := e.chanInfo, e.sources, e.pushTo, e.provOff, e.stoppedNow
	at, fresh := e.clockNow(now), now.Sub(e.poolSince) < reportFresh
	servers := make([]server, 0, len(e.live))
	for id, l := range e.live {
		if l.connected && !l.repAt.IsZero() && now.Sub(l.repAt) <= reportFresh {
			s := e.servers[id]
			servers = append(servers, server{id, l.carry, l.rep.ChannelStates, l.rep.Protocol,
				takesPart(s) && !s.Drain && !l.rep.Draining && l.rep.Protocol >= ViewerProtocol})
		}
	}
	e.mu.Unlock()
	one := ""
	if only != 0 {
		one = chanID(only)
		if c, ok := chans[one]; ok {
			chans = map[string]liveChannel{one: c}
		} else {
			chans = nil
		}
		provOff = slices.DeleteFunc(slices.Clone(provOff), func(c ChannelRef) bool { return c.ID != only })
		stopped = slices.DeleteFunc(slices.Clone(stopped), func(id int64) bool { return id != only })
	}

	type seen struct {
		state, reason string
		source        bool // said by the source server
	}
	states := make(map[string]seen, len(chans)/4)
	protocol := map[uint32]int{}
	for _, l := range servers {
		protocol[l.id] = l.protocol
		if l.protocol < detailProtocol {
			continue
		}
		for i := range l.states {
			cs := &l.states[i]
			if one != "" && cs.ID != one {
				continue
			}
			old, had := states[cs.ID]
			source := sources[cs.ID] == l.id
			if had && (old.state == RunRunning || old.source && cs.State != uplink.ChannelRunning) {
				continue
			}
			s := seen{state: cs.State, source: source}
			if cs.State == uplink.ChannelDown {
				s.reason = cs.Reason
			}
			if had && !source && rankOf(old.state) >= rankOf(s.state) {
				continue
			}
			states[cs.ID] = s
		}
	}
	out := make(map[int64]RunState, len(chans)+len(provOff)+len(stopped))
	var away []string // nobody carries them
	for key, c := range chans {
		s, had := states[key]
		live := c.Opts.KeepsAt(at)
		switch {
		case s.state == RunRunning:
			out[c.ID] = RunState{State: RunRunning}
			continue
		case had:
			out[c.ID] = RunState{s.state, s.reason}
			continue
		}
		switch proto, there := protocol[sources[key]]; {
		case !slices.ContainsFunc(servers, func(l server) bool { return l.good && l.carry[key] }):
			away = append(away, key)
		case c.Rec.Days > 0 || c.Plan.on() || len(pushTo[key]) > 0: // runs all the time anyway
			out[c.ID] = RunState{State: RunStarting}
		case live && there && proto < keepRunProtocol:
			out[c.ID] = RunState{RunDown, ReasonUpdateAgent} // it cannot keep a channel running
		case live:
			out[c.ID] = RunState{State: RunStarting}
		default:
			out[c.ID] = RunState{State: RunIdle}
		}
	}
	if !fresh { // else the servers report in a moment
		e.mu.Lock()
		for _, key := range away {
			out[chans[key].ID] = RunState{RunDown, ReasonNoServer}
			if e.agentTooOld(key) {
				out[chans[key].ID] = RunState{RunDown, ReasonUpdateAgent}
			}
		}
		e.mu.Unlock()
	}
	for _, c := range provOff {
		out[c.ID] = RunState{RunDown, ReasonProviderDisabled}
	}
	for _, id := range stopped {
		out[id] = RunState{State: RunStopped}
	}
	return out
}

// rankOf orders what servers say of one channel.
func rankOf(state string) int {
	switch state {
	case RunRunning:
		return 2
	case RunStarting:
		return 1
	}
	return 0
}
