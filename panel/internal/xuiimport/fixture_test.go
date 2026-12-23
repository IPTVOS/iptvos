package xuiimport

import (
	"fmt"
	"strings"
)

// A made-up XUI.one backup (example.com hosts, fake MACs): tables with the
// columns XUI.one has, rows covering the cases the analysis reports.

type fixtureTable struct {
	name string
	cols []string
	rows [][]any // nil = NULL; string quoted; numbers bare
}

func sqlLit(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case string:
		r := strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`)
		return "'" + r.Replace(x) + "'"
	default:
		return fmt.Sprint(x)
	}
}

func buildDump(tables []fixtureTable) string {
	var b strings.Builder
	b.WriteString("-- MySQL dump 10.19  Distrib 10.3.39-MariaDB, for debian-linux-gnu (x86_64)\n--\n-- Host: localhost    Database: xui\n")
	b.WriteString("/*!40101 SET @OLD_CHARACTER_SET_CLIENT=@@CHARACTER_SET_CLIENT */;\n/*!40101 SET NAMES utf8mb4 */;\n\n")
	for _, t := range tables {
		fmt.Fprintf(&b, "--\n-- Table structure for table `%s`\n--\n\nDROP TABLE IF EXISTS `%s`;\n", t.name, t.name)
		fmt.Fprintf(&b, "/*!40101 SET @saved_cs_client     = @@character_set_client */;\nCREATE TABLE `%s` (\n", t.name)
		for _, c := range t.cols {
			fmt.Fprintf(&b, "  `%s` mediumtext DEFAULT NULL,\n", c)
		}
		fmt.Fprintf(&b, "  PRIMARY KEY (`%s`)\n) ENGINE=InnoDB DEFAULT CHARSET=utf8 COLLATE=utf8_unicode_ci;\n\n", t.cols[0])
		if len(t.rows) == 0 {
			continue
		}
		fmt.Fprintf(&b, "LOCK TABLES `%s` WRITE;\n/*!40000 ALTER TABLE `%s` DISABLE KEYS */;\nINSERT INTO `%s` VALUES ", t.name, t.name, t.name)
		for i, r := range t.rows {
			if i > 0 {
				b.WriteByte(',')
			}
			parts := make([]string, len(r))
			for j, v := range r {
				parts[j] = sqlLit(v)
			}
			b.WriteString("(" + strings.Join(parts, ",") + ")")
		}
		fmt.Fprintf(&b, ";\n/*!40000 ALTER TABLE `%s` ENABLE KEYS */;\nUNLOCK TABLES;\n\n", t.name)
	}
	return b.String()
}

// row builds a row for cols from a few named values (the rest NULL).
func row(cols []string, kv map[string]any) []any {
	out := make([]any, len(cols))
	for i, c := range cols {
		out[i] = kv[c]
	}
	return out
}

func fixtureTables(now int64) []fixtureTable {
	cols := func(t string) []string { return spec[t] }
	add := func(t string, rows ...map[string]any) fixtureTable {
		ft := fixtureTable{name: t, cols: cols(t)}
		for _, r := range rows {
			ft.rows = append(ft.rows, row(ft.cols, r))
		}
		return ft
	}
	future, past := now+30*86400, now-86400
	src := func(u ...string) string {
		q := make([]string, len(u))
		for i, x := range u {
			q[i] = `"` + strings.ReplaceAll(x, "/", `\/`) + `"`
		}
		return "[" + strings.Join(q, ",") + "]"
	}
	return []fixtureTable{
		add("bouquets",
			map[string]any{"id": 1, "bouquet_name": "Full", "bouquet_channels": "[1,2,3,4]", "bouquet_movies": "[10,11]", "bouquet_series": "[1]", "bouquet_radios": "[5]", "bouquet_order": 1},
			map[string]any{"id": 2, "bouquet_name": "One movie", "bouquet_channels": "[]", "bouquet_movies": "[10,10]", "bouquet_series": "[]", "bouquet_radios": "[]", "bouquet_order": 2}),
		{name: "blocked_ips", cols: []string{"id", "ip"}, rows: [][]any{{1, "192.0.2.1"}}},
		add("enigma2_devices", map[string]any{"device_id": 1, "user_id": 4, "mac": "00:1A:79:00:00:02"}),
		add("epg",
			map[string]any{"id": 1, "epg_name": "Guide", "epg_file": "https://epg.example.com/guide.xml.gz", "offset": 0},
			map[string]any{"id": 2, "epg_name": "Local", "epg_file": "/home/xui/epg.xml", "offset": 0}),
		add("lines",
			map[string]any{"id": 1, "member_id": 2, "username": "line1", "password": "pass1", "exp_date": future, "enabled": 1, "admin_enabled": 1, "bouquet": "[1]", "allowed_outputs": "[1,2,3]", "max_connections": 1},
			map[string]any{"id": 2, "member_id": 1, "username": "line2", "password": "pass2", "exp_date": past, "enabled": 1, "admin_enabled": 1, "bouquet": "[1,2]", "allowed_outputs": "[1,2]", "max_connections": 2},
			map[string]any{"id": 3, "member_id": 2, "username": "magline", "password": "pass3", "enabled": 1, "admin_enabled": 1, "is_mag": 1, "allowed_outputs": "[3]", "bouquet": "[1]"},
			map[string]any{"id": 4, "member_id": 2, "username": "e2line", "password": "pass4", "enabled": 0, "admin_enabled": 1, "is_e2": 1, "forced_country": "DE", "bouquet": "[2]"},
			map[string]any{"id": 5, "member_id": 2, "username": "line1", "password": "again", "enabled": 1, "admin_enabled": 1},
			map[string]any{"id": 6, "member_id": 2, "username": "nopass", "password": "", "enabled": 1, "admin_enabled": 1},
			map[string]any{"id": 7, "member_id": 2, "username": "nobouquet", "password": "pass7", "enabled": 1, "admin_enabled": 1, "bouquet": "[99]"}),
		{name: "lines_logs", cols: []string{"id", "msg"}, rows: [][]any{{1, "x"}, {2, "y"}}},
		add("mag_devices",
			map[string]any{"mag_id": 1, "user_id": 3, "mac": "00:1A:79:00:00:01", "lock_device": 1},
			map[string]any{"mag_id": 2, "user_id": 99, "mac": "00:1A:79:00:00:09"},
			map[string]any{"mag_id": 3, "user_id": 3, "mac": "MDA6MUE6Nzk6MDA6MDA6MDE="}, // base64 of the first MAC
			map[string]any{"mag_id": 4, "user_id": 3, "mac": "not a mac"},
			map[string]any{"mag_id": 5, "user_id": 5, "mac": "00:1A:79:00:00:05"}), // its line is a duplicate that does not move
		add("providers",
			map[string]any{"id": 1, "name": "Up", "ip": "up.example.com", "port": 443, "username": "u", "password": "p", "ssl": 1, "enabled": 1},
			map[string]any{"id": 2, "name": "Broken", "ip": "", "port": 80, "username": "", "password": "", "enabled": 0}),
		add("servers",
			map[string]any{"id": 1, "server_name": "Main", "server_ip": "192.0.2.10", "is_main": 1, "enabled": 1, "xui_version": "1.5.13"},
			map[string]any{"id": 2, "server_name": "LB", "server_ip": "192.0.2.11", "is_main": 0, "enabled": 1}),
		add("streams",
			map[string]any{"id": 1, "type": 1, "category_id": "[1]", "stream_display_name": "Live A", "stream_source": src("https://up.example.com/live/u/p/1.ts", "https://backup.example.com/1.ts")},
			map[string]any{"id": 2, "type": 1, "category_id": "[1]", "stream_display_name": "Live B", "stream_source": src("https://up.example.com/live/u/p/2.ts"), "custom_ffmpeg": "-vf scale=1280:720", "tv_archive_duration": 60},
			map[string]any{"id": 3, "type": 1, "category_id": "[1]", "stream_display_name": "Live C", "stream_source": src("file:///etc/passwd")},
			map[string]any{"id": 4, "type": 3, "category_id": "[1]", "stream_display_name": "Created", "stream_source": src("s:1:/home/xui/a.mp4")},
			map[string]any{"id": 5, "type": 4, "category_id": "[4]", "stream_display_name": "Radio", "stream_source": src("http://radio.example.com/stream"), "delay_minutes": 5},
			map[string]any{"id": 10, "type": 2, "category_id": "[2]", "stream_display_name": "Movie A", "stream_source": src("https://up.example.com/movie/u/p/10.mkv"), "movie_properties": `{"tmdb_id":1,"plot":"x"}`, "target_container": "mkv"},
			map[string]any{"id": 11, "type": 2, "category_id": "[2,6]", "stream_display_name": "Movie B", "stream_source": src("https://up.example.com/movie/u/p/11.mp4"), "movie_subtitles": `[{"file":"x.srt"}]`},
			map[string]any{"id": 12, "type": 2, "category_id": "[2]", "stream_display_name": "Movie C", "stream_source": src("s:1:/home/xui/movies/c.mp4")},
			map[string]any{"id": 20, "type": 5, "stream_display_name": "S1E1", "stream_source": src("https://up.example.com/series/u/p/20.mkv")},
			map[string]any{"id": 21, "type": 5, "stream_display_name": "S1E2", "stream_source": src("s:1:/home/xui/series/2.mkv")}),
		add("streams_arguments", map[string]any{"id": 1, "argument_key": "user_agent"}, map[string]any{"id": 2, "argument_key": "proxy"}),
		add("streams_categories",
			map[string]any{"id": 1, "category_type": "live", "category_name": "News", "is_adult": 0},
			map[string]any{"id": 2, "category_type": "movie", "category_name": "Films"},
			map[string]any{"id": 3, "category_type": "series", "category_name": "Shows"},
			map[string]any{"id": 4, "category_type": "radio", "category_name": "Radio"},
			map[string]any{"id": 6, "category_type": "movie", "category_name": "Kids", "parent_id": 2},
			map[string]any{"id": 7, "category_type": "live", "category_name": "news"},
			map[string]any{"id": 8, "category_type": "weird", "category_name": "?"}),
		add("streams_episodes",
			map[string]any{"id": 1, "season_num": 1, "episode_num": 1, "series_id": 1, "stream_id": 20},
			map[string]any{"id": 2, "season_num": 1, "episode_num": 2, "series_id": 1, "stream_id": 21},
			map[string]any{"id": 3, "season_num": 1, "episode_num": 1, "series_id": 2, "stream_id": 21}),
		add("streams_options",
			map[string]any{"id": 1, "stream_id": 1, "argument_id": 1, "value": "Agent/1.0"},
			map[string]any{"id": 2, "stream_id": 2, "argument_id": 2, "value": "http://proxy.example.com:3128"}),
		add("streams_series",
			map[string]any{"id": 1, "title": "Show", "category_id": "[3]", "tmdb_id": 5},
			map[string]any{"id": 2, "title": "Local show", "category_id": "[3]"},
			map[string]any{"id": 3, "title": "Empty show", "category_id": "[3]"}),
		add("streams_servers",
			map[string]any{"stream_id": 1, "server_id": 1, "on_demand": 1},
			map[string]any{"stream_id": 2, "server_id": 2, "on_demand": 0}),
		add("users",
			map[string]any{"id": 1, "username": "admin", "member_group_id": 1, "status": 1},
			map[string]any{"id": 2, "username": "reseller.one", "email": "r1@example.com", "member_group_id": 2, "credits": 100.5, "status": 1},
			map[string]any{"id": 3, "username": "sub_one", "member_group_id": 2, "credits": 20, "owner_id": 2, "status": 0},
			map[string]any{"id": 4, "username": "sub2", "member_group_id": 3, "owner_id": 3, "status": 1, "email": "R1@example.com"},
			map[string]any{"id": 5, "username": "x", "member_group_id": 2, "owner_id": 4, "status": 1},
			map[string]any{"id": 6, "username": "deep4", "member_group_id": 4, "owner_id": 4, "status": 1, "email": "d4@example.com"}),
		add("users_groups",
			map[string]any{"group_id": 1, "group_name": "Administrators", "is_admin": 1, "is_reseller": 0},
			map[string]any{"group_id": 2, "group_name": "Resellers", "is_admin": 0, "is_reseller": 1, "create_sub_resellers": 1, "total_allowed_gen_trials": 10, "delete_users": 1},
			map[string]any{"group_id": 3, "group_name": "Sub resellers", "is_admin": 0, "is_reseller": 1, "create_sub_resellers": 0, "total_allowed_gen_trials": 2, "delete_users": 0},
			map[string]any{"group_id": 4, "group_name": "Plain", "is_admin": 0, "is_reseller": 0}),
		add("users_packages",
			map[string]any{"id": 1, "package_name": "Month", "is_official": 1, "official_duration": 1, "official_duration_in": "months", "bouquets": "[1]", "groups": "[2]", "max_connections": 1, "is_line": 1},
			map[string]any{"id": 2, "package_name": "Addon", "is_addon": 1},
			map[string]any{"id": 3, "package_name": "Trial", "is_trial": 1, "trial_duration": 1, "trial_duration_in": "days", "groups": "[2,3]"}),
	}
}

func fixtureDump(now int64) string { return buildDump(fixtureTables(now)) }
