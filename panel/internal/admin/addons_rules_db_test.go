package admin

import (
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// addonEnd is the end of the line's own row of an add-on: has false when the
// line does not have it, ends nil when it runs with the line.
func (e *lineEnv) addonEnd(line int64, addon int) (has bool, ends *time.Time) {
	e.t.Helper()
	rows, err := e.pool.Query(e.ctx, `SELECT ends_at FROM line_addons WHERE user_id = $1 AND addon_id = $2`, line, addon)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		has = true
		if err := rows.Scan(&ends); err != nil {
			e.t.Fatal(err)
		}
	}
	return has, ends
}

func (e *lineEnv) give(a *store.Admin, line int64, addons ...int) {
	e.t.Helper()
	list := ""
	for i, id := range addons {
		if i > 0 {
			list += ","
		}
		list += strconv.Itoa(id)
	}
	if c := e.call(e.h.addLineAddons, a, "POST", line, `{"addon_ids":[`+list+`]}`, nil); c != 200 {
		e.t.Fatalf("add-on to line %d: %d", line, c)
	}
}

// TestAddonEndSetByHand: the team moves a line's end: its add-ons go along
// as its package does and nobody is charged; without an end they stay.
func TestAddonEndSetByHand(t *testing.T) {
	e := newLineEnv(t)
	owner, res := e.account("ehO", "owner", 0), e.account("ehR", store.RoleReseller, 100)
	base, sport := e.bouquet("eh-base"), e.bouquet("eh-sport")
	pkg := e.pkg("eh-pkg", 1, 10)
	sports := e.addon(owner, "eh-sports", 30, sport)
	line := e.bline("eh-line", res, pkg, base, aDay-time.Hour)
	e.give(res, line, sports)
	before := e.credits(res)
	exp := time.Now().Add(300 * aDay).UTC().Format(time.RFC3339)
	if c := e.call(e.h.updateLine, owner, "PATCH", line, fmt.Sprintf(`{"exp_date":%q}`, exp), nil); c != 200 {
		t.Fatal(c)
	}
	has, ends := e.addonEnd(line, sports)
	if !has || ends != nil || e.credits(res) != before || len(e.watches(line)) != 2 {
		t.Fatalf("after the end was moved: has %v, ends %v, credits %v (before %v), watches %v", has, ends, e.credits(res), before, e.watches(line))
	}
	if c := e.call(e.h.updateLine, owner, "PATCH", line, `{"exp_date":null}`, nil); c != 200 {
		t.Fatal(c)
	}
	if len(e.watches(line)) != 2 || e.credits(res) != before {
		t.Fatalf("without an end: watches %v, credits %v", e.watches(line), e.credits(res))
	}
	// the reseller does not move an end
	if c := e.call(e.h.updateLine, res, "PATCH", line, fmt.Sprintf(`{"exp_date":%q}`, exp), nil); c != 403 {
		t.Fatalf("a reseller set the end: %d", c)
	}
}

