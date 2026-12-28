package main

import (
	"net/http"
	"time"
)

// A new installation has no accounts. The server's console file then holds the
// digest of a setup code, and the first visitor who knows the code creates the
// administrator. Nobody can claim a public address before its owner does.
func (c *console) setupOpen(s *server) bool {
	if c.Setup == "" {
		return false
	}
	for _, m := range c.directory(s) {
		if m.Access == "admin" {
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

// ownerStore names the store of the next owner. The first one gets the store
// that the network monitors serve.
func (c *console) ownerStore(s *server) string {
	var st payStore
	if id := c.TronWatchStore; c.live() && id != "" && !s.j.get("store/"+id, &st) && !c.hasOwner(s, id) {
		return id
	}
	return "st" + hash(token(24))[:16]
}

// firstAdmin creates the administrator and an invitation for the store owner.
// Both accounts stay apart: the administrator cannot touch wallets or invoices.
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
	if err := c.createMember(s, in.Name, in.Password, invitation{Access: "admin"}, "", ""); err != nil {
		return nil, err
	}
	c.attempts--
	if !c.AllowSetup || c.Network != "mainnet" {
		return map[string]string{}, nil
	}
	m, _ := c.member(s, in.Name)
	raw := token(32)
	inv := invitation{Store: c.ownerStore(s), Access: "owner", Issuer: securityKey(m.User), Binding: identityBinding(m.User), Expires: s.now().Add(24 * time.Hour)}
	if err := s.j.put("invite/"+hash(raw), inv); err != nil {
		return nil, err
	}
	return map[string]string{"owner": raw}, nil
}
