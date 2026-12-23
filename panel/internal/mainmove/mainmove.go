// Package mainmove keeps the state of a move of Main (the panel) to another
// server (#147, Maintenance › Move Main): what the old Main prepared, the
// one-time move code, and whether this panel moved away or arrived here.
//
// The flow: the old Main prepares a move (the new server's address and a
// code shown once, its SHA-256 kept), then makes a backup – the record is in
// the database, so it travels in that backup. The new server is installed
// with the backup (install-panel.sh --restore) and claims the move with the
// code (`iptvos move finish` there): over the link port, with a client
// certificate of the shared link CA, it hands the old Main the code and its
// own link address. The old Main checks the code against its record (the
// same move, not expired, not too many wrong codes), checks the new address
// answers with its own link CA, then tells its load balancers where Main
// went (streamlink, uplink.MsgMainMoved) and switches to "moved": it takes no
// viewers and no changes any more.
//
// Only the server that prepared the move accepts a claim: DATA_DIR/move/source
// names the move it prepared, and DATA_DIR/move is left out of backups
// (backup.skipDirs), so the restored copy of the record on the new server
// never takes a claim.
package mainmove

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// States of a move.
const (
	StatePrepared = "prepared" // the old Main made the code and its backup; the new one has not claimed yet
	StateMoved    = "moved"    // this panel moved away: read only, no viewers
	StateArrived  = "arrived"  // this panel is the new Main of a move
)

// CodeTTL is how long a move code is valid.
const CodeTTL = 24 * time.Hour

// MaxFailures: wrong codes before the move is voided (a new one is one click).
const MaxFailures = 5

const settingKey = "main_move"

// Record is a move as the database keeps it (the settings table).
type Record struct {
	ID       string    `json:"id"`
	CodeHash string    `json:"code_hash"`
	Created  time.Time `json:"created_at"`
	Expires  time.Time `json:"expires_at"`
	// NewAddress: the new server's public IP or name (the operator's)
	NewAddress string `json:"new_address"`
	// SourceURL: the old Main's link address (https://host:port), where the
	// new one claims the move
	SourceURL string `json:"source_url"`
	// Backup: the backup made for the move (its file name on the old Main)
	Backup   string `json:"backup,omitempty"`
	State    string `json:"state"`
	Failures int    `json:"failures,omitempty"`
	Voided   bool   `json:"voided,omitempty"` // too many wrong codes: a new move is needed

	MovedAt  *time.Time `json:"moved_at,omitempty"`
	NewURL   string     `json:"new_url,omitempty"`   // the new Main's link address
	NewPanel string     `json:"new_panel,omitempty"` // the new panel's address (scheme://host)
	Told     int        `json:"told,omitempty"`      // load balancers told at the move
	ByHand   bool       `json:"by_hand,omitempty"`   // marked moved without a claim (iptvos move mark-moved on the old Main)
	// ServersFP: the load balancers as the move's backup holds them (ids,
	// states, certificates; the stream engine's ServersFingerprint at
	// Prepare). Servers cannot change while a move is prepared (Pending);
	// a claim is refused if they did all the same.
	ServersFP string `json:"servers_fp,omitempty"`

	ArrivedAt *time.Time `json:"arrived_at,omitempty"`
}

