package admin

import (
	"context"
	"syscall"

	"net/http"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/origin"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

//	GET /api/admin/health   status of every server and service (dashboard)
//
// Thresholds: warning / critical. A server is "normal" without any issue.
const (
	cpuWarn, cpuCrit   = 85.0, 95.0
	memWarn, memCrit   = 90.0, 97.0
	diskWarn, diskCrit = 85.0, 95.0
)

type healthIssue struct {
	Level  string            `json:"level"`  // warning | critical
	Key    string            `json:"key"`    // i18n key, e.g. admin.issue_cpu
	Args   map[string]string `json:"args"`   // message parameters
	Link   string            `json:"link"`   // where to fix it
	Server string            `json:"server"` // server name (if any)
}

type serverHealth struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Role     string        `json:"role"`   // main | lb
	Status   string        `json:"status"` // ok | warning | critical | offline
	CPU      float64       `json:"cpu_pct"`
	Cores    int           `json:"cores"`
	MemUsed  uint64        `json:"mem_used"`
	MemTotal uint64        `json:"mem_total"`
	DiskPct  float64       `json:"disk_pct"` // fullest disk
	RxRate   float64       `json:"rx_rate"`
	TxRate   float64       `json:"tx_rate"`
	Viewers  int           `json:"viewers"` // viewers on the stream servers
	Version  string        `json:"version"` // panel build
	Issues   []healthIssue `json:"issues"`
}

func pct(used, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return 100 * float64(used) / float64(total)
}

// rate adds an issue for a metric above its thresholds.
func (s *serverHealth) rate(v, warn, crit float64, key, link string) {
	if v < warn {
		return
	}
	level := "warning"
	if v >= crit {
		level = "critical"
	}
	s.Issues = append(s.Issues, healthIssue{Level: level, Key: key, Server: s.Name, Link: link,
		Args: map[string]string{"server": s.Name, "value": strconv.FormatFloat(v, 'f', 0, 64)}})
}

func (s *serverHealth) finish() {
	if s.Status == "offline" {
		return
	}
	s.Status = "ok"
	for _, is := range s.Issues {
		switch is.Level {
		case "critical":
			s.Status = "critical"
			return
		case "warning":
			s.Status = "warning"
		} // info (e.g. update available) does not change the status
	}
}

// serverIssuer is the stream engine's error list (streamlink.Engine).
type serverIssuer interface {
	ServerIssues(ctx context.Context) ([]streamlink.ServerIssueOf, error)
}

func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	servers, global, issues, _ := h.healthReport(r.Context())
	for _, is := range global {
		if is.Key != "admin.issue_backup" {
			continue
		}
		if reason := is.Args["error"]; ownerReads(r) {
			is.Args["error"] = h.backups.Problem(r.Context())
		} else {
			is.Args["error"] = h.b.T(i18n.LangFrom(r.Context()), reason)
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"servers": servers, "issues": global, "problem_count": issues, "time": time.Now()})
}

// HealthIssues lists the current problems for the notification watcher;
// complete is false when some could not be read.
func (h *Handler) HealthIssues(ctx context.Context) (list []notify.Issue, complete bool) {
	servers, global, _, complete := h.healthReport(ctx)
	var out []notify.Issue
	add := func(is healthIssue) {
		out = append(out, notify.Issue{Level: is.Level, Key: is.Key, Args: is.Args, Link: is.Link, Server: is.Server})
	}
	for _, s := range servers {
		for _, is := range s.Issues {
			add(is)
		}
	}
	for _, is := range global {
		add(is)
	}
	return out, complete
}

// dataDiskPct is how full the disk holding the panel data is.
func dataDiskPct(dir string) (float64, bool) {
	var fs syscall.Statfs_t
	if dir == "" || syscall.Statfs(dir, &fs) != nil || fs.Blocks == 0 {
		return 0, false
	}
	total := fs.Blocks * uint64(fs.Bsize)
	free := fs.Bavail * uint64(fs.Bsize)
	return pct(total-free, total), true
}

