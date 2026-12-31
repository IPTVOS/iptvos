// Package cloudflare manages DNS records of the installation's domains
// through the Cloudflare API (v4) with an API token (permission Zone › DNS ›
// Edit). A new record is plain DNS ("grey cloud"); whether an existing one
// runs through Cloudflare's proxy is the operator's choice and stays.
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DefaultBase is the API address (tests use their own).
const DefaultBase = "https://api.cloudflare.com/client/v4"

type Client struct {
	Token string
	Base  string
	HTTP  *http.Client
	v4    *http.Client // the same over IPv4 only
	// Done learns how each call went (nil: not wanted): method and path, and
	// the error. A record that does not exist (any more) is no error.
	Done func(method string, err error)
}

func New(token, base string) *Client {
	if base == "" {
		base = DefaultBase
	}
	four := http.DefaultTransport.(*http.Transport).Clone()
	four.DisableKeepAlives = true // a client lives for one request of the panel
	four.DialContext = func(ctx context.Context, _, addr string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp4", addr)
	}
	return &Client{Token: token, Base: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 20 * time.Second},
		v4: &http.Client{Timeout: 20 * time.Second, Transport: four}}
}

type apiError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	status  int    // the answer's HTTP status
	dns     bool   // the call was about DNS records
}

func (e *apiError) Error() string { return fmt.Sprintf("cloudflare: %s (%d)", e.Message, e.Code) }

const fromLocation = "from location: "

// BlockedIP is the address of this server that the token's client IP filter
// refuses ("" = err is something else).
func BlockedIP(err error) string {
	var e *apiError
	if !errors.As(err, &e) {
		return ""
	}
	_, ip, _ := strings.Cut(e.Message, fromLocation)
	if ip = strings.TrimSpace(ip); net.ParseIP(ip) == nil {
		return ""
	}
	return ip
}

// What a call failed for (Problem).
const (
	ProblemIP    = "ip"    // the token's client IP filter refuses this server (BlockedIP)
	ProblemToken = "token" // Cloudflare does not know the token (any more)
	ProblemZones = "zones" // the token may not see the account's zones
	ProblemDNS   = "dns"   // the token may not read or change DNS records
)

// Problem names what the token lacks when err is a refusal ("" = err is
// something else).
func Problem(err error) string {
	var e *apiError
	switch {
	case !errors.As(err, &e):
		return ""
	case BlockedIP(err) != "":
		return ProblemIP
	case e.status == http.StatusForbidden || e.Code == 10000 || e.Code == 9109: // authentication error, unauthorized for the resource
		if e.dns {
			return ProblemDNS
		}
		return ProblemZones
	case e.status == http.StatusUnauthorized || e.Code == 1000 || e.Code == 6003: // invalid token, invalid header
		return ProblemToken
	}
	return ""
}

type envelope struct {
	Success bool            `json:"success"`
	Errors  []apiError      `json:"errors"`
	Result  json.RawMessage `json:"result"`
}

// do calls the API and decodes the result into out (may be nil). A token
// limited to the server's IPv4 address is refused over IPv6, which goes
// first where the server has it: then the call is made again over IPv4.
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	err := c.send(ctx, c.HTTP, method, path, b, out)
	if strings.Contains(BlockedIP(err), ":") && c.v4 != nil {
		var refused *apiError
		if err4 := c.send(ctx, c.v4, method, path, b, out); err4 == nil || errors.As(err4, &refused) {
			err = err4
		}
	}
	if c.Done != nil && ctx.Err() == nil {
		if notFound(err) {
			c.Done(method, nil)
		} else {
			c.Done(method, err)
		}
	}
	return err
}

