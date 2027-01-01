package apiv1

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Database tests of the reseller, connection and line activity endpoints
// (IPTVOS_TEST_DATABASE_URL), through the panel's real account handlers.

// group makes a reseller group with the API right.
func (e *env) group(name string, createSubs bool, subGroups ...int) int {
	e.t.Helper()
	if subGroups == nil {
		subGroups = []int{}
	}
	rights := map[string]json.RawMessage{}
	for k, v := range map[string]any{"api": true, "create_subs": createSubs, "sub_groups": subGroups, "delete_lines": true} {
		raw, _ := json.Marshal(v)
		rights[k] = raw
	}
	if _, err := e.pool.Exec(e.ctx, `DELETE FROM reseller_groups WHERE name = $1`, name); err != nil { // a run before
		e.t.Fatal(err)
	}
	g, err := e.st.CreateResellerGroup(e.ctx, store.GroupInput{Name: name, Rights: rights})
	if err != nil {
		e.t.Fatal(err)
	}
	return g.ID
}

func num(body map[string]any, key string) float64 { n, _ := body[key].(float64); return n }

func TestResellerEndpoints(t *testing.T) {
	e, _ := setupLines(t)
	sub := e.group("Sub", false)
	sub2 := e.group("Sub two", false)
	master := e.group("Master", true, sub, sub2)
	owner := e.account("boss", "owner", nil, 0)
	team := e.key(owner, adminauth.AllScopes)
	m := e.account("master", store.RoleReseller, nil, 100)
	if err := e.st.SetAccountGroup(e.ctx, m.ID, master); err != nil {
		t.Fatal(err)
	}
	mk := e.key(m, adminauth.AllScopes)
	mRead := e.key(m, adminauth.ReadScopes)
	mWHMCS := e.key(m, whmcs)
	pw := "a-long-test-password"

	// create: directly below the caller, in its only sub group
	made := e.ok(call{method: "POST", path: "/api/v1/resellers", key: mk, body: fmt.Sprintf(`{"username":"sub1","email":"sub1@example.com","password":"%s","notes":"first","group_id":%d}`, pw, sub)}, 201)
	s1 := made["reseller"].(map[string]any)
	sid := int64(num(s1, "id"))
	if num(s1, "parent_id") != float64(m.ID) || num(s1, "group_id") != float64(sub) || s1["direct"] != true || s1["parent_notes"] != "first" || s1["notes"] != "" || made["invited"] != false {
		t.Fatalf("created %v", made)
	}
	e.fails(call{method: "POST", path: "/api/v1/resellers", key: mk, body: fmt.Sprintf(`{"username":"sub1","email":"other@example.com","password":"%s","group_id":%d}`, pw, sub)}, 409, httpx.CodeAccountExists)
	e.fails(call{method: "POST", path: "/api/v1/resellers", key: mk, body: fmt.Sprintf(`{"username":"sub2","email":"sub2@example.com","password":"%s","group_id":%d}`, pw, master)}, 403, httpx.CodeGroupNotAllowed)
	e.fails(call{method: "POST", path: "/api/v1/resellers", key: mk, body: `{"username":"sub2","email":"sub2@example.com","password":"` + pw + `"}`}, 403, httpx.CodeGroupNotAllowed) // two groups: say which
	e.fails(call{method: "POST", path: "/api/v1/resellers", key: mk, body: fmt.Sprintf(`{"username":"sub2","email":"sub2@example.com","password":"%s","parent_id":%d}`, pw, owner.ID)}, 400, httpx.CodeBadRequest)
	s1key := e.key(&store.Admin{ID: sid}, adminauth.AllScopes)
	e.fails(call{method: "POST", path: "/api/v1/resellers", key: s1key, body: `{"username":"sub3","email":"sub3@example.com","password":"` + pw + `"}`}, 403, httpx.CodeCreateResellersOff)

	// the team places an account deeper: master sees it, but may not change it
	deep := e.ok(call{method: "POST", path: "/api/v1/resellers", key: team, body: fmt.Sprintf(`{"username":"deep","email":"deep@example.com","password":"%s","parent_id":%d}`, pw, sid)}, 201)
	did := int64(num(deep["reseller"].(map[string]any), "id"))
	list := e.ok(call{method: "GET", path: "/api/v1/resellers", key: mk}, 200)["resellers"].([]any)
	if len(list) != 2 || num(list[0].(map[string]any), "id") != float64(sid) || list[1].(map[string]any)["direct"] != false {
		t.Fatalf("master's list %v", list)
	}
	page := e.ok(call{method: "GET", path: "/api/v1/resellers?limit=1", key: mk}, 200)
	if len(page["resellers"].([]any)) != 1 || num(page, "next_after") != float64(sid) {
		t.Fatalf("page %v", page)
	}
	if l := e.ok(call{method: "GET", path: fmt.Sprintf("/api/v1/resellers?parent_id=%d", sid), key: mk}, 200)["resellers"].([]any); len(l) != 1 {
		t.Fatalf("parent filter %v", l)
	}
	if l := e.ok(call{method: "GET", path: "/api/v1/resellers", key: team}, 200)["resellers"].([]any); len(l) != 3 {
		t.Fatalf("team's list %v", l)
	}
	e.ok(call{method: "GET", path: fmt.Sprintf("/api/v1/resellers/%d", did), key: mk}, 200)
	e.fails(call{method: "PATCH", path: fmt.Sprintf("/api/v1/resellers/%d", did), key: mk, body: `{"notes":"x"}`}, 404, httpx.CodeNotFound)
	e.fails(call{method: "GET", path: fmt.Sprintf("/api/v1/resellers/%d", m.ID), key: s1key}, 404, httpx.CodeNotFound)
	e.fails(call{method: "GET", path: fmt.Sprintf("/api/v1/resellers/%d", m.ID), key: mk}, 404, httpx.CodeNotFound) // never itself

	// credits: hand down, take back, not more than there is
	got := e.ok(call{method: "POST", path: fmt.Sprintf("/api/v1/resellers/%d/credits", sid), key: mk, body: `{"amount":30.5,"note":"top-up"}`, idem: "give-1"}, 200)
	if num(got["reseller"].(map[string]any), "credits") != 30.5 || num(got, "your_credits") != 69.5 {
		t.Fatalf("give %v", got)
	}
	e.ok(call{method: "POST", path: fmt.Sprintf("/api/v1/resellers/%d/credits", sid), key: mk, body: `{"amount":30.5,"note":"top-up"}`, idem: "give-1"}, 200) // a retry
	if e.credits(sid) != 30.5 || e.credits(m.ID) != 69.5 {
		t.Fatalf("retry charged twice: %v / %v", e.credits(sid), e.credits(m.ID))
	}
	e.ok(call{method: "POST", path: fmt.Sprintf("/api/v1/resellers/%d/credits", sid), key: mk, body: `{"amount":-10}`}, 200)
	if e.credits(sid) != 20.5 || e.credits(m.ID) != 79.5 {
		t.Fatalf("take back: %v / %v", e.credits(sid), e.credits(m.ID))
	}
	e.fails(call{method: "POST", path: fmt.Sprintf("/api/v1/resellers/%d/credits", sid), key: mk, body: `{"amount":-100}`}, 409, httpx.CodeInsufficientCredits)
	e.fails(call{method: "POST", path: fmt.Sprintf("/api/v1/resellers/%d/credits", sid), key: mk, body: `{"amount":0}`}, 400, httpx.CodeInvalidAmount)
	e.fails(call{method: "POST", path: fmt.Sprintf("/api/v1/resellers/%d/credits", sid), key: mk, body: `{"amount":500}`}, 409, httpx.CodeInsufficientCredits)
	if got := e.ok(call{method: "POST", path: fmt.Sprintf("/api/v1/resellers/%d/credits", sid), key: team, body: `{"amount":5}`}, 200); got["your_credits"] != nil {
		t.Fatalf("team grant %v", got)
	}

	// change: sign-in off, notes, pause; a pause of the team stays the team's
	ch := e.ok(call{method: "PATCH", path: fmt.Sprintf("/api/v1/resellers/%d", sid), key: mk, body: `{"disabled":true,"parent_notes":"late payer"}`}, 200)
	if ch["disabled"] != true || ch["parent_notes"] != "late payer" {
		t.Fatalf("patch %v", ch)
	}
	e.ok(call{method: "PATCH", path: fmt.Sprintf("/api/v1/resellers/%d", sid), key: team, body: `{"lines_paused":true}`}, 200)
	e.fails(call{method: "PATCH", path: fmt.Sprintf("/api/v1/resellers/%d", sid), key: mk, body: `{"lines_paused":false}`}, 403, httpx.CodeLinesPausedByTeam)
	e.fails(call{method: "PATCH", path: fmt.Sprintf("/api/v1/resellers/%d", sid), key: mk, body: fmt.Sprintf(`{"group_id":%d}`, master)}, 403, httpx.CodeGroupNotAllowed)
	// a refused part changes nothing: the group stays when the pause is the team's
	e.fails(call{method: "PATCH", path: fmt.Sprintf("/api/v1/resellers/%d", sid), key: mk, body: fmt.Sprintf(`{"group_id":%d,"lines_paused":false}`, sub2)}, 403, httpx.CodeLinesPausedByTeam)
	if x, _ := e.st.AdminByID(e.ctx, sid); x.GroupID == nil || *x.GroupID != sub {
		t.Fatalf("group changed by a refused call: %v", x.GroupID)
	}
	if ch := e.ok(call{method: "PATCH", path: fmt.Sprintf("/api/v1/resellers/%d", sid), key: team, body: fmt.Sprintf(`{"group_id":%d,"lines_paused":false}`, master)}, 200); num(ch, "group_id") != float64(master) || ch["lines_paused"] != false {
		t.Fatalf("team patch %v", ch)
	}

	// prices
	p1 := e.pkg("Month", 30, 5, 1, false, true)
	pr := e.ok(call{method: "GET", path: fmt.Sprintf("/api/v1/resellers/%d/prices", sid), key: mk}, 200)["prices"].([]any)
	if len(pr) != 1 || pr[0].(map[string]any)["credits"] != nil || num(pr[0].(map[string]any), "list_credits") != 5 {
		t.Fatalf("prices %v", pr)
	}
	pr = e.ok(call{method: "PUT", path: fmt.Sprintf("/api/v1/resellers/%d/prices", sid), key: mk, body: fmt.Sprintf(`{"prices":[{"package_id":%d,"credits":4.5}]}`, p1)}, 200)["prices"].([]any)
	if num(pr[0].(map[string]any), "credits") != 4.5 {
		t.Fatalf("set prices %v", pr)
	}
	if c, err := e.st.PriceFor(e.ctx, sid, &store.Package{ID: p1, Credits: credit.Whole(5)}); err != nil || c != credit.Amount(45) {
		t.Fatalf("price in the store %v %v", c, err)
	}
	e.fails(call{method: "PUT", path: fmt.Sprintf("/api/v1/resellers/%d/prices", sid), key: mk, body: fmt.Sprintf(`{"prices":[{"package_id":%d,"credits":0}]}`, p1)}, 400, httpx.CodePriceTooLow)
	e.fails(call{method: "PUT", path: fmt.Sprintf("/api/v1/resellers/%d/prices", sid), key: mk, body: fmt.Sprintf(`{"prices":[{"package_id":%d,"credits":1},{"package_id":%d,"credits":2}]}`, p1, p1)}, 400, httpx.CodeBadRequest)
	pr = e.ok(call{method: "PUT", path: fmt.Sprintf("/api/v1/resellers/%d/prices", sid), key: mk, body: `{"prices":[]}`}, 200)["prices"].([]any)
	if pr[0].(map[string]any)["credits"] != nil {
		t.Fatalf("cleared prices %v", pr)
	}

	e.fails(call{method: "PUT", path: fmt.Sprintf("/api/v1/resellers/%d/prices", sid), key: mk, body: `{"price":[]}`}, 400, httpx.CodeBadRequest) // no prices: nothing cleared

	// only directly below: no credits or prices for the deeper account
	e.fails(call{method: "POST", path: fmt.Sprintf("/api/v1/resellers/%d/credits", did), key: mk, body: `{"amount":1}`}, 404, httpx.CodeNotFound)
	e.fails(call{method: "PUT", path: fmt.Sprintf("/api/v1/resellers/%d/prices", did), key: mk, body: `{"prices":[]}`}, 404, httpx.CodeNotFound)
	// another tree is invisible
	other := e.account("other", store.RoleReseller, nil, 50)
	ok := e.key(other, adminauth.AllScopes)
	e.fails(call{method: "GET", path: fmt.Sprintf("/api/v1/resellers/%d", sid), key: ok}, 404, httpx.CodeNotFound)
	e.fails(call{method: "POST", path: fmt.Sprintf("/api/v1/resellers/%d/credits", sid), key: ok, body: `{"amount":1}`}, 404, httpx.CodeNotFound)
	if l := e.ok(call{method: "GET", path: "/api/v1/resellers", key: ok}, 200)["resellers"].([]any); len(l) != 0 {
		t.Fatalf("other's list %v", l)
	}
	// team accounts are never resellers
	e.fails(call{method: "GET", path: fmt.Sprintf("/api/v1/resellers/%d", owner.ID), key: team}, 404, httpx.CodeNotFound)

	// scopes: account:read reads, account:admin changes, a WHMCS key does neither
	e.ok(call{method: "GET", path: "/api/v1/resellers", key: mRead}, 200)
	e.fails(call{method: "POST", path: fmt.Sprintf("/api/v1/resellers/%d/credits", sid), key: mRead, body: `{"amount":1}`}, 403, httpx.CodeScopeMissing)
	e.fails(call{method: "GET", path: "/api/v1/resellers", key: mWHMCS}, 403, httpx.CodeScopeMissing)

	// a staff account needs the accounts right
	staff := e.account("helper", "staff", nil, 0)
	if err := e.st.SetAdminPermissions(e.ctx, staff.ID, map[string]string{"lines": "write"}); err != nil {
		t.Fatal(err)
	}
	e.fails(call{method: "GET", path: "/api/v1/resellers", key: e.key(staff, adminauth.AllScopes)}, 403, httpx.CodeForbidden)
	reader := e.account("reader", "staff", nil, 0)
	if err := e.st.SetAdminPermissions(e.ctx, reader.ID, map[string]string{"accounts": "read"}); err != nil {
		t.Fatal(err)
	}
	rk := e.key(reader, adminauth.AllScopes)
	e.ok(call{method: "GET", path: fmt.Sprintf("/api/v1/resellers/%d", sid), key: rk}, 200)
	e.fails(call{method: "POST", path: fmt.Sprintf("/api/v1/resellers/%d/credits", sid), key: rk, body: `{"amount":1}`}, 403, httpx.CodeForbidden)
	viewer := e.key(e.account("watcher", "viewer", nil, 0), adminauth.AllScopes)
	e.ok(call{method: "GET", path: "/api/v1/resellers", key: viewer}, 200)
	e.fails(call{method: "PATCH", path: fmt.Sprintf("/api/v1/resellers/%d", sid), key: viewer, body: `{"notes":"x"}`}, 403, httpx.CodeForbidden)
}

