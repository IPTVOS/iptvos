package xuiimport

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A second made-up backup for the 2.0 fields (#53): three channels with
// made-up names and example.com hosts, a server tree, watch folders.
func liveFieldsDump() string {
	add := func(t string, rows ...map[string]any) fixtureTable {
		ft := fixtureTable{name: t, cols: spec[t]}
		for _, r := range rows {
			ft.rows = append(ft.rows, row(ft.cols, r))
		}
		return ft
	}
	src := func(u string) string { return `["` + strings.ReplaceAll(u, "/", `\/`) + `"]` }
	return buildDump([]fixtureTable{
		add("lines"),
		add("users"),
		add("servers",
			map[string]any{"id": 1, "server_name": "Origin", "is_main": 1, "enabled": 1},
			map[string]any{"id": 2, "server_name": "Edge A", "is_main": 0, "enabled": 1},
			map[string]any{"id": 3, "server_name": "Edge B", "is_main": 0, "enabled": 1},
			map[string]any{"id": 4, "server_name": "Edge C", "is_main": 0, "enabled": 1},
			map[string]any{"id": 5, "server_name": "Edge D", "is_main": 0, "enabled": 1}),
		add("streams",
			map[string]any{"id": 1, "type": 1, "stream_display_name": "Test One", "stream_source": src("https://src.example.com/1.ts"),
				"llod": 3, "delay_minutes": 10, "tv_archive_duration": 2, "tv_archive_server_id": 3, "fps_restart": 1, "fps_threshold": 85,
				"custom_sid": "0x10", "auto_restart": `{"days":["Monday","Friday"],"at":"05"}`},
			map[string]any{"id": 2, "type": 1, "stream_display_name": "Test Two", "stream_source": src("https://src.example.com/2.ts"),
				"auto_restart": "6:30", "delay_minutes": 5, "fps_threshold": 90, "tv_archive_duration": 1, "tv_archive_server_id": 4},
			map[string]any{"id": 3, "type": 1, "stream_display_name": "Test Three", "stream_source": src("https://src.example.com/3.ts"),
				"auto_restart": "every full moon", "delay_minutes": 3, "llod": 1, "fps_restart": 1, "fps_threshold": 30,
				"custom_sid": strings.Repeat("A", 70)}),
		add("streams_arguments",
			map[string]any{"id": 1, "argument_key": "user_agent"}, map[string]any{"id": 2, "argument_key": "proxy"},
			map[string]any{"id": 3, "argument_key": "cookie"}, map[string]any{"id": 4, "argument_key": "headers"},
			map[string]any{"id": 5, "argument_key": "bitrate"}),
		add("streams_options",
			map[string]any{"id": 1, "stream_id": 1, "argument_id": 1, "value": "TestAgent/1"},
			map[string]any{"id": 2, "stream_id": 1, "argument_id": 2, "value": "http://user:secret@proxy.example.com:3128"},
			map[string]any{"id": 3, "stream_id": 1, "argument_id": 3, "value": "sess=abc"},
			// as FFmpeg's -headers takes it: escaped line breaks
			map[string]any{"id": 4, "stream_id": 1, "argument_id": 4, "value": `X-Token: t1\r\nHost: other.example.com\r\nReferer: https://ref.example.com/`},
			map[string]any{"id": 5, "stream_id": 2, "argument_id": 4, "value": "X-A: 1\nBad Name: x\nAuthorization Bearer secret-token\nCookie: b=2"},
			map[string]any{"id": 7, "stream_id": 2, "argument_id": 3, "value": "a=1"},
			map[string]any{"id": 6, "stream_id": 3, "argument_id": 5, "value": "3000"}),
		add("streams_servers",
			// Test One: a chain Origin → A → B → C → D (D is level 5)
			map[string]any{"stream_id": 1, "server_id": 3, "parent_id": 2, "on_demand": 0},
			map[string]any{"stream_id": 1, "server_id": 1, "parent_id": nil, "on_demand": 0},
			map[string]any{"stream_id": 1, "server_id": 2, "parent_id": 1, "on_demand": 0},
			map[string]any{"stream_id": 1, "server_id": 4, "parent_id": 3, "on_demand": 0},
			map[string]any{"stream_id": 1, "server_id": 5, "parent_id": 4, "on_demand": 0},
			// Test Two: two servers pulling from the source
			map[string]any{"stream_id": 2, "server_id": 3, "parent_id": 0, "on_demand": 1},
			map[string]any{"stream_id": 2, "server_id": 2, "parent_id": 0, "on_demand": 1},
			// Test Three: a loop
			map[string]any{"stream_id": 3, "server_id": 2, "parent_id": 3, "on_demand": 1},
			map[string]any{"stream_id": 3, "server_id": 3, "parent_id": 2, "on_demand": 1}),
		add("watch_folders",
			map[string]any{"id": 1, "type": "movie", "directory": "/media/films", "server_id": 2, "active": 1},
			map[string]any{"id": 2, "type": "series", "directory": "/media/shows", "server_id": 9, "active": 0}),
	})
}

func loadLiveFields(t *testing.T) *Panel {
	t.Helper()
	p, err := Load(strings.NewReader(liveFieldsDump()))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func unmappedOf(c store.XUICatalog, xid int64) map[string]string {
	out := map[string]string{}
	for _, it := range c.Unmapped {
		if it.Section == SecLive && it.XUIID == xid {
			out[it.What] = it.Detail
		}
	}
	return out
}

func TestCatalogLiveFields(t *testing.T) {
	p := loadLiveFields(t)
	c := Catalog(p, Options{EngineServers: map[int]int{1: 21, 2: 22, 3: 23}})
	if len(c.Channels) != 3 {
		t.Fatalf("%d channels", len(c.Channels))
	}
	one, two, three := c.Channels[0], c.Channels[1], c.Channels[2]

	// options with a counterpart: user agent, referer from the headers, cookie and headers
	if one.UserAgent != "TestAgent/1" || one.Referer != "https://ref.example.com/" ||
		!reflect.DeepEqual(one.Headers, map[string]string{"Cookie": "sess=abc", "X-Token": "t1"}) {
		t.Fatalf("one: ua %q referer %q headers %v", one.UserAgent, one.Referer, one.Headers)
	}
	if !reflect.DeepEqual(one.Restart, store.RestartSchedule{Mode: "weekly", Time: "05:00", Days: []int{1, 5}}) {
		t.Fatalf("one: restart %+v", one.Restart)
	}
	if one.ArchiveDays != 2 || one.TimeshiftServer != 23 {
		t.Fatalf("one: archive %d on %d", one.ArchiveDays, one.TimeshiftServer)
	}
	// the server tree in priority order, levels and parents, mapped servers
	tr := one.Tree
	if tr == nil || tr.SourceMode != "single" || tr.XUIID != 1 || len(tr.Servers) != 5 {
		t.Fatalf("one: tree %+v", tr)
	}
	for i, want := range []store.XUITreeServer{
		{XUIServer: 1, Name: "Origin", Engine: 21, Parent: 0, Level: 1},
		{XUIServer: 2, Name: "Edge A", Engine: 22, Parent: 1, Level: 2},
		{XUIServer: 3, Name: "Edge B", Engine: 23, Parent: 2, Level: 3},
		{XUIServer: 4, Name: "Edge C", Parent: 3, Level: 4},
		{XUIServer: 5, Name: "Edge D", Parent: 4, Level: 5},
	} {
		if tr.Servers[i] != want {
			t.Errorf("one: tree server %d = %+v, want %+v", i, tr.Servers[i], want)
		}
	}
	if s := tr.String(); s != "single: Origin <- source; Edge A <- Origin; Edge B <- Edge A; Edge C <- Edge B; Edge D <- Edge C" {
		t.Errorf("one: tree %q", s)
	}
	// every value without a counterpart is in the report, the proxy without its credentials
	if got, want := unmappedOf(c, 1), map[string]string{
		codeMinuteDelay: "10 min", codeProxy: "http://proxy.example.com:3128", codeHeaderRejected: "Host", "server_tree_deep": "Edge D (5)",
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("one: unmapped %v, want %v", got, want)
	}
	// LLOD, restart on FPS drop with its threshold and the custom SID are the channel's settings (#102)
	wantOpts := store.DefaultChannelOptions()
	wantOpts.LLOD, wantOpts.FPSRestart, wantOpts.FPSThreshold, wantOpts.CustomSID = "v3", true, 85, "0x10"
	wantOpts.KeepRunning = true // always on in XUI: Live
	if one.Options == nil || !one.Options.Equal(wantOpts) {
		t.Errorf("one: options %+v, want %+v", one.Options, wantOpts)
	}
	// restart on FPS drop off in XUI: off here too; its threshold alone stays the default
	wantOpts = store.DefaultChannelOptions()
	wantOpts.FPSRestart = false
	if two.Options == nil || !two.Options.Equal(wantOpts) {
		t.Errorf("two: options %+v, want %+v", two.Options, wantOpts)
	}
	// another LLOD version, a threshold below 50 % (moved to 50) and a too long SID are in the report
	wantOpts = store.DefaultChannelOptions()
	wantOpts.FPSThreshold = 50
	if three.Options == nil || !three.Options.Equal(wantOpts) {
		t.Errorf("three: options %+v, want %+v", three.Options, wantOpts)
	}
	if got := unmappedOf(c, 3); got[codeLLOD] != "v1" || got[codeFPSRestart] != "30% → 50%" || got[codeCustomSID] != strings.Repeat("A", 64)+"…" {
		t.Errorf("three: unmapped %v", got)
	}

	if !reflect.DeepEqual(two.Restart, store.RestartSchedule{Mode: "daily", Time: "06:30"}) || !reflect.DeepEqual(two.Headers, map[string]string{"X-A": "1", "Cookie": "a=1; b=2"}) {
		t.Fatalf("two: restart %+v headers %v", two.Restart, two.Headers)
	}
	if two.Tree == nil || two.Tree.SourceMode != "multi" || two.Tree.Servers[0].XUIServer != 2 || two.Tree.Servers[1].XUIServer != 3 ||
		two.Tree.Servers[0].Level != 1 || two.Tree.Servers[1].Level != 1 {
		t.Fatalf("two: tree %+v", two.Tree)
	}
	// FPS threshold alone (restart off) is no finding; the catch-up server is not one of the channel's
	// servers; a header line without a colon is named by its first word only (no token in the report)
	var rejected []string
	for _, it := range c.Unmapped {
		if it.XUIID == 2 && it.What == codeHeaderRejected {
			rejected = append(rejected, it.Detail)
		}
	}
	if !slices.Equal(rejected, []string{"Bad Name", "Authorization"}) {
		t.Errorf("two: rejected %v", rejected)
	}
	if got, want := unmappedOf(c, 2), map[string]string{codeMinuteDelay: "5 min", codeArchiveServer: "Edge C", codeHeaderRejected: "Authorization"}; !reflect.DeepEqual(got, want) {
		t.Errorf("two: unmapped %v, want %v", got, want)
	}

	if three.Restart.Mode != "" || three.Tree == nil || three.Tree.Servers[0].Level != 0 || three.Tree.Servers[1].Level != 0 {
		t.Fatalf("three: restart %+v tree %+v", three.Restart, three.Tree)
	}
	if got := unmappedOf(c, 3); got[codeRestartUnread] != "every full moon" || got[codeOption] != "bitrate" || got[codeMinuteDelay] != "3 min, no catch-up" || got["server_tree_unresolved"] == "" {
		t.Errorf("three: unmapped %v", got)
	}

	// watch folders: one item each, with the server they were on
	var folders []string
	for _, it := range c.Unmapped {
		if it.What == "watch_folder" {
			folders = append(folders, it.Section+"|"+it.Name+"|"+it.Detail)
		}
	}
	if want := []string{"movies|/media/films|Edge A → stream server 22", "series|/media/shows|Server 9, inactive"}; !slices.Equal(folders, want) {
		t.Errorf("watch folders %v, want %v", folders, want)
	}
	// a run without movies and series leaves them out
	for _, it := range Catalog(p, Options{Parts: []string{SecLive}}).Unmapped {
		if it.What == "watch_folder" {
			t.Errorf("watch folder in a live-only run: %+v", it)
		}
	}
}

func TestAnalyzeLiveFields(t *testing.T) {
	a := Analyze(loadLiveFields(t), fixedNow)
	live := section(t, a, SecLive)
	if live.Total != 3 || live.Partial != 3 {
		t.Fatalf("live %+v", live)
	}
	for code, n := range map[string]int{
		"live.llod": 1, "live.minute_delay": 3, "live.fps_restart": 1, "live.custom_sid": 1, "live.proxy": 1, "live.channel_settings": 3,
		"live.header_rejected": 2, "live.auto_restart_unread": 1, "live.auto_restart": 2, "live.headers": 2,
		"live.server_tree": 3, "live.server_tree_unresolved": 2, "live.options": 1,
	} {
		if got := noteCount(live, code); got != n {
			t.Errorf("%s = %d, want %d", code, got, n)
		}
	}
	if noteCount(section(t, a, SecMovies), "movies.watch_folders") != 1 || noteCount(section(t, a, SecSeries), "series.watch_folders") != 1 {
		t.Errorf("watch folders: %+v %+v", section(t, a, SecMovies).Notes, section(t, a, SecSeries).Notes)
	}
	// watch_folders is read now: not under "other"
	for _, o := range a.Other {
		if o.Name == "watch_folders" {
			t.Error("watch_folders listed as other")
		}
	}

	// every live note the settings can give has its text, in every language
	for _, lang := range []string{"en", "de", "tr", "fr", "es"} {
		raw, err := os.ReadFile("../i18n/locales/" + lang + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var texts map[string]string
		if err := json.Unmarshal(raw, &texts); err != nil {
			t.Fatal(err)
		}
		for _, code := range []string{codeLLOD, codeMinuteDelay, codeFPSRestart, codeCustomSID, codeProxy, codeHeaderRejected,
			codeRestartUnread, "options", codeCustomFFmpeg, codeTranscode, codeUnsupported, codeArchiveCapped,
			"auto_restart", "headers", "channel_settings", "server_tree", "server_tree_unresolved"} {
			if texts["admin.xui_note_live_"+code] == "" {
				t.Errorf("%s: no text for live.%s", lang, code)
			}
		}
	}
}

func TestProxyHost(t *testing.T) {
	for in, want := range map[string]string{
		"http://user:pass@proxy.example.com:3128": "http://proxy.example.com:3128",
		"user:pass@proxy.example.com:3128":        "proxy.example.com:3128",
		"socks5://proxy.example.com:1080":         "socks5://proxy.example.com:1080",
		"::::":                                    "set",
	} {
		if got := proxyHost(in); got != want {
			t.Errorf("proxyHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRestartOf(t *testing.T) {
	for raw, want := range map[string]store.RestartSchedule{
		"":                                     {},
		"0":                                    {},
		"[]":                                   {},
		"6":                                    {Mode: "daily", Time: "06:00"},
		"06:30":                                {Mode: "daily", Time: "06:30"},
		`["23:05"]`:                            {Mode: "daily", Time: "23:05"},
		`{"days":[],"at":"04"}`:                {Mode: "daily", Time: "04:00"},
		`{"days":[1,2,3,4,5,6,7],"at":4}`:      {Mode: "daily", Time: "04:00"},
		`{"days":["sun","Mon"],"time":"4:15"}`: {Mode: "weekly", Time: "04:15", Days: []int{1, 7}},
		`{"days":["2","5"],"at":"12"}`:         {Mode: "weekly", Time: "12:00", Days: []int{2, 5}},
	} {
		got, ok := restartOf(raw)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("restartOf(%q) = %+v %v, want %+v", raw, got, ok, want)
		}
		if ok && got.Mode != "" {
			if err := got.Validate(); err != nil {
				t.Errorf("restartOf(%q): %v", raw, err)
			}
		}
	}
	for _, raw := range []string{"25:00", "6:75", "noon", `["01:00","02:00"]`, `{"days":["someday"],"at":"01"}`, `{"days":[],"at":"x"}`, `{"days":"Monday","at":"01"}`, `{}x`} {
		if _, ok := restartOf(raw); ok {
			t.Errorf("restartOf(%q) read", raw)
		}
	}
}