func (c *Client) send(ctx context.Context, hc *http.Client, method, path string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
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
			e := &env.Errors[0]
			e.status, e.dns = resp.StatusCode, strings.Contains(path, "/dns_records")
			return e
		}
		return fmt.Errorf("cloudflare: HTTP %d", resp.StatusCode)
	}
	if out != nil && len(env.Result) > 0 {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

// Verify checks that the token works: it can list zones and read the DNS
// records of at least one (Refused names the others). Whether it may also
// change them only shows when it does. (The verify endpoint alone does not
// tell. It refuses account-owned tokens, "cfat_…", that work, and accepts a
// token whose client IP filter blocks every other call.)
func (c *Client) Verify(ctx context.Context) error {
	zs, err := c.Zones(ctx)
	if err == nil && len(zs) > 0 {
		var refused error
		for _, z := range zs {
			err := c.readable(ctx, z)
			if ctx.Err() != nil && refused != nil {
				break
			}
			if Problem(err) == "" {
				return nil
			}
			refused = err
		}
		return refused
	}
	if err == nil || BlockedIP(err) != "" {
		return err
	}
	// The verify endpoint has the clearer reason.
	var r struct {
		Status string `json:"status"`
	}
	if err2 := c.do(ctx, http.MethodGet, "/user/tokens/verify", nil, &r); err2 != nil {
		return err2
	}
	if r.Status != "active" {
		return errors.New("cloudflare: token is " + r.Status)
	}
	return err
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

// readable asks for the zone's DNS records.
func (c *Client) readable(ctx context.Context, z Zone) error {
	return c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(z.ID)+"/dns_records?per_page=1", nil, nil)
}

// Refused returns those of the first 50 zones whose DNS records the token may
// not read. It does not count as a use (Done).
func (c *Client) Refused(ctx context.Context, zones []Zone) []Zone {
	zones = zones[:min(len(zones), 50)]
	quiet := *c
	quiet.Done = nil
	refused := make([]bool, len(zones))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i, z := range zones {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			refused[i] = Problem(quiet.readable(ctx, z)) != ""
		})
	}
	wg.Wait()
	var out []Zone
	for i, z := range zones {
		if refused[i] {
			out = append(out, z)
		}
	}
	return out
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

// Known is the record the panel keeps for a host: its id ("" = none yet) and
// whether the panel created it.
type Known struct {
	ID      string
	Created bool
}

// UpsertA points host to ip (A for IPv4, AAAA for IPv6) and returns the
// record: the one the panel created is changed, else an existing one of the
// name and type is used (one that is right already first, then the one known), else one is
// created (DNS only). An existing record keeps its proxy setting and comment,
// and is written only when its address changes.
func (c *Client) UpsertA(ctx context.Context, zoneID, host, ip string, known Known) (Known, error) {
	typ := "A"
	if strings.Contains(ip, ":") {
		typ = "AAAA"
	}
	records := "/zones/" + url.PathEscape(zoneID) + "/dns_records"
	var cur record
	if known.Created && known.ID != "" {
		if err := c.do(ctx, http.MethodGet, records+"/"+url.PathEscape(known.ID), nil, &cur); err != nil && !notFound(err) {
			return Known{}, err
		}
	}
	created := cur.ID != ""
	if cur.ID == "" { // none yet, it was deleted at Cloudflare, or it is not the panel's
		var found []record
		if err := c.do(ctx, http.MethodGet, records+"?type="+typ+"&name="+url.QueryEscape(host), nil, &found); err != nil {
			return Known{}, err
		}
		best := 0
		for _, r := range found { // right already, else the known one, else any
			rank := 1
			if r.ID == known.ID {
				rank++
			}
			if r.Content == ip {
				rank += 2
			}
			if rank > best {
				best, cur = rank, r
			}
		}
	}
	if cur.ID != "" && cur.Type == typ && cur.Name == host && cur.Content == ip {
		return Known{cur.ID, created}, nil
	}
	rec := record{Type: typ, Name: host, Content: ip, TTL: 120, Proxied: cur.Proxied, Comment: cur.Comment}
	if rec.Proxied {
		rec.TTL = 1 // automatic, the only one a proxied record has
	}
	if rec.Comment == "" {
		rec.Comment = "IPTVOS"
	}
	var out record
	method, path := http.MethodPost, records
	if cur.ID != "" {
		method, path = http.MethodPut, records+"/"+url.PathEscape(cur.ID)
	}
	err := c.do(ctx, method, path, rec, &out)
	if err != nil && cur.ID != "" && cur.Type != typ { // it cannot become the other kind
		cur.ID = ""
		err = c.do(ctx, http.MethodPost, records, rec, &out)
	}
	if err != nil {
		return Known{}, err
	}
	return Known{out.ID, created || cur.ID == ""}, nil
}

// notFound: the record does not exist (any more).
func notFound(err error) bool {
	var e *apiError
	return errors.As(err, &e) && e.Code == 81044
}

// Delete removes a record (a missing record is not an error).
func (c *Client) Delete(ctx context.Context, zoneID, recordID string) error {
	err := c.do(ctx, http.MethodDelete, "/zones/"+url.PathEscape(zoneID)+"/dns_records/"+url.PathEscape(recordID), nil, nil)
	if notFound(err) {
		return nil
	}
	return err
}
