package store

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestImportXUILiveFields: a channel's request headers and auto-restart are
// written, its XUI server tree becomes its stream server list (#52's model),
// and what does not fit lands in the report (#53).
func TestImportXUILiveFields(t *testing.T) {
	dsn := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dsn, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE 'xui-fields-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM engine_servers WHERE name LIKE 'XUI Fields %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM xui_import_map WHERE source = 'xui.one:test-fields'`)
		_, _ = pool.Exec(ctx, `DELETE FROM xui_imports WHERE source = 'xui.one:test-fields'`)
	}()
	var e [4]int // stream servers; e[3] is cancelled
	for i := range e {
		status := "active"
		if i == 3 {
			status = "cancelled"
		}
		if err := pool.QueryRow(ctx, `INSERT INTO engine_servers (name, play_url, status) VALUES ($1, 'https://lb.example.com', $2) RETURNING id`,
			"XUI Fields "+strconv.Itoa(i), status).Scan(&e[i]); err != nil {
			t.Fatal(err)
		}
	}

	// One: a chain Origin → A → B → C → D; C is not mapped, D on a cancelled server
	one := &XUIServerTree{XUIID: 920001, SourceMode: "single", Servers: []XUITreeServer{
		{XUIServer: 1, Name: "Origin", Engine: e[0], Level: 1},
		{XUIServer: 2, Name: "Edge A", Engine: e[1], Parent: 1, Level: 2},
		{XUIServer: 3, Name: "Edge B", Engine: e[2], Parent: 2, Level: 3},
		{XUIServer: 4, Name: "Edge C", Parent: 3, Level: 4},
		{XUIServer: 5, Name: "Edge D", Engine: e[3], Parent: 4, Level: 5},
	}}
	// Two: two servers pull from the source, a third from one of them
	two := &XUIServerTree{XUIID: 920002, SourceMode: "multi", Servers: []XUITreeServer{
		{XUIServer: 2, Name: "Edge A", Engine: e[1], Level: 1},
		{XUIServer: 3, Name: "Edge B", Engine: e[2], Level: 1},
		{XUIServer: 1, Name: "Origin", Engine: e[0], Parent: 2, Level: 2},
	}}
	// Three: a tree none of whose servers is mapped; Four: one server, not mapped
	three := &XUIServerTree{XUIID: 920003, SourceMode: "single", Servers: []XUITreeServer{
		{XUIServer: 1, Name: "Origin", Level: 1}, {XUIServer: 2, Name: "Edge A", Parent: 1, Level: 2},
	}}
	four := &XUIServerTree{XUIID: 920004, SourceMode: "single", Servers: []XUITreeServer{{XUIServer: 1, Name: "Origin", Level: 1}}}
	oneOpts := DefaultChannelOptions()
	oneOpts.LLOD, oneOpts.FPSRestart, oneOpts.FPSThreshold, oneOpts.CustomSID = "v3", true, 90, "1:0:19:2B66:3F3:1:C00000:0:0:0"
	c := XUICatalog{
		Source: "xui.one:test-fields", FileName: "backup.sql", Sections: []string{"live"}, IDs: XUIIDsNew,
		Channels: []XUIChannel{
			{XUIID: 920001, Name: "XUI Fields One", Sources: []string{"https://fields.example.com/1.ts"}, ArchiveDays: 2,
				Headers: map[string]string{"Cookie": "sess=abc", "X-Token": "t1"}, Restart: RestartSchedule{Mode: "weekly", Time: "05:00", Days: []int{1, 5}},
				Tree: one, TimeshiftServer: e[2], Options: &oneOpts},
			{XUIID: 920002, Name: "XUI Fields Two", Sources: []string{"https://fields.example.com/2.ts"}, Tree: two},
			{XUIID: 920003, Name: "XUI Fields Three", Sources: []string{"https://fields.example.com/3.ts"}, Tree: three},
			{XUIID: 920004, Name: "XUI Fields Four", Sources: []string{"https://fields.example.com/4.ts"}, Tree: four},
		},
		Unmapped: []XUIReportItem{
			{Section: "live", What: "llod", XUIID: 920001, Name: "XUI Fields One", Detail: "v3"},
			{Section: "live", What: "minute_delay", XUIID: 920001, Name: "XUI Fields One", Detail: "10 min"},
			{Section: "movies", What: "watch_folder", XUIID: 1, Name: "/media/films", Detail: "Edge A"},
		},
	}
	for _, dry := range []bool{true, false} {
		c.DryRun = dry
		res, err := s.ImportXUICatalog(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		if res.Counts["live"]["not_carried"] != 2 || res.Counts["movies"]["not_carried"] != 1 || res.Counts["live"]["headers"] != 1 ||
			res.Counts["live"]["restart_scheduled"] != 1 || res.Counts["live"]["channel_settings"] != 1 || res.Counts["live"]["server_tree_applied"] != 2 ||
			res.Counts["live"]["server_tree_partial"] != 1 || res.Counts["live"]["server_tree_not_applied"] != 1 {
			t.Fatalf("dry %v: counts %v", dry, res.Counts)
		}
		var items []string
		for _, it := range res.Items {
			if it.Section == "live" && it.What != "new_id" {
				items = append(items, strconv.FormatInt(it.XUIID, 10)+" "+it.What+" "+it.Detail)
			}
		}
		want := []string{
			"920001 llod v3", "920001 minute_delay 10 min",
			"920001 server_tree_unmapped Edge C", "920001 server_tree_unmapped Edge D",
			"920002 server_tree_multi multi: Edge A <- source; Edge B <- source; Origin <- Edge A",
			"920003 server_tree_not_applied single: Origin <- source; Edge A <- Origin",
		}
		if !slices.Equal(items, want) {
			t.Fatalf("dry %v: items\n%s\nwant\n%s", dry, strings.Join(items, "\n"), strings.Join(want, "\n"))
		}
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM engine_channels ec JOIN streams st ON st.id = ec.stream_id WHERE st.stream_slug LIKE 'xui-fields-%'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if dry {
			if n != 0 {
				t.Fatalf("dry run wrote %d server lists", n)
			}
			continue
		}
		if n != 2 {
			t.Fatalf("%d server lists", n)
		}
		list := func(slug string) (mode string, ts int, rows []string) {
			t.Helper()
			var tsp *int32
			if err := pool.QueryRow(ctx, `SELECT ec.source_mode, ec.timeshift_server FROM engine_channels ec JOIN streams st ON st.id = ec.stream_id WHERE st.stream_slug = $1`, slug).Scan(&mode, &tsp); err != nil {
				t.Fatal(err)
			}
			if tsp != nil {
				ts = int(*tsp)
			}
			r, err := pool.Query(ctx, `SELECT cs.server_id, cs.position, cs.is_source, COALESCE(cs.parent_id, 0) FROM engine_channel_servers cs
				JOIN streams st ON st.id = cs.stream_id WHERE st.stream_slug = $1 ORDER BY cs.position`, slug)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			for r.Next() {
				var srv, pos, par int32
				var src bool
				if err := r.Scan(&srv, &pos, &src, &par); err != nil {
					t.Fatal(err)
				}
				name := func(id int32) string {
					for i, x := range e {
						if int32(x) == id {
							return "e" + strconv.Itoa(i)
						}
					}
					return "-"
				}
				rows = append(rows, strconv.Itoa(int(pos))+":"+name(srv)+" source="+strconv.FormatBool(src)+" parent="+name(par))
			}
			return
		}
		// single: the source node first, level 2 pulls from it, level 3 is pinned to its parent
		if mode, ts, rows := list("xui-fields-one"); mode != "single" || ts != e[2] || !slices.Equal(rows, []string{
			"0:e0 source=true parent=-", "1:e1 source=false parent=-", "2:e2 source=false parent=e1"}) {
			t.Errorf("one: %s ts %d %v", mode, ts, rows)
		}
		// multi: the first that pulls from the source is is_source, no pins
		if mode, ts, rows := list("xui-fields-two"); mode != "multi" || ts != 0 || !slices.Equal(rows, []string{
			"0:e1 source=true parent=-", "1:e2 source=false parent=-", "2:e0 source=false parent=-"}) {
			t.Errorf("two: %s ts %d %v", mode, ts, rows)
		}
		var id int64
		if err := pool.QueryRow(ctx, `SELECT id FROM streams WHERE stream_slug = 'xui-fields-one'`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		st, err := s.StreamByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(st.SourceHeaders, map[string]string{"Cookie": "sess=abc", "X-Token": "t1"}) ||
			!reflect.DeepEqual(st.RestartSchedule, RestartSchedule{Mode: "weekly", Time: "05:00", Days: []int{1, 5}}) {
			t.Fatalf("channel: headers %v restart %+v", st.SourceHeaders, st.RestartSchedule)
		}
		// LLOD, restart on FPS drop and the custom SID are the channel's settings (#102)
		if !st.EngineOptions.Equal(oneOpts) {
			t.Fatalf("channel: settings %+v, want %+v", st.EngineOptions, oneOpts)
		}
		var plain Stream
		if err := pool.QueryRow(ctx, `SELECT source_headers, restart_schedule FROM streams WHERE stream_slug = 'xui-fields-two'`).Scan(&plain.SourceHeaders, &plain.RestartSchedule); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT engine_options FROM streams WHERE stream_slug = 'xui-fields-two'`).Scan(&plain.EngineOptions); err != nil {
			t.Fatal(err)
		}
		if !plain.EngineOptions.Equal(DefaultChannelOptions()) {
			t.Fatalf("plain channel: settings %+v, want the defaults", plain.EngineOptions)
		}
		if len(plain.SourceHeaders) != 0 || !plain.RestartSchedule.Off() {
			t.Fatalf("plain channel: headers %v restart %+v", plain.SourceHeaders, plain.RestartSchedule)
		}
		// the run's report keeps the items
		run, err := s.XUIImportRun(ctx, res.ImportID)
		if err != nil {
			t.Fatal(err)
		}
		if run.Counts["live"]["server_tree_applied"] != 2 || len(run.Items) != len(res.Items) {
			raw, _ := json.Marshal(run)
			t.Fatalf("run %s", raw)
		}
	}
}

