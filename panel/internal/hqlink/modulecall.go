package hqlink

import (
	"context"
	"errors"
	"net/http"
	"regexp"
)

// A paid module's own calls to IPTV OS (docs/modules.md, plan 22 WP6). A
// module that needs IPTV OS for its work (Apps: the app builds and the app
// document) calls ModuleCall; the panel adds its link token and sends the
// request to POST <HQ>/api/panel/v1/m/<key>/<path>. Nothing is sent while the
// panel is not linked or while its signed entitlement does not list the module
// – the same rule as IPTV OS EPG (epg.go): a panel without the module says
// nothing to IPTV OS about it.

// ModuleError is IPTV OS's refusal of a module call (its HTTP status and error code).
type ModuleError struct {
	Status int
	Code   string
}

func (e *ModuleError) Error() string { return "hqlink: module call refused: " + e.Code }

// ErrModuleOff: the entitlement does not list the module now (nothing was sent).
var ErrModuleOff = errors.New("hqlink: the module is not active on this panel")

var modulePathRe = regexp.MustCompile(`^[a-z0-9][a-z0-9/_-]{0,63}$`)

// ModuleCall sends body as JSON to IPTV OS for the module key and decodes the
// answer into out (nil: ignored). Errors: ErrNotLinked, ErrModuleOff, a
// *ModuleError for a refusal, or the network error.
func (s *Service) ModuleCall(ctx context.Context, key, path string, body, out any) error {
	if !keyOK(key) || !modulePathRe.MatchString(path) {
		return errors.New("hqlink: bad module call")
	}
	if _, ok := s.Module(key); !ok {
		return ErrModuleOff
	}
	s.mu.Lock()
	tok := s.token()
	s.mu.Unlock()
	if tok == "" {
		return ErrNotLinked
	}
	if body == nil {
		body = map[string]any{}
	}
	err := s.call(ctx, "/api/panel/v1/m/"+key+"/"+path, tok, body, out)
	var ae *apiError
	if errors.As(err, &ae) {
		// unlinked on the site (panelAuth's codes): as at the report; another 401 of a module leaves the link alone
		if ae.Status == http.StatusUnauthorized && (ae.Code == "unlinked" || ae.Code == "unauthorized") {
			s.mu.Lock()
			if s.token() == tok {
				s.forget()
				s.lastErr = "unlinked_remote"
			}
			s.mu.Unlock()
			return ErrNotLinked
		}
		return &ModuleError{Status: ae.Status, Code: ae.Code}
	}
	return err
}

// PanelID: this installation's ID ("" before the identity exists, i.e. before the first link).
func (s *Service) PanelID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.id == nil {
		return ""
	}
	return s.id.PanelID
}

var moduleKeyRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)

func keyOK(k string) bool { return moduleKeyRe.MatchString(k) }
