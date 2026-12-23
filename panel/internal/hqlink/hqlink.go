// Package hqlink links the panel to an IPTV OS account (K-229 / plan 22 WP1).
//
// Linking is the owner's choice (Settings › IPTV OS account; the same button
// on the dashboard after the installation, K-138). A panel that is not linked
// sends nothing to IPTV OS, ever (K-03, K-117): this package makes no request
// until the owner presses "Link to your account", and none after "Unlink".
//
// The link is a device-code flow: the panel asks IPTV OS (HQ_URL, by default
// https://iptv-os.com) for a short code, the owner enters it in their account
// on the site and approves it, and the panel – polling – gets a token of its
// own. The account's password never passes through the panel. The panel
// proves its own key at the start (an Ed25519 signature), so the link is
// bound to this installation.
//
// Kept in DATA_DIR/hq-link (left out of backups, internal/backup): the
// panel's ID and its key, and the token – the key and the token sealed with
// SECRET_KEY. A backup restored on another server is therefore not linked; its
// owner links it again (plan 22 §3).
//
// A linked panel reports once a day (and when the owner presses "Report now")
// exactly the fields of Report: its version, its modules and the counts of
// Usage (K-179). No names, addresses, lines' data or viewers' data.
// IPTV OS never calls the panel (K-04); an unlink on the site is seen at the
// next report (401) and the panel shows itself as not linked.
package hqlink

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/secure"
)

// DefaultHQ is where an installation links to unless HQ_URL says otherwise.
const DefaultHQ = "https://iptv-os.com"

// Dir is the folder under DATA_DIR that holds the link (the backup skips it).
const Dir = "hq-link"

// ReportEvery: a linked panel reports once a day.
const ReportEvery = 24 * time.Hour

// Usage: the counts a linked panel sends (K-179). Numbers only; HQ keeps
// these fields and nothing else.
type Usage struct {
	Lines         int64 `json:"lines"`          // every line
	LinesActive   int64 `json:"lines_active"`   // active and not expired
	Resellers     int64 `json:"resellers"`      // reseller accounts of every level
	StreamServers int64 `json:"stream_servers"` // active stream servers (load balancers)
	Viewers       int64 `json:"viewers"`        // viewers watching now
}

// Report is the whole body of a report: the list the privacy text names.
type Report struct {
	Version string   `json:"version"`
	Modules []string `json:"modules"` // the paid modules running on this panel (their keys, from the entitlement)
	Usage   Usage    `json:"usage"`
}

// SentFields: the report's fields as the page lists them (what leaves the panel).
var SentFields = []string{"panel_id", "version", "modules", "usage.lines", "usage.lines_active", "usage.resellers", "usage.stream_servers", "usage.viewers"}

// Pending is an open link request as the page shows it.
type Pending struct {
	UserCode                string    `json:"user_code"`
	VerificationURI         string    `json:"verification_uri"`
	VerificationURIComplete string    `json:"verification_uri_complete"`
	ExpiresAt               time.Time `json:"expires_at"`
}

// Status is what Settings › IPTV OS account shows.
type Status struct {
	Configured   bool       `json:"configured"` // HQ_URL is usable (https, or HQ_ALLOW_HTTP for a dev machine)
	HQ           string     `json:"hq"`
	PanelID      string     `json:"panel_id,omitempty"`
	Linked       bool       `json:"linked"`
	Account      string     `json:"account,omitempty"`
	LinkedAt     *time.Time `json:"linked_at,omitempty"`
	LastReportAt *time.Time `json:"last_report_at,omitempty"`
	LastError    string     `json:"last_error,omitempty"` // a code: hq_unreachable, denied, expired, unlinked_remote, rate_limited, https_required, clock_skew, key_changed, failed
	Pending      *Pending   `json:"pending,omitempty"`
	Sends        []string   `json:"sends"`
	// Entitlement: the paid modules this panel may run, from IPTV OS's signed document (entitlement.go)
	Entitlement EntitlementStatus `json:"entitlement"`
}

type identity struct {
	PanelID string `json:"panel_id"`
	Key     string `json:"key"` // the Ed25519 seed, sealed
}

