package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestUpdateStreamSourceHeadersRefused: a header the stream servers may not
// send is refused before anything is written.
func TestUpdateStreamSourceHeadersRefused(t *testing.T) {
	h := testHandler(t)
	for _, body := range []string{
		`{"source_headers":{"Host":"other.example.com"}}`,
		`{"source_headers":{"X-A":"a\r\nX-B: b"}}`,
		`{"source_headers":{"User-Agent":"x"}}`,
	} {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPatch, "/api/admin/streams/1", strings.NewReader(body))
		req.SetPathValue("id", "1")
		h.updateStream(rr, req)
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "source_headers") {
			t.Errorf("%s: %d %s", body, rr.Code, rr.Body.String())
		}
	}
}

// TestHLSMaxBandwidthRefused: a negative or absurd hls_max_bandwidth is
// refused on the main source and on the backups before anything is
// written (#92).
func TestHLSMaxBandwidthRefused(t *testing.T) {
	h := testHandler(t)
	for _, body := range []string{`{"source_hls_max_bandwidth":-1}`, `{"source_hls_max_bandwidth":2000000000000}`} {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPatch, "/api/admin/streams/1", strings.NewReader(body))
		req.SetPathValue("id", "1")
		h.updateStream(rr, req)
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "hls_max_bandwidth") {
			t.Errorf("%s: %d %s", body, rr.Code, rr.Body.String())
		}
	}
	if !validHLSMaxBandwidth(0) || !validHLSMaxBandwidth(5_000_000) || validHLSMaxBandwidth(-5) {
		t.Error("validHLSMaxBandwidth")
	}
}
