package webhooks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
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

// lineOf is the data of a waiting line event.
func lineOf(t *testing.T, j job) (line struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}) {
	t.Helper()
	if err := json.Unmarshal(j.body, &struct{ Data any }{&line}); err != nil {
		t.Fatal(err)
	}
	return line
}

// take empties the queue of a service that does not run.
func (e *hookEnv) take() (out []job) {
	for _, h := range e.s.q.hooks {
		out = append(out, h.jobs...)
	}
	e.s.q = newQueue()
	return out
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
		e.s.expiryRound(e.ctx)
		for _, j := range e.take() {
			seen[lineOf(t, j).Username]++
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

// TestExpiredWaitsForRoom: many lines that expired in the same moment, more
// than a hook's queue takes: none is lost, the other hook does not wait.
func TestExpiredWaitsForRoom(t *testing.T) {
	e := newHookEnv(t)
	full := e.hook(t, nil, "https://hooks.example.test/full")
	free := e.hook(t, nil, "https://hooks.example.test/free")
	if _, err := e.pool.Exec(e.ctx, `DELETE FROM users WHERE username LIKE 'wh-exp-%'`); err != nil {
		t.Fatal(err)
	}
	scan := time.Now().Add(-time.Hour).UTC()
	if err := e.st.SetSetting(e.ctx, expiredScan, scan.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	_ = e.st.SetSetting(e.ctx, expiredBehind, "")
	const lines = 2500
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO users (username, password, exp_date) SELECT 'wh-exp-' || g, 'x', $1::timestamptz + interval '1 minute' FROM generate_series(1, $2) g`, scan, lines); err != nil {
		t.Fatal(err)
	}
	for range hookMax - 100 { // what waits already
		e.s.q.add(job{hook: full, ev: Event{Name: "line.updated"}})
	}
	seen := map[int64]map[int64]int{full.ID: {}, free.ID: {}}
	for round := range 3 {
		e.s.expiryRound(e.ctx)
		for _, j := range e.take() {
			if j.ev.Name == "line.expired" {
				seen[j.hook.ID][lineOf(t, j).ID]++
			}
		}
		if round == 0 && (len(seen[free.ID]) != lines || len(seen[full.ID]) != 100) {
			t.Fatalf("first round: %d for the free hook, %d for the full one", len(seen[free.ID]), len(seen[full.ID]))
		}
	}
	for id, got := range seen {
		if len(got) != lines {
			t.Errorf("hook %d: %d of %d", id, len(got), lines)
		}
		for line, n := range got {
			if n != 1 {
				t.Fatalf("hook %d: line %d %d times", id, line, n)
			}
		}
	}
}

// TestBurstFitsTheQueue: a burst for one hook that never answers is kept, up
// to the bound, and the shares of the other hooks stay free.
func TestBurstFitsTheQueue(t *testing.T) {
	q := newQueue()
	fill := func(id int64) (n int) {
		h := &store.Webhook{ID: id}
		for q.add(job{hook: h}) {
			n++
		}
		return n
	}
	if n := fill(1); n != hookMax || n < 2000 {
		t.Errorf("one hook: %d", n)
	}
	for id := int64(2); id <= 20; id++ {
		if n := fill(id); n < hookShare || n > hookMax {
			t.Errorf("hook %d: %d", id, n)
		}
	}
	if q.total > queueMax+20*hookShare {
		t.Errorf("%d events in all", q.total)
	}
}

// TestManySlowHooks: however many addresses do not answer, only so many
// deliveries run at once and the quick hooks go on.
func TestManySlowHooks(t *testing.T) {
	q := newQueue()
	release := make(chan struct{})
	var mu sync.Mutex
	running, most, quick := 0, 0, 0
	send := func(j job) {
		if j.hook.ID > 1000 {
			mu.Lock()
			quick++
			mu.Unlock()
			return
		}
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		<-release
		mu.Lock()
		running--
		mu.Unlock()
	}
	for id := int64(1); id <= 100; id++ {
		q.slow[id] = true
		for range 3 {
			q.add(job{hook: &store.Webhook{ID: id}})
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go q.run(ctx, send)
	for id := int64(1001); id <= 1010; id++ {
		for range 50 {
			q.add(job{hook: &store.Webhook{ID: id}})
		}
	}
	waitFor(t, "the quick hooks' events", func() bool { mu.Lock(); defer mu.Unlock(); return quick == 500 })
	mu.Lock()
	if most != maxSlow {
		t.Errorf("%d slow deliveries at once", most)
	}
	mu.Unlock()
	close(release)
	waitFor(t, "an empty queue", func() bool { q.mu.Lock(); defer q.mu.Unlock(); return q.total == 0 && len(q.hooks) == 0 })
}

// TestNoRetryForADisabledAccount: an account switched off between two attempts gets no more.
func TestNoRetryForADisabledAccount(t *testing.T) {
	e := newHookEnv(t)
	e.s.retryAfter = [2]time.Duration{300 * time.Millisecond, 300 * time.Millisecond}
	name := "whr" + strconv.FormatInt(time.Now().UnixNano(), 36)
	a, err := e.st.CreateAdmin(e.ctx, store.NewAdmin{Username: name, Email: name + "@example.com", PasswordHash: "x", Role: "admin", Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	var got received
	srv := httptest.NewServer(got.handler(func(w http.ResponseWriter) { w.WriteHeader(500) }))
	defer srv.Close()
	e.hook(t, &a.ID, srv.URL)
	go e.s.Run(e.ctx)
	e.s.Publish(e.ctx, "line.updated", nil, map[string]string{"n": "1"})
	waitFor(t, "the first attempt", func() bool { return got.count() == 1 })
	off := true
	if _, err := e.st.UpdateAdmin(e.ctx, a.ID, store.AdminPatch{Disabled: &off}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond)
	if got.count() != 1 {
		t.Errorf("%d attempts after the account was disabled", got.count()-1)
	}
}

// TestExpiring: a line is named 7, 3 and 1 day before its expiry, once each,
// and not when it is off or was inside the days already.
func TestExpiring(t *testing.T) {
	e := newHookEnv(t)
	e.hook(t, nil, "https://hooks.example.test/x")
	if _, err := e.pool.Exec(e.ctx, `DELETE FROM users WHERE username LIKE 'wh-exp-%'`); err != nil {
		t.Fatal(err)
	}
	for _, w := range expiryWatches() { // the last round was an hour ago
		at := time.Now().Add(time.Duration(w.days)*day - time.Hour)
		if err := e.st.SetSetting(e.ctx, w.scan, at.UTC().Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
		_ = e.st.SetSetting(e.ctx, w.behind, "")
	}
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO users (username, password, status, exp_date) VALUES
		('wh-exp-7', 'x', 'active', now() + interval '7 days' - interval '1 minute'), ('wh-exp-3', 'x', 'active', now() + interval '3 days' - interval '1 minute'),
		('wh-exp-1', 'x', 'active', now() + interval '1 day' - interval '1 minute'), ('wh-exp-off', 'x', 'disabled', now() + interval '3 days' - interval '1 minute'),
		('wh-exp-5', 'x', 'active', now() + interval '5 days'), ('wh-exp-8', 'x', 'active', now() + interval '8 days'),
		('wh-exp-new', 'x', 'active', now() + interval '1 day' - interval '1 minute')`); err != nil {
		t.Fatal(err)
	}
	// all but one are a month old; a day's test made a minute ago is not about to end
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET created_at = now() - interval '30 days' WHERE username LIKE 'wh-exp-%' AND username <> 'wh-exp-new'`); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for range 3 {
		e.s.expiryRound(e.ctx)
		for _, j := range e.take() {
			var b struct {
				Data struct {
					Username string `json:"username"`
					DaysLeft int    `json:"days_left"`
				} `json:"data"`
			}
			if err := json.Unmarshal(j.body, &b); err != nil {
				t.Fatal(err)
			}
			if j.ev.Name == "line.expiring" && strings.HasPrefix(b.Data.Username, "wh-exp-") {
				got[fmt.Sprint(b.Data.Username, " ", b.Data.DaysLeft)]++
			}
		}
	}
	want := map[string]int{"wh-exp-7 7": 1, "wh-exp-3 3": 1, "wh-exp-1 1": 1}
	if !maps.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

// A late line.expiring names the days that are left, and is not sent once the
// line expired or the next step is due.
func TestExpiringLate(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		days int
		rest time.Duration
		left int
		ok   bool
	}{
		{7, 7*day - time.Minute, 7, true}, {7, 5*day - time.Minute, 5, true}, {7, 3*day - time.Minute, 3, false},
		{1, day - time.Minute, 1, true}, {1, time.Hour, 1, true}, {1, -time.Hour, 0, false},
	} {
		exp := now.Add(c.rest)
		u := &store.User{Status: "active", ExpDate: &exp, CreatedAt: now.Add(-30 * day)}
		left, ok := expiryWatch{days: c.days}.due(u, now)
		if ok != c.ok || ok && left != c.left {
			t.Errorf("%d days, %v left: %d %v", c.days, c.rest, left, ok)
		}
	}
}