type link struct {
	Token        string     `json:"token"` // sealed
	LinkID       int64      `json:"link_id"`
	Account      string     `json:"account"`
	LinkedAt     time.Time  `json:"linked_at"`
	LastReportAt *time.Time `json:"last_report_at,omitempty"`
}

// Service holds the link of this installation.
type Service struct {
	hq, version string
	dir         string
	box         *secure.Box
	usage       func(context.Context) (Usage, error)
	http        *http.Client
	cfgErr      error

	mu      sync.Mutex
	id      *identity
	link    *link
	lastErr string
	pending *Pending
	cancel  context.CancelFunc // the poll of the open request
	gen     int                // bumped by Start, Cancel and Unlink: a request that is no longer the newest is dropped
	wake    chan struct{}

	// the module entitlement (entitlement.go)
	entKey      ed25519.PublicKey
	ent         *entState
	entBase     time.Time    // the monotonic reading when ent.HighWater was set (clock)
	entParsed   *Entitlement // ent.Document checked (current)
	entParsedOf string
	entErr      string
	now         func() time.Time // the clock (tests move it)

	lastCat *Catalogue // the store's last good answer (store.go), kept in memory only
}

// New: hq is HQ_URL ("" = DefaultHQ); allowHTTP lets a dev machine use
// http:// (HQ_ALLOW_HTTP=1) – a real panel only talks to IPTV OS over TLS.
func New(hq string, allowHTTP bool, dataDir string, box *secure.Box, version string, usage func(context.Context) (Usage, error)) *Service {
	if hq == "" {
		hq = DefaultHQ
	}
	s := &Service{hq: hq, version: version, dir: filepath.Join(dataDir, Dir), box: box, usage: usage, wake: make(chan struct{}, 1), now: time.Now}
	u, err := url.Parse(hq)
	switch {
	case err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "":
		s.cfgErr = errors.New("HQ_URL must be a plain address like https://iptv-os.com")
	case u.Scheme != "https" && !(u.Scheme == "http" && allowHTTP):
		s.cfgErr = errors.New("HQ_URL must use https")
	default:
		s.hq = u.Scheme + "://" + strings.ToLower(u.Host)
		if s.hq == DefaultHQ+":443" {
			s.hq = DefaultHQ
		}
	}
	s.http = &http.Client{
		Timeout: 20 * time.Second,
		// never follow a redirect: it could lead off TLS or to another host
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	s.load()
	s.loadEntitlement()
	_ = s.SetEntitlementKey("") // the built-in key for iptv-os.com; main sets HQ_ENTITLEMENT_KEY for another HQ
	return s
}

// ConfigError: why the link cannot be used (nil: it can).
func (s *Service) ConfigError() error { return s.cfgErr }

func (s *Service) path(name string) string { return filepath.Join(s.dir, name) }

func (s *Service) load() {
	// files that do not open (another SECRET_KEY: a backup restored elsewhere, or damage) count as none; the
	// page says so – the account still lists the old link until it is unlinked there
	if b, err := os.ReadFile(s.path("identity.json")); err == nil {
		var id identity
		if json.Unmarshal(b, &id) == nil && len(id.PanelID) == 32 {
			if _, err := s.box.Open(id.Key); err == nil {
				s.id = &id
			}
		}
		if s.id == nil {
			s.lastErr = "key_changed"
		}
	}
	if b, err := os.ReadFile(s.path("link.json")); err == nil {
		var l link
		if s.id != nil && json.Unmarshal(b, &l) == nil {
			if _, err := s.box.Open(l.Token); err == nil {
				s.link = &l
			}
		}
		if s.link == nil {
			s.lastErr = "key_changed"
		}
	}
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	tmp := path + ".tmp"
	_ = os.Remove(tmp) // a left-over keeps its own mode: always a new file
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// PanelIDOf: the panel's ID – the first 32 hex characters of the SHA-256 of
// its public key (IPTV OS checks it at the link's start: nobody can claim
// another panel's ID, its modules or its trial).
func PanelIDOf(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return hex.EncodeToString(h[:])[:32]
}

// ensureID: the panel's ID and key, made once (s.mu held). An ID of before the
// rule above (a random one, never sold on) becomes the key's.
func (s *Service) ensureID() (*identity, ed25519.PrivateKey, error) {
	if s.id == nil {
		seed := make([]byte, ed25519.SeedSize)
		if _, err := rand.Read(seed); err != nil {
			return nil, nil, err
		}
		key := ed25519.NewKeyFromSeed(seed)
		id := &identity{PanelID: PanelIDOf(key.Public().(ed25519.PublicKey)), Key: s.box.Seal(base64.StdEncoding.EncodeToString(seed))}
		if err := writeJSON(s.path("identity.json"), id); err != nil {
			return nil, nil, err
		}
		s.id = id
	}
	raw, err := s.box.Open(s.id.Key)
	if err != nil {
		return nil, nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, nil, errors.New("hqlink: bad key")
	}
	key := ed25519.NewKeyFromSeed(seed)
	if want := PanelIDOf(key.Public().(ed25519.PublicKey)); s.id.PanelID != want {
		id := &identity{PanelID: want, Key: s.id.Key}
		if err := writeJSON(s.path("identity.json"), id); err != nil {
			return nil, nil, err
		}
		s.id = id
	}
	return s.id, key, nil
}

// Status: the link as the page shows it. Makes no request.
func (s *Service) Status() Status {
	st := s.linkStatus()
	st.Entitlement = s.Entitlements()
	return st
}

func (s *Service) linkStatus() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{Configured: s.cfgErr == nil, HQ: s.hq, LastError: s.lastErr, Sends: SentFields}
	if s.id != nil {
		st.PanelID = s.id.PanelID
	}
	if s.link != nil {
		st.Linked, st.Account = true, s.link.Account
		at := s.link.LinkedAt
		st.LinkedAt, st.LastReportAt = &at, s.link.LastReportAt
	}
	if s.pending != nil && time.Now().Before(s.pending.ExpiresAt) {
		p := *s.pending
		st.Pending = &p
	}
	return st
}

// Linked tells whether the panel is linked (no request).
func (s *Service) Linked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.link != nil
}

