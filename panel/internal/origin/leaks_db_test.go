package origin

import (
	"context"
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestLeaks: every domain is in the result, whatever it points to, and so
// are the channels Main serves viewers for.
func TestLeaks(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	if err := st.SetSetting(ctx, "dns_main_ip", "203.0.113.5"); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{cfCheckKey, leakCheckKey} { // what an earlier run noted
		if err := st.SetSetting(ctx, k, ""); err != nil {
			t.Fatal(err)
		}
	}
	ips := map[string][]string{"proxied.example.com": {"104.16.0.9"}, "direct.example.com": {"203.0.113.5"}, "other.example.com": {"198.51.100.4"}, "gone.example.com": nil}
	for h := range ips {
		if _, err := st.SaveDomain(ctx, 0, store.Domain{Host: h, Roles: []string{"login"}, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	s := New(set, st, nil, "")
	s.resolve = func(_ context.Context, h string) []string { return ips[h] }
	streams := 3
	s.SetMainStreams(func() int { return streams })
	has := func(key, arg, val string) bool {
		return slices.ContainsFunc(s.Leaks(ctx), func(f Finding) bool { return f.Key == key && f.Args[arg] == val })
	}
	for key, host := range map[string]string{"domain_proxied": "proxied.example.com", "domain_direct": "direct.example.com",
		"domain_elsewhere": "other.example.com", "domain_unresolved": "gone.example.com"} {
		if !has(key, "host", host) {
			t.Errorf("no %s for %s: %+v", key, host, s.Leaks(ctx))
		}
	}
	if !has("streams_on_main", "count", "3") {
		t.Error("the channels on Main are missing")
	}
	if streams = 0; has("streams_on_main", "count", "0") {
		t.Error("no channel on Main is no finding")
	}
	// domains through Cloudflare with the mode off, and the mode on without any
	t.Cleanup(func() { _, _ = set.Update(context.Background(), map[string]any{"cf_mode": false}) })
	if !has("cf_mode_off", "", "") {
		t.Errorf("mode off with a proxied domain: %+v", s.Leaks(ctx))
	}
	if _, err := set.Update(ctx, map[string]any{"cf_mode": true}); err != nil {
		t.Fatal(err)
	}
	if has("cf_mode_off", "", "") || has("cf_mode_unused", "", "") {
		t.Errorf("mode on with a proxied domain: %+v", s.Leaks(ctx))
	}

	// the page's state: the notice, the proxied names and the steps
	steps := func() map[string]string {
		out := map[string]string{}
		for _, x := range s.State(ctx).Steps {
			out[x.Key] = x.State
		}
		return out
	}
	s.nameServers = func(_ context.Context, name string) []string {
		if name == "example.com" {
			return []string{"ada.ns.cloudflare.com.", "bob.ns.cloudflare.com."}
		}
		return nil
	}
	s.SetPlayHosts(func() []PlayHost {
		return []PlayHost{{Server: "Main", Main: true, Host: "proxied.example.com"}, {Server: "LB 1", Host: "lb.example.com"}}
	})
	ips["lb.example.com"] = []string{"198.51.100.9"}
	state := s.State(ctx)
	if !state.Mode || state.Notice != "" || !slices.Equal(state.Proxied, []string{"proxied.example.com"}) || len(state.ServersProxied) != 0 {
		t.Fatalf("state: %+v", state)
	}
	// the leak check ran above and found the direct domain; no Cloudflare check yet, no token
	want := map[string]string{"domain": StepDone, "records": StepDone, "ssl": StepTodo, "token": StepOptional, "mode": StepDone, "check": StepTodo, "leaks": StepProblem}
	if got := steps(); !maps.Equal(got, want) {
		t.Errorf("steps: %v, want %v", got, want)
	}
	s.SetToken(func(context.Context) bool { return true })
	s.NoteCloudflareCheck(ctx, 1, 0, false)
	if got := steps(); got["token"] != StepDone || got["ssl"] != StepProblem || got["check"] != StepProblem {
		t.Errorf("after a check with a fault: %v", got)
	}
	s.NoteCloudflareCheck(ctx, 0, 2, true)
	if got := steps(); got["ssl"] != StepDone || got["check"] != StepDone {
		t.Errorf("after a clean check: %v", got)
	}
	// a stream server's name behind Cloudflare, and the mode off again
	s.looked = nil
	ips["lb.example.com"] = []string{"104.16.0.9"}
	if _, err := set.Update(ctx, map[string]any{"cf_mode": false}); err != nil {
		t.Fatal(err)
	}
	state = s.State(ctx)
	if got := steps(); state.Notice != NoticeModeOff || got["mode"] != StepProblem || got["records"] != StepProblem || !slices.Equal(state.ServersProxied, []string{"lb.example.com"}) {
		t.Errorf("mode off, stream server proxied: %+v", state)
	}
}
