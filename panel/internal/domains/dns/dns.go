// Package dns keeps the domains' DNS records at Cloudflare (main server and
// load balancer addresses, the main server's move on a takeover). Panel side:
// the player API only reads the domains (package domains).
package dns

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cloudflare"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/lastuse"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	cfTokenKey = "cloudflare_token_enc" // sealed API token
	mainIPKey  = "dns_main_ip"          // address of the main server for its records
)

// ErrNoDNS: no Cloudflare token is set.
var ErrNoDNS = errors.New("Cloudflare is not connected")

// Service manages the records (without a box: Cloudflare is off).
type Service struct {
	st         *store.Store
	doms       *domains.Service // its cache is dropped when a record changes
	box        *secure.Box      // seals the Cloudflare token
	cfBase     string           // "" = the real API
	publicHost string           // host of PUBLIC_URL
	uses       *lastuse.Tracker // how Cloudflare answered last (Settings › Integrations)

	mu     sync.Mutex
	unread []string  // the zones whose records the token may not read (refused),
	readAt time.Time // and when that was asked

	uploads map[string]uploadLimit // by host: the zone's upload limit (zone.go)
	// cert tells what this server answers on port 443 for a name (zone.go)
	cert func(ctx context.Context, host string) string
}

// SetUses plugs in what remembers the last use.
func (s *Service) SetUses(t *lastuse.Tracker) { s.uses = t }

// note keeps how a call went. A read that works does not hide that the last
// change was refused.
func (s *Service) note(method string, err error) {
	if err == nil && method == http.MethodGet && s.uses.Last(context.Background(), lastuse.Cloudflare).Problem == cloudflare.ProblemDNS {
		return
	}
	s.uses.Note(lastuse.Cloudflare, err, cloudflare.Problem(err))
}

func New(st *store.Store, doms *domains.Service, box *secure.Box, base, publicURL string) *Service {
	s := &Service{st: st, doms: doms, box: box, cfBase: base, cert: originCert}
	if u, err := url.Parse(publicURL); err == nil && u.Host != "" {
		s.publicHost = domains.HostOnly(u.Host)
	}
	return s
}

func (s *Service) client(ctx context.Context) (*cloudflare.Client, error) {
	if s.box == nil {
		return nil, ErrNoDNS
	}
	sealed, _ := s.st.Setting(ctx, cfTokenKey, "")
	if sealed == "" {
		return nil, ErrNoDNS
	}
	tok, err := s.box.Open(sealed)
	if err != nil || tok == "" {
		return nil, ErrNoDNS
	}
	c := cloudflare.New(tok, s.cfBase)
	c.Done = s.note
	return c, nil
}

// DNSConnected tells whether a Cloudflare token is stored (no API call).
func (s *Service) DNSConnected(ctx context.Context) bool {
	_, err := s.client(ctx)
	return err == nil
}

// DNSStatus tells whether Cloudflare is connected, its zones and the main server's address.
type DNSStatus struct {
	Connected bool              `json:"connected"`
	Zones     []cloudflare.Zone `json:"zones"`
	Refused   []string          `json:"refused_zones"` // zones whose DNS records the token may not read
	MainIP    string            `json:"main_ip"`       // set by hand
	MainGuess string            `json:"main_guess"`    // from the PUBLIC_URL host
	Error     string            `json:"error,omitempty"`
	Problem   string            `json:"problem,omitempty"`    // what the token lacks (cloudflare.Problem)
	BlockedIP string            `json:"blocked_ip,omitempty"` // the token's IP filter refuses this address of the server
}

func (s *Service) DNSStatus(ctx context.Context) DNSStatus {
	st := DNSStatus{Zones: []cloudflare.Zone{}, Refused: []string{}}
	st.MainIP, _ = s.st.Setting(ctx, mainIPKey, "")
	st.MainGuess = s.guessMainIP(ctx)
	c, err := s.client(ctx)
	if err != nil {
		return st
	}
	st.Connected = true
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if zones, err := c.Zones(ctx); err != nil {
		st.Error, st.Problem, st.BlockedIP = err.Error(), cloudflare.Problem(err), cloudflare.BlockedIP(err)
	} else {
		st.Zones = zones
		st.Refused = s.refused(ctx, c, zones)
		if u := s.uses.Last(ctx, lastuse.Cloudflare); u.Problem == cloudflare.ProblemDNS { // the last change of a record
			st.Error, st.Problem = u.Error, u.Problem
		}
	}
	return st
}

// refused names the zones whose records the token may not read. That it may
// read all is asked again after ten minutes, else after one: the operator
// may just be adding the permission.
func (s *Service) refused(ctx context.Context, c *cloudflare.Client, zones []cloudflare.Zone) []string {
	s.mu.Lock()
	age, known := time.Since(s.readAt), s.unread
	s.mu.Unlock()
	if age < time.Minute || len(known) == 0 && age < 10*time.Minute {
		return append([]string{}, known...)
	}
	out := []string{}
	for _, z := range c.Refused(ctx, zones) {
		out = append(out, z.Name)
	}
	if ctx.Err() == nil {
		s.mu.Lock()
		s.unread, s.readAt = out, time.Now()
		s.mu.Unlock()
	}
	return out
}

