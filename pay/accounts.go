package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"image/png"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/argon2"
)

// Login secrets belong to the console identity, separate from Bitcart and API keys.
type accountSecurity struct {
	Display                displayPreferences
	Alerts                 bool
	AlertRoute             string
	Keys                   []securityKeyEntry
	Email                  string
	Binding                string
	Salt, Verifier, Factor []byte
	LastStep               int64
	Recovery               []string
}

// A consumed provisioning code stays consumed across configuration edits.
// Reassigning a role or store requires a fresh provisioning code.
func securityKey(a operator) string {
	return "security/" + hash(a.Digest)
}
func identityBinding(a operator) string {
	return hash(a.Name + "\x00" + a.Role + "\x00" + a.Store)
}
func (s *server) security(a operator) (sec accountSecurity) {
	s.j.get(securityKey(a), &sec)
	return
}
func derivePassword(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
}
func (sec accountSecurity) verifies(a operator, password string) bool {
	if len(password) > 256 || (sec.Binding != "" && sec.Binding != identityBinding(a)) {
		return false
	}
	if len(sec.Verifier) == 0 {
		return len(password) >= 32 && same(hash(password), a.Digest)
	}
	return subtle.ConstantTimeCompare(derivePassword(password, sec.Salt), sec.Verifier) == 1
}
func (s *server) box(context string) (cipher.AEAD, error) {
	k, err := hkdf.Key(sha256.New, []byte(s.cfg.AdminKey), nil, "11pay/"+context, 32)
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(b)
}
func (s *server) useFactor(a operator, sec *accountSecurity, code string, now time.Time) bool {
	if len(sec.Factor) == 0 {
		return true
	}
	if len(code) == 16 {
		for i, h := range sec.Recovery {
			if same(hash(code), h) {
				sec.Recovery = append(sec.Recovery[:i], sec.Recovery[i+1:]...)
				return true
			}
		}
		return false
	}
	box, err := s.box(securityKey(a))
	if err != nil {
		return false
	}
	raw, err := box.Open(nil, nil, sec.Factor, nil)
	if err != nil {
		return false
	}
	step := now.Unix() / 30
	for _, candidate := range []int64{step, step - 1, step + 1} {
		if candidate <= sec.LastStep {
			continue
		}
		expected, err := totp.GenerateCode(string(raw), time.Unix(candidate*30, 0))
		if err == nil && same(expected, code) {
			sec.LastStep = candidate
			return true
		}
	}
	return false
}

func sessionID(r *http.Request) string {
	if cookie, err := r.Cookie(sessionName); err == nil {
		return hash(cookie.Value)
	}
	return ""
}

var denied = &apiErr{401, "sign_in", "Check your username, password or access code, and verification code if enabled."}
var busy = &apiErr{429, "busy", "Please wait before trying again."}