// apiError is HQ's refusal: {"error": {"code", "message"}}.
type apiError struct {
	Status int
	Code   string
}

func (e *apiError) Error() string { return fmt.Sprintf("hq: %d %s", e.Status, e.Code) }

// call sends one request to HQ. token "" = none.
func (s *Service) call(ctx context.Context, path, token string, body, out any) error {
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.hq+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "iptvos-panel/"+s.version)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20)) // the store's catalogue carries five languages' texts
	if resp.StatusCode < 200 || resp.StatusCode > 299 {    // 201 Created too (a module's create)
		var e struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		return &apiError{Status: resp.StatusCode, Code: e.Error.Code}
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// errCode: the code the page shows for an error of a call.
func errCode(err error) string {
	var ae *apiError
	if errors.As(err, &ae) {
		switch ae.Code {
		case "rate_limited", "https_required", "clock_skew":
			return ae.Code
		case "unlinked", "unauthorized":
			return "unlinked_remote"
		case "access_denied":
			return "denied"
		case "expired_token":
			return "expired"
		}
		return "failed"
	}
	return "hq_unreachable"
}

// ErrLinked: Start on a linked panel. ErrSuperseded: another Start, a Cancel
// or an Unlink came while this Start waited for IPTV OS. ErrNotLinked: a
// report from a panel that is not linked (nothing was sent).
var (
	ErrLinked     = errors.New("hqlink: already linked")
	ErrSuperseded = errors.New("hqlink: replaced by a newer request")
	ErrNotLinked  = errors.New("hqlink: not linked")
)

// Start asks HQ for a code and polls in the background until the owner
// approves or declines it, or it runs out. The first request this package
// makes on a panel is this one, on the owner's click.
func (s *Service) Start(ctx context.Context) (*Pending, error) {
	if s.cfgErr != nil {
		return nil, s.cfgErr
	}
	s.mu.Lock()
	if s.link != nil {
		s.mu.Unlock()
		return nil, ErrLinked
	}
	s.dropPending() // a new code replaces the open one
	s.gen++
	gen := s.gen
	id, key, err := s.ensureID()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	pub := base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
	ts := time.Now().Unix()
	sig := ed25519.Sign(key, signedMessage(s.hq, id.PanelID, pub, ts))
	var out struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		ExpiresIn               int    `json:"expires_in"`
		Interval                int    `json:"interval"`
	}
	err = s.call(ctx, "/api/panel/v1/link/start", "", map[string]any{
		"panel_id": id.PanelID, "public_key": pub, "ts": ts, "sig": base64.StdEncoding.EncodeToString(sig), "version": s.version}, &out)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gen != gen || s.link != nil { // a newer Start, a Cancel or an Unlink meanwhile: this code is not used (it runs out on its own)
		return nil, ErrSuperseded
	}
	if err != nil {
		s.lastErr = errCode(err)
		return nil, err
	}
	// the page links to the site: only an address of HQ itself
	if !sameOrigin(s.hq, out.VerificationURI) || !sameOrigin(s.hq, out.VerificationURIComplete) {
		out.VerificationURI, out.VerificationURIComplete = s.hq+"/marketplace/link", s.hq+"/marketplace/link?code="+url.QueryEscape(out.UserCode)
	}
	p := &Pending{UserCode: out.UserCode, VerificationURI: out.VerificationURI, VerificationURIComplete: out.VerificationURIComplete,
		ExpiresAt: time.Now().Add(time.Duration(min(max(out.ExpiresIn, 60), 1800)) * time.Second)}
	s.pending, s.lastErr = p, ""
	pctx, cancel := context.WithDeadline(context.Background(), p.ExpiresAt)
	s.cancel = cancel
	go s.poll(pctx, out.DeviceCode, time.Duration(min(max(out.Interval, 2), 60))*time.Second, p)
	cp := *p
	return &cp, nil
}

