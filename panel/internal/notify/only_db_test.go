package notify

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestOnlyChannels: an alert with channels of its own (an alert threshold)
// goes to those of them that take its kind, and to no other; without, to
// every channel that takes the kind. The thresholds' texts exist.
func TestOnlyChannels(t *testing.T) {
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
	if _, err := pool.Exec(ctx, `DELETE FROM notify_channels`); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	got := map[string][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var m struct{ Message string }
		_ = json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		got[r.URL.Path] = append(got[r.URL.Path], m.Message)
		mu.Unlock()
	}))
	defer srv.Close()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	box, err := secure.NewBox("only-test-secret-key-0123456789abc")
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	s := New(st, box, b, i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil))), nil, func() string { return "Test" }, "")
	s.client = srv.Client()
	ids := map[string]int{}
	for name, types := range map[string][]string{"a": {TypeHealth}, "b": {TypeHealth}, "c": {TypeStream}} {
		sealed, err := s.Seal(Config{URL: srv.URL + "/" + name})
		if err != nil {
			t.Fatal(err)
		}
		c, err := st.CreateNotifyChannel(ctx, store.NotifyChannel{Name: name, Kind: "webhook", ConfigEnc: sealed, Events: types, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = c.ID
	}
	args := map[string]string{"server": "edge", "value": "97", "minutes": "10"}
	s.deliver(ctx, Event{Type: TypeHealth, Level: LevelWarning, Key: "notify.rule_server_cpu", Args: args, Only: []int{ids["b"], ids["c"]}})
	if len(got["/a"]) != 0 || len(got["/b"]) != 1 || len(got["/c"]) != 0 {
		t.Fatalf("with channels of its own: %v", got)
	}
	if m := got["/b"][0]; !strings.Contains(m, "edge") || !strings.Contains(m, "97") || strings.Contains(m, "notify.rule") {
		t.Errorf("the message: %q", m)
	}
	s.deliver(ctx, Event{Type: TypeHealth, Level: LevelResolved, Key: "notify.rule_server_cpu_ok", Args: args})
	if len(got["/a"]) != 1 || len(got["/b"]) != 2 || len(got["/c"]) != 0 {
		t.Fatalf("without: %v", got)
	}
	for _, msg := range []string{"channel_down", "provider_down", "server_cpu", "server_memory", "server_disk", "server_traffic", "provider_conns", "cert"} {
		for _, key := range []string{"notify.rule_" + msg, "notify.rule_" + msg + "_ok", "notify.rule_channel_down_off"} {
			for _, lang := range []string{"en", "tr", "de", "fr", "es"} {
				if text := b.T(lang, key); text == key || text == "" {
					t.Errorf("%s has no text in %s", key, lang)
				}
			}
		}
	}
	_, _ = pool.Exec(ctx, `DELETE FROM notify_channels`)
}