// Bound memory for password verification and serialize factor consumption.
// The session mutex is never held during a password hash.
func (c *console) budget(now time.Time) error {
	if !now.Before(c.window) {
		c.window = now.Add(time.Minute)
		c.attempts = 0
	}
	if c.attempts >= 30 {
		return busy
	}
	c.attempts++
	return nil
}
func (c *console) authenticate(s *server, w http.ResponseWriter, r *http.Request, now time.Time) (operator, error) {
	var zero operator
	action := r.PathValue("action")
	id := sessionID(r)
	cookie := &http.Cookie{Name: sessionName, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	c.mu.Lock()
	for k, v := range c.sessions {
		if !now.Before(v.Expires) {
			delete(c.sessions, k)
		}
	}
	// A second browser tab can replace the cookie while the first is still open.
	if sess, ok := c.sessions[id]; ok && action != "login" {
		if actor := r.Header.Get("X-11Pay-Actor"); actor != "" {
			if name, err := url.PathUnescape(actor); err != nil || name != sess.User.Name {
				c.mu.Unlock()
				return zero, &apiErr{409, "actor", "Your account changed in another tab. Reload before continuing."}
			}
		}
	}
	if action == "logout" {
		delete(c.sessions, id)
		c.mu.Unlock()
		cookie.MaxAge = -1
		http.SetCookie(w, cookie)
		return zero, nil
	}
	if action != "login" {
		sess, ok := c.sessions[id]
		c.mu.Unlock()
		if !ok {
			return zero, denied
		}
		return sess.User, nil
	}
	c.mu.Unlock()
	var in struct{ Name, Code, Password, OTP string }
	if err := decodeConsole(r, &in); err != nil {
		return zero, err
	}
	if !c.authMu.TryLock() {
		return zero, busy
	}
	defer c.authMu.Unlock()
	if err := c.budget(now); err != nil {
		return zero, err
	}
	for _, member := range c.directory(s) {
		a := member.User
		if a.Name != in.Name || member.blocked() {
			continue
		}
		sec := s.security(a)
		supplied := in.Password
		if supplied == "" && len(sec.Verifier) == 0 {
			supplied = in.Code
		}
		if !sec.verifies(a, supplied) {
			return zero, denied
		}
		if len(sec.Factor) > 0 {
			if in.OTP == "" {
				c.attempts--
				return zero, &apiErr{401, "factor_required", "Enter your authenticator or recovery code."}
			}
			if !s.useFactor(a, &sec, strings.TrimSpace(in.OTP), now) {
				return zero, denied
			}
			if err := s.j.put(securityKey(a), sec); err != nil {
				return zero, err
			}
		}
		if err := c.signIn(s, w, r, a, now); err != nil {
			return zero, err
		}
		c.attempts--
		return a, nil
	}
	return zero, denied
}

func (c *console) accountView(s *server, a operator, r *http.Request) any {
	sec := s.security(a)
	c.mu.Lock()
	defer c.mu.Unlock()
	sessions := []map[string]any{}
	for id, v := range c.sessions {
		if v.User.Name == a.Name {
			sessions = append(sessions, map[string]any{"current": id == sessionID(r), "started": v.Started, "expires": v.Expires})
		}
	}
	keys := []map[string]any{}
	for _, k := range sec.Keys {
		keys = append(keys, map[string]any{"id": k.ID, "added": k.Added})
	}
	return map[string]any{"keys": keys, "email": sec.Email, "alerts": sec.Alerts, "alertRoute": sec.AlertRoute, "mailer": c.mail != nil, "password": len(sec.Verifier) > 0, "otp": len(sec.Factor) > 0, "remaining": len(sec.Recovery), "sessions": sessions}
}

func (c *console) manageSecurity(s *server, a operator, r *http.Request) (any, error) {
	var in struct {
		proofFields
		New string
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if !c.authMu.TryLock() {
		return nil, busy
	}
	defer c.authMu.Unlock()
	id := sessionID(r)
	now := s.now()
	c.mu.Lock()
	sess, ok := c.sessions[id]
	c.mu.Unlock()
	if !ok || sess.User != a || !now.Before(sess.Expires) {
		return nil, denied
	}
	if err := c.budget(now); err != nil {
		return nil, err
	}
	sec := s.security(a)
	action := r.PathValue("action")
	invalid := bad("credentials", "Check your current credential and verification code.")
	if action != "confirm-factor" {
		if err := c.passkeyNeeded(s, a, in.proofFields); err != nil {
			return nil, err
		}
	}
	if action != "confirm-factor" && in.Passkey.ID != "" {
		if err := c.passkeyProof(s, a, r, in.Passkey, now); err != nil {
			return nil, err
		}
		sec = s.security(a)
	} else if action != "confirm-factor" {
		if !sec.verifies(a, in.Current) || !s.useFactor(a, &sec, strings.TrimSpace(in.OTP), now) {
			return nil, invalid
		}
	}
	var result any
	switch action {
	case "password":
		if utf8.RuneCountInString(strings.TrimSpace(in.New)) < 12 || len(in.New) > 256 || in.Current != "" && same(in.New, in.Current) || sec.verifies(a, in.New) || same(hash(in.New), a.Digest) {
			return nil, bad("password", "Choose a different password of at least 12 characters and up to 256 bytes.")
		}
		sec.Binding = identityBinding(a)
		sec.Salt = []byte(token(16))
		sec.Verifier = derivePassword(in.New, sec.Salt)
	case "begin-factor":
		if len(sec.Verifier) == 0 || len(sec.Factor) > 0 {
			return nil, bad("state", "Set your password first or check your current security settings.")
		}
		key, err := totp.Generate(totp.GenerateOpts{Issuer: "11Pay " + c.Network, AccountName: a.Name, SecretSize: 20})
		if err != nil {
			return nil, err
		}
		img, err := key.Image(256, 256)
		if err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return nil, err
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if _, ok := c.sessions[id]; !ok {
			return nil, denied
		}
		sess.Pending = key.Secret()
		sess.Until = now.Add(5 * time.Minute)
		c.sessions[id] = sess
		c.attempts--
		return map[string]string{"qr": base64.StdEncoding.EncodeToString(buf.Bytes()), "secret": key.Secret()}, nil
	case "confirm-factor":
		if len(sec.Verifier) == 0 || len(sec.Factor) > 0 || sess.Pending == "" || !now.Before(sess.Until) {
			return nil, bad("expired", "Start authenticator setup again.")
		}
		box, err := s.box(securityKey(a))
		if err != nil {
			return nil, err
		}
		sec.Factor = box.Seal(nil, nil, []byte(sess.Pending), nil)
		if !s.useFactor(a, &sec, strings.TrimSpace(in.OTP), now) {
			return nil, invalid
		}
	case "disable-factor":
		if len(sec.Factor) == 0 {
			return nil, invalid
		}
		sec.Factor = nil
		sec.Recovery = nil
		sec.LastStep = 0
	case "renew-recovery":
		if len(sec.Factor) == 0 {
			return nil, invalid
		}
	case "revoke-sessions":
	default:
		return nil, errNotFound
	}
	if action == "confirm-factor" || action == "renew-recovery" {
		sec.Recovery = nil
		codes := make([]string, 8)
		for i := range codes {
			codes[i] = token(12)
			sec.Recovery = append(sec.Recovery, hash(codes[i]))
		}
		result = map[string]any{"recovery": codes}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.sessions[id]; !ok {
		return nil, denied
	}
	if err := s.j.put(securityKey(a), sec); err != nil {
		return nil, err
	}
	for other, entry := range c.sessions {
		if entry.User.Name == a.Name && id != other {
			delete(c.sessions, other)
		}
	}
	sess.Pending = ""
	sess.Until = time.Time{}
	c.sessions[id] = sess
	c.attempts--
	return result, nil
}

func (c *console) reauthenticate(s *server, a operator, r *http.Request) error {
	var in proofFields
	if err := decodeConsole(r, &in); err != nil {
		return err
	}
	return c.verifyCurrent(s, a, r, in)
}

func (c *console) verifyCurrent(s *server, a operator, r *http.Request, p proofFields) error {
	if !c.authMu.TryLock() {
		return busy
	}
	defer c.authMu.Unlock()
	now := s.now()
	if err := c.budget(now); err != nil {
		return err
	}
	if err := c.passkeyNeeded(s, a, p); err != nil {
		return err
	}
	if p.Passkey.ID != "" {
		if err := c.passkeyProof(s, a, r, p.Passkey, now); err != nil {
			return err
		}
		c.attempts--
		return nil
	}
	sec := s.security(a)
	if !sec.verifies(a, p.Current) || !s.useFactor(a, &sec, strings.TrimSpace(p.OTP), now) {
		return bad("credentials", "Check your credential and verification code.")
	}
	if len(sec.Factor) > 0 {
		if err := s.j.put(securityKey(a), sec); err != nil {
			return err
		}
	}
	c.attempts--
	return nil
}
