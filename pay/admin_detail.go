package main

import (
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// platformSettings are choices of the administrator, kept in the journal.
type platformSettings struct{ OpenSignup bool }

func (c *console) settings(s *server) (p platformSettings) {
	s.j.get("platform/settings", &p)
	return
}

// Open registration and shared invitations have limits of their own, each a
// separate one, so a flood of new accounts neither blocks sign-ins nor uses up
// the places of invited merchants.
const openPerMinute, openPerDay, openTotal = 5, 100, 1500

func (c *console) openSignup(s *server) bool {
	return c.AllowSetup && c.Network == "mainnet" && !c.setupOpen(s) && c.settings(s).OpenSignup
}

type accountWindow struct {
	Until time.Time
	Count int
}

// strangers counts a new account that no personal invitation covers. The
// caller holds authMu.
func (c *console) strangers(s *server, shared bool) error {
	now, w := s.now(), &c.openWindow
	if shared {
		w = &c.shareWindow
	}
	if !now.Before(w.Until) {
		*w = accountWindow{Until: now.Add(time.Minute)}
	}
	if w.Count >= openPerMinute {
		return busy
	}
	w.Count++
	keys, today := s.j.list("member/"), 0
	for _, k := range keys {
		var m membership
		if s.j.get(k, &m) && (shared && m.Shared || !shared && m.Open) && now.Sub(m.Created) < 24*time.Hour {
			today++
		}
	}
	if today >= openPerDay || len(keys) >= openTotal {
		return bad("limit", "No new accounts right now. Try again tomorrow or ask the operator.")
	}
	return nil
}

func (c *console) signupOpen(s *server, r *http.Request) (any, error) {
	var in struct{ Name, Password string }
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if !c.authMu.TryLock() {
		return nil, busy
	}
	defer c.authMu.Unlock()
	if !c.openSignup(s) {
		return nil, errNotFound
	}
	// Refused names have a limit of their own, so nobody can list the users.
	if now := s.now(); !now.Before(c.probeWindow.Until) {
		c.probeWindow = accountWindow{Until: now.Add(time.Minute)}
	}
	if c.probeWindow.Count >= 30 {
		return nil, busy
	}
	if err := c.newMember(s, in.Name, in.Password); err != nil {
		c.probeWindow.Count++
		return nil, err
	}
	if err := c.strangers(s, false); err != nil {
		return nil, err
	}
	return nil, c.createMember(s, in.Name, in.Password, invitation{Access: "owner", Store: newStore(), open: true}, "", "")
}

func (c *console) setSignup(s *server, scope, principal operator, r *http.Request) (any, error) {
	var in struct {
		proofFields
		Open bool
	}
	if scope.Role != "admin" || !c.AllowSetup || c.Network != "mainnet" {
		return nil, errNotFound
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
	p := c.settings(s)
	p.OpenSignup = in.Open
	return nil, s.j.put("platform/settings", p)
}

// detail shows the administrator one user or one store. It never returns
// keys, secrets, wallet keys or buyer contacts.
func (c *console) detail(s *server, scope operator, r *http.Request) (any, error) {
	var in struct{ User, Store string }
	if scope.Role != "admin" {
		return nil, errNotFound
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if in.User != "" {
		return c.userDetail(s, in.User)
	}
	return c.storeDetail(s, in.Store)
}

func recentActivity(s *server, match func(logItem) bool) []logItem {
	rows := []logItem{}
	keys := s.j.list("activity/")
	for i := len(keys) - 1; i >= 0 && len(rows) < 20; i-- {
		var e logItem
		if s.j.get(keys[i], &e) && match(e) {
			rows = append(rows, e)
		}
	}
	return rows
}

func (c *console) userDetail(s *server, name string) (any, error) {
	m, ok := c.member(s, name)
	if !ok || m.User.Name != name {
		return nil, errNotFound
	}
	sec := s.security(m.User)
	stores := []map[string]any{}
	for _, k := range s.j.list("store/") {
		var st payStore
		if m.User.Store != "" && s.j.get(k, &st) && (st.ID == m.User.Store || m.Access == "owner" && st.Parent == m.User.Store) {
			stores = append(stores, map[string]any{"id": st.ID, "name": st.Name, "currency": st.Currency, "paused": st.Paused})
		}
	}
	c.mu.Lock()
	sessions, last := 0, time.Time{}
	for _, v := range c.sessions {
		if v.User.Name == name && s.now().Before(v.Expires) {
			sessions++
			if v.Started.After(last) {
				last = v.Started
			}
		}
	}
	c.mu.Unlock()
	out := map[string]any{
		"name": name, "access": m.Access, "platform": m.Platform, "suspended": m.blocked(), "stopped": m.PlatformStop,
		"unused": c.removable(s, m), "open": m.Open, "shared": m.Shared, "email": sec.Email, "password": len(sec.Verifier) > 0, "otp": len(sec.Factor) > 0,
		"keys": len(sec.Keys), "stores": stores, "sessions": sessions,
		"activity": recentActivity(s, func(e logItem) bool { return e.User == name }),
	}
	if !m.Created.IsZero() {
		out["created"] = m.Created
	}
	if !last.IsZero() {
		out["started"] = last
	}
	return out, nil
}

func (c *console) storeDetail(s *server, id string) (any, error) {
	var st payStore
	if !s.j.get("store/"+id, &st) || st.ID != id {
		return nil, errNotFound
	}
	people := []map[string]any{}
	for _, m := range c.directory(s) {
		if m.User.Store != "" && (m.User.Store == id || m.Access == "owner" && m.User.Store == st.Parent) {
			people = append(people, map[string]any{"name": m.User.Name, "access": m.Access, "suspended": m.blocked()})
		}
	}
	wallets := []map[string]string{}
	for _, w := range st.Wallets {
		wallets = append(wallets, map[string]string{"coin": w.Coin, "fingerprint": hash(w.Key)[:12]})
	}
	hosts := []string{}
	for _, h := range st.Hooks {
		if u, err := url.Parse(h.URL); err == nil {
			hosts = append(hosts, u.Host)
		}
	}
	rows, count := []consoleRow{}, map[string]int{}
	for _, k := range s.j.list("pay/") {
		var rec payRecord
		if !s.j.get(k, &rec) || rec.Store != id {
			continue
		}
		row := invoiceRow(k, rec)
		if row.Refunded {
			count["refunded"]++
		} else {
			count[row.Status]++
		}
		rows = append(rows, row)
	}
	total := len(rows)
	sort.Slice(rows, func(i, j int) bool { return newest(rows[i], rows[j]) })
	if len(rows) > 10 {
		rows = rows[:10]
	}
	out := map[string]any{
		"id": id, "name": st.Name, "currency": st.Currency, "paused": st.Paused, "created": st.Created,
		"people": people, "wallets": wallets, "hooks": hosts, "api": st.KeyHash != "", "smtp": st.Settings.MailHost != "",
		"invoices": rows, "total": total, "counts": count, "pools": []string{},
		"activity": recentActivity(s, func(e logItem) bool { return e.Store == id }),
	}
	if c.poolAvailable(s, st) {
		out["pools"] = c.networks()
	}
	var parent payStore
	if st.Parent != "" && s.j.get("store/"+st.Parent, &parent) {
		out["parent"] = map[string]string{"id": parent.ID, "name": parent.Name}
	}
	return out, nil
}

// An invitation code is short enough to type or read out: twelve characters
// without look-alikes, about 59 bits. Guesses are limited to 30 a minute.
const codeLetters = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func inviteCode() string {
	var b strings.Builder
	for b.Len() < 12 {
		for _, x := range []byte(token(24)) {
			// token is random base64url. Only its letters of the alphabet count.
			if strings.IndexByte(codeLetters, x) >= 0 && b.Len() < 12 {
				b.WriteByte(x)
			}
		}
	}
	return b.String()
}

// cleanCode accepts a code as people type it. Older links carry a long token.
func cleanCode(raw string) string {
	if len(raw) == 43 || len(raw) > 64 {
		return raw
	}
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(raw)))
}
