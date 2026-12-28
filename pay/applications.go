package main

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Only server-side applications can redeem a consent code. An application
// credential alone grants no store access.
type registeredApp struct {
	ID, Name, Site, Scope, Digest string
	Created                       time.Time
	Redirect                      string `json:",omitempty"`
}
type appConsent struct {
	Client, Site, Owner, Binding, CodeHash, Digest string
	Deadline                                       time.Time
	Redirect, Challenge, UsedHash                  string `json:",omitempty"`
}

var appHost = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
var appName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9 ._()-]{0,59}$`)

func (a registeredApp) permits(scope string) bool {
	return (a.Scope == "read" || a.Scope == "invoice") && (scope == "read" || scope == a.Scope)
}
func (c *console) appsEnabled() bool { return c != nil && c.MerchantAPI && c.Applications }
func (s *server) appList() []map[string]any {
	apps := []map[string]any{}
	for _, k := range s.j.list("app/") {
		var a registeredApp
		if s.j.get(k, &a) {
			apps = append(apps, map[string]any{"id": a.ID, "name": a.Name, "site": a.Site, "redirect": a.Redirect, "scope": a.Scope, "created": a.Created})
		}
	}
	return apps
}
func (s *server) appAllowed(st *payStore, g integration) bool {
	if g.App == nil {
		return true
	}
	c := s.console
	if !c.appsEnabled() || st.Paused {
		return false
	}
	var a registeredApp
	if !s.j.get("app/"+g.App.Client, &a) || a.ID != g.App.Client || !a.permits(g.Scope) || a.Site != g.App.Site || a.Redirect != g.App.Redirect || (a.Redirect != "") != (g.App.Challenge != "") {
		return false
	}
	m, ok := c.member(s, g.App.Owner)
	return ok && !m.blocked() && m.Access == "owner" && securityKey(m.User) == g.App.Binding && (m.User.Store == st.ID || st.Parent != "" && m.User.Store == st.Parent)
}
func (c *console) manageApplication(s *server, scope, principal operator, r *http.Request) (any, error) {
	store := scope.Store
	var in struct {
		proofFields
		ID, Name, Site, Scope, Store, Redirect, Request string
		Days                                            int
	}
	action := r.PathValue("action")
	grant := action == "approve-app" || action == "deny-app"
	if grant && scope.Role != "merchant" || !grant && scope.Role != "admin" || (!c.appsEnabled() && action != "delete-app") {
		return nil, errNotFound
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if !c.authMu.TryLock() {
		return nil, busy
	}
	defer c.authMu.Unlock()
	if action != "deny-app" {
		if err := c.permission(s, principal, r, in.proofFields); err != nil {
			return nil, err
		}
	}
	if action == "register-app" {
		name := strings.TrimSpace(in.Name)
		site := strings.TrimSuffix(strings.TrimSpace(in.Site), "/")
		u, err := url.Parse(site)
		if !appName.MatchString(name) || err != nil || u.Scheme != "https" || site != "https://"+u.Host || !appHost.MatchString(u.Host) || len(u.Host) > 253 || (in.Scope != "invoice" && in.Scope != "read") {
			return nil, bad("app", "Enter a name, a lowercase HTTPS website origin and a supported permission.")
		}
		if in.Redirect != "" && (site == c.Origin || !validCallback(site, in.Redirect)) {
			return nil, bad("redirect", "Use an HTTPS callback on the verified website with a fixed path and no query or fragment.")
		}
		apps := s.appList()
		if len(apps) >= 100 {
			return nil, bad("limit", "Remove an unused application before adding another.")
		}
		for _, a := range apps {
			if strings.EqualFold(a["name"].(string), name) || a["site"] == site {
				return nil, bad("duplicate", "This name or website is already registered.")
			}
		}
		id := token(18)
		secret := "ipa_" + id + "." + token(32)
		a := registeredApp{ID: id, Name: name, Site: site, Redirect: in.Redirect, Scope: in.Scope, Digest: hash(secret), Created: s.now()}
		if err := s.j.put("app/"+id, a); err != nil {
			return nil, err
		}
		return map[string]string{"credential": secret, "id": id}, nil
	}
	var app registeredApp
	if !upstreamID.MatchString(in.ID) || !s.j.get("app/"+in.ID, &app) || app.ID != in.ID {
		return nil, errNotFound
	}
	if action == "delete-app" {
		return nil, s.j.put("app/"+app.ID, nil)
	}
	var q url.Values
	if app.Redirect != "" {
		q = s.authorization(in.Request)
		if q == nil || q.Get("client_id") != app.ID || q.Get("scope") != in.Scope || store != in.Store {
			return nil, bad("request", "Restart the connection from the application.")
		}
		if action == "deny-app" {
			return c.callback(app, q, ""), nil
		}
	} else if in.Request != "" || action == "deny-app" {
		return nil, errNotFound
	}
	if !grant || store != in.Store || !app.permits(in.Scope) || in.Days < 1 || in.Days > 90 {
		return nil, bad("consent", "Check the store, permission and duration.")
	}
	var response any
	err := s.change(store, func(st *payStore) error {
		if st.Paused || st.ID != store {
			return errNotFound
		}
		now := s.now()
		st.pruneIntegrations(now)
		for _, v := range st.Integrations {
			if v.App != nil && v.App.Client == app.ID {
				return bad("connected", "Revoke this application's previous access before reconnecting.")
			}
		}
		if len(st.Integrations) >= 20 {
			return bad("limit", grantLimit)
		}
		id := token(12)
		code := "ipc_" + store + "." + id + "." + token(32)
		until := now.Add(10 * time.Minute)
		if q != nil {
			code = "ipac_" + store + "." + id + "." + token(32)
			until = now.Add(2 * time.Minute)
		}
		v := integration{ID: id, Name: app.Name, Scope: in.Scope, Created: now, Expires: now.Add(time.Duration(in.Days) * 24 * time.Hour), App: &appConsent{Client: app.ID, Site: app.Site, Owner: principal.Name, Binding: securityKey(principal), Deadline: until, CodeHash: hash(code), Redirect: app.Redirect, Challenge: q.Get("code_challenge")}}
		if !s.appAllowed(st, v) {
			return errNotFound
		}
		st.Integrations = append(st.Integrations, v)
		if q != nil {
			response = c.callback(app, q, code)
		} else {
			response = map[string]any{"code": code, "deadline": until, "site": app.Site}
		}
		return nil
	})
	return response, err
}

func (s *server) exchangeApplication(r *http.Request) (any, error) {
	c := s.console
	if !c.appsEnabled() {
		return nil, errNotFound
	}
	auth := r.Header.Get("Authorization")
	client, _, ok := strings.Cut(strings.TrimPrefix(auth, "Bearer ipa_"), ".")
	var a registeredApp
	if !ok || !strings.HasPrefix(auth, "Bearer ipa_") || !upstreamID.MatchString(client) || !s.j.get("app/"+client, &a) || a.ID != client || !same(a.Digest, hash(bearer(r))) {
		return nil, errAuth
	}
	var in struct{ Code string }
	if err := decodeConsole(r, &in); err != nil {
		return nil, errAuth
	}
	if a.Redirect != "" {
		return nil, errAuth
	}
	return s.redeemApplication(a, in.Code, "")
}

func (s *server) redeemApplication(a registeredApp, code, challenge string) (any, error) {
	prefix := "ipc_"
	if a.Redirect != "" {
		prefix = "ipac_"
	}
	if !strings.HasPrefix(code, prefix) {
		return nil, errAuth
	}
	parts := strings.Split(strings.TrimPrefix(code, prefix), ".")
	if len(parts) != 3 || !upstreamID.MatchString(parts[0]) || !upstreamID.MatchString(parts[1]) || len(parts[2]) != 43 {
		return nil, errAuth
	}
	store, id := parts[0], parts[1]
	var out any
	err := s.change(store, func(st *payStore) error {
		for i, v := range st.Integrations {
			if v.ID != id || v.App == nil || v.App.Client != a.ID {
				continue
			}
			now := s.now()
			if v.App.Redirect != a.Redirect || !same(v.App.Challenge, challenge) {
				return errAuth
			}
			// A second authenticated exchange of the same OAuth code revokes the first grant.
			if a.Redirect != "" && v.App.Digest != "" && same(v.App.UsedHash, hash(code)) {
				st.Integrations = append(st.Integrations[:i], st.Integrations[i+1:]...)
				return nil
			}
			if v.App.Digest != "" || !same(v.App.CodeHash, hash(code)) || !now.Before(v.App.Deadline) || !now.Before(v.Expires) || !s.appAllowed(st, v) {
				return errAuth
			}
			key := "ipk_" + store + "." + token(32)
			// Older builds must not treat an application key as an ordinary integration.
			v.App.Digest = hash(key)
			if a.Redirect != "" {
				v.App.UsedHash = v.App.CodeHash
			}
			v.App.CodeHash = ""
			st.Integrations[i] = v
			if a.Redirect != "" {
				out = map[string]any{"access_token": key, "token_type": "Bearer", "scope": v.Scope, "expires_in": int64(v.Expires.Sub(now) / time.Second), "store": store}
			} else {
				out = map[string]any{"key": key, "scope": v.Scope, "expires": v.Expires, "store": store}
			}
			return nil
		}
		return errAuth
	})
	if err == errNotFound {
		return nil, errAuth
	}
	if err != nil {
		return nil, err
	}
	if out == nil {
		s.logAction("", store, "Revoked reused authorization · "+a.Name, "Success")
		return nil, errAuth
	}
	s.logAction("", store, "Connected application · "+a.Name, "Success")
	return out, nil
}

func (c *console) applicationView(s *server, view map[string]any, a operator) {
	rows := []map[string]any{}
	var st payStore
	if a.Role == "merchant" && s.j.get("store/"+a.Store, &st) {
		now := s.now()
		for _, v := range st.Integrations {
			if v.App == nil {
				continue
			}
			state := "Connected"
			expires := v.Expires
			if v.App.CodeHash != "" {
				state = "Waiting for code"
				expires = v.App.Deadline
			}
			if !s.appAllowed(&st, v) {
				state = "Disabled"
			}
			if !now.Before(expires) {
				state = "Expired"
			}
			rows = append(rows, map[string]any{"name": v.Name, "id": v.ID, "site": v.App.Site, "client": v.App.Client, "scope": v.Scope, "state": state, "expires": expires})
		}
	}
	if c.appsEnabled() || len(rows) > 0 || a.Role == "admin" && len(s.j.list("app/")) > 0 {
		view["appEnabled"] = c.appsEnabled()
		view["apps"] = s.appList()
		view["connections"] = rows
	}
}
