package apiv1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// The figures of the moment, for a dashboard or a monitoring system:
//
//	GET /api/v1/stats    lines and viewers of the caller's scope, the channels for the team
//	GET /api/v1/servers  the stream servers and their load (the team only)

// Engine is what v1 asks the stream engine (*streamlink.Engine).
type Engine interface {
	ChannelViews(ctx context.Context) ([]streamlink.ChannelView, error)
	ServerStatuses(ctx context.Context) ([]streamlink.ServerStatus, error)
}

// SetEngine gives v1 the channels' states and the servers.
func (a *API) SetEngine(e Engine) { a.engine = e }

// lineStats are the lines by what they are now, as the dashboard counts them.
type lineStats struct {
	Total     int `json:"total"`
	Active    int `json:"active"`
	Trial     int `json:"trial"` // of all, whatever their state
	Expired   int `json:"expired"`
	Suspended int `json:"suspended"` // and banned
	Online    int `json:"online"`    // lines that watch now
}

// channelStats are the live channels by state.
type channelStats struct {
	Total    int `json:"total"`
	OnAir    int `json:"on_air"`
	Starting int `json:"starting"`
	Down     int `json:"down"` // should run but do not
	Idle     int `json:"idle"`
	Stopped  int `json:"stopped"`
	Disabled int `json:"disabled"`
	Unknown  int `json:"unknown"`
}

func (a *API) stats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := adminauth.PrincipalFrom(ctx)
	scope, err := a.guard.Scope(ctx, p)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	users, err := a.st.ListUsers(ctx, scope)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	var lines lineStats
	for i := range users {
		lines.Total++
		if users[i].IsTrial {
			lines.Trial++
		}
		switch err := auth.CheckAccount(&users[i]); {
		case err == nil:
			lines.Active++
		case errors.Is(err, auth.ErrExpired):
			lines.Expired++
		default:
			lines.Suspended++
		}
	}
	answer, ok := a.panelAt(w, r, a.lines.Connections, http.MethodGet, "", nil) // the caller's lines only
	if !ok {
		return
	}
	var conns []struct {
		UserID  int64 `json:"user_id"`
		Preview bool  `json:"preview"`
	}
	if err := json.Unmarshal(answer, &conns); err != nil {
		a.internal(w, r, err)
		return
	}
	viewers, online := 0, map[int64]bool{}
	for _, c := range conns {
		if !c.Preview && c.UserID != 0 {
			viewers++
			online[c.UserID] = true
		}
	}
	lines.Online = len(online)
	out := struct {
		Lines    lineStats     `json:"lines"`
		Viewers  int           `json:"viewers"`
		Channels *channelStats `json:"channels"` // null for resellers
		At       time.Time     `json:"at"`
	}{Lines: lines, Viewers: viewers, At: time.Now().UTC().Truncate(time.Second)}
	if p.IsStaff() {
		if out.Channels, err = a.channelStats(r); err != nil {
			a.internal(w, r, err)
			return
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (a *API) channelStats(r *http.Request) (*channelStats, error) {
	off, err := a.st.ChannelSwitches(r.Context())
	if err != nil {
		return nil, err
	}
	states, err := a.liveStates(r)
	if err != nil {
		return nil, err
	}
	var c channelStats
	for id, s := range off {
		c.Total++
		switch {
		case !s.Enabled:
			c.Disabled++
		case s.Stopped:
			c.Stopped++
		default:
			switch states[id].state {
			case stateOnAir:
				c.OnAir++
			case stateStarting:
				c.Starting++
			case stateDown:
				c.Down++
			case stateIdle:
				c.Idle++
			default:
				c.Unknown++
			}
		}
	}
	return &c, nil
}

// serverView is a stream server in v1, without its addresses.
type serverView struct {
	ID       uint32        `json:"id"`
	Name     string        `json:"name"`
	Role     string        `json:"role"`
	State    string        `json:"state"` // up | draining | away | pending
	Online   bool          `json:"online"`
	Viewers  int           `json:"viewers"`
	Channels int           `json:"channels"` // running on it
	InBps    *int64        `json:"in_bps"`   // live data from the sources
	OutBps   *int64        `json:"out_bps"`  // live data to the viewers
	CPUPct   *float64      `json:"cpu_pct"`
	MemPct   *float64      `json:"mem_pct"`
	DiskPct  *float64      `json:"disk_pct"`
	Limits   serverLimits  `json:"limits"`
	Version  string        `json:"version"`
	Outdated bool          `json:"outdated"` // older than the panel
	Problems []serverIssue `json:"problems"`
	SeenAt   *time.Time    `json:"last_report_at"`
}

// serverLimits are the server's limits (0 = none).
type serverLimits struct {
	Viewers int `json:"viewers"`
	Mbps    int `json:"mbps"`
}

type serverIssue struct {
	Kind  string     `json:"kind"`
	Level string     `json:"level"` // warning | critical
	Since *time.Time `json:"since"`
}

func (a *API) servers(w http.ResponseWriter, r *http.Request) {
	if !adminauth.PrincipalFrom(r.Context()).IsStaff() {
		a.fail(w, r, http.StatusForbidden, "error.insufficient_role")
		return
	}
	out := []serverView{}
	if a.engine != nil {
		list, err := a.engine.ServerStatuses(r.Context())
		if err != nil {
			a.internal(w, r, err)
			return
		}
		for _, s := range list {
			v := serverView{ID: s.ID, Name: s.Name, Role: s.Role, State: s.State, Online: s.State == "up" || s.State == "draining",
				Viewers: s.Viewers, Channels: s.ChannelsRunning, InBps: s.InBps, OutBps: s.OutBps, CPUPct: s.CPUPct, MemPct: s.MemPct,
				DiskPct: s.DiskPct, Limits: serverLimits{s.MaxViewers, s.MaxMbps}, Version: s.AgentVersion, Outdated: s.Behind,
				Problems: []serverIssue{}, SeenAt: s.LastReportAt}
			for _, i := range s.Issues {
				v.Problems = append(v.Problems, serverIssue{i.Kind, i.Level, i.Since})
			}
			out = append(out, v)
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"servers": out})
}
