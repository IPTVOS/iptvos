package streamlink

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// GET /api/admin/engine/metrics: what the panel knows of every server and
// channel in the Prometheus text format, read with an API key. It is made of
// the reports Main holds, so no stream server opens a port for it and no
// address is in it. ?channels=0 leaves the channels out.

// metricText builds the text format.
type metricText struct{ b strings.Builder }

var labelEscaper = strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`)

func (m *metricText) family(name, typ, help string) {
	m.b.WriteString("# HELP " + name + " " + help + "\n# TYPE " + name + " " + typ + "\n")
}

// value writes a sample; labels are pairs of name and value.
func (m *metricText) value(name string, v float64, labels ...string) {
	m.b.WriteString(name)
	for i := 0; i+1 < len(labels); i += 2 {
		m.b.WriteString(map[bool]string{true: "{", false: ","}[i == 0] + labels[i] + `="` + labelEscaper.Replace(labels[i+1]) + `"`)
	}
	if len(labels) > 1 {
		m.b.WriteByte('}')
	}
	m.b.WriteString(" " + strconv.FormatFloat(v, 'g', -1, 64) + "\n")
}

func (a api) metrics(w http.ResponseWriter, r *http.Request) {
	text, err := a.e.metricsText(r.Context(), r.URL.Query().Get("channels") != "0")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(text))
}

func (e *Engine) metricsText(ctx context.Context, channels bool) (string, error) {
	servers, err := e.ServerStatuses(ctx)
	if err != nil {
		return "", err
	}
	chans, err := e.ChannelViews(ctx)
	if err != nil {
		return "", err
	}
	return buildMetrics(servers, chans, channels, time.Now()), nil
}

func buildMetrics(servers []ServerStatus, chans []ChannelView, perChannel bool, now time.Time) string {
	var m metricText
	gauge := func(name, help string, val func(ServerStatus) (float64, bool)) {
		m.family(name, "gauge", help)
		for _, s := range servers {
			if v, ok := val(s); ok {
				m.value(name, v, "server", strconv.FormatUint(uint64(s.ID), 10), "name", s.Name)
			}
		}
	}
	share := func(p *float64) (float64, bool) {
		if p == nil {
			return 0, false
		}
		return *p / 100, true
	}
	rate := func(s ServerStatus, p *int64) (float64, bool) {
		if p == nil || s.State == dashAway || s.State == dashPending {
			return 0, false
		}
		return float64(*p), true
	}
	up := func(s ServerStatus) bool { return s.State == dashUp || s.State == dashDraining }

	m.family("iptvos_server_info", "gauge", "a stream server with its role and agent version, always 1")
	for _, s := range servers {
		m.value("iptvos_server_info", 1, "server", strconv.FormatUint(uint64(s.ID), 10), "name", s.Name, "role", s.Role, "version", s.AgentVersion)
	}
	gauge("iptvos_server_up", "1 while the server is connected to the panel", func(s ServerStatus) (float64, bool) { return b2f(up(s)), true })
	gauge("iptvos_server_draining", "1 while the server takes no new viewers", func(s ServerStatus) (float64, bool) { return b2f(s.State == dashDraining), true })
	gauge("iptvos_server_viewers", "viewers on the server", func(s ServerStatus) (float64, bool) { return float64(s.Viewers), up(s) })
	gauge("iptvos_server_viewers_limit", "viewers the server is set to take (none: no limit)", func(s ServerStatus) (float64, bool) { return float64(s.MaxViewers), s.MaxViewers > 0 })
	gauge("iptvos_server_channels_running", "channels running on the server", func(s ServerStatus) (float64, bool) { return float64(s.ChannelsRunning), up(s) })
	gauge("iptvos_server_receive_bits_per_second", "live sources read", func(s ServerStatus) (float64, bool) { return rate(s, s.InBps) })
	gauge("iptvos_server_send_bits_per_second", "live data sent to viewers", func(s ServerStatus) (float64, bool) { return rate(s, s.OutBps) })
	gauge("iptvos_server_cpu_ratio", "processor in use, 0 to 1 of all cores", func(s ServerStatus) (float64, bool) { return share(s.CPUPct) })
	gauge("iptvos_server_memory_ratio", "memory in use, 0 to 1", func(s ServerStatus) (float64, bool) { return share(s.MemPct) })
	gauge("iptvos_server_disk_ratio", "the fullest disk in use, 0 to 1", func(s ServerStatus) (float64, bool) { return share(s.DiskPct) })
	gauge("iptvos_server_agent_behind", "1 while the agent is older than the panel", func(s ServerStatus) (float64, bool) { return b2f(s.Behind), true })
	gauge("iptvos_server_report_age_seconds", "seconds since the server's last report", func(s ServerStatus) (float64, bool) {
		if s.LastReportAt == nil {
			return 0, false
		}
		return max(now.Sub(*s.LastReportAt).Seconds(), 0), true
	})
	m.family("iptvos_server_issues", "gauge", "problems the panel sees on the server, by level")
	for _, s := range servers {
		n := map[string]int{}
		for _, i := range s.Issues {
			n[i.Level]++
		}
		for _, level := range []string{"critical", "warning"} {
			m.value("iptvos_server_issues", float64(n[level]), "server", strconv.FormatUint(uint64(s.ID), 10), "name", s.Name, "level", level)
		}
	}

	states := []string{"running", "starting", "down", "idle", "unknown"}
	count := map[string]int{}
	for _, c := range chans {
		count[c.State]++
	}
	m.family("iptvos_channels", "gauge", "channels by state")
	for _, s := range states {
		m.value("iptvos_channels", float64(count[s]), "state", s)
	}
	if !perChannel {
		return m.b.String()
	}
	// an idle channel has no sample: a panel may have tens of thousands
	m.family("iptvos_channel_up", "gauge", "1 while the channel runs, 0 while it starts or is down (an idle one is left out)")
	for _, c := range chans {
		if c.State == "running" || c.State == "starting" || c.State == "down" {
			m.value("iptvos_channel_up", b2f(c.State == "running"), "channel", strconv.FormatInt(c.ID, 10), "name", c.Name)
		}
	}
	m.family("iptvos_channel_viewers", "gauge", "viewers of a running channel")
	for _, c := range chans {
		if c.State == "running" {
			m.value("iptvos_channel_viewers", float64(c.Viewers), "channel", strconv.FormatInt(c.ID, 10), "name", c.Name)
		}
	}
	return m.b.String()
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
