package store

import (
	"slices"
	"strconv"
	"testing"
	"time"
)

// TestLinesForTheTools: what "Delete test lines" and "Delete lines never
// used" may take. A line with a paid order or a movement in the credit ledger
// is spared by both; a line that was used, that waits for its first use, or
// that is too old to know is no unused one.
func TestLinesForTheTools(t *testing.T) {
	ctx, pool, st := figuresDB(t)
	var made []int64
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE ref LIKE 'linetools-%'`)
		for _, id := range made {
			_, _ = st.DeleteUser(ctx, id)
		}
	})
	line := func(name string, trial bool, age time.Duration, startHours int) int64 {
		t.Helper()
		u, err := st.CreateUser(ctx, NewUser{Username: "linetools-" + name, PasswordHash: "x", Status: "active", MaxConnections: 1, IsTrial: trial, StartHours: startHours}, nil)
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, u.ID)
		if _, err := pool.Exec(ctx, `UPDATE users SET created_at = now() - make_interval(secs => $2) WHERE id = $1`, u.ID, age.Seconds()); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	day := 24 * time.Hour
	stamp := strconv.FormatInt(time.Now().UnixNano()%1e9, 10)
	test, testPaid := line("test", true, day, 0), line("test-paid", true, day, 0)
	// a test line a reseller paid credits for: the charge goes through the ledger
	res, err := st.CreateAdmin(ctx, NewAdmin{Username: "linetools-res" + stamp, Email: "linetools" + stamp + "@example.com", PasswordHash: "x", Role: RoleReseller, Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM admins WHERE id = $1`, res.ID) })
	if _, err := st.AdjustCredits(ctx, res.ID, Grant{Amount: 10}); err != nil {
		t.Fatal(err)
	}
	charged, err := st.CreateUser(ctx, NewUser{Username: "linetools-test-credits", PasswordHash: "x", Status: "active", MaxConnections: 1, IsTrial: true, OwnerID: &res.ID},
		&LineCharge{AccountID: res.ID, Credits: 1, Reason: "line_create"})
	if err != nil {
		t.Fatal(err)
	}
	testCredits := charged.ID
	made = append(made, testCredits)
	unused, young, used, watched, boxed := line("unused", false, 40*day, 0), line("young", false, 5*day, 0), line("used", false, 40*day, 0), line("watched", false, 40*day, 0), line("boxed", false, 40*day, 0)
	paid, waiting, ancient, box := line("paid", false, 40*day, 0), line("waiting", false, 40*day, 24), line("ancient", false, 400*day, 0), line("box-unseen", false, 40*day, 0)
	exec(`INSERT INTO orders (ref, kind, status, user_id, description, amount_cents, currency) VALUES ('linetools-1', 'line', 'paid', $1, 'x', 100, 'EUR'), ('linetools-2', 'renew', 'paid', $2, 'x', 100, 'EUR'), ('linetools-3', 'line', 'expired', $3, 'x', 100, 'EUR')`, testPaid, paid, unused)
	exec(`INSERT INTO line_ips (user_id, ip) VALUES ($1, '192.0.2.7')`, used)
	exec(`INSERT INTO line_history (user_id, stream_id, started_at, last_seen) VALUES ($1, 1, now(), now())`, watched)
	exec(`INSERT INTO stb_devices (user_id, mac, last_seen_at) VALUES ($1, '00:1A:79:00:00:01', now()), ($2, '00:1A:79:00:00:02', NULL)`, boxed, box)

	own := func(ids []int64) []int64 {
		return slices.DeleteFunc(ids, func(id int64) bool { return !slices.Contains(made, id) })
	}
	tests, err := st.TestLines(ctx)
	if err != nil || !slices.Equal(own(tests), []int64{test}) {
		t.Fatalf("test lines: %v %v, want only %d", own(tests), err, test)
	}
	now := time.Now()
	got, err := st.UnusedLines(ctx, now.Add(-30*day), time.Time{})
	if want := []int64{test, unused, ancient, box}; err != nil || !slices.Equal(own(got), slices.Sorted(slices.Values(want[1:]))) {
		t.Fatalf("unused lines: %v %v, want %v", own(got), err, want[1:])
	}
	// the addresses are kept for 90 days: what is older cannot be told
	got, err = st.UnusedLines(ctx, now.Add(-30*day), now.Add(-90*day))
	if err != nil || !slices.Equal(own(got), []int64{unused, box}) {
		t.Fatalf("unused lines within the history kept: %v %v", own(got), err)
	}
	// a shorter age takes the young one and the test line, never the paid or used ones
	got, err = st.UnusedLines(ctx, now.Add(-12*time.Hour), time.Time{})
	if err != nil || !slices.Equal(own(got), []int64{test, unused, young, ancient, box}) {
		t.Fatalf("unused lines older than half a day: %v %v", own(got), err)
	}
	// a first use is remembered on the line: it outlives the history of its addresses
	if err := st.TouchLineIP(ctx, young, "192.0.2.9", "", "", nil); err != nil {
		t.Fatal(err)
	}
	exec(`DELETE FROM line_ips WHERE user_id = $1`, young)
	if again, err := st.UnusedLines(ctx, now.Add(-12*time.Hour), time.Time{}); err != nil || slices.Contains(again, young) {
		t.Fatalf("a line used once is among the unused after its history ran out: %v", err)
	}
	for _, id := range []int64{used, watched, boxed, paid, waiting, testPaid, testCredits} {
		if slices.Contains(got, id) {
			t.Errorf("line %d is among the unused", id)
		}
	}
}