func sameOrigin(base, u string) bool {
	b, err1 := url.Parse(base)
	x, err2 := url.Parse(u)
	return err1 == nil && err2 == nil && b.Scheme == x.Scheme && b.Host == x.Host
}

// signedMessage: what the panel signs at the start (the same text as HQ's
// linkSignedMessage): for this HQ only (its origin), within ten minutes.
func signedMessage(origin, panelID, publicKey string, ts int64) []byte {
	return []byte("iptvos-panel-link-v1\n" + origin + "\n" + panelID + "\n" + publicKey + "\n" + strconv.FormatInt(ts, 10))
}

func (s *Service) poll(ctx context.Context, device string, every time.Duration, p *Pending) {
	defer func() {
		s.mu.Lock()
		if s.pending == p {
			s.pending, s.cancel = nil, nil
		}
		s.mu.Unlock()
	}()
	for {
		select {
		case <-ctx.Done():
			s.mu.Lock()
			if s.pending == p && ctx.Err() == context.DeadlineExceeded {
				s.lastErr = "expired"
			}
			s.mu.Unlock()
			return
		case <-time.After(every):
		}
		var out struct {
			Token   string `json:"token"`
			LinkID  int64  `json:"link_id"`
			Account string `json:"account"`
		}
		err := s.call(ctx, "/api/panel/v1/link/poll", "", map[string]string{"device_code": device}, &out)
		var ae *apiError
		if errors.As(err, &ae) {
			switch ae.Code {
			case "authorization_pending":
				continue
			case "slow_down":
				every += 5 * time.Second
				continue
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				continue // cancelled or ran out: the loop's top says which
			}
			if ae == nil { // the network: try again at the next turn
				continue
			}
			s.mu.Lock()
			if s.pending == p {
				s.lastErr = errCode(err)
			}
			s.mu.Unlock()
			return
		}
		if out.Token == "" {
			continue
		}
		s.mu.Lock()
		if s.pending != p { // cancelled meanwhile: the token is handed back, so the account does not keep a link nobody uses
			s.mu.Unlock()
			s.giveBack(out.Token)
			return
		}
		l := &link{Token: s.box.Seal(out.Token), LinkID: out.LinkID, Account: out.Account, LinkedAt: time.Now().UTC()}
		if err := writeJSON(s.path("link.json"), l); err != nil {
			s.lastErr = "failed"
			s.mu.Unlock()
			s.giveBack(out.Token)
			return
		}
		s.link, s.lastErr = l, ""
		s.mu.Unlock()
		s.Wake() // the first report at once
		return
	}
}

