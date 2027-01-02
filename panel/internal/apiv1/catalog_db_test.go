package apiv1

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// fakeEngine answers the states of the channels it knows.
type fakeEngine struct {
	ch  []streamlink.ChannelView
	run map[int64]streamlink.RunState
}

func (f *fakeEngine) RunStates() map[int64]streamlink.RunState { return f.run }
func (f *fakeEngine) ChannelViews(context.Context) ([]streamlink.ChannelView, error) {
	return f.ch, nil
}
func (f *fakeEngine) ServerStatuses(context.Context) ([]streamlink.ServerStatus, error) {
	cpu := 12.5
	return []streamlink.ServerStatus{{DashServer: streamlink.DashServer{ID: 1, Name: "Main", Role: "main", State: "up", Viewers: 3}, CPUPct: &cpu,
		Issues: []streamlink.ServerIssue{{Kind: "disk", Level: "warning", Detail: "on 192.0.2.77"}}}}, nil
}

// content: three bouquets (a: channel a + the movies, b: channel b, c: the
// category of channel c), a switched-off and a stopped channel.
type content struct {
	ch   map[string]int64
	bq   map[string]int
	cat  map[string]int
	item map[string]int64
}

func (e *env) content() content {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, `TRUNCATE streams, bouquets, categories, vod_libraries CASCADE`); err != nil {
		e.t.Fatal(err)
	}
	c := content{map[string]int64{}, map[string]int{}, map[string]int{}, map[string]int64{}}
	one := func(dst any, sql string, args ...any) {
		e.t.Helper()
		if err := e.pool.QueryRow(e.ctx, sql, args...).Scan(dst); err != nil {
			e.t.Fatalf("%s: %v", sql, err)
		}
	}
	exec := func(sql string, args ...any) {
		e.t.Helper()
		if _, err := e.pool.Exec(e.ctx, sql, args...); err != nil {
			e.t.Fatalf("%s: %v", sql, err)
		}
	}
	for _, n := range []string{"a", "b", "c", "off", "stopped"} {
		var id int64
		one(&id, `INSERT INTO streams (name, stream_slug, source_url, stream_type, enabled) VALUES ($1, $2, 'http://src.example/' || $2, 'live', $3) RETURNING id`, "Channel "+n, "ch-"+n, n != "off")
		c.ch[n] = id
		var cat int
		one(&cat, `INSERT INTO categories (name, category_type) VALUES ($1, 'live') RETURNING id`, "Cat "+n)
		c.cat[n] = cat
		exec(`INSERT INTO stream_categories (stream_id, category_id) VALUES ($1, $2)`, id, cat)
	}
	exec(`UPDATE streams SET stopped_at = now() WHERE id = $1`, c.ch["stopped"])
	for _, n := range []string{"a", "b", "c"} {
		var id int
		one(&id, `INSERT INTO bouquets (name) VALUES ($1) RETURNING id`, "Bouquet "+n)
		c.bq[n] = id
	}
	exec(`INSERT INTO bouquet_streams (bouquet_id, stream_id) VALUES ($1, $2), ($3, $4)`, c.bq["a"], c.ch["a"], c.bq["b"], c.ch["b"])
	exec(`INSERT INTO bouquet_categories (bouquet_id, category_id) VALUES ($1, $2)`, c.bq["c"], c.cat["c"])
	for _, l := range []struct {
		name, kind string
		adult      bool
	}{{"movies", "movie", false}, {"shows", "series", false}, {"night", "movie", true}} {
		var lib int
		one(&lib, `INSERT INTO vod_libraries (name, kind, adult) VALUES ($1, $2, $3) RETURNING id`, l.name, l.kind, l.adult)
		var id int64
		one(&id, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, $2, $3, $3) RETURNING id`, lib, l.kind, "Title "+l.name)
		c.item[l.name] = id
		exec(`INSERT INTO vod_files (item_id, rel_path, size, mtime, source_url) VALUES ($1, $2, 1, 1, 'http://src.example/' || $2)`, id, l.name+".mkv")
		if l.name == "movies" {
			exec(`INSERT INTO bouquet_libraries (bouquet_id, library_id) VALUES ($1, $2)`, c.bq["a"], lib)
		}
	}
	return c
}

func (e *env) pkgBouquet(pkg, bouquet int) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO package_bouquets (package_id, bouquet_id) VALUES ($1, $2)`, pkg, bouquet); err != nil {
		e.t.Fatal(err)
	}
}

