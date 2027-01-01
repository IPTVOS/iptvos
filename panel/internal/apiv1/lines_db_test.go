package apiv1

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/admin"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/plans"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// Database tests of the v1 endpoints, through the panel's real line
// handlers (IPTVOS_TEST_DATABASE_URL).

// setupLines: the v1 API with the panel's line handlers and webhooks.
func setupLines(t *testing.T) (*env, *secure.Box) {
	e := prepare(t)
	box, err := secure.NewBox("apiv1-test-secret-key")
	if err != nil {
		t.Fatal(err)
	}
	adm := admin.New(&config.Config{SecretKey: "apiv1-test-secret-key"}, e.b, e.log, auth.NewService(e.st, e.c), e.st, e.c,
		nil, e.guard, nil, e.set, nil, nil, nil, nil, nil, nil, nil)
	hooks := webhooks.New(e.st, box, e.log)
	adm.SetWebhooks(hooks)
	adm.SetPlans(plans.New(e.st, e.set, e.log))
	ctx, cancel := context.WithCancel(e.ctx)
	t.Cleanup(cancel)
	go hooks.Run(ctx)
	a := New(e.guard, e.st, e.b, e.log, "v1.2.3")
	a.SetLines(adm.Lines())
	a.Register(e.mux)
	e.api = a
	e.h = a.NotFound(e.mux, e.mux)
	return e, box
}

func (e *env) pkg(name string, days, credits, conns int, trial, enabled bool) int {
	e.t.Helper()
	var id int
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO packages (name, duration_days, max_connections, credits, is_trial, enabled)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, name, days, conns, credit.Whole(int64(credits)), trial, enabled).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// ok runs a call that must answer want and returns its body.
func (e *env) ok(c call, want int) map[string]any {
	e.t.Helper()
	code, body, _ := e.do(c)
	if code != want {
		e.t.Fatalf("%s %s %s: %d %v, want %d", c.method, c.path, c.body, code, body, want)
	}
	return body
}

// fails runs a call that must fail with status and the v1 code.
func (e *env) fails(c call, status int, code string) {
	e.t.Helper()
	got, body, _ := e.do(c)
	if got != status || errCode(body) != code {
		e.t.Fatalf("%s %s %s: %d %v, want %d %s", c.method, c.path, c.body, got, body, status, code)
	}
}

func expOf(t *testing.T, line map[string]any) time.Time {
	t.Helper()
	s, _ := line["exp_date"].(string)
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatalf("exp_date %q: %v", s, err)
	}
	return v
}

func lineID(line map[string]any) int64 { n, _ := line["id"].(float64); return int64(n) }

