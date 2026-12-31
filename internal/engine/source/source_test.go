package source

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func collect(t *testing.T, url string, stall time.Duration, spec Spec) ([]byte, error) {
	t.Helper()
	rd := NewReader()
	var mu sync.Mutex
	var got []byte
	spec.URL = url
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := rd.Run(ctx, spec, func() time.Duration { return stall }, func(b []byte) {
		mu.Lock()
		got = append(got, b...)
		mu.Unlock()
		PutBatch(b)
	})
	return got, err
}

func TestAlignsAfterGarbageAndEndsTransient(t *testing.T) {
	g := &tstest.Gen{}
	body := append([]byte("garbage!\x47\x00"), g.Frames(50)...)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "test-ua" || r.Header.Get("X-Token") != "abc" || r.Header.Get("X-Bad") != "" {
			w.WriteHeader(400)
			return
		}
		w.Write(body)
	}))
	defer srv.Close()
	if _, err := collect(t, srv.URL, time.Second, Spec{Headers: map[string]string{"X-Bad": "a\r\nInjected: 1"}}); KindOf(err) != KindDead {
		t.Fatalf("a bad header is a configuration error: %v", err)
	}
	got, err := collect(t, srv.URL, time.Second, Spec{UserAgent: "test-ua", Headers: map[string]string{"X-Token": "abc"}})
	if KindOf(err) != KindTransient {
		t.Fatalf("end of body: %v, want transient", err)
	}
	if len(got) == 0 || len(got)%ts.PacketSize != 0 {
		t.Fatalf("got %d bytes", len(got))
	}
	if _, err := tstest.Check(got, 0x101, 0x1B); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(body)-10 {
		t.Fatalf("got %d bytes, want %d (everything after the garbage)", len(got), len(body)-10)
	}
}

func TestStatusKinds(t *testing.T) {
	for _, c := range []struct {
		status int
		kind   Kind
	}{{404, KindDead}, {410, KindDead}, {503, KindTransient}, {403, KindTransient}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(c.status) }))
		_, err := collect(t, srv.URL, time.Second, Spec{})
		srv.Close()
		var e *Error
		if !errors.As(err, &e) || e.Kind != c.kind || e.Status != c.status {
			t.Errorf("HTTP %d: %v, want %v", c.status, err, c.kind)
		}
	}
}

func TestStall(t *testing.T) {
	g := &tstest.Gen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(g.Frames(10))
		w.(http.Flusher).Flush()
		<-r.Context().Done() // connected, but silent
	}))
	defer srv.Close()
	start := time.Now()
	got, err := collect(t, srv.URL, 300*time.Millisecond, Spec{})
	if KindOf(err) != KindStall {
		t.Fatalf("err %v, want stall", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("stall noticed after %v", d)
	}
	if len(got) == 0 {
		t.Fatal("no data before the stall")
	}
}

func TestResolverKeepsLastGoodAnswer(t *testing.T) {
	r := NewResolver(30 * time.Second)
	fail := false
	r.lookup = func(_ context.Context, host string) ([]net.IPAddr, error) {
		if fail {
			return nil, errors.New("dns down")
		}
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.7")}}, nil
	}
	if a, err := r.Lookup(context.Background(), "src.example"); err != nil || a[0].IP.String() != "192.0.2.7" {
		t.Fatalf("%v %v", a, err)
	}
	fail = true
	if a, err := r.Lookup(context.Background(), "src.example"); err != nil || a[0].IP.String() != "192.0.2.7" {
		t.Fatalf("fallback: %v %v", a, err)
	}
	r.good["src.example"] = goodAnswer{addrs: r.good["src.example"].addrs, at: time.Now().Add(-time.Minute)}
	if _, err := r.Lookup(context.Background(), "src.example"); err == nil {
		t.Fatal("stale answer used after the keep time")
	}
}

func TestHeaderAllowed(t *testing.T) {
	for k, want := range map[string]bool{"X-Token": true, "Host": false, "Bad Name": false, "": false, "Content-Length": false, "TE": false, "Upgrade": false, "Proxy-Authorization": false} {
		if got := headerAllowed(k, "v"); got != want {
			t.Errorf("%q: %v", k, got)
		}
	}
	if headerAllowed("X-A", "v\nInjected: 1") || headerAllowed("X-A", "v\x00") {
		t.Error("control character in value allowed")
	}
	if (Spec{URL: "ftp://x/y"}).Validate() == nil || (Spec{URL: "http://x/y", UserAgent: "a\rb"}).Validate() == nil {
		t.Error("bad spec accepted")
	}
}

// A source with a provider proxy is read through it, as TS and as HLS, and
// other sources are not.
func TestSourceThroughProxy(t *testing.T) {
	gen := tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond)
	var through atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "provider.test" || r.Header.Get("Proxy-Authorization") == "" {
			http.Error(w, "no", http.StatusProxyAuthRequired)
			return
		}
		through.Add(1)
		if strings.HasSuffix(r.URL.Path, ".m3u8") {
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:1\n#EXTINF:1,\nseg.ts\n")
			return
		}
		gen.ServeHTTP(w, r)
	}))
	defer proxy.Close()
	r := NewReader()
	p := strings.Replace(proxy.URL, "http://", "http://u:p@", 1)
	for _, u := range []string{"http://provider.test/a.ts", "http://provider.test/a.m3u8"} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var got atomic.Int64
		err := r.Run(ctx, Spec{URL: u, Proxy: p}, func() time.Duration { return 3 * time.Second }, func(b []byte) {
			if got.Add(int64(len(b))) > 50_000 {
				cancel()
			}
			PutBatch(b)
		})
		cancel()
		if got.Load() <= 50_000 {
			t.Fatalf("%s: %d bytes, %v", u, got.Load(), err)
		}
	}
	if through.Load() < 3 {
		t.Fatalf("%d requests through the proxy", through.Load())
	}
	err := (Spec{URL: "http://a/b.ts", Proxy: "socks5://user:secret@h:1"}).Validate()
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("a bad proxy: %v", err)
	}
}
