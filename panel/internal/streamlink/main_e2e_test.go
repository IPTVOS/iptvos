package streamlink

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
)

// caddyRoutes is what the Caddyfile of the panel's server (deploy/panel/
// iptvos, caddyfile) sends to Main's agent: the agent's viewer paths that
// carry the panel's token (?t=) or the agent's session (?s=). Everything
// else goes to the panel.
func caddyRoutes(r *http.Request) bool {
	q := r.URL.Query()
	if q.Get("t") == "" && q.Get("s") == "" {
		return false
	}
	if r.URL.Path == "/streaming/timeshift.php" {
		return true
	}
	for _, p := range []string{"/live/", "/timeshift/", "/vod/", "/movie/", "/series/"} {
		if strings.HasPrefix(r.URL.Path, p) {
			return true
		}
	}
	return false
}

// mainServer is the panel's own server in process: its agent enrolled from
// the panel's enroll file (as `iptvos agent-sync` does) with the listeners
// deploy/panel/iptvos gives it (proxy_listen on loopback behind Caddy, the
// play port with the relays), and a stand-in for Caddy on the panel's
// public address (Options.PublicURL) routing as caddyRoutes.
type mainServer struct {
	*testLB
	front string // the panel's address: host:port of the Caddy stand-in
	proxy string // its agent's proxy listener (where Caddy forwards its viewers)
}

// newMainRig starts the panel with its Main and the Caddy stand-in; setup
// (optional) runs on Main's agent after EnableLB (recording).
func newMainRig(t *testing.T, setup func(l *testLB, a *agent.Agent), opts ...func(*Options)) (*rig, *mainServer) {
	t.Helper()
	front := listen(t, "127.0.0.1:0")
	dir := t.TempDir()
	r := newRig(t, append([]func(*Options){func(o *Options) { o.DataDir = dir; o.PublicURL = "http://" + front.Addr().String() }}, opts...)...)
	if err := r.e.EnsureMain(r.ctx); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, MainEnrollFile))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	state := t.TempDir()
	id, err := uplink.Enroll(r.ctx, lines[0], lines[1], state)
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := agent.New(agent.Config{BufferBudgetMB: 256, HLS: agent.HLSConfig{Dir: t.TempDir()}}, channel.Timing{}, quiet)
	lb, err := a.EnableLB(agent.LBOptions{Identity: id, CertDir: state + "/play", ReportEvery: 100 * time.Millisecond,
		Silence: linkSilence, Tick: 20 * time.Millisecond, Version: "test-agent", Proxied: true,
		Policy: uplink.Policy{Unreachable: time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	l := &testLB{r: r, id: id.LB, state: state, a: a}
	if setup != nil {
		setup(l, a)
	}
	// as cmd/iptv-agent: the play port serves viewers with the play
	// certificate and relays with the link certificate
	a.SetRelayIdentity(id.LB, id.TLS, id.CAs)
	lnPlay, lnProxy := listen(t, "127.0.0.1:0"), listen(t, "127.0.0.1:0")
	play := lb.PlayServer("")
	play.TLSConfig = a.RelayTLSConfig(play.TLSConfig)
	go play.Serve(tls.NewListener(lnPlay, play.TLSConfig))
	proxy := lb.ProxyServer("")
	go proxy.Serve(lnProxy)

	// the Caddy stand-in: streams, adds X-Forwarded-For
	rp := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: lnProxy.Addr().String()})
	rp.FlushInterval = -1
	caddy := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if caddyRoutes(req) {
			rp.ServeHTTP(w, req)
			return
		}
		r.xc.ServeHTTP(w, req)
	})}
	go caddy.Serve(front)

	ctx, cancel := context.WithCancel(r.ctx)
	l.v4, l.relay = front.Addr().String(), lnPlay.Addr().String()
	l.stop = sync.OnceFunc(func() { cancel(); caddy.Close(); proxy.Close(); play.Close(); a.Close() })
	t.Cleanup(l.stop)
	go lb.Run(ctx)
	r.lbs[l.id] = l
	r.byHost[l.v4] = l
	// Main's relay address: its play port (the default is the link host and
	// MainRelayPort)
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d", l.id), map[string]any{"name": "Main", "play_url": "",
		"relay_addr": l.relay}, nil); c != http.StatusNoContent {
		t.Fatalf("edit Main: %d", c)
	}
	return r, &mainServer{testLB: l, front: l.v4, proxy: lnProxy.Addr().String()}
}

