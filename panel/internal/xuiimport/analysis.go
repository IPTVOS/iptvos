package xuiimport

import (
	"encoding/base64"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Analysis is what a backup holds and how much of it the importer can move,
// before anything is written. Notes are codes the panel translates.
type Analysis struct {
	Schema   string       `json:"schema"`
	Version  string       `json:"version"` // XUI version of the main server ("" unknown)
	Sections []Section    `json:"sections"`
	Other    []TableInfo  `json:"other"`   // tables with rows the importer does not move
	Servers  []ServerInfo `json:"servers"` // XUI servers, for the operator to map to IPTV OS servers
	// Live channels that move, by how XUI starts them (always on: on a server with on-demand off).
	LiveAlwaysOn int `json:"live_always_on"`
	LiveOnDemand int `json:"live_on_demand"`
}

// ServerInfo is an XUI server and how many live channels run on it.
type ServerInfo struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Main     bool   `json:"main"`
	Channels int    `json:"channels"`
	AlwaysOn int    `json:"always_on"` // of them, always on on this server
}

// Section is one part of the migration (channels, lines …).
type Section struct {
	Key     string `json:"key"`
	Total   int    `json:"total"`
	Ready   int    `json:"ready"`   // moves as it is
	Partial int    `json:"partial"` // moves, something is left out (see notes)
	Skipped int    `json:"skipped"` // does not move (see notes)
	Notes   []Note `json:"notes"`
}

// Note is a finding: its code and how many records it concerns.
type Note struct {
	Code   string  `json:"code"`
	Count  int     `json:"count"`
	Amount float64 `json:"amount,omitempty"` // a sum, where the code says so (credits)
	Level  string  `json:"level"`            // info, partial, skipped
	// Names of the records (their first maxNoteNames), where the operator has
	// to do something about each one.
	Names []string `json:"names,omitempty"`
}

const maxNoteNames = 200

// Section keys, in the order the panel shows them.
const (
	SecCategories = "categories"
	SecProviders  = "providers"
	SecEPG        = "epg"
	SecLive       = "live"
	SecMovies     = "movies"
	SecSeries     = "series"
	SecBouquets   = "bouquets"
	SecPackages   = "packages"
	SecResellers  = "resellers"
	SecLines      = "lines"
	SecDevices    = "devices"
	SecServers    = "servers"
)

// MaxArchiveDays is the longest catch-up IPTV OS keeps (streams.archive_days).
const MaxArchiveDays = 30

// tables the importer reads or that only hold history: not listed under "other"
var historyTables = map[string]bool{
	"lines_activity": true, "lines_divergence": true, "lines_live": true, "lines_logs": true, "login_logs": true,
	"mag_claims": true, "mag_events": true, "mag_logs": true, "mysql_syslog": true, "panel_logs": true,
	"panel_stats": true, "queue": true, "servers_stats": true, "signals": true, "streams_errors": true,
	"streams_logs": true, "streams_stats": true, "syskill_log": true, "users_credits_logs": true, "users_logs": true,
	"watch_logs": true, "watch_refresh": true, "epg_data": true, "epg_channels": true, "epg_languages": true,
	"epg_api": true, "detect_restream_logs": true, "ondemand_check": true, "providers_streams": true,
	"output_devices": true, "output_formats": true, "streams_types": true, "enigma2_actions": true,
	"crontab": true, "hmac_keys": true,
}

// resellerNameRe is the account name rule of IPTV OS (admins.username).
var resellerNameRe = regexp.MustCompile(`^[a-zA-Z0-9_.-]{3,32}$`)

type tally struct {
	s     Section
	notes map[string]*Note
	order []string
}

func newTally(key string) *tally { return &tally{s: Section{Key: key}, notes: map[string]*Note{}} }

func (t *tally) note(code, level string, n int, amount float64) {
	if n == 0 && amount == 0 {
		return
	}
	x := t.notes[code]
	if x == nil {
		x = &Note{Code: code, Level: level}
		t.notes[code] = x
		t.order = append(t.order, code)
	}
	x.Count += n
	x.Amount += amount
}

