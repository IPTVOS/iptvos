package store

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestImportXUIResellers: XUI's reseller groups are created with their
// permissions and packages or matched by name; resellers are created under
// their parent here at any depth, in their XUI group or the preset group of
// their level, take over an existing reseller of the same name, get a
// placeholder address when theirs is missing or used, keep their credits
// as a grant, and take the lines an earlier run gave the operator.
func TestImportXUIResellers(t *testing.T) {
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
	const src = "xui.one:test-resellers"
	cleanup := func() {
		// deepest first: an account with accounts below it cannot go
		rows, _ := pool.Query(ctx, `WITH RECURSIVE d AS (
				SELECT id, 0 AS depth FROM admins WHERE parent_id IS NULL
				UNION ALL SELECT a.id, d.depth + 1 FROM admins a JOIN d ON a.parent_id = d.id)
			SELECT a.id FROM admins a JOIN d ON d.id = a.id WHERE a.username LIKE 'xuitr-%' ORDER BY d.depth DESC`)
		var ids []int64
		for rows.Next() {
			var id int64
			_ = rows.Scan(&id)
			ids = append(ids, id)
		}
		rows.Close()
		for _, id := range ids {
			_ = s.DeleteAdmin(ctx, id, nil)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE username LIKE 'xuitr-%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM domains WHERE host = 'xuitr-dom.example.com'`)
		_, _ = pool.Exec(ctx, `DELETE FROM bouquets WHERE name LIKE 'XUI Resellers Test %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM packages WHERE name LIKE 'XUI Resellers Test %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM reseller_groups WHERE name LIKE 'xuitr %'`)
		_, _ = pool.Exec(ctx, `DELETE FROM xui_import_map WHERE source = $1`, src)
		_, _ = pool.Exec(ctx, `DELETE FROM xui_imports WHERE source = $1`, src)
	}
	cleanup()
	defer cleanup()

	// here already: a super reseller of the same name as XUI's 4, a team
	// account of the name of XUI's 5, an address and a domain in use
	if _, err := s.CreateAdmin(ctx, NewAdmin{Username: "xuitr-existing", Email: "xuitr-existing@example.com", PasswordHash: "x", Role: RoleReseller}); err != nil {
		t.Fatal(err)
	}
	// a reseller of the name of XUI's 10 with another address: not the same one
	if _, err := s.CreateAdmin(ctx, NewAdmin{Username: "xuitr-existing2", Email: "xuitr-e2@example.com", PasswordHash: "x", Role: RoleReseller}); err != nil {
		t.Fatal(err)
	}
	// a group of the name of XUI's group 21 (other case): used as it is
	if _, err := pool.Exec(ctx, `INSERT INTO reseller_groups (name, rights) VALUES ('xuitr Matched', '{"create_subs": false, "brand": true}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO domains (host, roles) VALUES ('xuitr-dom.example.com', '{customer}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAdmin(ctx, NewAdmin{Username: "xuitr-staff", Email: "xuitr-taken@example.com", PasswordHash: "x", Role: "admin", DNS: "https://xuitr-taken.example.com"}); err != nil {
		t.Fatal(err)
	}

	bqs := []XUIBouquet{{XUIID: 1, Name: "XUI Resellers Test Full"}}
	lines := []XUILine{
		{XUIID: 1, Username: "xuitr-line1", Password: "pass1", PasswordEnc: "e1", Status: "active", Bouquets: []int{1}, Kind: "line", ResellerLine: true, MemberXUIID: 1},
		{XUIID: 2, Username: "xuitr-line2", Password: "pass2", PasswordEnc: "e2", Status: "active", Bouquets: []int{1}, Kind: "line", ResellerLine: true, MemberXUIID: 4},
		{XUIID: 3, Username: "xuitr-line3", Password: "pass3", PasswordEnc: "e3", Status: "active", Bouquets: []int{1}, Kind: "line"},
	}
	hash := func(p string) (string, error) { return "hash:" + p, nil }
	// run 1: lines only, so they are the operator's
	if _, err := s.ImportXUICatalog(ctx, XUICatalog{Source: src, Sections: []string{"bouquets", "lines"}, Bouquets: bqs, Lines: lines, HashPassword: hash}); err != nil {
		t.Fatal(err)
	}

	pkgs := []XUIPackage{
		{XUIID: 1, Name: "XUI Resellers Test Month", DurationDays: 30, Credits: 1, MaxConnections: 1, Enabled: true, Bouquets: []int{1}},
		{XUIID: 2, Name: "XUI Resellers Test Year", DurationDays: 365, Credits: 10, MaxConnections: 1, Enabled: true, Bouquets: []int{1}},
	}
	two := 2
	groups := []XUIResellerGroup{
		// top's and mid's group: creates accounts in its own group and in 22
		{XUIID: 20, Name: "xuitr Masters", CreateSubs: true, SubGroups: []int{20, 22}, DeleteLines: true, Brand: true, API: true, Packages: []int{2}},
		{XUIID: 21, Name: "XUITR MATCHED", CreateSubs: true, Packages: []int{1}},
		// low's group: no packages that moved
		{XUIID: 22, Name: "xuitr Low", TrialsPerDay: &two, Packages: []int{9}},
	}
	resellers := []XUIReseller{
		{XUIID: 1, GroupXUIID: 20, Username: "xuitr-top", Email: "xuitr-top@example.com", Depth: 1, Credits: 50, Enabled: true, DNS: "http://xuitr-top.example.com", Notes: "n1", Lines: []int64{1}},
		{XUIID: 4, Username: "xuitr-existing", Email: "xuitr-existing@example.com", Depth: 1, Credits: 99, Enabled: true, Lines: []int64{2}},
		{XUIID: 10, Username: "xuitr-existing2", Email: "xuitr-other@example.com", Depth: 1, Enabled: true},
		{XUIID: 11, Username: "xuitr-dom", Email: "xuitr-dom@example.com", Depth: 1, Enabled: true, DNS: "https://xuitr-dom.example.com"},
		{XUIID: 12, Username: "xuitr-baddns", Email: "xuitr-baddns@example.com", Depth: 1, Enabled: true, DNSInvalid: true},
		{XUIID: 5, Username: "XUITR-STAFF", Depth: 1, Credits: 5, Enabled: true},
		{XUIID: 7, Username: "xuitr-panel", Email: "xuitr-panel@example.com", Depth: 1, Enabled: true, DNS: "https://panel.example.com"},
		{XUIID: 9, Username: "xuitr-dnstaken", Email: "xuitr-dnstaken@example.com", Depth: 1, Enabled: true, DNS: "http://xuitr-taken.example.com:8080"},
		{XUIID: 2, GroupXUIID: 20, Username: "xuitr-mid", Depth: 2, ParentXUIID: 1, Enabled: false},
		{XUIID: 6, GroupXUIID: 21, Username: "xuitr-orphan", Email: "xuitr-orphan@example.com", Depth: 2, ParentXUIID: 5, Enabled: true},
		{XUIID: 8, Username: "xuitr-underexisting", Email: "xuitr-ue@example.com", Depth: 2, ParentXUIID: 4, Enabled: true},
		{XUIID: 3, GroupXUIID: 22, Username: "xuitr-low", Email: "xuitr-taken@example.com", Depth: 3, ParentXUIID: 2, Enabled: true, DNS: "http://xuitr-low.example.com", Lines: []int64{4}},
		{XUIID: 13, Username: "xuitr-deeper", Email: "xuitr-deeper@example.com", Depth: 4, ParentXUIID: 3, Enabled: true}, // the fourth level
	}
	lines = append(lines, XUILine{XUIID: 4, Username: "xuitr-line4", Password: "pass4", PasswordEnc: "e4", Status: "active", Bouquets: []int{1}, Kind: "line", ResellerLine: true, MemberXUIID: 3})
	c := XUICatalog{Source: src, Sections: []string{"bouquets", "packages", "resellers", "lines"}, Bouquets: bqs, Packages: pkgs, ResellerGroups: groups, Resellers: resellers, Lines: lines,
		HashPassword: hash, PanelURL: "https://panel.example.com/", LineLang: "de"}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// a dry run counts and writes nothing
	ledger := count(`SELECT count(*) FROM credit_log`)
	c.DryRun = true
	res, err := s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM admins WHERE username LIKE 'xuitr-%'`); n != 3 || res.Counts["resellers"]["created"] != 10 || res.Counts["resellers"]["credits"] != 50 {
		t.Fatalf("dry run: %d accounts, %v", n, res.Counts)
	}
	if n := count(`SELECT count(*) FROM credit_log`); n != ledger {
		t.Fatalf("dry run booked %d", n-ledger)
	}

	c.DryRun = false
	res, err = s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"created": 10, "matched": 1, "username_taken": 2, "email_placeholder": 2, "dns_dropped": 5, "tier_changed": 1,
		"disabled": 1, "credits": 50, "lines_assigned": 2, "groups_created": 2, "groups_matched": 1, "group_all_packages": 1}
	for k, v := range want {
		if res.Counts["resellers"][k] != v {
			t.Fatalf("resellers %s = %d, want %d (%v)", k, res.Counts["resellers"][k], v, res.Counts["resellers"])
		}
	}
	if res.Counts["lines"]["created"] != 1 || res.Counts["lines"]["for_reseller"] != 1 || res.Counts["lines"]["already"] != 3 {
		t.Fatalf("lines %v", res.Counts["lines"])
	}

	type acc struct {
		role, group, parent, email, dns, notes, password, lang string
		disabled                                               bool
		credits                                                int
	}
	get := func(name string) acc {
		t.Helper()
		var a acc
		if err := pool.QueryRow(ctx, `SELECT a.role, COALESCE((SELECT g.name FROM reseller_groups g WHERE g.id = a.group_id), ''), COALESCE(p.username, ''), a.email, a.dns, a.notes, a.password, a.lang_preference, a.disabled, a.credits
			FROM admins a LEFT JOIN admins p ON p.id = a.parent_id WHERE a.username = $1`, name).
			Scan(&a.role, &a.group, &a.parent, &a.email, &a.dns, &a.notes, &a.password, &a.lang, &a.disabled, &a.credits); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return a
	}
	top := get("xuitr-top")
	if top.role != RoleReseller || top.group != "xuitr Masters" || top.parent != "" || top.email != "xuitr-top@example.com" || top.dns != "http://xuitr-top.example.com" ||
		top.notes != "n1" || top.credits != 50 || top.lang != "de" || top.password == "" || top.password == "!" {
		t.Fatalf("top %+v", top)
	}
	if mid := get("xuitr-mid"); mid.role != RoleReseller || mid.group != "xuitr Masters" || mid.parent != "xuitr-top" || mid.email != "xuitr-mid@"+XUIEmailDomain || !mid.disabled {
		t.Fatalf("mid %+v", mid)
	}
	// in a group without the brand permission it takes no domain; its address is used by the team account
	if low := get("xuitr-low"); low.group != "xuitr Low" || low.parent != "xuitr-mid" || low.email != "xuitr-low@"+XUIEmailDomain || low.dns != "" {
		t.Fatalf("low %+v", low)
	}
	// the parent of XUI's 6 did not move: it is on top, in the matched group
	if o := get("xuitr-orphan"); o.group != "xuitr Matched" || o.parent != "" {
		t.Fatalf("orphan %+v", o)
	}
	if ue := get("xuitr-underexisting"); ue.group != GroupReseller || ue.parent != "xuitr-existing" {
		t.Fatalf("under existing %+v", ue)
	}
	// the fourth level keeps its place: below low, without an XUI group in the deepest preset group
	if d := get("xuitr-deeper"); d.group != GroupSubreseller || d.parent != "xuitr-low" {
		t.Fatalf("deeper %+v", d)
	}
	// the groups: created with XUI's permissions, its packages as they are
	// here (low's none: all), sub-resellers in the groups here; the matched
	// one as it was
	rights := func(name string) string {
		t.Helper()
		var r string
		if err := pool.QueryRow(ctx, `SELECT (g.rights - 'sub_groups' - 'packages' || jsonb_build_object(
				'subs', (SELECT COALESCE(jsonb_agg(s.name ORDER BY s.name), '[]') FROM reseller_groups s WHERE s.id IN (SELECT jsonb_array_elements_text(g.rights->'sub_groups')::int)),
				'pkgs', (SELECT COALESCE(jsonb_agg(p.name ORDER BY p.name), '[]') FROM packages p WHERE p.id IN (SELECT jsonb_array_elements_text(g.rights->'packages')::int))))::text
			FROM reseller_groups g WHERE g.name = $1`, name).Scan(&r); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return r
	}
	for name, want := range map[string]string{
		"xuitr Masters": `{"api": true, "pkgs": ["XUI Resellers Test Year"], "subs": ["xuitr Low", "xuitr Masters"], "brand": true, "create_subs": true, "delete_lines": true, "trials_per_day": null, "trials_max_active": null}`,
		"xuitr Low":     `{"api": false, "pkgs": [], "subs": [], "brand": false, "create_subs": false, "delete_lines": false, "trials_per_day": 2, "trials_max_active": null}`,
		"xuitr Matched": `{"pkgs": [], "subs": [], "brand": true, "create_subs": false}`,
	} {
		if got := rights(name); got != want {
			t.Errorf("%s rights\n%s\nwant\n%s", name, got, want)
		}
	}
	// the panel's own domain and domains in use are left out
	if get("xuitr-panel").dns != "" || get("xuitr-dnstaken").dns != "" || get("xuitr-dom").dns != "" || get("xuitr-baddns").dns != "" {
		t.Fatal("a taken domain was kept")
	}
	// the existing reseller is as it was: no credits, same address
	if e := get("xuitr-existing"); e.credits != 0 || e.email != "xuitr-existing@example.com" {
		t.Fatalf("existing %+v", e)
	}
	if n := count(`SELECT count(*) FROM credit_log WHERE account_id = (SELECT id FROM admins WHERE username = 'xuitr-top') AND delta = 50 AND note = 'XUI import' AND reason = 'topup'`); n != 1 {
		t.Fatalf("ledger rows %d", n)
	}
	// the lines: 1 to top, 2 to the existing reseller, 3 stays the operator's, 4 created for low
	owners := map[string]string{"xuitr-line1": "xuitr-top", "xuitr-line2": "xuitr-existing", "xuitr-line3": "", "xuitr-line4": "xuitr-low"}
	for line, owner := range owners {
		var got string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(a.username, '') FROM users u LEFT JOIN admins a ON a.id = u.owner_id WHERE u.username = $1`, line).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != owner {
			t.Fatalf("%s owner %q, want %q", line, got, owner)
		}
	}

	// a second run: everything is there; a line the operator took back stays the operator's
	if _, err := pool.Exec(ctx, `UPDATE users SET owner_id = NULL WHERE username = 'xuitr-line1'`); err != nil {
		t.Fatal(err)
	}
	res, err = s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Counts["resellers"]; r["already"] != 11 || r["created"] != 0 || r["credits"] != 0 || r["lines_assigned"] != 0 || r["groups_created"] != 0 || r["groups_matched"] != 0 {
		t.Fatalf("second run %v", r)
	}
	if n := count(`SELECT count(*) FROM users WHERE username = 'xuitr-line1' AND owner_id IS NULL`); n != 1 {
		t.Fatal("a later run took the line back")
	}

	// XUI changed since: top got 10 credits, mid was enabled; the existing
	// reseller's credits are not XUI's
	c.Resellers[0].Credits, c.Resellers[8].Enabled, c.Resellers[1].Credits = 60, true, 120
	res, err = s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Counts["resellers"]; r["changed"] != 2 || r["already"] != 9 || r["credits"] != 10 || r["credits_taken"] != 0 {
		t.Fatalf("third run %v", r)
	}
	if top, mid, e := get("xuitr-top"), get("xuitr-mid"), get("xuitr-existing"); top.credits != 60 || mid.disabled || e.credits != 0 {
		t.Fatalf("third run: top %+v mid %+v existing %+v", top, mid, e)
	}
	// XUI took top's 60; 45 of them were spent here meanwhile: the 15 left go
	var topID int64
	if err := pool.QueryRow(ctx, `SELECT id FROM admins WHERE username = 'xuitr-top'`).Scan(&topID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdjustCredits(ctx, topID, Grant{Amount: -45}); err != nil {
		t.Fatal(err)
	}
	c.Resellers[0].Credits = 0
	res, err = s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Counts["resellers"]; r["changed"] != 1 || r["credits_taken"] != 15 || r["credits"] != 0 {
		t.Fatalf("fourth run %v", r)
	}
	if top := get("xuitr-top"); top.credits != 0 {
		t.Fatalf("fourth run: top %+v", top)
	}
	runs, err := s.XUIImportRuns(ctx, 1)
	if err != nil || len(runs) != 1 || runs[0].Counts["resellers"]["credits_taken"] != 15 || runs[0].Items != nil {
		t.Fatalf("runs %v %+v", err, runs)
	}
	// XUI disabled mid again; a reseller imported before states were kept
	// (state NULL) is left alone, as an account that may have been here
	c.Resellers[8].Enabled = false
	c.Resellers[3].Credits = 40 // xuitr-dom
	if _, err := pool.Exec(ctx, `UPDATE xui_import_map SET state = NULL WHERE source = $1 AND kind = 'reseller' AND xui_id = 11`, src); err != nil {
		t.Fatal(err)
	}
	res, err = s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Counts["resellers"]; r["changed"] != 1 || r["credits"] != 0 {
		t.Fatalf("fifth run %v", r)
	}
	if mid, dom := get("xuitr-mid"), get("xuitr-dom"); !mid.disabled || dom.credits != 0 {
		t.Fatalf("fifth run: mid %+v dom %+v", mid, dom)
	}
	if again, err := s.ImportXUICatalog(ctx, c); err != nil || again.Counts["resellers"]["credits"] != 0 || again.Counts["resellers"]["changed"] != 0 {
		t.Fatalf("sixth run %v %v", err, again.Counts["resellers"])
	}
	// a state saved before credits had a decimal place holds XUI's balance
	// rounded to whole credits: the first run after the update books no
	// ±0.x for the rounding, keeps XUI's tenths, and books later changes
	topLog := func() int {
		return count(`SELECT count(*) FROM credit_log WHERE account_id = (SELECT id FROM admins WHERE username = 'xuitr-top')`)
	}
	c.Resellers[0].Credits = 123 // 12.3 credits in XUI
	if _, err := s.ImportXUICatalog(ctx, c); err != nil {
		t.Fatal(err)
	}
	before, topBal := topLog(), get("xuitr-top").credits
	if _, err := pool.Exec(ctx, `UPDATE xui_import_map SET state = jsonb_build_object('credits', 12, 'enabled', (state->>'enabled')::boolean)
		WHERE source = $1 AND kind = 'reseller' AND xui_id = $2`, src, c.Resellers[0].XUIID); err != nil {
		t.Fatal(err)
	}
	res, err = s.ImportXUICatalog(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Counts["resellers"]; r["credits"] != 0 || r["credits_taken"] != 0 || topLog() != before || get("xuitr-top").credits != topBal {
		t.Fatalf("rounded state: a booking for the rounding %v", r)
	}
	var st string
	if err := pool.QueryRow(ctx, `SELECT state::text FROM xui_import_map WHERE source = $1 AND kind = 'reseller' AND xui_id = $2`, src, c.Resellers[0].XUIID).Scan(&st); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st, `"credits": 12.3`) || !strings.Contains(st, `"tenths": true`) {
		t.Fatalf("state not moved to tenths: %s", st)
	}
	c.Resellers[0].Credits = 128 // XUI added 0.5 since: booked
	if res, err = s.ImportXUICatalog(ctx, c); err != nil || res.Counts["resellers"]["credits"] != 5 || topLog() != before+1 {
		t.Fatalf("a change after the move: %v %v", err, res.Counts["resellers"])
	}

	// the fourth run's report names the account changed
	run, err := s.XUIImportRun(ctx, runs[0].ID)
	if err != nil || len(run.Items) != 3 || run.Items[0].Name != "xuitr-top" || run.Items[0].What != "changed" || run.Items[0].Detail != "credits" { // and the two taken names
		t.Fatalf("run %v %+v", err, run)
	}
}
