package admin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// bouquet makes a bouquet.
func (e *lineEnv) bouquet(name string) int {
	e.t.Helper()
	var id int
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO bouquets (name) VALUES ($1) RETURNING id`, name+e.sfx).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// addon makes an add-on through the API: monthly credits, its bouquet, the
// packages it fits (none: all).
func (e *lineEnv) addon(owner *store.Admin, name string, monthly float64, bouquet int, fits ...int) int {
	e.t.Helper()
	list := "[]"
	if len(fits) > 0 {
		list = strings.ReplaceAll(fmt.Sprint(fits), " ", ",")
	}
	var out struct{ ID int }
	body := fmt.Sprintf(`{"name":%q,"credits":%v,"bouquet_ids":[%d],"fits_package_ids":%s}`, name+e.sfx, monthly, bouquet, list)
	if c := e.call(e.h.createAddon, owner, "POST", 0, body, &out); c != 201 || out.ID == 0 {
		e.t.Fatalf("add-on %s: %d", name, c)
	}
	return out.ID
}

// bline is a line with a bouquet of its own that ends after left.
func (e *lineEnv) bline(name string, owner *store.Admin, pkg, bouquet int, left time.Duration) int64 {
	e.t.Helper()
	exp := time.Now().Add(left)
	u, err := e.st.CreateUser(e.ctx, store.NewUser{Username: name + e.sfx, PasswordHash: "x", Status: "active", LangPreference: "en",
		MaxConnections: 1, OwnerID: &owner.ID, PackageID: &pkg, ExpDate: &exp, BouquetIDs: []int{bouquet}}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return u.ID
}

// onAddon calls a handler of a line's add-on (path values id and addon).
func (e *lineEnv) offAddon(a *store.Admin, line int64, addon int, out any) int {
	e.t.Helper()
	fn := func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("addon", strconv.Itoa(addon))
		e.h.removeLineAddon(w, r)
	}
	return e.call(fn, a, "DELETE", line, "", out)
}

// quote reads the add-ons of a line as a sees them; the offers are those of
// this test (the database keeps the add-ons of the tests before).
func (e *lineEnv) quote(a *store.Admin, line int64) (lineAddonQuote, int) {
	e.t.Helper()
	var q lineAddonQuote
	code := e.call(e.h.lineAddons, a, "GET", line, "", &q)
	if q.AddonQuote != nil {
		mine := []store.AddonOffer{}
		for _, o := range q.Offers {
			if strings.HasSuffix(o.Name, e.sfx) {
				mine = append(mine, o)
			}
		}
		q.Offers = mine
	}
	return q, code
}

func (e *lineEnv) watches(line int64) []int {
	e.t.Helper()
	ids, err := e.st.LineWatchBouquetIDs(e.ctx, line)
	if err != nil {
		e.t.Fatal(err)
	}
	return ids
}

func (e *lineEnv) refundWindow(minutes int) {
	e.t.Helper()
	before := e.set.Get().CreditRefundMinutes
	if _, err := e.set.Update(e.ctx, map[string]any{"credit_refund_minutes": float64(minutes)}); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _, _ = e.set.Update(e.ctx, map[string]any{"credit_refund_minutes": float64(before)}) })
}

type addedReply struct {
	Line    lineView
	Added   []store.PaidAddon
	Charged credit.Amount
}

const aDay = 24 * time.Hour

func tenths(n int64) credit.Amount { return credit.Amount(n) }

// TestAddonOnLine: an add-on costs its monthly price for the days the line
// still runs, is shown before at the price that is taken, adds its bouquets
// to what the line watches without touching the line's own, is charged once
// and goes with the refund rule of lines.
func TestAddonOnLine(t *testing.T) {
	e := newLineEnv(t)
	e.refundWindow(30)
	owner, res, other := e.account("aowner", "owner", 0), e.account("ares", store.RoleReseller, 100), e.account("aother", store.RoleReseller, 100)
	base, sport, kids := e.bouquet("a-base"), e.bouquet("a-sport"), e.bouquet("a-kids")
	pkg, pkg2 := e.pkg("a-pkg", 1, 10), e.pkg("a-pkg2", 1, 10)
	sports := e.addon(owner, "a-sports", 6, sport)
	kidsA := e.addon(owner, "a-kids", 3, kids, pkg)
	only2 := e.addon(owner, "a-only2", 3, kids, pkg2)
	// 14 days and a bit: 15 days that have begun
	line := e.bline("a-line", res, pkg, base, 14*aDay+time.Hour)

	// the add-on is no package: not where a main package is chosen
	if _, err := e.st.PackageByID(e.ctx, sports); err != store.ErrNotFound {
		t.Fatalf("an add-on read as a package: %v", err)
	}
	var er errReply
	if c := e.call(e.h.extendLine, res, "POST", line, fmt.Sprintf(`{"package_id":%d}`, sports), &er); c == 200 {
		t.Fatal("a line was renewed with an add-on as its package")
	}

	// the quote: those that fit, for 15 days
	q, c := e.quote(res, line)
	if c != 200 || q.Block != "" || q.Days != 15 || q.Free || len(q.Offers) != 2 {
		t.Fatalf("quote: %d %+v", c, q.AddonQuote)
	}
	want := map[int]credit.Amount{sports: tenths(30), kidsA: tenths(15)} // 6 × 15/30, 3 × 15/30
	for _, o := range q.Offers {
		if o.Credits != want[o.ID] || o.Days != 15 {
			t.Errorf("offer %s: %s for %d days", o.Name, o.Credits, o.Days)
		}
	}
	// another reseller's line does not exist
	if c := e.call(e.h.lineAddons, other, "GET", line, "", nil); c != 404 {
		t.Fatalf("another reseller reads the line's add-ons: %d", c)
	}
	if c := e.call(e.h.addLineAddons, other, "POST", line, fmt.Sprintf(`{"addon_ids":[%d]}`, sports), nil); c != 404 {
		t.Fatalf("another reseller adds: %d", c)
	}
	if c := e.offAddon(other, line, sports, nil); c != 404 {
		t.Fatalf("another reseller removes: %d", c)
	}
	// one that does not fit the package: nothing is added, nothing taken
	if c := e.call(e.h.addLineAddons, res, "POST", line, fmt.Sprintf(`{"addon_ids":[%d,%d]}`, sports, only2), &er); c != 409 || er.Error.Code != "error.addon_no_fit" {
		t.Fatalf("an add-on for another package: %d %+v", c, er)
	}
	if got := e.credits(res); got != credit.Whole(100) {
		t.Fatalf("credits taken for a refused add-on: %s", got)
	}

	// both at once: what was shown is taken, each with a ledger entry of its own
	var add addedReply
	if c := e.call(e.h.addLineAddons, res, "POST", line, fmt.Sprintf(`{"addon_ids":[%d,%d]}`, sports, kidsA), &add); c != 200 || add.Charged != tenths(45) || len(add.Added) != 2 || len(add.Line.AddonIDs) != 2 {
		t.Fatalf("add: %d %+v", c, add)
	}
	if got := e.credits(res); got != credit.Whole(100)-tenths(45) {
		t.Fatalf("%s left, 4.5 were shown", got)
	}
	var entries int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM credit_log WHERE line_id = $1 AND reason = 'line_addon' AND account_id = $2`, line, res.ID).Scan(&entries); err != nil || entries != 2 {
		t.Fatalf("ledger entries: %d %v", entries, err)
	}
	// the line watches its own bouquet and the add-ons'; its own list is as it was
	if got := e.watches(line); len(got) != 3 {
		t.Fatalf("watches %v", got)
	}
	if own, _ := e.st.LineBouquetIDs(e.ctx, line); len(own) != 1 || own[0] != base {
		t.Fatalf("the line's own bouquets: %v", own)
	}
	// a second time (a double click, a repeated call): nothing more
	if c := e.call(e.h.addLineAddons, res, "POST", line, fmt.Sprintf(`{"addon_ids":[%d]}`, sports), &add); c != 200 || add.Charged != 0 || len(add.Added) != 0 {
		t.Fatalf("add again: %d %+v", c, add)
	}
	if got := e.credits(res); got != credit.Whole(100)-tenths(45) {
		t.Fatalf("charged twice: %s left", got)
	}

	// replacing the line's own bouquets (an edit, a mass edit) leaves the add-ons
	if _, err := e.st.UpdateUser(e.ctx, line, store.UserPatch{BouquetIDs: &[]int{base}}); err != nil {
		t.Fatal(err)
	}
	if got := e.watches(line); len(got) != 3 {
		t.Fatalf("after an edit of the bouquets it watches %v", got)
	}

	// taken off within the refund window: the credits come back; the bouquet goes
	var off struct{ Refunded credit.Amount }
	if c := e.offAddon(res, line, kidsA, &off); c != 200 || off.Refunded != tenths(15) {
		t.Fatalf("remove: %d %+v", c, off)
	}
	if got := e.watches(line); len(got) != 2 {
		t.Fatalf("after the removal it watches %v", got)
	}
	// no refund window (the ledger cannot be aged in a test): nothing comes back
	if _, err := e.set.Update(e.ctx, map[string]any{"credit_refund_minutes": float64(0)}); err != nil {
		t.Fatal(err)
	}
	if c := e.offAddon(res, line, sports, &off); c != 200 || off.Refunded != 0 {
		t.Fatalf("remove after the window: %d %+v", c, off)
	}
	if got := e.credits(res); got != credit.Whole(100)-tenths(30) {
		t.Fatalf("%s left, want 97", got)
	}
	if c := e.offAddon(res, line, sports, nil); c != 404 {
		t.Fatalf("remove one the line has not: %d", c)
	}

	// the team pays nothing
	if c := e.call(e.h.addLineAddons, owner, "POST", line, fmt.Sprintf(`{"addon_ids":[%d]}`, sports), &add); c != 200 || add.Charged != 0 || len(add.Added) != 1 {
		t.Fatalf("the team adds: %d %+v", c, add)
	}
	// an add-on lines have is not deleted
	del := func(id int) int {
		r := httptest.NewRequest("DELETE", "/api/admin/addons", nil)
		r.SetPathValue("id", strconv.Itoa(id))
		r = r.WithContext(adminauth.WithPrincipal(r.Context(), &adminauth.Principal{Admin: owner, Role: owner.Role}))
		w := httptest.NewRecorder()
		e.h.deleteAddon(w, r)
		return w.Code
	}
	if c := del(sports); c != 409 {
		t.Fatalf("delete an add-on in use: %d", c)
	}
	if c := del(only2); c != 204 {
		t.Fatalf("delete an unused add-on: %d", c)
	}
	if c := del(pkg); c != 404 {
		t.Fatalf("a package deleted as an add-on: %d", c)
	}
}

