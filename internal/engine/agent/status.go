package agent

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// SourceView is one source as the status page shows it: the address without
// its path or credentials (a provider's user name and password often sit in
// the path).
type SourceView struct {
	Address     string `json:"address"`
	Active      bool   `json:"active"`
	BreakerOpen bool   `json:"breaker_open"`
	LastError   string `json:"last_error,omitempty"`
}

// ChannelView is one channel on the status page.
type ChannelView struct {
	ID            string       `json:"id"`
	Running       bool         `json:"running"`
	Viewers       int          `json:"viewers"`
	UptimeSeconds float64      `json:"uptime_seconds"`
	BufferBytes   int          `json:"buffer_bytes"`
	InBytes       uint64       `json:"in_bytes"`
	OutBytes      uint64       `json:"out_bytes"`
	Starts        uint64       `json:"starts"`
	Failures      uint64       `json:"source_failures"`
	Stalls        uint64       `json:"stalls"`
	Switches      uint64       `json:"source_switches"`
	Joints        uint64       `json:"joints"`
	Keyframes     uint64       `json:"keyframes"`
	LastFailure   string       `json:"last_failure,omitempty"`
	LastFailedAt  *time.Time   `json:"last_failed_at,omitempty"`
	Quarantined   bool         `json:"quarantined,omitempty"` // TLS sources on a worker of their own
	WorkerPIDs    []int        `json:"worker_pids,omitempty"` // worker processes reading its sources
	Sources       []SourceView `json:"sources"`
	HLS           *HLSView     `json:"hls,omitempty"`

	// Input: what was wrong with the playing source's packets in the last
	// minute (nil: nothing); Main is told from three errored seconds on.
	Input *uplink.ChannelInput `json:"input,omitempty"`
	// InputServer: most channels have such input at once, so it is rather
	// this server (its load, its network) than the sources.
	InputServer bool `json:"input_server,omitempty"`
}

// HLSView is a channel's HLS output: present while it runs or has sessions.
type HLSView struct {
	Sessions       int     `json:"sessions"`
	Running        bool    `json:"running"`
	SegmentSeconds float64 `json:"segment_seconds"` // mean of the source segments in the playlist
	TargetDuration int     `json:"target_duration"`
	Slate          bool    `json:"slate"`
	SlateSegments  uint64  `json:"slate_segments"`
	MediaSequence  uint64  `json:"media_sequence"`
}

// StatusView is the whole agent.
type StatusView struct {
	Time            time.Time     `json:"time"`
	UptimeSeconds   float64       `json:"uptime_seconds"`
	ChannelsRunning int           `json:"channels_running"`
	Viewers         int64         `json:"viewers"`
	BufferBytes     int           `json:"buffer_bytes"`
	Refused         uint64        `json:"admission_refused"`
	Channels        []ChannelView `json:"channels"`
	Workers         []WorkerView  `json:"workers,omitempty"`
	Link            *LinkView     `json:"link,omitempty"` // LB mode only
	Recording       *RecordView   `json:"recording,omitempty"`
	Draining        bool          `json:"draining,omitempty"` // no new viewers (drain.go)
	// Previous is the process from before the last update while it still serves
	// viewers (kept.go); they are among Viewers
	Previous *KeptView `json:"previous_process,omitempty"`
	// WorkersFollow: a worker program that is installed anew gets the sources
	// by itself (workers.go): an update needs no drain and no second restart
	WorkersFollow bool `json:"workers_follow"`
}

// WorkerView is one worker process that reads TLS sources.
type WorkerView struct {
	ID        string   `json:"id"`
	PID       int      `json:"pid"`
	Sessions  int      `json:"sessions"`
	Adopted   int      `json:"adopted"` // left by the last agent, not taken over yet
	Dedicated string   `json:"dedicated,omitempty"`
	Outdated  bool     `json:"outdated,omitempty"` // from before an update: it gets no new source (workers.go)
	Channels  []string `json:"channels"`
}

// sourceAddress keeps the scheme and host of a source URL.
func sourceAddress(raw string) string {
	u, err := url.Parse(raw)
	if err == nil && u.Scheme == "playout" {
		return "playout: (files)"
	}
	if p := source.IngestProto(raw); p != "" {
		return "own encoder (" + p + ")"
	}
	if err != nil || u.Host == "" {
		return "(invalid)"
	}
	return u.Scheme + "://" + u.Host
}

