package hqlink

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"
)

// The module entitlement (K-229 / plan 22 WP2). A linked panel asks IPTV OS
// once a day (with its report, and when the owner presses Refresh) which paid
// modules it may run. The answer is a document IPTV OS signs (PASETO
// v4.public, Ed25519) for this panel's ID: the modules, each with its end, and
// the document's own end – 14 days after it was issued. The panel keeps the
// last good document in DATA_DIR/hq-link/entitlement.json (out of backups like
// the rest of the link) and goes by it:
//
//   - a module runs until the earlier of its end and the document's end;
//   - from the document's warning time (day 7) the panel warns that it could not
//     reach IPTV OS (K-112, plan 03 MOD-4);
//   - when the document runs out every module stops – a panel that cannot reach
//     IPTV OS keeps its modules 14 days, also after it was unlinked;
//   - a newer document replaces an older one, never the other way round; the
//     clock the checks use never goes back behind the newest time seen (the
//     document's issue time or an earlier check), so turning the server's clock
//     back does not stretch a document.
//
// The document is checked against IPTV OS's entitlement key built into the
// panel (entitlement-signing.pub; HQ_ENTITLEMENT_KEY only for a panel linked to
// another HQ than iptv-os.com, i.e. a development HQ). Without a key nothing is
// fetched and no module runs.

// EntitlementType is the document's typ.
const EntitlementType = "iptvos-entitlement-v1"

const (
	entitlementFile = "entitlement.json"
	entitlementMax  = 15 * 24 * time.Hour // a longer document is not ours
)

//go:embed entitlement-signing.pub
var builtinEntitlementKey string

// EntitledModule is one module of the document.
type EntitledModule struct {
	Key   string         `json:"key"`
	Until time.Time      `json:"until"`
	Trial bool           `json:"trial,omitempty"`
	Quota map[string]int `json:"quota,omitempty"`
	Sub   int64          `json:"sub"`
	// Package: the module's code ships in the package with modules (K-111,
	// WP3), not in the open one; the panel offers the switch (package.go).
	Package bool `json:"pkg,omitempty"`
}

// Entitlement is the signed document's message.
type Entitlement struct {
	Type      string           `json:"typ"`
	Issuer    string           `json:"iss"`
	PanelID   string           `json:"sub"`
	Account   int64            `json:"acc"`
	Link      int64            `json:"lnk"`
	IssuedAt  time.Time        `json:"iat"`
	WarnAt    time.Time        `json:"wrn"`
	ExpiresAt time.Time        `json:"exp"`
	ID        string           `json:"jti"`
	Modules   []EntitledModule `json:"modules"`
}

// ActiveModule: a module the panel runs now, and until when.
type ActiveModule struct {
	Sub   int64          `json:"sub,omitempty"` // subscription identity for store display only
	Key   string         `json:"key"`
	Until time.Time      `json:"until"` // the earlier of its own end and the document's
	Ends  time.Time      `json:"ends"`  // its own end: the document is renewed until then
	Trial bool           `json:"trial"`
	Quota map[string]int `json:"quota"`
	// Package: its code is in the package with modules only.
	Package bool `json:"package"`
}

// EntitlementStatus: what the panel knows about its modules (no request).
type EntitlementStatus struct {
	KeyMissing bool           `json:"key_missing,omitempty"` // no entitlement key: no module can run
	IssuedAt   *time.Time     `json:"issued_at,omitempty"`
	WarnAt     *time.Time     `json:"warn_at,omitempty"`
	ExpiresAt  *time.Time     `json:"expires_at,omitempty"`
	Warning    bool           `json:"warning"` // not refreshed for 7 days: the panel says so
	Expired    bool           `json:"expired"` // the last document ran out: every module is off
	FetchedAt  *time.Time     `json:"fetched_at,omitempty"`
	LastError  string         `json:"last_error,omitempty"` // hq_unreachable, unlinked_remote, no_key, bad_document, clock_skew, failed
	Modules    []ActiveModule `json:"modules"`
}

type entState struct {
	Document  string    `json:"document"`
	FetchedAt time.Time `json:"fetched_at"`
	HighWater time.Time `json:"high_water"` // the newest time a check saw
}

// ParseEntitlementKey reads an Ed25519 public key: PEM (PUBLIC KEY) or the raw 32 bytes in base64.
func ParseEntitlementKey(s string) (ed25519.PublicKey, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if blk, _ := pem.Decode([]byte(s)); blk != nil {
		k, err := x509.ParsePKIXPublicKey(blk.Bytes)
		if err != nil {
			return nil, err
		}
		if ek, ok := k.(ed25519.PublicKey); ok {
			return ek, nil
		}
		return nil, errors.New("hqlink: not an Ed25519 key")
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("hqlink: the entitlement key is PEM or 32 bytes in base64")
	}
	return ed25519.PublicKey(raw), nil
}