// TestAddonLines: the lines that take no add-on, each with its reason, and
// too few credits: nothing happens.
func TestAddonLines(t *testing.T) {
	e := newLineEnv(t)
	owner, res, poor := e.account("bowner", "owner", 0), e.account("bres", store.RoleReseller, 100), e.account("bpoor", store.RoleReseller, 1)
	base, sport := e.bouquet("b-base"), e.bouquet("b-sport")
	pkg := e.pkg("b-pkg", 1, 10)
	sports := e.addon(owner, "b-sports", 60, sport)
	body := fmt.Sprintf(`{"addon_ids":[%d]}`, sports)
	set := func(id int64, q string) int64 {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, `UPDATE users SET `+q+` WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	for name, c := range map[string]struct {
		line int64
		key  string
	}{
		"every channel": {e.line("b-all", res, pkg, 1, 10), "error.addon_line_all_channels"},
		"no end":        {set(e.bline("b-never", res, pkg, base, aDay), "exp_date = NULL"), "error.addon_line_no_end"},
		"expired":       {e.bline("b-exp", res, pkg, base, -time.Hour), "error.addon_line_expired"},
		"off":           {set(e.bline("b-off", res, pkg, base, 10*aDay), "status = 'disabled'"), "error.addon_line_off"},
		"trial":         {set(e.bline("b-trial", res, pkg, base, 10*aDay), "is_trial = true"), "error.addon_line_trial"},
		"not started":   {set(e.bline("b-start", res, pkg, base, 10*aDay), "start_hours = 720"), "error.addon_line_not_started"},
		"no package":    {set(e.bline("b-nopkg", res, pkg, base, 10*aDay), "package_id = NULL"), "error.addon_line_no_package"},
	} {
		var er errReply
		if code := e.call(e.h.addLineAddons, res, "POST", c.line, body, &er); code != 409 || er.Error.Code != c.key {
			t.Errorf("%s: %d %+v, want %s", name, code, er, c.key)
		}
		if q, code := e.quote(res, c.line); code != 200 || q.Block == "" || len(q.Offers) != 0 {
			t.Errorf("%s: quote %d %+v", name, code, q.AddonQuote)
		}
	}
	if got := e.credits(res); got != credit.Whole(100) {
		t.Fatalf("credits taken for refused add-ons: %s", got)
	}
	// one hour left is a day: 60 / 30 = 2 credits; the account has 1
	line := e.bline("b-poor", poor, pkg, base, time.Hour)
	var er errReply
	if code := e.call(e.h.addLineAddons, poor, "POST", line, body, &er); code != 409 || er.Error.Code != "error.insufficient_credits" {
		t.Fatalf("too few credits: %d %+v", code, er)
	}
	if ids, _ := e.st.AddonIDs(e.ctx, []int64{line}); len(ids[line]) != 0 || e.credits(poor) != credit.Whole(1) {
		t.Fatalf("something happened without the credits: %v, %s", ids, e.credits(poor))
	}
	// an add-on that is switched off is not sold by resellers; one the account may not sell neither
	if _, err := e.pool.Exec(e.ctx, `UPDATE packages SET enabled = false WHERE id = $1`, sports); err != nil {
		t.Fatal(err)
	}
	ok := e.bline("b-ok", res, pkg, base, 10*aDay)
	if code := e.call(e.h.addLineAddons, res, "POST", ok, body, &er); code != 403 || er.Error.Code != "error.addon_not_allowed" {
		t.Fatalf("a switched-off add-on: %d %+v", code, er)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE packages SET enabled = true WHERE id = $1`, sports); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE admins SET rights_override = jsonb_build_object('packages', jsonb_build_array($2::int)) WHERE id = $1`, res.ID, pkg); err != nil {
		t.Fatal(err)
	}
	fresh, err := e.st.AdminByID(e.ctx, res.ID)
	if err != nil {
		t.Fatal(err)
	}
	if code := e.call(e.h.addLineAddons, fresh, "POST", ok, body, &er); code != 403 || er.Error.Code != "error.addon_not_allowed" {
		t.Fatalf("an add-on outside the account's packages: %d %+v", code, er)
	}
	var list []addonView
	if code := e.call(e.h.listAddons, fresh, "GET", 0, "", &list); code != 200 {
		t.Fatalf("list: %d", code)
	}
	for _, a := range list {
		if a.ID == sports {
			t.Fatal("the reseller lists an add-on it may not sell")
		}
	}
	// what a reseller lists says nothing about the lines of others
	if code := e.call(e.h.listAddons, poor, "GET", 0, "", &list); code != 200 {
		t.Fatalf("list: %d", code)
	}
	for _, a := range list {
		if a.LineCount != 0 {
			t.Fatalf("the reseller reads how many lines of the panel have %s: %d", a.Name, a.LineCount)
		}
	}
	// a reseller makes no add-ons (the route is the team's; the handler is not reached) – the price of its own is used
	if err := e.st.SetResellerPrices(e.ctx, poor.ID, map[int]credit.Amount{sports: credit.Whole(15)}); err != nil {
		t.Fatal(err)
	}
	var add addedReply
	if code := e.call(e.h.addLineAddons, poor, "POST", line, body, &add); code != 200 || add.Charged != tenths(5) {
		t.Fatalf("the account's own price (15 a month, one day): %d %+v", code, add)
	}
}

// TestAddonRenewal: add-ons are renewed with the line for the same time; one
// that is left out ends with the old end date; with too few credits for
// line and add-ons together nothing happens; a package the add-on does not
// fit ends it at once.
func TestAddonRenewal(t *testing.T) {
	e := newLineEnv(t)
	e.refundWindow(0)
	owner, res := e.account("cowner", "owner", 0), e.account("cres", store.RoleReseller, 100)
	base, sport, kids := e.bouquet("c-base"), e.bouquet("c-sport"), e.bouquet("c-kids")
	pkg, other := e.pkg("c-pkg", 1, 10), e.pkg("c-other", 1, 10)
	sports := e.addon(owner, "c-sports", 6, sport)
	kidsA := e.addon(owner, "c-kids", 3, kids, pkg)
	line := e.bline("c-line", res, pkg, base, 10*aDay-time.Hour)
	var add addedReply
	if c := e.call(e.h.addLineAddons, res, "POST", line, fmt.Sprintf(`{"addon_ids":[%d,%d]}`, sports, kidsA), &add); c != 200 || add.Charged != tenths(30) {
		t.Fatalf("add: %d %+v", c, add) // 10 days: 2 + 1
	}
	left := credit.Whole(100) - tenths(30)

	// the quote of the renewal names the add-ons on their own
	var q lineQuote
	if c := e.call(e.h.quoteLines, res, "POST", 0, fmt.Sprintf(`{"action":"extend","package_id":%d,"ids":[%d]}`, pkg, line), &q); c != 200 || q.Addons != credit.Whole(9) || q.AddonLines != 1 || q.Credits != credit.Whole(19) {
		t.Fatalf("quote: %d %+v", c, q)
	}
	if c := e.call(e.h.quoteLines, res, "POST", 0, fmt.Sprintf(`{"action":"extend","package_id":%d,"ids":[%d],"addon_ids":[%d]}`, pkg, line, kidsA), &q); c != 200 || q.Addons != credit.Whole(3) || q.Credits != credit.Whole(13) {
		t.Fatalf("quote with one add-on: %d %+v", c, q)
	}
	if c := e.call(e.h.quoteLines, res, "POST", 0, fmt.Sprintf(`{"action":"extend","package_id":%d,"ids":[%d],"addon_ids":[]}`, pkg, line), &q); c != 200 || q.Addons != 0 || q.Credits != credit.Whole(10) {
		t.Fatalf("quote without add-ons: %d %+v", c, q)
	}

	// renewed with both: package 10 and add-ons 9, each on its own
	before, _ := e.st.UserByID(e.ctx, line)
	var ext extendedLine
	if c := e.call(e.h.extendLine, res, "POST", line, fmt.Sprintf(`{"package_id":%d}`, pkg), &ext); c != 200 || ext.Charged != credit.Whole(10) || ext.AddonsCharged != credit.Whole(9) || len(ext.Addons) != 2 || len(ext.AddonsEnded) != 0 {
		t.Fatalf("renew: %d %+v", c, ext)
	}
	if left -= credit.Whole(19); e.credits(res) != left {
		t.Fatalf("%s left, want %s", e.credits(res), left)
	}
	if len(e.watches(line)) != 3 {
		t.Fatalf("after the renewal it watches %v", e.watches(line))
	}

	// renewed without Kids: Kids ends on the day the line would have ended
	mid, _ := e.st.UserByID(e.ctx, line)
	if c := e.call(e.h.extendLine, res, "POST", line, fmt.Sprintf(`{"package_id":%d,"addon_ids":[%d]}`, pkg, sports), &ext); c != 200 || ext.AddonsCharged != credit.Whole(6) || len(ext.Addons) != 1 || len(ext.AddonsEnded) != 1 {
		t.Fatalf("renew without one: %d %+v", c, ext)
	}
	if at := ext.AddonsEnded[0].At; ext.AddonsEnded[0].ID != kidsA || at == nil || !at.Equal(*mid.ExpDate) || !mid.ExpDate.After(*before.ExpDate) {
		t.Fatalf("the add-on left out ends %v, the line ended %v", at, mid.ExpDate)
	}
	left -= credit.Whole(16)
	if len(e.watches(line)) != 3 { // it is paid to that day
		t.Fatalf("the add-on left out is gone before its end: %v", e.watches(line))
	}
	// taken up again: the days from where it is paid to, up to the line's end (30)
	if lq, c := e.quote(res, line); c != 200 || len(lq.Offers) != 1 || lq.Offers[0].ID != kidsA || lq.Offers[0].Days != 30 || lq.Offers[0].Credits != credit.Whole(3) {
		t.Fatalf("quote of the add-on that ends early: %d %+v", c, lq.AddonQuote)
	}
	// its end has come: the line watches it no more
	if _, err := e.pool.Exec(e.ctx, `UPDATE line_addons SET ends_at = now() - interval '1 second' WHERE user_id = $1 AND addon_id = $2`, line, kidsA); err != nil {
		t.Fatal(err)
	}
	if len(e.watches(line)) != 2 {
		t.Fatalf("an ended add-on is still watched: %v", e.watches(line))
	}
	if ids, _ := e.st.AddonIDs(e.ctx, []int64{line}); len(ids[line]) != 1 {
		t.Fatalf("an ended add-on is still listed: %v", ids)
	}

	// too few credits for the line and its add-on: nothing happens
	if _, err := e.pool.Exec(e.ctx, `UPDATE admins SET credits = $2 WHERE id = $1`, res.ID, int64(credit.Whole(12))); err != nil {
		t.Fatal(err)
	}
	was, _ := e.st.UserByID(e.ctx, line)
	var er errReply
	if c := e.call(e.h.extendLine, res, "POST", line, fmt.Sprintf(`{"package_id":%d}`, pkg), &er); c != 409 || er.Error.Code != "error.insufficient_credits" {
		t.Fatalf("too few credits: %d %+v", c, er)
	}
	if now, _ := e.st.UserByID(e.ctx, line); !now.ExpDate.Equal(*was.ExpDate) || e.credits(res) != credit.Whole(12) {
		t.Fatalf("something happened without the credits: %v, %s", now.ExpDate, e.credits(res))
	}
	// the same renewal without the add-on is what the account can pay
	if c := e.call(e.h.extendLine, res, "POST", line, fmt.Sprintf(`{"package_id":%d,"addon_ids":[]}`, pkg), &ext); c != 200 || ext.Charged != credit.Whole(10) || ext.AddonsCharged != 0 || len(ext.AddonsEnded) != 1 {
		t.Fatalf("renew without add-ons: %d %+v", c, ext)
	}

	// mass extend follows the same rule
	two := e.bline("c-two", res, pkg, base, 5*aDay)
	if c := e.call(e.h.addLineAddons, owner, "POST", two, fmt.Sprintf(`{"addon_ids":[%d,%d]}`, sports, kidsA), &add); c != 200 {
		t.Fatalf("add: %d", c)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE admins SET credits = $2 WHERE id = $1`, res.ID, int64(credit.Whole(100))); err != nil {
		t.Fatal(err)
	}
	var r bulkResult
	if c := e.call(e.h.bulkLines, res, "POST", 0, fmt.Sprintf(`{"action":"extend","package_id":%d,"ids":[%d]}`, pkg, two), &r); c != 200 || r.OK != 1 {
		t.Fatalf("bulk: %d %+v", c, r)
	}
	if got := e.credits(res); got != credit.Whole(100-19) {
		t.Fatalf("mass extend: %s left, want 81", got)
	}

	// a package the add-on is not for: it ends at once, the other stays
	var ch struct {
		Charged     credit.Amount
		AddonsEnded []store.EndedAddon `json:"addons_ended"`
	}
	if c := e.call(e.h.changeLinePackage, res, "POST", two, fmt.Sprintf(`{"package_id":%d}`, other), &ch); c != 200 || len(ch.AddonsEnded) != 1 || ch.AddonsEnded[0].ID != kidsA {
		t.Fatalf("change package: %d %+v", c, ch)
	}
	if ids, _ := e.st.AddonIDs(e.ctx, []int64{two}); len(ids[two]) != 1 || ids[two][0] != sports {
		t.Fatalf("after the change: %v", ids)
	}
	// deleting the line takes its add-ons along
	if _, _, err := e.st.DeleteUserRefund(e.ctx, two, 0, nil); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM line_addons WHERE user_id = $1`, two).Scan(&n); err != nil || n != 0 {
		t.Fatalf("add-ons of a deleted line: %d %v", n, err)
	}
}

// TestAddonUpgrade: a renewal with a bigger package in the middle of the
// term costs the package, the difference for the time left and the add-on
// for the new term – the add-on pays no difference, it was paid to the old
// end – and a package change in the middle leaves the add-on as it is.
func TestAddonUpgrade(t *testing.T) {
	e := newLineEnv(t)
	owner, res := e.account("fowner", "owner", 0), e.account("fres", store.RoleReseller, 100)
	base, sport := e.bouquet("f-base"), e.bouquet("f-sport")
	small, big := e.pkg("f-small", 1, 2), e.pkg("f-big", 3, 6)
	// the packages have a bouquet: a line moved to one without would watch every channel
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO package_bouquets (package_id, bouquet_id) VALUES ($1, $3), ($2, $3)`, small, big, base); err != nil {
		t.Fatal(err)
	}
	sports := e.addon(owner, "f-sports", 3, sport)
	line := e.bline("f-line", res, small, base, 15*aDay-time.Hour)
	var add addedReply
	if c := e.call(e.h.addLineAddons, res, "POST", line, fmt.Sprintf(`{"addon_ids":[%d]}`, sports), &add); c != 200 || add.Charged != tenths(15) {
		t.Fatalf("add for 15 days: %d %+v", c, add) // 3 × 15/30
	}
	var q lineQuote
	if c := e.call(e.h.quoteLines, res, "POST", 0, fmt.Sprintf(`{"action":"extend","package_id":%d,"ids":[%d]}`, big, line), &q); c != 200 {
		t.Fatalf("quote: %d", c)
	}
	// 6 for the period, (6−2) × 15/30 = 2 for the time left, 3 for a month of the add-on
	if q.Credits != credit.Whole(11) || q.Upgrade != credit.Whole(2) || q.Addons != credit.Whole(3) {
		t.Fatalf("quote: %+v", q)
	}
	var ext extendedLine
	if c := e.call(e.h.extendLine, res, "POST", line, fmt.Sprintf(`{"package_id":%d}`, big), &ext); c != 200 || ext.Charged != credit.Whole(8) || ext.AddonsCharged != credit.Whole(3) {
		t.Fatalf("renew with a bigger package: %d charged %s, add-ons %s", c, ext.Charged, ext.AddonsCharged)
	}
	if got := e.credits(res); got != credit.Whole(100)-tenths(15)-credit.Whole(11) {
		t.Fatalf("%s left: the quote said 11", got)
	}
	// back to the small package in the middle: the add-on stays, nothing is charged for it
	var ch struct {
		Charged     credit.Amount
		AddonsEnded []store.EndedAddon `json:"addons_ended"`
	}
	before := e.credits(res)
	if c := e.call(e.h.changeLinePackage, res, "POST", line, fmt.Sprintf(`{"package_id":%d}`, small), &ch); c != 200 || len(ch.AddonsEnded) != 0 || e.credits(res) != before {
		t.Fatalf("package change: %d %+v", c, ch)
	}
	if ids, _ := e.st.AddonIDs(e.ctx, []int64{line}); len(ids[line]) != 1 {
		t.Fatalf("the add-on after the change: %v", ids)
	}
	if got := e.watches(line); len(got) != 2 {
		t.Fatalf("after the change it watches %v", got)
	}
}