// Status collects the agent's state.
func (a *Agent) Status() StatusView {
	a.mu.Lock()
	ids := make([]string, 0, len(a.tab().configs))
	for id := range a.tab().configs {
		ids = append(ids, id)
	}
	running := make(map[string]*channel.Channel, len(a.running))
	for id, c := range a.running {
		running[id] = c
	}
	a.mu.Unlock()
	sort.Strings(ids)
	now := time.Now()
	v := StatusView{Time: now, UptimeSeconds: now.Sub(a.started).Seconds(), Viewers: a.viewers.Load(), Refused: a.refused.Load()}
	v.Draining = a.drain.on.Load()
	v.Previous = a.Older()
	v.WorkersFollow = true
	if a.lb != nil {
		v.Link = a.lb.view()
	}
	v.Recording = a.recordView()
	pids := map[string][]int{}
	for _, w := range a.Workers() {
		v.Workers = append(v.Workers, WorkerView{ID: w.ID, PID: w.PID, Sessions: w.Sessions, Adopted: w.Adopted,
			Dedicated: w.Dedicated, Outdated: w.Outdated, Channels: w.Channels})
		for _, ch := range w.Channels {
			pids[ch] = append(pids[ch], w.PID)
		}
	}
	for _, id := range ids {
		cfg := a.tab().configs[id]
		cv := ChannelView{ID: id, OutBytes: a.tab().bytesOut[id].Load(), Starts: a.tab().starts[id].Load()}
		var st channel.Status
		if c := running[id]; c != nil {
			st = c.Status()
		}
		if st.Running {
			v.ChannelsRunning++
			v.BufferBytes += st.BufferBytes
			cv.Running = true
			cv.UptimeSeconds = now.Sub(st.Since).Seconds()
		}
		cv.Viewers, cv.BufferBytes, cv.InBytes = st.Viewers, st.BufferBytes, st.BytesIn
		cv.Failures, cv.Stalls, cv.Switches, cv.Joints, cv.Keyframes = st.Failures, st.Stalls, st.Switches, st.Joints, st.Keyframes
		cv.LastFailure = st.LastFailure
		cv.Quarantined, cv.WorkerPIDs = st.Quarantined || a.pool.Quarantined(id), pids[id]
		if in := st.Input; in.Seconds > 0 {
			cv.Input, cv.InputServer = inputOf(in), in.Server
		}
		if !st.LastFailedAt.IsZero() {
			t := st.LastFailedAt
			cv.LastFailedAt = &t
		}
		for i, src := range cfg.Sources {
			sv := SourceView{Address: sourceAddress(src.URL), Active: st.Running && st.ActiveSource == i}
			if i < len(st.SourceErrors) {
				sv.LastError, sv.BreakerOpen = st.SourceErrors[i], st.BreakerOpen[i]
			}
			cv.Sources = append(cv.Sources, sv)
		}
		if hs, n, on := a.hls.status(id); on || n > 0 {
			cv.HLS = &HLSView{Sessions: n, Running: on, SegmentSeconds: hs.SegmentSeconds, TargetDuration: hs.TargetDuration,
				Slate: hs.Slate, SlateSegments: hs.SlateSegments, MediaSequence: hs.MediaSequence}
		}
		v.Channels = append(v.Channels, cv)
	}
	return v
}

func (a *Agent) serveStatusJSON(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(a.Status())
}

func (a *Agent) serveStatusPage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = statusPage.Execute(w, a.Status())
}

func duration(sec float64) string {
	d := time.Duration(sec) * time.Second
	if d <= 0 {
		return "–"
	}
	return d.Round(time.Second).String()
}

func mb(b int) string { return fmt.Sprintf("%.1f MB", float64(b)/(1<<20)) }

// size writes bytes in MB or GB.
func size(b int64) string {
	if b >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	}
	return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
}

// diskClass is the CSS class of a recording disk level.
func diskClass(level string) string {
	switch level {
	case "ok":
		return "on"
	case "warn", "prune":
		return "warn"
	}
	return "bad"
}

// recClass is the CSS class of a recorder state.
func recClass(state string) string {
	switch {
	case state == "recording":
		return "on"
	case state == "elsewhere", state == "starting", state == "stopped":
		return "off"
	}
	return "bad"
}

// utc writes a unix ms time.
func utc(ms int64) string {
	if ms == 0 {
		return "–"
	}
	return time.UnixMilli(ms).UTC().Format("2006-01-02 15:04 UTC")
}

