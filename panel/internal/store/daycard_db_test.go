package store_test

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestLinesDue: the lines the list's filter "Due for renewal" shows.
func TestLinesDue(t *testing.T) {
	st, pool, ctx := sfDB(t)
	sfx := words.Digits(8)
	owner, err := st.CreateAdmin(ctx, store.NewAdmin{Username: "due" + sfx, Email: "due" + sfx + "@example.com", PasswordHash: "x", Role: store.RoleReseller, Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE username LIKE $1`, "due%"+sfx)
		_, _ = pool.Exec(ctx, `DELETE FROM admins WHERE id = $1`, owner.ID)
	}()
	const week = 7 * 24 * time.Hour
	paused := func(id int64) bool { return id == owner.ID }
	before, err := st.LinesDue(ctx, week, paused)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []struct {
		name, status string
		days         int
		trial, owned bool
	}{
		{"soon", "active", 3, false, false},  // counts
		{"ended", "active", -3, false, true}, // counts, also of a paused account
		{"paused", "active", 3, false, true},
		{"later", "active", 9, false, false},
		{"old", "active", -9, false, false},
		{"trial", "active", 1, true, false},
		{"off", "disabled", 1, false, false},
		{"banned", "banned", 1, false, false},
	} {
		var o *int64
		if l.owned {
			o = &owner.ID
		}
		if _, err := pool.Exec(ctx, `INSERT INTO users (username, password, status, exp_date, is_trial, owner_id) VALUES ($1, 'x', $2, now() + $3 * interval '1 day', $4, $5)`,
			"due-"+l.name+sfx, l.status, l.days, l.trial, o); err != nil {
			t.Fatal(l.name, err)
		}
	}
	if n, err := st.LinesDue(ctx, week, paused); err != nil || n != before+2 {
		t.Errorf("with a paused account: %d, want %d (%v)", n, before+2, err)
	}
	if n, err := st.LinesDue(ctx, week, nil); err != nil || n < before+3 {
		t.Errorf("none paused: %d, want at least %d (%v)", n, before+3, err)
	}
}

// TestStatDayBefore: the day before is compared only when it was counted
// nearly whole, and holds none of the samples of the last day.
func TestStatDayBefore(t *testing.T) {
	st, pool, ctx := sfDB(t)
	if _, err := pool.Exec(ctx, `DELETE FROM stat_samples`); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM stat_samples`) }()
	since := time.Now().UTC().Truncate(5 * time.Minute)
	fill := func(from time.Time, n, viewers int) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO stat_samples (t, server, viewers, tx_kbps) SELECT $1::timestamptz + i * interval '5 minutes', 'main', $3, 1000 FROM generate_series(0, $2::int - 1) i`, from, n, viewers); err != nil {
			t.Fatal(err)
		}
	}
	fill(since, 3, 50) // the last day
	fill(since.Add(-24*time.Hour), 100, 7)
	if d, err := st.StatDayBefore(ctx, since); err != nil || d != nil {
		t.Fatalf("a third of a day: %+v %v", d, err)
	}
	fill(since.Add(-24*time.Hour+500*time.Minute), 188, 9)
	d, err := st.StatDayBefore(ctx, since)
	if err != nil || d == nil || d.PeakViewers != 9 || d.PeakTxKbps != 1000 || d.DataOutGB < 10.7 || d.DataOutGB > 10.9 {
		t.Fatalf("a whole day: %+v %v", d, err)
	}
}
