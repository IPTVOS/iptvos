package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func setRules(t *testing.T, ctx context.Context, st *store.Store, p *store.Package, countries, uas []string, lock, vpn bool) *store.Package {
	t.Helper()
	out, err := st.SavePackage(ctx, p.ID, store.PackageInput{AllowedCountries: &countries, AllowedUAs: &uas, ISPLock: &lock, AllowVPN: &vpn})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameList(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// wantRules checks a line's rules and which of them it has from its package.
func wantRules(t *testing.T, what string, u *store.User, countries, uas []string, lock, vpn bool, follows ...string) {
	t.Helper()
	if !sameList(u.AllowedCountries, countries) || !sameList(u.AllowedUAs, uas) || u.ISPLock != lock || u.AllowVPN != vpn {
		t.Errorf("%s: countries %v apps %v lock %v vpn %v, want %v %v %v %v", what, u.AllowedCountries, u.AllowedUAs, u.ISPLock, u.AllowVPN, countries, uas, lock, vpn)
	}
	if !sameList(accessRules(u.PackageRules), accessRules(follows)) {
		t.Errorf("%s: from the package %v, want %v", what, u.PackageRules, follows)
	}
}

// accessRules leaves out how a line is served (linedelivery_db_test.go).
func accessRules(keys []string) []string {
	return slices.DeleteFunc(slices.Clone(keys), func(k string) bool {
		return k == store.RuleServer || k == store.RuleFormats || k == store.RuleConn
	})
}

func lineOf(t *testing.T, ctx context.Context, st *store.Store, id int64) *store.User {
	t.Helper()
	u, err := st.UserByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// TestNewLineTakesPackageRules: a line starts with its package's defaults
// for every rule its maker did not give; an import keeps its own.
func TestNewLineTakesPackageRules(t *testing.T) {
	st, pool, ctx := sfDB(t)
	me := account(t, ctx, pool, "rules-reseller", "reseller", nil, 0)
	p := setRules(t, ctx, st, testPackage(t, ctx, st, pool, "Home", 30, 2, 1), []string{"DE", "AT"}, []string{"PlayerOne"}, true, true)
	if got := p.Rules; !sameList(got.AllowedCountries, []string{"DE", "AT"}) || !got.ISPLock || !got.AllowVPN {
		t.Fatalf("package rules %+v", got)
	}
	all := []string{store.RuleCountries, store.RuleApps, store.RuleISPLock, store.RuleVPN}

	wantRules(t, "nothing given", testLine(t, ctx, st, "rules-a", p, time.Hour, me), []string{"DE", "AT"}, []string{"PlayerOne"}, true, true, all...)

	// given by its maker: countries and no ISP lock; the rest from the package
	off := false
	nu := store.NewUser{Username: "rules-b", PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: 1, PackageID: &p.ID,
		AllowedCountries: []string{"FR"}, Also: &store.UserPatch{ISPLock: &off}}
	u, err := st.CreateUser(ctx, nu, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantRules(t, "countries and lock given", u, []string{"FR"}, []string{"PlayerOne"}, false, true, store.RuleApps, store.RuleVPN)

	// given, and the same as the package's: it still has the package's
	nu.Username, nu.AllowedCountries = "rules-c", []string{"AT", "DE"}
	if u, err = st.CreateUser(ctx, nu, nil); err != nil {
		t.Fatal(err)
	}
	wantRules(t, "the package's countries given", u, []string{"DE", "AT"}, []string{"PlayerOne"}, false, true, store.RuleCountries, store.RuleApps, store.RuleVPN)

	// an import: the line's own values, whatever the package says
	imp := store.NewUser{Username: "rules-d", PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: 1, PackageID: &p.ID,
		AllowedUAs: []string{"OldBox"}, OwnRules: true}
	if u, err = st.CreateUser(ctx, imp, nil); err != nil {
		t.Fatal(err)
	}
	wantRules(t, "import", u, nil, []string{"OldBox"}, false, false)

	// without a package: nothing to take; what it has no value for follows a later package
	wantRules(t, "no package", testLine(t, ctx, st, "rules-e", nil, time.Hour, me), nil, nil, false, false, all...)
}

// TestEditedRuleIsTheLinesOwn: a rule given another value on the line leaves
// the package's; saving the value it has changes nothing.
func TestEditedRuleIsTheLinesOwn(t *testing.T) {
	st, pool, ctx := sfDB(t)
	me := account(t, ctx, pool, "rules-edit", "reseller", nil, 0)
	p := setRules(t, ctx, st, testPackage(t, ctx, st, pool, "Edit", 30, 1, 1), []string{"DE"}, nil, true, false)
	l := testLine(t, ctx, st, "rules-edit-a", p, time.Hour, me)
	same, on := []string{"DE"}, true
	u, err := st.UpdateUser(ctx, l.ID, store.UserPatch{AllowedCountries: &same, ISPLock: &on, ResetISP: true})
	if err != nil {
		t.Fatal(err)
	}
	wantRules(t, "saved as it was", u, []string{"DE"}, nil, true, false, store.RuleKeys...)
	other, off := []string{"DE", "CH"}, false
	if u, err = st.UpdateUser(ctx, l.ID, store.UserPatch{AllowedCountries: &other, ISPLock: &off}); err != nil {
		t.Fatal(err)
	}
	wantRules(t, "edited", u, []string{"DE", "CH"}, nil, false, false, store.RuleApps, store.RuleVPN)
}

// TestPackageChangeKeepsOwnRules: a renewal with the line's package changes
// nothing; another package gives its defaults only for the rules the line has
// none of its own for.
func TestPackageChangeKeepsOwnRules(t *testing.T) {
	st, pool, ctx := sfDB(t)
	me := account(t, ctx, pool, "rules-change", "reseller", nil, 0)
	home := setRules(t, ctx, st, testPackage(t, ctx, st, pool, "Home", 30, 1, 0), []string{"DE"}, []string{"PlayerOne"}, true, false)
	world := setRules(t, ctx, st, testPackage(t, ctx, st, pool, "World", 30, 1, 0), nil, []string{"PlayerTwo"}, false, true)
	l := testLine(t, ctx, st, "rules-change-a", home, time.Hour, me)
	hand := []string{"PlayerOne", "MyApp"}
	if _, err := st.UpdateUser(ctx, l.ID, store.UserPatch{AllowedUAs: &hand}); err != nil { // set by hand
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET isp_asn = 64500, isp_name = 'Example Net' WHERE id = $1`, l.ID); err != nil { // the lock learned its provider
		t.Fatal(err)
	}
	// the package's defaults change: its lines keep what they have, also through a renewal
	home = setRules(t, ctx, st, home, []string{"DE", "AT"}, []string{"PlayerOne"}, true, false)
	u, err := st.ExtendUser(ctx, l.ID, 30, home, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantRules(t, "renewed with its package", u, []string{"DE"}, hand, true, false, store.RuleCountries, store.RuleISPLock, store.RuleVPN)
	if u.ISPASN != 64500 {
		t.Errorf("a renewal forgot the provider of the ISP lock")
	}
	// another package
	if u, _, err = st.ChangeUserPackage(ctx, l.ID, world, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	wantRules(t, "moved to World", u, nil, hand, false, true, store.RuleCountries, store.RuleISPLock, store.RuleVPN)
	if u.ISPASN != 0 || u.ISPName != "" {
		t.Errorf("the ISP lock went off and kept its provider %d %q", u.ISPASN, u.ISPName)
	}
	// and back by a renewal with the other package
	if u, err = st.ExtendUser(ctx, l.ID, 30, home, nil); err != nil {
		t.Fatal(err)
	}
	wantRules(t, "renewed with Home", u, []string{"DE", "AT"}, hand, true, false, store.RuleCountries, store.RuleISPLock, store.RuleVPN)
}

// TestApplyPackageRules: applying a package's defaults changes the rules its
// lines have from it and leaves those set by hand; the preview counts the same.
func TestApplyPackageRules(t *testing.T) {
	st, pool, ctx := sfDB(t)
	me := account(t, ctx, pool, "rules-apply", "reseller", nil, 0)
	p := testPackage(t, ctx, st, pool, "Apply", 30, 1, 0)
	other := testPackage(t, ctx, st, pool, "Other", 30, 1, 0)
	plain := testLine(t, ctx, st, "apply-plain", p, time.Hour, me)
	hand := testLine(t, ctx, st, "apply-hand", p, time.Hour, me)
	mixed := testLine(t, ctx, st, "apply-mixed", p, time.Hour, me)
	done := testLine(t, ctx, st, "apply-done", p, time.Hour, me)
	away := testLine(t, ctx, st, "apply-away", other, time.Hour, me)
	fr, de, on := []string{"FR"}, []string{"DE"}, true
	for id, patch := range map[int64]store.UserPatch{
		hand.ID:  {AllowedCountries: &fr, ISPLock: &on},
		mixed.ID: {AllowedCountries: &fr},
	} {
		if _, err := st.UpdateUser(ctx, id, patch); err != nil {
			t.Fatal(err)
		}
	}
	setRules(t, ctx, st, p, de, nil, true, false)
	// a line that has all of it already, each rule set by hand
	if _, err := st.UpdateUser(ctx, done.ID, store.UserPatch{AllowedCountries: &de, ISPLock: &on}); err != nil {
		t.Fatal(err)
	}
	wantRules(t, "before applying", lineOf(t, ctx, st, plain.ID), nil, nil, false, false, store.RuleKeys...)

	pre, err := st.PackageRulesPreview(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	// plain: both rules; mixed: the lock (its countries are its own); hand: only rules of its own (the lock is the package's by chance)
	if pre.Lines != 4 || pre.Change != 2 || pre.ByHand != 2 || pre.Unchanged != 1 {
		t.Errorf("preview %+v, want 4 lines, 2 change, 2 by hand, 1 unchanged", pre)
	}
	res, err := st.ApplyPackageRules(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Change != 2 || len(res.Changed) != 2 || res.ByHand != 2 {
		t.Errorf("applied %+v (%d lines), want 2 changed, 2 by hand", res, len(res.Changed))
	}
	wantRules(t, "plain", lineOf(t, ctx, st, plain.ID), de, nil, true, false, store.RuleKeys...)
	wantRules(t, "mixed", lineOf(t, ctx, st, mixed.ID), fr, nil, true, false, store.RuleApps, store.RuleISPLock, store.RuleVPN)
	wantRules(t, "hand", lineOf(t, ctx, st, hand.ID), fr, nil, true, false, store.RuleApps, store.RuleVPN)
	wantRules(t, "another package's line", lineOf(t, ctx, st, away.ID), nil, nil, false, false, store.RuleKeys...)
	if again, err := st.ApplyPackageRules(ctx, p.ID); err != nil || again.Change != 0 {
		t.Errorf("applied twice: %+v, %v", again, err)
	}
	if _, err := st.PackageRulesPreview(ctx, 999999); err != store.ErrNotFound {
		t.Errorf("preview of a package that is not there: %v", err)
	}
}

// TestLineToMAGAndBack: the line stays the same line; a MAC of another line
// is refused and nothing changes.
func TestLineToMAGAndBack(t *testing.T) {
	st, pool, ctx := sfDB(t)
	me := account(t, ctx, pool, "conv-reseller", "reseller", nil, 0)
	p := testPackage(t, ctx, st, pool, "Three", 30, 3, 0)
	l := testLine(t, ctx, st, "conv-a", p, 24*time.Hour, me)
	taken := testLine(t, ctx, st, "conv-b", p, 24*time.Hour, me)
	if _, err := st.LineToMAG(ctx, taken.ID, "00:1A:79:00:00:01", "mag001a79000001", "h", "e"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LineToMAG(ctx, l.ID, "00:1A:79:00:00:01", "mag-other", "h", "e"); err != store.ErrConflict {
		t.Fatalf("a MAC of another line: %v, want a conflict", err)
	}
	if u := lineOf(t, ctx, st, l.ID); u.Kind != "line" || u.Username != "conv-a" || u.MaxConnections != 3 {
		t.Fatalf("a refused change left %+v", u)
	}
	u, err := st.LineToMAG(ctx, l.ID, "00:1A:79:00:00:02", "mag001a79000002", "h2", "e2")
	if err != nil {
		t.Fatal(err)
	}
	if u.Kind != "mag" || u.MaxConnections != 1 || u.PortalToken == "" || u.Username != "mag001a79000002" || u.PasswordHash != "h2" ||
		u.PackageID == nil || *u.PackageID != p.ID || u.OwnerID == nil || *u.OwnerID != me || !u.ExpDate.Equal(*l.ExpDate) {
		t.Errorf("as a MAG line: %+v", u)
	}
	if d, err := st.LineDevices(ctx, l.ID); err != nil || len(d) != 1 || d[0].MAC != "00:1A:79:00:00:02" {
		t.Errorf("its box: %+v, %v", d, err)
	}
	if _, err := st.LineToMAG(ctx, l.ID, "00:1A:79:00:00:03", "x", "h", "e"); err != store.ErrLineKind {
		t.Errorf("a MAG line to MAG: %v", err)
	}
	back, boxes, err := st.MAGToLine(ctx, l.ID, "harbor42", "h3", "e3")
	if err != nil {
		t.Fatal(err)
	}
	if back.Kind != "line" || back.MaxConnections != 3 || back.PortalToken != "" || back.Username != "harbor42" || len(boxes) != 1 ||
		back.PackageID == nil || *back.PackageID != p.ID || !back.ExpDate.Equal(*l.ExpDate) {
		t.Errorf("back as a line: %+v, boxes %v", back, boxes)
	}
	if d, _ := st.LineDevices(ctx, l.ID); len(d) != 0 {
		t.Errorf("the box stayed: %+v", d)
	}
	if _, _, err := st.MAGToLine(ctx, l.ID, "again", "h", "e"); err != store.ErrLineKind {
		t.Errorf("a line to a line: %v", err)
	}
}

// TestBoxesTakeNoApps: a package's allowed apps never reach a MAG line – its
// box signs in with the box's user agent – on none of the ways in: when it is
// made, with another package, a renewal with another package, when the
// defaults are applied, and when a line becomes a MAG line. Back as a line it
// takes the package's apps. Countries and the ISP lock are for boxes too.
func TestBoxesTakeNoApps(t *testing.T) {
	st, pool, ctx := sfDB(t)
	me := account(t, ctx, pool, "box-reseller", "reseller", nil, 0)
	home := setRules(t, ctx, st, testPackage(t, ctx, st, pool, "BoxHome", 30, 2, 0), []string{"DE"}, []string{"PlayerOne"}, true, false)
	world := setRules(t, ctx, st, testPackage(t, ctx, st, pool, "BoxWorld", 30, 2, 0), []string{"FR"}, []string{"PlayerTwo"}, false, false)
	exp := time.Now().Add(24 * time.Hour)
	box := func(name, mac string, p *store.Package) *store.User {
		t.Helper()
		u, err := st.CreateUser(ctx, store.NewUser{Username: name, PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: 1,
			Kind: "mag", MACs: []string{mac}, PackageID: &p.ID, OwnerID: &me, ExpDate: &exp}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	all := []string{store.RuleCountries, store.RuleApps, store.RuleISPLock, store.RuleVPN}
	b := box("box-a", "00:1A:79:0B:00:01", home)
	wantRules(t, "a new MAG line", b, []string{"DE"}, nil, true, false, all...)
	l := testLine(t, ctx, st, "box-line", home, 24*time.Hour, me)
	wantRules(t, "a new line", l, []string{"DE"}, []string{"PlayerOne"}, true, false, all...)

	// nothing to apply: the box has what a box gets
	if pre, err := st.PackageRulesPreview(ctx, home.ID); err != nil || pre.Lines != 2 || pre.Change != 0 || pre.ByHand != 0 || pre.Unchanged != 2 {
		t.Errorf("preview with a box: %+v %v", pre, err)
	}
	home = setRules(t, ctx, st, home, []string{"DE", "AT"}, []string{"PlayerOne", "PlayerThree"}, true, false)
	before := lineOf(t, ctx, st, b.ID).UpdatedAt
	res, err := st.ApplyPackageRules(ctx, home.ID)
	if err != nil || res.Change != 2 {
		t.Fatalf("apply: %+v %v", res, err)
	}
	b = lineOf(t, ctx, st, b.ID)
	wantRules(t, "the box after the apply", b, []string{"DE", "AT"}, nil, true, false, all...)
	wantRules(t, "the line after the apply", lineOf(t, ctx, st, l.ID), []string{"DE", "AT"}, []string{"PlayerOne", "PlayerThree"}, true, false, all...)
	if !b.UpdatedAt.After(before) {
		t.Errorf("the apply did not move updated_at: %s, before %s", b.UpdatedAt, before)
	}
	// another package, by a change and by a renewal
	if b, _, err = st.ChangeUserPackage(ctx, b.ID, world, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	wantRules(t, "the box in another package", b, []string{"FR"}, nil, false, false, all...)
	if b, err = st.ExtendUser(ctx, b.ID, 30, home, nil); err != nil {
		t.Fatal(err)
	}
	wantRules(t, "the box renewed with another package", b, []string{"DE", "AT"}, nil, true, false, all...)

	// a line with apps of its own becomes a MAG line: they go, and with them the apps paired with it
	own := []string{"MyPlayer"}
	if _, err := st.UpdateUser(ctx, l.ID, store.UserPatch{AllowedUAs: &own}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO app_devices (user_id, device_id, token_hash) VALUES ($1, 'box-test-device', 'box-test-hash')`, l.ID); err != nil {
		t.Fatal(err)
	}
	before = lineOf(t, ctx, st, l.ID).UpdatedAt
	m, err := st.LineToMAG(ctx, l.ID, "00:1A:79:0B:00:02", "mag001a790b0002", "h", "e")
	if err != nil {
		t.Fatal(err)
	}
	wantRules(t, "a line turned into a MAG line", m, []string{"DE", "AT"}, nil, true, false, all...)
	var paired int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM app_devices WHERE user_id = $1`, l.ID).Scan(&paired); err != nil || paired != 0 {
		t.Errorf("%d apps stayed paired with the MAG line (%v)", paired, err)
	}
	if !m.UpdatedAt.After(before) {
		t.Errorf("the change to MAG did not move updated_at")
	}
	back, _, err := st.MAGToLine(ctx, l.ID, "harbor77", "h", "e")
	if err != nil {
		t.Fatal(err)
	}
	wantRules(t, "back as a line", back, []string{"DE", "AT"}, []string{"PlayerOne", "PlayerThree"}, true, false, all...)
	if !back.UpdatedAt.After(m.UpdatedAt) {
		t.Errorf("the change back did not move updated_at")
	}
}

// TestLineToMAGKeepsPaidConnections: decided on the line as it is when the
// change is made – extra connections, or an open order that buys some, stop
// it; an order that is not open any more does not.
func TestLineToMAGKeepsPaidConnections(t *testing.T) {
	st, pool, ctx := sfDB(t)
	me := account(t, ctx, pool, "paid-reseller", "reseller", nil, 0)
	p := testPackage(t, ctx, st, pool, "PaidTwo", 30, 2, 0)
	l := testLine(t, ctx, st, "paid-a", p, 24*time.Hour, me)
	order := func(status string, extra int) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO orders (ref, kind, status, user_id, package_id, description, amount_cents, currency, extra_connections)
			VALUES ($1, 'renew', $2, $3, $4, 'test', 100, 'EUR', $5)`, "paid-"+status+time.Now().Format("150405.000000"), status, l.ID, p.ID, extra); err != nil {
			t.Fatal(err)
		}
	}
	toMAG := func() error {
		_, err := st.LineToMAG(ctx, l.ID, "00:1A:79:0C:00:01", "mag001a790c0001", "h", "e")
		return err
	}
	order("pending", 1)
	if ordered, err := st.LineOrdersExtras(ctx, l.ID); err != nil || !ordered {
		t.Errorf("an open order with an extra connection: %v %v", ordered, err)
	}
	if err := toMAG(); err != store.ErrLineOrder {
		t.Errorf("with an open order that buys a connection: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE orders SET status = 'expired' WHERE user_id = $1`, l.ID); err != nil {
		t.Fatal(err)
	}
	order("pending", 0) // a plain renewal does not stand in the way
	if _, err := pool.Exec(ctx, `UPDATE users SET extra_connections = 1, max_connections = 3 WHERE id = $1`, l.ID); err != nil {
		t.Fatal(err)
	}
	if err := toMAG(); err != store.ErrLineExtras {
		t.Errorf("with an extra connection: %v", err)
	}
	if u := lineOf(t, ctx, st, l.ID); u.Kind != "line" || u.Username != "paid-a" || u.MaxConnections != 3 {
		t.Errorf("a refused change left %+v", u)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET extra_connections = 0, max_connections = 2 WHERE id = $1`, l.ID); err != nil {
		t.Fatal(err)
	}
	if err := toMAG(); err != nil {
		t.Errorf("without extra connections: %v", err)
	}
}
