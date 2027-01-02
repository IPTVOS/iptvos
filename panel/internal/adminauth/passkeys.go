package adminauth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/passkey"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Passkeys of the panel's accounts (internal/passkey): several per account,
// each with a name. A passkey opens the account without a password (on the
// panel it was added on), or stands in for the code after the password. Adding
// and removing one asks for the account's password; the first passkey of an
// account without recovery codes brings them.

type pkCeremony struct {
	Mode     string `json:"mode"` // register | signin | mfa
	AdminID  int64  `json:"admin_id"`
	MFAToken string `json:"mfa_token,omitempty"`
	Access   string `json:"access,omitempty"`
	Data     []byte `json:"data"`
}

func pkKey(tok string) string { return "passkey:" + secure.HashToken(tok) }

func (s *Service) rpName() string {
	if s.set != nil {
		if n := strings.TrimSpace(s.set.Get().ServerName); n != "" {
			return n
		}
	}
	return "IPTVOS"
}

func (s *Service) putCeremony(r *http.Request, c pkCeremony) (string, error) {
	tok := secure.RandomToken(24)
	b, _ := json.Marshal(c)
	return tok, s.c.KVSet(r.Context(), pkKey(tok), string(b), passkey.CeremonyTTL)
}

func (s *Service) takeCeremony(r *http.Request, tok string) (*pkCeremony, bool) {
	v, ok, err := s.c.KVTake(r.Context(), pkKey(tok))
	if err != nil || !ok {
		return nil, false
	}
	var c pkCeremony
	return &c, json.Unmarshal([]byte(v), &c) == nil
}

// passkeyUser: the account with its passkeys.
func (s *Service) passkeyUser(r *http.Request, a *store.Admin) (*passkey.User, error) {
	h, err := s.st.WebAuthnHandle(r.Context(), a.ID)
	if err != nil {
		return nil, err
	}
	u := &passkey.User{Handle: h, Name: a.Username, DisplayName: a.Username}
	list, err := s.st.Passkeys(r.Context(), a.ID)
	if err != nil {
		return nil, err
	}
	for _, p := range list {
		var c passkey.Credential
		if json.Unmarshal(p.Credential, &c) == nil {
			u.Credentials = append(u.Credentials, c)
		}
	}
	return u, nil
}

// secondFactor: the app's codes or a passkey – then the password alone is not enough.
func (s *Service) secondFactor(r *http.Request, a *store.Admin) (bool, error) {
	if a.TOTPEnabled {
		return true, nil
	}
	n, err := s.st.PasskeyCount(r.Context(), a.ID)
	return n > 0, err
}

