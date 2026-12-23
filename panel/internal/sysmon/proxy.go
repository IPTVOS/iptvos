package sysmon

import (
	"context"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"time"
)

// allowedDockerPath is the complete allowlist of Docker Engine API calls the
// monitor needs: list containers, one-shot stats and process list. Nothing
// that changes state, reads logs, exec's, or touches images/volumes.
var allowedDockerPath = regexp.MustCompile(`^(/v[0-9.]+)?/containers/(json|[a-zA-Z0-9]{12,64}/(stats|top))$`)

// ProxyHandler returns a read-only reverse proxy to the Docker socket. It is
// run as `iptv-core docker-proxy` in its own container (the only one that
// mounts docker.sock), so the API-facing core never holds root-equivalent access.
func ProxyHandler(socket string) http.Handler {
	target, _ := url.Parse("http://docker")
	rp := httputil.NewSingleHostReverseProxy(target)
	rp.Transport = &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		MaxIdleConns:    4,
		IdleConnTimeout: 30 * time.Second,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !allowedDockerPath.MatchString(r.URL.Path) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		r.Header.Del("Upgrade") // no hijacked/streaming connections
		rp.ServeHTTP(w, r)
	})
}