// SetDNSToken checks and stores the API token ("" disconnects).
func (s *Service) SetDNSToken(ctx context.Context, token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		if err := s.st.SetSetting(ctx, cfTokenKey, ""); err != nil {
			return err
		}
		s.uses.Forget(ctx, lastuse.Cloudflare)
		return nil
	}
	if s.box == nil {
		return ErrNoDNS
	}
	vctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := cloudflare.New(token, s.cfBase).Verify(vctx); err != nil {
		return err
	}
	if err := s.st.SetSetting(ctx, cfTokenKey, s.box.Seal(token)); err != nil {
		return err
	}
	s.mu.Lock()
	s.unread, s.readAt = nil, time.Time{}
	s.mu.Unlock()
	s.uses.Forget(ctx, lastuse.Cloudflare)
	return nil
}

// SetMainIP sets the main server's public address for its records ("" = from PUBLIC_URL).
func (s *Service) SetMainIP(ctx context.Context, ip string) error {
	ip = strings.TrimSpace(ip)
	if ip != "" && net.ParseIP(ip) == nil {
		return errors.New("main_ip must be an IP address")
	}
	return s.st.SetSetting(ctx, mainIPKey, ip)
}

func (s *Service) guessMainIP(ctx context.Context) string {
	if s.publicHost == "" {
		return ""
	}
	if net.ParseIP(s.publicHost) != nil {
		return s.publicHost
	}
	var r net.Resolver
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, _ := r.LookupHost(ctx, s.publicHost)
	for _, ip := range ips {
		if net.ParseIP(ip).To4() != nil {
			return ip
		}
	}
	if len(ips) > 0 {
		return ips[0]
	}
	return ""
}

// targetIP is the address a domain's record points to: the main server's.
func (s *Service) targetIP(ctx context.Context, d *store.Domain) (string, error) {
	if ip, _ := s.st.Setting(ctx, mainIPKey, ""); ip != "" {
		return ip, nil
	}
	if ip := s.guessMainIP(ctx); ip != "" {
		return ip, nil
	}
	return "", errors.New("set the main server's IP in the Cloudflare settings")
}

// SyncDNS creates or updates the record of a managed domain, or removes the
// record the panel made when the domain is no longer managed. The result is
// stored with the domain.
func (s *Service) SyncDNS(ctx context.Context, d *store.Domain) error {
	if !d.DNSManaged {
		if d.CFRecordID == "" {
			return nil
		}
		return s.RemoveDNS(ctx, d)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	fail := func(err error) error {
		_ = s.st.SetDomainDNS(ctx, d.ID, d.CFZoneID, d.CFRecordID, d.DNSCreated, d.DNSTarget, err.Error())
		return err
	}
	c, err := s.client(ctx)
	if err != nil {
		return fail(err)
	}
	zones, err := c.Zones(ctx)
	if err != nil {
		return fail(err)
	}
	z, ok := cloudflare.ZoneFor(zones, d.Host)
	if !ok {
		return fail(errors.New("no Cloudflare zone for " + d.Host))
	}
	ip, err := s.targetIP(ctx, d)
	if err != nil {
		return fail(err)
	}
	rec := cloudflare.Known{ID: d.CFRecordID, Created: d.DNSCreated}
	if z.ID != d.CFZoneID {
		rec = cloudflare.Known{}
	}
	rec, err = c.UpsertA(ctx, z.ID, d.Host, ip, rec)
	if err != nil {
		return fail(err)
	}
	s.doms.Invalidate()
	s.uses.Note(lastuse.Cloudflare, nil, "") // the record is in order, also when only reading it was needed
	return s.st.SetDomainDNS(ctx, d.ID, z.ID, rec.ID, rec.Created, ip, "")
}

// RemoveDNS deletes the record the panel created for the domain. A record
// that was there before stays at Cloudflare; the panel only forgets it.
func (s *Service) RemoveDNS(ctx context.Context, d *store.Domain) error {
	if d.CFRecordID == "" || d.CFZoneID == "" {
		return nil
	}
	if !d.DNSCreated {
		return s.st.SetDomainDNS(ctx, d.ID, "", "", false, "", "")
	}
	c, err := s.client(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := c.Delete(ctx, d.CFZoneID, d.CFRecordID); err != nil {
		_ = s.st.SetDomainDNS(ctx, d.ID, d.CFZoneID, d.CFRecordID, d.DNSCreated, d.DNSTarget, err.Error())
		return err
	}
	return s.st.SetDomainDNS(ctx, d.ID, "", "", false, "", "")
}

// Cloudflare returns the API client when a token is set.
func (s *Service) Cloudflare(ctx context.Context) (*cloudflare.Client, error) { return s.client(ctx) }
