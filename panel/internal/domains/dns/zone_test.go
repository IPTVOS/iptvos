package dns

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/cloudflare"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
)

// zoneAPI is a tiny Cloudflare with one zone's settings, bot protection and
// rules; deny names the parts of the path the token may not use.
type zoneAPI struct {
	settings map[string]string
	locked   map[string]bool // settings the plan does not let change
	bots     map[string]any
	rules    map[string]string // by phase: the rules as JSON
	deny     []string
	denyEdit bool
	calls    []string // every change: "PATCH /zones/z1/settings/ssl {…}"
}

func (a *zoneAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(v any) { _ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": v}) }
	refuse := func() {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`))
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	if r.Method != http.MethodGet {
		b, _ := json.Marshal(body)
		a.calls = append(a.calls, r.Method+" "+r.URL.Path+" "+string(b))
		if a.denyEdit {
			refuse()
			return
		}
	}
	for _, d := range a.deny {
		if strings.Contains(r.URL.Path, d) {
			refuse()
			return
		}
	}
	p := strings.TrimPrefix(r.URL.Path, "/zones/z1/")
	switch {
	case strings.HasPrefix(p, "settings/"):
		id := strings.TrimPrefix(p, "settings/")
		if r.Method == http.MethodPatch {
			a.settings[id], _ = body["value"].(string)
		}
		v, ok := a.settings[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":1006,"message":"Unknown setting"}]}`))
			return
		}
		reply(map[string]any{"id": id, "value": v, "editable": !a.locked[id]})
	case p == "bot_management":
		if r.Method == http.MethodPut {
			for k, v := range body {
				a.bots[k] = v
			}
		}
		reply(a.bots)
	case strings.HasPrefix(p, "rulesets/phases/"):
		phase := strings.TrimSuffix(strings.TrimPrefix(p, "rulesets/phases/"), "/entrypoint")
		rules, ok := a.rules[phase]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":10003,"message":"could not find entrypoint ruleset"}]}`))
			return
		}
		reply(map[string]any{"rules": json.RawMessage(rules)})
	default:
		http.NotFound(w, r)
	}
}

func inOrder() *zoneAPI {
	return &zoneAPI{settings: map[string]string{"ssl": "strict", "ssl_automatic_mode": "custom", "always_use_https": "off", "rocket_loader": "off",
		"security_level": "medium", "development_mode": "off"}, bots: map[string]any{"fight_mode": false, "enable_js": true}, rules: map[string]string{}}
}

// TestZoneFindings: what the zone's settings say, which change is offered
// for it, and what the token lacks when it may read less.
func TestZoneFindings(t *testing.T) {
	z := cloudflare.Zone{ID: "z1", Name: "example.net"}
	for name, c := range map[string]struct {
		change func(a *zoneAPI)
		want   []string // key, key+fix or key:arg=value
	}{
		"all in order":            {func(*zoneAPI) {}, []string{"zone_ok"}},
		"Flexible":                {func(a *zoneAPI) { a.settings["ssl"] = "flexible" }, []string{"ssl_flexible+ssl_full"}},
		"encryption off":          {func(a *zoneAPI) { a.settings["ssl"] = "off" }, []string{"ssl_flexible+ssl_full"}},
		"Flexible, set by itself": {func(a *zoneAPI) { a.settings["ssl"], a.settings["ssl_automatic_mode"] = "flexible", "auto" }, []string{"ssl_flexible+"}},
		"Flexible, plan locks it": {func(a *zoneAPI) { a.settings["ssl"] = "flexible"; a.locked = map[string]bool{"ssl": true} }, []string{"ssl_flexible+"}},
		"Always Use HTTPS":        {func(a *zoneAPI) { a.settings["always_use_https"] = "on" }, []string{"https_forced+https_off"}},
		"Rocket Loader":           {func(a *zoneAPI) { a.settings["rocket_loader"] = "on" }, []string{"html_changed+rocket_off"}},
		"under attack":            {func(a *zoneAPI) { a.settings["security_level"] = "under_attack" }, []string{"under_attack+security_norm"}},
		"development mode":        {func(a *zoneAPI) { a.settings["development_mode"] = "on" }, []string{"dev_mode+"}},
		"Bot Fight Mode":          {func(a *zoneAPI) { a.bots["fight_mode"] = true }, []string{"bot_fight+bots_off"}},
		"Super Bot Fight Mode":    {func(a *zoneAPI) { a.bots["sbfm_definitely_automated"] = "managed_challenge" }, []string{"bot_fight+"}},
		"bots allowed":            {func(a *zoneAPI) { a.bots["sbfm_definitely_automated"] = "allow" }, []string{"zone_ok"}},
		"a cache rule, our headers": {func(a *zoneAPI) {
			a.rules[cloudflare.PhaseCache] = `[{"action":"set_cache_settings","description":"static","action_parameters":{"cache":true}}]`
		}, []string{"cache_rules:rules=static"}},
		"a cache rule, own lifetime": {func(a *zoneAPI) {
			a.rules[cloudflare.PhaseCache] = `[{"action":"set_cache_settings","expression":"true","action_parameters":{"cache":true,"edge_ttl":{"mode":"override_origin","default":7200}}}]`
		}, []string{"cache_rules_keep:n=1"}},
		"a cache rule, switched off": {func(a *zoneAPI) {
			a.rules[cloudflare.PhaseCache] = `[{"action":"set_cache_settings","enabled":false,"action_parameters":{"cache":true,"edge_ttl":{"mode":"override_origin"}}},{"action":"set_cache_settings","action_parameters":{"cache":false}}]`
		}, []string{"zone_ok"}},
		"a rule with a visitor check": {func(a *zoneAPI) {
			a.rules[cloudflare.PhaseWAF] = `[{"action":"managed_challenge","description":"all"},{"action":"skip","description":"apps"},{"action":"block","enabled":false}]`
		}, []string{"waf_rules:n=1"}},
		"DNS-only token": {func(a *zoneAPI) {
			a.settings["ssl"] = "flexible"
			a.deny = []string{"/settings/", "/bot_management", "/rulesets/"}
		}, []string{"perm_missing:permissions=Zone Settings Read, Bot Management Read, Cache Rules Read, Zone WAF Read"}},
		"settings only":       {func(a *zoneAPI) { a.settings["ssl"] = "flexible"; a.deny = []string{"/bot_management", "/rulesets/"} }, []string{"ssl_flexible+ssl_full", "perm_missing:permissions=Bot Management Read, Cache Rules Read, Zone WAF Read"}},
		"everything but bots": {func(a *zoneAPI) { a.deny = []string{"/bot_management"} }, []string{"perm_missing:permissions=Bot Management Read"}},
	} {
		a := inOrder()
		c.change(a)
		srv := httptest.NewServer(a)
		got := zoneFindings(context.Background(), cloudflare.New("t", srv.URL), z)
		srv.Close()
		var keys []string
		for _, f := range got {
			keys = append(keys, f.Key)
		}
		if len(got) != len(c.want) {
			t.Errorf("%s: %v, want %v", name, keys, c.want)
			continue
		}
		for i, w := range c.want {
			key, arg, _ := strings.Cut(w, ":")
			key, fix, hasFix := strings.Cut(key, "+")
			f := got[i]
			if f.Key != key {
				t.Errorf("%s: %v, want %v", name, keys, c.want)
				continue
			}
			if id := ""; hasFix {
				if f.Fix != nil {
					id = f.Fix.ID
				}
				if id != fix {
					t.Errorf("%s: %s offers %q, want %q", name, key, id, fix)
				}
			}
			if k, v, ok := strings.Cut(arg, "="); ok && f.Args[k] != v {
				t.Errorf("%s: %s %s = %q, want %q", name, key, k, f.Args[k], v)
			}
		}
		if len(a.calls) > 0 {
			t.Errorf("%s: reading changed the zone: %v", name, a.calls)
		}
	}
}

