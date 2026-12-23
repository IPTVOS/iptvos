// Package cloudflare manages DNS records of the installation's domains
// through the Cloudflare API (v4) with an API token (permission Zone › DNS ›
// Edit). Records are plain DNS ("grey cloud"): stream traffic must not run
// through Cloudflare's proxy.
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBase is the API address (tests use their own).
const DefaultBase = "https://api.cloudflare.com/client/v4"

type Client struct {
	Token string
	Base  string
	HTTP  *http.Client
}

func New(token, base string) *Client {
	if base == "" {
		base = DefaultBase
	}
	return &Client{Token: token, Base: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 20 * time.Second}}
}

type apiError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type envelope struct {
	Success bool            `json:"success"`
	Errors  []apiError      `json:"errors"`
	Result  json.RawMessage `json:"result"`
}

// do calls the API and decodes the result into out (may be nil).
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var env envelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return fmt.Errorf("cloudflare: HTTP %d", resp.StatusCode)
	}
	if !env.Success {
		if len(env.Errors) > 0 {
			return fmt.Errorf("cloudflare: %s (%d)", env.Errors[0].Message, env.Errors[0].Code)
		}
		return fmt.Errorf("cloudflare: HTTP %d", resp.StatusCode)
	}
	if out != nil && len(env.Result) > 0 {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

// Verify checks that the token is valid and active.
func (c *Client) Verify(ctx context.Context) error {
	var r struct {
		Status string `json:"status"`
	}
	if err := c.do(ctx, http.MethodGet, "/user/tokens/verify", nil, &r); err != nil {
		// Account-owned tokens ("cfat_…") are refused by the user verify
		// endpoint with "Invalid API Token" although they work: a zone
		// listing is the real test.
		var zones []struct {
			ID string `json:"id"`
		}
		if err2 := c.do(ctx, http.MethodGet, "/zones?per_page=1", nil, &zones); err2 == nil {
			return nil
		}
		return err
	}
	if r.Status != "active" {
		return errors.New("cloudflare: token is " + r.Status)
	}
	return nil
}

// Zone is a domain in the Cloudflare account.
type Zone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Zones lists the zones the token can see.
func (c *Client) Zones(ctx context.Context) ([]Zone, error) {
	var out []Zone
	for page := 1; page <= 20; page++ {
		var zs []Zone
		if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/zones?per_page=50&page=%d", page), nil, &zs); err != nil {
			return nil, err
		}
		out = append(out, zs...)
		if len(zs) < 50 {
			break
		}
	}
	return out, nil
}

// ZoneFor is the zone a host belongs to (the longest matching zone name).
func ZoneFor(zones []Zone, host string) (Zone, bool) {
	var best Zone
	for _, z := range zones {
		if (host == z.Name || strings.HasSuffix(host, "."+z.Name)) && len(z.Name) > len(best.Name) {
			best = z
		}
	}
	return best, best.ID != ""
}

type record struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	Proxied bool   `json:"proxied"`
	Comment string `json:"comment,omitempty"`
}

// UpsertA points host to ip (A for IPv4, AAAA for IPv6) and returns the
// record id: the given record is changed, else an existing one of the name
// and type is reused, else one is created. Never proxied.
func (c *Client) UpsertA(ctx context.Context, zoneID, host, ip, recordID string) (string, error) {
	typ := "A"
	if strings.Contains(ip, ":") {
		typ = "AAAA"
	}
	rec := record{Type: typ, Name: host, Content: ip, TTL: 120, Proxied: false, Comment: "IPTVOS"}
	if recordID == "" {
		var found []record
		if err := c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/dns_records?type="+typ+"&name="+url.QueryEscape(host), nil, &found); err != nil {
			return "", err
		}
		if len(found) > 0 {
			recordID = found[0].ID
		}
	}
	var out record
	if recordID != "" {
		err := c.do(ctx, http.MethodPut, "/zones/"+url.PathEscape(zoneID)+"/dns_records/"+url.PathEscape(recordID), rec, &out)
		if err == nil {
			return out.ID, nil
		}
		// The record may have been deleted in Cloudflare: create it again.
	}
	if err := c.do(ctx, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/dns_records", rec, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

// Delete removes a record (a missing record is not an error).
func (c *Client) Delete(ctx context.Context, zoneID, recordID string) error {
	err := c.do(ctx, http.MethodDelete, "/zones/"+url.PathEscape(zoneID)+"/dns_records/"+url.PathEscape(recordID), nil, nil)
	if err != nil && strings.Contains(err.Error(), "(81044)") { // record not found
		return nil
	}
	return err
}