// Store is the panel's settings table.
type Store interface {
	Setting(ctx context.Context, key, def string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Service keeps the move.
type Service struct {
	st    Store
	dir   string // DATA_DIR/move
	now   func() time.Time
	mu    sync.Mutex
	moved atomic.Pointer[string] // the new panel's address while this panel moved away
	// pending: this server prepared a move that is not claimed or cancelled
	// yet (its servers are locked, Pending)
	pending atomic.Bool
	// onMoved: called once when this panel switches to "moved" (Workers)
	hookMu  sync.Mutex
	onMoved []func()
	fired   bool
}

// New: dataDir is the panel's DATA_DIR.
func New(st Store, dataDir string) *Service {
	return &Service{st: st, dir: filepath.Join(dataDir, "move"), now: time.Now}
}

// Errors.
var (
	ErrNoMove      = errors.New("no move is prepared")
	ErrMoved       = errors.New("this panel has moved to another server")
	ErrNotSource   = errors.New("this panel did not prepare this move")
	ErrExpired     = errors.New("the move code has expired: prepare the move again")
	ErrVoided      = errors.New("too many wrong move codes: prepare the move again")
	ErrBadCode     = errors.New("wrong move code")
	ErrBadAddress  = errors.New("not an IP address or a DNS name")
	ErrIsSource    = errors.New("this is the server the move started on: run it on the new server")
	ErrNotPrepared = errors.New("the move is not waiting for a claim")
	ErrNoLink      = errors.New("the old Main's stream engine was off: finish the move on the old Main (sudo iptvos move mark-moved <the new panel's address>)")
	// ErrPending: a move is prepared on this server; its servers cannot change until it is claimed or cancelled.
	ErrPending = errors.New("a move of Main is prepared: servers cannot be added, cancelled or removed until the move is finished or cancelled")
)

// Load reads the record at the start (the moved flag the routes check).
func (s *Service) Load(ctx context.Context) error {
	r, err := s.get(ctx)
	if err != nil {
		return err
	}
	s.setMoved(r)
	return nil
}

func (s *Service) setMoved(r *Record) {
	s.pending.Store(r != nil && r.State == StatePrepared && s.isSource(r.ID))
	if r != nil && r.State == StateMoved {
		p := r.NewPanel
		s.moved.Store(&p)
		s.fireMoved()
		return
	}
	s.moved.Store(nil)
}

// fireMoved runs the hooks of OnMoved once.
func (s *Service) fireMoved() {
	s.hookMu.Lock()
	if s.fired {
		s.hookMu.Unlock()
		return
	}
	s.fired = true
	hooks := s.onMoved
	s.onMoved = nil
	s.hookMu.Unlock()
	for _, f := range hooks {
		f()
	}
}

// OnMoved calls f once when this panel switches to "moved" (at once when
// it has already).
func (s *Service) OnMoved(f func()) {
	s.hookMu.Lock()
	if !s.fired {
		s.onMoved = append(s.onMoved, f)
		s.hookMu.Unlock()
		return
	}
	s.hookMu.Unlock()
	f()
}

// Pending tells whether this server prepared a move that is not claimed or
// cancelled yet: its stream servers are locked (no new server, no
// enrollment, no cancel or removal), so the move's backup stays whole.
func (s *Service) Pending() bool {
	return s != nil && s.pending.Load()
}

// Moved tells whether this panel moved away, and the new panel's address.
func (s *Service) Moved() (bool, string) {
	if s == nil {
		return false, ""
	}
	if p := s.moved.Load(); p != nil {
		return true, *p
	}
	return false, ""
}

func (s *Service) get(ctx context.Context) (*Record, error) {
	raw, err := s.st.Setting(ctx, settingKey, "")
	if err != nil || raw == "" {
		return nil, err
	}
	var r Record
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Service) put(ctx context.Context, r *Record) error {
	if r == nil {
		if err := s.st.SetSetting(ctx, settingKey, ""); err != nil {
			return err
		}
		s.setMoved(nil)
		return nil
	}
	b, _ := json.Marshal(r)
	if err := s.st.SetSetting(ctx, settingKey, string(b)); err != nil {
		return err
	}
	s.setMoved(r)
	return nil
}

// Get returns the move (nil: none) and whether this server prepared it.
func (s *Service) Get(ctx context.Context) (*Record, bool, error) {
	r, err := s.get(ctx)
	if err != nil || r == nil {
		return nil, false, err
	}
	return r, s.isSource(r.ID), nil
}

func (s *Service) isSource(id string) bool {
	b, err := os.ReadFile(filepath.Join(s.dir, "source"))
	return err == nil && id != "" && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(string(b))), []byte(id)) == 1
}

