package main

import (
	"net/http"
	"regexp"
	"strings"
	"time"
)

// The provisioned operators are immutable. Additional accounts are journaled
// separately; staff membership is always scoped to one exact local store.
type membership struct {
	User                    operator
	Access                  string
	Suspended, PlatformStop bool
}
type invitation struct {
	Store, Access, Issuer, Binding string
	Expires                        time.Time
}
type directoryEntry struct {
	Name, Store, Access                 string
	Suspended, LocalStop, Password, OTP bool
	Keys                                int
}

func (m membership) blocked() bool { return m.Suspended || m.PlatformStop }
func userKey(name string) string   { return "member/" + hash(strings.ToLower(name)) }
func (c *console) directory(s *server) []membership {
	users := make([]membership, 0, len(c.Users))
	for _, a := range c.Users {
		access := "owner"
		if a.Role == "admin" {
			access = "admin"
		}
		var stop bool
		s.j.get("stop/"+securityKey(a), &stop)
		users = append(users, membership{User: a, Access: access, PlatformStop: stop})
	}
	for _, k := range s.j.list("member/") {
		var u membership
		if s.j.get(k, &u) {
			if active, ok := c.member(s, u.User.Name); !ok || active.User != u.User {
				continue
			}
			users = append(users, u)
		}
	}
	return users
}
func (c *console) member(s *server, name string) (membership, bool) {
	for _, a := range c.Users {
		if strings.EqualFold(a.Name, name) {
			var stop bool
			s.j.get("stop/"+securityKey(a), &stop)
			access := "owner"
			if a.Role == "admin" {
				access = "admin"
			}
			return membership{User: a, Access: access, PlatformStop: stop}, true
		}
	}
	var u membership
	ok := s.j.get(userKey(name), &u)
	return u, ok
}
func (c *console) sessionActive(s *server, a operator, r *http.Request) bool {
	c.mu.Lock()
	sess, ok := c.sessions[sessionID(r)]
	c.mu.Unlock()
	u, exists := c.member(s, a.Name)
	return exists && ok && sess.User == a && u.User == a && !u.blocked() && s.now().Before(sess.Expires)
}
func (c *console) revokeUser(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, ss := range c.sessions {
		if ss.User.Name == name {
			delete(c.sessions, id)
		}
	}
}
func teamAccess(access string) bool { return access == "cashier" || access == "viewer" }
func allowMember(access, action string) bool {
	if access == "owner" || access == "admin" {
		return true
	}
	if !teamAccess(access) {
		return false
	}
	switch action {
	case "report", "overview", "login", "account", "display", "password", "begin-factor", "confirm-factor", "disable-factor", "renew-recovery", "revoke-sessions", "invoice", "passkey-add", "passkey-save", "passkey-remove", "verify-email":
		return true
	case "create", "register":
		return access == "cashier"
	}
	return false
}
func (c *console) peopleView(s *server, actor operator) any {
	rows := []directoryEntry{}
	for _, u := range c.directory(s) {
		if actor.Role != "admin" && (!teamAccess(u.Access) || u.User.Store != actor.Store) {
			continue
		}
		sec := s.security(u.User)
		rows = append(rows, directoryEntry{u.User.Name, u.User.Store, u.Access, u.blocked(), u.Suspended && actor.Role != "admin" || u.PlatformStop && actor.Role == "admin", len(sec.Verifier) > 0, len(sec.Factor) > 0, len(sec.Keys)})
	}
	return rows
}
func (c *console) pendingView(s *server, a operator) any {
	rows := []map[string]any{}
	for _, k := range s.j.list("invite/") {
		var item invitation
		if s.j.get(k, &item) && s.now().Before(item.Expires) && (a.Role == "admin" || item.Store == a.Store && item.Access != "owner") {
			rows = append(rows, map[string]any{"id": strings.TrimPrefix(k, "invite/"), "store": item.Store, "role": item.Access, "expires": item.Expires})
		}
	}
	return rows
}

type proofFields struct{ Current, OTP string }

