package admin

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestBroadcastOfOverlappingMaintenance: when two windows with a broadcast
// overlap, the operator's own message is back after the last one – whichever
// ends first – and not the message of a window that is long over.
func TestBroadcastOfOverlappingMaintenance(t *testing.T) {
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
	h := testHandler(t)
	h.st = store.New(pool)
	h.set = settings.New(h.st)
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM status_maintenance WHERE title LIKE 'Overlap %'`) }()
	const own = "Welcome"
	t0 := time.Now().Truncate(time.Second)
	for _, c := range []struct {
		name string
		a, b [2]int // hours: start, end
	}{
		{"the first ends first", [2]int{1, 3}, [2]int{2, 4}},
		{"the second ends first", [2]int{1, 5}, [2]int{2, 3}},
		{"both end at once", [2]int{1, 3}, [2]int{2, 3}},
	} {
		if _, err := h.set.Update(ctx, map[string]any{"broadcast_message": own}); err != nil {
			t.Fatal(err)
		}
		at := func(h int) time.Time { return t0.Add(time.Duration(h) * time.Hour) }
		for i, w := range [][2]int{c.a, c.b} {
			from := at(w[0])
			if _, err := h.st.SaveMaintenance(ctx, store.Maintenance{Title: "Overlap " + string(rune('A'+i)), Components: []string{}, StartsAt: at(w[0]), EndsAt: at(w[1]),
				AnnounceFrom: &from, State: "scheduled", Broadcast: true}); err != nil {
				t.Fatal(err)
			}
		}
		for i := 0; i <= 12; i++ {
			h.maintenanceTick(ctx, t0.Add(time.Duration(i)*30*time.Minute))
			if msg := h.set.Get().BroadcastMessage; i == 5 && (msg == own || msg == "") {
				t.Fatalf("%s: no maintenance message while both run: %q", c.name, msg)
			}
		}
		if msg := h.set.Get().BroadcastMessage; msg != own {
			t.Errorf("%s: the message afterwards is %q, want %q", c.name, msg, own)
		}
	}
}
