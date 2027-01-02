package dns

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cloudflare"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
)

// The zone's settings behind a Cloudflare check (domains.CheckCloudflare
// asks the domain from outside; this reads what the API token may read) and
// the changes the panel offers to make. A change is one setting of one zone,
// made only when the owner asks for it, and named in the answer.

// Fixes the panel can make: the setting and the value it gets. A setting
// belongs to the whole zone: every change names the zone, and the page says
// before that it counts for every name in it.
var fixes = map[string]struct{ setting, to string }{
	"ssl_full":      {"ssl", "full"},
	"ssl_strict":    {"ssl", "strict"},
	"https_off":     {"always_use_https", "off"},
	"rocket_off":    {"rocket_loader", "off"},
	"security_norm": {"security_level", "medium"},
	"bots_off":      {"bot_fight_mode", "off"},
}

// ErrNoZone: the token sees no zone for the host.
var ErrNoZone = errors.New("the API token sees no zone for this domain")

// ErrNoFix: there is nothing (any more) to change.
var ErrNoFix = errors.New("this setting is already in order")

// ErrNoCert: this server has no certificate the asked encryption mode needs.
var ErrNoCert = errors.New("this server has no certificate for the name that this encryption mode needs")

// What this server answers on port 443 for a name (Service.cert).
const (
	CertValid   = "valid"   // a certificate for the name that a public authority issued and that is in date: "Full (strict)" works
	CertInvalid = "invalid" // a certificate Cloudflare's strict mode may refuse (self-signed, another name, out of date): "Full" works
	CertNone    = "none"    // no HTTPS for the name here: neither works
)

// originCert makes a TLS handshake with this server on port 443 for host
// (the core runs in the host network, next to the proxy that holds the
// certificates). A Cloudflare Origin CA certificate counts as CertInvalid
// here: only Cloudflare trusts it, and the panel does not know its issuer.
func originCert(ctx context.Context, host string) string { return certAt(ctx, host, certAddrs, nil) }

// certAddrs is where this server's own HTTPS is asked.
var certAddrs = []string{"127.0.0.1:443", "[::1]:443"}

func certAt(ctx context.Context, host string, addrs []string, roots *x509.CertPool) string {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	shake := func(addr string, verify bool) error {
		d := tls.Dialer{NetDialer: &net.Dialer{}, Config: &tls.Config{ServerName: host, RootCAs: roots, InsecureSkipVerify: !verify}}
		c, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			return err
		}
		return c.Close()
	}
	for _, addr := range addrs {
		if shake(addr, true) == nil {
			return CertValid
		}
		if shake(addr, false) == nil {
			return CertInvalid
		}
	}
	return CertNone
}

func (s *Service) zone(ctx context.Context, host string) (*cloudflare.Client, cloudflare.Zone, error) {
	c, err := s.client(ctx)
	if err != nil {
		return nil, cloudflare.Zone{}, err
	}
	zones, err := c.Zones(ctx)
	if err != nil {
		return nil, cloudflare.Zone{}, err
	}
	z, ok := cloudflare.ZoneFor(zones, host)
	if !ok {
		return nil, cloudflare.Zone{}, ErrNoZone
	}
	return c, z, nil
}

// ZoneReader reads the settings of the zones of one Cloudflare check: the
// token's zones are listed once and each zone is read once.
type ZoneReader struct {
	cert  func(ctx context.Context, host string) string
	c     *cloudflare.Client
	zones []cloudflare.Zone
	err   error
	read  map[string][]domains.Finding // by zone id
}

// ZoneReader starts a check's reading of zones.
func (s *Service) ZoneReader(ctx context.Context) *ZoneReader {
	z := &ZoneReader{read: map[string][]domains.Finding{}, cert: s.cert}
	if z.c, z.err = s.client(ctx); z.err == nil {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		z.zones, z.err = z.c.Zones(ctx)
	}
	return z
}

// Findings reads the settings of host's zone that matter for a panel behind
// Cloudflare. ErrNoDNS: no token; ErrNoZone: a token for other zones.
func (z *ZoneReader) Findings(ctx context.Context, host string) ([]domains.Finding, error) {
	if z.err != nil {
		return nil, z.err
	}
	zone, ok := cloudflare.ZoneFor(z.zones, host)
	if !ok {
		return nil, ErrNoZone
	}
	if _, ok := z.read[zone.ID]; !ok {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		z.read[zone.ID] = zoneFindings(ctx, z.c, zone)
	}
	return forHost(ctx, z.read[zone.ID], host, z.cert), nil
}

