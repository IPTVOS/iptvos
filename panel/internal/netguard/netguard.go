// Package netguard tells whether a client IP comes from a VPN, a proxy or a
// data centre (players at home or on mobile networks do not) and which
// provider (ASN) it belongs to, for the VPN block and the ISP lock of lines.
//
// Detection:
//   - builtin: the network of the IP (DB-IP ASN database) is checked against
//     a list of hosting / VPN networks and typical hoster names. No external
//     service, no limits; misses VPNs that run on residential networks.
//   - proxycheck: proxycheck.io answers per IP (VPN, proxy, Tor, hosting);
//     works without a key up to 1,000 lookups a day. Answers are cached for a
//     day; when the service fails the built-in check is used.
//
// The panel's own lists win: networks listed as allowed are never blocked,
// listed networks always are.
package netguard

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/geoip"
	"github.com/IPTVOS/iptvos/panel/internal/lastuse"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// KV caches external answers (implemented by cache.Cache).
type KV interface {
	KVSet(ctx context.Context, key, val string, ttl time.Duration) error
	KVGet(ctx context.Context, key string) (string, bool, error)
}

// Info is what is known about an IP.
type Info struct {
	IP      string `json:"ip"`
	ASN     int64  `json:"asn"` // 0 = unknown (private address, no database)
	Org     string `json:"org"`
	Country string `json:"country,omitempty"`
	VPN     bool   `json:"vpn"`    // VPN, proxy, Tor or data centre
	Reason  string `json:"reason"` // hosting_network | hoster_name | listed | allowed | proxycheck_<type> | ""
	Source  string `json:"source"` // builtin | proxycheck | list
}

const keyField = "proxycheck_api_key_enc"

type Service struct {
	geo    *geoip.Service
	set    *settings.Service
	st     *store.Store
	kv     KV
	box    *secure.Box
	client *http.Client
	base   string // proxycheck.io API (tests point it elsewhere)
	uses   *lastuse.Tracker
}

// SetUses keeps how proxycheck.io answered last, for Settings › Integrations.
func (s *Service) SetUses(t *lastuse.Tracker) { s.uses = t }

func New(geo *geoip.Service, set *settings.Service, st *store.Store, kv KV, box *secure.Box) *Service {
	return &Service{geo: geo, set: set, st: st, kv: kv, box: box, client: &http.Client{Timeout: 3 * time.Second}, base: "https://proxycheck.io/v2/"}
}

// Network returns the provider of ip (for the ISP lock).
func (s *Service) Network(_ context.Context, ip string) (int64, string) {
	if s == nil || !public(ip) {
		return 0, ""
	}
	asn, org := s.geo.ASN(ip)
	return int64(asn), org
}

// BlockedVPN reports whether the VPN block is on and ip is a VPN, proxy or
// data centre address.
func (s *Service) BlockedVPN(ctx context.Context, ip string) bool {
	if s == nil || !s.set.Get().VPNBlock || s.set.Get().IPAllowed(ip) {
		return false
	}
	return s.Lookup(ctx, ip).VPN
}

// Lookup classifies ip with the configured detection.
func (s *Service) Lookup(ctx context.Context, ip string) Info {
	info := Info{IP: ip}
	if !public(ip) {
		return info
	}
	asn, org := s.geo.ASN(ip)
	info.ASN, info.Org, info.Country = int64(asn), org, s.geo.Country(ip)
	v := s.set.Get()
	if blocked, allowed := v.VPNListed(info.ASN); allowed {
		info.Reason, info.Source = "allowed", "list"
		return info
	} else if blocked {
		info.VPN, info.Reason, info.Source = true, "listed", "list"
		return info
	}
	if v.VPNDetection == "proxycheck" {
		if pc, err := s.proxycheck(ctx, ip); err == nil {
			if info.ASN == 0 {
				info.ASN, info.Org = pc.ASN, pc.Org
			}
			info.VPN, info.Reason, info.Source = pc.VPN, pc.Reason, "proxycheck"
			return info
		}
	}
	info.Source = "builtin"
	switch {
	case geoip.HostingASN(info.ASN):
		info.VPN, info.Reason = true, "hosting_network"
	case geoip.HosterName(info.Org):
		info.VPN, info.Reason = true, "hoster_name"
	}
	return info
}

// public reports whether ip is a routable address (LAN tests pass).
func public(ip string) bool {
	a, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return false
	}
	a = a.Unmap()
	return a.IsGlobalUnicast() && !a.IsPrivate()
}

// ---- proxycheck.io -------------------------------------------------------------------

type pcAnswer struct {
	ASN    int64  `json:"asn"`
	Org    string `json:"org"`
	VPN    bool   `json:"vpn"`
	Reason string `json:"reason"`
}

var errProxycheck = errors.New("proxycheck.io lookup failed")

