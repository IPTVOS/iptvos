package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

type lineEnv struct {
	t    *testing.T
	ctx  context.Context
	h    *Handler
	st   *store.Store
	pool *pgxpool.Pool
	c    *cache.Cache
	set  *settings.Service
	sfx  string
}

func newLineEnv(t *testing.T) *lineEnv {
	t.Helper()
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute, ConnWindow: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	cfg := &config.Config{SecretKey: "lineprice-test-secret-key", SessionTTL: time.Hour}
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
	return &lineEnv{t: t, ctx: ctx, h: h, st: st, pool: pool, c: c, set: set, sfx: words.Digits(8)}
}

func (e *lineEnv) account(name, role string, credits int64) *store.Admin {
	e.t.Helper()
	a, err := e.st.CreateAdmin(e.ctx, store.NewAdmin{Username: name + e.sfx, Email: name + e.sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE admins SET credits = $2 WHERE id = $1`, a.ID, int64(credit.Whole(credits))); err != nil {
		e.t.Fatal(err)
	}
	return a
}

func (e *lineEnv) credits(a *store.Admin) credit.Amount {
	e.t.Helper()
	now, err := e.st.AdminByID(e.ctx, a.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return now.Credits
}

func (e *lineEnv) pkg(name string, conns int, credits int64) int {
	e.t.Helper()
	var id int
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO packages (name, duration_days, max_connections, credits, enabled) VALUES ($1, 30, $2, $3, true) RETURNING id`,
		name+e.sfx, conns, int64(credit.Whole(credits))).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// line makes a line with the given days left (0 = it never expires).
func (e *lineEnv) line(name string, owner *store.Admin, pkg, conns, days int) int64 {
	e.t.Helper()
	nu := store.NewUser{Username: name + e.sfx, PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: conns, OwnerID: &owner.ID, PackageID: &pkg}
	if days > 0 {
		exp := time.Now().Add(time.Duration(days) * 24 * time.Hour)
		nu.ExpDate = &exp
	}
	u, err := e.st.CreateUser(e.ctx, nu, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return u.ID
}

func (e *lineEnv) call(fn http.HandlerFunc, a *store.Admin, method string, id int64, body string, out any) int {
	e.t.Helper()
	r := httptest.NewRequest(method, "/api/admin/lines", strings.NewReader(body))
	if id != 0 {
		r.SetPathValue("id", strconv.FormatInt(id, 10))
	}
	r = r.WithContext(adminauth.WithPrincipal(r.Context(), &adminauth.Principal{Admin: a, Role: a.Role}))
	w := httptest.NewRecorder()
	fn(w, r)
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			e.t.Fatalf("%s: %v", w.Body, err)
		}
	}
	return w.Code
}

type errReply struct {
	Error struct{ Code string } `json:"error"`
}

// TestLineQuote: what the panel shows before an extension or a package change
// is what it then takes, for one line and for many; lines that never expire
// are counted and left alone.
func TestLineQuote(t *testing.T) {
	e := newLineEnv(t)
	res, other, owner := e.account("qres", store.RoleReseller, 100), e.account("qother", store.RoleReseller, 100), e.account("qowner", "owner", 0)
	small, big := e.pkg("q-small", 1, 2), e.pkg("q-big", 3, 6)
	a, b := e.line("qa", res, small, 1, 15), e.line("qb", res, big, 3, 15)
	never, foreign := e.line("qnever", res, small, 1, 0), e.line("qforeign", other, small, 1, 15)

	var q lineQuote
	body := func(action string, pkg int, ids ...int64) string {
		list, _ := json.Marshal(ids)
		return fmt.Sprintf(`{"action":%q,"package_id":%d,"ids":%s}`, action, pkg, list)
	}
	if c := e.call(e.h.quoteLines, res, "POST", 0, body("extend", big, a, b, never, foreign), &q); c != 200 {
		t.Fatalf("quote: %d", c)
	}
	// a: 6 + (6−2) × 15/30 = 8; b: 6
	if q.Lines != 2 || q.NeverExpires != 1 || q.Credits != credit.Whole(14) || q.Upgrade != credit.Whole(2) || q.Upgraded != 1 || q.Free {
		t.Fatalf("quote: %+v", q)
	}
	var r bulkResult
	if c := e.call(e.h.bulkLines, res, "POST", 0, body("extend", big, a, b, never), &r); c != 200 || r.OK != 2 || len(r.Failed) != 0 || r.NeverExpires != 1 {
		t.Fatalf("bulk: %d %+v", c, r)
	}
	if got := e.credits(res); got != credit.Whole(100-14) {
		t.Fatalf("taken: %s left, the quote said 14", got)
	}
	if u, _ := e.st.UserByID(e.ctx, never); u.ExpDate != nil || u.MaxConnections != 1 {
		t.Fatalf("the line that never expires changed: %+v", u)
	}
	// one line alone: refused, with the reason
	var er errReply
	if c := e.call(e.h.extendLine, res, "POST", never, fmt.Sprintf(`{"package_id":%d}`, small), &er); c != 409 || er.Error.Code != errNeverExpires {
		t.Fatalf("extend a line that never expires: %d %+v", c, er)
	}
	// staff pay nothing; the same rule for lines without an end
	if c := e.call(e.h.quoteLines, owner, "POST", 0, body("extend", big, a, never), &q); c != 200 || !q.Free || q.Credits != 0 {
		t.Fatalf("staff: %d %+v", c, q)
	}
	if c := e.call(e.h.extendLine, owner, "POST", never, `{"days":30}`, &er); c != 409 || er.Error.Code != errNeverExpires {
		t.Fatalf("staff extend by days: %d %+v", c, er)
	}

	// change package: the expiry stays, the shown price is taken
	c1 := e.line("qc", res, small, 1, 15)
	q = lineQuote{}
	if c := e.call(e.h.quoteLines, res, "POST", 0, body("package", big, c1), &q); c != 200 || q.Credits != credit.Whole(2) || q.Upgrade != credit.Whole(2) {
		t.Fatalf("quote a package change: %d %+v", c, q)
	}
	before := e.credits(res)
	var ch struct{ Charged credit.Amount }
	if c := e.call(e.h.changeLinePackage, res, "POST", c1, fmt.Sprintf(`{"package_id":%d}`, big), &ch); c != 200 || ch.Charged != q.Credits || before-e.credits(res) != q.Credits {
		t.Fatalf("change: %d %+v, %s taken", c, ch, before-e.credits(res))
	}
	if c := e.call(e.h.quoteLines, res, "POST", 0, body("package", small, c1), &q); c != 200 || q.Credits != 0 {
		t.Fatalf("a smaller package: %d %+v", c, q)
	}
}

// TestOneLine: one line is read on its own, within the caller's scope, and its
// connections are the ones of the list.
func TestOneLine(t *testing.T) {
	e := newLineEnv(t)
	res, other := e.account("ores", store.RoleReseller, 0), e.account("oother", store.RoleReseller, 0)
	pkg := e.pkg("o-pkg", 2, 1)
	id := e.line("oline", res, pkg, 2, 30)
	for _, s := range []string{"s1", "s2"} {
		if ok, _, err := e.c.AddConnection(e.ctx, id, s, "198.51.100.7", 5, false, false); err != nil || !ok {
			t.Fatalf("connection: %v %v", ok, err)
		}
	}
	var one lineView
	if c := e.call(e.h.getLine, res, "GET", id, "", &one); c != 200 || one.ID != id || one.ActiveConnections != 2 || one.PackageID == nil || *one.PackageID != pkg {
		t.Fatalf("one line: %d %+v", c, one)
	}
	if c := e.call(e.h.getLine, other, "GET", id, "", nil); c != 404 {
		t.Fatalf("another reseller's line: %d", c)
	}
	var list []lineView
	if c := e.call(e.h.listLines, res, "GET", 0, "", &list); c != 200 || len(list) != 1 || list[0].ActiveConnections != 2 {
		t.Fatalf("list: %d %+v", c, list)
	}
}

// TestRotatedPortalAddress: the new portal address of a MAG line is on the
// portal host, like the one the line shows.
func TestRotatedPortalAddress(t *testing.T) {
	e := newLineEnv(t)
	owner := e.account("rowner", "owner", 0)
	if _, err := e.set.Update(e.ctx, map[string]any{"mag_portal_host": "portal.example.test"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.set.Update(e.ctx, map[string]any{"mag_portal_host": ""}) })
	u, err := e.st.CreateUser(e.ctx, store.NewUser{Username: "mag" + e.sfx, PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: 1,
		Kind: "mag", MACs: []string{"00:1A:79:0" + e.sfx[:1] + ":" + e.sfx[1:3] + ":" + e.sfx[3:5]}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var shown, rotated struct{ Portal, Token string }
	if c := e.call(e.h.rotatePortalToken, owner, "POST", u.ID, "{}", &rotated); c != 200 {
		t.Fatalf("rotate: %d", c)
	}
	if c := e.call(e.h.lineAccess, owner, "GET", u.ID, "", &shown); c != 200 || shown.Portal == "" {
		t.Fatalf("access: %d", c)
	}
	if rotated.Portal != shown.Portal || !strings.HasPrefix(rotated.Portal, "http://portal.example.test/") {
		t.Fatalf("after the change %q, on the line %q", rotated.Portal, shown.Portal)
	}
}

// TestExtendOwnPackages: lines renewed together each keep their own package;
// the price shown is the one taken, and a line without a package it can be
// extended with is counted, left out and reported.
func TestExtendOwnPackages(t *testing.T) {
	e := newLineEnv(t)
	res, other := e.account("ores", store.RoleReseller, 100), e.account("oother", store.RoleReseller, 100)
	small, big, off := e.pkg("o-small", 1, 2), e.pkg("o-big", 3, 6), e.pkg("o-off", 1, 1)
	a, b, c := e.line("oa", res, small, 1, 5), e.line("ob", res, big, 3, 5), e.line("oc", res, off, 1, 5)
	foreign := e.line("oforeign", other, small, 1, 5)
	if _, err := e.pool.Exec(e.ctx, `UPDATE packages SET enabled = false WHERE id = $1`, off); err != nil {
		t.Fatal(err)
	}
	ids := fmt.Sprintf(`"ids":[%d,%d,%d,%d],"own_package":true}`, a, b, c, foreign)
	var q lineQuote
	if code := e.call(e.h.quoteLines, res, "POST", 0, `{"action":"extend",`+ids, &q); code != 200 || q.Lines != 2 || q.NoPackage != 1 || q.Credits != credit.Whole(8) || q.Upgraded != 0 {
		t.Fatalf("quote: %d %+v", code, q)
	}
	var er errReply
	if code := e.call(e.h.quoteLines, res, "POST", 0, `{"action":"package",`+ids, &er); code != 400 {
		t.Fatalf("own_package for a package change: %d", code)
	}
	var r bulkResult
	if code := e.call(e.h.bulkLines, res, "POST", 0, `{"action":"extend",`+ids, &r); code != 200 || r.OK != 2 || len(r.Failed) != 2 {
		t.Fatalf("bulk: %d %+v", code, r)
	}
	if got := e.credits(res); got != credit.Whole(100-8) {
		t.Fatalf("%s left, the quote said 8", got)
	}
	for id, want := range map[int64]int{a: small, b: big, c: off, foreign: small} {
		u, err := e.st.UserByID(e.ctx, id)
		if err != nil || u.PackageID == nil || *u.PackageID != want {
			t.Fatalf("line %d: %+v %v", id, u, err)
		}
		if longer := time.Until(*u.ExpDate) > 30*24*time.Hour; longer != (id == a || id == b) {
			t.Fatalf("line %d ends %s", id, u.ExpDate)
		}
	}
}