// name adds a record's name to a note counted before.
func (t *tally) name(code, name string) {
	if x := t.notes[code]; x != nil && len(x.Names) < maxNoteNames {
		x.Names = append(x.Names, name)
	}
}

// record counts one record with the codes that apply to it: any skipped code
// skips it, else any partial code makes it partial; info codes only inform.
func (t *tally) record(codes ...[2]string) {
	t.s.Total++
	level := "ready"
	for _, c := range codes {
		t.note(c[0], c[1], 1, 0)
		if c[1] == "skipped" {
			level = "skipped"
		} else if c[1] == "partial" && level == "ready" {
			level = "partial"
		}
	}
	switch level {
	case "skipped":
		t.s.Skipped++
	case "partial":
		t.s.Partial++
	default:
		t.s.Ready++
	}
}

func (t *tally) done() Section {
	t.s.Notes = []Note{}
	for _, c := range t.order {
		t.s.Notes = append(t.s.Notes, *t.notes[c])
	}
	return t.s
}

func skip(code string) [2]string    { return [2]string{code, "skipped"} }
func partial(code string) [2]string { return [2]string{code, "partial"} }
func info(code string) [2]string    { return [2]string{code, "info"} }

// localSource: a file on an XUI server ("s:1:/home/…"), not a URL.
func localSource(src string) bool {
	return strings.HasPrefix(src, "s:") || strings.HasPrefix(src, "/")
}

