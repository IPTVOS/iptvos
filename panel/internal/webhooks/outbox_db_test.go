package webhooks

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

// again is the service after a restart of the panel.
func (e *hookEnv) again() *Service {
	s := New(e.st, e.box, e.s.log)
	s.hc, s.retryAfter = e.s.hc, e.s.retryAfter
	return s
}

func (e *hookEnv) waiting(t *testing.T) (n int) {
	t.Helper()
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM webhook_outbox`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestEventsSurviveARestart: a retry, a call the restart cut off and the
// events behind them go on after a restart, with their ids and in order; what
// was published before the last run's events were read is sent once.
func TestEventsSurviveARestart(t *testing.T) {
	e := newHookEnv(t)
	e.s.retryAfter = [2]time.Duration{400 * time.Millisecond, 400 * time.Millisecond}
	var mu sync.Mutex
	ids := map[string][]string{} // by path, one for each call
	started := make(chan struct{}, 1)
	answer := http.StatusInternalServerError
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // else the server does not notice that the caller is gone
		mu.Lock()
		ids[r.URL.Path] = append(ids[r.URL.Path], r.Header.Get("X-IPTVOS-Delivery"))
		status := answer
		mu.Unlock()
		if r.URL.Path == "/hangs" && status != http.StatusOK {
			started <- struct{}{}
			<-r.Context().Done()
			return
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	fails, hangs := e.hook(t, nil, srv.URL+"/fails"), e.hook(t, nil, srv.URL+"/hangs")
	calls := func(path string) []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), ids[path]...) }

	first, stop := context.WithCancel(e.ctx)
	ended := make(chan struct{})
	go func() { e.s.Run(first); close(ended) }()
	for i := range 3 {
		e.s.Publish(e.ctx, "line.updated", nil, map[string]string{"n": strconv.Itoa(i)})
	}
	<-started
	waitFor(t, "the first attempts", func() bool { return len(calls("/fails")) == 3 })
	waitFor(t, "the planned retries", func() bool {
		var n int
		_ = e.pool.QueryRow(e.ctx, `SELECT count(*) FROM webhook_outbox WHERE webhook_id = $1 AND tries = 1 AND due_at > now()`, fails.ID).Scan(&n)
		return n == 3
	})
	stop()
	<-ended
	waitFor(t, "the end of the call", func() bool { e.s.q.mu.Lock(); defer e.s.q.mu.Unlock(); return e.s.q.active == [2]int{} })
	if n := e.waiting(t); n != 6 {
		t.Fatalf("%d events are kept, want 6", n)
	}
	if list, _ := e.st.WebhookDeliveries(e.ctx, hangs.ID); len(list) != 0 {
		t.Errorf("the call the restart cut off counts as an attempt: %+v", list)
	}

	mu.Lock()
	answer = http.StatusOK
	mu.Unlock()
	s := e.again()
	s.Publish(e.ctx, "line.updated", nil, map[string]string{"n": "3"})
	go s.Run(e.ctx)
	waitFor(t, "every event", func() bool { return e.waiting(t) == 0 })
	time.Sleep(100 * time.Millisecond)
	was, now := calls("/fails")[:3], calls("/hangs")[1:] // now: 0 (again), 1, 2, 3
	if len(now) != 4 || !reflect.DeepEqual(now[:3], was) || calls("/hangs")[0] != now[0] {
		t.Errorf("the interrupted hook got %v after the restart; the events are %v", now, was)
	}
	if after := calls("/fails")[3:]; len(after) != 4 {
		t.Errorf("the failing hook got %d calls after the restart, want 4", len(after))
	}
	if list, _ := e.st.WebhookDeliveries(e.ctx, fails.ID); len(list) != 7 || list[0].Attempt != 2 {
		t.Errorf("log of the failing hook: %d entries, %+v", len(list), list[0])
	}
}

// TestOldEventsAreDropped: events from before outboxKeep are not sent after a
// restart, and those of a deleted hook are gone.
func TestOldEventsAreDropped(t *testing.T) {
	e := newHookEnv(t)
	var got received
	srv := httptest.NewServer(got.handler(nil))
	defer srv.Close()
	e.hook(t, nil, srv.URL)
	gone := e.hook(t, nil, srv.URL)
	e.s.Publish(e.ctx, "line.updated", nil, map[string]string{"n": "old"})
	if _, err := e.pool.Exec(e.ctx, `UPDATE webhook_outbox SET created_at = $1`, time.Now().Add(-outboxKeep-time.Minute)); err != nil {
		t.Fatal(err)
	}
	e.s.Publish(e.ctx, "line.updated", nil, map[string]string{"n": "new"})
	if err := e.st.DeleteWebhook(e.ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	go e.again().Run(e.ctx)
	waitFor(t, "an empty table", func() bool { return e.waiting(t) == 0 })
	time.Sleep(100 * time.Millisecond)
	got.mu.Lock()
	defer got.mu.Unlock()
	if !reflect.DeepEqual(got.list, []string{"new"}) {
		t.Errorf("sent: %v", got.list)
	}
}

// TestFullQueueKeepsNoRows: what has no room is not stored either.
func TestFullQueueKeepsNoRows(t *testing.T) {
	e := newHookEnv(t)
	h := e.hook(t, nil, "https://hooks.example.test/x")
	for range hookMax - 1 {
		e.s.q.add(job{hook: h})
	}
	for range 3 {
		e.s.Publish(e.ctx, "line.updated", nil, nil)
	}
	if n := e.waiting(t); n != 1 {
		t.Errorf("%d rows, want 1", n)
	}
}

// TestLookupErrorIsLogged: an event lost because the hooks could not be read
// leaves a trace.
func TestLookupErrorIsLogged(t *testing.T) {
	e := newHookEnv(t)
	var buf bytes.Buffer
	b, _ := i18n.Load("en")
	s := e.again()
	s.log = i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(&buf, nil)))
	e.pool.Close()
	s.Publish(context.Background(), "line.updated", nil, nil)
	if !strings.Contains(buf.String(), "line.updated could not be looked up") {
		t.Errorf("log: %q", buf.String())
	}
}

// TestServerEvents: of the health watcher's events only those of a stream
// server that does not report go out.
func TestServerEvents(t *testing.T) {
	e := newHookEnv(t)
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO webhooks (url, secret_enc) VALUES ('https://hooks.example.com/x', 'x')`); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"notify.health_disk", "notify.health_srv_away", "notify.resolved_srv_away"} {
		e.s.Health(k, map[string]string{"server": "edge-1"}, "/servers/7")
	}
	var got string
	if err := e.pool.QueryRow(e.ctx, `SELECT string_agg(event || ' ' || (body::jsonb->'data'->>'id') || ' ' || (body::jsonb->'data'->>'name'), ', ' ORDER BY id) FROM webhook_outbox`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "server.down 7 edge-1, server.up 7 edge-1" {
		t.Errorf("events = %s", got)
	}
}
