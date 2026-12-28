package main

import (
	"net/http"
)

// A new installation has no accounts. The server's console file then holds the
// digest of a setup code, and the first visitor who knows the code creates the
// administrator. Nobody can claim a public address before its owner does.
func (c *console) setupOpen(s *server) bool {
	if c.Setup == "" {
		return false
	}
	for _, m := range c.directory(s) {
		if m.Access == "admin" || m.Platform {
			return false
		}
	}
	return true
}

func (c *console) hasOwner(s *server, store string) bool {
	for _, m := range c.directory(s) {
		if m.Access == "owner" && m.User.Store == store {
			return true
		}
	}
	return false
}

func newStore() string { return "st" + hash(token(24))[:16] }

// ownerStore names the store of the account that runs the installation: the one
// that the network monitors serve, if it is free. Merchants never get that one.
func (c *console) ownerStore(s *server) string {
	var st payStore
	if id := c.TronWatchStore; c.live() && id != "" && !s.j.get("store/"+id, &st) && !c.hasOwner(s, id) {
		return id
	}
	return newStore()
}

// firstAdmin creates the account that runs the installation. Where stores are
// opened in the console, the same account owns the first store.
func (c *console) firstAdmin(s *server, r *http.Request) (any, error) {
	var in struct{ Name, Password, Code string }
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
	if !c.setupOpen(s) {
		return nil, bad("setup", "Setup is already finished. Sign in instead.")
	}
	if len(in.Code) > 256 || !same(hash(in.Code), c.Setup) {
		return nil, bad("setup", "Check the setup code from your server.")
	}
	inv := invitation{Access: "admin"}
	if c.AllowSetup && c.Network == "mainnet" {
		inv = invitation{Access: "owner", Store: c.ownerStore(s), platform: true}
	}
	if err := c.createMember(s, in.Name, in.Password, inv, "", ""); err != nil {
		return nil, err
	}
	c.attempts--
	return nil, nil
}

// canOwn tells whether an administrator without a store may open one.
func (c *console) canOwn(s *server, m membership) bool {
	var own membership
	return m.Access == "admin" && c.AllowSetup && c.Network == "mainnet" && s.j.get(userKey(m.User.Name), &own) && own.User == m.User
}

// ownStore turns an administrator into the owner of a store who also runs the
// installation. The identity gets a new key, so one write switches the account
// and a stop before it leaves the old one intact.
func (c *console) ownStore(s *server, principal operator, r *http.Request) (any, error) {
	var in proofFields
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if !c.authMu.TryLock() {
		return nil, busy
	}
	defer c.authMu.Unlock()
	m, ok := c.member(s, principal.Name)
	if !ok || m.User != principal || !c.canOwn(s, m) {
		return nil, errNotFound
	}
	for _, other := range c.directory(s) {
		if other.User.Store != "" && other.User.Store == c.TronWatchStore && c.unused(s, other) {
			return nil, bad("reserved", "The first store is reserved for "+other.User.Name+", who never opened it. Remove that user first.")
		}
	}
	if err := c.permission(s, principal, r, in); err != nil {
		return nil, err
	}
	next := operator{Name: principal.Name, Role: "merchant", Store: c.ownerStore(s), Digest: hash(token(32))}
	sec := s.security(principal)
	if len(sec.Factor) > 0 {
		from, err := s.box(securityKey(principal))
		if err != nil {
			return nil, err
		}
		secret, err := from.Open(nil, nil, sec.Factor, nil)
		if err != nil {
			return nil, err
		}
		to, err := s.box(securityKey(next))
		if err != nil {
			return nil, err
		}
		sec.Factor = to.Seal(nil, nil, secret, nil)
	}
	sec.Binding = identityBinding(next)
	sec.Keys = nil // passkeys are bound to the former identity
	if err := s.j.put(securityKey(next), sec); err != nil {
		return nil, err
	}
	if err := c.dropLinks(s, principal); err != nil {
		return nil, err
	}
	if err := s.j.put(userKey(next.Name), membership{User: next, Access: "owner", Platform: true, Created: m.Created}); err != nil {
		return nil, err
	}
	id := sessionID(r)
	c.mu.Lock()
	for k, sess := range c.sessions {
		if sess.User.Name != next.Name {
			continue
		}
		if k == id {
			sess.User, sess.Pending = next, ""
			c.sessions[k] = sess
		} else {
			delete(c.sessions, k)
		}
	}
	c.mu.Unlock()
	return nil, s.j.put(securityKey(principal), nil)
}

var errFactorFirst = bad("factor_setup", "Set up an authenticator or a passkey in Account before you connect a wallet.")

// strongProof refuses a password alone for an account that runs the
// installation. A passkey counts as both factors, it verifies its user.
func (c *console) strongProof(s *server, m membership, p proofFields) error {
	sec := s.security(m.User)
	if !m.Platform || p.Passkey.ID != "" || len(sec.Factor) > 0 {
		return nil
	}
	if len(sec.Keys) > 0 {
		return errPasskey
	}
	return errFactorFirst
}

var errPasskey = bad("proof", "Confirm with your passkey.")

// passkeyNeeded closes the way around strongProof: where a passkey is the only
// second factor of the account that runs the installation, a password alone
// changes nothing, or it could enrol a factor of its own.
func (c *console) passkeyNeeded(s *server, a operator, p proofFields) error {
	m, ok := c.member(s, a.Name)
	sec := s.security(a)
	if ok && m.Platform && len(sec.Keys) > 0 && len(sec.Factor) == 0 && p.Passkey.ID == "" {
		return errPasskey
	}
	return nil
}

// walletProof guards the receiving wallets of an account that also runs the
// installation: a stolen session or password alone cannot redirect payments.
func (c *console) walletProof(s *server, m membership, r *http.Request, p proofFields) error {
	if !m.Platform {
		return nil
	}
	return c.freshProof(s, m, r, p)
}

// receiverProof guards an address that takes real money. A signature proves
// who owns it, not that the owner of the store asked for it.
func (c *console) receiverProof(s *server, m membership, net *payNetwork, r *http.Request, p proofFields) error {
	if !net.Live {
		return c.walletProof(s, m, r, p)
	}
	return c.freshProof(s, m, r, p)
}

func (c *console) freshProof(s *server, m membership, r *http.Request, p proofFields) error {
	if err := c.strongProof(s, m, p); err != nil {
		return err
	}
	if !c.authMu.TryLock() {
		return busy
	}
	defer c.authMu.Unlock()
	return c.permission(s, m.User, r, p)
}