func (c *console) permission(s *server, a operator, r *http.Request, p proofFields) error {
	if !c.sessionActive(s, a, r) {
		return denied
	}
	now := s.now()
	if err := c.budget(now); err != nil {
		return err
	}
	sec := s.security(a)
	if len(sec.Verifier) == 0 {
		return bad("password", "Set a password in Account first.")
	}
	if !sec.verifies(a, p.Current) || !s.useFactor(a, &sec, strings.TrimSpace(p.OTP), now) {
		return bad("proof", "Check your current password and verification code.")
	}
	if len(sec.Factor) > 0 {
		if err := s.j.put(securityKey(a), sec); err != nil {
			return err
		}
	}
	c.attempts--
	return nil
}
func (c *console) managePeople(s *server, a, principal operator, r *http.Request) (any, error) {
	var in struct {
		proofFields
		Name, Access, ID string
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if !c.authMu.TryLock() {
		return nil, busy
	}
	defer c.authMu.Unlock()
	if err := c.permission(s, principal, r, in.proofFields); err != nil {
		return nil, err
	}
	admin := a.Role == "admin"
	action := r.PathValue("action")
	switch action {
	case "invite":
		store := a.Store
		if admin {
			if in.Access != "owner" || !c.AllowSetup || c.Network != "mainnet" {
				return nil, errNotFound
			}
			store = c.ownerStore(s)
		} else {
			var st payStore
			if !teamAccess(in.Access) || !s.j.get("store/"+store, &st) || st.Paused {
				return nil, errNotFound
			}
		}
		n := 0
		for _, k := range s.j.list("invite/") {
			var inv invitation
			if s.j.get(k, &inv) && s.now().Before(inv.Expires) {
				n++
			} else if err := s.j.put(k, nil); err != nil {
				return nil, err
			}
		}
		if n >= 200 {
			return nil, bad("limit", "Cancel unused invitations first.")
		}
		raw := token(32)
		inv := invitation{Store: store, Access: in.Access, Issuer: securityKey(principal), Binding: identityBinding(principal), Expires: s.now().Add(24 * time.Hour)}
		if err := s.j.put("invite/"+hash(raw), inv); err != nil {
			return nil, err
		}
		return map[string]string{"link": c.Origin + "/console/#join=" + raw}, nil
	case "cancel-invite":
		var inv invitation
		if !s.j.get("invite/"+in.ID, &inv) || (!admin && (inv.Store != a.Store || !teamAccess(inv.Access))) {
			return nil, errNotFound
		}
		return nil, s.j.put("invite/"+in.ID, nil)
	}
	m, ok := c.member(s, in.Name)
	if !ok || m.User.Role == "admin" || m.User.Name == principal.Name || (!admin && (m.User.Store != a.Store || !teamAccess(m.Access))) {
		return nil, errNotFound
	}
	switch action {
	case "suspend-user", "resume-user":
		if admin {
			m.PlatformStop = action == "suspend-user"
		} else {
			m.Suspended = action == "suspend-user"
		}
	case "change-role":
		if !teamAccess(m.Access) || !teamAccess(in.Access) {
			return nil, errNotFound
		}
		m.Access = in.Access
	default:
		return nil, errNotFound
	}
	var err error
	var old membership
	if s.j.get(userKey(m.User.Name), &old) && old.User == m.User {
		err = s.j.put(userKey(m.User.Name), m)
	} else {
		err = s.j.put("stop/"+securityKey(m.User), m.PlatformStop)
	}
	if err != nil {
		return nil, err
	}
	c.revokeUser(m.User.Name)
	if m.blocked() {
		for _, k := range s.j.list("challenge/") {
			var link emailChallenge
			if s.j.get(k, &link) && link.Principal == securityKey(m.User) {
				if err := s.j.put(k, nil); err != nil {
					return nil, err
				}
			}
		}
		for _, k := range s.j.list("invite/") {
			var item invitation
			if s.j.get(k, &item) && item.Issuer == securityKey(m.User) {
				if err := s.j.put(k, nil); err != nil {
					return nil, err
				}
			}
		}
	}
	return nil, nil
}

var memberName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{2,47}$`)

func setPassword(sec *accountSecurity, a operator, password string) error {
	if len(password) > 256 || len([]rune(strings.TrimSpace(password))) < 12 || same(hash(password), a.Digest) {
		return bad("password", "Use at least 12 characters and at most 256 bytes.")
	}
	sec.Binding = identityBinding(a)
	sec.Salt = []byte(token(16))
	sec.Verifier = derivePassword(password, sec.Salt)
	return nil
}
func (c *console) accept(s *server, r *http.Request) (any, error) {
	var in struct{ Name, Password, Token string }
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if !c.authMu.TryLock() {
		return nil, busy
	}
	defer c.authMu.Unlock()
	if err := c.budget(s.now()); err != nil {
		return nil, err
	}
	k := "invite/" + hash(in.Token)
	var inv invitation
	if !s.j.get(k, &inv) || !s.now().Before(inv.Expires) {
		return nil, bad("invitation", "This invitation has expired or was already used.")
	}
	issuerValid := false
	for _, m := range c.directory(s) {
		if !m.blocked() && securityKey(m.User) == inv.Issuer && identityBinding(m.User) == inv.Binding && (m.Access == "admin" || m.Access == "owner") {
			issuerValid = true
			break
		}
	}
	if !issuerValid {
		return nil, denied
	}
	var st payStore
	exists := s.j.get("store/"+inv.Store, &st)
	if inv.Access == "owner" {
		if exists || !c.AllowSetup || c.Network != "mainnet" || c.hasOwner(s, inv.Store) {
			return nil, errNotFound
		}
	} else if !exists || st.Paused || !teamAccess(inv.Access) {
		return nil, errNotFound
	}
	if err := c.createMember(s, in.Name, in.Password, inv, "", k); err != nil {
		return nil, err
	}
	c.attempts--
	return nil, nil
}
func (c *console) createMember(s *server, name, password string, inv invitation, email, consume string) error {
	if _, exists := c.member(s, name); exists || !memberName.MatchString(name) {
		return bad("name", "Choose another username of 3–48 letters, digits, periods, underscores or hyphens.")
	}
	if len(s.j.list("member/")) >= 2000 {
		return bad("limit", "Account limit reached.")
	}
	a := operator{Name: name, Role: "merchant", Store: inv.Store, Digest: hash(token(32))}
	if inv.Access == "admin" {
		a.Role = "admin"
	}
	sec := accountSecurity{Email: email}
	if err := setPassword(&sec, a, password); err != nil {
		return err
	}
	if err := s.j.put(securityKey(a), sec); err != nil {
		return err
	}
	// Fail closed on a partial write. No invitation can grant two accounts.
	if consume != "" {
		if err := s.j.put(consume, nil); err != nil {
			return err
		}
	}
	if err := s.j.put(userKey(name), membership{User: a, Access: inv.Access}); err != nil {
		return err
	}
	s.logAction(name, inv.Store, "account activated", "Success")
	return nil
}