// Analyze says what the importer would do with p. now is the time expiry is measured against (unix).
func Analyze(p *Panel, now int64) Analysis {
	a := Analysis{Schema: p.Schema}
	for _, s := range p.Servers {
		if s.Main && s.Version != "" {
			a.Version = s.Version
		}
	}
	streams := make(map[int]*Stream, len(p.Streams))
	for i := range p.Streams {
		streams[p.Streams[i].ID] = &p.Streams[i]
	}

	// categories
	{
		t := newTally(SecCategories)
		seen := map[string]bool{}
		for _, c := range p.Categories {
			var codes [][2]string
			typ := categoryType(c.Type)
			if typ == "" {
				codes = append(codes, skip("categories.unknown_type"))
			}
			if c.ParentID > 0 {
				codes = append(codes, partial("categories.flattened"))
			}
			k := typ + "\x00" + strings.ToLower(c.Name)
			if typ != "" && seen[k] {
				codes = append(codes, info("categories.merged"))
			}
			seen[k] = true
			t.record(codes...)
		}
		a.Sections = append(a.Sections, t.done())
	}

	// providers
	{
		t := newTally(SecProviders)
		for _, pr := range p.Providers {
			if pr.Host == "" || pr.Username == "" {
				t.record(skip("providers.incomplete"))
				continue
			}
			codes := [][2]string{info("providers.limit")}
			if !pr.Enabled {
				codes = append(codes, info("providers.disabled"))
			}
			t.record(codes...)
		}
		a.Sections = append(a.Sections, t.done())
	}

	// EPG sources
	{
		t := newTally(SecEPG)
		for _, e := range p.EPGs {
			if !strings.HasPrefix(e.URL, "http://") && !strings.HasPrefix(e.URL, "https://") {
				t.record(skip("epg.not_url"))
				continue
			}
			t.record()
		}
		a.Sections = append(a.Sections, t.done())
	}

	// options and servers per stream
	opts := streamOptions(p)
	xuiServers := map[int]Server{}
	for _, sv := range p.Servers {
		xuiServers[sv.ID] = sv
	}
	rowsOf := map[int][]StreamServer{}
	for _, ss := range p.StreamServers {
		rowsOf[ss.StreamID] = append(rowsOf[ss.StreamID], ss)
	}

	// live channels, radio, created channels
	{
		t := newTally(SecLive)
		for _, s := range p.Streams {
			if s.Type != TypeLive && s.Type != TypeRadio && s.Type != TypeCreated {
				continue
			}
			if s.Type == TypeCreated {
				t.record(skip("live.created_channel"))
				continue
			}
			valid := 0
			for _, src := range s.Sources {
				if store.ValidSourceURL(src) {
					valid++
				}
			}
			if valid == 0 {
				t.record(skip("live.no_source"))
				continue
			}
			var codes [][2]string
			if valid < len(s.Sources) {
				codes = append(codes, partial("live.bad_sources"))
			}
			if s.Type == TypeRadio {
				codes = append(codes, info("live.radio"))
			}
			if s.DirectSource {
				codes = append(codes, info("live.direct"))
			}
			if valid > 1 {
				codes = append(codes, info("live.backup_sources"))
			}
			ls := settingsOf(&s, opts[s.ID])
			seen := map[string]bool{}
			for _, f := range ls.Unmapped {
				code := "live." + f.code
				if f.code == codeOption {
					code = "live.options"
				}
				if !seen[code] {
					seen[code] = true
					codes = append(codes, partial(code))
				}
			}
			if ls.Restart.Mode != "" {
				codes = append(codes, info("live.auto_restart"))
			}
			if !ls.Options.Equal(store.DefaultChannelOptions()) {
				codes = append(codes, info("live.channel_settings"))
			}
			if len(ls.Headers) > 0 {
				codes = append(codes, info("live.headers"))
			}
			if tr := serverTree(s.ID, rowsOf[s.ID], xuiServers, nil); !trivialTree(tr) {
				codes = append(codes, info("live.server_tree"))
				odd := false
				for _, sv := range tr.Servers {
					odd = odd || sv.Level == 0 || sv.Level > MaxTreeLevels
				}
				if odd {
					codes = append(codes, partial("live.server_tree_unresolved"))
				}
			}
			t.record(codes...)
		}
		a.Sections = append(a.Sections, t.done())
	}

	folders := map[string]int{} // watch folders per section
	for _, wf := range p.WatchFolders {
		if wf.Type == "series" {
			folders[SecSeries]++
		} else {
			folders[SecMovies]++
		}
	}

	// movies
	{
		t := newTally(SecMovies)
		t.note("movies.watch_folders", "skipped", folders[SecMovies], 0)
		for _, s := range p.Streams {
			if s.Type != TypeMovie {
				continue
			}
			if len(s.Sources) == 0 {
				t.record(skip("movies.no_source"))
				continue
			}
			if localSource(s.Sources[0]) {
				t.record(skip("movies.local_file"))
				continue
			}
			if !store.ValidSourceURL(s.Sources[0]) {
				t.record(skip("movies.no_source"))
				continue
			}
			var codes [][2]string
			if s.Subtitles != "" && s.Subtitles != "[]" {
				codes = append(codes, partial("movies.subtitles"))
			}
			if len(s.CategoryIDs) > 1 {
				codes = append(codes, partial("movies.extra_categories"))
			}
			if !hasMetadata(s.Properties) {
				codes = append(codes, info("movies.no_metadata"))
			}
			t.record(codes...)
		}
		a.Sections = append(a.Sections, t.done())
	}

	// series
	{
		t := newTally(SecSeries)
		t.note("series.watch_folders", "skipped", folders[SecSeries], 0)
		bySeries := map[int][]Episode{}
		for _, e := range p.Episodes {
			bySeries[e.SeriesID] = append(bySeries[e.SeriesID], e)
		}
		missing, local := 0, 0
		for _, s := range p.Series {
			eps := bySeries[s.ID]
			ok := 0
			for _, e := range eps {
				st := streams[e.StreamID]
				switch {
				case st == nil || len(st.Sources) == 0:
					missing++
				case localSource(st.Sources[0]):
					local++
				case store.ValidSourceURL(st.Sources[0]):
					ok++
				default:
					missing++
				}
			}
			if ok == 0 {
				t.record(skip("series.no_episodes"))
				continue
			}
			var codes [][2]string
			if ok < len(eps) {
				codes = append(codes, partial("series.some_episodes"))
			}
			if len(s.CategoryIDs) > 1 {
				codes = append(codes, partial("series.extra_categories"))
			}
			t.record(codes...)
		}
		t.note("series.episodes", "info", len(p.Episodes), 0)
		t.note("series.episodes_local", "info", local, 0)
		t.note("series.episodes_missing", "info", missing, 0)
		a.Sections = append(a.Sections, t.done())
	}

	// bouquets: single titles move by their category (owner's decision of 8 Dec 2026)
	{
		t := newTally(SecBouquets)
		// titles that move, by their (first) category
		movieCat := map[int]int{}
		catTitles := map[int]int{}
		for _, s := range p.Streams {
			if s.Type == TypeMovie && len(s.CategoryIDs) > 0 && len(s.Sources) > 0 && store.ValidSourceURL(s.Sources[0]) {
				movieCat[s.ID] = s.CategoryIDs[0]
				catTitles[s.CategoryIDs[0]]++
			}
		}
		movable := map[int]bool{}
		for _, e := range p.Episodes {
			if st := streams[e.StreamID]; st != nil && len(st.Sources) > 0 && store.ValidSourceURL(st.Sources[0]) {
				movable[e.SeriesID] = true
			}
		}
		seriesCat := map[int]int{}
		for _, s := range p.Series {
			if len(s.CategoryIDs) > 0 && movable[s.ID] {
				seriesCat[s.ID] = s.CategoryIDs[0]
				catTitles[s.CategoryIDs[0]]++
			}
		}
		for _, b := range p.Bouquets {
			in := map[int]int{} // distinct titles of the bouquet per category
			seen := map[[2]int]bool{}
			for _, id := range b.Movies {
				if c, ok := movieCat[id]; ok && !seen[[2]int{TypeMovie, id}] {
					seen[[2]int{TypeMovie, id}] = true
					in[c]++
				}
			}
			for _, id := range b.Series {
				if c, ok := seriesCat[id]; ok && !seen[[2]int{TypeEpisode, id}] {
					seen[[2]int{TypeEpisode, id}] = true
					in[c]++
				}
			}
			extra := 0
			for c, n := range in {
				extra += catTitles[c] - n
			}
			var codes [][2]string
			if extra > 0 {
				codes = append(codes, partial("bouquets.titles_by_category"))
				t.note("bouquets.extra_titles", "info", extra, 0)
			}
			t.record(codes...)
		}
		a.Sections = append(a.Sections, t.done())
	}

	// packages
	{
		t := newTally(SecPackages)
		for _, pk := range p.Packages {
			if pk.Addon {
				t.record(skip("packages.addon"))
				continue
			}
			var codes [][2]string
			if pk.Trial {
				codes = append(codes, info("packages.trial"))
			}
			if !pk.Official && !pk.Trial {
				codes = append(codes, info("packages.unused"))
			}
			t.record(codes...)
		}
		a.Sections = append(a.Sections, t.done())
	}

	// resellers (admins do not move: the owner creates team accounts)
	groups := map[int]Group{}
	for _, g := range p.Groups {
		groups[g.ID] = g
	}
	members := map[int]Member{}
	for _, m := range p.Members {
		members[m.ID] = m
	}
	{
		t := newTally(SecResellers)
		emails := map[string]bool{}
		rg := map[int]bool{} // XUI's reseller groups; those of the resellers that move go along
		for id := range resellerGroups(p) {
			rg[id] = true
		}
		used := map[int]bool{}
		for _, m := range p.Members {
			g := groups[m.GroupID]
			if g.Admin {
				t.record(skip("resellers.admin"))
				continue
			}
			if !resellerNameRe.MatchString(m.Username) {
				t.record(skip("resellers.bad_username"))
				continue
			}
			codes := [][2]string{partial("resellers.password_reset")}
			email := strings.ToLower(strings.TrimSpace(m.Email))
			if !emailOK(email) {
				codes = append(codes, partial("resellers.no_email"))
			} else if emails[email] {
				codes = append(codes, partial("resellers.email_taken"))
			}
			emails[email] = true
			if !m.Enabled {
				codes = append(codes, info("resellers.disabled"))
			}
			if rg[m.GroupID] {
				used[m.GroupID] = true
			} else {
				codes = append(codes, info("resellers.preset_group"))
			}
			t.record(codes...)
			t.note("resellers.credits", "info", 0, credits(m.Credits).Float())
		}
		t.note("resellers.groups", "info", 0, float64(len(used)))
		a.Sections = append(a.Sections, t.done())
	}

	// lines
	magLines := map[int]bool{} // lines with a MAG device, whatever is_mag says
	for _, d := range p.MagDevices {
		magLines[d.LineID] = true
	}
	lineSkip, boxes := lineMoves(p)
	byID := map[int]Line{}
	for _, l := range p.Lines {
		byID[l.ID] = l
	}
	moving := map[int]bool{} // lines that move: their devices can
	{
		t := newTally(SecLines)
		for _, l := range p.Lines {
			if code, ok := lineSkip[l.ID]; ok {
				t.record(skip(code))
				continue
			}
			moving[l.ID] = true
			var codes [][2]string
			if l.ExpDate > 0 && l.ExpDate < now {
				codes = append(codes, info("lines.expired"))
			}
			if !l.Enabled || !l.AdminEnabled {
				codes = append(codes, info("lines.disabled"))
			}
			if l.Trial {
				codes = append(codes, info("lines.trial"))
			}
			if (l.MAG || magLines[l.ID]) && !l.Restreamer {
				codes = append(codes, info("lines.mag"))
			}
			if l.E2 {
				codes = append(codes, info("lines.enigma2"))
			}
			if l.Restreamer {
				codes = append(codes, info("lines.restreamer"))
			}
			if l.MemberID > 0 && !isReseller(members[l.MemberID], groups) {
				codes = append(codes, info("lines.owner_operator"))
			}
			if restrictsOutputs(l.AllowedOutputs) {
				codes = append(codes, partial("lines.allowed_outputs"))
			}
			if l.ForcedCountry != "" || l.ForceServerID > 0 || l.BypassUA {
				codes = append(codes, partial("lines.unsupported_settings"))
			}
			t.record(codes...)
			for _, c := range codes {
				if c[1] == "partial" {
					t.name(c[0], l.Username)
				}
			}
		}
		a.Sections = append(a.Sections, t.done())
	}

	// devices
	{
		t := newTally(SecDevices)
		lines := moving
		macs := map[string]bool{}
		for _, d := range p.MagDevices {
			mac := normMAC(d.MAC)
			switch {
			case mac == "":
				t.record(skip("devices.bad_mac"))
			case !lines[d.LineID]:
				t.record(skip("devices.no_line"))
			case macs[mac]:
				t.record(skip("devices.duplicate_mac"))
			case byID[d.LineID].Restreamer:
				t.record(skip("devices.restream"))
				t.name("devices.restream", byID[d.LineID].Username)
			case boxes[d.LineID].MAC != mac: // a MAG line is one box here
				t.record(skip("devices.extra_box"))
				t.name("devices.extra_box", byID[d.LineID].Username+" ("+mac+")")
			default:
				macs[mac] = true
				t.record(info("devices.mag"))
			}
		}
		for range p.E2Devices {
			t.record(skip("devices.enigma2"))
		}
		a.Sections = append(a.Sections, t.done())
	}

	// servers: mapped to IPTV OS servers, not moved
	{
		t := newTally(SecServers)
		// per server, the live channels that move, and those always on there
		moving := map[int]bool{}
		for _, ch := range Catalog(p, Options{}).Channels {
			moving[int(ch.XUIID)] = true
		}
		live := map[int]map[int]bool{} // server → channel → always on there
		for _, ss := range p.StreamServers {
			if moving[ss.StreamID] {
				if live[ss.ServerID] == nil {
					live[ss.ServerID] = map[int]bool{}
				}
				live[ss.ServerID][ss.StreamID] = live[ss.ServerID][ss.StreamID] || !ss.OnDemand
			}
		}
		alwaysOn := map[int]int{}
		for srv, chs := range live {
			for _, on := range chs {
				if on {
					alwaysOn[srv]++
				}
			}
		}
		a.Servers = []ServerInfo{}
		for _, s := range p.Servers {
			t.record(skip("servers.mapped"))
			name := s.Name
			if name == "" {
				name = "Server " + strconv.Itoa(s.ID)
			}
			a.Servers = append(a.Servers, ServerInfo{ID: s.ID, Name: name, Main: s.Main, Channels: len(live[s.ID]), AlwaysOn: alwaysOn[s.ID]})
		}
		a.Sections = append(a.Sections, t.done())
	}

	onDemand := onDemandStreams(p)
	for _, ch := range Catalog(p, Options{}).Channels {
		if onDemand[int(ch.XUIID)] {
			a.LiveOnDemand++
		} else {
			a.LiveAlwaysOn++
		}
	}

	read := map[string]bool{"users": true}
	for name := range spec {
		read[name] = true
	}
	for _, ti := range p.Tables {
		if ti.Rows > 0 && !read[ti.Name] && !historyTables[ti.Name] {
			a.Other = append(a.Other, ti)
		}
	}
	sort.Slice(a.Other, func(i, j int) bool { return a.Other[i].Name < a.Other[j].Name })
	if a.Other == nil {
		a.Other = []TableInfo{}
	}
	return a
}

