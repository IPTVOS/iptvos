package xuiimport

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
)

const fixedNow = int64(1_800_000_000)

func loadFixture(t *testing.T) *Panel {
	t.Helper()
	p, err := Load(strings.NewReader(fixtureDump(fixedNow)))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoad(t *testing.T) {
	p := loadFixture(t)
	if p.Schema != SchemaXUIOne {
		t.Fatalf("schema %q", p.Schema)
	}
	if len(p.Streams) != 10 || len(p.Lines) != 7 || len(p.Members) != 6 || len(p.Options) != 2 {
		t.Fatalf("streams %d lines %d members %d options %d", len(p.Streams), len(p.Lines), len(p.Members), len(p.Options))
	}
	s := p.Streams[0]
	if len(s.Sources) != 2 || s.Sources[0] != "https://up.example.com/live/u/p/1.ts" || len(s.CategoryIDs) != 1 || s.CategoryIDs[0] != 1 {
		t.Fatalf("stream %+v", s)
	}
	l := p.Lines[0]
	if l.Username != "line1" || l.Password != "pass1" || l.ExpDate != fixedNow+30*86400 || !l.Enabled || len(l.Bouquets) != 1 {
		t.Fatalf("line %+v", l)
	}
	if p.Options[0].Key != "user_agent" || p.Options[0].Value != "Agent/1.0" {
		t.Fatalf("option %+v", p.Options[0])
	}
	if p.Members[1].Credits != 100.5 {
		t.Fatalf("credits %v", p.Members[1].Credits)
	}
}

func TestLoadSchemas(t *testing.T) {
	old := buildDump([]fixtureTable{
		{name: "users", cols: []string{"id", "username", "password", "exp_date"}},
		{name: "reg_users", cols: []string{"id", "username"}},
		{name: "streams", cols: []string{"id", "stream_source"}},
	})
	if _, err := Load(strings.NewReader(old)); !errors.Is(err, ErrXtreamUI) {
		t.Fatalf("Xtream UI: %v", err)
	}
	other := buildDump([]fixtureTable{{name: "wp_posts", cols: []string{"ID", "post_title"}}})
	if _, err := Load(strings.NewReader(other)); !errors.Is(err, ErrUnknownSchema) {
		t.Fatalf("other: %v", err)
	}
	if _, err := Load(strings.NewReader("#EXTM3U\n")); !errors.Is(err, ErrNotDump) {
		t.Fatalf("m3u: %v", err)
	}
}

func section(t *testing.T, a Analysis, key string) Section {
	t.Helper()
	for _, s := range a.Sections {
		if s.Key == key {
			return s
		}
	}
	t.Fatalf("no section %q", key)
	return Section{}
}

func noteCount(s Section, code string) int {
	for _, n := range s.Notes {
		if n.Code == code {
			return n.Count
		}
	}
	return 0
}

func TestAnalyze(t *testing.T) {
	a := Analyze(loadFixture(t), fixedNow)
	if a.Schema != SchemaXUIOne || a.Version != "1.5.13" {
		t.Fatalf("schema %q version %q", a.Schema, a.Version)
	}
	type want struct{ total, ready, partial, skipped int }
	for key, w := range map[string]want{
		SecCategories: {7, 5, 1, 1},
		SecProviders:  {2, 1, 0, 1},
		SecEPG:        {2, 1, 0, 1},
		SecLive:       {5, 1, 2, 2},
		SecMovies:     {3, 1, 1, 1},
		SecSeries:     {3, 0, 1, 2},
		SecBouquets:   {2, 1, 1, 0},
		SecPackages:   {3, 2, 0, 1},
		SecResellers:  {6, 0, 4, 2},
		SecLines:      {7, 2, 2, 3},
		SecDevices:    {6, 1, 0, 5},
		SecServers:    {2, 0, 0, 2},
	} {
		s := section(t, a, key)
		if got := (want{s.Total, s.Ready, s.Partial, s.Skipped}); got != w {
			t.Errorf("%s: got %+v want %+v (notes %+v)", key, got, w, s.Notes)
		}
	}
	for _, c := range []struct {
		sec, code string
		n         int
	}{
		{SecCategories, "categories.flattened", 1},
		{SecCategories, "categories.merged", 1},
		{SecLive, "live.created_channel", 1},
		{SecLive, "live.no_source", 1},
		{SecLive, "live.custom_ffmpeg", 1},
		{SecLive, "live.archive_capped", 1},
		{SecLive, "live.proxy", 1},
		{SecLive, "live.backup_sources", 1},
		{SecLive, "live.radio", 1},
		{SecLive, "live.minute_delay", 1},
		{SecMovies, "movies.local_file", 1},
		{SecMovies, "movies.subtitles", 1},
		{SecMovies, "movies.extra_categories", 1},
		{SecMovies, "movies.no_metadata", 1},
		{SecSeries, "series.some_episodes", 1},
		{SecSeries, "series.no_episodes", 2},
		{SecSeries, "series.episodes_local", 2},
		{SecBouquets, "bouquets.titles_by_category", 1},
		{SecBouquets, "bouquets.extra_titles", 1},
		{SecPackages, "packages.addon", 1},
		{SecResellers, "resellers.admin", 1},
		{SecResellers, "resellers.bad_username", 1},
		{SecResellers, "resellers.password_reset", 4},
		{SecResellers, "resellers.no_email", 1},
		{SecResellers, "resellers.email_taken", 1},
		{SecResellers, "resellers.preset_group", 1},
		{SecLines, "lines.duplicate", 1},
		{SecLines, "lines.bad_login", 1},
		{SecLines, "lines.no_bouquets", 1},
		{SecLines, "lines.expired", 1},
		{SecLines, "lines.allowed_outputs", 1},
		{SecLines, "lines.unsupported_settings", 1},
		{SecLines, "lines.owner_operator", 1},
		{SecDevices, "devices.no_line", 2},
		{SecDevices, "devices.duplicate_mac", 1},
		{SecDevices, "devices.bad_mac", 1},
		{SecDevices, "devices.enigma2", 1},
	} {
		if got := noteCount(section(t, a, c.sec), c.code); got != c.n {
			t.Errorf("%s %s = %d, want %d", c.sec, c.code, got, c.n)
		}
	}
	for _, n := range section(t, a, SecResellers).Notes {
		if n.Code == "resellers.credits" && n.Amount != 120.5 { // as booked: one decimal place stays (100.5 + 20)
			t.Errorf("credits %v", n.Amount)
		}
		if n.Code == "resellers.groups" && n.Amount != 2 { // Resellers and Sub resellers; Plain is no reseller group
			t.Errorf("groups %v", n.Amount)
		}
	}
	if len(a.Other) != 1 || a.Other[0].Name != "blocked_ips" {
		t.Errorf("other %+v", a.Other)
	}
}

func TestNormMAC(t *testing.T) {
	for in, want := range map[string]string{
		"00:1a:79:aa:bb:cc":        "00:1A:79:AA:BB:CC",
		"00-1A-79-AA-BB-CC":        "00:1A:79:AA:BB:CC",
		"001A79AABBCC":             "00:1A:79:AA:BB:CC",
		"MDA6MUE6Nzk6MDA6MDA6MDE=": "00:1A:79:00:00:01",
		"":                         "",
		"00:1A:79":                 "",
	} {
		if got := normMAC(in); got != want {
			t.Errorf("normMAC(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestNotesTranslated: every note code and section the analysis can produce
// has its text (admin.xui_note_* / admin.xui_sec_*) in the English catalogue,
// which check-i18n holds the other languages to.
func TestNotesTranslated(t *testing.T) {
	src, err := os.ReadFile("analysis.go")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../i18n/locales/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var en map[string]string
	if err := json.Unmarshal(raw, &en); err != nil {
		t.Fatal(err)
	}
	codes := regexp.MustCompile(`(?:skip|partial|info)\("([a-z0-9_]+\.[a-z0-9_]+)"\)|t\.note\("([a-z0-9_]+\.[a-z0-9_]+)"`).FindAllStringSubmatch(string(src), -1)
	if len(codes) < 40 {
		t.Fatalf("found only %d codes", len(codes))
	}
	for _, m := range codes {
		code := m[1] + m[2]
		if key := "admin.xui_note_" + strings.Replace(code, ".", "_", 1); en[key] == "" {
			t.Errorf("%s: no text %s", code, key)
		}
	}
	for _, s := range Analyze(loadFixture(t), fixedNow).Sections {
		if en["admin.xui_sec_"+s.Key] == "" {
			t.Errorf("section %s has no text", s.Key)
		}
	}
}
