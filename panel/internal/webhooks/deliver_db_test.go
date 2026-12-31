package webhooks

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
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

type hookEnv struct {
	ctx  context.Context
	pool *pgxpool.Pool
	st   *store.Store
	box  *secure.Box
	s    *Service
}

func newHookEnv(t *testing.T) *hookEnv {
	t.Helper()
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx, stop := context.WithCancel(context.Background())
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 6})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(); pool.Close() })
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM webhooks`); err != nil {
		t.Fatal(err)
	}
	b, _ := i18n.Load("en")
	box, err := secure.NewBox("webhook-test-key-0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	s := New(st, box, i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil))))
	s.hc = &http.Client{Timeout: 5 * time.Second} // the test's servers are local
	s.retryAfter = [2]time.Duration{50 * time.Millisecond, 50 * time.Millisecond}
	return &hookEnv{ctx: ctx, pool: pool, st: st, box: box, s: s}
}

func (e *hookEnv) hook(t *testing.T, account *int64, url string) *store.Webhook {
	t.Helper()
	h, err := e.st.SaveWebhook(e.ctx, 0, store.Webhook{AccountID: account, URL: url, SecretEnc: e.box.Seal("whsec_1"), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// received collects the events a test server got, in order.
type received struct {
	mu   sync.Mutex
	list []string
	sig  []string
}

func (r *received) handler(answer func(w http.ResponseWriter)) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		var ev struct {
			Data map[string]string `json:"data"`
		}
		_ = json.NewDecoder(req.Body).Decode(&ev)
		r.mu.Lock()
		r.list = append(r.list, ev.Data["n"])
		r.sig = append(r.sig, req.Header.Get("X-IPTVOS-Signature"))
		r.mu.Unlock()
		if answer != nil {
			answer(w)
		}
	}
}

func (r *received) count() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.list) }

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("not in time: %s", what)
}

// TestSlowHookDelaysNobody: an address that does not answer holds up only its
// own events; each hook gets its events in order.
func TestSlowHookDelaysNobody(t *testing.T) {
	e := newHookEnv(t)
	release := make(chan struct{})
	var slow, quick received
	a := httptest.NewServer(slow.handler(func(http.ResponseWriter) { <-release }))
	defer a.Close()
	defer close(release)
	b := httptest.NewServer(quick.handler(nil))
	defer b.Close()
	e.hook(t, nil, a.URL)
	e.hook(t, nil, b.URL)
	go e.s.Run(e.ctx)
	for i := range 20 {
		e.s.Publish(e.ctx, "line.updated", nil, map[string]string{"n": strconv.Itoa(i)})
	}
	waitFor(t, "the quick hook's 20 events", func() bool { return quick.count() == 20 })
	quick.mu.Lock()
	defer quick.mu.Unlock()
	for i, n := range quick.list {
		if n != strconv.Itoa(i) {
			t.Fatalf("order: %v", quick.list)
		}
	}
	if slow.count() != 1 {
		t.Errorf("the slow hook got %d events at once", slow.count())
	}
}

// TestRetryUsesTheHookAsItIs: three attempts; none after the hook was
// switched off, and a new secret counts at once.
func TestRetryUsesTheHookAsItIs(t *testing.T) {
	e := newHookEnv(t)
	var got received
	srv := httptest.NewServer(got.handler(func(w http.ResponseWriter) { w.WriteHeader(520) }))
	defer srv.Close()
	h := e.hook(t, nil, srv.URL)
	go e.s.Run(e.ctx)
	e.s.Publish(e.ctx, "line.updated", nil, map[string]string{"n": "1"})
	waitFor(t, "three attempts", func() bool { return got.count() == 3 })
	time.Sleep(200 * time.Millisecond)
	if got.count() != 3 {
		t.Errorf("%d attempts", got.count())
	}
	var list []store.WebhookDelivery
	waitFor(t, "three log entries", func() bool { list, _ = e.st.WebhookDeliveries(e.ctx, h.ID); return len(list) == 3 })
	if list[0].Error != "HTTP 520" {
		t.Errorf("error text %q", list[0].Error)
	}

	e.s.retryAfter = [2]time.Duration{300 * time.Millisecond, 300 * time.Millisecond}
	e.s.Publish(e.ctx, "line.updated", nil, map[string]string{"n": "2"})
	waitFor(t, "the first attempt", func() bool { return got.count() == 4 })
	if _, err := e.st.SaveWebhook(e.ctx, h.ID, store.Webhook{URL: srv.URL, SecretEnc: e.box.Seal("whsec_2"), Enabled: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the second attempt", func() bool { return got.count() == 5 })
	if got.sig[4] == got.sig[3] {
		t.Error("the retry is signed with the old secret")
	}
	if _, err := e.st.SaveWebhook(e.ctx, h.ID, store.Webhook{URL: srv.URL, Enabled: false}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(600 * time.Millisecond)
	if got.count() != 5 {
		t.Error("a hook that was switched off still gets a retry")
	}
}

// TestDisabledAccountGetsNoEvents: the hooks of an account rest while it is disabled.
func TestDisabledAccountGetsNoEvents(t *testing.T) {
	e := newHookEnv(t)
	name := "wh" + strconv.FormatInt(time.Now().UnixNano(), 36)
	a, err := e.st.CreateAdmin(e.ctx, store.NewAdmin{Username: name, Email: name + "@example.com", PasswordHash: "x", Role: "admin", Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	e.hook(t, &a.ID, "https://hooks.example.test/x")
	if l, err := e.st.WebhooksFor(e.ctx, "line.updated", nil); err != nil || len(l) != 1 {
		t.Fatalf("active account: %d %v", len(l), err)
	}
	off := true
	if _, err := e.st.UpdateAdmin(e.ctx, a.ID, store.AdminPatch{Disabled: &off}); err != nil {
		t.Fatal(err)
	}
	if l, err := e.st.WebhooksFor(e.ctx, "line.updated", nil); err != nil || len(l) != 0 {
		t.Errorf("disabled account: %d %v", len(l), err)
	}
}

// TestExpiredOnce: every expired line is reported once, also within the
// second of a round and when more expired than one round takes.
func TestExpiredOnce(t *testing.T) {
	e := newHookEnv(t)
	e.hook(t, nil, "https://hooks.example.test/x")
	if _, err := e.pool.Exec(e.ctx, `DELETE FROM users WHERE username LIKE 'wh-exp-%'`); err != nil {
		t.Fatal(err)
	}
	scan := time.Now().Add(-time.Hour)
	if err := e.st.SetSetting(e.ctx, "webhooks_expired_scan", scan.UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO users (username, password, exp_date) SELECT 'wh-exp-' || g, 'x', $1::timestamptz + g * interval '1 second' FROM generate_series(1, $2) g`,
		scan, store.ExpiredBatch+5); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO users (username, password, exp_date) VALUES ('wh-exp-now', 'x', now() + interval '10 milliseconds')`); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	seen := map[string]int{}
	for range 4 {
		e.s.expiredRound(e.ctx)
		for len(e.s.queue) > 0 {
			seen[(<-e.s.queue).ev.Data.(map[string]any)["username"].(string)]++
		}
	}
	if len(seen) != store.ExpiredBatch+6 {
		t.Errorf("%d of %d expired lines reported", len(seen), store.ExpiredBatch+6)
	}
	for n, c := range seen {
		if c != 1 && strings.HasPrefix(n, "wh-exp-") {
			t.Errorf("%s reported %d times", n, c)
		}
	}
}
