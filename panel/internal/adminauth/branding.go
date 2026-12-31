package adminauth

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/branding"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// SetBranding enables reseller branding (logo uploads, domain reloads).
func (s *Service) SetBranding(b *branding.Service) { s.brands = b }

func trimPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := strings.TrimSpace(*p)
	return &v
}

// myBrandLogo: a reseller uploads its logo (request body, PNG or JPEG).
func (s *Service) myBrandLogo(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	if p.Admin == nil || !store.IsResellerRole(p.Admin.Role) || !p.Admin.MayBrand() {
		s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
		return
	}
	s.saveBrandLogo(w, r, p.Admin)
}

// accountBrandLogo: the team uploads a reseller's logo.
func (s *Service) accountBrandLogo(w http.ResponseWriter, r *http.Request) {
	a, ok := s.target(w, r, false)
	if !ok {
		return
	}
	if !PrincipalFrom(r.Context()).IsStaff() || !store.IsResellerRole(a.Role) || !a.MayBrand() {
		s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
		return
	}
	s.saveBrandLogo(w, r, a)
}

func (s *Service) saveBrandLogo(w http.ResponseWriter, r *http.Request, a *store.Admin) {
	if s.brands == nil {
		s.fail(w, r, http.StatusNotFound, "error.not_found")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		s.fail(w, r, http.StatusRequestEntityTooLarge, "error.bad_request", "detail", "max 1 MB")
		return
	}
	path, err := s.brands.SaveLogo(a.ID, data)
	if errors.Is(err, branding.ErrLogo) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", err.Error())
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	updated, err := s.st.UpdateAdmin(r.Context(), a.ID, store.AdminPatch{BrandLogo: &path})
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.brands.Invalidate()
	httpx.JSON(w, http.StatusOK, map[string]any{"admin": ownView(updated)})
}

// myBrand: the brand and domain the signed-in account shows, and where they
// come from (its own, or inherited from the account above).
func (s *Service) myBrand(w http.ResponseWriter, r *http.Request) {
	s.writeBrand(w, r, PrincipalFrom(r.Context()).Admin)
}

// accountBrand: the same for an account in view.
func (s *Service) accountBrand(w http.ResponseWriter, r *http.Request) {
	a, ok := s.target(w, r, true)
	if !ok {
		return
	}
	s.writeBrand(w, r, a)
}

func (s *Service) writeBrand(w http.ResponseWriter, r *http.Request, a *store.Admin) {
	b, err := s.st.EffectiveBrandOf(r.Context(), a.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, b)
}
