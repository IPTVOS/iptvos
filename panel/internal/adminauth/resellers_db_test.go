package adminauth

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestResellerTree (K-243 … K-246): four levels of resellers in the preset
// groups. A reseller sees its whole tree and manages only the accounts
// directly below it; it creates sub-resellers only with create_subs and in
// its sub_groups; permissions never go beyond the account above; the account
// above sets the prices, and a line costs the acting account its price.
func TestResellerTree(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	b, _ := i18n.Load("en")
	st := store.New(pool)
	s := &Service{st: st, b: b, log: i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))}

	group := func(name string) int {
		t.Helper()
		g, err := st.ResellerGroupByName(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		return g.ID
	}
	master, reseller, subreseller := group(store.GroupMasterReseller), group(store.GroupReseller), group(store.GroupSubreseller)

	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	account := func(name, role string, parent *int64, g int) *store.Admin {
		t.Helper()
		in := store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en", ParentID: parent}
		if g > 0 {
			in.GroupID = &g
		}
		a, err := st.CreateAdmin(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	pkg := func(name string, credits int) *store.Package {
		t.Helper()
		var id int
		if err := pool.QueryRow(ctx, `INSERT INTO packages (name, duration_days, max_connections, credits, is_trial, enabled)
			VALUES ($1, 30, 1, $2, false, true) RETURNING id`, name+sfx, credit.Whole(int64(credits))).Scan(&id); err != nil {
			t.Fatal(err)
		}
		p, err := st.PackageByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	as := func(a *store.Admin) *Principal { return &Principal{Admin: a, Role: a.Role} }
	reload := func(a *store.Admin) *store.Admin {
		t.Helper()
		x, err := st.AdminByID(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	call := func(h http.HandlerFunc, p *Principal, method, path string, id int64, body string) (int, map[string]any) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if id != 0 {
			r.SetPathValue("id", strconv.FormatInt(id, 10))
		}
		r = r.WithContext(WithPrincipal(r.Context(), p))
		w := httptest.NewRecorder()
		h(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	owner := account("tr-owner", "owner", nil, 0)
	top := account("tr-top", store.RoleReseller, nil, master)
	mid := account("tr-mid", store.RoleReseller, &top.ID, reseller)
	low := account("tr-low", store.RoleReseller, &mid.ID, subreseller)
	l4 := account("tr-l4", store.RoleReseller, &low.ID, subreseller)
	other := account("tr-other", store.RoleReseller, nil, master)
	p1, p2 := pkg("tr-p1", 10), pkg("tr-p2", 20)

	// visibility: the whole tree; management: directly below only
	for _, c := range []struct {
		p            *store.Admin
		t            *store.Admin
		view, manage bool
	}{
		{top, mid, true, true}, {top, low, true, false}, {top, l4, true, false},
		{mid, low, true, true}, {mid, l4, true, false}, {low, l4, true, true},
		{mid, top, false, false}, {l4, low, false, false}, {top, other, false, false}, {other, l4, false, false},
	} {
		if got := s.canView(ctx, as(c.p), c.t); got != c.view {
			t.Errorf("%s views %s: %v", c.p.Username, c.t.Username, got)
		}
		if got := canManage(as(c.p), c.t); got != c.manage {
			t.Errorf("%s manages %s: %v", c.p.Username, c.t.Username, got)
		}
	}
	scope, err := s.Scope(ctx, as(top))
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []*store.Admin{top, mid, low, l4} {
		if !slices.Contains(scope, a.ID) {
			t.Errorf("scope of top lacks %s", a.Username)
		}
	}
	if slices.Contains(scope, other.ID) {
		t.Error("scope of top has another tree")
	}

	// creating sub-resellers
	create := func(p *store.Admin, body string) (int, map[string]any) {
		return call(s.addAccount, as(p), "POST", "/api/admin/accounts", 0, body)
	}
	newAcc := func(name string, extra string) string {
		return `{"username":"` + name + sfx + `","email":"` + name + sfx + `@example.com","password":"Correct-Horse-9-Battery","role":"reseller"` + extra + `}`
	}
	if code, out := create(low, newAcc("tr-n1", "")); code != http.StatusForbidden {
		t.Errorf("a sub-reseller created one: %d %v", code, out)
	}
	if code, out := create(mid, newAcc("tr-n2", `,"group_id":`+strconv.Itoa(master))); code != http.StatusForbidden {
		t.Errorf("a reseller created a master reseller: %d %v", code, out)
	}
	code, out := create(mid, newAcc("tr-n3", `,"parent_id":`+strconv.FormatInt(other.ID, 10)))
	if code != http.StatusCreated {
		t.Fatalf("a reseller could not create its sub-reseller: %d %v", code, out)
	}
	n3 := out["admin"].(map[string]any)
	if n3["parent_id"] != float64(mid.ID) || n3["group_id"] != float64(subreseller) {
		t.Errorf("the new account is not below the reseller in Subreseller: %v", n3)
	}
	// the team anywhere: below the fourth level, the group of its choice
	code, out = create(owner, newAcc("tr-n5", `,"parent_id":`+strconv.FormatInt(l4.ID, 10)+`,"group_id":`+strconv.Itoa(reseller)))
	if code != http.StatusCreated || out["admin"].(map[string]any)["parent_id"] != float64(l4.ID) {
		t.Fatalf("the team could not create a fifth level: %d %v", code, out)
	}
	// a team account cannot sit below a reseller
	if code, out := create(owner, `{"username":"tr-n6`+sfx+`","email":"tr-n6`+sfx+`@example.com","password":"Correct-Horse-9-Battery","role":"admin","parent_id":`+
		strconv.FormatInt(top.ID, 10)+`}`); code != http.StatusCreated || out["admin"].(map[string]any)["parent_id"] != nil {
		t.Errorf("team account: %d %v", code, out)
	}

	// permissions: the team limits top to p1 and no API; top overrides mid with more; mid gets the intersection
	rights := func(p *store.Admin, target *store.Admin, body string) (int, map[string]any) {
		path := "/api/admin/accounts/" + strconv.FormatInt(target.ID, 10) + "/permissions"
		if body == "" {
			return call(s.accountRights, as(p), "GET", path, target.ID, "")
		}
		return call(s.setAccountRights, as(p), "PUT", path, target.ID, body)
	}
	if code, out := rights(owner, top, `{"override":{"packages":[`+strconv.Itoa(p1.ID)+`],"api":false}}`); code != 200 {
		t.Fatalf("team override: %d %v", code, out)
	}
	code, out = rights(top, mid, `{"override":{"packages":[`+strconv.Itoa(p1.ID)+`,`+strconv.Itoa(p2.ID)+`],"api":true}}`)
	if code != 200 {
		t.Fatalf("parent override: %d %v", code, out)
	}
	eff := out["effective"].(map[string]any)
	if eff["all_packages"] != false || len(eff["packages"].([]any)) != 1 || eff["packages"].([]any)[0] != float64(p1.ID) || eff["api"] != false {
		t.Errorf("mid's permissions go beyond top's: %v", eff)
	}
	if own := out["own"].(map[string]any); len(own["packages"].([]any)) != 2 || own["api"] != true {
		t.Errorf("mid's own permissions before the cap: %v", own)
	}
	if out["parent"].(map[string]any)["api"] != false {
		t.Errorf("parent permissions: %v", out["parent"])
	}
	// not two levels down, not a group outside its sub_groups, not an unknown permission
	if code, _ := rights(top, low, `{"override":{"brand":true}}`); code != http.StatusNotFound {
		t.Errorf("top changed low: %d", code)
	}
	if code, _ := rights(mid, low, ""); code != 200 {
		t.Errorf("mid cannot read low's permissions: %d", code)
	}
	if code, _ := rights(mid, low, `{"group_id":`+strconv.Itoa(master)+`}`); code != http.StatusForbidden {
		t.Errorf("mid moved low into Master Reseller: %d", code)
	}
	if code, _ := rights(mid, low, `{"override":{"fly":true}}`); code != http.StatusBadRequest {
		t.Errorf("unknown permission: %d", code)
	}
	// the API off at the top holds below: the SQL check agrees
	if ok, err := st.APIAllowedChain(ctx, l4.ID); err != nil || ok {
		t.Errorf("API of the fourth level: %v %v", ok, err)
	}
	// brand: the permission alone decides (group, override, every account above)
	if reload(low).MayBrand() {
		t.Error("a sub-reseller without the permission may brand itself")
	}
	if !reload(mid).MayBrand() {
		t.Error("mid (Reseller) may not brand itself")
	}
	if code, out := rights(top, mid, `{"override":{"brand":false}}`); code != 200 || reload(mid).MayBrand() {
		t.Errorf("top took mid's brand: %d %v", code, out)
	}
	if code, out := rights(mid, low, `{"override":{"brand":true}}`); code != 200 || reload(low).MayBrand() {
		t.Errorf("low brands itself below mid without the permission: %d %v", code, out)
	}
	if code, _ := rights(top, mid, `{"override":{}}`); code != 200 || !reload(mid).MayBrand() || !reload(low).MayBrand() || reload(l4).MayBrand() {
		t.Error("brand of mid / low / l4")
	}

	// prices: top sets mid's; mid pays it, sees only its packages, at its price
	prices := func(p *store.Admin, target *store.Admin, body string) int {
		path := "/api/admin/accounts/" + strconv.FormatInt(target.ID, 10) + "/prices"
		if body == "" {
			code, _ := call(s.accountPrices, as(p), "GET", path, target.ID, "")
			return code
		}
		code, _ := call(s.setAccountPrices, as(p), "PUT", path, target.ID, body)
		return code
	}
	if code := prices(top, mid, `{"prices":{"`+strconv.Itoa(p1.ID)+`":7}}`); code != 200 {
		t.Fatalf("set prices: %d", code)
	}
	if code := prices(top, low, `{"prices":{"`+strconv.Itoa(p1.ID)+`":1}}`); code != http.StatusNotFound {
		t.Errorf("top set low's prices: %d", code)
	}
	// low's parent mid prices low: the rows show what mid pays; top only looks
	if code := prices(mid, low, `{"prices":{"`+strconv.Itoa(p1.ID)+`":9}}`); code != 200 {
		t.Fatalf("mid set low's prices: %d", code)
	}
	code, out = call(s.accountPrices, as(top), "GET", "/api/admin/accounts/"+strconv.FormatInt(low.ID, 10)+"/prices", low.ID, "")
	if code != 200 || out["can_edit"] != false {
		t.Fatalf("top reading low's prices: %d %v", code, out)
	}
	rows := out["packages"].([]any)
	// low itself: its own price and permissions, nothing of the account above
	lowPath := "/api/admin/accounts/" + strconv.FormatInt(low.ID, 10)
	if code, own := call(s.accountPrices, as(low), "GET", lowPath+"/prices", low.ID, ""); code != 200 {
		t.Errorf("low reading its own prices: %d", code)
	} else if r := own["packages"].([]any)[0].(map[string]any); r["credits"] != float64(9) || r["parent_credits"] != float64(9) || r["list_credits"] != float64(9) {
		t.Errorf("low's own prices: %v", r)
	}
	if code, own := call(s.accountRights, as(low), "GET", lowPath+"/permissions", low.ID, ""); code != 200 || own["parent"] != nil {
		t.Errorf("low's own permissions: %d %v", code, own["parent"])
	}
	if len(rows) != 1 {
		t.Fatalf("low's price rows %v (only p1, as top)", rows)
	}
	if r := rows[0].(map[string]any); r["id"] != float64(p1.ID) || r["list_credits"] != float64(10) || r["parent_credits"] != float64(7) || r["credits"] != float64(9) {
		t.Errorf("low's p1 row %v", r)
	}
	code, out = rights(top, low, "")
	if code != 200 || out["can_edit"] != false {
		t.Errorf("top reading low's permissions: %d %v", code, out)
	}
	if code, out := rights(mid, low, ""); code != 200 || out["can_edit"] != true {
		t.Errorf("mid reading low's permissions: %d %v", code, out)
	}
	if code := prices(mid, top, ""); code != http.StatusNotFound {
		t.Errorf("mid read top's prices: %d", code)
	}
	if code := prices(top, mid, `{"prices":{"`+strconv.Itoa(p1.ID)+`":-1}}`); code != http.StatusBadRequest {
		t.Errorf("negative price: %d", code)
	}
	// at least 0.1 credit (the owner's decision of 19 Dec 2026), one decimal place
	for body, want := range map[string]string{"0": "error.price_min_credit", "0.0": "error.price_min_credit", "-0.5": "error.price_min_credit",
		"2.55": "error.bad_request", `"2.5"`: "error.bad_request", "1e1": "error.bad_request"} {
		code, out := call(s.setAccountPrices, as(top), "PUT", "/api/admin/accounts/"+strconv.FormatInt(mid.ID, 10)+"/prices", mid.ID,
			`{"prices":{"`+strconv.Itoa(p1.ID)+`":`+body+`}}`)
		if e, _ := out["error"].(map[string]any); code != http.StatusBadRequest || e["code"] != want {
			t.Errorf("price %s: %d %v, want %s", body, code, out, want)
		}
	}
	if c, err := st.PriceFor(ctx, mid.ID, p1); err != nil || c != credit.Whole(7) {
		t.Errorf("a refused price changed mid's price: %s %v", c, err)
	}
	if code := prices(top, mid, `{"prices":{"`+strconv.Itoa(p1.ID)+`":0.1}}`); code != 200 {
		t.Errorf("the smallest price: %d", code)
	}
	if c, err := st.PriceFor(ctx, mid.ID, p1); err != nil || c != credit.Min {
		t.Errorf("mid's price 0.1: %s %v", c, err)
	}
	if code := prices(top, mid, `{"prices":{"`+strconv.Itoa(p1.ID)+`":7}}`); code != 200 {
		t.Fatalf("set prices again: %d", code)
	}
	if c, err := st.PriceFor(ctx, mid.ID, p1); err != nil || c != credit.Whole(7) {
		t.Errorf("mid's price %s %v", c, err)
	}
	if c, err := st.PriceFor(ctx, low.ID, p1); err != nil || c != credit.Whole(9) {
		t.Errorf("low's price %s %v (mid's row)", c, err)
	}
	if c, err := st.PriceFor(ctx, l4.ID, p1); err != nil || c != credit.Whole(10) {
		t.Errorf("l4's price %s %v (no row: the package's credits)", c, err)
	}
	// the lines counted with a package are the account's and its tree's
	for name, owner := range map[string]*int64{"tr-c1": nil, "tr-c2": &top.ID, "tr-c3": &mid.ID, "tr-c4": &low.ID} {
		if _, err := pool.Exec(ctx, `INSERT INTO users (username, password, owner_id, package_id) VALUES ($1, 'x', $2, $3)`, name+sfx, owner, p1.ID); err != nil {
			t.Fatal(err)
		}
	}
	list, err := st.PackagesFor(ctx, reload(mid), store.TrialDefaults{})
	if err != nil {
		t.Fatal(err)
	}
	var mine []store.Package
	for _, p := range list {
		if p.ID == p1.ID || p.ID == p2.ID {
			mine = append(mine, p)
		}
	}
	if len(mine) != 1 || mine[0].ID != p1.ID || mine[0].Credits != credit.Whole(7) || mine[0].LineCount != 2 {
		t.Errorf("mid's packages %+v", mine)
	}
	// its storefront: the same packages at the same base
	if sp, err := st.SellerPrices(ctx, mid.ID); err != nil || sp[p1.ID] != credit.Whole(7) || func() bool { _, ok := sp[p2.ID]; return ok }() {
		t.Errorf("mid's storefront packages %v %v", sp, err)
	}
	// a line extension at mid's price: the ledger books 7
	if _, err := st.AdjustCredits(ctx, mid.ID, store.Grant{Amount: credit.Whole(100)}); err != nil {
		t.Fatal(err)
	}
	var line int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password, owner_id, package_id, exp_date) VALUES ($1, 'x', $2, $3, now() + interval '1 day') RETURNING id`,
		"tr-line"+sfx, mid.ID, p2.ID).Scan(&line); err != nil {
		t.Fatal(err)
	}
	actor := mid.ID
	if _, err := st.ExtendUser(ctx, line, 30, p1, &store.LineCharge{AccountID: mid.ID, Credits: credit.Whole(7), Reason: "line_extend", ActorID: &actor}); err != nil {
		t.Fatal(err)
	}
	if reload(mid).Credits != credit.Whole(93) {
		t.Errorf("after the extension: %s credits", reload(mid).Credits)
	}
	// an upgrade at mid's prices: p1 (7) → p2 (20, no row) over the time left
	bill := &store.LineCharge{AccountID: mid.ID, Reason: "line_package", ActorID: &actor}
	if _, _, err := st.ChangeUserPackage(ctx, line, p2, bill, 0, nil); err != nil {
		t.Fatal(err)
	}
	var exp time.Time
	if err := pool.QueryRow(ctx, `SELECT exp_date FROM users WHERE id = $1`, line).Scan(&exp); err != nil {
		t.Fatal(err)
	}
	left := time.Until(exp)
	if want, list := store.UpgradeCredits(credit.Whole(7), 30, credit.Whole(20), 30, left), store.UpgradeCredits(credit.Whole(10), 30, credit.Whole(20), 30, left); bill.Credits != want || want == list {
		t.Errorf("upgrade charge %s, want %s at mid's price (%s at the list price)", bill.Credits, want, list)
	}

	// credits go only to an account directly below
	if _, err := st.TransferCredits(ctx, top.ID, low.ID, store.Grant{Amount: 1}); err != store.ErrNotFound {
		t.Errorf("transfer two levels down: %v", err)
	}

	// groups: one with accounts cannot go; the creatable groups of a reseller
	if err := st.DeleteResellerGroup(ctx, subreseller); err != store.ErrInvalidRef {
		t.Errorf("delete a group with accounts: %v", err)
	}
	r := httptest.NewRequest("GET", "/api/admin/reseller-groups/creatable", nil).WithContext(WithPrincipal(ctx, as(mid)))
	w := httptest.NewRecorder()
	s.creatableGroups(w, r)
	var groups []map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &groups)
	if w.Code != 200 || len(groups) != 1 || groups[0]["id"] != float64(subreseller) {
		t.Errorf("creatable groups of mid: %d %v", w.Code, groups)
	}
}

// TestOwnViewWithoutNotes: an account does not read what the team and the
// account above note about it.
func TestOwnViewWithoutNotes(t *testing.T) {
	above := int64(5)
	a := &store.Admin{ID: 7, Role: store.RoleReseller, ParentID: &above, Notes: "pays late", ParentNotes: "call first", ParentNotesBy: &above}
	if v := ownView(a); v.Notes != "" || v.ParentNotes != "" {
		t.Errorf("the reseller reads its notes: %q, %q", v.Notes, v.ParentNotes)
	}
	if v := view(&Principal{Admin: &store.Admin{ID: 1}, Role: "owner"}, a); v.Notes != "pays late" || v.ParentNotes != "" {
		t.Errorf("the team reads %q, %q", v.Notes, v.ParentNotes)
	}
}