// TestApplyFix: a fix changes its one setting and nothing else, tells what
// it changed, does nothing when the value is in order by now, and says when
// the token may not change it.
func TestApplyFix(t *testing.T) {
	z := cloudflare.Zone{ID: "z1", Name: "example.net"}
	run := func(a *zoneAPI, id string) (domains.Fix, error) {
		srv := httptest.NewServer(a)
		defer srv.Close()
		return applyFix(context.Background(), cloudflare.New("t", srv.URL), z, id)
	}
	for id, c := range map[string]struct {
		change   func(a *zoneAPI)
		from, to string
		call     string
	}{
		"ssl_full":      {func(a *zoneAPI) { a.settings["ssl"] = "flexible" }, "flexible", "full", `PATCH /zones/z1/settings/ssl {"value":"full"}`},
		"https_off":     {func(a *zoneAPI) { a.settings["always_use_https"] = "on" }, "on", "off", `PATCH /zones/z1/settings/always_use_https {"value":"off"}`},
		"rocket_off":    {func(a *zoneAPI) { a.settings["rocket_loader"] = "on" }, "on", "off", `PATCH /zones/z1/settings/rocket_loader {"value":"off"}`},
		"security_norm": {func(a *zoneAPI) { a.settings["security_level"] = "under_attack" }, "under_attack", "medium", `PATCH /zones/z1/settings/security_level {"value":"medium"}`},
		"bots_off":      {func(a *zoneAPI) { a.bots["fight_mode"] = true }, "on", "off", `PUT /zones/z1/bot_management {"fight_mode":false}`},
	} {
		a := inOrder()
		if _, err := run(a, id); !errors.Is(err, ErrNoFix) || len(a.calls) > 0 {
			t.Errorf("%s in order: %v, calls %v", id, err, a.calls)
		}
		c.change(a)
		fix, err := run(a, id)
		if err != nil || fix.From != c.from || fix.To != c.to || fix.Zone != "example.net" {
			t.Errorf("%s: %+v, %v", id, fix, err)
		}
		if len(a.calls) != 1 || a.calls[0] != c.call {
			t.Errorf("%s: calls %v, want only %s", id, a.calls, c.call)
		}
		if a.bots["enable_js"] != true {
			t.Errorf("%s: the other bot settings changed: %v", id, a.bots)
		}
		// a token that may read but not change
		a = inOrder()
		c.change(a)
		a.denyEdit = true
		if _, err := run(a, id); !cloudflare.Denied(err) {
			t.Errorf("%s without the permission: %v", id, err)
		}
	}
	if _, err := run(inOrder(), "delete_zone"); err == nil {
		t.Error("an unknown fix was accepted")
	}
	// a stricter mode than the fix's is never made weaker
	a := inOrder()
	if _, err := run(a, "ssl_full"); !errors.Is(err, ErrNoFix) || a.settings["ssl"] != "strict" {
		t.Errorf("strict was changed: %v, %v", err, a.settings)
	}
}
