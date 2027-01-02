package notify

import (
	"context"
	"io"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The hourly reminder of an alert threshold's incident goes to the channels
// the threshold names, and waits for the end of the quiet hours when they hold
// the critical alerts; any other incident is reminded of as ever.
func TestRemindersFollowTheThresholds(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM ops_incidents`) }
	clean()
	defer clean()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	s := New(st, nil, b, i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil))), nil, func() string { return "Test" }, "")
	for _, key := range []string{"rule:channel_down:7", "health:disk"} {
		if _, _, _, err := st.RaiseOpsIncident(ctx, key, TypeStream, LevelCritical, "notify.rule_channel_down", map[string]string{"channel": "Seven", "minutes": "5"}, "", -1); err != nil {
			t.Fatal(err)
		}
	}
	hold := true
	s.SetReminderRules(ReminderRules{Prefix: "rule:", Rule: func(string) ([]int, bool) { return []int{4, 9}, hold }})
	round := func() (out [][]int) {
		t.Helper()
		s.remindIncidents(ctx)
		for len(s.queue) > 0 {
			ev := <-s.queue
			if ev.Key != "notify.incident_reminder" {
				t.Fatalf("queued %s", ev.Key)
			}
			out = append(out, ev.Only)
		}
		slices.SortFunc(out, func(a, b []int) int { return len(a) - len(b) })
		return out
	}
	if got := round(); len(got) != 0 {
		t.Fatalf("within the first hour: %v", got)
	}
	_, _ = pool.Exec(ctx, `UPDATE ops_incidents SET opened_at = now() - interval '2 hours'`)
	if got := round(); len(got) != 1 || len(got[0]) != 0 {
		t.Fatalf("in the quiet hours: %v, want the other incident alone", got)
	}
	hold = false
	if got := round(); len(got) != 1 || !slices.Equal(got[0], []int{4, 9}) {
		t.Fatalf("when they end: %v, want the threshold's with its channels", got)
	}
	if got := round(); len(got) != 0 {
		t.Fatalf("again at once: %v", got)
	}
	// what the thresholds read at a start: open ones, and those sent lately
	_, _ = pool.Exec(ctx, `UPDATE ops_incidents SET last_seen_at = now() - interval '30 days'`)
	if _, _, _, err := st.RaiseOpsIncident(ctx, "rule:channel_down:8", TypeStream, LevelCritical, "x", nil, "", -1); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ResolveOpsIncident(ctx, "rule:channel_down:8", "auto"); err != nil {
		t.Fatal(err)
	}
	since := time.Now().Add(-24 * time.Hour)
	if past, err := st.OpsIncidentsWith(ctx, "rule:", since); err != nil || len(past) != 2 || past[0].Key != "rule:channel_down:7" || past[1].State != "resolved" {
		t.Fatalf("read at a start: %+v %v", past, err)
	}
	if _, err := st.ResolveOpsIncident(ctx, "rule:channel_down:7", "auto"); err != nil {
		t.Fatal(err)
	}
	if past, err := st.OpsIncidentsWith(ctx, "rule:", since); err != nil || len(past) != 1 {
		t.Fatalf("over long ago: %+v %v", past, err)
	}
}