// SetEntitlementKey picks the key documents are checked with: the built-in one
// for iptv-os.com; env (HQ_ENTITLEMENT_KEY) only for another HQ – a development
// HQ signs with its own key, and a panel of iptv-os.com cannot be pointed at
// another key.
func (s *Service) SetEntitlementKey(env string) error {
	src := builtinEntitlementKey
	if s.hq != DefaultHQ { // New writes iptv-os.com's variants (port 443, upper case) as DefaultHQ
		src = env
	}
	k, err := ParseEntitlementKey(src)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.entKey = k
	s.mu.Unlock()
	return nil
}

// pasetoVerify checks a v4.public token (no footer) and returns its message.
func pasetoVerify(key ed25519.PublicKey, token string) ([]byte, error) {
	const header = "v4.public."
	body, ok := strings.CutPrefix(token, header)
	if !ok || strings.Contains(body, ".") || len(key) != ed25519.PublicKeySize {
		return nil, errBadDocument
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(body)
	if err != nil || len(raw) < ed25519.SignatureSize {
		return nil, errBadDocument
	}
	msg, sig := raw[:len(raw)-ed25519.SignatureSize], raw[len(raw)-ed25519.SignatureSize:]
	pae := func(pieces ...[]byte) []byte { // PASETO's pre-authentication encoding
		out := binary.LittleEndian.AppendUint64(nil, uint64(len(pieces))&^(1<<63))
		for _, p := range pieces {
			out = binary.LittleEndian.AppendUint64(out, uint64(len(p))&^(1<<63))
			out = append(out, p...)
		}
		return out
	}
	if !ed25519.Verify(key, pae([]byte(header), msg, nil, nil), sig) {
		return nil, errBadDocument
	}
	return msg, nil
}

var errBadDocument = errors.New("hqlink: the entitlement document does not verify")

// ErrNoKey: the panel has no entitlement key (none built in yet, or a development HQ without HQ_ENTITLEMENT_KEY).
var ErrNoKey = errors.New("hqlink: no entitlement key")

// checkDocument verifies a document for this panel (s.mu held).
func (s *Service) checkDocument(doc string) (*Entitlement, error) {
	if s.entKey == nil {
		return nil, errors.New("hqlink: no entitlement key")
	}
	msg, err := pasetoVerify(s.entKey, doc)
	if err != nil {
		return nil, err
	}
	var e Entitlement
	if err := json.Unmarshal(msg, &e); err != nil {
		return nil, errBadDocument
	}
	switch {
	case e.Type != EntitlementType, e.Issuer != s.hq, s.id == nil || e.PanelID != s.id.PanelID,
		!e.ExpiresAt.After(e.IssuedAt), e.ExpiresAt.Sub(e.IssuedAt) > entitlementMax,
		e.WarnAt.Before(e.IssuedAt), e.WarnAt.After(e.ExpiresAt):
		return nil, errBadDocument
	}
	return &e, nil
}

// clock: the time the checks go by (s.mu held) – the latest of the wall clock,
// the newest time seen (HighWater, kept on disk), that time plus the time
// this process has run since it was set (the monotonic clock: turning the wall
// clock back while the panel runs gains nothing) and the document's issue time.
func (s *Service) clock(e *Entitlement) time.Time {
	now := s.now()
	if s.ent != nil {
		if s.ent.HighWater.After(now) {
			now = s.ent.HighWater
		}
		if !s.entBase.IsZero() {
			if t := s.ent.HighWater.Add(time.Since(s.entBase)); t.After(now) {
				now = t
			}
		}
	}
	if e != nil && e.IssuedAt.After(now) {
		now = e.IssuedAt
	}
	return now
}

// saveClock writes the newest time seen (Run, hourly – also on an unlinked
// panel, which fetches no new document: a restart with the clock turned back
// then starts from that time).
func (s *Service) saveClock() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ent == nil || s.ent.Document == "" {
		return
	}
	now := s.clock(s.current())
	if !now.After(s.ent.HighWater) {
		return
	}
	s.ent.HighWater, s.entBase = now.UTC(), time.Now()
	_ = writeJSON(s.path(entitlementFile), s.ent)
}

// current: the stored document, checked once and kept parsed (nil: none or
// not valid for this panel) (s.mu held).
func (s *Service) current() *Entitlement {
	if s.ent == nil || s.ent.Document == "" {
		return nil
	}
	if s.entParsed != nil && s.entParsedOf == s.ent.Document {
		return s.entParsed
	}
	e, err := s.checkDocument(s.ent.Document)
	if err != nil {
		return nil
	}
	s.entParsed, s.entParsedOf = e, s.ent.Document
	return e
}

