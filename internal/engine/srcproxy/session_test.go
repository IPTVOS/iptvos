package srcproxy_test

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/srcproxy/proxytest"
)

// A playlist with many segments, as a session asks for them: 600 requests,
// four at a time, one of them slow to begin. They go through one proxy and
// count as one connection of it, its connections are used again, a slow
// segment says nothing against it, and nothing is left behind at the end.
func TestSessionWithManyRequests(t *testing.T) {
	for _, kind := range []string{"http", "https", "socks5"} {
		t.Run(kind, func(t *testing.T) {
			src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/300.ts") {
					time.Sleep(1500 * time.Millisecond)
				}
				_, _ = w.Write(make([]byte, 20_000))
			}))
			defer src.Close()
			one, two := proxytest.Start(t, kind), proxytest.Start(t, kind)
			before := runtime.NumGoroutine()
			pool := srcproxy.NewPool()
			pool.SetTable([]srcproxy.Proxy{{ID: 1, Kind: kind, Addr: one.Addr}, {ID: 2, Kind: kind, Addr: two.Addr}}, map[int64]int{1: 1})
			d := &srcproxy.Dialer{TLS: &tls.Config{RootCAs: one.Roots}}
			base := &http.Transport{MaxIdleConnsPerHost: 4}
			s := &srcproxy.Session{Pool: pool, Route: srcproxy.Route{Group: 1, Proxies: []int64{1, 2}}, Key: "c", Alive: d.Alive,
				Make: func(via *srcproxy.Proxy) http.RoundTripper { return d.Transport(base, *via) }, OnFault: func(err error) { t.Errorf("fault: %v", err) }}
			c := &http.Client{Transport: s}
			get := func(n int) {
				resp, err := c.Get(fmt.Sprintf("%s/seg/%d.ts", src.URL, n))
				if err != nil {
					t.Errorf("segment %d: %v", n, err)
					return
				}
				defer resp.Body.Close()
				if b, err := io.ReadAll(resp.Body); err != nil || len(b) != 20_000 {
					t.Errorf("segment %d: %d bytes, %v", n, len(b), err)
				}
			}
			get(0)
			next := make(chan int)
			var wg sync.WaitGroup
			for range 4 {
				wg.Go(func() {
					for n := range next {
						get(n)
					}
				})
			}
			for n := 1; n < 600; n++ {
				next <- n
			}
			close(next)
			wg.Wait()
			if st := pool.States(); len(st) != 1 || st[0].Open != 1 || st[0].Aside || st[0].Refused != 0 {
				t.Fatalf("states %+v", st)
			}
			// Connections are kept: a busy computer opens a few more than the four,
			// never one per segment.
			if n := one.Conns.Load(); n > 60 || two.Conns.Load() != 0 {
				t.Fatalf("%d connections to the proxy, %d to the other one", n, two.Conns.Load())
			}
			s.Close()
			if st := pool.States(); st[0].Open != 0 {
				t.Fatalf("after the session: %+v", st)
			}
			src.CloseClientConnections()
			for i := 0; runtime.NumGoroutine() > before+3; i++ {
				if i > 200 {
					t.Fatalf("%d goroutines before, %d after", before, runtime.NumGoroutine())
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}
