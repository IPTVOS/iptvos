package main

import (
	"net/http"
	"strings"
	"time"
)

// Named payment credentials are independent of the provisioning key and
// the separate wallet owner key. Never serialize a grant to a console client.
type integration struct {
	App                     *appConsent `json:"app,omitempty"`
	ID, Name, Scope, Digest string
	Created, Expires        time.Time
}

func (v integration) allows(route string, now time.Time) bool {
	if !now.Before(v.Expires) {
		return false
	}
	switch v.Scope {
	case "read", "invoice", "panel":
	default:
		return false
	}
	switch route {
	case "GET /v1/store", "GET /v1/payments/{id}":
		return true
	case "POST /v1/payments":
		return v.Scope != "read"
	case "POST /v1/panel/check-webhook", "GET /v1/panel/store", "POST /v1/webhooks", "DELETE /v1/webhooks/{id}":
		return v.Scope == "panel"
	}
	return false
}
func integrationView(st payStore) []map[string]any {
	out := []map[string]any{}
	for _, v := range st.Integrations {
		if v.App != nil {
			continue
		}
		out = append(out, map[string]any{"id": v.ID, "name": v.Name, "scope": v.Scope, "created": v.Created, "expires": v.Expires})
	}
	return out
}
func (c *console) integration(s *server, a operator, store string, r *http.Request) (any, error) {
	var in struct {
		proofFields
		Name, Scope, ID string
		Days            int
	}
	revoke := r.PathValue("action") == "remove-integration"
	if !c.MerchantAPI && !revoke {
		return nil, errNotFound
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if !c.authMu.TryLock() {
		return nil, busy
	}
	defer c.authMu.Unlock()
	if err := c.permission(s, a, r, in.proofFields); err != nil {
		return nil, err
	}
	var out any
	err := s.change(store, func(cur *payStore) error {
		if revoke {
			for i, v := range cur.Integrations {
				if v.ID == in.ID {
					cur.Integrations = append(cur.Integrations[:i], cur.Integrations[i+1:]...)
					return nil
				}
			}
			return errNotFound
		}
		now := s.now()
		cur.pruneIntegrations(now)
		if len(cur.Integrations) >= 20 {
			return bad("limit", grantLimit)
		}
		name := strings.TrimSpace(in.Name)
		if cur.Paused || name == "" || len(name) > 60 || strings.ContainsAny(name, "\r\n\t") || in.Days < 1 || in.Days > 365 {
			return bad("integration", "Enter a name and a duration of 1–365 days.")
		}
		for _, v := range cur.Integrations {
			if v.App == nil && strings.EqualFold(v.Name, name) {
				return bad("integration", "Choose a unique integration name.")
			}
		}
		plain := "ipk_" + store + "." + token(32)
		grant := integration{ID: token(12), Name: name, Scope: in.Scope, Digest: hash(plain), Created: now, Expires: now.Add(time.Duration(in.Days) * 24 * time.Hour)}
		if !grant.allows("GET /v1/store", now) {
			return errNotFound
		}
		cur.Integrations = append(cur.Integrations, grant)
		out = map[string]string{"key": plain}
		return nil
	})
	return out, err
}

const grantLimit = "This store has 20 grants. Revoke one in Developers or Applications."

func (st *payStore) pruneIntegrations(now time.Time) {
	keep := st.Integrations[:0]
	for _, v := range st.Integrations {
		if !now.Before(v.Expires) || v.App != nil && v.App.CodeHash != "" && !now.Before(v.App.Deadline) {
			continue
		}
		keep = append(keep, v)
	}
	st.Integrations = keep
}