func (s *Service) proxycheck(ctx context.Context, ip string) (*pcAnswer, error) {
	ck := "vpn:pc:" + ip
	if v, ok, _ := s.kv.KVGet(ctx, ck); ok {
		var a pcAnswer
		if json.Unmarshal([]byte(v), &a) == nil {
			return &a, nil
		}
	}
	a, err := s.ask(ctx, ip, s.apiKey(ctx))
	if ctx.Err() == nil { // else the player went away
		problem := ""
		if errors.As(err, new(*refusedError)) {
			problem = "refused"
		}
		s.uses.Note(lastuse.Proxycheck, err, problem)
	}
	if err != nil {
		return nil, err
	}
	if b, err := json.Marshal(a); err == nil {
		_ = s.kv.KVSet(ctx, ck, string(b), 24*time.Hour)
	}
	return a, nil
}

// refusedError: proxycheck.io answers, but not the question (its message).
type refusedError struct{ msg string }

func (e *refusedError) Error() string { return "proxycheck.io: " + e.msg }

// ask looks ip up with the key ("" = without one).
func (s *Service) ask(ctx context.Context, ip, key string) (*pcAnswer, error) {
	q := url.Values{"vpn": {"1"}, "asn": {"1"}}
	if key != "" {
		q.Set("key", key)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+url.PathEscape(ip)+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) { // without the address: the key is in it
			err = fmt.Errorf("proxycheck.io: %w", ue.Err)
		}
		return nil, err
	}
	defer resp.Body.Close()
	var body map[string]json.RawMessage
	_ = json.NewDecoder(resp.Body).Decode(&body)
	var status, msg string
	_ = json.Unmarshal(body["status"], &status)
	_ = json.Unmarshal(body["message"], &msg)
	if status == "denied" || status == "error" {
		return nil, &refusedError{cmp.Or(msg, status)}
	}
	if resp.StatusCode != http.StatusOK || body == nil {
		return nil, fmt.Errorf("proxycheck.io: HTTP %d", resp.StatusCode)
	}
	var rec struct {
		ASN      string `json:"asn"`
		Provider string `json:"provider"`
		Proxy    string `json:"proxy"`
		Type     string `json:"type"`
	}
	if (status != "ok" && status != "warning") || json.Unmarshal(body[ip], &rec) != nil {
		return nil, errProxycheck
	}
	a := pcAnswer{Org: rec.Provider, VPN: rec.Proxy == "yes"}
	a.ASN, _ = strconv.ParseInt(strings.TrimPrefix(strings.ToUpper(rec.ASN), "AS"), 10, 64)
	// proxycheck marks hosting ranges as type "Hosting" without proxy=yes.
	if strings.EqualFold(rec.Type, "hosting") {
		a.VPN = true
	}
	if a.VPN {
		a.Reason = "proxycheck_" + strings.ToLower(strings.ReplaceAll(rec.Type, " ", "_"))
	}
	return &a, nil
}

func (s *Service) apiKey(ctx context.Context) string {
	if s.st == nil {
		return ""
	}
	sealed, _ := s.st.Setting(ctx, keyField, "")
	if sealed == "" {
		return ""
	}
	k, err := s.box.Open(sealed)
	if err != nil {
		return ""
	}
	return k
}

// KeySet reports whether a proxycheck.io key is stored.
func (s *Service) KeySet(ctx context.Context) bool { return s.apiKey(ctx) != "" }

// keyTestIP is asked about to try a key: a public resolver's address.
const keyTestIP = "1.1.1.1"

// ErrKeyRefused: proxycheck.io does not take the key.
var ErrKeyRefused = errors.New("proxycheck.io refuses the key")

// SetKey tries the proxycheck.io key and stores it sealed ("" removes it).
func (s *Service) SetKey(ctx context.Context, key string) error {
	key = strings.TrimSpace(key)
	if key != "" {
		_, err := s.ask(ctx, keyTestIP, key)
		if r := (*refusedError)(nil); errors.As(err, &r) {
			return fmt.Errorf("%w: %s", ErrKeyRefused, r.msg)
		} else if err != nil {
			return err
		}
		key = s.box.Seal(key)
	}
	if err := s.st.SetSetting(ctx, keyField, key); err != nil {
		return err
	}
	s.uses.Forget(ctx, lastuse.Proxycheck)
	return nil
}

// ---- built-in list (geoip.HostingASN, geoip.HosterName) ----------------------------------

// Hosting reports whether ip belongs to a data centre / hoster (built-in list
// and hoster names only – no external lookup), with the network's name.
func (s *Service) Hosting(ip string) (bool, string) {
	if s == nil || !public(ip) {
		return false, ""
	}
	asn, org := s.geo.ASN(ip)
	if _, allowed := s.set.Get().VPNListed(int64(asn)); allowed {
		return false, org
	}
	return geoip.HostingNetwork(int64(asn), org), org
}
