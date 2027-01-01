package streamlink

import (
	"context"
	"io"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	paneldb "github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
)

// TestVODPaceSetting (IPTVOS_TEST_DATABASE_URL): a panel with lines starts
// without a pace and a new one with the default, decided once and kept; the
// setting takes 0 and 3–10; the servers get it with the lines that are never
// paced, on a new control stream and when either changes.
func TestVODPaceSetting(t *testing.T) {
	if firstVODPace(true) != 0 || firstVODPace(false) != DefaultVODPace || !validVODPace(DefaultVODPace) {
		t.Fatal("a panel with lines starts unpaced, a new one with the default")
	}
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := paneldb.Connect(ctx, paneldb.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := paneldb.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var uid int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password) VALUES ($1, 'x') RETURNING id`, "pace-"+time.Now().Format("150405.000000")).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, uid)
		pool.Exec(ctx, `DELETE FROM settings WHERE key = $1`, settingPace)
	})
	if _, err := pool.Exec(ctx, `DELETE FROM settings WHERE key = $1`, settingPace); err != nil {
		t.Fatal(err)
	}
	box, err := secure.NewBox("vod pace test secret key")
	if err != nil {
		t.Fatal(err)
	}
	e, err := New(Options{Pool: pool, Box: box, DataDir: t.TempDir(), Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if s, _ := e.d.setting(ctx, settingPace, ""); e.VODPace() != 0 || s != "0" {
		t.Fatalf("a panel with lines: pace %d, stored %q", e.VODPace(), s)
	}
	for _, bad := range []int{-1, 1, 2, 11} {
		if err := e.SetSettings(ctx, SettingsIn{VODPace: &bad}); err == nil {
			t.Errorf("a pace of %d was taken", bad)
		}
	}
	five := 5
	if err := e.SetSettings(ctx, SettingsIn{VODPace: &five}); err != nil || e.GetSettings().VODPace != 5 {
		t.Fatalf("set 5: %v, %d", err, e.GetSettings().VODPace)
	}
	e.vodFreeLines([]line{{ID: 9, Kind: "restream"}, {ID: 4}, {ID: 3, Kind: "restream"}})
	e.mu.Lock()
	changed, m := e.policyChanged, e.policyMsg()
	e.mu.Unlock()
	if !changed || m.Type != uplink.MsgPolicy || m.VODPace == nil || m.VODPace.Multiple != 5 || !slices.Equal(m.VODPace.Free, []uint64{3, 9}) {
		t.Fatalf("policy: changed %v, %+v", changed, m.VODPace)
	}
	e.mu.Lock()
	e.policyChanged = false
	e.mu.Unlock()
	e.vodFreeLines([]line{{ID: 3, Kind: "restream"}, {ID: 9, Kind: "restream"}})
	if e.policyChanged {
		t.Fatal("the same lines were sent again")
	}
}
