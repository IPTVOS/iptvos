package xuiimport

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The 2.0 fields of a live stream (#53): what moves to a channel setting
// here and what has no counterpart and is listed per channel in the report.
//
// Counterparts:
//   - streams_options user_agent, http_referer, cookie, headers: the channel's
//     user agent, referer and more request headers (streams.source_headers),
//     sent by the stream servers to the sources on the main source's host; checked by the
//     stream engine's rule.
//   - auto_restart: the channel's restart schedule (daily or weekly).
//   - tv_archive_duration / tv_archive_server_id: catch-up days (at most
//     MaxArchiveDays) and the catch-up server, when it is mapped.
//   - streams_servers.parent_id: the server tree, which becomes the channel's
//     stream server list (source mode, is_source, parent pins) for the XUI
//     servers mapped to stream servers (store.XUIServerTree, xuiimport_servers.go).
//   - tv_archive_server_id: also the channel's timeshift server there.
//
//   - llod (2, 3), fps_restart / fps_threshold, custom_sid: the channel's
//     settings of plan §8 (store.ChannelOptions, #102): LLOD v2 / v3,
//     restart on FPS drop and its threshold (50–100 %), Custom Channel SID.
//
// No counterpart (yet), listed in the report: another LLOD version, a
// threshold outside 50–100 % (moved to the nearest end), a custom service
// id longer than 64 characters, Minute Delay (delay_minutes), a proxy,
// other FFmpeg options, custom FFmpeg, transcoding, custom map, external
// push, RTMP output.

// Codes of values without a counterpart (XUIReportItem.What; the analysis
// notes them as "live.<code>").
const (
	codeLLOD           = "llod"
	codeMinuteDelay    = "minute_delay"
	codeFPSRestart     = "fps_restart"
	codeCustomSID      = "custom_sid"
	codeProxy          = "proxy"
	codeHeaderRejected = "header_rejected"
	codeRestartUnread  = "auto_restart_unread"
	codeOption         = "option"
	codeCustomFFmpeg   = "custom_ffmpeg"
	codeTranscode      = "transcode"
	codeUnsupported    = "unsupported_settings"
	codeArchiveCapped  = "archive_capped"
	codeArchiveServer  = "archive_server"
)

// field is one value without a counterpart: its code and what it was.
type field struct{ code, detail string }

// liveSettings is what of a stream's settings moves, and what does not.
type liveSettings struct {
	UA, Referer string
	Headers     map[string]string
	Restart     store.RestartSchedule
	Options     store.ChannelOptions // plan §8 (#102): the defaults with what XUI had
	Unmapped    []field
}

// streamOptions groups streams_options by stream: argument key → value.
func streamOptions(p *Panel) map[int]map[string]string {
	out := map[int]map[string]string{}
	for _, o := range p.Options {
		if out[o.StreamID] == nil {
			out[o.StreamID] = map[string]string{}
		}
		out[o.StreamID][o.Key] = o.Value
	}
	return out
}

// settingsOf reads the settings of a live stream with its options.
func settingsOf(s *Stream, opts map[string]string) liveSettings {
	var ls liveSettings
	miss := func(code, detail string) { ls.Unmapped = append(ls.Unmapped, field{code, detail}) }
	clean := func(v string) bool {
		return (source.Spec{URL: "http://source.invalid/", UserAgent: v}).Validate() == nil
	}

	keys := make([]string, 0, len(opts))
	for k := range opts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var headers []string // "Name: value" from the headers option, then the cookie
	for _, k := range keys {
		v := strings.TrimSpace(opts[k])
		if v == "" {
			continue
		}
		switch k {
		case "user_agent":
			if clean(v) && len(v) <= 512 {
				ls.UA = v
			} else {
				miss(codeHeaderRejected, "User-Agent")
			}
		case "http_referer":
			if clean(v) && len(v) <= 512 {
				ls.Referer = v
			} else {
				miss(codeHeaderRejected, "Referer")
			}
		case "proxy":
			miss(codeProxy, proxyHost(v))
		case "headers":
			headers = append(headers, headerLines(v)...)
		case "cookie":
			headers = append(headers, "Cookie: "+v)
		default:
			miss(codeOption, k)
		}
	}
	for _, h := range headers {
		name, value, ok := strings.Cut(h, ":")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		switch {
		case !ok || name == "":
			miss(codeHeaderRejected, headerLabel(h)) // never the line itself: it may hold a token
			continue
		case strings.EqualFold(name, "User-Agent") && ls.UA == "" && clean(value) && len(value) <= 512:
			ls.UA = value
			continue
		case strings.EqualFold(name, "Referer") && ls.Referer == "" && clean(value) && len(value) <= 512:
			ls.Referer = value
			continue
		}
		if !store.SourceHeaderAllowed(name, value) || len(ls.Headers) >= store.MaxSourceHeaders {
			miss(codeHeaderRejected, truncate(name, 64))
			continue
		}
		if ls.Headers == nil {
			ls.Headers = map[string]string{}
		}
		name = http.CanonicalHeaderKey(name)
		if old, ok := ls.Headers[name]; ok {
			if name != "Cookie" { // the first one stays; the other is listed
				miss(codeHeaderRejected, name)
				continue
			}
			value = old + "; " + value // the cookie option and a Cookie header line: both cookies
			if !store.SourceHeaderAllowed(name, value) {
				miss(codeHeaderRejected, name)
				continue
			}
		}
		ls.Headers[name] = value
	}

	if r, ok := restartOf(s.AutoRestart); ok {
		ls.Restart = r
	} else {
		miss(codeRestartUnread, truncate(s.AutoRestart, 100))
	}
	ls.Options = store.DefaultChannelOptions()
	switch s.LLOD {
	case 0:
	case 2, 3:
		ls.Options.LLOD = "v" + strconv.Itoa(s.LLOD)
	default:
		miss(codeLLOD, "v"+strconv.Itoa(s.LLOD))
	}
	if s.DelayMinutes > 0 {
		d := strconv.Itoa(s.DelayMinutes) + " min"
		if s.ArchiveDays <= 0 {
			d += ", no catch-up"
		}
		miss(codeMinuteDelay, d)
	}
	// XUI's restart on FPS drop as it was (off is off here too); its threshold only with it
	ls.Options.FPSRestart = s.FPSRestart
	if s.FPSRestart && s.FPSThreshold > 0 {
		th := min(max(s.FPSThreshold, 50), 100)
		if th != s.FPSThreshold {
			miss(codeFPSRestart, strconv.Itoa(s.FPSThreshold)+"% → "+strconv.Itoa(th)+"%")
		}
		ls.Options.FPSThreshold = th
	}
	if sid := strings.TrimSpace(s.CustomSID); sid != "" {
		o := ls.Options
		o.CustomSID = sid
		if o.Clean() == nil {
			ls.Options = o
		} else {
			miss(codeCustomSID, truncate(sid, 64))
		}
	}
	if s.CustomFFmpeg != "" {
		miss(codeCustomFFmpeg, "")
	}
	if s.Transcode || s.TranscodeID > 0 {
		miss(codeTranscode, strconv.Itoa(s.TranscodeID))
	}
	for _, u := range []struct {
		on   bool
		what string
	}{
		{s.CustomMap != "", "custom_map"},
		{s.ExternalPush != "" && s.ExternalPush != "[]" && s.ExternalPush != "{}", "external_push"},
		{s.RTMPOutput, "rtmp_output"},
	} {
		if u.on {
			miss(codeUnsupported, u.what)
		}
	}
	if s.ArchiveDays > MaxArchiveDays {
		miss(codeArchiveCapped, strconv.Itoa(s.ArchiveDays)+" → "+strconv.Itoa(MaxArchiveDays)+" days")
	}
	return ls
}

// headerLines splits XUI's headers option into lines: real line breaks or
// the escaped ones FFmpeg's -headers takes.
func headerLines(v string) []string {
	v = strings.NewReplacer(`\r\n`, "\n", `\n`, "\n", "\r\n", "\n", "\r", "\n").Replace(v)
	var out []string
	for _, l := range strings.Split(v, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// proxyHost is a proxy's scheme://host:port, never its credentials.
func proxyHost(v string) string {
	if u, err := url.Parse(v); err == nil && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	if u, err := url.Parse("http://" + v); err == nil && u.Host != "" {
		return u.Host
	}
	return "set"
}

// headerLabel names a header line that is no "Name: value" by its first
// word only (the rest may be a secret).
func headerLabel(line string) string {
	w, _, _ := strings.Cut(strings.TrimSpace(line), " ")
	return truncate(w, 32)
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

var clockRe = regexp.MustCompile(`^(\d{1,2})(?::(\d{2}))?$`)

// clock reads "6", "06", "06:30" (or a number) as HH:MM.
func clock(v any) (string, bool) {
	var s string
	switch x := v.(type) {
	case string:
		s = strings.TrimSpace(x)
	case float64:
		s = strconv.Itoa(int(x))
	default:
		return "", false
	}
	m := clockRe.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	h, _ := strconv.Atoi(m[1])
	mi := 0
	if m[2] != "" {
		mi, _ = strconv.Atoi(m[2])
	}
	if h > 23 || mi > 59 {
		return "", false
	}
	return pad2(h) + ":" + pad2(mi), true
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

var weekdays = map[string]int{"monday": 1, "tuesday": 2, "wednesday": 3, "thursday": 4, "friday": 5, "saturday": 6, "sunday": 7,
	"mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6, "sun": 7}

// restartOf reads XUI's auto-restart value as a restart schedule. The
// backup stores a time ("06:00", "6"), a list with one time, or an object
// with the time ("at" or "time") and the weekdays ("days": names or
// 1–7). Empty: no restart (ok, Mode ""). Anything else: not ok, the report
// lists it.
func restartOf(raw string) (store.RestartSchedule, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" || raw == "{}" || raw == "0" {
		return store.RestartSchedule{}, true
	}
	daily := func(at string) store.RestartSchedule { return store.RestartSchedule{Mode: "daily", Time: at} }
	if at, ok := clock(raw); ok {
		return daily(at), true
	}
	var list []any
	if json.Unmarshal([]byte(raw), &list) == nil {
		if len(list) == 1 {
			if at, ok := clock(list[0]); ok {
				return daily(at), true
			}
		}
		return store.RestartSchedule{}, false
	}
	var obj map[string]any
	if json.Unmarshal([]byte(raw), &obj) != nil {
		return store.RestartSchedule{}, false
	}
	var at string
	ok := false
	for _, k := range []string{"at", "time"} {
		if v, has := obj[k]; has {
			at, ok = clock(v)
			break
		}
	}
	if !ok {
		return store.RestartSchedule{}, false
	}
	days := map[int]bool{}
	if raw, has := obj["days"]; has {
		list, isList := raw.([]any)
		if !isList {
			return store.RestartSchedule{}, false
		}
		for _, d := range list {
			n := 0
			switch x := d.(type) {
			case string:
				if v, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
					n = v
				} else {
					n = weekdays[strings.ToLower(strings.TrimSpace(x))]
				}
			case float64:
				n = int(x)
			}
			if n < 1 || n > 7 {
				return store.RestartSchedule{}, false
			}
			days[n] = true
		}
	}
	if len(days) == 0 || len(days) == 7 {
		return daily(at), true
	}
	r := store.RestartSchedule{Mode: "weekly", Time: at}
	for d := range days {
		r.Days = append(r.Days, d)
	}
	sort.Ints(r.Days)
	return r, true
}

// serverTree builds the server tree of a stream from its streams_servers
// rows (nil without rows), with the IPTV OS server (mapped) and the stream
// server (engine) of each. Servers are ordered by level, the main server first among those
// pulling from the source, then by the order of their parent and their id.
func serverTree(xuiID int, rows []StreamServer, servers map[int]Server, engine map[int]int) *store.XUIServerTree {
	if len(rows) == 0 {
		return nil
	}
	parent := map[int]int{}
	var ids []int
	for _, r := range rows {
		if _, dup := parent[r.ServerID]; dup {
			continue
		}
		parent[r.ServerID] = r.ParentID
		ids = append(ids, r.ServerID)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := servers[ids[i]], servers[ids[j]]
		if a.Main != b.Main {
			return a.Main
		}
		return ids[i] < ids[j]
	})
	t := &store.XUIServerTree{XUIID: int64(xuiID)}
	placed := map[int]bool{}
	add := func(id, level int) {
		name := servers[id].Name
		if name == "" {
			name = "Server " + strconv.Itoa(id)
		}
		t.Servers = append(t.Servers, store.XUITreeServer{XUIServer: id, Name: name, Engine: engine[id], Parent: parent[id], Level: level})
		placed[id] = true
	}
	roots := 0
	for _, id := range ids {
		if parent[id] == 0 || parent[id] == id {
			parent[id] = 0 // pulling from itself is pulling from the source
			add(id, 1)
			roots++
		}
	}
	for level := 2; ; level++ {
		start := len(t.Servers)
		for i := 0; i < start; i++ {
			if t.Servers[i].Level != level-1 {
				continue
			}
			for _, id := range ids {
				if !placed[id] && parent[id] == t.Servers[i].XUIServer {
					add(id, level)
				}
			}
		}
		if len(t.Servers) == start {
			break
		}
	}
	for _, id := range ids { // a parent that does not carry the stream, or a loop
		if !placed[id] {
			add(id, 0)
		}
	}
	t.SourceMode = "single"
	if roots > 1 {
		t.SourceMode = "multi"
	}
	return t
}

// trivialTree: one server pulling from the source, nothing a server list adds.
func trivialTree(t *store.XUIServerTree) bool {
	return t == nil || len(t.Servers) == 1 && t.Servers[0].Level == 1
}