var statusPage = template.Must(template.New("status").Funcs(template.FuncMap{
	"dur": duration, "mb": mb, "ago": func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return time.Since(*t).Round(time.Second).String() + " ago"
	},
	"since": func(t time.Time) string { return time.Since(t).Round(time.Second).String() },
	"size":  size, "usize": func(b uint64) string { return size(int64(b)) }, "diskClass": diskClass, "recClass": recClass,
	"utc": utc, "spanms": func(first, last int64) string { return duration(float64(last-first) / 1000) },
	"days": func(ms int64) string {
		if ms <= 0 {
			return "until disk pressure"
		}
		return duration(float64(ms) / 1000)
	},
}).Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta http-equiv="refresh" content="5"><title>Stream agent</title>
<style>
:root{--bg:#fff;--fg:#1d2430;--mute:#6a7383;--line:#e3e7ee;--ok:#1f8a4c;--bad:#c2372f;--warn:#b7791f}
@media (prefers-color-scheme:dark){:root{--bg:#12161d;--fg:#e6e9ef;--mute:#98a1b0;--line:#283040;--ok:#4cc382;--bad:#ef6a62;--warn:#e3b04b}}
body{margin:0;padding:16px;background:var(--bg);color:var(--fg);font:14px/1.45 system-ui,sans-serif}
h1{font-size:18px;margin:0 0 4px}.mute{color:var(--mute)}
.tiles{display:flex;flex-wrap:wrap;gap:12px;margin:12px 0 16px}.tile{border:1px solid var(--line);border-radius:8px;padding:8px 12px;min-width:120px}
.tile b{display:block;font-size:20px}
table{border-collapse:collapse;width:100%}th,td{text-align:left;padding:6px 8px;border-bottom:1px solid var(--line);vertical-align:top}
th{font-weight:600;color:var(--mute);font-size:12px;text-transform:uppercase}
.on{color:var(--ok)}.off{color:var(--mute)}.bad{color:var(--bad)}.warn{color:var(--warn)}
.src{white-space:nowrap}.wrap{overflow-x:auto}
</style></head><body>
<h1>Stream agent</h1><div class="mute">up {{dur .UptimeSeconds}} · refreshes every 5 s · <a href="status.json">JSON</a> · <a href="metrics">metrics</a></div>
<div class="tiles">
<div class="tile"><span class="mute">Channels running</span><b>{{.ChannelsRunning}}</b></div>
<div class="tile"><span class="mute">Viewers</span><b>{{.Viewers}}</b></div>
<div class="tile"><span class="mute">Buffers</span><b>{{mb .BufferBytes}}</b></div>
<div class="tile"><span class="mute">Refused by admission</span><b>{{.Refused}}</b></div>
<div class="tile"><span class="mute">Worker processes</span><b>{{len .Workers}}</b></div>
{{with .Previous}}<div class="tile"><span class="mute">Old process after the update</span><b>{{.Viewers}} viewers</b><span class="mute">pid {{.PID}} · ends {{.Until.Format "15:04"}} at the latest</span></div>{{end}}
</div>
{{with .Link}}<h2 style="font-size:15px;margin:0 0 6px">Main</h2><div class="tiles">
<div class="tile"><span class="mute">LB {{.LB}}</span><b class="{{if eq .State "connected"}}on{{else}}bad{{end}}">{{.State}}</b>{{if .AwaySince}}<span class="mute">since {{ago .AwaySince}}</span>{{end}}</div>
<div class="tile"><span class="mute">Admission</span><b style="font-size:14px">{{.Decision}}</b></div>
<div class="tile"><span class="mute">Bridge without Main</span><b>{{dur .BridgeSeconds}}</b></div>
<div class="tile"><span class="mute">Sessions</span><b>{{.Sessions}}</b></div>
<div class="tile"><span class="mute">Play certificate</span><b style="font-size:14px">{{if .CertNotAfter}}until {{.CertNotAfter.Format "2006-01-02"}}{{else}}<span class="bad">none</span>{{end}}</b></div>
</div>{{end}}
<div class="wrap"><table>
<tr><th>Channel</th><th>State</th><th>Viewers</th><th>Uptime</th><th>Sources</th><th>Failures</th><th>Joints</th><th>Buffer</th><th>HLS</th><th>Last failure</th></tr>
{{range .Channels}}<tr>
<td>{{.ID}}</td>
<td>{{if .Running}}<span class="on">running</span>{{else}}<span class="off">stopped</span>{{end}}{{if .Quarantined}} <span class="warn">quarantined</span>{{end}}{{with .Input}} <span class="warn" title="{{.Lost}} packets missing, {{.Dropped}} dropped, {{.Flagged}} marked broken by the source, {{.Realigned}} realignments">input errors in {{.Seconds}} of 60 s</span>{{end}}{{if .InputServer}} <span class="warn">on most channels at once: check this server</span>{{end}}{{range .WorkerPIDs}} <span class="mute">worker {{.}}</span>{{end}}</td>
<td>{{.Viewers}}</td><td>{{dur .UptimeSeconds}}</td>
<td>{{range $i, $s := .Sources}}<div class="src">{{if $s.Active}}<span class="on">▶</span>{{else if $s.BreakerOpen}}<span class="bad">⏸</span>{{else}}<span class="off">·</span>{{end}} {{$s.Address}}{{if $s.BreakerOpen}} <span class="bad">breaker</span>{{end}}{{if $s.LastError}} <span class="mute">{{$s.LastError}}</span>{{end}}</div>{{end}}</td>
<td>{{.Failures}}{{if .Stalls}} <span class="warn">({{.Stalls}} stalls)</span>{{end}}</td>
<td>{{.Joints}}</td><td>{{mb .BufferBytes}}</td>
<td>{{with .HLS}}{{.Sessions}} sessions{{if .Running}} · {{printf "%.1f" .SegmentSeconds}} s segments · target {{.TargetDuration}} s{{if .Slate}} <span class="warn">slate</span>{{end}}{{end}}{{else}}<span class="off">–</span>{{end}}</td>
<td>{{if .LastFailure}}<span class="bad">{{.LastFailure}}</span> <span class="mute">{{ago .LastFailedAt}}</span>{{end}}</td>
</tr>{{end}}
</table></div>
{{with .Recording}}<h2 style="font-size:15px;margin:16px 0 6px">Recording</h2><div class="tiles">
{{with .Disk}}<div class="tile"><span class="mute">Recording disk</span><b class="{{diskClass .Level}}">{{printf "%.0f" .UsedPct}} % used</b><span class="mute">{{.Level}} · {{usize .Free}} free · warn {{.WarnPct}} %, delete {{.PrunePct}} %, stop {{.StopPct}} %</span>{{if .Err}} <span class="bad">{{.Err}}</span>{{end}}</div>
<div class="tile"><span class="mute">Deleted</span><b>{{.Pruned}}</b><span class="mute">chunks for space · {{.Expired}} by age</span></div>{{else}}<div class="tile"><span class="mute">Recording disk</span><b class="bad">none</b><span class="mute">record.dir is not set</span></div>{{end}}
{{if .Node}}<div class="tile"><span class="mute">Node</span><b>{{.Node}}</b></div>{{end}}
</div>
<div class="wrap"><table>
<tr><th>Channel</th><th>Recorder</th><th>Catch-up</th><th>Archive</th><th>Size</th><th>Holes</th><th>Minute Delay</th><th>Catch-up requests</th></tr>
{{range .Channels}}<tr>
<td>{{.ID}}</td>
<td><span class="{{recClass .State}}">{{.State}}</span> <span class="mute">for {{since .Since}}</span></td>
<td>{{if .Here}}{{.TimeshiftDays}} days{{else}}<span class="off">recorded elsewhere</span>{{end}}</td>
<td>{{if .ArchiveFirstUTC}}{{dur .ArchiveSeconds}} <span class="mute">from {{.ArchiveFirstUTC.Format "2006-01-02 15:04"}} to {{.ArchiveLastUTC.Format "2006-01-02 15:04"}} UTC</span>{{else}}<span class="off">–</span>{{end}}</td>
<td>{{with .Archive}}{{size .Bytes}} <span class="mute">{{.Chunks}} chunks</span>{{else}}–{{end}}</td>
<td>{{if .HolesTotal}}<span class="warn">{{.HolesTotal}}</span> <span class="mute">{{dur .HoleSeconds}}</span>{{else}}0{{end}}</td>
<td>{{if .MinuteDelay}}{{.MinuteDelay}} min <span class="mute">fallback {{.DelayFallback}} · {{.DelayViewers}} viewers{{if .DelayFallbacks}} · <span class="warn">{{.DelayFallbacks}} fallbacks</span>{{end}}</span>{{else}}<span class="off">–</span>{{end}}</td>
<td>{{.Timeshifts}}</td>
</tr>{{end}}
{{range .Kept}}<tr>
<td>{{.ID}}</td>
<td><span class="off">not recorded here</span> <span class="mute">kept: served until it expires</span></td>
<td><span class="mute">kept {{days .RetentionMs}}</span></td>
<td>{{if .Chunks}}{{spanms .First .Last}} <span class="mute">from {{utc .First}} to {{utc .Last}}</span>{{else}}<span class="off">–</span>{{end}}</td>
<td>{{size .Bytes}} <span class="mute">{{.Chunks}} chunks</span></td>
<td>{{len .Holes}}</td><td><span class="off">–</span></td><td><span class="off">–</span></td>
</tr>{{end}}
</table></div>{{end}}
</body></html>
`))