var dnsName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*\.[A-Za-z]{2,}$`)

// CleanAddress takes the new server's address: an IP (not this machine's
// loopback, the "any", a link-local or a multicast address; a private one
// is the owner's choice) or a DNS name, without scheme or port.
func CleanAddress(a string) (string, error) {
	a = strings.TrimSpace(a)
	a = strings.TrimSuffix(strings.TrimPrefix(a, "["), "]")
	if ip, err := netip.ParseAddr(a); err == nil {
		ip = ip.Unmap()
		if ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.Zone() != "" {
			return "", ErrBadAddress
		}
		return ip.Unmap().String(), nil
	}
	if len(a) > 253 || !dnsName.MatchString(a) {
		return "", ErrBadAddress
	}
	return strings.ToLower(a), nil
}

// LinkURL is the link address of a server at address a (port 8444).
func LinkURL(a string) string { return "https://" + net.JoinHostPort(a, "8444") }

// newCode: 120 random bits in base32, in groups of four (XXXX-XXXX-…).
func newCode() (string, error) {
	b := make([]byte, 15)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	raw := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
	var parts []string
	for i := 0; i < len(raw); i += 4 {
		parts = append(parts, raw[i:min(i+4, len(raw))])
	}
	return strings.Join(parts, "-"), nil
}

// NormalizeCode: what the operator typed, as the code is hashed (upper case,
// without spaces and dashes).
func NormalizeCode(c string) string {
	c = strings.ToUpper(c)
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, c)
}

func hashCode(id, code string) string {
	h := sha256.Sum256([]byte("iptv-os main move\x00" + id + "\x00" + NormalizeCode(code)))
	return hex.EncodeToString(h[:])
}

// Prepare starts a move on this (the old) Main: the new server's address,
// this panel's link address and its servers' fingerprint (Record.ServersFP).
// It returns the one-time code (shown once,
// only its hash is kept) and the record. A move prepared before is replaced:
// its code no longer works.
func (s *Service) Prepare(ctx context.Context, newAddress, sourceURL, serversFP string) (string, *Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	addr, err := CleanAddress(newAddress)
	if err != nil {
		return "", nil, err
	}
	if sourceURL != "" && !strings.HasPrefix(sourceURL, "https://") {
		return "", nil, errors.New("not a link address: " + sourceURL)
	}
	if old, err := s.get(ctx); err != nil {
		return "", nil, err
	} else if old != nil && old.State == StateMoved {
		return "", nil, ErrMoved
	}
	idb := make([]byte, 16)
	if _, err := rand.Read(idb); err != nil {
		return "", nil, err
	}
	code, err := newCode()
	if err != nil {
		return "", nil, err
	}
	now := s.now().UTC()
	r := &Record{ID: hex.EncodeToString(idb), Created: now, Expires: now.Add(CodeTTL), NewAddress: addr, SourceURL: sourceURL, ServersFP: serversFP, State: StatePrepared}
	r.CodeHash = hashCode(r.ID, code)
	// the marker first: a record without it would take no claim anywhere
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return "", nil, err
	}
	if err := writeFile(filepath.Join(s.dir, "source"), []byte(r.ID+"\n")); err != nil {
		return "", nil, err
	}
	if err := s.put(ctx, r); err != nil {
		return "", nil, err
	}
	return code, r, nil
}

func writeFile(path string, b []byte) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SetBackup names the backup made for the move.
func (s *Service) SetBackup(ctx context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.get(ctx)
	if err != nil {
		return err
	}
	if r == nil || r.State != StatePrepared {
		return ErrNoMove
	}
	r.Backup = name
	return s.put(ctx, r)
}

// Cancel drops a prepared move on the server that prepared it, and an
// arrived one's note on the new Main (its work is done). A panel that moved
// away cannot cancel: it would serve again beside the new Main.
func (s *Service) Cancel(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.get(ctx)
	if err != nil {
		return err
	}
	if r == nil {
		return ErrNoMove
	}
	if r.State == StateMoved {
		return ErrMoved
	}
	os.Remove(filepath.Join(s.dir, "source"))
	return s.put(ctx, nil)
}

// CheckClaim is the old Main's check of a claim: the move id and the code.
// A wrong code counts; after MaxFailures the move is void. The code stays
// valid until the move is done (MarkMoved): a claim whose new address does
// not answer can be repeated.
func (s *Service) CheckClaim(ctx context.Context, id, code string) (*Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.get(ctx)
	if err != nil {
		return nil, err
	}
	switch {
	case r == nil:
		return nil, ErrNoMove
	case r.State == StateMoved:
		return nil, ErrMoved
	case r.State != StatePrepared:
		return nil, ErrNotPrepared
	case !s.isSource(r.ID) || subtle.ConstantTimeCompare([]byte(id), []byte(r.ID)) != 1:
		return nil, ErrNotSource
	case r.Voided:
		return nil, ErrVoided
	case s.now().After(r.Expires):
		return nil, ErrExpired
	}
	if subtle.ConstantTimeCompare([]byte(hashCode(r.ID, code)), []byte(r.CodeHash)) != 1 {
		r.Failures++
		if r.Failures >= MaxFailures {
			r.Voided = true
		}
		if err := s.put(ctx, r); err != nil {
			return nil, err
		}
		if r.Voided {
			return nil, ErrVoided
		}
		return nil, ErrBadCode
	}
	return r, nil
}

// MarkMoved switches this panel to "moved": the move of id is done (a claim
// with its code, or by hand with byHand). The code is spent.
func (s *Service) MarkMoved(ctx context.Context, id, newURL, newPanel string, told int, byHand bool) (*Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.get(ctx)
	if err != nil {
		return nil, err
	}
	if r == nil || r.ID != id || !s.isSource(r.ID) {
		return nil, ErrNotSource
	}
	if r.State == StateMoved {
		return nil, ErrMoved
	}
	now := s.now().UTC()
	r.State, r.MovedAt, r.NewURL, r.NewPanel, r.Told, r.ByHand, r.CodeHash = StateMoved, &now, newURL, newPanel, told, byHand, ""
	return r, s.put(ctx, r)
}

// SetTold updates the number of load balancers told after the move.
func (s *Service) SetTold(ctx context.Context, told int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.get(ctx)
	if err != nil || r == nil || r.State != StateMoved {
		return err
	}
	r.Told = told
	return s.put(ctx, r)
}

// ForClaim is the record the new Main claims with: the restored copy of a
// prepared move, on a server that did not prepare it.
func (s *Service) ForClaim(ctx context.Context) (*Record, error) {
	r, err := s.get(ctx)
	if err != nil {
		return nil, err
	}
	switch {
	case r == nil:
		return nil, ErrNoMove
	case s.isSource(r.ID):
		return nil, ErrIsSource
	case r.State == StateArrived:
		return nil, fmt.Errorf("the move was claimed already (%s)", r.ArrivedAt.Format(time.RFC3339))
	case r.State != StatePrepared:
		return nil, ErrNotPrepared
	case r.SourceURL == "":
		return nil, ErrNoLink
	}
	return r, nil
}

// MarkArrived notes on the new Main that the old one handed over. A
// second call for the same move (the old Main's answer was lost and the
// claim repeated) keeps the first note.
func (s *Service) MarkArrived(ctx context.Context, id, ownURL string) (*Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.get(ctx)
	if err != nil {
		return nil, err
	}
	if r == nil || r.ID != id || s.isSource(r.ID) {
		return nil, ErrNoMove
	}
	if r.State == StateArrived {
		return r, nil
	}
	now := s.now().UTC()
	r.State, r.ArrivedAt, r.NewURL, r.CodeHash = StateArrived, &now, ownURL, ""
	return r, s.put(ctx, r)
}