func (s *Service) registerPasskeys(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/passkeys", s.protectSelf(s.selfOnly(func(w http.ResponseWriter, r *http.Request) {
		list, err := s.st.Passkeys(r.Context(), PrincipalFrom(r.Context()).Admin.ID)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, list)
	})))
	mux.HandleFunc("POST /api/auth/passkeys/register/begin", s.protectSelf(s.selfOnly(func(w http.ResponseWriter, r *http.Request) {
		p := PrincipalFrom(r.Context())
		var in struct {
			Password string `json:"password"`
		}
		if !decode(w, r, &in) {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
			return
		}
		if !s.checkPassword(w, r, p.Admin, in.Password) {
			return
		}
		u, err := s.passkeyUser(r, p.Admin)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		opts, data, err := passkey.BeginRegistration(r, s.rpName(), u)
		if err != nil {
			s.fail(w, r, http.StatusBadRequest, "error.passkey_failed", "detail", err.Error())
			return
		}
		tok, err := s.putCeremony(r, pkCeremony{Mode: "register", AdminID: p.Admin.ID, Data: data})
		if err != nil {
			s.internal(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"ceremony": tok, "options": opts})
	})))
	mux.HandleFunc("POST /api/auth/passkeys/register/finish", s.protectSelf(s.selfOnly(func(w http.ResponseWriter, r *http.Request) {
		p := PrincipalFrom(r.Context())
		var in struct {
			Ceremony   string          `json:"ceremony"`
			Name       string          `json:"name"`
			Credential json.RawMessage `json:"credential"`
		}
		if !decode(w, r, &in) {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request")
			return
		}
		c, ok := s.takeCeremony(r, in.Ceremony)
		if !ok || c.Mode != "register" || c.AdminID != p.Admin.ID {
			s.fail(w, r, http.StatusBadRequest, "error.passkey_expired")
			return
		}
		u, err := s.passkeyUser(r, p.Admin)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		cred, err := passkey.FinishRegistration(r, s.rpName(), u, c.Data, in.Credential)
		if err != nil {
			s.fail(w, r, http.StatusBadRequest, "error.passkey_failed", "detail", err.Error())
			return
		}
		name := strings.TrimSpace(in.Name)
		if name == "" || len([]rune(name)) > 60 {
			name = "Passkey"
		}
		rpID, _ := passkey.RP(r)
		b, _ := json.Marshal(cred)
		if err := s.st.AddPasskey(r.Context(), p.Admin.ID, name, rpID, base64.RawURLEncoding.EncodeToString(cred.ID), b); err != nil {
			s.failErr(w, r, err)
			return
		}
		out := map[string]any{}
		if len(p.Admin.RecoveryCodes) == 0 { // the first second factor: recovery codes come with it
			codes, hashes := secure.RecoveryCodes(10)
			if err := s.st.SetAdminTOTP(r.Context(), p.Admin.ID, p.Admin.TOTPSecret, p.Admin.TOTPEnabled, hashes); err == nil {
				out["recovery_codes"] = codes
			}
		}
		s.log.Info("log.admin_passkey_added", "user", p.Admin.Username, "name", name)
		s.AuditEvent(r, p.Admin, p.Admin.Username, "passkey_added", http.StatusCreated)
		httpx.JSON(w, http.StatusCreated, out)
	})))
	mux.HandleFunc("PATCH /api/auth/passkeys/{id}", s.protectSelf(s.selfOnly(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name string `json:"name"`
		}
		name := ""
		if decode(w, r, &in) {
			name = strings.TrimSpace(in.Name)
		}
		if name == "" || len([]rune(name)) > 60 {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "name")
			return
		}
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err := s.st.RenamePasskey(r.Context(), PrincipalFrom(r.Context()).Admin.ID, id, name); err != nil {
			s.failErr(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})))
	mux.HandleFunc("DELETE /api/auth/passkeys/{id}", s.protectSelf(s.selfOnly(func(w http.ResponseWriter, r *http.Request) {
		p := PrincipalFrom(r.Context())
		var in struct {
			Password string `json:"password"`
		}
		if !decode(w, r, &in) {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
			return
		}
		if !s.checkPassword(w, r, p.Admin, in.Password) {
			return
		}
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if !p.Admin.TOTPEnabled { // the last second factor of an account whose group requires one stays
			n, err := s.st.PasskeyCount(r.Context(), p.Admin.ID)
			if err != nil {
				s.internal(w, r, err)
				return
			}
			if n <= 1 {
				if rights, err := s.Rights(r.Context(), p); err != nil {
					s.internal(w, r, err)
					return
				} else if rights.Require2FA {
					s.fail(w, r, http.StatusConflict, "error.passkey_required_by_group")
					return
				}
			}
		}
		name, err := s.st.DeletePasskey(r.Context(), p.Admin.ID, id)
		if err != nil {
			s.failErr(w, r, err)
			return
		}
		if left, err := s.secondFactor(r, p.Admin); err == nil && !left { // no second factor left: the recovery codes go too
			_ = s.st.SetAdminTOTP(r.Context(), p.Admin.ID, nil, false, nil)
		}
		s.log.Info("log.admin_passkey_removed", "user", p.Admin.Username, "name", name)
		s.AuditEvent(r, p.Admin, p.Admin.Username, "passkey_removed", http.StatusNoContent)
		w.WriteHeader(http.StatusNoContent)
	})))
	// sign-in: without a password (signin) or as the step after it (mfa)
	mux.HandleFunc("POST /api/auth/passkeys/login/begin", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		var in struct {
			Mode     string `json:"mode"`
			MFAToken string `json:"mfa_token"`
			Access   string `json:"access"`
		}
		if !decode(w, r, &in) {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request")
			return
		}
		if s.limited(ctx, "passkey:ip:"+clientip.RateKey(httpx.ClientIP(r)), 30, 15*time.Minute) {
			s.fail(w, r, http.StatusTooManyRequests, "error.too_many_attempts")
			return
		}
		c := pkCeremony{Mode: in.Mode, Access: in.Access}
		var u *passkey.User
		switch in.Mode {
		case "signin":
			if s.panelKind(in.Access) == "" {
				s.fail(w, r, http.StatusNotFound, "error.not_found")
				return
			}
		case "mfa":
			v, ok, err := s.c.KVGet(ctx, "mfa:"+secure.HashToken(in.MFAToken))
			if err != nil || !ok {
				s.fail(w, r, http.StatusUnauthorized, "error.mfa_expired")
				return
			}
			c.AdminID, _ = strconv.ParseInt(v, 10, 64)
			c.MFAToken = in.MFAToken
			a, err := s.st.AdminByID(ctx, c.AdminID)
			if err != nil {
				s.fail(w, r, http.StatusUnauthorized, "error.mfa_expired")
				return
			}
			if u, err = s.passkeyUser(r, a); err != nil || len(u.Credentials) == 0 {
				s.fail(w, r, http.StatusBadRequest, "error.no_passkey")
				return
			}
		default:
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "mode")
			return
		}
		opts, data, err := passkey.BeginLogin(r, s.rpName(), u)
		if err != nil {
			s.fail(w, r, http.StatusBadRequest, "error.passkey_failed", "detail", err.Error())
			return
		}
		c.Data = data
		tok, err := s.putCeremony(r, c)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"ceremony": tok, "options": opts})
	})
	mux.HandleFunc("POST /api/auth/passkeys/login/finish", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		var in struct {
			Ceremony   string          `json:"ceremony"`
			Credential json.RawMessage `json:"credential"`
		}
		if !decode(w, r, &in) {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request")
			return
		}
		c, ok := s.takeCeremony(r, in.Ceremony)
		if !ok || (c.Mode != "signin" && c.Mode != "mfa") {
			s.fail(w, r, http.StatusBadRequest, "error.passkey_expired")
			return
		}
		var u *passkey.User
		var a *store.Admin
		if c.Mode == "mfa" {
			var err error
			if a, err = s.st.AdminByID(ctx, c.AdminID); err == nil {
				u, err = s.passkeyUser(r, a)
			}
			if err != nil {
				s.fail(w, r, http.StatusUnauthorized, "error.mfa_expired")
				return
			}
		}
		_, cred, err := passkey.FinishLogin(r, s.rpName(), u, func(handle []byte) (*passkey.User, error) {
			found, err := s.st.AdminByWebAuthnHandle(ctx, handle)
			if err != nil {
				return nil, errors.New("unknown passkey")
			}
			a = found
			return s.passkeyUser(r, found)
		}, c.Data, in.Credential)
		// a passkey of an account that may not use this panel looks like any refused one
		if err != nil || a == nil || a.Disabled || !a.EmailVerified || (c.Mode == "signin" && !s.panelAllows(s.panelKind(c.Access), a.Role)) {
			s.log.Info("log.admin_login_failed", "login", "passkey", "ip", httpx.ClientIP(r))
			s.AuditEvent(r, nil, "passkey", "login_failed", http.StatusUnauthorized)
			s.fail(w, r, http.StatusUnauthorized, "error.passkey_failed")
			return
		}
		b, _ := json.Marshal(cred)
		s.st.UsedPasskey(ctx, base64.RawURLEncoding.EncodeToString(cred.ID), b)
		if c.Mode == "mfa" {
			_ = s.c.KVDel(ctx, "mfa:"+secure.HashToken(c.MFAToken))
		}
		if err := s.createSession(ctx, w, r, a); err != nil {
			s.internal(w, r, err)
			return
		}
		s.log.Info("log.admin_login", "user", a.Username, "ip", httpx.ClientIP(r))
		s.AuditEvent(r, a, a.Username, "login", http.StatusOK)
		a, _ = s.st.AdminByID(ctx, a.ID)
		httpx.JSON(w, http.StatusOK, map[string]any{"admin": ownView(a)})
	})
}