// giveBack revokes a token the panel will not keep (the request was
// cancelled while the owner approved it). The owner started that request.
func (s *Service) giveBack(token string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = s.call(ctx, "/api/panel/v1/unlink", token, map[string]any{}, nil)
}

// dropPending ends the open request's poll (s.mu held).
func (s *Service) dropPending() {
	if s.cancel != nil {
		s.cancel()
	}
	s.cancel, s.pending = nil, nil
}

// Cancel drops the open request (its code no longer links this panel).
func (s *Service) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gen++
	s.dropPending()
}

// token: the link's token (s.mu held; "" = none).
func (s *Service) token() string {
	if s.link == nil {
		return ""
	}
	t, err := s.box.Open(s.link.Token)
	if err != nil {
		return ""
	}
	return t
}

// forget drops the link here (s.mu held).
func (s *Service) forget() {
	s.link, s.lastCat = nil, nil
	_ = os.Remove(s.path("link.json"))
}

// Unlink tells HQ (which revokes the token) and forgets the link here. The
// link is forgotten even when HQ cannot be reached; the returned error then
// says so (the account still lists the panel until it is unlinked there).
func (s *Service) Unlink(ctx context.Context) error {
	s.mu.Lock()
	tok := s.token()
	s.forget()
	s.gen++
	s.dropPending()
	s.lastErr, s.entErr = "", ""
	s.mu.Unlock()
	if tok == "" {
		return nil
	}
	err := s.call(ctx, "/api/panel/v1/unlink", tok, map[string]any{}, nil)
	var ae *apiError
	if errors.As(err, &ae) && (ae.Code == "unlinked" || ae.Status == http.StatusUnauthorized) {
		return nil // HQ had revoked it already
	}
	return err
}

// ReportNow sends the report (a linked panel only). A 401 means the link
// was revoked on the site: the panel forgets it.
func (s *Service) ReportNow(ctx context.Context) error {
	s.mu.Lock()
	tok := s.token()
	s.mu.Unlock()
	if tok == "" {
		return ErrNotLinked // not linked: nothing is sent, ever
	}
	rep := Report{Version: s.version, Modules: s.ActiveKeys()}
	if s.usage != nil {
		u, err := s.usage(ctx)
		if err != nil { // the panel's own database: nothing sent, the page says it failed
			s.mu.Lock()
			s.lastErr = "failed"
			s.mu.Unlock()
			return err
		}
		rep.Usage = u
	}
	var out struct {
		Account string `json:"account"`
	}
	err := s.call(ctx, "/api/panel/v1/report", tok, rep, &out)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.link == nil || s.token() != tok { // unlinked meanwhile
		return nil
	}
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == http.StatusUnauthorized {
		s.forget()
		s.lastErr = "unlinked_remote"
		return err
	}
	if err != nil {
		s.lastErr = errCode(err)
		return err
	}
	now := time.Now().UTC()
	s.link.LastReportAt, s.lastErr = &now, ""
	if out.Account != "" {
		s.link.Account = out.Account
	}
	return writeJSON(s.path("link.json"), s.link)
}

// Wake sends the report at once (after linking).
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run reports and fetches the module entitlement once a day while the panel
// is linked; an unlinked panel's loop only waits (and keeps the newest time
// seen of its last document, hourly, without any request).
func (s *Service) Run(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.saveClock()
			}
		}
	}()
	next := time.Minute // the first report a minute after the start
	for {
		select {
		case <-ctx.Done():
			s.Cancel()
			return
		case <-s.wake:
		case <-time.After(next):
		}
		next = ReportEvery
		if s.Linked() {
			if err := s.ReportNow(ctx); err != nil && !errors.Is(err, ErrNotLinked) {
				next = time.Hour // HQ unreachable: try again in an hour
			}
		}
		if s.Linked() {
			if err := s.RefreshEntitlement(ctx); err != nil && !errors.Is(err, ErrNotLinked) && !errors.Is(err, ErrNoKey) {
				next = time.Hour
			}
		}
	}
}