// categoryType maps an XUI category type to the IPTV OS one ("" unknown).
func categoryType(t string) string {
	switch strings.ToLower(t) {
	case "live", "radio":
		return "live"
	case "movie":
		return "vod"
	case "series":
		return "series"
	}
	return ""
}

// hasMetadata: movie_properties carries more than XUI's bare {"type": …}.
func hasMetadata(props string) bool {
	props = strings.TrimSpace(props)
	if props == "" || props == "[]" || props == "{}" {
		return false
	}
	for _, k := range []string{`"tmdb_id"`, `"plot"`, `"description"`, `"movie_image"`} {
		if strings.Contains(props, k) {
			return true
		}
	}
	return false
}

func isReseller(m Member, groups map[int]Group) bool {
	if m.ID == 0 {
		return false
	}
	g := groups[m.GroupID]
	return !g.Admin
}

// anyOf: one of ids is in set.
func anyOf(ids []int, set map[int]bool) bool {
	for _, id := range ids {
		if set[id] {
			return true
		}
	}
	return false
}

// restrictsOutputs: XUI's outputs are 1 ts, 2 m3u8, 3 rtmp; IPTV OS offers
// ts and m3u8 to every line, so only a line without one of them is restricted.
func restrictsOutputs(outs []int) bool {
	if len(outs) == 0 {
		return false
	}
	has := map[int]bool{}
	for _, o := range outs {
		has[o] = true
	}
	return !has[1] || !has[2]
}

var macRe = regexp.MustCompile(`^[0-9A-F]{2}(:[0-9A-F]{2}){5}$`)

// normMAC: AA:BB:CC:DD:EE:FF, or "" if s is no MAC (XUI stores it upper case
// with colons, some versions base64-encoded).
func normMAC(orig string) string {
	s := strings.ToUpper(strings.TrimSpace(orig))
	if macRe.MatchString(s) {
		return s
	}
	if len(s) == 12 && !strings.ContainsAny(s, ":-") {
		var b strings.Builder
		for i := 0; i < 12; i += 2 {
			if i > 0 {
				b.WriteByte(':')
			}
			b.WriteString(s[i : i+2])
		}
		if macRe.MatchString(b.String()) {
			return b.String()
		}
	}
	if t := strings.ReplaceAll(s, "-", ":"); macRe.MatchString(t) {
		return t
	}
	if raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(orig)); err == nil && len(raw) <= 17 {
		if t := strings.ToUpper(string(raw)); macRe.MatchString(t) {
			return t
		}
	}
	return ""
}
