package uplink

import "time"

// Policy is what an LB does while it cannot reach Main (K-251, 19 December
// 2026, which replaced K-158): without Main an LB does nothing on its own.
// It admits no new viewer at all, and its running viewers end after a short
// bridge, which exists only so a restart or an update of the panel (seconds)
// does not drop them. "Cancel server" stops everything at once. Zero fields
// take the defaults.
type Policy struct {
	// Unreachable: Main counts as gone after this long without contact.
	// Default 15 s (three missed pings).
	Unreachable time.Duration
}

// The bridge: how long running viewers keep playing once Main counts as
// gone. Main sends the operator's setting on the control stream (the
// `policy` message, protocol 21); an agent that has none yet uses the
// default.
const (
	DefaultBridge = 5 * time.Minute
	MaxBridge     = 10 * time.Minute
)

// ClampBridge keeps a bridge within 0 and MaxBridge.
func ClampBridge(d time.Duration) time.Duration {
	return min(max(d, 0), MaxBridge)
}

// Decision is what the LB does now.
type Decision struct {
	Connected bool // Main is reachable: viewers come with Main's tokens
	AllowNew  bool // new viewers may start (only while Connected)
	Bridging  bool // Main is gone: running viewers play on until the bridge ends; nobody new
	Stop      bool // stop every channel and viewer
}

func (p Policy) defaults() Policy {
	if p.Unreachable <= 0 {
		p.Unreachable = 15 * time.Second
	}
	return p
}

// Decide applies the rules. lastContact zero means Main was never reached
// since the agent started: nothing is allowed until it is. The bridge is
// counted from the moment Main counts as gone (Unreachable after the last
// contact); 0 stops at that moment.
func (p Policy) Decide(now, lastContact time.Time, cancelled bool, bridge time.Duration) Decision {
	p = p.defaults()
	if cancelled {
		return Decision{Stop: true}
	}
	if lastContact.IsZero() {
		return Decision{}
	}
	away := now.Sub(lastContact)
	switch {
	case away < p.Unreachable:
		return Decision{Connected: true, AllowNew: true}
	case away >= p.Unreachable+ClampBridge(bridge):
		return Decision{Stop: true}
	}
	return Decision{Bridging: true}
}
