package admin

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/statuspage"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestStatusComponentGone: a component that goes away while it fails (the
// shop is switched off, a server deleted) ends what it left open – also one
// that went away before the panel did that; a component the panel could not
// ask for stays as it is.
func TestStatusComponentGone(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	clean := func() {
		for _, q := range []string{`DELETE FROM status_components`, `DELETE FROM status_periods`, `DELETE FROM status_maintenance`,
			`DELETE FROM ticket_incidents WHERE source LIKE 'auto:status:%'`, `DELETE FROM ops_incidents WHERE key LIKE 'status:%'`} {
			_, _ = pool.Exec(context.Background(), q)
		}
	}
	clean()
	t.Cleanup(clean)
	h := testHandler(t)
	h.st = store.New(pool)
	h.set = settings.New(h.st)
	if err := h.set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h.notify = notify.New(h.st, nil, h.b, h.log, nil, func() string { return "Test" }, "")
	go h.notify.Run(ctx)
	h.status = statusRun{kick: make(chan struct{}, 1)}
	const lb, shop = "server:7", "shop"
	probes := func(keys ...string) {
		h.status.probes = func(context.Context) []statusProbe {
			out := []statusProbe{}
			for _, k := range keys {
				p := statusProbe{key: k, pos: 100, result: statuspage.ResultDown, team: k, link: "/test/" + k}
				if u, ok := strings.CutPrefix(k, "?"); ok {
					p = statusProbe{key: u, unknown: true}
				} else if k == "panel" {
					p.result = statuspage.ResultOK
				}
				out = append(out, p)
			}
			return out
		}
	}
	// open: a public incident, an open period, the team's incident
	open := func(key string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM ticket_incidents WHERE source = 'auto:status:' || $1 AND status = 'open') +
			(SELECT count(*) FROM status_periods WHERE component = $1 AND ended_at IS NULL) +
			(SELECT count(*) FROM ops_incidents WHERE key = 'status:' || $1 AND state <> 'resolved')`, key).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	wait := func(key string, want int) {
		t.Helper()
		for range 100 { // the team's incident is written in the background
			if open(key) == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s: %d open, want %d", key, open(key), want)
	}
	t0 := time.Now().Add(-3 * time.Hour)
	min := 0
	check := func() { h.statusChecks(ctx, t0.Add(time.Duration(min)*time.Minute)); min += 5 }
	probes("panel", lb, shop)
	for range 3 {
		check()
	}
	wait(lb, 3)
	wait(shop, 3)

	// the queries failed, or nothing was checked at all: nothing ends
	for _, k := range [][]string{{"panel", "?server:", "?shop"}, {}} {
		probes(k...)
		check()
		check()
		for _, key := range []string{lb, shop} {
			if c, err := h.st.StatusComponent(ctx, key); err != nil || c.Retired || c.State != "outage" || open(key) != 3 {
				t.Fatalf("%v: %s ended: %+v %v, %d open", k, key, c, err, open(key))
			}
		}
	}

	// the server is deleted; the shop stays
	probes("panel", shop)
	check()
	wait(lb, 0)
	if c, _ := h.st.StatusComponent(ctx, lb); !c.Retired || c.State != "ok" || c.IncidentID != nil || c.OpsKey != "" || c.Fails != 0 {
		t.Fatalf("gone: %+v", c)
	}
	wait(shop, 3)

	// one an earlier version retired and left open
	if _, err := pool.Exec(ctx, `UPDATE status_components SET retired = true WHERE key = $1`, shop); err != nil {
		t.Fatal(err)
	}
	probes("panel")
	check()
	wait(shop, 0)
}
