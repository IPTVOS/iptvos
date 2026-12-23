package hqlink

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// IPTV OS EPG (K-229 / plan 22 WP5, K-232). The guide client is part of the
// open panel (internal/epg); what it needs from IPTV OS is the address of the
// guide files, signed for this panel and short-lived (6 hours, never past the
// module's end). The panel asks for it only while its entitlement document
// lists the module "epg" – the 14-day trial or a paid subscription – so a
// panel without it, or an unlinked one, sends nothing for it.

// ModuleEPG is IPTV OS EPG's module key.
const ModuleEPG = "epg"

// EPGAddress is IPTV OS's answer: the base of this panel's guide files and
// the signature every file is fetched with until ExpiresAt.
type EPGAddress struct {
	Base      string    `json:"base"` // https://epg.iptv-os.com/p/l-<panel ID>
	Exp       int64     `json:"exp"`
	Sig       string    `json:"sig"`
	ExpiresAt time.Time `json:"expires_at"`
	Until     time.Time `json:"until"` // the module's end
	Trial     bool      `json:"trial"`
}

var (
	// ErrNoEPG: the panel runs no IPTV OS EPG now (its document lists none, or
	// IPTV OS says the subscription or trial ended or moved to another panel).
	ErrNoEPG = errors.New("hqlink: no IPTV OS EPG subscription or trial on this panel")
	// ErrEPGOff: IPTV OS has no EPG set up (no signing key on its side).
	ErrEPGOff = errors.New("hqlink: IPTV OS EPG is not available")
	// errBadAddress: an answer that is no address of IPTV OS EPG.
	errBadAddress = errors.New("hqlink: IPTV OS sent no usable EPG address")
)

// EPGSource asks IPTV OS for the signed address of the guide files. Without the
// module in the document, or unlinked, it sends nothing.
func (s *Service) EPGSource(ctx context.Context) (*EPGAddress, error) {
	if _, ok := s.Module(ModuleEPG); !ok {
		return nil, ErrNoEPG
	}
	s.mu.Lock()
	tok := s.token()
	s.mu.Unlock()
	if tok == "" {
		return nil, ErrNotLinked
	}
	var out EPGAddress
	err := s.call(ctx, "/api/panel/v1/epg/source", tok, map[string]any{}, &out)
	var ae *apiError
	switch {
	case errors.As(err, &ae) && ae.Status == http.StatusUnauthorized: // unlinked on the site: as at the report
		s.mu.Lock()
		if s.token() == tok {
			s.forget()
			s.lastErr = "unlinked_remote"
		}
		s.mu.Unlock()
		return nil, ErrNotLinked
	case errors.As(err, &ae) && ae.Code == "epg_not_entitled":
		return nil, ErrNoEPG
	case errors.As(err, &ae) && ae.Code == "epg_off":
		return nil, ErrEPGOff
	case err != nil:
		return nil, err
	}
	if !s.goodEPGBase(out.Base) || out.Sig == "" || out.Exp <= 0 {
		return nil, errBadAddress
	}
	return &out, nil
}

// goodEPGBase: an address of the guide files over TLS – plain http only when
// this panel talks to a development HQ over http (HQ_ALLOW_HTTP) – without
// credentials, query or fragment.
func (s *Service) goodEPGBase(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && strings.HasPrefix(s.hq, "http://"))
}
