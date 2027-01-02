package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
)

// The zone's settings that decide whether a panel works behind Cloudflare's
// proxy. Reading them needs more than the DNS permission; each call names
// the permission it needs (Denied), and the DNS-only token stays enough for
// the records.

// The permissions of an API token, as Cloudflare's token page names them.
const (
	PermSettingsRead = "Zone Settings Read"
	PermSettingsEdit = "Zone Settings Edit"
	PermBotsRead     = "Bot Management Read"
	PermBotsEdit     = "Bot Management Edit"
	PermCacheRead    = "Cache Rules Read"
	PermWAFRead      = "Zone WAF Read"
)

// Denied: the token lacks the permission for the call.
func Denied(err error) bool {
	var e *apiError
	return errors.As(err, &e) && (e.status == http.StatusForbidden || e.status == http.StatusUnauthorized || e.Code == 10000 || e.Code == 9109)
}

func missing(err error) bool {
	var e *apiError
	return errors.As(err, &e) && e.status == http.StatusNotFound
}

// Setting reads one setting of a zone (ssl, always_use_https, …): its value
// and whether the zone's plan lets it be changed.
func (c *Client) Setting(ctx context.Context, zoneID, id string) (value string, editable bool, err error) {
	var out struct {
		Value    json.RawMessage `json:"value"`
		Editable *bool           `json:"editable"`
	}
	if err := c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/settings/"+url.PathEscape(id), nil, &out); err != nil {
		return "", false, err
	}
	if json.Unmarshal(out.Value, &value) != nil {
		value = string(out.Value) // not a text: as it is
	}
	return value, out.Editable == nil || *out.Editable, nil
}

// SetSetting changes one setting of a zone, and nothing else.
func (c *Client) SetSetting(ctx context.Context, zoneID, id, value string) error {
	return c.do(ctx, http.MethodPatch, "/zones/"+url.PathEscape(zoneID)+"/settings/"+url.PathEscape(id), map[string]string{"value": value}, nil)
}

// Bots is a zone's bot protection: Bot Fight Mode (Free plan), or what Super
// Bot Fight Mode does with automated traffic (allow, block, managed_challenge).
type Bots struct {
	FightMode  bool   `json:"fight_mode"`
	Definitely string `json:"sbfm_definitely_automated"`
	Likely     string `json:"sbfm_likely_automated"`
}

// Stops: the protection checks or refuses what it takes for a bot.
func (b Bots) Stops() bool {
	stop := func(s string) bool { return s == "block" || s == "managed_challenge" }
	return b.FightMode || stop(b.Definitely) || stop(b.Likely)
}

func (c *Client) Bots(ctx context.Context, zoneID string) (Bots, error) {
	var b Bots
	err := c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/bot_management", nil, &b)
	return b, err
}

// SetBotFight turns Bot Fight Mode on or off; the other bot settings stay.
func (c *Client) SetBotFight(ctx context.Context, zoneID string, on bool) error {
	return c.do(ctx, http.MethodPut, "/zones/"+url.PathEscape(zoneID)+"/bot_management", map[string]bool{"fight_mode": on}, nil)
}

// Rule is one rule of a zone (cache rules, WAF custom rules).
type Rule struct {
	Action      string `json:"action"`
	Description string `json:"description"`
	Expression  string `json:"expression"`
	Enabled     *bool  `json:"enabled"`
	Params      struct {
		Cache   *bool `json:"cache"`
		EdgeTTL struct {
			Mode string `json:"mode"`
		} `json:"edge_ttl"`
		CacheKey struct {
			Custom struct {
				Query json.RawMessage `json:"query_string"`
			} `json:"custom_key"`
		} `json:"cache_key"`
	} `json:"action_parameters"`
}

func (r Rule) On() bool { return r.Enabled == nil || *r.Enabled }

// Caches: the rule makes answers eligible for Cloudflare's cache. Keeps: it
// sets its own lifetime or cache key, so the server's no-store does not count
// or visitors share an entry.
func (r Rule) Caches() bool { return r.On() && r.Params.Cache != nil && *r.Params.Cache }
func (r Rule) Keeps() bool {
	return r.Caches() && (r.Params.EdgeTTL.Mode == "override_origin" || len(r.Params.CacheKey.Custom.Query) > 0)
}

// Stops: the rule checks or refuses the visitors it matches.
func (r Rule) Stops() bool {
	switch r.Action {
	case "block", "challenge", "managed_challenge", "js_challenge":
		return r.On()
	}
	return false
}

// Phases of a zone's rules.
const (
	PhaseCache = "http_request_cache_settings"
	PhaseWAF   = "http_request_firewall_custom"
)

// Rules lists the zone's rules of a phase (none when the phase has none).
func (c *Client) Rules(ctx context.Context, zoneID, phase string) ([]Rule, error) {
	var out struct {
		Rules []Rule `json:"rules"`
	}
	quiet := *c // a phase without rules answers 404: not a failed use of the token
	quiet.Done = nil
	err := quiet.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/rulesets/phases/"+url.PathEscape(phase)+"/entrypoint", nil, &out)
	if missing(err) {
		return nil, nil
	}
	return out.Rules, err
}
