package streamlink

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// rawViewer reads u in the background without checking the stream (a
// Direct Stream passes the source's bytes, and the test source's generator
// is shared by its connections).
type rawViewer struct {
	cancel context.CancelFunc
	bytes  atomic.Int64
	ended  chan error
}

func (r *rig) rawPlay(u string) *rawViewer {
	r.t.Helper()
	ctx, cancel := context.WithCancel(r.ctx)
	r.t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		r.t.Fatalf("%s: %d %s", u, resp.StatusCode, b)
	}
	v := &rawViewer{cancel: cancel, ended: make(chan error, 1)}
	go func() {
		defer resp.Body.Close()
		b := make([]byte, 32<<10)
		for {
			n, err := resp.Body.Read(b)
			v.bytes.Add(int64(n))
			if err != nil {
				v.ended <- err
				return
			}
		}
	}()
	waitUntil(r.t, "viewer data", 10*time.Second, func() bool { return v.bytes.Load() > 50*ts.PacketSize })
	return v
}

// panelPlayBody is panelPlay with the panel's answer.
func (r *rig) panelPlayBody(user, pass string, ch int64, ip string) (int, string, string) {
	r.t.Helper()
	req := httptest.NewRequest("GET", fmt.Sprintf("/live/%s/%s/%d.ts", user, pass, ch), nil)
	req.RemoteAddr = net.JoinHostPort(ip, "40000")
	w := httptest.NewRecorder()
	r.xc.ServeHTTP(w, req)
	return w.Code, w.Header().Get("Location"), strings.TrimSpace(w.Body.String())
}

// providerConns is what the servers' last reports say of provider p.
func (r *rig) providerConns(p int64) (conns, direct int) {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	for _, l := range r.e.live {
		for _, u := range l.rep.Providers {
			if u.ID == p {
				conns, direct = conns+u.Conns, direct+u.Direct
			}
		}
	}
	return conns, direct
}

// TestDirectStreamProviderCap (#114): a Direct Stream channel's viewers
// count against its provider's max_connections (2) together with a normal
// channel of the same provider, through the panel and a real stream
// server. The third viewer is refused by the panel in plain words; a
// viewer that comes to the server itself (a token signed past the panel's
// check) is refused there by its share; a connection given back lets the next one in.
func TestDirectStreamProviderCap(t *testing.T) {
	r := newRig(t)
	gen := func() *httptest.Server {
		s := httptest.NewServer(tstest.Serve(&tstest.Gen{PMTPID: 0x1000, VideoPID: 0x100, AudioPID: 0x101}, -1, 4*time.Millisecond))
		t.Cleanup(s.Close)
		return s
	}
	directSrc, normalSrc := gen(), gen()
	tag := fmt.Sprintf("%d", time.Now().UnixNano()%1e9)
	var prov int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO providers (name, url_enc, max_connections, enforce_limit) VALUES ($1, '', 2, true) RETURNING id`,
		"cap-"+tag).Scan(&prov); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM providers WHERE id = $1`, prov) })
	mk := func(name, src string, direct bool) int64 {
		var id int64
		opts := `{}`
		if direct {
			opts = `{"direct_stream": true}`
		}
		if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, provider_id, engine_options) VALUES ($1, $1, $2, $3, $4) RETURNING id`,
			name+"-"+tag, src+"/live.ts", prov, opts).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, id) })
		return id
	}
	direct, normal := mk("direct", directSrc.URL, true), mk("normal", normalSrc.URL, false)
	if msg := r.message(direct); len(msg.Sources) != 1 || msg.Sources[0].Provider != prov || !msg.DirectStream {
		t.Fatalf("channels message %+v", msg)
	}
	for i := 1; i <= 6; i++ {
		r.line(fmt.Sprintf("cap%d-%s", i, tag), "cappass", 1)
	}
	user := func(i int) string { return fmt.Sprintf("cap%d-%s", i, tag) }
	l := r.addServer("cap-one")
	waitUntil(t, "connected", 10*time.Second, func() bool { return r.servers()[l.id].Connected })
	waitUntil(t, "the server's share", 10*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		return r.e.live[l.id] != nil && r.e.live[l.id].provHash != [32]byte{}
	})
	watch := func(i int, ch int64) *rawViewer {
		t.Helper()
		var code int
		var loc string
		waitUntil(t, "a viewer sent to the server", 10*time.Second, func() bool {
			code, loc, _ = r.panelPlayBody(user(i), "cappass", ch, "127.0.0.1")
			return code == http.StatusFound
		})
		return r.rawPlay(loc)
	}
	refusedByPanel := func(i int) {
		t.Helper()
		code, _, body := r.panelPlayBody(user(i), "cappass", direct, "127.0.0.1")
		if code != http.StatusServiceUnavailable || !strings.Contains(body, "provider") || !strings.Contains(body, "in use") {
			t.Fatalf("viewer over the provider's limit: %d %q", code, body)
		}
	}
	reported := func(conns, directs int) {
		t.Helper()
		waitUntil(t, fmt.Sprintf("%d connections (%d direct) reported", conns, directs), 10*time.Second, func() bool {
			c, d := r.providerConns(prov)
			return c == conns && d == directs
		})
	}

	v1, v2 := watch(1, direct), watch(2, direct)
	reported(2, 2)
	refusedByPanel(3)

	// the server itself refuses a viewer over its share (a token signed past the panel's check)
	r.e.mu.Lock()
	u4, _ := r.st.UserByUsername(r.ctx, user(4))
	tok := r.e.sign(uint64(u4.ID), direct, l.id, netip.MustParseAddr("127.0.0.1"), time.Now())
	r.e.mu.Unlock()
	resp, err := noRedirect.Get(fmt.Sprintf("http://%s/live/%d.ts?t=%s", l.v4, direct, url.QueryEscape(tok)))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode == http.StatusFound { // the token is spent: the session plays
		loc, _ := resp.Location()
		resp.Body.Close()
		if resp, err = http.Get(loc.String()); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(b), "provider") {
		t.Fatalf("a viewer over the server's share: %d %q", resp.StatusCode, b)
	}

	// the direct channel shows as running with its viewers
	waitUntil(t, "the direct channel running", 10*time.Second, func() bool {
		live := r.e.LiveChannels()[direct]
		return live.Online && live.State == uplink.ChannelRunning
	})

	// one leaves: a normal channel of the provider takes the connection, the panel still refuses
	v2.cancel()
	reported(1, 1)
	n := watch(5, normal)
	reported(2, 1)
	refusedByPanel(6)

	// the channel's viewer leaves too (the channel stops after its idle time) and the direct viewer: room again
	v1.cancel()
	reported(1, 0)
	v3 := watch(3, direct)
	if v3.bytes.Load() == 0 || n.bytes.Load() == 0 {
		t.Fatal("no data")
	}
}