func TestConnectionsAndActivity(t *testing.T) {
	e, _ := setupLines(t)
	m := e.account("master", store.RoleReseller, nil, 0)
	other := e.account("other", store.RoleReseller, nil, 0)
	mk := e.key(m, adminauth.AllScopes)
	ok := e.key(other, adminauth.AllScopes)
	id := m.ID
	u, err := e.st.CreateUser(e.ctx, store.NewUser{Username: "watcher", PasswordHash: "x", Status: "active", MaxConnections: 1, OwnerID: &id}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.TouchLineIP(e.ctx, u.ID, "198.51.100.7", "DE", "TestPlayer/1.0", nil); err != nil {
		t.Fatal(err)
	}
	act := e.ok(call{method: "GET", path: fmt.Sprintf("/api/v1/lines/%d/activity", u.ID), key: mk}, 200)
	addrs := act["addresses"].([]any)
	if len(addrs) != 1 || addrs[0].(map[string]any)["ip"] != "198.51.100.7" || addrs[0].(map[string]any)["country"] != "DE" {
		t.Fatalf("activity %v", act)
	}
	e.fails(call{method: "GET", path: fmt.Sprintf("/api/v1/lines/%d/activity", u.ID), key: ok}, 404, httpx.CodeNotFound)

	// no stream servers in the test: nobody watches
	if c := e.ok(call{method: "GET", path: "/api/v1/connections", key: mk}, 200)["connections"].([]any); len(c) != 0 {
		t.Fatalf("connections %v", c)
	}
	e.fails(call{method: "GET", path: "/api/v1/connections?line_id=x", key: mk}, 400, httpx.CodeBadRequest)
	e.fails(call{method: "DELETE", path: "/api/v1/connections/abc", key: mk}, 404, httpx.CodeNotFound)
	e.fails(call{method: "DELETE", path: "/api/v1/connections/abc", key: e.key(m, adminauth.ReadScopes)}, 403, httpx.CodeScopeMissing)
}