func TestLineEndpoints(t *testing.T) {
	e, _ := setupLines(t)
	shop := e.account("shop", store.RoleReseller, nil, 20)
	other := e.account("other", store.RoleReseller, nil, 10)
	k, ko := e.key(shop, whmcs), e.key(other, whmcs)
	monthly := e.pkg("Monthly", 30, 2, 1, false, true)
	premium := e.pkg("Premium", 30, 6, 2, false, true)
	off := e.pkg("Retired", 30, 1, 1, false, false)
	e.pkg("Trial", 1, 0, 1, true, true)

	// packages and credits
	body := e.ok(call{method: "GET", path: "/api/v1/packages", key: k}, 200)
	list, _ := body["packages"].([]any)
	if len(list) != 3 {
		t.Fatalf("packages = %v, want the 3 enabled ones", body)
	}
	if body := e.ok(call{method: "GET", path: "/api/v1/credits", key: k}, 200); body["credits"] != float64(20) || body["credits_low_at"] != float64(0) {
		t.Fatalf("credits = %v", body)
	}

	// create: the package's days and credits; a generated username
	line := e.ok(call{method: "POST", path: "/api/v1/lines", key: k, idem: "whmcs:1:create:1",
		body: fmt.Sprintf(`{"package_id":%d,"external_ref":"svc-1","notes":"WHMCS 1","unknown_field":true}`, monthly)}, 201)
	id := lineID(line)
	if line["status"] != "active" || line["kind"] != "line" || line["package_name"] != "Monthly" || line["external_ref"] != "svc-1" || line["username"] == "" || e.credits(shop.ID) != 18 {
		t.Fatalf("created %v, credits %v", line, e.credits(shop.ID))
	}
	if d := time.Until(expOf(t, line)); d < 29*24*time.Hour || d > 30*24*time.Hour {
		t.Fatalf("expiry in %v, want 30 days", d)
	}
	path := fmt.Sprintf("/api/v1/lines/%d", id)
	e.fails(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d,"external_ref":"svc-1"}`, monthly)}, 409, httpx.CodeExternalRefTaken)
	e.fails(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d,"username":%q}`, monthly, line["username"])}, 409, httpx.CodeUsernameTaken)
	e.fails(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, off)}, 409, httpx.CodePackageDisabled)
	e.fails(call{method: "POST", path: "/api/v1/lines", key: k, body: `{"kind":"box"}`}, 400, httpx.CodeBadRequest)
	if got := e.credits(shop.ID); got != 18 {
		t.Fatalf("failed creates charged: credits %v", got)
	}
	mag := e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d,"kind":"mag","mac":"00:1a:79:00:00:01"}`, monthly)}, 201)
	if macs, _ := mag["macs"].([]any); mag["kind"] != "mag" || len(macs) != 1 || macs[0] != "00:1A:79:00:00:01" {
		t.Fatalf("MAG line = %v", mag)
	}
	e.fails(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d,"kind":"mag","mac":"00:1A:79:00:00:01"}`, monthly)}, 409, httpx.CodeMACTaken)
	if got := e.credits(shop.ID); got != 16 {
		t.Fatalf("credits after the MAG line = %v, want 16", got)
	}

	// find and read: only the account's own lines
	found := e.ok(call{method: "GET", path: "/api/v1/lines?external_ref=svc-1", key: k}, 200)
	if l, _ := found["lines"].([]any); len(l) != 1 || lineID(l[0].(map[string]any)) != id {
		t.Fatalf("find by external_ref = %v", found)
	}
	if l, _ := e.ok(call{method: "GET", path: "/api/v1/lines?external_ref=svc-1", key: ko}, 200)["lines"].([]any); len(l) != 0 {
		t.Fatalf("another account finds the line: %v", l)
	}
	// an account below may use the same external_ref: own tells the lines apart
	sub := e.account("sub", store.RoleReseller, &shop.ID, 5)
	subLine := lineID(e.ok(call{method: "POST", path: "/api/v1/lines", key: e.key(sub, whmcs), body: fmt.Sprintf(`{"package_id":%d,"external_ref":"svc-1"}`, monthly)}, 201))
	team := e.account("team", "admin", nil, 0)
	for _, c := range []struct {
		key string
		own map[int64]bool
	}{
		{k, map[int64]bool{id: true, subLine: false}},
		{e.key(team, whmcs), map[int64]bool{id: false, subLine: false}}, // the team: no reseller's line is its own
	} {
		l, _ := e.ok(call{method: "GET", path: "/api/v1/lines?external_ref=svc-1", key: c.key}, 200)["lines"].([]any)
		got := map[int64]bool{}
		for _, x := range l {
			m := x.(map[string]any)
			got[lineID(m)], _ = m["own"].(bool)
		}
		if fmt.Sprint(got) != fmt.Sprint(c.own) {
			t.Fatalf("own of the lines with svc-1 = %v, want %v", got, c.own)
		}
	}
	e.fails(call{method: "GET", path: "/api/v1/lines?status=gone", key: k}, 400, httpx.CodeBadRequest)
	e.fails(call{method: "GET", path: path, key: ko}, 404, httpx.CodeNotFound)
	e.fails(call{method: "POST", path: path + "/suspend", key: ko, body: `{}`}, 404, httpx.CodeNotFound)
	if got := e.ok(call{method: "GET", path: path, key: k}, 200); lineID(got) != id {
		t.Fatalf("get = %v", got)
	}

	// access data
	acc := e.ok(call{method: "GET", path: path + "/access", key: k}, 200)
	pw1, _ := acc["password"].(string)
	if acc["kind"] != "line" || acc["username"] != line["username"] || pw1 == "" || !strings.Contains(acc["m3u_plus"].(string), pw1) {
		t.Fatalf("access = %v", acc)
	}

	// suspend / unsuspend: free, the expiry stays
	exp := expOf(t, line)
	if got := e.ok(call{method: "POST", path: path + "/suspend", key: k, idem: "whmcs:1:suspend:1", body: `{"reason":"unpaid"}`}, 200); got["status"] != "suspended" || !expOf(t, got).Equal(exp) {
		t.Fatalf("suspend = %v", got)
	}
	if got := e.ok(call{method: "POST", path: path + "/suspend", key: k, body: `{}`}, 200); got["status"] != "suspended" {
		t.Fatalf("suspend again = %v", got)
	}
	if got := e.ok(call{method: "POST", path: path + "/unsuspend", key: k, body: `{}`}, 200); got["status"] != "active" || e.credits(shop.ID) != 16 {
		t.Fatalf("unsuspend = %v, credits %v", got, e.credits(shop.ID))
	}

	// renew: the line's own package by default
	renewed := e.ok(call{method: "POST", path: path + "/renew", key: k, idem: "whmcs:1:renew:inv7", body: `{}`}, 200)
	if got := expOf(t, renewed).Sub(exp); got < 30*24*time.Hour-time.Second || got > 30*24*time.Hour+time.Second || e.credits(shop.ID) != 14 {
		t.Fatalf("renew moved the expiry by %v, credits %v", got, e.credits(shop.ID))
	}
	exp = expOf(t, renewed)

	// change package: an upgrade pays the difference over the 60 days left
	want := store.UpgradeCredits(2, 30, 6, 30, time.Until(exp))
	if want != 8 {
		t.Fatalf("UpgradeCredits = %d, want 8", want)
	}
	ch := e.ok(call{method: "POST", path: path + "/change-package", key: k, idem: "whmcs:1:upgrade:inv8", body: fmt.Sprintf(`{"package_id":%d}`, premium)}, 200)
	nl, _ := ch["line"].(map[string]any)
	if ch["charged"] != float64(8) || nl["package_name"] != "Premium" || nl["max_connections"] != float64(2) || !expOf(t, nl).Equal(exp) || e.credits(shop.ID) != 6 {
		t.Fatalf("upgrade = %v, credits %v", ch, e.credits(shop.ID))
	}
	// the retried upgrade charges nothing more
	if code, again, h := e.do(call{method: "POST", path: path + "/change-package", key: k, idem: "whmcs:1:upgrade:inv8", body: fmt.Sprintf(`{"package_id":%d}`, premium)}); code != 200 || h.Get(replayHeader) != "true" || again["charged"] != float64(8) || e.credits(shop.ID) != 6 {
		t.Fatalf("retried upgrade: %v %v, credits %v", code, again, e.credits(shop.ID))
	}
	// a downgrade is free and refunds nothing
	if ch := e.ok(call{method: "POST", path: path + "/change-package", key: k, body: fmt.Sprintf(`{"package_id":%d}`, monthly)}, 200); ch["charged"] != float64(0) || e.credits(shop.ID) != 6 {
		t.Fatalf("downgrade = %v, credits %v", ch, e.credits(shop.ID))
	}
	// too few credits: nothing changes
	if _, err := e.pool.Exec(e.ctx, `UPDATE admins SET credits = 30 WHERE id = $1`, shop.ID); err != nil {
		t.Fatal(err)
	}
	e.fails(call{method: "POST", path: path + "/change-package", key: k, body: fmt.Sprintf(`{"package_id":%d}`, premium)}, 409, httpx.CodeInsufficientCredits)
	if got := e.ok(call{method: "GET", path: path, key: k}, 200); got["package_name"] != "Monthly" || e.credits(shop.ID) != 3 {
		t.Fatalf("after a refused upgrade: %v, credits %v", got, e.credits(shop.ID))
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE admins SET credits = 60 WHERE id = $1`, shop.ID); err != nil {
		t.Fatal(err)
	}

	// password: a random one, the old playlists stop
	e.ok(call{method: "POST", path: path + "/password", key: k, body: `{}`}, 200)
	if pw2, _ := e.ok(call{method: "GET", path: path + "/access", key: k}, 200)["password"].(string); pw2 == "" || pw2 == pw1 {
		t.Fatalf("password unchanged: %q", pw2)
	}
	e.fails(call{method: "POST", path: path + "/password", key: k, body: `{"password":"a b"}`}, 400, httpx.CodeBadRequest)

	// a ban by the team stays
	banned := "banned"
	if _, err := e.st.UpdateUser(e.ctx, id, store.UserPatch{Status: &banned}); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"/suspend", "/unsuspend", "/renew", "/change-package"} {
		e.fails(call{method: "POST", path: path + op, key: k, body: fmt.Sprintf(`{"package_id":%d}`, premium)}, 409, httpx.CodeLineBanned)
	}
	if got := e.ok(call{method: "GET", path: path, key: k}, 200); got["status"] != "banned" {
		t.Fatalf("status = %v", got["status"])
	}

	// delete: the charges of the refund window come back (create, renew, upgrade)
	del := e.ok(call{method: "DELETE", path: path, key: k, idem: "whmcs:1:terminate:1"}, 200)
	if del["deleted"] != true || del["refunded"] != float64(2+2+8) || e.credits(shop.ID) != 6+12 {
		t.Fatalf("delete = %v, credits %v", del, e.credits(shop.ID))
	}
	e.fails(call{method: "GET", path: path, key: k}, 404, httpx.CodeNotFound)

	// scopes: a read-only key reads but does not write
	ro := e.key(shop, adminauth.ReadScopes)
	e.ok(call{method: "GET", path: fmt.Sprintf("/api/v1/lines/%d", lineID(mag)), key: ro}, 200)
	e.fails(call{method: "POST", path: fmt.Sprintf("/api/v1/lines/%d/suspend", lineID(mag)), key: ro, body: `{}`}, 403, httpx.CodeScopeMissing)
}

// TestRenewRetry: WHMCS retries a renew after a timeout with the same
// Idempotency-Key – the line is extended and charged once.
func TestRenewRetry(t *testing.T) {
	e, _ := setupLines(t)
	shop := e.account("shop", store.RoleReseller, nil, 10)
	k := e.key(shop, whmcs)
	monthly := e.pkg("Monthly", 30, 3, 1, false, true)
	line := e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, monthly)}, 201)
	renew := call{method: "POST", path: fmt.Sprintf("/api/v1/lines/%d/renew", lineID(line)), key: k, idem: "whmcs:5:renew:inv-77", body: `{}`}
	first := e.ok(renew, 200)
	for i := 0; i < 3; i++ {
		code, again, h := e.do(renew)
		if code != 200 || h.Get(replayHeader) != "true" || again["exp_date"] != first["exp_date"] {
			t.Fatalf("retry %d: %d %v replayed=%q", i, code, again, h.Get(replayHeader))
		}
	}
	got := e.ok(call{method: "GET", path: fmt.Sprintf("/api/v1/lines/%d", lineID(line)), key: k}, 200)
	if got["exp_date"] != first["exp_date"] || e.credits(shop.ID) != 10-3-3 {
		t.Fatalf("after the retries: exp %v (first renew %v), credits %v, want 4", got["exp_date"], first["exp_date"], e.credits(shop.ID))
	}
	var charges int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM credit_log WHERE account_id = $1 AND reason = 'line_extend'`, shop.ID).Scan(&charges); err != nil || charges != 1 {
		t.Fatalf("renew charges in the ledger = %d (%v), want 1", charges, err)
	}
	// a renew with too few credits changes nothing and keeps no key
	renew.idem = "whmcs:5:renew:inv-78"
	e.ok(call{method: "POST", path: renew.path, key: k, body: `{}`}, 200) // 4 → 1
	e.fails(renew, 409, httpx.CodeInsufficientCredits)
	if _, err := e.st.AdjustCredits(e.ctx, shop.ID, store.Grant{Amount: credit.Whole(3)}); err != nil {
		t.Fatal(err)
	}
	if code, _, h := e.do(renew); code != 200 || h.Get(replayHeader) != "" || e.credits(shop.ID) != 1 {
		t.Fatalf("after the top-up: %v replayed=%q credits %v", code, h.Get(replayHeader), e.credits(shop.ID))
	}
}

