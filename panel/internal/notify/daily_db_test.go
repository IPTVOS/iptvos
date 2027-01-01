package notify

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestDailyReportKept: the day of the daily channel report survives a mail
// server that does not take it and a restart, and ends when it was sent.
func TestDailyReportKept(t *testing.T) {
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
	for _, q := range []string{`DELETE FROM notify_daily_channels`, `DELETE FROM notify_daily`, `DELETE FROM notify_channels`} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	code, mails := 500, []string{}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if code == 200 {
			mails = append(mails, string(body))
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, `{"success":true}`)
	}))
	defer api.Close()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	box, err := secure.NewBox("daily-test-secret-key-0123456789ab")
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	start := func() *Service {
		t.Helper()
		s := New(st, box, b, i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil))),
			mailer.New(mailer.Config{Provider: "plunk", Host: api.URL, APIKey: "k", From: "panel@example.com"}), func() string { return "Test" }, "")
		if err := s.loadDay(ctx); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := start()
	sealed, err := s.Seal(Config{To: "team@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateNotifyChannel(ctx, store.NotifyChannel{Name: "Team", Kind: "email", ConfigEnc: sealed, Events: []string{TypeStream}, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	ev := func(key, name, link, level string) Event {
		return Event{Type: TypeStream, Level: level, Key: key, Args: map[string]string{"stream": name}, Link: link}
	}
	s.count(ev("notify.stream_frozen", "Demo One", "/channels/1", LevelWarning))
	s.saveDay(ctx)
	s.count(ev("notify.stream_down", "Demo Two", "/channels/2", LevelCritical))
	s.saveDay(ctx)
	if s.sendDaily(ctx, time.Now()) {
		t.Fatal("sent, though the mail server refused")
	}
	s.saveDay(ctx)

	s = start() // a restart
	s.count(ev("notify.stream_back", "Demo Two", "/channels/2", LevelResolved))
	s.count(ev("notify.stream_frozen", "Demo Three", "/channels/3", LevelWarning))
	s.saveDay(ctx)
	code = 200
	if !s.sendDaily(ctx, time.Now()) || len(mails) != 1 {
		t.Fatalf("not sent: %d mails", len(mails))
	}
	for _, name := range []string{"Demo One", "Demo Two", "Demo Three"} {
		if !strings.Contains(mails[0], name) {
			t.Errorf("%s is missing", name)
		}
	}
	s.saveDay(ctx)
	if since, day, err := st.DailyChannels(ctx); err != nil || len(day) != 0 || time.Since(since) > time.Minute {
		t.Errorf("after the report: since %s, %d channels, %v", since, len(day), err)
	}

	// a channel deleted while it was down: in one more report, then gone
	s.count(ev("notify.stream_down", "Demo Four", "/channels/987654", LevelCritical))
	if !s.sendDaily(ctx, time.Now()) || len(mails) != 2 || !strings.Contains(mails[1], "Demo Four") {
		t.Fatalf("the deleted channel: %d mails", len(mails))
	}
	if !s.sendDaily(ctx, time.Now()) || len(mails) != 2 {
		t.Errorf("the deleted channel is reported again: %d mails", len(mails))
	}
}
