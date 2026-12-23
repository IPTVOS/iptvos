package adminauth

import (
	"context"
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Public sign-up: whoever registers with the operator becomes a top-level
// reseller in the group of the settings (register_group_id, default Master
// Reseller; no credits yet); the accounts below are created by the resellers.
// When e-mail is configured the address must be confirmed before sign-in.

const verifyTTL = 48 * time.Hour

func verifyKey(token string) string { return "verify:" + secure.HashToken(token) }

func (s *Service) registrationEnabled(ctx context.Context) bool {
	v, err := s.st.Setting(ctx, "registration_enabled", "true")
	return err == nil && v == "true"
}

// validDNS accepts a base URL like http://tv.example.com or https://tv.example.com:8443.
func validDNS(d string) bool {
	u, err := url.Parse(d)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && domains.ValidHost(strings.ToLower(u.Hostname())) && u.Fragment == "" && !u.ForceQuery &&
		(u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.User == nil
}

// dnsTaken reports whether the host of dns belongs to another account (self
// excluded) or to the panel itself: a reseller must not take over another
// one's domain (its brand and support contact would show there).
func (s *Service) dnsTaken(ctx context.Context, dns string, self int64) (bool, error) {
	host := dnsHost(dns)
	if host == "" {
		return false, nil
	}
	if host == dnsHost(s.cfg.PublicURL) || (s.set != nil && host == dnsHost(s.set.Get().PanelURL)) {
		return true, nil
	}
	reserved, err := s.st.ListDomains(ctx)
	if err != nil {
		return false, err
	}
	for _, d := range reserved {
		if domains.HostOnly(d.Host) == host && (d.OwnerID == nil || *d.OwnerID != self || d.HasRole("panel") || d.StorefrontID != nil) {
			return true, nil
		}
	}
	all, err := s.st.ListAdmins(ctx, nil)
	if err != nil {
		return false, err
	}
	for _, a := range all {
		if a.ID != self && dnsHost(a.DNS) == host {
			return true, nil
		}
	}
	return false, nil
}

func dnsHost(d string) string {
	u, err := url.Parse(d)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

func (s *Service) register(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !s.registrationEnabled(ctx) {
		s.fail(w, r, http.StatusForbidden, "error.registration_closed")
		return
	}
	if s.limited(ctx, "register:"+clientip.RateKey(httpx.ClientIP(r)), 5, time.Hour) {
		s.fail(w, r, http.StatusTooManyRequests, "error.too_many_attempts")
		return
	}
	var in struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Company  string `json:"company"`
		Access   string `json:"access"` // resellers register only on the reseller panel
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	if s.panelKind(in.Access) != "reseller" {
		s.fail(w, r, http.StatusNotFound, "error.not_found")
		return
	}
	if in.Password == "" {
		s.fail(w, r, http.StatusBadRequest, "error.password_too_short")
		return
	}
	needVerify := s.mail.Enabled()
	// a top-level reseller in the group the settings name (default Master Reseller)
	preferred := 0
	if s.set != nil {
		preferred = s.set.Get().RegisterGroupID
	}
	group, err := s.st.DefaultResellerGroup(r.Context(), preferred)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	a, ok := s.createAdmin(w, r, accountInput{
		Username: in.Username, Email: in.Email, Password: in.Password, Role: store.RoleReseller,
		GroupID: &group.ID, Company: in.Company, Verified: !needVerify,
	})
	if !ok {
		return
	}
	s.log.Info("log.reseller_registered", "user", a.Username, "ip", httpx.ClientIP(r))
	sent := false
	if needVerify {
		if err := s.sendVerification(r, a); err != nil {
			s.log.Error("log.mail_failed", "to", a.Email, "error", err.Error())
		} else {
			sent = true
		}
	}
	httpx.JSON(w, http.StatusCreated, map[string]bool{"verification_required": needVerify, "verification_sent": sent})
}

func (s *Service) sendVerification(r *http.Request, a *store.Admin) error {
	base := s.baseURL(r, a)
	if base == "" {
		return errNoLinkBase
	}
	token := secure.RandomToken(32)
	if err := s.c.KVSet(r.Context(), verifyKey(token), strconv.FormatInt(a.ID, 10), verifyTTL); err != nil {
		return err
	}
	link := base + s.panelPath(a.Role) + "/verify?token=" + token
	return s.mail.Send(r.Context(), s.simpleMail(a, "email.verify_", link, verifyTTL))
}

func (s *Service) verifyEmail(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	v, ok, err := s.c.KVTake(r.Context(), verifyKey(in.Token))
	if err != nil || !ok {
		s.fail(w, r, http.StatusBadRequest, "error.verify_invalid")
		return
	}
	id, _ := strconv.ParseInt(v, 10, 64)
	yes := true
	a, err := s.st.UpdateAdmin(r.Context(), id, store.AdminPatch{EmailVerified: &yes})
	if err != nil {
		s.fail(w, r, http.StatusBadRequest, "error.verify_invalid")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"username": a.Username})
}

// resendVerification answers the same way whether or not the account exists.
func (s *Service) resendVerification(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		Login string `json:"login"`
	}
	if !decode(w, r, &in) || strings.TrimSpace(in.Login) == "" {
		s.fail(w, r, http.StatusBadRequest, "error.missing_credentials")
		return
	}
	if s.limited(ctx, "verify-resend:"+clientip.RateKey(httpx.ClientIP(r)), 5, time.Hour) {
		s.fail(w, r, http.StatusTooManyRequests, "error.too_many_attempts")
		return
	}
	if a, err := s.st.AdminByLogin(ctx, in.Login); err == nil && !a.EmailVerified && !a.Disabled && s.mail.Enabled() {
		if err := s.sendVerification(r, a); err != nil {
			s.log.Error("log.mail_failed", "to", a.Email, "error", err.Error())
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) myCredits(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	log, err := s.st.CreditLog(r.Context(), p.Admin.ID, 200)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"credits": p.Admin.Credits, "log": log})
}

// simpleMail renders a one-button e-mail (prefix: email.verify_ …).
func (s *Service) simpleMail(a *store.Admin, prefix, link string, ttl time.Duration) mailer.Message {
	return s.renderMail(a, prefix, link, ttl, nil)
}

// dnsConflict answers a failed dnsTaken check.
func (s *Service) dnsConflict(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.fail(w, r, http.StatusConflict, "error.dns_taken")
}
