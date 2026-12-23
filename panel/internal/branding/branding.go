// Package branding is the white label of resellers: a reseller with its own
// domain (its DNS) gets its name, logo and colour on the customer area, web
// player, set-top box portal and reseller panel opened under that domain.
//
// It also answers Caddy's on-demand TLS check, so a reseller domain pointed
// at the server gets an HTTPS certificate automatically.
package branding

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	_ "image/jpeg" // decoders for uploaded logos
	_ "image/png"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Brand is what pages under a reseller domain show.
type Brand struct {
	AccountID int64  `json:"-"`
	Name      string `json:"name"`
	Logo      string `json:"logo,omitempty"`
	Color     string `json:"color,omitempty"`
	Support   string `json:"support,omitempty"`
	Operator  bool   `json:"operator,omitempty"` // the panel's own name (Settings › General), not a reseller's
}

type Service struct {
	st        *store.Store
	dir       string // DATA_DIR/brand: uploaded logos
	publicURL string

	// front gives the brand of a storefront's own host (nil = not one).
	front func(r *http.Request) *Brand
	// extra reports further own domains that get a certificate (the shop's).
	extra func(host string) bool
	// operator is the panel's server name and logo ("IPTVOS" and no logo = not branded).
	operator func() (name, logo string)

	mu     sync.Mutex
	hosts  map[string]Brand // lower-case host without port
	loaded time.Time
}

func New(st *store.Store, dataDir, publicURL string) *Service {
	return &Service{st: st, dir: filepath.Join(dataDir, "brand"), publicURL: publicURL}
}

// SetOperator brands pages outside reseller domains with the panel's own
// name and logo (Settings › General) once they differ from IPTVOS.
func (s *Service) SetOperator(f func() (name, logo string)) { s.operator = f }

// SetExtraDomains adds own domains of the panel (the shop's) to the TLS check.
func (s *Service) SetExtraDomains(f func(host string) bool) { s.extra = f }

// Invalidate reloads the domains on the next lookup (a reseller changed).
// A nil service (a panel set up without branding, as in tests) has nothing to reload.
func (s *Service) Invalidate() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.loaded = time.Time{}
	s.mu.Unlock()
}

func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

func (s *Service) table(ctx context.Context) map[string]Brand {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hosts != nil && time.Since(s.loaded) < time.Minute {
		return s.hosts
	}
	list, err := s.st.BrandedResellers(ctx)
	if err != nil {
		if s.hosts == nil {
			return map[string]Brand{}
		}
		return s.hosts
	}
	domains, err := s.st.ListDomains(ctx)
	if err != nil {
		return map[string]Brand{}
	}
	reserved := map[string]bool{}
	if u, err := url.Parse(s.publicURL); err == nil {
		reserved[hostOnly(u.Host)] = true
	}
	for _, d := range domains {
		reserved[hostOnly(d.Host)] = true
	}
	m := make(map[string]Brand, len(list))
	for _, b := range list {
		u, err := url.Parse(b.DNS)
		if err != nil || u.Host == "" {
			continue
		}
		host := hostOnly(u.Host)
		if reserved[host] {
			continue
		}
		if _, duplicate := m[host]; duplicate {
			delete(m, host)
			reserved[host] = true
			continue
		}
		m[host] = Brand{AccountID: b.AccountID, Name: b.Name, Logo: b.Logo, Color: b.Color, Support: b.Support}
	}
	s.hosts, s.loaded = m, time.Now()
	return m
}

// Owner returns the reseller whose domain host is (false: not a reseller domain).
func (s *Service) Owner(ctx context.Context, host string) (int64, bool) {
	if s == nil {
		return 0, false
	}
	b, ok := s.table(ctx)[hostOnly(host)]
	return b.AccountID, ok
}

// ForHost returns the brand of a reseller domain (nil for the operator's
// own addresses and resellers without a brand name).
func (s *Service) ForHost(ctx context.Context, host string) *Brand {
	if s == nil {
		return nil
	}
	b, ok := s.table(ctx)[hostOnly(host)]
	if !ok || b.Name == "" {
		return nil
	}
	return &b
}

// Domain reports whether host is a reseller domain (branded or not).
func (s *Service) Domain(ctx context.Context, host string) bool {
	if s == nil {
		return false
	}
	_, ok := s.table(ctx)[hostOnly(host)]
	return ok
}

// ---- endpoints -----------------------------------------------------------------------------