// newLiveChannel adds a live channel reading prov.
func (r *rig) newLiveChannel(prov http.Handler) int64 {
	r.t.Helper()
	src := httptest.NewServer(prov)
	r.t.Cleanup(src.Close)
	slug := fmt.Sprintf("main-%d", time.Now().UnixNano()%1e9)
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`,
		slug, src.URL).Scan(&ch); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	return ch
}

// TestMainServesOneServer: a one-server install (#69, K-223): the panel and
// its own server's agent only, no load balancer. Main's agent turns the 2.0
// path on, carries every channel and holds its source; a player's Xtream
// URL on the panel's address is redirected with a token to the same address,
// where Caddy forwards it to the agent, and plays (MPEG-TS and HLS).
func TestMainServesOneServer(t *testing.T) {
	r, m := newMainRig(t, nil)
	ch := r.newLiveChannel(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	waitUntil(t, "Main connected", 10*time.Second, func() bool { return r.servers()[m.id].Connected })
	waitUntil(t, "Main's agent has its play address", 10*time.Second, func() bool { return r.servers()[m.id].PlayAt != "" })
	if v := r.servers()[m.id]; v.Role != RoleMain || v.PlayAt != "http://"+m.front || v.PlayURL != "" {
		t.Fatalf("Main: %+v", v)
	}
	waitUntil(t, "Main carries the channel and holds its source", 10*time.Second, func() bool {
		p, ok := r.plan(ch)
		return carries(m.testLB, ch) && routeOf(m.testLB, ch) == "seed" && ok && p.Source == m.id
	})
	u := r.line("mainline", "secret-main", 1)

	// the redirect names the panel's own address
	code, loc := r.panelPlay(u.Username, "secret-main", ch, "127.0.0.1")
	if code != http.StatusFound || !strings.HasPrefix(loc, fmt.Sprintf("http://%s/live/%d.ts?t=", m.front, ch)) {
		t.Fatalf("panel: %d %q", code, loc)
	}
	// a player: the panel's Xtream URL through Caddy, followed to the end
	v := r.play(fmt.Sprintf("http://%s/live/%s/%s/%d.ts", m.front, u.Username, "secret-main", ch), false)
	v.playing(t)
	waitUntil(t, "Main reports the viewer", 20*time.Second, func() bool {
		s := r.servers()[m.id]
		return s.Viewers >= 1 && s.Sessions == 1
	})
	r.e.mu.Lock()
	sess := r.e.live[m.id].rep.Sessions
	r.e.mu.Unlock()
	if len(sess) != 1 || sess[0].IP != "127.0.0.1" || sess[0].Line != uint64(u.ID) {
		t.Fatalf("Main's session: %+v", sess)
	}
	// HLS from the same address (a reconnect from it is not refused)
	resp, err := http.Get(fmt.Sprintf("http://%s/live/%s/%s/%d.m3u8", m.front, u.Username, "secret-main", ch))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(string(body), "#EXTM3U") || !strings.Contains(resp.Request.URL.String(), "//"+m.front+"/") {
		t.Fatalf("HLS through Caddy: %d %s\n%s", resp.StatusCode, resp.Request.URL, body)
	}
	// the limit (1) holds on Main: another address is refused
	if code, _ := r.panelPlay(u.Username, "secret-main", ch, "192.0.2.7"); code != http.StatusForbidden {
		t.Fatalf("second address: %d", code)
	}
}

// TestMainAndOneLB: Main and one load balancer (#188, the XUI model: Main
// is one of the stream servers a channel's list can name). A list with the
// load balancer only: it holds the source and every viewer; a list that
// names Main first puts the source there and the load balancer relays from
// Main's play port (one provider connection), viewers spread over both; the
// load balancer alone again: Main drops the channel (its viewer ends).
func TestMainAndOneLB(t *testing.T) {
	r, m := newMainRig(t, nil, func(o *Options) { o.ListlessEverywhere = false })
	prov := &countingProvider{h: tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond)}
	ch := r.newLiveChannel(prov)
	lb := r.addServer("lb-one")
	waitUntil(t, "both connected", 10*time.Second, func() bool {
		s := r.servers()
		return s[m.id].Connected && s[lb.id].Connected
	})
	if c := r.call("PUT", "/api/admin/engine/settings", map[string]string{"distribution": "strict_rr"}, nil); c != http.StatusOK {
		t.Fatalf("settings: %d", c)
	}
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": lb.id}}})
	waitUntil(t, "the source on the LB, Main without the channel", 10*time.Second, func() bool {
		p, ok := r.plan(ch)
		return routeOf(lb, ch) == "seed" && !carries(m.testLB, ch) && ok && p.Source == lb.id
	})
	u := r.line("mainlbline", "secret-two", 4)
	for i := 0; i < 2; i++ {
		code, loc := r.panelPlay(u.Username, "secret-two", ch, "127.0.0.1")
		if code != http.StatusFound || !strings.Contains(loc, "//"+lb.v4+"/") {
			t.Fatalf("the LB only, viewer %d: %d %q", i, code, loc)
		}
	}

	// Main named in the list: the source there, the LB relays from Main's play port
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": m.id}, {"id": lb.id}}})
	waitUntil(t, "source on Main, the LB relays from it", 10*time.Second, func() bool {
		return routeOf(m.testLB, ch) == "seed" && routeOf(lb, ch) == fmt.Sprintf("relay:%d", m.id)
	})
	got := map[uint32]*viewer{}
	for i := 0; i < 2; i++ {
		code, loc := r.panelPlay(u.Username, "secret-two", ch, "127.0.0.1")
		if code != http.StatusFound {
			t.Fatalf("viewer %d: %d", i, code)
		}
		v := r.play(loc, false)
		got[v.lb.id] = v
	}
	if got[m.id] == nil || got[lb.id] == nil {
		t.Fatalf("viewers not spread over Main and the LB: %v", got)
	}
	got[m.id].playing(t)
	got[lb.id].playing(t)
	waitUntil(t, "one provider connection", 10*time.Second, func() bool { return prov.open.Load() == 1 })

	// there is no switch that takes Main out (#188 corrected): the list does
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/serves", m.id), map[string]bool{"serves_viewers": false}, nil); c == http.StatusNoContent {
		t.Fatalf("the removed Main switch answered %d", c)
	}
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": lb.id}}})
	waitUntil(t, "Main no longer carries the channel", 10*time.Second, func() bool {
		return !carries(m.testLB, ch) && routeOf(lb, ch) == "seed"
	})
	got[m.id].waitEnded(t, 10*time.Second)
	got[lb.id].flowing(t)
}

// TestNoServer (#188, the owner's correction): a channel without a server
// runs nowhere – not on Main, not on a load balancer – and is listed as
// "No server" (the list, the dashboard's problems); a list without a server
// is refused; the bulk "add" gives it one and it runs; the server it then
// depends on alone names it as a sole channel.
func TestNoServer(t *testing.T) {
	r, m := newMainRig(t, nil, func(o *Options) { o.ListlessEverywhere = false })
	ch := r.newLiveChannel(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	lb := r.addServer("lb-one")
	waitUntil(t, "No server", 10*time.Second, func() bool {
		return slices.Contains(r.e.NoServerChannels(), ch) && !carries(m.testLB, ch) && !carries(lb, ch)
	})
	d, err := r.e.Dashboard(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Problems) == 0 || d.Problems[0].Key != "admin.dash_p_no_server" || d.Problems[0].Args["n"] != "1" {
		t.Fatalf("dashboard problems %+v", d.Problems)
	}
	var none struct{ IDs []int64 }
	if c := r.call("GET", "/api/admin/engine/channels/no-server", nil, &none); c != http.StatusOK || !slices.Contains(none.IDs, ch) {
		t.Fatalf("no-server list: %d %v", c, none.IDs)
	}
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/channels/%d", ch), map[string]any{"servers": []any{}}, nil); c != http.StatusBadRequest {
		t.Fatalf("an empty list is saved: %d", c)
	}
	// the default servers of before are no setting any more: nothing runs by them
	_ = r.call("PUT", "/api/admin/engine/settings", map[string]any{"default_servers": []uint32{lb.id}}, nil)
	var res struct{ Changed int }
	if c := r.call("POST", "/api/admin/engine/channels/servers", map[string]any{"ids": []int64{ch}, "mode": "add", "servers": []uint32{lb.id}}, &res); c != http.StatusOK || res.Changed != 1 {
		t.Fatalf("bulk add onto no server: %d %+v", c, res)
	}
	waitUntil(t, "the channel runs on the LB", 10*time.Second, func() bool {
		return routeOf(lb, ch) == "seed" && !slices.Contains(r.e.NoServerChannels(), ch) && !carries(m.testLB, ch)
	})
	var sole struct{ Channels []ChannelRef }
	if c := r.call("GET", fmt.Sprintf("/api/admin/engine/servers/%d/sole-channels", lb.id), nil, &sole); c != http.StatusOK || len(sole.Channels) != 1 || sole.Channels[0].ID != ch {
		t.Fatalf("sole channels of the LB: %d %+v", c, sole.Channels)
	}
	if c := r.call("GET", fmt.Sprintf("/api/admin/engine/servers/%d/sole-channels", m.id), nil, &sole); c != http.StatusOK || len(sole.Channels) != 0 {
		t.Fatalf("sole channels of Main: %d %+v", c, sole.Channels)
	}
	// removing the last one from the list leaves it as it is (skipped)
	var res2 struct{ Skipped []int64 }
	if c := r.call("POST", "/api/admin/engine/channels/servers", map[string]any{"ids": []int64{ch}, "mode": "remove", "servers": []uint32{lb.id}}, &res2); c != http.StatusOK || len(res2.Skipped) != 1 {
		t.Fatalf("bulk remove of the only server: %d %+v", c, res2)
	}
}

// TestMainCatchUpOneServer: catch-up on a one-server install: Main records
// the channel (it is the only server, so its timeshift server) and a
// player's catch-up URL on the panel's address plays the archive through
// Caddy (the path form and timeshift.php).
func TestMainCatchUpOneServer(t *testing.T) {
	r, m := newMainRig(t, func(l *testLB, a *agent.Agent) {
		a.RecordTuning = agent.RecordTuning{Minute: 100 * time.Millisecond, Retry: 100 * time.Millisecond,
			Options: record.Options{ChunkSpan: 2 * time.Second, HoleMin: time.Second, MaxGOP: time.Second,
				// not the real disk: with little room left nothing is recorded
				Disk: record.DiskOptions{FloorBytes: 1, Usage: func(string) (record.Usage, error) {
					return record.Usage{Total: 1 << 40, Free: 1 << 39}, nil
				}}}}
		if err := a.StartRecording(agent.RecordConfig{Dir: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	})
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close)
	slug := fmt.Sprintf("mainrec-%d", time.Now().UnixNano()%1e9)
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, archive_days) VALUES ($1, $1, $2, 1) RETURNING id`,
		slug, src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	u := r.line("maincatchup", "secret-rec", 1)
	waitUntil(t, "Main records", 15*time.Second, func() bool {
		c := recordedOn(m.testLB, ch)
		return c != nil && c.State == "recording" && c.ArchiveSeconds >= 2
	})
	began := time.Now().Add(-30 * time.Second)
	for _, p := range []string{
		fmt.Sprintf("/timeshift/%s/%s/5/%d/%d.ts", u.Username, "secret-rec", began.Unix(), ch),
		fmt.Sprintf("/streaming/timeshift.php?username=%s&password=%s&stream=%d&start=%d&duration=5", u.Username, "secret-rec", ch, began.Unix()),
	} {
		code, loc := r.panelGet(p, "127.0.0.1")
		if code != http.StatusFound || !strings.HasPrefix(loc, "http://"+m.front+"/timeshift/-/-/5/") {
			t.Fatalf("catch-up %s: %d %q", p, code, loc)
		}
		v := r.play("http://"+m.front+p, false) // the player: through Caddy, to the end
		v.playing(t)
	}
	if c := recordedOn(m.testLB, ch); c.Timeshifts == 0 {
		t.Fatal("not played from Main's archive")
	}
}