// TestLineWebhooks: suspend and unsuspend send line.suspended /
// line.unsuspended, a charge below the threshold credits.low – once.
func TestLineWebhooks(t *testing.T) {
	e, box := setupLines(t)
	shop := e.account("shop", store.RoleReseller, nil, 10)
	k := e.key(shop, whmcs)
	monthly := e.pkg("Monthly", 30, 3, 1, false, true)
	at := credit.Whole(5)
	if _, err := e.st.UpdateAdmin(e.ctx, shop.ID, store.AdminPatch{CreditsLowAt: &at}); err != nil {
		t.Fatal(err)
	}
	// a private address: every delivery fails at once, but each attempt is logged
	if _, err := e.st.SaveWebhook(e.ctx, 0, store.Webhook{AccountID: &shop.ID, URL: "https://127.0.0.1:9/hook", SecretEnc: box.Seal("s"), Enabled: true,
		Events: []string{"line.suspended", "line.unsuspended", "credits.low"}}); err != nil {
		t.Fatal(err)
	}
	line := e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, monthly)}, 201) // 10 → 7
	path := fmt.Sprintf("/api/v1/lines/%d", lineID(line))
	e.ok(call{method: "POST", path: path + "/renew", key: k, body: `{}`}, 200) // 7 → 4: below 5
	e.ok(call{method: "POST", path: path + "/renew", key: k, body: `{}`}, 200) // 4 → 1: below already
	e.ok(call{method: "POST", path: path + "/suspend", key: k, body: `{}`}, 200)
	e.ok(call{method: "POST", path: path + "/suspend", key: k, body: `{}`}, 200) // no change, no event
	e.ok(call{method: "POST", path: path + "/unsuspend", key: k, body: `{}`}, 200)
	want := map[string]int{"credits.low": 1, "line.suspended": 1, "line.unsuspended": 1}
	var got map[string]int
	for try := 0; try < 100; try++ {
		got = map[string]int{}
		rows, err := e.pool.Query(e.ctx, `SELECT event, count(*) FROM webhook_deliveries WHERE attempt = 1 GROUP BY event`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var ev string
			var n int
			if err := rows.Scan(&ev, &n); err != nil {
				t.Fatal(err)
			}
			got[ev] = n
		}
		rows.Close()
		if fmt.Sprint(got) == fmt.Sprint(want) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("webhook events = %v, want %v", got, want)
	}
}

