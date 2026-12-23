package streamlink

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// fetchTS opens u (following redirects), checks it streams MPEG-TS and
// closes it; it returns the status.
func fetchTS(t *testing.T, u string, hdr ...string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s: %v", u, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode
	}
	if resp.Header.Get("Content-Type") != "video/mp2t" {
		t.Fatalf("%s: %s", u, resp.Header.Get("Content-Type"))
	}
	b := make([]byte, 188*20)
	if _, err := io.ReadFull(resp.Body, b); err != nil || b[0] != 0x47 {
		t.Fatalf("%s: no MPEG-TS: %v", u, err)
	}
	return resp.StatusCode
}

// TestProxyServers (#191): Main, a stream server and two proxy servers. A
// viewer is sent to the first proxy's address with /x/<server>, plays
// through it, and the token bound to its address passes on the stream
// server (the address travels inside the proxy's mutual-TLS link); a direct
// request with a forged header is refused; a proxy that goes away is
// skipped (the next one), with none left the server takes no viewer unless
// the operator allows direct viewers; proxies for a country.
func TestProxyServers(t *testing.T) {
	r := newRig(t, func(o *Options) { o.Country, o.PortEvery = testCountry, time.Hour })
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	slug := fmt.Sprintf("proxy-%d", time.Now().UnixNano()%1e9)
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`,
		slug, src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })

	lb := r.addServer("stream")
	pa := r.addServerAs("proxy-a", RoleProxy)
	pb := r.addServerAs("proxy-b", RoleProxy)
	waitUntil(t, "all connected", 10*time.Second, func() bool {
		s := r.servers()
		return s[lb.id].Connected && s[pa.id].Connected && s[pb.id].Connected && s[pa.id].Protocol >= ProxyProtocol
	})
	// a proxy carries no channels
	waitUntil(t, "the channel on the stream server", 10*time.Second, func() bool {
		for _, c := range lb.a.Status().Channels {
			if c.ID == fmt.Sprintf("c%d", ch) {
				return true
			}
		}
		return false
	})
	for _, c := range pa.a.Status().Channels {
		if c.ID == fmt.Sprintf("c%d", ch) {
			t.Fatal("a proxy server got the channel")
		}
	}

	path := fmt.Sprintf("/api/admin/engine/servers/%d/proxies", lb.id)
	for _, bad := range []map[string]any{
		{"direct": false, "proxies": []map[string]any{{"proxy_id": lb.id}}},                             // itself
		{"direct": false, "proxies": []map[string]any{{"proxy_id": 999999}}},                            // unknown
		{"direct": false, "proxies": []map[string]any{{"proxy_id": pa.id, "countries": []string{"x"}}}}, // a bad country
		{"proxies": []map[string]any{{"proxy_id": pa.id}}},                                              // direct missing
	} {
		if c := r.call("PUT", path, bad, nil); c != http.StatusBadRequest {
			t.Fatalf("%v: %d", bad, c)
		}
	}
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/proxies", pa.id),
		map[string]any{"direct": true, "proxies": []map[string]any{{"proxy_id": pb.id}}}, nil); c != http.StatusBadRequest {
		t.Fatalf("a proxy behind a proxy: %d", c)
	}
	var pv ProxiesView
	if c := r.call("PUT", path, map[string]any{"direct": false, "proxies": []map[string]any{{"proxy_id": pa.id}, {"proxy_id": pb.id}}}, &pv); c != http.StatusOK ||
		len(pv.Proxies) != 2 || pv.Direct {
		t.Fatalf("set proxies: %d %+v", c, pv)
	}

	u := r.line(fmt.Sprintf("px%d", time.Now().UnixNano()%1e6), "pw-proxy", 0)
	via := func(ip string) (string, string) {
		t.Helper()
		var loc string
		waitUntil(t, "a redirect", 10*time.Second, func() bool {
			code, l := r.panelPlay(u.Username, "pw-proxy", ch, ip)
			loc = l
			return code == http.StatusFound
		})
		pu, _ := url.Parse(loc)
		return pu.Host, loc
	}
	// through the first proxy, from ::1: the stream server sees the proxy
	// at 127.0.0.1, only the passed address lets the token in
	waitUntil(t, "the proxy's address in the redirect", 10*time.Second, func() bool {
		h, _ := via("::1")
		return h == pa.v4
	})
	_, loc := via("::1")
	if !strings.Contains(loc, fmt.Sprintf("/x/%d/live/%d.ts?t=", lb.id, ch)) {
		t.Fatalf("redirect: %q", loc)
	}
	if c := fetchTS(t, strings.Replace(loc, pa.v4, pa.v6, 1)); c != http.StatusOK {
		t.Fatalf("through the proxy: %d", c)
	}
	waitUntil(t, "the viewer's address on the stream server", 5*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		for _, s := range r.e.live[lb.id].rep.Sessions {
			if s.IP == "::1" {
				return true
			}
		}
		return false
	})
	// a direct request with a forged header: refused
	_, loc = via("192.0.2.77")
	direct := "http://" + lb.v4 + loc[strings.Index(loc, "/live/"):]
	if c := fetchTS(t, direct, uplink.ViewerHeader, "192.0.2.77"); c != http.StatusForbidden {
		t.Fatalf("a forged header: %d", c)
	}
	// the proxy's traffic on its server page
	waitUntil(t, "the proxy's report", 5*time.Second, func() bool {
		v, err := r.e.Server(r.ctx, pa.id)
		return err == nil && v.Detail.ProxyTraffic != nil && v.Detail.ProxyTraffic.Forwarded >= 1 && len(v.Detail.Fronts) == 1 &&
			v.Detail.Fronts[0].ID == lb.id
	})

	// the first proxy away: the next one
	pa.kill()
	waitUntil(t, "the second proxy in the redirect", 10*time.Second, func() bool {
		h, _ := via("127.0.0.1")
		return h == pb.v4
	})
	_, loc = via("127.0.0.1")
	if c := fetchTS(t, loc); c != http.StatusOK {
		t.Fatalf("through the second proxy: %d", c)
	}
	// both away: no viewer while direct viewers are not allowed …
	pb.kill()
	waitUntil(t, "no server for the viewer", 10*time.Second, func() bool {
		code, _ := r.panelPlay(u.Username, "pw-proxy", ch, "127.0.0.1")
		return code == http.StatusServiceUnavailable
	})
	// … and directly once they are
	if c := r.call("PUT", path, map[string]any{"direct": true, "proxies": []map[string]any{{"proxy_id": pa.id}, {"proxy_id": pb.id}}}, nil); c != http.StatusOK {
		t.Fatalf("allow direct: %d", c)
	}
	if h, loc := via("127.0.0.1"); h != lb.v4 || fetchTS(t, loc) != http.StatusOK {
		t.Fatalf("direct: %s", h)
	}

	// a proxy for one country: Germany goes through it, the rest directly
	pb.restart()
	if c := r.call("PUT", path, map[string]any{"direct": true, "proxies": []map[string]any{{"proxy_id": pb.id, "countries": []string{"de"}}}}, nil); c != http.StatusOK {
		t.Fatalf("country proxy: %d", c)
	}
	waitUntil(t, "a German viewer through the proxy", 10*time.Second, func() bool {
		h, _ := via("192.0.2.10")
		return h == pb.v4
	})
	if h, _ := via("198.51.100.1"); h != lb.v4 {
		t.Fatalf("a viewer no proxy is meant for: %s", h)
	}
}
