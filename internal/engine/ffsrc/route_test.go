package ffsrc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy/proxytest"
)

// FFmpeg gets its proxy through the environment, and a no_proxy of the agent's
// does not reach it.
func TestProxyLoginNotInTheArguments(t *testing.T) {
	t.Setenv("NO_PROXY", "*")
	t.Setenv("no_proxy", "*")
	out := filepath.Join(t.TempDir(), "seen")
	r := testRunner(t)
	r.FFmpeg = fakeFFmpeg(t, `echo "args $* proxy $http_proxy none $no_proxy$NO_PROXY." > `+out)
	r.Proxies = srcproxy.NewPool()
	r.Proxies.SetTable([]srcproxy.Proxy{{ID: 1, Kind: "http", Addr: proxytest.Start(t, "http").Addr, User: "operator", Pass: "s3cret"}}, nil)
	for _, spec := range []source.Spec{
		{URL: "http://a.example/a.mp4", Route: &srcproxy.Route{Proxies: []int64{1}}},
		{URL: "https://a.example/a.mp4", Proxy: "http://operator:s3cret@p.example:3128"},
	} {
		_ = r.Run(context.Background(), spec, func() time.Duration { return time.Second }, func([]byte) {})
		b, err := os.ReadFile(out)
		args, env, _ := strings.Cut(string(b), " proxy ")
		if err != nil || strings.Contains(args, "s3cret") || !strings.HasPrefix(env, "http://operator:s3cret@") || !strings.HasSuffix(env, " none .\n") {
			t.Fatalf("FFmpeg saw %q, %v", b, err)
		}
	}
}

// A file FFmpeg reads goes through the group's HTTP proxies, with the
// product's own time limits: the next one at once when one fails, after three
// seconds when one is silent, and never directly.
func TestPullThroughAGroup(t *testing.T) {
	needFFmpeg(t)
	t.Setenv("no_proxy", "*") // the agent's own must not lead past the proxies
	dir := t.TempDir()
	makeFile(t, filepath.Join(dir, "a.mp4"), "testsrc", 440, 8, "")
	files := http.FileServer(http.Dir(dir))
	for _, secure := range []bool{false, true} {
		var past func(addr string) bool // the connection did not come through a proxy
		var direct atomic.Int32
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if past(r.RemoteAddr) {
				direct.Add(1)
			}
			files.ServeHTTP(w, r)
		})
		src := httptest.NewServer(h)
		if secure {
			src.Close()
			src = httptest.NewTLSServer(h) // FFmpeg does not check the certificate
		}
		t.Cleanup(src.Close)
		for _, c := range []struct {
			name  string
			mode  int
			stop  bool
			bound time.Duration
			aside bool
			why   string
		}{
			{name: "works", bound: 3 * time.Second},
			{name: "gone", stop: true, bound: 4 * time.Second, aside: true, why: srcproxy.WhyUnreachable},
			{name: "login", mode: proxytest.NoLogin, bound: 4 * time.Second, aside: true, why: srcproxy.WhyLogin},
			{name: "silent", mode: proxytest.Silent, bound: 6 * time.Second, aside: true, why: srcproxy.WhySilent},
			{name: "does not reach it", mode: proxytest.Gateway, bound: 4 * time.Second},
		} {
			t.Run(c.name+" "+src.URL[:5], func(t *testing.T) {
				socks, one, two := proxytest.Start(t, "socks5"), proxytest.Start(t, "http"), proxytest.Start(t, "http")
				past = func(addr string) bool { return !one.Carried(addr) && !two.Carried(addr) }
				one.Set(c.mode)
				if c.stop {
					one.Stop()
				}
				r := testRunner(t)
				r.Proxies = srcproxy.NewPool()
				r.Proxies.SetTable([]srcproxy.Proxy{{ID: 1, Kind: "socks5", Addr: socks.Addr}, {ID: 2, Kind: "http", Addr: one.Addr}, {ID: 3, Kind: "http", Addr: two.Addr}}, nil)
				spec := source.Spec{URL: src.URL + "/a.mp4", Route: &srcproxy.Route{Group: 1, Proxies: []int64{1, 2, 3}, Direct: true}, RouteKey: "c"}
				read := func() (int64, error, time.Duration) {
					var n atomic.Int64
					var first atomic.Int64
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					began := time.Now()
					err := r.Run(ctx, spec, func() time.Duration { return 5 * time.Second }, func(b []byte) {
						first.CompareAndSwap(0, int64(time.Since(began)))
						if n.Add(int64(len(b))) > 20_000 {
							cancel()
						}
					})
					return n.Load(), err, time.Duration(first.Load())
				}
				n, err, took := read()
				if n == 0 || source.KindOf(err) != source.KindStopped || took > c.bound {
					t.Fatalf("%d bytes, %v, first data after %v", n, err, took)
				}
				aside, why := false, ""
				for _, st := range r.Proxies.States() {
					if st.ID == 2 {
						aside, why = st.Aside, st.Why
					}
				}
				if aside != c.aside || why != c.why {
					t.Fatalf("the first HTTP proxy: aside %v, %q", aside, why)
				}
				n, err, again := read()
				if n == 0 || again > 3*time.Second {
					t.Fatalf("the second start: %d bytes, %v after %v", n, err, again)
				}
				t.Logf("first data after %v, then %v", took.Round(10*time.Millisecond), again.Round(10*time.Millisecond))
				if through := one.Through.Load() + two.Through.Load(); through == 0 || direct.Load() != 0 || socks.Conns.Load() != 0 {
					t.Fatalf("%d requests past the proxies, %d connections through the HTTP ones, %d at the SOCKS5 one", direct.Load(), through, socks.Conns.Load())
				}
			})
		}
	}
}