// TestDecimalCredits: API v1 speaks credits with one decimal place (the
// owner's decision of 19 Dec 2026; CHANGELOG): a package of 2.5 credits is
// listed as 2.5, a line costs 2.5, the balance reads 7.5, and the ping of a
// billing system shows it the same way.
func TestDecimalCredits(t *testing.T) {
	e, _ := setupLines(t)
	shop := e.account("decshop", store.RoleReseller, nil, 10)
	k := e.key(shop, whmcs)
	half := e.pkg("Half", 30, 0, 1, false, true)
	if _, err := e.pool.Exec(e.ctx, `UPDATE packages SET credits = 25 WHERE id = $1`, half); err != nil { // 2.5 credits
		t.Fatal(err)
	}
	body := e.ok(call{method: "GET", path: "/api/v1/packages", key: k}, 200)
	list, _ := body["packages"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["credits"] != 2.5 {
		t.Fatalf("packages = %v, want credits 2.5", body)
	}
	line := e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, half)}, 201)
	if body := e.ok(call{method: "GET", path: "/api/v1/credits", key: k}, 200); body["credits"] != 7.5 || e.credits(shop.ID) != 7.5 {
		t.Fatalf("credits after a line of 2.5 = %v", body)
	}
	if body := e.ok(call{method: "GET", path: "/api/v1/ping", key: k}, 200); body["credits"] != 7.5 {
		t.Fatalf("ping = %v", body)
	}
	// an upgrade and a refund with a decimal place answer it (they ran, so a
	// 500 would make a billing system retry a change that happened)
	full := e.pkg("Full", 30, 0, 1, false, true)
	if _, err := e.pool.Exec(e.ctx, `UPDATE packages SET credits = 40 WHERE id = $1`, full); err != nil { // 4.0 credits
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/v1/lines/%d", lineID(line))
	if ch := e.ok(call{method: "POST", path: path + "/change-package", key: k, body: fmt.Sprintf(`{"package_id":%d}`, full)}, 200); ch["charged"] != 1.5 || e.credits(shop.ID) != 6 {
		t.Fatalf("upgrade 2.5 -> 4.0 over 30 days = %v, credits %v; want charged 1.5", ch["charged"], e.credits(shop.ID))
	}
	if del := e.ok(call{method: "DELETE", path: path, key: k}, 200); del["refunded"] != 4.0 || e.credits(shop.ID) != 10 {
		t.Fatalf("delete = %v, credits %v; want refunded 4", del, e.credits(shop.ID))
	}
}