// TestMainVODOneServer: VOD on a one-server install: Main's agent holds the
// library, a movie imported from a URL becomes a title, and a player's movie
// URL on the panel's address plays it through Caddy (Range requests on the
// agent's session).
func TestMainVODOneServer(t *testing.T) {
	gate := make(chan struct{})
	close(gate)
	dir := t.TempDir()
	r, m := newMainRig(t, func(l *testLB, a *agent.Agent) {
		if err := a.EnableVOD(vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"),
			Media: fakeMedia{gate: gate}, VariantPrebuild: -1}); err != nil {
			t.Fatal(err)
		}
	})
	pool := r.st.Pool()
	if _, err := pool.Exec(r.ctx, `DELETE FROM engine_vod_files`); err != nil {
		t.Fatal(err)
	}
	var lib int
	if err := pool.QueryRow(r.ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`,
		fmt.Sprintf("Main films %d", time.Now().UnixNano()%1e9)).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM engine_vod_files`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, lib)
	})
	film := filmBytes(23)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.ServeContent(w, req, "", time.Unix(1_700_000_000, 0), bytes.NewReader(film))
	}))
	t.Cleanup(src.Close)
	waitUntil(t, "Main reports its VOD part", 10*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		lv := r.e.live[m.id]
		return lv != nil && lv.connected && lv.rep.VOD != nil
	})
	waitUntil(t, "Main can take VOD (a play address, a fresh report)", 10*time.Second, func() bool {
		return r.e.vodServers(time.Now())[m.id].usable
	})
	var made VODFile
	if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"library_id": lib, "url": src.URL + "/films/Main.Film.2021.mkv"}, &made); c != http.StatusCreated {
		t.Fatalf("import: %d", c)
	}
	if made.Home == nil || *made.Home != m.id {
		t.Fatalf("not placed on Main: %+v", made)
	}
	var ready vodFileView
	waitUntil(t, "ready, a title", 15*time.Second, func() bool { ready = r.vodFile(made.ID); return ready.State == vodReady && ready.ItemID != nil })
	sid := int64(vodMovieOffset) + *ready.ItemID
	u := r.line("mainvod", "secret-vod", 1)

	// a player: the panel's movie URL through Caddy, followed to the agent's session
	var body []byte
	waitUntil(t, "the movie through Caddy", 10*time.Second, func() bool {
		req, _ := http.NewRequest("GET", fmt.Sprintf("http://%s/movie/%s/%s/%d.mp4", m.front, u.Username, "secret-vod", sid), nil)
		req.Header.Set("Range", "bytes=1000-1999")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusServiceUnavailable {
			return false // the catalog is on its way
		}
		if resp.StatusCode != http.StatusPartialContent || !strings.Contains(resp.Request.URL.String(), "//"+m.front+"/vod/") ||
			!strings.Contains(resp.Request.URL.RawQuery, "s=") {
			t.Fatalf("movie: %d %s %s", resp.StatusCode, resp.Request.URL, body)
		}
		return true
	})
	if !bytes.Equal(body, film[1000:2000]) {
		t.Fatal("other bytes")
	}
}
