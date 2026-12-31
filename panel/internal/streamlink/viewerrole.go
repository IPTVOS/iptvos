package streamlink

import (
	"context"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

type noAddresses struct{}

// WithoutAddresses marks a request of somebody who may see how the servers
// do, but not where they are (the Viewer role).
func WithoutAddresses(ctx context.Context) context.Context {
	return context.WithValue(ctx, noAddresses{}, true)
}

func hidesAddresses(ctx context.Context) bool { v, _ := ctx.Value(noAddresses{}).(bool); return v }

// withoutAddresses is v for the Viewer role: its state and its load. What is
// not named here stays out.
func (v ServerView) withoutAddresses() ServerView {
	s := v.Server
	out := ServerView{
		Server: Server{ID: s.ID, Name: s.Name, Capacity: s.Capacity, Status: s.Status, EnrolledAt: s.EnrolledAt, CreatedAt: s.CreatedAt,
			LastReportAt: s.LastReportAt, AgentVersion: s.AgentVersion, Protocol: s.Protocol, Viewers: s.Viewers, Sessions: s.Sessions,
			ChannelsRunning: s.ChannelsRunning, Draining: s.Draining, Role: s.Role, MaxMbps: s.MaxMbps, NICMbps: s.NICMbps, Drain: s.Drain},
		Connected: v.Connected, Enrolled: v.Enrolled, IPs: []ServerIP{}, DiskPct: v.DiskPct, OutBps: v.OutBps, PingMs: v.PingMs, Behind: v.Behind,
		NICEffective: v.NICEffective, NICSource: v.NICSource, Issues: []ServerIssue{},
	}
	if h := v.Host; h != nil {
		out.Host = &uplink.HostLoad{CPUPct: h.CPUPct, Cores: h.Cores, MemUsed: h.MemUsed, MemTotal: h.MemTotal, UptimeS: h.UptimeS,
			NetInBps: h.NetInBps, NetOutBps: h.NetOutBps, NICMbps: h.NICMbps, NICInBps: h.NICInBps, NICOutBps: h.NICOutBps, NICVirtual: h.NICVirtual}
	}
	for _, i := range v.Issues { // their detail may name an address
		is := ServerIssue{Kind: i.Kind, Level: i.Level, Since: i.Since}
		if len(i.Args) > 0 {
			is.Args = map[string]string{}
		}
		for k, a := range i.Args {
			switch k {
			case "value", "n", "version", "panel", "speed", "parent":
				is.Args[k] = a
			default:
				is.Args[k] = "…"
			}
		}
		out.Issues = append(out.Issues, is)
	}
	return out
}
