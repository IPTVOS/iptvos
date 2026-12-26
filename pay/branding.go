package main

import (
	"bytes"
	"net/http"
	"net/url"
	"strings"
)

const (
	brandPay     = "11pay"
	brandCustom  = "custom"
	brandBitcart = "bitcart"
)

// Use only an operator-configured origin. Incoming requests can contain
// untrusted Host and forwarding headers and stores outlive the request.
func validBrandOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != "" && len(raw) < 1900 && raw == "https://"+u.Host
}

func (s *server) brandOrigin() string {
	if s.cfg.PublicOrigin != "" {
		return s.cfg.PublicOrigin
	}
	if s.console != nil && validBrandOrigin(s.console.Origin) {
		return s.console.Origin
	}
	return ""
}

func (s *server) logoURL(dark bool) string {
	origin := s.brandOrigin()
	if origin == "" {
		return ""
	}
	if dark {
		return origin + "/console/brand/11pay-dark.svg"
	}
	return origin + "/console/brand/11pay.svg"
}

// Never expose the console's file server or fetch merchant-supplied URLs.
func mountBrand(m *http.ServeMux) {
	logo, err := web.ReadFile("console/logo.svg")
	if err != nil {
		panic(err)
	}
	for path, artwork := range map[string][]byte{
		"/console/brand/11pay.svg":      logo,
		"/console/brand/11pay-dark.svg": bytes.ReplaceAll(logo, []byte("#2257DF"), []byte("#96B6FF")),
	} {
		m.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "image/svg+xml")
			w.Header().Set("Cache-Control", "public, max-age=3600")
			w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Robots-Tag", "noindex")
			_, _ = w.Write(artwork)
		})
	}
}

// An omitted brand is an older console request. Keep the legacy behavior
// for its logo field without clearing a newly provisioned default.
func (s *server) resolveLogo(brand, link string, dark bool, prev merchantSettings) (string, string, error) {
	if brand == "" {
		switch {
		case link != "":
			brand = brandCustom
		case prev.Brand == brandPay:
			brand = brandPay
		default:
			brand = brandBitcart
		}
	}
	switch brand {
	case brandPay:
		if u := s.logoURL(dark); u != "" && link == "" {
			return brand, u, nil
		}
	case brandCustom:
		if webURL(link) && strings.HasPrefix(link, "https://") {
			return brand, link, nil
		}
	case brandBitcart:
		if link == "" {
			return brand, "", nil
		}
	}
	return "", "", bad("branding", "Choose a checkout logo or enter a valid HTTPS image URL.")
}
