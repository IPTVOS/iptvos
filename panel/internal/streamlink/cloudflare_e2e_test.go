package streamlink

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
)

// TestMainBehindCloudflare runs the panel, Main's agent and the stand-in
// for the proxy in front of them. The token the panel signs names the
// address the panel takes for the viewer's; Main's agent plays it only to
// the address it sees itself. So the panel's own address is Main's address
// for viewers while the two are the same – and no longer once the panel's
// lookup finds the name proxied by Cloudflare, where the panel learns the
// visitor and the agent sees Cloudflare. Switching the Cloudflare mode on
// takes no working address away.
func TestMainBehindCloudflare(t *testing.T) {
	r, m := newMainRig(t, nil)
	ch := r.newLiveChannel(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	waitUntil(t, "Main connected, with the panel's address for viewers", 10*time.Second, func() bool {
		s := r.servers()[m.id]
		return s.Connected && s.PlayAt == "http://"+m.front
	})
	waitUntil(t, "Main carries the channel", 10*time.Second, func() bool { return carries(m.testLB, ch) })
	u := r.line("cfline", "secret-cf", 50)
	name, _, _ := net.SplitHostPort(m.front)
	t.Cleanup(func() {
		clientip.SetEdgeNetworks(nil)
		clientip.SetEdgeHosts(nil, nil)
		clientip.SetEdgeMode(false)
	})
	// ask is a player's request to the panel; hop is who connects, visitor
	// what a CF-Connecting-IP header names ("" = none)
	ask := func(hop, visitor string) (int, string) {
		req := httptest.NewRequest("GET", fmt.Sprintf("http://%s/live/%s/%s/%d.ts", m.front, u.Username, "secret-cf", ch), nil)
		req.RemoteAddr = net.JoinHostPort(hop, "40000")
		if visitor != "" {
			req.Header.Set("CF-Connecting-IP", visitor)
		}
		w := httptest.NewRecorder()
		r.xc.ServeHTTP(w, req)
		return w.Code, w.Header().Get("Location")
	}
	toMain := func(code int, loc string) bool {
		return code == http.StatusFound && strings.HasPrefix(loc, fmt.Sprintf("http://%s/live/%d.ts?t=", m.front, ch))
	}
	const here, visitor = "127.0.0.1", "203.0.113.9" // every request on this machine reaches the stand-in and the agent from 127.0.0.1

	// 1 · no Cloudflare: the token names the address the agent sees, and plays
	code, loc := ask(here, "")
	if !toMain(code, loc) {
		t.Fatalf("direct: %d %q", code, loc)
	}
	if got := fetchTS(t, loc); got != http.StatusOK {
		t.Fatalf("direct, the token at Main's agent: %d", got)
	}
	// a token for another address is refused by the agent: it goes by the address it sees
	code, loc = ask("192.0.2.7", "")
	if !toMain(code, loc) {
		t.Fatalf("another address: %d %q", code, loc)
	}
	if got := fetchTS(t, loc); got == http.StatusOK {
		t.Fatal("Main's agent played a token that names another address")
	}

	// 2 · Cloudflare's networks reach the server (here: 127.0.0.1 is one of
	// them, so the panel and the agent both see "Cloudflare's address"). The
	// mode is off and the panel has not found its name proxied: the header
	// counts for nothing, the token names the address both see, and plays.
	clientip.SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")})
	code, loc = ask(here, visitor)
	if !toMain(code, loc) {
		t.Fatalf("from Cloudflare's networks, name not known as proxied: %d %q", code, loc)
	}
	if got := fetchTS(t, loc); got != http.StatusOK {
		t.Fatalf("the header counted although the name is not known as proxied: %d", got)
	}

	// 3 · the panel's lookup finds its name proxied: the visitor Cloudflare
	// names counts now, and the panel's address is no longer Main's address
	// for viewers – with the mode off as with it on
	clientip.SetEdgeHosts([]string{name}, nil)
	for _, mode := range []bool{false, true} {
		clientip.SetEdgeMode(mode)
		waitUntil(t, "Main without the default address", 15*time.Second, func() bool { return r.servers()[m.id].PlayAt == "" })
		waitUntil(t, "no viewer is sent to the proxied name", 15*time.Second, func() bool {
			code, loc := ask(here, visitor)
			return !toMain(code, loc)
		})
	}
	clientip.SetEdgeMode(false)
	// why: with that name forced as Main's play address, the token names the
	// visitor and Main's agent, which sees Cloudflare, refuses it
	edit := func(play string) {
		if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d", m.id), map[string]any{"name": "Main", "play_url": play,
			"relay_addr": m.relay}, nil); c != http.StatusNoContent {
			t.Fatalf("edit Main: %d", c)
		}
	}
	edit("http://" + m.front)
	waitUntil(t, "viewers are sent to the forced address", 15*time.Second, func() bool { return toMain(ask(here, visitor)) })
	_, loc = ask(here, visitor)
	if got := fetchTS(t, loc); got == http.StatusOK {
		t.Fatal("a viewer through a proxied play name played: the token names the visitor, the agent sees Cloudflare")
	}
	edit("")

	// 4 · the lookup finds the name not proxied (another name of the panel
	// runs through Cloudflare): the panel's address stays Main's address for
	// viewers, and switching the mode on does not take it away
	clientip.SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("173.245.48.0/20")})
	clientip.SetEdgeHosts([]string{"other.example.test"}, []string{name})
	for _, mode := range []bool{false, true} {
		clientip.SetEdgeMode(mode)
		waitUntil(t, "Main with the panel's address again", 15*time.Second, func() bool { return r.servers()[m.id].PlayAt == "http://"+m.front })
		waitUntil(t, "viewers are sent to Main", 15*time.Second, func() bool { return toMain(ask(here, "")) })
		_, loc = ask(here, "")
		if got := fetchTS(t, loc); got != http.StatusOK {
			t.Fatalf("mode %v, name not proxied: %d", mode, got)
		}
	}
	// 5 · mode on and nothing known about the name: no default
	clientip.SetEdgeHosts(nil, nil)
	waitUntil(t, "mode on, name not looked up: no default address", 15*time.Second, func() bool { return r.servers()[m.id].PlayAt == "" })
}
