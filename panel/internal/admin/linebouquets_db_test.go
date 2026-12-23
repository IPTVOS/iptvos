package admin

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

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestResellerLineBouquets: a reseller's line gets the bouquets of its
// package, all by default; the reseller may leave some out on create and on
// edit (MAG lines too), never add one outside the package nor leave none;
// a package without bouquets gives no choice; what the team gave the line
// besides stays; staff choose freely; a renewal with the same package keeps
// the choice; package changes still follow to the line (pkgfollow.go).
// Runs against a throwaway database (IPTVOS_TEST_DATABASE_URL).
func TestResellerLineBouquets(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	cfg := &config.Config{SecretKey: "linebouquets-test-secret-key", SessionTTL: time.Hour}
	guard, err := adminauth.New(cfg, st, c, b, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	guard.SetSettings(set)
	h := New(cfg, b, log, auth.NewService(st, c), st, c, nil, guard, nil, set, nil, nil, nil, nil, nil, nil, nil)

	sfx := words.Digits(8)
	bouquet := func(name string) int {
		t.Helper()
		var id int
		if err := pool.QueryRow(ctx, `INSERT INTO bouquets (name) VALUES ($1) RETURNING id`, name+sfx).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	b1, b2, b3 := bouquet("lb-one"), bouquet("lb-two"), bouquet("lb-three")
	pkgOf := func(name string, bouquets ...int) int {
		t.Helper()
		var id int
		if err := pool.QueryRow(ctx, `INSERT INTO packages (name, duration_days, max_connections, credits, is_trial, enabled)
			VALUES ($1, 30, 1, 0, false, true) RETURNING id`, name+sfx).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for _, bq := range bouquets {
			if _, err := pool.Exec(ctx, `INSERT INTO package_bouquets (package_id, bouquet_id) VALUES ($1, $2)`, id, bq); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	pkg, bare := pkgOf("lb-pkg", b1, b2), pkgOf("lb-bare")
	account := func(name, role string) *store.Admin {
		t.Helper()
		a, err := st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	res, other, owner := account("lbres", store.RoleReseller), account("lbother", store.RoleReseller), account("lbowner", "owner")
	as := func(a *store.Admin) *adminauth.Principal { return &adminauth.Principal{Admin: a, Role: a.Role} }

	type reply struct {
		ID         int64                  `json:"id"`
		BouquetIDs []int                  `json:"bouquet_ids"`
		Error      *struct{ Code string } `json:"error"`
	}
	call := func(fn http.HandlerFunc, p *adminauth.Principal, method, id, body string) (int, reply) {
		t.Helper()
		r := httptest.NewRequest(method, "/api/admin/lines/"+id, strings.NewReader(body))
		if id != "" {
			r.SetPathValue("id", id)
		}
		r = r.WithContext(adminauth.WithPrincipal(r.Context(), p))
		w := httptest.NewRecorder()
		fn(w, r)
		var out reply
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	n := 0
	create := func(p *adminauth.Principal, pkgID int, extra string) (int, reply) {
		t.Helper()
		n++
		return call(h.createLine, p, "POST", "", `{"username":"lb`+sfx+strconv.Itoa(n)+`","password":"pass1234","package_id":`+strconv.Itoa(pkgID)+extra+`}`)
	}
	update := func(p *adminauth.Principal, id int64, body string) (int, reply) {
		t.Helper()
		return call(h.updateLine, p, "PATCH", strconv.FormatInt(id, 10), body)
	}
	bouquetsOf := func(id int64) []int {
		t.Helper()
		ids, err := st.LineBouquetIDs(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	want := func(name string, got []int, ids ...int) {
		t.Helper()
		slices.Sort(ids)
		if !slices.Equal(got, ids) {
			t.Fatalf("%s: bouquets %v, want %v", name, got, ids)
		}
	}
	code := func(r reply) string {
		if r.Error == nil {
			return ""
		}
		return r.Error.Code
	}

	// create: all of the package's by default, a part of them, nothing else
	code1, all := create(as(res), pkg, "")
	if code1 != 201 {
		t.Fatalf("create: %d %+v", code1, all)
	}
	want("default", bouquetsOf(all.ID), b1, b2)
	if c, l := create(as(res), pkg, `,"bouquet_ids":[`+strconv.Itoa(b2)+`]`); c != 201 {
		t.Fatalf("create with one: %d %+v", c, l)
	} else {
		want("one of the package's", bouquetsOf(l.ID), b2)
	}
	for _, tc := range []struct {
		name   string
		pkg    int
		extra  string
		status int
		code   string
	}{
		{"a bouquet outside the package", pkg, `,"bouquet_ids":[` + strconv.Itoa(b1) + `,` + strconv.Itoa(b3) + `]`, 403, "error.line_bouquet_not_in_package"},
		{"an empty list", pkg, `,"bouquet_ids":[]`, 400, "error.line_bouquet_required"},
		{"a package without bouquets", bare, `,"bouquet_ids":[` + strconv.Itoa(b1) + `]`, 403, "error.line_bouquet_not_in_package"},
		{"a MAG line outside the package", pkg, `,"kind":"mag","macs":["00:1A:79:00:41:01"],"bouquet_ids":[` + strconv.Itoa(b3) + `]`, 403, "error.line_bouquet_not_in_package"},
	} {
		if c, l := create(as(res), tc.pkg, tc.extra); c != tc.status || code(l) != tc.code {
			t.Errorf("create, %s: %d %+v, want %d %s", tc.name, c, l, tc.status, tc.code)
		}
	}
	if c, l := create(as(res), bare, ""); c != 201 {
		t.Fatalf("create without bouquets: %d %+v", c, l)
	} else {
		want("package without bouquets", bouquetsOf(l.ID), []int{}...)
	}
	if c, l := create(as(res), pkg, `,"kind":"mag","macs":["00:1A:79:00:41:02"],"bouquet_ids":[`+strconv.Itoa(b1)+`]`); c != 201 {
		t.Fatalf("MAG line: %d %+v", c, l)
	} else {
		want("MAG line", bouquetsOf(l.ID), b1)
	}
	// staff keep their full choice
	if c, l := create(as(owner), pkg, `,"bouquet_ids":[`+strconv.Itoa(b3)+`]`); c != 201 {
		t.Fatalf("staff create: %d %+v", c, l)
	} else {
		want("staff", bouquetsOf(l.ID), b3)
	}

	// edit: untick and tick again, nothing outside, not none, not someone else's line
	if c, l := update(as(res), all.ID, `{"bouquet_ids":[`+strconv.Itoa(b1)+`]}`); c != 200 {
		t.Fatalf("untick: %d %+v", c, l)
	}
	want("unticked", bouquetsOf(all.ID), b1)
	if c, l := update(as(res), all.ID, `{"bouquet_ids":[`+strconv.Itoa(b1)+`,`+strconv.Itoa(b2)+`]}`); c != 200 {
		t.Fatalf("tick again: %d %+v", c, l)
	}
	want("ticked again", bouquetsOf(all.ID), b1, b2)
	for _, tc := range []struct {
		name   string
		p      *adminauth.Principal
		body   string
		status int
		code   string
	}{
		{"a bouquet outside the package", as(res), `{"bouquet_ids":[` + strconv.Itoa(b3) + `]}`, 403, "error.line_bouquet_not_in_package"},
		{"an empty list", as(res), `{"bouquet_ids":[]}`, 400, "error.line_bouquet_required"},
		{"another reseller's line", as(other), `{"bouquet_ids":[` + strconv.Itoa(b1) + `]}`, 404, "error.not_found"},
	} {
		if c, l := update(tc.p, all.ID, tc.body); c != tc.status || code(l) != tc.code {
			t.Errorf("edit, %s: %d %+v, want %d %s", tc.name, c, l, tc.status, tc.code)
		}
	}
	want("after the refusals", bouquetsOf(all.ID), b1, b2)
	// a bouquet the team gave besides stays when the reseller chooses
	if c, l := update(as(owner), all.ID, `{"bouquet_ids":[`+strconv.Itoa(b1)+`,`+strconv.Itoa(b2)+`,`+strconv.Itoa(b3)+`]}`); c != 200 {
		t.Fatalf("staff edit: %d %+v", c, l)
	}
	if c, l := update(as(res), all.ID, `{"bouquet_ids":[`+strconv.Itoa(b2)+`]}`); c != 200 {
		t.Fatalf("untick with an extra: %d %+v", c, l)
	}
	want("the team's extra", bouquetsOf(all.ID), b2, b3)
	if c, l := update(as(owner), all.ID, `{"bouquet_ids":[`+strconv.Itoa(b1)+`]}`); c != 200 {
		t.Fatalf("staff edit: %d %+v", c, l)
	}

	// a renewal with its own package keeps the choice
	p, err := st.PackageByID(ctx, pkg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ExtendUser(ctx, all.ID, 30, p, nil); err != nil {
		t.Fatal(err)
	}
	want("renewed", bouquetsOf(all.ID), b1)
	// the package's changes follow: added given, removed taken (none left: the package's)
	ids := []int{b1, b2, b3}
	if _, err := st.SavePackage(ctx, pkg, store.PackageInput{BouquetIDs: &ids}); err != nil {
		t.Fatal(err)
	}
	want("bouquet added to the package", bouquetsOf(all.ID), b1, b3)
	ids = []int{b2, b3}
	if _, err := st.SavePackage(ctx, pkg, store.PackageInput{BouquetIDs: &ids}); err != nil {
		t.Fatal(err)
	}
	want("bouquet removed from the package", bouquetsOf(all.ID), b3)
}
