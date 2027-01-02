package xtream

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

// TestGuideBehindCloudflare: a guide that cannot begin within Cloudflare's
// time limit does not end as its error 524: the player behind Cloudflare is
// asked to come back before the limit, the guide goes on being made, and the
// next request gets it. Running out of that wait is not logged as a failed
// guide; a guide that hits its own time limit is.
func TestGuideBehindCloudflare(t *testing.T) {
	r := newXMLTVRig(t)
	one := r.channel("one", 0)
	r.show(one, "One-now", time.Now())
	clientip.SetEdgeNetworks([]netip.Prefix{netip.MustParsePrefix("104.16.0.0/13")})
	t.Cleanup(func() { clientip.SetEdgeNetworks(nil) })
	defer func(d time.Duration) { edgeWait = d }(edgeWait)
	edgeWait = 50 * time.Millisecond
	if httpx.EdgeWait != 90*time.Second {
		t.Fatalf("the wait behind Cloudflare is %s; the texts and the manual say 90 seconds", httpx.EdgeWait)
	}
	var logged bytes.Buffer
	r.h.log = i18n.NewLogger(r.h.b, "en", slog.New(slog.NewTextHandler(&logged, nil)))
	for range guideRenders { // every place is taken: the guide cannot begin
		r.h.guides.slots <- struct{}{}
	}
	u := r.line("a", one)
	ask := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "http://panel.example.com/xmltv.php", nil)
		req.RemoteAddr = "104.16.0.9:40000"
		req.Header.Set("CF-Connecting-IP", "203.0.113.8")
		w := httptest.NewRecorder()
		r.h.xmltvFor(w, req, u)
		return w
	}
	// a guide that hits its own time limit, with time left behind
	// Cloudflare: the player is asked to come back and the failure is logged
	limit := guideRenderTime
	defer func() { guideRenderTime = limit }()
	guideRenderTime, edgeWait = 30*time.Millisecond, 10*time.Second
	if w := ask(); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("a guide over its own limit: %d", w.Code)
	}
	if !strings.Contains(logged.String(), "guide") {
		t.Fatalf("a guide that hit its own limit is not logged: %q", logged.String())
	}
	logged.Reset()
	guideRenderTime, edgeWait = limit, 50*time.Millisecond
	start := time.Now()
	if w := ask(); w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" || time.Since(start) > guideWait/2 {
		t.Fatalf("behind Cloudflare: %d %v after %s", w.Code, w.Header(), time.Since(start))
	}
	if logged.Len() > 0 {
		t.Fatalf("the wait running out is logged as a failure: %s", logged.String())
	}
	for range guideRenders {
		<-r.h.guides.slots
	}
	edgeWait = 10 * time.Second // time enough for a busy computer to make the guide
	if w := ask(); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "One-now") {
		t.Fatalf("coming back: %d", w.Code)
	}
}