// names of a list's entries.
func names(t *testing.T, body map[string]any, list, field string) []string {
	t.Helper()
	items, ok := body[list].([]any)
	if !ok {
		t.Fatalf("no %s in %v", list, body)
	}
	out := []string{}
	for _, i := range items {
		out = append(out, fmt.Sprint(i.(map[string]any)[field]))
	}
	slices.Sort(out)
	return out
}

func setupCatalog(t *testing.T) (*env, *fakeEngine) {
	e, _ := setupLines(t)
	// the same API again with an engine
	f := &fakeEngine{}
	e.api.SetEngine(f)
	return e, f
}

// TestCatalogScope: a reseller gets the content of the packages it may sell
// and of the lines below it, never anything else; the team everything.
func TestCatalogScope(t *testing.T) {
	e, f := setupCatalog(t)
	c := e.content()
	f.ch = []streamlink.ChannelView{{ID: c.ch["a"], State: "running", Viewers: 4}, {ID: c.ch["b"], State: "down"}, {ID: c.ch["stopped"], State: "running"}}
	team := e.key(e.account("ops", "owner", nil, 0), adminauth.AllScopes)
	shop := e.account("shop", store.RoleReseller, nil, 100)
	sub := e.account("sub", store.RoleReseller, &shop.ID, 0)
	bare := e.account("bare", store.RoleReseller, nil, 0)
	k, kb := e.key(shop, adminauth.AllScopes), e.key(bare, adminauth.AllScopes)

	get := func(key, path string) map[string]any {
		t.Helper()
		return e.ok(call{method: "GET", path: path, key: key}, 200)
	}
	want := func(key, path, list, field string, names_ ...string) {
		t.Helper()
		slices.Sort(names_)
		if got := names(t, get(key, path), list, field); !slices.Equal(got, names_) {
			t.Errorf("%s: %v, want %v", path, got, names_)
		}
	}

	// No package to sell and no line: nothing, not everything.
	for _, l := range []string{"channels", "bouquets", "categories", "titles"} {
		want(kb, "/api/v1/"+l, l, "id")
	}

	p := e.pkg("A", 30, 1, 1, false, true)
	e.pkgBouquet(p, c.bq["a"])
	want(k, "/api/v1/channels", "channels", "name", "Channel a")
	want(k, "/api/v1/bouquets", "bouquets", "name", "Bouquet a")
	want(k, "/api/v1/categories", "categories", "name", "Cat a")
	want(k, "/api/v1/titles", "titles", "title", "Title movies")
	want(k, fmt.Sprintf("/api/v1/channels?category=%d", c.cat["b"]), "channels", "name")
	want(k, "/api/v1/channels?search=channel+b", "channels", "name")

	// The line of an account below it has another bouquet (a whole category).
	u, err := e.st.CreateUser(e.ctx, store.NewUser{Username: "subline", PasswordHash: "x", Status: "active", MaxConnections: 1, OwnerID: &sub.ID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO user_bouquets (user_id, bouquet_id) VALUES ($1, $2)`, u.ID, c.bq["c"]); err != nil {
		t.Fatal(err)
	}
	want(k, "/api/v1/channels", "channels", "name", "Channel a", "Channel c")
	want(k, "/api/v1/categories", "categories", "name", "Cat a", "Cat c")
	want(kb, "/api/v1/channels", "channels", "name", "Channel a") // another reseller's line changes nothing

	// How a channel does is the team's.
	ch := get(k, "/api/v1/channels")["channels"].([]any)[0].(map[string]any)
	if ch["state"] != nil || ch["viewers"] != nil || ch["number"] == nil || ch["category"] != "Cat a" {
		t.Errorf("reseller's channel = %v", ch)
	}
	e.fails(call{method: "GET", path: "/api/v1/channels?status=down", key: k}, 403, httpx.CodeForbidden)
	e.fails(call{method: "GET", path: "/api/v1/servers", key: k}, 403, httpx.CodeForbidden)

	// The team: everything, by state, with the switched-off one.
	want(team, "/api/v1/channels", "channels", "state", "on_air", "down", "unknown", "disabled", "stopped")
	for state, n := range map[string]string{"on_air": "a", "down": "b", "unknown": "c", "disabled": "off", "stopped": "stopped"} {
		want(team, "/api/v1/channels?status="+state, "channels", "name", "Channel "+n)
	}
	want(team, "/api/v1/channels?status=idle", "channels", "name")
	want(team, "/api/v1/titles", "titles", "title", "Title movies", "Title shows", "Title night")
	want(team, "/api/v1/titles?type=series", "titles", "title", "Title shows")
	want(team, "/api/v1/titles?updated_since=2100-01-01T00:00:00Z", "titles", "title")
	want(team, "/api/v1/bouquets", "bouquets", "name", "Bouquet a", "Bouquet b", "Bouquet c")

	// A package without bouquets is everything a line can see: no adult library.
	e.pkg("All", 30, 1, 1, false, true)
	want(k, "/api/v1/channels", "channels", "name", "Channel a", "Channel b", "Channel c", "Channel stopped")
	want(k, "/api/v1/titles", "titles", "title", "Title movies", "Title shows")

	// Pages.
	seen, after := []string{}, ""
	for i := 0; i < 10; i++ {
		body := get(team, "/api/v1/channels?limit=2"+after)
		seen = append(seen, names(t, body, "channels", "name")...)
		if body["next_after"] == nil {
			break
		}
		after = fmt.Sprintf("&after=%.0f", body["next_after"])
	}
	if len(seen) != 5 || len(slices.Compact(seen)) != 5 {
		t.Errorf("pages: %v", seen)
	}
	e.fails(call{method: "GET", path: "/api/v1/channels?status=x", key: team}, 400, httpx.CodeBadRequest)
	e.fails(call{method: "GET", path: "/api/v1/titles?type=x", key: team}, 400, httpx.CodeBadRequest)

	// Servers: no address, not even in what a problem says.
	raw, _ := json.Marshal(get(team, "/api/v1/servers"))
	if !strings.Contains(string(raw), `"cpu_pct":12.5`) || strings.Contains(string(raw), "192.0.2.77") {
		t.Errorf("servers = %s", raw)
	}

	// A key needs account:read; a team member the right.
	e.fails(call{method: "GET", path: "/api/v1/channels", key: e.key(shop, whmcs)}, 403, httpx.CodeScopeMissing)
	staff := e.account("helper", "staff", nil, 0)
	if err := e.st.SetAdminPermissions(e.ctx, staff.ID, map[string]string{"lines": "read"}); err != nil {
		t.Fatal(err)
	}
	ks := e.key(staff, adminauth.AllScopes)
	e.ok(call{method: "GET", path: "/api/v1/bouquets", key: ks}, 200)
	e.ok(call{method: "GET", path: "/api/v1/stats", key: ks}, 200)
	for _, p := range []string{"channels", "titles", "servers"} {
		e.fails(call{method: "GET", path: "/api/v1/" + p, key: ks}, 403, httpx.CodeForbidden)
	}
}

// TestStatsScope: a reseller counts its own lines, the team all.
func TestStatsScope(t *testing.T) {
	e, f := setupCatalog(t)
	c := e.content()
	f.ch = []streamlink.ChannelView{{ID: c.ch["a"], State: "running"}, {ID: c.ch["b"], State: "down"}, {ID: c.ch["c"], State: "idle"}}
	shop := e.account("shop", store.RoleReseller, nil, 0)
	sub := e.account("sub", store.RoleReseller, &shop.ID, 0)
	other := e.account("other", store.RoleReseller, nil, 0)
	for i, o := range []*store.Admin{shop, sub, other, other, nil} {
		u := store.NewUser{Username: fmt.Sprintf("line%d", i), PasswordHash: "x", Status: "active", MaxConnections: 1}
		if o != nil {
			u.OwnerID = &o.ID
		}
		if o == sub {
			u.Status = "disabled"
		}
		if _, err := e.st.CreateUser(e.ctx, u, nil); err != nil {
			t.Fatal(err)
		}
	}
	read := func(a *store.Admin) map[string]any {
		return e.ok(call{method: "GET", path: "/api/v1/stats", key: e.key(a, adminauth.ReadScopes)}, 200)
	}
	r := read(shop)
	if l := r["lines"].(map[string]any); l["total"] != 2.0 || l["active"] != 1.0 || l["suspended"] != 1.0 || r["channels"] != nil {
		t.Errorf("reseller's stats = %v", r)
	}
	r = read(e.account("ops", "owner", nil, 0))
	ch := r["channels"].(map[string]any)
	if l := r["lines"].(map[string]any); l["total"] != 5.0 || ch["total"] != 5.0 || ch["on_air"] != 1.0 || ch["down"] != 1.0 || ch["idle"] != 1.0 || ch["stopped"] != 1.0 || ch["disabled"] != 1.0 {
		t.Errorf("team's stats = %v", r)
	}
}

// TestExtendDays: the team extends any line by days; a reseller that pays
// per package does not, and nobody another's line.
func TestExtendDays(t *testing.T) {
	e, _ := setupLines(t)
	shop := e.account("shop", store.RoleReseller, nil, 20)
	k, team := e.key(shop, whmcs), e.key(e.account("ops", "owner", nil, 0), adminauth.AllScopes)
	p := e.pkg("M1", 30, 5, 1, false, true)
	l := e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, p)}, 201)
	path := fmt.Sprintf("/api/v1/lines/%d/extend", lineID(l))
	left := e.credits(shop.ID)
	e.fails(call{method: "POST", path: path, key: k, body: `{"days":10}`}, 400, httpx.CodeBadRequest)
	e.fails(call{method: "POST", path: path, key: e.key(e.account("other", store.RoleReseller, nil, 0), whmcs), body: `{"days":10}`}, 404, httpx.CodeNotFound)
	e.fails(call{method: "POST", path: path, key: team, body: `{"days":0}`}, 400, httpx.CodeBadRequest)
	e.fails(call{method: "POST", path: path, key: e.key(shop, adminauth.ReadScopes), body: `{"days":10}`}, 403, httpx.CodeScopeMissing)
	for i := 0; i < 2; i++ { // the repeat adds nothing
		got := e.ok(call{method: "POST", path: path, key: team, body: `{"days":10}`, idem: "x1"}, 200)
		if d := expOf(t, got).Sub(expOf(t, l)).Hours(); d < 239 || d > 241 || got["charged"] != 0.0 {
			t.Fatalf("extended by %v h: %v", d, got)
		}
	}
	// on an unlimited plan the reseller does too, without a charge
	var plan int
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO unlimited_plans (name, max_lines, monthly_credits) VALUES ('U', 10, 10) RETURNING id`).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO account_plans (account_id, plan_id, paid_until) VALUES ($1, $2, now() + interval '9 days')`, shop.ID, plan); err != nil {
		t.Fatal(err)
	}
	e.ok(call{method: "POST", path: path, key: k, body: `{"days":10}`}, 200)
	if left != e.credits(shop.ID) {
		t.Errorf("credits changed: %v → %v", left, e.credits(shop.ID))
	}
}

// TestRateLimitHeaders: a key's answers count down its minute, and the
// refusal says how long to wait.
func TestRateLimitHeaders(t *testing.T) {
	e := setup(t)
	k := e.key(e.account("shop", store.RoleReseller, nil, 0), adminauth.ReadScopes)
	var h map[string][]string
	for i := 0; i < 301; i++ {
		code, _, hd := e.do(call{method: "GET", path: "/api/v1/ping", key: k})
		h = hd
		if i == 0 && (code != 200 || hd.Get("X-RateLimit-Limit") != "300" || hd.Get("X-RateLimit-Remaining") != "299" || hd.Get("X-RateLimit-Reset") != "60") {
			t.Fatalf("first: %d %v", code, hd)
		}
		if i == 300 && (code != 429 || hd.Get("X-RateLimit-Remaining") != "0" || hd.Get("Retry-After") == "" || hd.Get("Retry-After") != hd.Get("X-RateLimit-Reset")) {
			t.Fatalf("over: %d %v", code, h)
		}
	}
}
