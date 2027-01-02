package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestCleanFormats(t *testing.T) {
	for _, c := range []struct {
		in, want []string
		ok       bool
	}{
		{nil, []string{}, true},
		{[]string{"hls", "ts"}, []string{"ts", "hls"}, true},
		{[]string{"player", "ts", "hls", "ts"}, []string{}, true}, // all of them: no limit
		{[]string{"player"}, []string{"player"}, true},
		{[]string{"ts", "dash"}, nil, false},
	} {
		got, ok := store.CleanFormats(c.in)
		if ok != c.ok || !slices.Equal(got, c.want) {
			t.Errorf("%v: %v %v, want %v %v", c.in, got, ok, c.want, c.ok)
		}
	}
	if !store.Plays(nil, store.FormatHLS) || !store.Plays([]string{"hls"}, store.FormatHLS) || store.Plays([]string{"ts"}, store.FormatHLS) {
		t.Error("Plays")
	}
}

func streamServer(t *testing.T, ctx context.Context, pool *pgxpool.Pool, name string) int {
	t.Helper()
	var id int
	if err := pool.QueryRow(ctx, `INSERT INTO engine_servers (name, play_url, relay_addr, capacity, role, position)
		VALUES ($1, 'http://'||$1||'.example.test', '', 0, 'lb', 9) RETURNING id`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func wantDelivery(t *testing.T, what string, u *store.User, server int, formats []string, rule string, follows ...string) {
	t.Helper()
	if u.PreferServer != server || !sameList(u.OutFormats, formats) || u.ConnRule != rule {
		t.Errorf("%s: server %d formats %v rule %q, want %d %v %q", what, u.PreferServer, u.OutFormats, u.ConnRule, server, formats, rule)
	}
	got := slices.DeleteFunc(slices.Clone(u.PackageRules), func(k string) bool { return slices.Contains(accessRules([]string{k}), k) })
	if !sameList(got, follows) {
		t.Errorf("%s: from the package %v, want %v", what, got, follows)
	}
}

// TestLineDeliveryFollowsPackage: how a line is served comes from its package
// until the line gets a value of its own, through the same steps as the
// access rules: a new line, an edit, another package, applying the defaults,
// and a stream server that is removed.
func TestLineDeliveryFollowsPackage(t *testing.T) {
	st, pool, ctx := sfDB(t)
	me := account(t, ctx, pool, "delivery-reseller", "reseller", nil, 0)
	one, two := streamServer(t, ctx, pool, "dl-one"), streamServer(t, ctx, pool, "dl-two")
	set := func(p *store.Package, server int, formats []string, rule string) *store.Package {
		t.Helper()
		out, err := st.SavePackage(ctx, p.ID, store.PackageInput{PreferServer: &server, OutFormats: &formats, ConnRule: &rule})
		if err != nil {
			t.Fatal(err)
		}
		if out.Rules.PreferServer != server || !sameList(out.Rules.OutFormats, formats) || out.Rules.ConnRule != rule {
			t.Fatalf("package %+v", out.Rules)
		}
		return out
	}
	all := []string{store.RuleServer, store.RuleFormats, store.RuleConn}
	plainPkg := testPackage(t, ctx, st, pool, "Plain", 30, 2, 1)
	wantDelivery(t, "a package without defaults", testLine(t, ctx, st, "dl-plain", plainPkg, time.Hour, me), 0, nil, store.ConnRefuse, all...)
	wantDelivery(t, "no package", testLine(t, ctx, st, "dl-none", nil, time.Hour, me), 0, nil, store.ConnRefuse, all...)

	p := set(testPackage(t, ctx, st, pool, "Home", 30, 2, 1), one, []string{"hls", "player"}, store.ConnHome)
	l := testLine(t, ctx, st, "dl-a", p, time.Hour, me)
	wantDelivery(t, "a new line", l, one, []string{"hls", "player"}, store.ConnHome, all...)

	// given by its maker
	rule := store.ConnNewest
	u, err := st.CreateUser(ctx, store.NewUser{Username: "dl-b", PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: 1, PackageID: &p.ID,
		Also: &store.UserPatch{ConnRule: &rule}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantDelivery(t, "the rule given", u, one, []string{"hls", "player"}, store.ConnNewest, store.RuleServer, store.RuleFormats)
	b := u.ID

	// saved as it is: still the package's; another value: the line's own
	same, srv := []string{"player", "hls"}, one
	if u, err = st.UpdateUser(ctx, l.ID, store.UserPatch{OutFormats: &same, PreferServer: &srv}); err != nil {
		t.Fatal(err)
	}
	wantDelivery(t, "saved as it was", u, one, []string{"hls", "player"}, store.ConnHome, all...)
	none := 0
	if u, err = st.UpdateUser(ctx, l.ID, store.UserPatch{PreferServer: &none}); err != nil {
		t.Fatal(err)
	}
	wantDelivery(t, "no server by hand", u, 0, []string{"hls", "player"}, store.ConnHome, store.RuleFormats, store.RuleConn)

	// the defaults change: the lines keep theirs until they are applied
	p = set(p, two, []string{}, store.ConnHomeMove)
	wantDelivery(t, "before the apply", lineOf(t, ctx, st, l.ID), 0, []string{"hls", "player"}, store.ConnHome, store.RuleFormats, store.RuleConn)
	pre, err := st.PackageRulesPreview(ctx, p.ID)
	if err != nil || pre.Lines != 2 || pre.Change != 2 || pre.ByHand != 2 {
		t.Fatalf("preview %+v %v", pre, err)
	}
	if _, err := st.ApplyPackageRules(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	wantDelivery(t, "applied, its own server stays", lineOf(t, ctx, st, l.ID), 0, nil, store.ConnHomeMove, store.RuleFormats, store.RuleConn)
	wantDelivery(t, "applied, its own rule stays", lineOf(t, ctx, st, b), two, nil, store.ConnNewest, store.RuleServer, store.RuleFormats)

	// another package: its defaults for what the line has none of its own for
	if _, _, err = st.ChangeUserPackage(ctx, b, plainPkg, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	wantDelivery(t, "moved", lineOf(t, ctx, st, b), 0, nil, store.ConnNewest, store.RuleServer, store.RuleFormats)

	// a stream server that is removed leaves none, on packages and lines
	srv = two
	if _, err = st.UpdateUser(ctx, l.ID, store.UserPatch{PreferServer: &srv}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM engine_servers WHERE id = $1`, two); err != nil {
		t.Fatal(err)
	}
	if got := lineOf(t, ctx, st, l.ID).PreferServer; got != 0 {
		t.Errorf("the line still names the removed server %d", got)
	}
	if got, err := st.PackageByID(ctx, p.ID); err != nil || got.Rules.PreferServer != 0 {
		t.Errorf("the package still names the removed server: %+v %v", got, err)
	}
	// a server that does not exist is refused
	gone := 999999
	if _, err = st.UpdateUser(ctx, l.ID, store.UserPatch{PreferServer: &gone}); err != store.ErrInvalidRef {
		t.Errorf("an unknown server: %v", err)
	}
}