// TestRenewalWithoutAddonIDs: a renewal that names no add-ons takes those
// that run to the line's end; one left out before stays out until it is
// named. A caller that says it may not know add-ons renews the line alone
// when the credits cover only the line; in the panel nothing happens then.
func TestRenewalWithoutAddonIDs(t *testing.T) {
	e := newLineEnv(t)
	owner, res := e.account("rwO", "owner", 0), e.account("rwR", store.RoleReseller, 1000)
	base, sport := e.bouquet("rw-base"), e.bouquet("rw-sport")
	pkg := e.pkg("rw-pkg", 1, 10)
	sports := e.addon(owner, "rw-sports", 30, sport)
	line := e.bline("rw-line", res, pkg, base, 10*aDay-time.Hour)
	e.give(res, line, sports) // 10 days: 10 credits
	var out extendedLine
	renew := func(a *store.Admin, id int64, body string) int {
		t.Helper()
		out = extendedLine{}
		return e.call(e.h.extendLine, a, "POST", id, body, &out)
	}
	if c := renew(res, line, fmt.Sprintf(`{"package_id":%d,"addon_ids":[]}`, pkg)); c != 200 || out.AddonsCharged != 0 {
		t.Fatalf("renewed without: %d %+v", c, out)
	}
	left := e.credits(res)
	if c := renew(res, line, fmt.Sprintf(`{"package_id":%d}`, pkg)); c != 200 || out.AddonsCharged != 0 || out.Charged != credit.Whole(10) || out.ChargedTotal != credit.Whole(10) {
		t.Fatalf("a renewal that names none charged the add-on left out before: %d, %v + %v", c, out.Charged, out.AddonsCharged)
	}
	if got := e.credits(res); got != left-credit.Whole(10) {
		t.Fatalf("credits %v, want %v", got, left-credit.Whole(10))
	}
	if has, ends := e.addonEnd(line, sports); !has || ends == nil {
		t.Fatalf("the add-on left out: has %v, ends %v", has, ends)
	}
	// named: it comes back, from where it was paid to
	if c := renew(res, line, fmt.Sprintf(`{"package_id":%d,"addon_ids":[%d]}`, pkg, sports)); c != 200 || out.AddonsCharged == 0 || out.ChargedTotal != out.Charged+out.AddonsCharged {
		t.Fatalf("named again: %d %+v", c, out)
	}
	if has, ends := e.addonEnd(line, sports); !has || ends != nil {
		t.Fatalf("named again: has %v, ends %v", has, ends)
	}

	// credits for the line only
	poor := e.account("rwP", store.RoleReseller, 10)
	line2 := e.bline("rw-line2", poor, pkg, base, 2*aDay-time.Hour)
	e.give(owner, line2, sports) // a gift of the team
	if c := renew(poor, line2, fmt.Sprintf(`{"package_id":%d}`, pkg)); c != http.StatusConflict {
		t.Fatalf("the panel renewed a line whose add-ons were not paid: %d", c)
	}
	if e.credits(poor) != credit.Whole(10) {
		t.Fatalf("credits after the refused renewal: %v", e.credits(poor))
	}
	if c := renew(poor, line2, fmt.Sprintf(`{"package_id":%d,"addons_if_paid":true}`, pkg)); c != 200 || out.Charged != credit.Whole(10) || out.AddonsCharged != 0 ||
		len(out.AddonsEnded) != 1 || out.AddonsEnded[0].Reason != "credits" || out.AddonsEnded[0].At == nil {
		t.Fatalf("a client that does not know add-ons: %d %+v", c, out)
	}
	if has, ends := e.addonEnd(line2, sports); !has || ends == nil || e.credits(poor) != 0 {
		t.Fatalf("after it: has %v, ends %v, credits %v", has, ends, e.credits(poor))
	}
	// enough for both: they go along
	rich := e.account("rwQ", store.RoleReseller, 40)
	line3 := e.bline("rw-line3", rich, pkg, base, 2*aDay-time.Hour)
	e.give(owner, line3, sports)
	if c := renew(rich, line3, fmt.Sprintf(`{"package_id":%d,"addons_if_paid":true}`, pkg)); c != 200 || out.Charged != credit.Whole(10) || out.AddonsCharged != credit.Whole(30) ||
		out.ChargedTotal != credit.Whole(40) || len(out.AddonsEnded) != 0 {
		t.Fatalf("with the credits: %d %+v", c, out)
	}
}