func (s *Service) loadEntitlement() {
	b, err := os.ReadFile(s.path(entitlementFile))
	if err != nil {
		return
	}
	var st entState
	if json.Unmarshal(b, &st) == nil {
		s.ent, s.entBase = &st, time.Now()
	}
}

// Entitlements: the modules running now and what the panel knows about its
// document. Makes no request.
func (s *Service) Entitlements() EntitlementStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := EntitlementStatus{KeyMissing: s.entKey == nil, LastError: s.entErr, Modules: []ActiveModule{}}
	e := s.current()
	if s.ent != nil && !s.ent.FetchedAt.IsZero() {
		at := s.ent.FetchedAt
		st.FetchedAt = &at
	}
	if e == nil {
		return st
	}
	now := s.clock(e)
	if now.After(s.highWater()) {
		s.ent.HighWater, s.entBase = now, time.Now() // kept in memory; written hourly (saveClock) and with the next document
	}
	st.IssuedAt, st.WarnAt, st.ExpiresAt = &e.IssuedAt, &e.WarnAt, &e.ExpiresAt
	st.Warning = !now.Before(e.WarnAt)
	st.Expired = !now.Before(e.ExpiresAt)
	if st.Expired {
		return st
	}
	for _, m := range e.Modules {
		until := m.Until
		if e.ExpiresAt.Before(until) {
			until = e.ExpiresAt
		}
		if !now.Before(until) {
			continue
		}
		q := m.Quota
		if q == nil {
			q = map[string]int{}
		}
		st.Modules = append(st.Modules, ActiveModule{Sub: m.Sub, Key: m.Key, Until: until, Ends: m.Until, Trial: m.Trial, Quota: q, Package: m.Package})
	}
	return st
}

func (s *Service) highWater() time.Time {
	if s.ent == nil {
		return time.Time{}
	}
	return s.ent.HighWater
}

// Module: whether the module runs now, and until when (the rest of the panel asks here).
func (s *Service) Module(key string) (ActiveModule, bool) {
	for _, m := range s.Entitlements().Modules {
		if m.Key == key {
			return m, true
		}
	}
	return ActiveModule{}, false
}

// ActiveKeys: the keys of the modules running now (the report's modules).
func (s *Service) ActiveKeys() []string {
	out := []string{}
	for _, m := range s.Entitlements().Modules {
		out = append(out, m.Key)
	}
	return out
}

// RefreshEntitlement fetches the document (a linked panel with a key only).
// IPTV OS unreachable or the link revoked: the stored document stays in force
// until it runs out.
func (s *Service) RefreshEntitlement(ctx context.Context) error {
	s.mu.Lock()
	tok, key := s.token(), s.entKey
	s.mu.Unlock()
	if tok == "" {
		return ErrNotLinked
	}
	if key == nil { // nothing to check a document with: nothing is fetched
		s.mu.Lock()
		s.entErr = "no_key"
		s.mu.Unlock()
		return ErrNoKey
	}
	var out struct {
		Document string `json:"document"`
	}
	err := s.call(ctx, "/api/panel/v1/entitlement", tok, map[string]any{}, &out)
	s.mu.Lock()
	defer s.mu.Unlock()
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == http.StatusUnauthorized {
		if s.token() == tok {
			s.forget()
			s.lastErr = "unlinked_remote"
		}
		s.entErr = "unlinked_remote"
		return err
	}
	if errors.As(err, &ae) && ae.Code == "no_key" { // IPTV OS has no key yet: asked again at the next daily turn
		s.entErr = "no_key"
		return ErrNoKey
	}
	if err != nil {
		s.entErr = errCode(err)
		return err
	}
	if s.token() != tok { // unlinked meanwhile: what came back is not kept
		return ErrNotLinked
	}
	e, err := s.checkDocument(out.Document)
	if err != nil {
		s.entErr = "bad_document"
		return err
	}
	if cur := s.current(); cur != nil && e.IssuedAt.Before(cur.IssuedAt) {
		s.entErr = "bad_document" // older than the one we have: kept the newer one
		return errBadDocument
	}
	// the newest time seen starts again from the signed issue time: a local clock
	// that once ran ahead (and lifted the old mark) does not lock the modules out;
	// the wall clock counts only when it is close to IPTV OS's
	hw := e.IssuedAt
	if now := s.now(); now.After(hw) && now.Sub(hw) <= time.Hour {
		hw = now
	}
	st := &entState{Document: out.Document, FetchedAt: s.now().UTC(), HighWater: hw.UTC()}
	if err := writeJSON(s.path(entitlementFile), st); err != nil {
		s.entErr = "failed"
		return err
	}
	s.ent, s.entBase, s.entErr = st, time.Now(), ""
	if !s.now().Before(e.ExpiresAt) || s.now().Before(e.IssuedAt.Add(-time.Hour)) {
		s.entErr = "clock_skew" // the server's clock is far from IPTV OS's: the page says so
	}
	return nil
}
