package streamlink

import (
	"context"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// What the Reseller API v1 shows the team of the channels and the servers:
// how they do, never where they are.

// ChannelViews are the states of the channels the servers carry.
func (e *Engine) ChannelViews(ctx context.Context) ([]ChannelView, error) {
	in, err := e.dashSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	return channelStates(in), nil
}

// ServerStatus is a server with its load.
type ServerStatus struct {
	DashServer
	MaxViewers int // 0: no limit
	MaxMbps    int // 0: no limit
	CPUPct     *float64
	MemPct     *float64
	Issues     []ServerIssue // only what kind and how bad: a detail may name an address
}

// ServerStatuses are the servers of the panel with their load, but the
// cancelled ones.
func (e *Engine) ServerStatuses(ctx context.Context) ([]ServerStatus, error) {
	in, err := e.dashSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	views, err := e.Servers(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[uint32]ServerView, len(views))
	for _, v := range views {
		byID[v.ID] = v
	}
	out := []ServerStatus{}
	for _, l := range in.servers {
		s := ServerStatus{DashServer: dashServer(l, in.now, in.panelVersion), MaxViewers: l.s.Capacity, MaxMbps: l.s.MaxMbps, Issues: []ServerIssue{}}
		if s.State == dashCancelled {
			continue
		}
		v := byID[l.s.ID]
		for _, i := range v.Issues {
			s.Issues = append(s.Issues, ServerIssue{Kind: i.Kind, Level: i.Level, Since: i.Since})
		}
		if v.DiskPct != nil {
			s.DiskPct = v.DiskPct
		}
		if h := v.Host; h != nil && s.State != dashAway {
			cpu := h.CPUPct
			s.CPUPct, s.MemPct = &cpu, memPct(h)
		}
		out = append(out, s)
	}
	return out, nil
}

func memPct(h *uplink.HostLoad) *float64 {
	if h.MemTotal <= 0 {
		return nil
	}
	p := 100 * float64(h.MemUsed) / float64(h.MemTotal)
	return &p
}
