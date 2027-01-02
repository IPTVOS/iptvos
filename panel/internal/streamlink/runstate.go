package streamlink

import (
	"context"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// What a live channel does now, run_state in the API.
const (
	RunRunning      = "running"
	RunStarting     = "starting"
	RunDown         = "down"          // with the reason
	RunNoConnection = "no_connection" // Live, and its provider has no connection free: it is tried again
	RunAgentOld     = "agent_old"     // Live, and its server's agent cannot keep channels running
	RunIdle         = "idle"          // on demand, nobody watches
	RunStopped      = "stopped"
)

// RunState is a channel's state and, for some, why.
type RunState struct{ State, Reason string }

// RunStates are the states of the live channels by stream id; one the servers
// have not told yet is missing.
func (e *Engine) RunStates() map[int64]RunState {
	out := map[int64]RunState{}
	in, err := e.dashSnapshot(context.Background())
	if err != nil {
		return out
	}
	for _, v := range channelStates(in) {
		switch v.State {
		case uplink.ChannelRunning, uplink.ChannelStarting, uplink.ChannelDown, ChannelIdle:
			out[v.ID] = RunState{v.State, v.Reason}
		}
	}
	return out
}
