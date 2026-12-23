package admin

import (
	"context"
	"encoding/json"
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

// TestLineAdminNotes: the team writes and reads a line's admin notes; the
// reseller who owns the line sees none of them (not even the key) and
// cannot set them, on create or on edit; its own notes stay its own.
// Runs against a throwaway database (IPTVOS_TEST_DATABASE_URL).
func TestLineAdminNotes(t *testing.T) {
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
	var pkg int
	if err := pool.QueryRow(ctx, `INSERT INTO packages (name, duration_days, max_connections, credits, is_trial, enabled)
		VALUES ($1, 30, 1, 0, false, true) RETURNING id`, "an-pkg"+sfx).Scan(&pkg); err != nil {
		t.Fatal(err)
	}
	account := func(name, role string) *store.Admin {
		t.Helper()
		a, err := st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	res, owner := account("anres", store.RoleReseller), account("anowner", "owner")
	as := func(a *store.Admin) *adminauth.Principal { return &adminauth.Principal{Admin: a, Role: a.Role} }
	call := func(fn http.HandlerFunc, p *adminauth.Principal, method, id, body string) (int, string) {
		t.Helper()
		r := httptest.NewRequest(method, "/api/admin/lines/"+id, strings.NewReader(body))
		if id != "" {
			r.SetPathValue("id", id)
		}
		r = r.WithContext(adminauth.WithPrincipal(r.Context(), p))
		w := httptest.NewRecorder()
		fn(w, r)
		return w.Code, w.Body.String()
	}
	adminNotes := func(id int64) string {
		t.Helper()
		var n string
		if err := pool.QueryRow(ctx, `SELECT admin_notes FROM users WHERE id = $1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// the team creates the reseller's line with admin notes
	code, body := call(h.createLine, as(owner), "POST", "", `{"username":"an`+sfx+`","password":"pass1234","package_id":`+strconv.Itoa(pkg)+
		`,"owner_id":`+strconv.FormatInt(res.ID, 10)+`,"notes":"shop A","admin_notes":" owes 10 "}`)
	var line struct {
		ID         int64   `json:"id"`
		AdminNotes *string `json:"admin_notes"`
	}
	if err := json.Unmarshal([]byte(body), &line); err != nil || code != http.StatusCreated || line.AdminNotes == nil || *line.AdminNotes != "owes 10" {
		t.Fatalf("create %d %s", code, body)
	}
	id := strconv.FormatInt(line.ID, 10)
	if code, body := call(h.listLines, as(owner), "GET", "", ""); code != http.StatusOK || !strings.Contains(body, `"admin_notes":"owes 10"`) {
		t.Fatalf("team list %d", code)
	}
	// the reseller: nothing of them in its list or in a reply, and no way to write them
	if code, body := call(h.listLines, as(res), "GET", "", ""); code != http.StatusOK || !strings.Contains(body, `"shop A"`) || strings.Contains(body, "admin_notes") || strings.Contains(body, "owes") {
		t.Fatalf("reseller list %d %s", code, body)
	}
	if code, body := call(h.updateLine, as(res), "PATCH", id, `{"notes":"shop B"}`); code != http.StatusOK || strings.Contains(body, "admin_notes") {
		t.Fatalf("reseller edit %d %s", code, body)
	}
	if code, _ := call(h.updateLine, as(res), "PATCH", id, `{"admin_notes":""}`); code != http.StatusForbidden || adminNotes(line.ID) != "owes 10" {
		t.Fatalf("reseller cleared admin notes: %d", code)
	}
	if code, _ := call(h.createLine, as(res), "POST", "", `{"username":"an2`+sfx+`","password":"pass1234","package_id":`+strconv.Itoa(pkg)+`,"admin_notes":"x"}`); code != http.StatusForbidden {
		t.Fatalf("reseller created admin notes: %d", code)
	}
	// the team changes them; the line's own notes stay
	if code, _ := call(h.updateLine, as(owner), "PATCH", id, `{"admin_notes":"paid"}`); code != http.StatusOK || adminNotes(line.ID) != "paid" {
		t.Fatalf("team edit %d", code)
	}
	var notes string
	if err := pool.QueryRow(ctx, `SELECT notes FROM users WHERE id = $1`, line.ID).Scan(&notes); err != nil || notes != "shop B" {
		t.Fatalf("notes %q", notes)
	}

	// the line's VOD mode (#34): the team's to set; the reseller neither sees nor sets it
	vodMode := func() string {
		t.Helper()
		var m string
		if err := pool.QueryRow(ctx, `SELECT vod_mode FROM users WHERE id = $1`, line.ID).Scan(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if vodMode() != "auto" {
		t.Fatalf("default vod_mode %q", vodMode())
	}
	if code, body := call(h.updateLine, as(owner), "PATCH", id, `{"vod_mode":"variant"}`); code != http.StatusOK || !strings.Contains(body, `"vod_mode":"variant"`) || vodMode() != "variant" {
		t.Fatalf("team vod_mode %d %s", code, body)
	}
	if code, body := call(h.listLines, as(owner), "GET", "", ""); code != http.StatusOK || !strings.Contains(body, `"vod_mode":"variant"`) {
		t.Fatalf("team list without the vod_mode %d", code)
	}
	if code, _ := call(h.updateLine, as(owner), "PATCH", id, `{"vod_mode":"fast"}`); code != http.StatusBadRequest || vodMode() != "variant" {
		t.Fatalf("a bad vod_mode: %d", code)
	}
	if code, body := call(h.listLines, as(res), "GET", "", ""); code != http.StatusOK || strings.Contains(body, "vod_mode") {
		t.Fatalf("reseller list shows the vod_mode %d", code)
	}
	if code, _ := call(h.updateLine, as(res), "PATCH", id, `{"vod_mode":"direct"}`); code != http.StatusForbidden || vodMode() != "variant" {
		t.Fatalf("reseller set the vod_mode: %d", code)
	}
	if code, body := call(h.createLine, as(owner), "POST", "", `{"username":"an3`+sfx+`","password":"pass1234","package_id":`+strconv.Itoa(pkg)+`,"vod_mode":"direct"}`); code != http.StatusCreated || !strings.Contains(body, `"vod_mode":"direct"`) {
		t.Fatalf("team create with vod_mode %d %s", code, body)
	}
	_, _ = pool.Exec(ctx, `DELETE FROM users WHERE username LIKE $1`, "an%"+sfx)
}