func (h *Handler) healthReport(ctx context.Context) (_ []serverHealth, _ []healthIssue, problems int, complete bool) {
	complete = true
	var servers []serverHealth
	var global []healthIssue

	// The panel's own server, from its monitor (the stream servers have
	// their own dashboard: streamlink/dashboard.go).
	host := h.sys.Snapshot().Host
	main := serverHealth{ID: "main", Name: "Main", Role: "main", Issues: []healthIssue{}, Version: h.cfg.Version}
	main.Cores, main.CPU, main.MemUsed, main.MemTotal, main.RxRate, main.TxRate = host.Cores, host.CPUPct, host.MemUsed, host.MemTotal, host.NetRxRate, host.NetTxRate
	main.rate(main.CPU, cpuWarn, cpuCrit, "admin.issue_cpu", "/servers")
	main.rate(pct(main.MemUsed, main.MemTotal), memWarn, memCrit, "admin.issue_mem", "/servers")
	if host.DiskTotal > 0 {
		main.DiskPct = host.DiskPct
		main.rate(host.DiskPct, diskWarn, diskCrit, "admin.issue_disk", "/servers")
	} else if d, ok := dataDiskPct(h.cfg.DataDir); ok {
		main.DiskPct = d
		main.rate(d, diskWarn, diskCrit, "admin.issue_disk", "/servers")
	}
	if conns, err := h.connections(ctx); err == nil {
		for _, c := range conns {
			if !c.Preview {
				main.Viewers++
			}
		}
	}
	main.finish()
	servers = append(servers, main)

	// Services without a server of their own.
	if h.backups != nil {
		if e := h.backups.Reason(ctx); e != "" { // a text's key: the readers translate it
			global = append(global, healthIssue{Level: "warning", Key: "admin.issue_backup", Link: "/backups", Args: map[string]string{"error": e}})
		}
	}
	if h.backups != nil {
		if n := h.backups.Missing(ctx); n > 0 {
			global = append(global, healthIssue{Level: "warning", Key: "admin.issue_backup_files", Link: "/backups", Args: map[string]string{"value": strconv.Itoa(n)}})
		}
	}
	if h.backups != nil && h.backups.CheckProblem(ctx) != "" { // the page says why
		global = append(global, healthIssue{Level: "warning", Key: "admin.issue_backup_check", Link: "/backups"})
	}
	if h.backups != nil && h.backups.RemoteProblem(ctx) != "" { // the page says why
		global = append(global, healthIssue{Level: "warning", Key: "admin.issue_backup_remote", Link: "/backups"})
	}
	if srcs, err := h.st.ListEPGSources(ctx); err == nil {
		for _, src := range srcs {
			if src.Enabled && src.LastError != "" {
				global = append(global, healthIssue{Level: "warning", Key: "admin.issue_epg", Link: "/epg", Args: map[string]string{"name": src.Name}})
			}
		}
	} else {
		complete = false
	}
	if provs, err := h.st.ListProviders(ctx); err == nil {
		running, _ := h.prov.Running(ctx)
		for _, p := range provs {
			if p.Enabled && p.LastError != "" {
				global = append(global, healthIssue{Level: "warning", Key: "admin.issue_provider", Link: "/providers/" + strconv.FormatInt(p.ID, 10), Args: map[string]string{"name": p.Name}})
			}
			if p.Enabled && p.MaxConnections > 0 && len(running[p.ID]) >= p.MaxConnections {
				global = append(global, healthIssue{Level: "info", Key: "admin.issue_provider_full", Link: "/providers/" + strconv.FormatInt(p.ID, 10),
					Args: map[string]string{"name": p.Name, "max": strconv.Itoa(p.MaxConnections)}})
			}
		}
	} else {
		complete = false
	}
	// The Cloudflare mode does not fit the requests that arrive (origin.Notice).
	if h.origin != nil {
		switch h.origin.Notice() {
		case origin.NoticeModeOff:
			global = append(global, healthIssue{Level: "warning", Key: "admin.issue_cf_mode_off", Link: "/settings#origin"})
		case origin.NoticeModeUnused:
			global = append(global, healthIssue{Level: "info", Key: "admin.issue_cf_mode_unused", Link: "/settings#origin"})
		}
	}
	// The stream servers' errors (#183): each one is an incident until it
	// ends (the health watcher, notify.WatchHealth).
	if e, ok := h.engine2.(serverIssuer); ok {
		if list, err := e.ServerIssues(ctx); err == nil {
			for _, i := range list {
				global = append(global, healthIssue{Level: i.Level, Key: streamlink.IssueKey(i.Kind), Args: streamlink.IssueArgs(i),
					Link: "/servers/" + strconv.FormatUint(uint64(i.ServerID), 10), Server: i.Server})
			}
		} else {
			complete = false
		}
	}
	// live channels without a stream server do not run (#188): an error
	// until each has one ("value": the count, which may change meanwhile)
	if e, ok := h.engine2.(noServerLister); ok {
		if ids := e.NoServerChannels(); len(ids) > 0 {
			global = append(global, healthIssue{Level: "critical", Key: "admin.issue_no_server", Link: "/channels?issue=no_server",
				Args: map[string]string{"value": strconv.Itoa(len(ids))}})
		}
	}
	issues := 0
	for _, s := range servers {
		for _, is := range s.Issues {
			if is.Level != "info" {
				issues++
			}
		}
	}
	for _, g := range global {
		if g.Level != "info" {
			issues++
		}
	}
	if global == nil {
		global = []healthIssue{}
	}
	return servers, global, issues, complete
}

// noServerLister is the stream engine's list of channels without a server.
type noServerLister interface {
	NoServerChannels() []int64
}