// TestAddonDeleteRefund: a line deleted within the refund window gives back
// what its add-ons cost too.
func TestAddonDeleteRefund(t *testing.T) {
	e := newLineEnv(t)
	e.refundWindow(30)
	owner, res := e.account("downer", "owner", 0), e.account("dres", store.RoleReseller, 100)
	base, sport := e.bouquet("d-base"), e.bouquet("d-sport")
	pkg := e.pkg("d-pkg", 1, 10)
	sports := e.addon(owner, "d-sports", 6, sport)
	line := e.bline("d-line", res, pkg, base, 30*aDay-time.Hour)
	if c := e.call(e.h.addLineAddons, res, "POST", line, fmt.Sprintf(`{"addon_ids":[%d]}`, sports), nil); c != 200 || e.credits(res) != credit.Whole(94) {
		t.Fatalf("add: %d, %s left", c, e.credits(res))
	}
	if _, refunded, err := e.st.DeleteUserRefund(e.ctx, line, 30, &res.ID); err != nil || refunded != credit.Whole(6) {
		t.Fatalf("delete: %s refunded, %v", refunded, err)
	}
	if e.credits(res) != credit.Whole(100) {
		t.Fatalf("%s left", e.credits(res))
	}
}

// TestAddonOnce: the same add-on asked for many times at the same moment is
// put on the line once and charged once.
func TestAddonOnce(t *testing.T) {
	e := newLineEnv(t)
	owner, res := e.account("eowner", "owner", 0), e.account("eres", store.RoleReseller, 100)
	base, sport := e.bouquet("e-base"), e.bouquet("e-sport")
	pkg := e.pkg("e-pkg", 1, 10)
	sports := e.addon(owner, "e-sports", 30, sport)
	line := e.bline("e-line", res, pkg, base, 3*aDay-time.Hour)
	var wg sync.WaitGroup
	codes := make([]int, 8)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest("POST", "/api/admin/lines", strings.NewReader(fmt.Sprintf(`{"addon_ids":[%d]}`, sports)))
			r.SetPathValue("id", strconv.FormatInt(line, 10))
			r = r.WithContext(adminauth.WithPrincipal(r.Context(), &adminauth.Principal{Admin: res, Role: res.Role}))
			w := httptest.NewRecorder()
			e.h.addLineAddons(w, r)
			codes[i] = w.Code
		}()
	}
	wg.Wait()
	for _, c := range codes {
		if c != 200 {
			t.Fatalf("answers: %v", codes)
		}
	}
	if got := e.credits(res); got != credit.Whole(97) { // 3 days of 30 a month, once
		t.Fatalf("%s left, want 97", got)
	}
	var n int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM credit_log WHERE line_id = $1 AND reason = 'line_addon' AND account_id IS NOT NULL`, line).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d ledger entries, %v", n, err)
	}
}
