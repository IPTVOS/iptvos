package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// Compile only the supported combinations. Never evaluate user-supplied rules
// or return the authenticated Bitcart store response to the browser.
type rateProfile struct{ BTC, LTC string }

func (p rateProfile) compile() (string, bool) {
	if p.BTC == "default" && p.LTC == "default" {
		return "", true
	}
	lines := []string{"X_X = coingecko(X_X)"}
	for _, item := range []struct{ coin, source string }{{"BTC", p.BTC}, {"LTC", p.LTC}} {
		switch item.source {
		case "default":
			continue
		case "kraken", "coingecko":
			for _, fiat := range []string{"EUR", "USD"} {
				pair := item.coin + "_" + fiat
				lines = append(lines, pair+" = "+item.source+"("+pair+")")
			}
		default:
			return "", false
		}
	}
	return strings.Join(lines, "\n"), true
}
func identifyRates(raw string) *rateProfile {
	sources := []string{"default", "kraken", "coingecko"}
	for _, a := range sources {
		for _, b := range sources {
			p := rateProfile{a, b}
			if s, _ := p.compile(); s == raw {
				return &p
			}
		}
	}
	return nil
}

func (s *server) checkoutSettings(ctx context.Context, id string) (map[string]json.RawMessage, error) {
	var v struct {
		ID       string
		Settings map[string]json.RawMessage `json:"checkout_settings"`
	}
	if !upstreamID.MatchString(id) || s.b.do(ctx, http.MethodGet, "/stores/"+url.PathEscape(id), nil, &v) != nil || v.ID != id || v.Settings == nil {
		return nil, errUpstream
	}
	return v.Settings, nil
}

func (s *server) rateRules(ctx context.Context, id string) (string, error) {
	cfg, err := s.checkoutSettings(ctx, id)
	var rules *string
	if err != nil || json.Unmarshal(cfg["rate_rules"], &rules) != nil || rules == nil {
		return "", errUpstream
	}
	return *rules, nil
}

func (c *console) changeRates(s *server, owner operator, store string, r *http.Request) (any, error) {
	var in struct {
		proofFields
		rateProfile
		Revision string
	}
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	rules, ok := in.compile()
	if !ok {
		return nil, bad("source", "Choose an available source for each coin.")
	}
	if !c.authMu.TryLock() {
		return nil, busy
	}
	err := c.permission(s, owner, r, in.proofFields)
	c.authMu.Unlock()
	if err != nil {
		return nil, err
	}
	defer s.lock("store/" + store)()
	var cur payStore
	if !s.j.get("store/"+store, &cur) || cur.Paused || cur.Bitcart == "" {
		return nil, errNotFound
	}
	ctx := r.Context()
	raw, err := s.rateRules(ctx, cur.Bitcart)
	if err != nil {
		return nil, err
	}
	if identifyRates(raw) == nil || in.Revision != hash(cur.Bitcart+"\x00"+raw) {
		return nil, &apiErr{409, "stale", "The store's rate rules changed. Refresh before editing."}
	}
	if rules == raw {
		return nil, nil
	}
	if err = s.b.do(ctx, http.MethodPatch, "/stores/"+url.PathEscape(cur.Bitcart)+"/rate_rules", rules, nil); err != nil {
		if bitcartStatus(err) == 422 {
			return nil, bad("rules", "Bitcart rejected this source. Check the selected pairs.")
		}
		return nil, errUpstream
	}
	applied, err := s.rateRules(ctx, cur.Bitcart)
	if err != nil || applied != rules {
		return nil, &apiErr{502, "unverified", "Could not verify the saved rules. Refresh before retrying."}
	}
	return nil, nil
}