// Register mounts the public endpoints:
//
//	GET /api/brand              brand of the requested domain ({} = operator)
//	GET /api/tls/allowed?domain= Caddy on-demand TLS: 200 for reseller domains and the panel's own
//	GET /brand/{file}           uploaded logos
//
// SetStorefront: under a storefront's own domain the pages show that
// storefront's name, logo and colour.
func (s *Service) SetStorefront(f func(r *http.Request) *Brand) { s.front = f }

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/brand", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache")
		// A storefront's own host: its name, logo and colour.
		if s.front != nil {
			if b := s.front(r); b != nil {
				_ = json.NewEncoder(w).Encode(b)
				return
			}
		}
		b := s.ForHost(r.Context(), r.Host)
		if b == nil && s.operator != nil && !s.Domain(r.Context(), r.Host) {
			n, logo := s.operator()
			if n = strings.TrimSpace(n); n == "" {
				n = "IPTVOS"
			}
			if !strings.EqualFold(n, "IPTVOS") || logo != "" {
				b = &Brand{Name: n, Logo: logo, Operator: true}
			}
		}
		if b == nil {
			_, _ = w.Write([]byte("{}"))
			return
		}
		_ = json.NewEncoder(w).Encode(b)
	})
	mux.HandleFunc("GET /api/tls/allowed", func(w http.ResponseWriter, r *http.Request) {
		// Caddy asks directly from the host (through Docker's port mapping:
		// a private address, no X-Forwarded-For); nobody else needs the answer.
		if ip := net.ParseIP(remoteHost(r.RemoteAddr)); ip == nil || !(ip.IsLoopback() || ip.IsPrivate()) || r.Header.Get("X-Forwarded-For") != "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		d := hostOnly(r.URL.Query().Get("domain"))
		if pu, err := url.Parse(s.publicURL); err == nil && pu.Host != "" && hostOnly(pu.Host) == d {
			w.WriteHeader(http.StatusOK)
			return
		}
		if s.Domain(r.Context(), d) || (s.extra != nil && d != "" && s.extra(d)) {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("GET /brand/{file}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("file")
		if !logoRe.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFile(w, r, filepath.Join(s.dir, name))
	})
}

func remoteHost(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

var logoRe = regexp.MustCompile(`^[0-9]+-[0-9]+\.(png|jpg)$`)

// SaveLogo stores an uploaded PNG / JPEG logo (max 1 MB, max 2000 px) for
// account and returns its path (/brand/<file>).
func (s *Service) SaveLogo(accountID int64, data []byte) (string, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") {
		return "", ErrLogo
	}
	if cfg.Width < 16 || cfg.Height < 16 || cfg.Width > 2000 || cfg.Height > 2000 {
		return "", ErrLogo
	}
	ext := "png"
	if format == "jpeg" {
		ext = "jpg"
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return "", err
	}
	// Old logos of the account are replaced.
	if old, _ := filepath.Glob(filepath.Join(s.dir, strconv.FormatInt(accountID, 10)+"-*")); len(old) > 0 {
		for _, f := range old {
			_ = os.Remove(f)
		}
	}
	name := strconv.FormatInt(accountID, 10) + "-" + strconv.FormatInt(time.Now().Unix(), 10) + "." + ext
	if err := os.WriteFile(filepath.Join(s.dir, name), data, 0o644); err != nil {
		return "", err
	}
	return "/brand/" + name, nil
}

// ErrLogo: the upload is not a usable image.
var ErrLogo = errLogo{}

type errLogo struct{}

func (errLogo) Error() string { return "the logo must be a PNG or JPEG image (16-2000 px, max 1 MB)" }

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Validate checks branding input (nil fields are not changed).
func Validate(name, logo, color, support *string) string {
	switch {
	case name != nil && len([]rune(strings.TrimSpace(*name))) > 60:
		return "brand name: max 60 characters"
	case color != nil && *color != "" && !colorRe.MatchString(*color):
		return "brand colour must be #rrggbb"
	case support != nil && len([]rune(*support)) > 300:
		return "support text: max 300 characters"
	case logo != nil && *logo != "" && !strings.HasPrefix(*logo, "/brand/") && !strings.HasPrefix(*logo, "https://"):
		return "logo must be an uploaded file or an https URL"
	case logo != nil && len(*logo) > 500:
		return "logo URL too long"
	}
	return ""
}