// forHost makes a zone's findings those of one name: the encryption mode
// that is offered is the one this server's certificate for the name allows –
// "Full (strict)" with a valid one, "Full" with another, and no change when
// this server does not answer HTTPS for the name at all (the finding's
// "cert" says which).
func forHost(ctx context.Context, zone []domains.Finding, host string, cert func(ctx context.Context, host string) string) []domains.Finding {
	out := make([]domains.Finding, len(zone))
	for i, f := range zone {
		if f.Key == "ssl_flexible" && f.Fix != nil {
			args := map[string]string{}
			for k, v := range f.Args {
				args[k] = v
			}
			f.Args = args
			f.Args["cert"] = cert(ctx, host)
			switch f.Args["cert"] {
			case CertValid:
				fix := *f.Fix
				fix.ID, fix.To = "ssl_strict", fixes["ssl_strict"].to
				f.Fix = &fix
			case CertNone:
				f.Fix = nil
			}
		}
		out[i] = f
	}
	return out
}

func zoneFindings(ctx context.Context, c *cloudflare.Client, z cloudflare.Zone) []domains.Finding {
	quiet := *c // reading more than the records is an extra: a refusal is a finding, not a failed token
	quiet.Done = nil
	c = &quiet
	var out []domains.Finding
	var lacks []string
	lack := func(err error, perm string) bool {
		if err == nil {
			return false
		}
		if cloudflare.Denied(err) && !slices.Contains(lacks, perm) {
			lacks = append(lacks, perm)
		}
		return true
	}
	add := func(level, key, fix, from string, args ...string) {
		f := domains.Finding{Key: key, Level: level}
		for i := 0; i+1 < len(args); i += 2 {
			if f.Args == nil {
				f.Args = map[string]string{}
			}
			f.Args[args[i]] = args[i+1]
		}
		if x, ok := fixes[fix]; ok {
			f.Fix = &domains.Fix{ID: fix, Zone: z.Name, Setting: x.setting, From: from, To: x.to}
		}
		out = append(out, f)
	}
	// a setting the plan does not let change gets no fix
	setting := func(id string) (string, bool, bool) {
		v, editable, err := c.Setting(ctx, z.ID, id)
		return v, editable, !lack(err, cloudflare.PermSettingsRead)
	}
	fixIf := func(ok bool, id string) string {
		if ok {
			return id
		}
		return ""
	}
	if v, editable, ok := setting("ssl"); ok && (v == "flexible" || v == "off") {
		// Automatic SSL/TLS would set the mode back: then it is changed by hand
		auto, _, _ := c.Setting(ctx, z.ID, "ssl_automatic_mode")
		add(domains.LevelBad, "ssl_flexible", fixIf(editable && auto != "auto", "ssl_full"), v, "mode", v)
	}
	if v, editable, ok := setting("always_use_https"); ok && v == "on" {
		add(domains.LevelWarn, "https_forced", fixIf(editable, "https_off"), v)
	}
	if v, editable, ok := setting("rocket_loader"); ok && v == "on" {
		add(domains.LevelWarn, "html_changed", fixIf(editable, "rocket_off"), v, "what", "rocket_loader")
	}
	if v, editable, ok := setting("security_level"); ok && v == "under_attack" {
		add(domains.LevelBad, "under_attack", fixIf(editable, "security_norm"), v)
	}
	if v, _, ok := setting("development_mode"); ok && v == "on" {
		add(domains.LevelInfo, "dev_mode", "", v)
	}
	if b, err := c.Bots(ctx, z.ID); !lack(err, cloudflare.PermBotsRead) && b.Stops() {
		add(domains.LevelWarn, "bot_fight", fixIf(b.FightMode, "bots_off"), "on")
	}
	if rules, err := c.Rules(ctx, z.ID, cloudflare.PhaseCache); !lack(err, cloudflare.PermCacheRead) {
		var all, keep []string
		for _, r := range rules {
			if r.Caches() {
				all = append(all, ruleName(r))
			}
			if r.Keeps() {
				keep = append(keep, ruleName(r))
			}
		}
		switch {
		case len(keep) > 0:
			add(domains.LevelWarn, "cache_rules_keep", "", "", "n", strconv.Itoa(len(keep)), "rules", strings.Join(keep, "; "))
		case len(all) > 0:
			add(domains.LevelInfo, "cache_rules", "", "", "n", strconv.Itoa(len(all)), "rules", strings.Join(all, "; "))
		}
	}
	if rules, err := c.Rules(ctx, z.ID, cloudflare.PhaseWAF); !lack(err, cloudflare.PermWAFRead) {
		var stop []string
		for _, r := range rules {
			if r.Stops() {
				stop = append(stop, ruleName(r))
			}
		}
		if len(stop) > 0 {
			add(domains.LevelInfo, "waf_rules", "", "", "n", strconv.Itoa(len(stop)), "rules", strings.Join(stop, "; "))
		}
	}
	if len(lacks) > 0 {
		add(domains.LevelInfo, "perm_missing", "", "", "permissions", strings.Join(lacks, ", "), "zone", z.Name)
	} else if len(out) == 0 {
		add(domains.LevelOK, "zone_ok", "", "", "zone", z.Name)
	}
	return out
}

