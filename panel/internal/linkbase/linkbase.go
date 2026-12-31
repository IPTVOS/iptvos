// Package linkbase decides the address put into links of e-mails (password
// reset, invitation, verification). The request's Host header is chosen by
// the client: a reset requested with "Host: attacker.example" must not send
// the victim a link to the attacker. So without PUBLIC_URL a host is used only
// when the panel knows it (its domains, resellers' domains, localhost);
// otherwise the panel address learned from the owner's own sign-ins.
package linkbase

import (
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// Base returns the scheme and host for links ("" = none known: send no link).
// known reports domains of the panel (nil = none).
func Base(r *http.Request, publicURL, learned string, known func(host string) bool) string {
	if publicURL != "" {
		return publicURL
	}
	host := hostOnly(r.Host)
	if host != "" && (Loopback(host) || (known != nil && known(host))) {
		return httpx.Scheme(r) + "://" + r.Host
	}
	return learned
}

// Learn returns the address to remember from a sign-in of the owner ("" =
// nothing to remember: PUBLIC_URL is set, or the panel was opened locally).
func Learn(r *http.Request, publicURL string) string {
	if publicURL != "" || r.Host == "" || Loopback(hostOnly(r.Host)) {
		return ""
	}
	return httpx.Scheme(r) + "://" + r.Host
}

// Valid reports whether s is a bare http(s) origin ("https://panel.example.com:8443").
func Valid(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" &&
		(u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == "" && u.User == nil
}

// Loopback: localhost or a loopback address (development, SSH tunnels).
func Loopback(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.ToLower(strings.Trim(h, "[]"))
}