// TestAddonRowsThatRanOut: rows that ended are neither counted nor a reason
// to keep the add-on.
func TestAddonRowsThatRanOut(t *testing.T) {
	e := newLineEnv(t)
	owner, res := e.account("roO", "owner", 0), e.account("roR", store.RoleReseller, 100)
	base, sport := e.bouquet("ro-base"), e.bouquet("ro-sport")
	pkg := e.pkg("ro-pkg", 1, 10)
	sports, kids := e.addon(owner, "ro-sports", 30, sport), e.addon(owner, "ro-kids", 30, sport)
	line := e.bline("ro-line", res, pkg, base, 2*aDay-time.Hour)
	e.give(res, line, sports, kids)
	if a, _ := e.st.AddonByID(e.ctx, sports); a.LineCount != 1 {
		t.Fatalf("lines of a running add-on: %d", a.LineCount)
	}
	if c := e.call(e.h.deleteAddon, owner, "DELETE", int64(sports), "", nil); c != http.StatusConflict {
		t.Fatalf("an add-on a line has was deleted: %d", c)
	}
	// one ended on its own, the other with its line
	if _, err := e.pool.Exec(e.ctx, `UPDATE line_addons SET ends_at = now() - interval '40 days' WHERE user_id = $1 AND addon_id = $2`, line, sports); err != nil {
		t.Fatal(err)
	}
	if a, _ := e.st.AddonByID(e.ctx, sports); a.LineCount != 0 {
		t.Fatalf("lines of an add-on that ended: %d", a.LineCount)
	}
	if c := e.call(e.h.deleteAddon, owner, "DELETE", int64(sports), "", nil); c != http.StatusNoContent {
		t.Fatalf("delete an add-on whose rows ended: %d", c)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET exp_date = now() - interval '90 days' WHERE id = $1`, line); err != nil {
		t.Fatal(err)
	}
	if a, _ := e.st.AddonByID(e.ctx, kids); a.LineCount != 0 {
		t.Fatalf("lines of an add-on whose line expired: %d", a.LineCount)
	}
	if c := e.call(e.h.deleteAddon, owner, "DELETE", int64(kids), "", nil); c != http.StatusNoContent {
		t.Fatalf("delete an add-on whose line expired: %d", c)
	}
}

// TestAddonRefundNeedsDeleteRight: an account that may not delete lines
// removes an add-on without a refund, and is told so before.
func TestAddonRefundNeedsDeleteRight(t *testing.T) {
	e := newLineEnv(t)
	e.refundWindow(30)
	owner, res := e.account("rdO", "owner", 0), e.account("rdR", store.RoleReseller, 100)
	base, sport := e.bouquet("rd-base"), e.bouquet("rd-sport")
	pkg := e.pkg("rd-pkg", 1, 10)
	sports := e.addon(owner, "rd-sports", 30, sport)
	line := e.bline("rd-line", res, pkg, base, 10*aDay-time.Hour)
	right := func(on bool) {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, `UPDATE admins SET rights_override = jsonb_build_object('delete_lines', $2::bool) WHERE id = $1`, res.ID, on); err != nil {
			t.Fatal(err)
		}
	}
	var out struct{ Refunded credit.Amount }
	right(false)
	e.give(res, line, sports)
	if q, c := e.quote(res, line); c != 200 || !q.RefundOff || len(q.Has) != 1 || q.Has[0].Refund != 0 {
		t.Fatalf("what the dialog says without the right: %d %+v", c, q)
	}
	if c := e.offAddon(res, line, sports, &out); c != 200 || out.Refunded != 0 || e.credits(res) != credit.Whole(90) {
		t.Fatalf("removed without the right: %d, refunded %v, credits %v", c, out.Refunded, e.credits(res))
	}
	right(true)
	e.give(res, line, sports)
	if q, _ := e.quote(res, line); q.RefundOff || q.Has[0].Refund != credit.Whole(10) {
		t.Fatalf("what the dialog says with the right: %+v", q)
	}
	if c := e.offAddon(res, line, sports, &out); c != 200 || out.Refunded != credit.Whole(10) || e.credits(res) != credit.Whole(90) {
		t.Fatalf("removed with the right: %d, refunded %v, credits %v", c, out.Refunded, e.credits(res))
	}
}

// TestAddonChargesAfterLedgerReset: a cleared ledger gives its numbers to
// other bookings: none of them is taken for the add-on's charge.
func TestAddonChargesAfterLedgerReset(t *testing.T) {
	if testing.Short() {
		t.Skip("clears the ledger of the test database")
	}
	e := newLineEnv(t)
	e.refundWindow(30)
	owner, res := e.account("lrO", "owner", 0), e.account("lrR", store.RoleReseller, 100)
	base, sport := e.bouquet("lr-base"), e.bouquet("lr-sport")
	pkg := e.pkg("lr-pkg", 1, 10)
	sports := e.addon(owner, "lr-sports", 30, sport)
	line, other := e.bline("lr-line", res, pkg, base, 10*aDay-time.Hour), e.bline("lr-other", res, pkg, base, 10*aDay-time.Hour)
	e.give(res, line, sports)
	if _, err := e.st.ResetLedger(e.ctx, true); err != nil {
		t.Fatal(err)
	}
	if kept := 0; e.pool.QueryRow(e.ctx, `SELECT count(*) FROM line_addons WHERE charge_ids <> '{}'`).Scan(&kept) != nil || kept != 0 {
		t.Fatalf("%d add-ons still name numbers of the cleared ledger", kept)
	}
	e.give(res, other, sports) // takes the first numbers again
	q, _ := e.quote(res, line)
	if len(q.Has) != 1 || q.Has[0].Refund != 0 {
		t.Fatalf("refund shown after the ledger was cleared: %+v", q.Has)
	}
	var out struct{ Refunded credit.Amount }
	if c := e.offAddon(res, line, sports, &out); c != 200 || out.Refunded != 0 {
		t.Fatalf("removed after the ledger was cleared: %d, refunded %v", c, out.Refunded)
	}
}

// TestAddonsAtTheSameMoment: adding, renewing, removing, changing the
// package and deleting the line at once: no error of the server, the balance
// equals the ledger, and no line that is left paid for more or less than it has.
func TestAddonsAtTheSameMoment(t *testing.T) {
	e := newLineEnv(t)
	e.refundWindow(30)
	owner, res := e.account("smO", "owner", 0), e.account("smR", store.RoleReseller, 100000)
	base, sport := e.bouquet("sm-base"), e.bouquet("sm-sport")
	pkg, pkg2 := e.pkg("sm-pkg", 1, 10), e.pkg("sm-pkg2", 1, 10)
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO package_bouquets (package_id, bouquet_id) VALUES ($1, $3), ($2, $3)`, pkg, pkg2, base); err != nil {
		t.Fatal(err)
	}
	sports, only1 := e.addon(owner, "sm-sports", 30, sport), e.addon(owner, "sm-only1", 30, sport, pkg)
	var lines []int64
	for i := 0; i < 12; i++ {
		lines = append(lines, e.bline(fmt.Sprintf("sm-line%d", i), res, pkg, base, 3*aDay-time.Hour))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failed []string
	run := func(what string, fn http.HandlerFunc, m string, line int64, body string) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if c := e.call(fn, res, m, line, body, nil); c >= 500 {
				mu.Lock()
				failed = append(failed, fmt.Sprintf("%s %d", what, c))
				mu.Unlock()
			}
		}()
	}
	rm := func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("addon", strconv.Itoa(sports))
		e.h.removeLineAddon(w, r)
	}
	for round := 0; round < 3; round++ {
		for i, l := range lines {
			run("add", e.h.addLineAddons, "POST", l, fmt.Sprintf(`{"addon_ids":[%d,%d]}`, sports, only1))
			run("add", e.h.addLineAddons, "POST", l, fmt.Sprintf(`{"addon_ids":[%d]}`, sports))
			run("extend", e.h.extendLine, "POST", l, fmt.Sprintf(`{"package_id":%d}`, pkg))
			run("extend", e.h.extendLine, "POST", l, fmt.Sprintf(`{"package_id":%d}`, pkg))
			switch {
			case i%3 == 0:
				run("remove", rm, "DELETE", l, "")
				run("remove", rm, "DELETE", l, "")
			case i%3 == 1:
				run("package", e.h.changeLinePackage, "POST", l, fmt.Sprintf(`{"package_id":%d}`, pkg2))
			}
			if i%4 == 3 && round == 2 {
				run("delete", e.h.deleteLine, "DELETE", l, "")
				run("remove", rm, "DELETE", l, "")
			}
		}
		wg.Wait()
	}
	if len(failed) > 0 {
		t.Fatalf("errors of the server: %v", failed)
	}
	var net int64
	if err := e.pool.QueryRow(e.ctx, `SELECT COALESCE(sum(delta), 0) FROM credit_log WHERE account_id = $1`, res.ID).Scan(&net); err != nil {
		t.Fatal(err)
	}
	if bal := int64(e.credits(res)); bal != int64(credit.Whole(100000))+net {
		t.Errorf("balance %d, the ledger says %d", bal, int64(credit.Whole(100000))+net)
	}
	deleted := 0
	for _, l := range lines {
		u, err := e.st.UserByID(e.ctx, l)
		if err != nil {
			deleted++
			// a deleted line: every charge of the refund time came back
			var open int
			if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM credit_log l WHERE l.line_id = $1 AND l.account_id IS NOT NULL AND l.delta < 0
				AND NOT EXISTS (SELECT 1 FROM credit_log r WHERE r.refund_of = l.id)`, l).Scan(&open); err != nil {
				t.Fatal(err)
			}
			if open != 0 {
				t.Errorf("deleted line %d: %d charges not given back", l, open)
			}
			continue
		}
		var paid int64
		if err := e.pool.QueryRow(e.ctx, `SELECT COALESCE(-sum(l.delta), 0) FROM credit_log l WHERE l.line_id = $1 AND l.account_id IS NOT NULL AND l.reason = 'line_addon'
			AND l.note LIKE $2 AND NOT EXISTS (SELECT 1 FROM credit_log r WHERE r.refund_of = l.id)`, l, "sm-sports%").Scan(&paid); err != nil {
			t.Fatal(err)
		}
		has, ends := e.addonEnd(l, sports)
		days := int64(store.AddonDays(time.Until(*u.ExpDate)))
		if has && ends == nil && (paid > int64(credit.Whole(days)) || paid < int64(credit.Whole(days))-10) {
			t.Errorf("line %d has the add-on for %d days and paid %v", l, days, credit.Amount(paid))
		}
		if !has && paid != 0 {
			t.Errorf("line %d does not have the add-on and paid %v", l, credit.Amount(paid))
		}
	}
	if deleted == 0 {
		t.Error("no line was deleted")
	}
}

// TestAddonOfADeletedPackage: an add-on for a package that was deleted can
// still be edited, and does not fit every package then.
func TestAddonOfADeletedPackage(t *testing.T) {
	e := newLineEnv(t)
	owner := e.account("dpO", "owner", 0)
	pkg := e.pkg("dp-pkg", 1, 10)
	sports := e.addon(owner, "dp-sports", 30, e.bouquet("dp-sport"), pkg)
	if err := e.st.DeletePackage(e.ctx, pkg); err != nil {
		t.Fatal(err)
	}
	if c := e.call(e.h.updateAddon, owner, "PATCH", int64(sports), fmt.Sprintf(`{"credits":4,"fits_package_ids":[%d]}`, pkg), nil); c != 200 {
		t.Fatalf("edited after its package was deleted: %d", c)
	}
	if a, err := e.st.AddonByID(e.ctx, sports); err != nil || len(a.FitsPackageIDs) != 1 || a.Credits != credit.Whole(4) {
		t.Fatalf("%+v %v", a, err)
	}
	if c := e.call(e.h.updateAddon, owner, "PATCH", int64(sports), fmt.Sprintf(`{"fits_package_ids":[%d]}`, pkg+1000000), nil); c != 400 {
		t.Fatalf("a package that never was: %d", c)
	}
}
