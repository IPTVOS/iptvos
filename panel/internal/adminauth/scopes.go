package adminauth

import (
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// Scopes of a personal API key: what the key may do on top of its account's
// role and scope (they never add rights the account does not have).
//
//	lines:read     read lines (list, details, access data)
//	lines:write    create, change, extend and delete lines
//	packages:read  read the packages
//	credits:read   read the credit balance
//	account:read   read everything else the account may see (statistics,
//	               connections, audit log, tickets …)
//	account:admin  change everything else: sub-resellers, credit transfers,
//	               webhooks, packages and settings the account may change …
//	               (it reads them too)
//	storefront:write  read and set the storefronts' external-shop addresses
//	               (/api/v1/storefront/…; a setup wizard of a billing system)
//	panel:login    one-time sign-in links to the panel as the key's account
//	               (POST /api/v1/sso, "Open in panel")
//
// storefront:write and panel:login are given only by choice: the WHMCS
// preset of the key form leaves them out.
const (
	ScopeLinesRead    = "lines:read"
	ScopeLinesWrite   = "lines:write"
	ScopePackagesRead = "packages:read"
	ScopeCreditsRead  = "credits:read"
	ScopeAccountRead  = "account:read"
	ScopeAccountAdmin = "account:admin"
	ScopeStorefront   = "storefront:write"
	ScopePanelLogin   = "panel:login"
)

// AllScopes is every scope, in the order the panel shows them (a "full" key).
var AllScopes = []string{ScopeLinesRead, ScopeLinesWrite, ScopePackagesRead, ScopeCreditsRead, ScopeAccountRead, ScopeAccountAdmin, ScopeStorefront, ScopePanelLogin}

// ReadScopes is a read-only key: it reads everything its account may see, as
// a read-only key did before scopes (migration 0138).
var ReadScopes = []string{ScopeLinesRead, ScopePackagesRead, ScopeCreditsRead, ScopeAccountRead}

// CleanScopes sorts the known scopes of in into AllScopes order; ok is false
// for an unknown scope or none at all.
func CleanScopes(in []string) (out []string, ok bool) {
	for _, s := range in {
		if !slices.Contains(AllScopes, s) {
			return nil, false
		}
	}
	for _, s := range AllScopes {
		if slices.Contains(in, s) {
			out = append(out, s)
		}
	}
	return out, len(out) > 0
}

// writeScope: a key with these scopes may change something.
func writeScope(scopes []string) bool {
	return slices.ContainsFunc(scopes, func(s string) bool {
		return s == ScopeLinesWrite || s == ScopeAccountAdmin || s == ScopeStorefront || s == ScopePanelLogin
	})
}

// hasScope: scopes allow need; account:admin includes account:read.
func hasScope(scopes []string, need string) bool {
	return need == "" || slices.Contains(scopes, need) || (need == ScopeAccountRead && slices.Contains(scopes, ScopeAccountAdmin))
}

// KeyMay reports whether a request made with a personal API key has a scope;
// true when it was not made with one.
func (p *Principal) KeyMay(scope string) bool {
	return p.KeyID == 0 || hasScope(p.Scopes, scope)
}

// scopeFor is the scope a key needs for a request ("" = every key: who am I).
func scopeFor(method, path string) string {
	read := method == http.MethodGet || method == http.MethodHead
	under := func(base string) bool { return path == base || strings.HasPrefix(path, base+"/") }
	switch {
	case read && (path == "/api/auth/me" || path == "/api/v1/ping"):
		return ""
	case read && (path == "/api/auth/credits" || under("/api/v1/credits")):
		return ScopeCreditsRead
	case read && (under("/api/admin/packages") || under("/api/admin/addons") || under("/api/v1/packages") || under("/api/v1/addons")):
		return ScopePackagesRead
	case read && under("/api/v1/whmcs-module"):
		return ScopeLinesRead // the module that provisions them
	case under("/api/v1/storefront"):
		return ScopeStorefront // read too: the addresses are for the wizard
	case under("/api/v1/sso"):
		return ScopePanelLogin
	case method == http.MethodPost && path == "/api/admin/lines/decode-link":
		return ScopeLinesRead // only reads a playlist link
	case under("/api/admin/lines") || under("/api/admin/users") || under("/api/v1/lines"):
		if read {
			return ScopeLinesRead
		}
		return ScopeLinesWrite
	case read:
		return ScopeAccountRead
	}
	return ScopeAccountAdmin
}

// CleanAllowedIPs normalises an allow-list of IPs and CIDRs (at most 50);
// bad is the first entry that is neither.
func CleanAllowedIPs(in []string) (out []string, bad string) {
	out = []string{}
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		var p netip.Prefix
		if strings.Contains(v, "/") {
			pp, err := netip.ParsePrefix(v)
			if err != nil {
				return nil, raw
			}
			p = pp.Masked()
		} else {
			a, err := netip.ParseAddr(v)
			if err != nil {
				return nil, raw
			}
			a = a.Unmap()
			p = netip.PrefixFrom(a, a.BitLen())
		}
		s := p.String()
		if p.IsSingleIP() {
			s = p.Addr().String()
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) > 50 {
		return nil, "at most 50 entries"
	}
	return out, ""
}

// ipAllowed: ip is in the allow-list (an empty list allows every address).
func ipAllowed(list []string, ip string) bool {
	if len(list) == 0 {
		return true
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, v := range list {
		if p, err := netip.ParsePrefix(v); err == nil && p.Contains(a) {
			return true
		}
		if b, err := netip.ParseAddr(v); err == nil && b.Unmap() == a {
			return true
		}
	}
	return false
}
