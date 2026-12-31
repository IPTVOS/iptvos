package adminauth

import (
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Recovery on the panel's server (#186: `iptvos admin password|unlock`):
// the host command calls these with the panel's ADMIN_TOKEN; the owner may
// too. The panel has no "must change the password" mark, so a new password
// is simply set: it is shown once, every session and API key of the
// account ends.
//
//	POST /api/admin/accounts/{id}/password   a new random password {password}
//	POST /api/admin/accounts/{id}/unlock     the sign-in limit of the account counts from zero
//	POST /api/admin/login-limits/unlock      {ip}: the sign-in limit of an address counts from zero

func (s *Service) registerRecovery(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/accounts/{id}/password", s.ProtectAny(s.newPassword))
	mux.HandleFunc("POST /api/admin/accounts/{id}/unlock", s.ProtectAny(s.unlockAccount))
	mux.HandleFunc("POST /api/admin/login-limits/unlock", s.ProtectAny(s.unlockAddress))
}

// ownerOrKey: the host's ADMIN_TOKEN or the owner.
func ownerOrKey(r *http.Request) bool {
	p := PrincipalFrom(r.Context())
	return p != nil && (p.APIKey || p.Role == "owner")
}

// newPasswordLen: 18 random bytes, 24 characters (bcrypt's limit is 72).
const newPasswordLen = 18

func (s *Service) newPassword(w http.ResponseWriter, r *http.Request) {
	if !ownerOrKey(r) {
		s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
		return
	}
	a, ok := s.target(w, r, false)
	if !ok || s.refuseSelf(w, r, a) {
		return
	}
	pw := secure.RandomToken(newPasswordLen)
	h, err := hash(pw)
	if err == nil {
		err = s.st.SetAdminPassword(r.Context(), a.ID, h)
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.RevokeSessions(r.Context(), a.ID, "")
	_ = s.st.DeleteAPIKeysOf(r.Context(), a.ID)
	s.clearAccountLimit(r, a)
	s.log.Info("log.admin_password_set", "user", a.Username, "by", s.PrincipalName(r))
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, map[string]string{"username": a.Username, "password": pw})
}

func (s *Service) unlockAccount(w http.ResponseWriter, r *http.Request) {
	if !ownerOrKey(r) {
		s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
		return
	}
	a, ok := s.target(w, r, false)
	if !ok {
		return
	}
	s.clearAccountLimit(r, a)
	s.log.Info("log.admin_unlocked", "user", a.Username, "by", s.PrincipalName(r))
	w.WriteHeader(http.StatusNoContent)
}

// clearAccountLimit: the failed sign-ins counted against the account (by
// what was typed: its name or its e-mail address) and its wrong codes.
func (s *Service) clearAccountLimit(r *http.Request, a *store.Admin) {
	s.resetLimit(r.Context(), "mfa:"+strconv.FormatInt(a.ID, 10))
	for _, n := range []string{a.Username, a.Email} {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			s.resetLimit(r.Context(), "login:acct:"+n)
		}
	}
}

func (s *Service) unlockAddress(w http.ResponseWriter, r *http.Request) {
	if !ownerOrKey(r) {
		s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
		return
	}
	var in struct {
		IP string `json:"ip"`
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(in.IP))
	if err != nil {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "ip")
		return
	}
	s.resetLimit(r.Context(), "login:ip:"+clientip.RateKey(ip.String()))
	s.log.Info("log.admin_ip_unlocked", "ip", ip.String(), "by", s.PrincipalName(r))
	w.WriteHeader(http.StatusNoContent)
}