// TestRenewWithBiggerPackage: the answer tells what the renewal cost – the
// package and its difference for the time left; a line without an end date is
// not renewed.
func TestRenewWithBiggerPackage(t *testing.T) {
	e, _ := setupLines(t)
	small, big := e.pkg("Renew small", 30, 2, 1, false, true), e.pkg("Renew big", 30, 6, 3, false, true)
	shop := e.account("renewbig", store.RoleReseller, nil, 40)
	k := e.key(shop, []string{adminauth.ScopeLinesRead, adminauth.ScopeLinesWrite})
	line := e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, small)}, 201) // 40 → 38
	path := fmt.Sprintf("/api/v1/lines/%d", lineID(line))
	got := e.ok(call{method: "POST", path: path + "/renew", key: k, body: `{}`}, 200) // the same package: 38 → 36
	if got["charged"] != float64(2) || e.credits(shop.ID) != 36 {
		t.Fatalf("renewed with its own package: %v, credits %v", got, e.credits(shop.ID))
	}
	// 60 days left: 6 for the period, (6 − 2) × 60/30 = 8 for the time left
	got = e.ok(call{method: "POST", path: path + "/renew", key: k, body: fmt.Sprintf(`{"package_id":%d}`, big)}, 200)
	if got["charged"] != float64(14) || got["max_connections"] != float64(3) || got["package_name"] != "Renew big" || e.credits(shop.ID) != 22 {
		t.Fatalf("renewed with the bigger package: %v, credits %v", got, e.credits(shop.ID))
	}
	// a smaller one: its price, nothing back
	got = e.ok(call{method: "POST", path: path + "/renew", key: k, body: fmt.Sprintf(`{"package_id":%d}`, small)}, 200)
	if got["charged"] != float64(2) || got["max_connections"] != float64(1) || e.credits(shop.ID) != 20 {
		t.Fatalf("renewed with the smaller package: %v, credits %v", got, e.credits(shop.ID))
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET exp_date = NULL WHERE id = $1`, lineID(line)); err != nil {
		t.Fatal(err)
	}
	e.fails(call{method: "POST", path: path + "/renew", key: k, body: `{}`}, 409, httpx.CodeLineNeverExpires)
	if got := e.ok(call{method: "GET", path: path, key: k}, 200); got["exp_date"] != nil || e.credits(shop.ID) != 20 {
		t.Fatalf("after a refused renewal: %v, credits %v", got, e.credits(shop.ID))
	}
}
