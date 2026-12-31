package notify

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestExpiringOnceADay: the expiring lines go out once a day, also over a
// restart; a panel that was off at 09:00, or whose database was, sends them
// later until 20:00; the first day with a stored day sends nothing late.
func TestExpiringOnceADay(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	connect := func() *store.Store {
		pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 2})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		return store.New(pool)
	}
	st, gone := connect(), connect()
	gone.Pool().Close()
	if _, err := db.Migrate(ctx, st.Pool()); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("expiring%d", time.Now().UnixNano())
	reseller, err := st.CreateAdmin(ctx, store.NewAdmin{Username: name, Email: name + "@example.com", PasswordHash: "x", Role: store.RoleReseller})
	if err != nil {
		t.Fatal(err)
	}
	clean := func() {
		_, _ = st.Pool().Exec(context.Background(), `DELETE FROM users WHERE username = $1`, name)
		_, _ = st.Pool().Exec(context.Background(), `DELETE FROM settings WHERE key = $1`, expiryDayKey)
		_, _ = st.Pool().Exec(context.Background(), `DELETE FROM notify_sent WHERE key LIKE 'lines_expiring:%'`)
	}
	clean()
	t.Cleanup(clean)
	if _, err := st.Pool().Exec(ctx, `INSERT INTO users (username, password, status, exp_date, owner_id) VALUES ($1, 'x', 'active', now() + interval '1 day', $2)`, name, reseller.ID); err != nil {
		t.Fatal(err)
	}
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	// a panel; nobody listens at its mail server: each e-mail is a line in the log
	var logged bytes.Buffer
	start := func(st *store.Store) *Service {
		log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(&logged, nil)))
		return New(st, nil, b, log, mailer.New(mailer.Config{Host: "127.0.0.1", Port: 1, From: "panel@example.com", TLS: "none"}), func() string { return "Test" }, "")
	}
	cfg := ExpiryConfig{NoticeDays: 3, ResellerMail: true}
	at := func(day, hour int) time.Time { return time.Date(2026, 5, day, hour, 10, 0, 0, time.UTC) }
	step := func(s *Service, now time.Time, want int) {
		t.Helper()
		logged.Reset()
		s.expiringStep(ctx, now, cfg)
		team := len(s.queue)
		for len(s.queue) > 0 {
			<-s.queue
		}
		if mails := strings.Count(logged.String(), name+"@example.com"); team != want || (mails > 0) != (want > 0) {
			t.Fatalf("%s: %d messages to the team, %d e-mails, want %d each", now, team, mails, want)
		}
	}

	step(start(st), at(1, 14), 0) // updated in the afternoon: the version before sent it at 09:00
	s := start(st)
	step(s, at(2, 8), 0)
	step(s, at(2, 9), 1)
	step(s, at(2, 9), 0)
	step(start(st), at(2, 9), 0) // restarted within the hour
	step(start(gone), at(3, 9), 0)
	step(start(st), at(3, 13), 1) // the database was away at 09:00
	step(start(st), at(4, 20), 0) // too late today
	step(start(st), at(5, 9), 1)

	clean()
	if _, err := st.Pool().Exec(ctx, `INSERT INTO users (username, password, status, exp_date, owner_id) VALUES ($1, 'x', 'active', now() + interval '1 day', $2)`, name, reseller.ID); err != nil {
		t.Fatal(err)
	}
	s = start(st)
	step(s, at(6, 8), 0) // updated before 09:00: today's is still to come
	step(s, at(6, 9), 1)
}
