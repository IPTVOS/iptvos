package streamlink

import (
	"context"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// The status page's check of each stream server (#187, internal/admin
// statuspage.go): what a viewer would notice, never the server's address,
// version or error text (those stay on the Servers page).

// Results of a server's status check.
const (
	StatusOK       = "ok"
	StatusDegraded = "degraded"
	StatusDown     = "down"
)

// statusChannelShare: more than this share of a server's running channels
// down makes it degraded.
const statusChannelShare = 0.10

// StatusServer is a stream server as the status page checks it.
type StatusServer struct {
	ID     uint32 `json:"id"`
	Name   string `json:"name"` // the panel's name (the team's; the public page has its own)
	Role   string `json:"role"`
	Result string `json:"result"` // ok | degraded | down
	// Why is the reason for the team (Monitor › Status checks), never
	// shown on the public page: away, port, too_old, channels.
	Why string `json:"why,omitempty"`
}

// StatusServers checks the servers that take viewers (load balancers, and
// Main when it serves viewers): down when its agent is away, its play port
// does not answer from outside or its agent is too old to get viewers
// (ViewerProtocol); degraded when more than a tenth of its channels are down.
func (e *Engine) StatusServers(ctx context.Context) ([]StatusServer, error) {
	list, err := e.d.servers(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []StatusServer{}
	for _, s := range list {
		if s.Status != StatusActive || s.CertFP == "" || (s.Role == RoleMain && !e.mainServes(s.ID)) {
			continue
		}
		e.ports.mu.Lock()
		port := e.ports.by[s.ID]
		portDown := port != nil && port.fails >= portFailures
		e.ports.mu.Unlock()
		v := statusOf(s, e.live[s.ID], portDown, now)
		out = append(out, v)
	}
	return out, nil
}

// statusOf is one server's check (e.mu held).
func statusOf(s Server, l *lbLive, portDown bool, now time.Time) StatusServer {
	v := StatusServer{ID: s.ID, Name: s.Name, Role: s.Role, Result: StatusOK}
	switch {
	case l == nil || !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh:
		// a reconnect (a handover) within the grace is no failure
		if l == nil || l.lostAt.IsZero() || now.Sub(l.lostAt) >= awayGrace {
			v.Result, v.Why = StatusDown, "away"
		}
	case portDown:
		v.Result, v.Why = StatusDown, "port"
	case l.rep.Protocol < ViewerProtocol:
		v.Result, v.Why = StatusDown, "too_old"
	default:
		running, down := 0, 0
		for _, c := range l.rep.ChannelStates {
			switch c.State {
			case uplink.ChannelDown:
				down++
			case uplink.ChannelRunning, uplink.ChannelStarting:
				running++
			}
		}
		if down > 0 && float64(down) > statusChannelShare*float64(running+down) {
			v.Result, v.Why = StatusDegraded, "channels"
		}
	}
	return v
}

// mainServes: Main carries viewers' channels now (e.mu held): it holds a
// channel, or there is no active load balancer (a one-server install).
// Otherwise its row would only say that the panel's own server is up.
func (e *Engine) mainServes(id uint32) bool {
	if l := e.live[id]; l != nil && len(l.carry) > 0 {
		return true
	}
	for _, s := range e.servers {
		if s.Role == RoleLB && s.Status == StatusActive {
			return false
		}
	}
	return true
}