// TestImportXUIUnmappedOnlyCreated: a channel that is here already (same
// source) gets no "not carried" items: nothing of it was imported.
func TestImportXUIUnmappedOnlyCreated(t *testing.T) {
	dsn := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dsn, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE 'xui-here-%'`)
	}()
	if _, err := pool.Exec(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ('Here', 'xui-here-1', 'https://here.example.com/1.ts')`); err != nil {
		t.Fatal(err)
	}
	res, err := s.ImportXUICatalog(ctx, XUICatalog{
		Source: "xui.one:test-here", Sections: []string{"live"}, DryRun: true,
		Channels: []XUIChannel{{XUIID: 930001, Name: "XUI Here", Sources: []string{"https://here.example.com/1.ts"},
			Tree: &XUIServerTree{XUIID: 930001, SourceMode: "multi", Servers: []XUITreeServer{{XUIServer: 1, Name: "A", Level: 1}, {XUIServer: 2, Name: "B", Level: 1}}}}},
		Unmapped: []XUIReportItem{{Section: "live", What: "llod", XUIID: 930001, Name: "XUI Here", Detail: "v2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts["live"]["existing"] != 1 || res.Counts["live"]["not_carried"] != 0 || len(res.Items) != 0 {
		t.Fatalf("counts %v items %+v", res.Counts, res.Items)
	}
}