// ruleName is how a rule is shown: its description, else its expression, cut short.
func ruleName(r cloudflare.Rule) string {
	n := strings.TrimSpace(r.Description)
	if n == "" {
		n = strings.TrimSpace(r.Expression)
	}
	if rs := []rune(n); len(rs) > 60 {
		n = string(rs[:60]) + "…"
	}
	return n
}

// ApplyFix makes one of the offered changes in host's zone and tells what it
// changed. The value is read again first: ErrNoFix when it is in order by now.
func (s *Service) ApplyFix(ctx context.Context, host, id string) (domains.Fix, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, z, err := s.zone(ctx, host)
	if err != nil {
		return domains.Fix{}, err
	}
	quiet := *c // a refused change says which permission is missing; the token for the records is not broken
	quiet.Done = nil
	// the encryption mode only as far as this server's certificate carries it
	if x := fixes[id]; x.setting == "ssl" {
		if cert := s.cert(ctx, host); cert == CertNone || id == "ssl_strict" && cert != CertValid {
			return domains.Fix{ID: id, Zone: z.Name, Setting: x.setting, To: x.to}, ErrNoCert
		}
	}
	return applyFix(ctx, &quiet, z, id)
}

// UploadLimit is the largest request body host's zone passes on to this
// server, in MB (the zone's setting "Maximum Upload Size"; its plan decides
// how large it can be). false: no token, or it may not read the setting.
func (s *Service) UploadLimit(ctx context.Context, host string) (int, bool) {
	s.mu.Lock()
	c, ok := s.uploads[host]
	s.mu.Unlock()
	if ok && time.Since(c.at) < 10*time.Minute {
		return c.mb, c.mb > 0
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	mb := 0
	if cl, z, err := s.zone(ctx, host); err == nil {
		quiet := *cl
		quiet.Done = nil
		if v, _, err := quiet.Setting(ctx, z.ID, "max_upload"); err == nil {
			mb, _ = strconv.Atoi(v)
		}
	}
	s.mu.Lock()
	if s.uploads == nil || len(s.uploads) > 200 {
		s.uploads = map[string]uploadLimit{}
	}
	s.uploads[host] = uploadLimit{mb: mb, at: time.Now()}
	s.mu.Unlock()
	return mb, mb > 0
}

// uploadLimit is a zone's upload limit as last read (0 = not known).
type uploadLimit struct {
	mb int
	at time.Time
}

// wrong are the values a fix replaces; any other value is left alone.
var wrong = map[string][]string{"ssl_full": {"flexible", "off"}, "ssl_strict": {"flexible", "off"}, "https_off": {"on"}, "rocket_off": {"on"}, "security_norm": {"under_attack"}}

func applyFix(ctx context.Context, c *cloudflare.Client, z cloudflare.Zone, id string) (domains.Fix, error) {
	x, ok := fixes[id]
	if !ok {
		return domains.Fix{}, errors.New("unknown fix")
	}
	fix := domains.Fix{ID: id, Zone: z.Name, Setting: x.setting, To: x.to}
	if id == "bots_off" {
		b, err := c.Bots(ctx, z.ID)
		if err != nil {
			return fix, err
		}
		if !b.FightMode {
			return fix, ErrNoFix
		}
		fix.From = "on"
		return fix, c.SetBotFight(ctx, z.ID, false)
	}
	cur, _, err := c.Setting(ctx, z.ID, x.setting)
	if err != nil {
		return fix, err
	}
	fix.From = cur
	if !slices.Contains(wrong[id], cur) {
		return fix, ErrNoFix
	}
	return fix, c.SetSetting(ctx, z.ID, x.setting, x.to)
}

// FixPermission is the permission the token needs for a fix.
func FixPermission(id string) string {
	if id == "bots_off" {
		return cloudflare.PermBotsEdit
	}
	return cloudflare.PermSettingsEdit
}
