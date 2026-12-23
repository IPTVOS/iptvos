package streamlink

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestFailureReason: the agents' source failures in the panel's words.
func TestFailureReason(t *testing.T) {
	for msg, want := range map[string]string{
		"transient: status 401": store.StartProviderAuth,
		"transient: status 403": store.StartProviderForbidden,
		"transient: status 429": store.StartProviderRateLimit,
		"dead: status 404":      store.StartSourceGone,
		"dead: status 410":      store.StartSourceGone,
		"transient: status 400": store.StartSourceHTTP,
		"transient: status 502": store.StartSourceServerError,
		"stall":                 store.StartSourceTimeout,
		"transient: dial tcp 192.0.2.1:80: i/o timeout":                                         store.StartSourceTimeout,
		`transient: Get "http://p.example": dial tcp 192.0.2.1:80: connect: connection refused`: store.StartSourceRefused,
		"transient: dial tcp: lookup p.example: no such host":                                   store.StartSourceDNS,
		"dead: rtsp: no supported track (H.264, H.265, AAC, MPEG-1 audio, AC-3 or MPEG-TS)":     store.StartDemuxFailed,
		"transient: unexpected EOF":                                                             store.StartIngestFailed,
		"":                                                                                      store.StartIngestFailed,
	} {
		if got := failureReason(msg); got != want {
			t.Errorf("%q: %s, want %s", msg, got, want)
		}
	}
}
