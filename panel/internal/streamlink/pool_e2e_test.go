package streamlink

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// loginSource is a provider's test server: Xtream paths
// /live/<user>/<pass>/<id>.ts with its logins only; it counts the
// connections open per user.
type loginSource struct {
	*httptest.Server
	mu    sync.Mutex
	open  map[string]int
	peak  map[string]int
	users map[string]string
}

func newLoginSource(t *testing.T, users map[string]string) *loginSource {
	s := &loginSource{open: map[string]int{}, peak: map[string]int{}, users: users}
	serve := tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond)
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
		if len(parts) != 4 || parts[0] != "live" || users[parts[1]] == "" || users[parts[1]] != parts[2] {
			http.Error(w, "bad login", http.StatusForbidden)
			return
		}
		u := parts[1]
		s.mu.Lock()
		s.open[u]++
		s.peak[u] = max(s.peak[u], s.open[u])
		s.mu.Unlock()
		defer func() { s.mu.Lock(); s.open[u]--; s.mu.Unlock() }()
		serve(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *loginSource) conns(user string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open[user]
}

func (s *loginSource) peakOf(user string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peak[user]
}

// TestProviderAccountPool (#119): a provider with two accounts of one
// connection each (its own line and an extra account) and a backup
// provider of one, two stream servers. Each channel start takes an account
// with room and the source is opened with that account's login; the third
// channel is refused in plain words by the panel and by a server; viewers
// of a running channel get in on any server (a relay takes no slot); a
// channel that stops gives its slot back and the next one starts on it; a
// channel whose provider is full starts on its backup of another provider.
// No login of an account reaches a report or the channel list.
func TestProviderAccountPool(t *testing.T) {
	r := newRig(t)
	r.timing = channel.Timing{IdleStop: 300 * time.Millisecond}
	srcP := newLoginSource(t, map[string]string{"line1": "pw1", "acc2": "secret-pw2"})
	srcQ := newLoginSource(t, map[string]string{"qline": "qpw"})
	tag := fmt.Sprintf("%d", time.Now().UnixNano()%1e9)
	provider := func(name, playlist string) int64 {
		var id int64
		if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO providers (name, url_enc, max_connections, enforce_limit) VALUES ($1, $2, 1, true) RETURNING id`,
			name+"-"+tag, r.box.Seal(playlist)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM providers WHERE id = $1`, id) })
		return id
	}
	provP, provQ := provider("pool-p", srcP.URL+"/get.php?username=line1&password=pw1&type=m3u_plus"), provider("pool-q", srcQ.URL+"/get.php?username=qline&password=qpw")
	acc2, err := r.st.AddProviderLogin(r.ctx, store.ProviderLogin{ProviderID: provP, Username: "acc2", PasswordEnc: r.box.Seal("secret-pw2"),
		MaxConnections: 1, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(name, src string, prov int64, backup string, backupProv int64) int64 {
		var id int64
		if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, provider_id) VALUES ($1, $1, $2, $3) RETURNING id`,
			name+"-"+tag, src, prov).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, id) })
		if backup != "" {
			if _, err := r.st.Pool().Exec(r.ctx, `INSERT INTO stream_sources (stream_id, sort_order, source_url, provider_id) VALUES ($1, 0, $2, $3)`,
				id, backup, backupProv); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	lineURL := func(n int) string { return fmt.Sprintf("%s/live/line1/pw1/%d.ts", srcP.URL, n) }
	c1, c2, c3 := mk("pool1", lineURL(1), provP, "", 0), mk("pool2", lineURL(2), provP, "", 0), mk("pool3", lineURL(3), provP, "", 0)
	c4 := mk("pool4", lineURL(4), provP, srcQ.URL+"/live/qline/qpw/4.ts", provQ)
	if msg := r.message(c4); len(msg.Sources) != 2 || !msg.Sources[0].Pool || !msg.Sources[1].Pool || msg.Sources[1].Provider != provQ {
		t.Fatalf("channels message %+v", msg)
	}
	r.e.mu.Lock()
	for _, c := range r.e.chans {
		for _, s := range c.Sources {
			if strings.Contains(s.URL, "acc2") || strings.Contains(s.URL, "secret-pw2") {
				t.Fatalf("an account's login in the channel list: %s", c.ID)
			}
		}
	}
	r.e.mu.Unlock()
	user := func(i int) string { return fmt.Sprintf("pool%d-%s", i, tag) }
	for i := 1; i <= 8; i++ {
		r.line(user(i), "poolpass", 1)
	}
	l1, l2 := r.addServer("pool-1"), r.addServer("pool-2")
	waitUntil(t, "both servers connected", 10*time.Second, func() bool {
		s := r.servers()
		return s[l1.id].Connected && s[l2.id].Connected
	})
	watch := func(i int, ch int64) *rawViewer {
		t.Helper()
		var code int
		var loc string
		// each try checks the line's password: over a second with the race
		// detector on a busy machine
		waitUntil(t, "a viewer sent to a server", 45*time.Second, func() bool {
			code, loc, _ = r.panelPlayBody(user(i), "poolpass", ch, "127.0.0.1")
			return code == http.StatusFound
		})
		return r.rawPlay(loc)
	}
	refusedByPanel := func(i int, ch int64) {
		t.Helper()
		code, _, body := r.panelPlayBody(user(i), "poolpass", ch, "127.0.0.1")
		if code != http.StatusServiceUnavailable || !strings.Contains(body, "provider") || !strings.Contains(body, "in use") {
			t.Fatalf("a channel over the provider's accounts: %d %q", code, body)
		}
	}
	pool := func(prov int64) map[int64]int {
		out := map[int64]int{}
		for _, u := range r.e.ProviderPool(prov) {
			out[u.Account] = u.InUse
		}
		return out
	}
	inUse := func(what string, prov int64, want map[int64]int) {
		t.Helper()
		waitUntil(t, what, 10*time.Second, func() bool { return fmt.Sprint(pool(prov)) == fmt.Sprint(want) })
	}

	// two channels: one on the line, one on the extra account
	v1 := watch(1, c1)
	v2 := watch(2, c2)
	waitUntil(t, "one connection per account at the provider", 10*time.Second, func() bool {
		return srcP.conns("line1") == 1 && srcP.conns("acc2") == 1
	})
	inUse("both accounts in use", provP, map[int64]int{0: 1, acc2.ID: 1})

	// the third channel: refused by the panel, and by a server for a token signed past it
	refusedByPanel(3, c3)
	r.e.mu.Lock()
	u3, _ := r.st.UserByUsername(r.ctx, user(3))
	tok := r.e.sign(uint64(u3.ID), c3, l1.id, netip.MustParseAddr("127.0.0.1"), time.Now())
	r.e.mu.Unlock()
	resp, err := http.Get(fmt.Sprintf("http://%s/live/%d.ts?t=%s", l1.v4, c3, url.QueryEscape(tok)))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(b), "provider") {
		t.Fatalf("a server starting a channel over the provider's accounts: %d %q", resp.StatusCode, b)
	}

	// viewers of a running channel get in, on every server: the relay takes no slot
	p1, ok := r.plan(c1)
	if !ok || p1.Source == 0 {
		t.Fatalf("plan of channel 1: %+v", p1)
	}
	other := l1
	if p1.Source == l1.id {
		other = l2
	}
	waitUntil(t, "the other server relays channel 1", 10*time.Second, func() bool {
		return routeOf(other, c1) == fmt.Sprintf("relay:%d", p1.Source)
	})
	r.e.mu.Lock()
	u4, _ := r.st.UserByUsername(r.ctx, user(4))
	tok = r.e.sign(uint64(u4.ID), c1, other.id, netip.MustParseAddr("127.0.0.1"), time.Now())
	r.e.mu.Unlock()
	v4 := r.rawPlay(fmt.Sprintf("http://%s/live/%d.ts?t=%s", other.v4, c1, url.QueryEscape(tok)))
	v5 := watch(5, c1) // through the panel: a running channel is no new start
	time.Sleep(500 * time.Millisecond)
	if srcP.conns("line1") != 1 || srcP.conns("acc2") != 1 || fmt.Sprint(pool(provP)) != fmt.Sprint(map[int64]int{0: 1, acc2.ID: 1}) {
		t.Fatalf("more viewers of channel 1 opened connections: line1 %d, acc2 %d, pool %v", srcP.conns("line1"), srcP.conns("acc2"), pool(provP))
	}

	// channel 2 stops: its account takes channel 3
	v2.cancel()
	inUse("channel 2's slot given back", provP, map[int64]int{0: 1, acc2.ID: 0})
	v3 := watch(3, c3)
	waitUntil(t, "channel 3 on the extra account", 10*time.Second, func() bool { return srcP.conns("acc2") == 1 })
	inUse("channel 3 holds the extra account", provP, map[int64]int{0: 1, acc2.ID: 1})

	// channel 4: its provider is full, its backup of another provider plays
	v6 := watch(6, c4)
	waitUntil(t, "channel 4 on its backup", 10*time.Second, func() bool { return srcQ.conns("qline") == 1 })
	inUse("the backup provider's slot", provQ, map[int64]int{0: 1})
	if srcP.peakOf("line1") != 1 || srcP.peakOf("acc2") != 1 || srcQ.peakOf("qline") != 1 {
		t.Fatalf("an account over its limit: line1 %d, acc2 %d, qline %d", srcP.peakOf("line1"), srcP.peakOf("acc2"), srcQ.peakOf("qline"))
	}

	// no login of an account in the reports
	r.e.mu.Lock()
	for id, l := range r.e.live {
		for _, cs := range l.rep.ChannelStates {
			if strings.Contains(cs.LastFailure, "secret-pw2") || strings.Contains(cs.LastFailure, "acc2") {
				t.Fatalf("server %d reports an account's login: %q", id, cs.LastFailure)
			}
		}
	}
	r.e.mu.Unlock()
	for _, v := range []*rawViewer{v1, v3, v4, v5, v6} {
		if v.bytes.Load() == 0 {
			t.Fatal("a viewer without data")
		}
	}
}
