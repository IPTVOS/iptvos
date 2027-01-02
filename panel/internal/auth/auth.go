// Package auth validates line credentials and stream tokens using Redis as
// the hot path and PostgreSQL as the source of truth.
package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/edge"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

var (
	ErrMissingCredentials = errors.New("missing credentials")
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrDisabled           = errors.New("account disabled")
	ErrBanned             = errors.New("account banned")
	ErrExpired            = errors.New("account expired")
	ErrInvalidToken       = errors.New("invalid token")
	ErrStreamForbidden    = errors.New("stream forbidden")
	ErrMaxConnections     = errors.New("max connections reached")
	ErrTokenIP            = errors.New("token used from another IP")
	ErrMagOnly            = errors.New("line works only on its set-top boxes")
	ErrSTBSession         = errors.New("set-top box session expired")
	ErrSuspended          = errors.New("the provider of the line is suspended")
	// How a line is served (store/linedelivery.go): the line is in use at
	// another home, another device took its connection a moment ago, it may
	// not be played in the format that was asked for.
	ErrOtherHome = errors.New("the line is in use at another address")
	ErrTakenOver = errors.New("another device took the line's connection")
	ErrFormat    = errors.New("the line may not be played in this format")
)

// SuspendedOwner reports whether the lines of an account do not play (its
// unlimited plan is not paid); set by the plans service.
var SuspendedOwner func(accountID int64) bool

// MessageKey maps an auth error to its i18n message key.
func MessageKey(err error) string {
	switch {
	case errors.Is(err, ErrMissingCredentials):
		return "error.missing_credentials"
	case errors.Is(err, ErrInvalidCredentials):
		return "error.invalid_credentials"
	case errors.Is(err, ErrDisabled):
		return "error.account_disabled"
	case errors.Is(err, ErrBanned):
		return "error.account_banned"
	case errors.Is(err, ErrExpired):
		return "error.account_expired"
	case errors.Is(err, ErrInvalidToken):
		return "error.invalid_token"
	case errors.Is(err, ErrStreamForbidden):
		return "error.stream_forbidden"
	case errors.Is(err, ErrTokenIP):
		return "error.token_ip_mismatch"
	case errors.Is(err, ErrMagOnly):
		return "error.mag_only"
	case errors.Is(err, ErrSTBSession):
		return "error.stb_session"
	case errors.Is(err, ErrSuspended):
		return "error.line_suspended"
	case errors.Is(err, ErrMaxConnections):
		return "error.max_connections"
	case errors.Is(err, ErrOtherHome):
		return "error.line_other_home"
	case errors.Is(err, ErrTakenOver):
		return "error.line_taken_over"
	case errors.Is(err, ErrFormat):
		return "error.line_format"
	case errors.Is(err, ErrIPNotAllowed):
		return "error.line_ip"
	case errors.Is(err, ErrCountryNotAllowed):
		return "error.line_country"
	case errors.Is(err, ErrISPNotAllowed):
		return "error.isp_not_allowed"
	case errors.Is(err, ErrVPNNotAllowed):
		return "error.vpn_not_allowed"
	case errors.Is(err, ErrClientNotAllowed):
		return "error.line_client"
	case errors.Is(err, store.ErrNotFound):
		return "error.stream_not_found"
	}
	return "error.internal"
}

// IsClientError reports whether err is an expected denial (not a server fault).
func IsClientError(err error) bool { return MessageKey(err) != "error.internal" }

type Service struct {
	st       *store.Store
	c        *cache.Cache
	geo      Countries
	net      NetworkGuard
	panel    PanelRule
	refusals RefusalLog
	obs      Observer
	sink     edge.Sink // ISP locks, connection counts
	previews *secure.Previews
	extra    atomic.Pointer[func() map[int64]int] // the stream servers' viewers per line
	extraMu  sync.Mutex
	extraAt  time.Time
	extraMap map[int64]int
	used     sync.Map // line id → struct{}: its first use is on record (Used)
}

func NewService(st *store.Store, c *cache.Cache) *Service {
	return &Service{st: st, c: c, sink: edge.Local{Store: st}}
}

// SetExtraConnections adds the connections the stream servers count to the
// panel's own, wherever a line's connections are counted.
func (s *Service) SetExtraConnections(f func() map[int64]int) { s.extra.Store(&f) }

// extraEvery: how long the stream servers' counts are reused (a list of lines asks
// for every line).
const extraEvery = time.Second

// extraConnections: the open connections per line on the edges (nil: none).
func (s *Service) extraConnections() map[int64]int {
	f := s.extra.Load()
	if f == nil {
		return nil
	}
	s.extraMu.Lock()
	defer s.extraMu.Unlock()
	if s.extraMap == nil || time.Since(s.extraAt) > extraEvery {
		s.extraMap, s.extraAt = (*f)(), time.Now()
	}
	return s.extraMap
}

// dummyHash equalizes the time of a sign-in with an unknown username (same
// cost as line passwords), so usernames cannot be found by timing.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("iptvos-unknown-line"), bcrypt.DefaultCost)

// ValidParentPin reports whether pin is four digits (the parental PIN of a box).
func ValidParentPin(pin string) bool { return len(pin) == 4 && ValidAdultPin(pin) }

// ValidAdultPin reports whether pin is 4–8 digits (adult lock of a line).
func ValidAdultPin(pin string) bool {
	if len(pin) < 4 || len(pin) > 8 {
		return false
	}
	for _, c := range pin {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// ValidAdultMode reports whether m is a known adult mode.
func ValidAdultMode(m string) bool { return m == "allow" || m == "pin" || m == "hide" }

// ValidLinePassword reports whether a line can have this password: what
// HashPassword takes (72 bytes: a letter like ü is two) and an address like
// /live/<user>/<password>/<id>.ts carries as it is.
func ValidLinePassword(pw string) bool {
	return len(pw) >= 4 && len(pw) <= 72 && !strings.ContainsAny(pw, "/?#& ")
}

func HashPassword(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(h), err
}

func (s *Service) userByName(ctx context.Context, name string) (*store.User, error) {
	if u, err := s.c.UserByName(ctx, name); err == nil && u != nil {
		return u, nil
	}
	u, err := s.st.UserByUsername(ctx, name)
	if err != nil {
		return nil, err
	}
	_ = s.c.PutUser(ctx, u)
	return u, nil
}

func (s *Service) UserByID(ctx context.Context, id int64) (*store.User, error) {
	if u, err := s.c.UserByID(ctx, id); err == nil && u != nil {
		return u, nil
	}
	u, err := s.st.UserByID(ctx, id)
	if err != nil {
		return nil, err
	}
	_ = s.c.PutUser(ctx, u)
	return u, nil
}

// CheckAccount verifies status and expiry.
func CheckAccount(u *store.User) error {
	switch u.Status {
	case "disabled":
		return ErrDisabled
	case "banned":
		return ErrBanned
	}
	if u.ExpDate != nil && time.Now().After(*u.ExpDate) {
		return ErrExpired
	}
	if u.OwnerID != nil && SuspendedOwner != nil && SuspendedOwner(*u.OwnerID) {
		return ErrSuspended
	}
	return nil
}

// Authenticate is AuthenticateFrom for a caller that does not know the
// client's address.
func (s *Service) Authenticate(ctx context.Context, username, password string) (*store.User, error) {
	return s.AuthenticateFrom(ctx, username, password, "")
}

// AuthenticateFrom validates XC-style username/password credentials. ip is
// the client's address, kept with a refusal.
func (s *Service) AuthenticateFrom(ctx context.Context, username, password, ip string) (*store.User, error) {
	if username == "" || password == "" {
		return nil, ErrMissingCredentials
	}
	u, err := s.userByName(ctx, username)
	if errors.Is(err, store.ErrNotFound) {
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		s.RefusedRequest("unknown_line", ip) // counted without the name: it may be a password in the wrong field
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}
	// The fingerprint includes the stored hash, so a password change
	// invalidates previously verified credentials automatically.
	sum := sha256.Sum256([]byte(username + "\x00" + password + "\x00" + u.PasswordHash))
	fp := hex.EncodeToString(sum[:])
	if !s.c.CredVerified(ctx, fp) {
		if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) != nil {
			s.deny(ctx, u, ErrInvalidCredentials, ip)
			return nil, ErrInvalidCredentials
		}
		_ = s.c.MarkCredVerified(ctx, fp)
	}
	if err := CheckAccount(u); err != nil {
		s.deny(ctx, u, err, ip)
		return u, err
	}
	return u, nil
}

// Peek tells whether password is the password of the line username, and
// gives the line. It is a look only: nothing is remembered, no refusal kept,
// and the line's status and rules are not checked. For a caller that must
// not let a wrong guess count (an address that is switched off).
func (s *Service) Peek(ctx context.Context, username, password string) (*store.User, bool) {
	if username == "" || password == "" {
		return nil, false
	}
	u, err := s.userByName(ctx, username)
	if err != nil {
		return nil, false
	}
	sum := sha256.Sum256([]byte(username + "\x00" + password + "\x00" + u.PasswordHash))
	if s.c.CredVerified(ctx, hex.EncodeToString(sum[:])) {
		return u, true
	}
	return u, bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) == nil
}

// ActiveConnections: the line's open connections on the panel's own servers
// (Redis) and on the stream servers – what the line uses of its
// max. connections.
func (s *Service) ActiveConnections(ctx context.Context, userID int64) int {
	n, _ := s.c.ActiveConnections(ctx, userID)
	return n + s.extraConnections()[userID]
}

// AllActiveConnections: the open connections of every line with any, on the
// panel's own servers and on the edges.
func (s *Service) AllActiveConnections(ctx context.Context) (map[int64]int, error) {
	counts, err := s.c.AllActiveConnections(ctx)
	if err != nil {
		return nil, err
	}
	if counts == nil {
		counts = map[int64]int{}
	}
	for id, n := range s.extraConnections() {
		counts[id] += n
	}
	return counts, nil
}

// RunConnectionSync periodically mirrors the live connection counts (Redis
// and the stream servers) into users.active_connections so the database reflects
// live usage.
func (s *Service) RunConnectionSync(ctx context.Context, every time.Duration, log *i18n.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			counts, err := s.AllActiveConnections(ctx)
			if err == nil {
				err = s.sink.SyncActiveConnections(ctx, counts)
			}
			if err != nil && ctx.Err() == nil {
				log.Warn("log.conn_sync_failed", "error", err.Error())
			}
		}
	}
}

// SetPreviews checks the team's preview tokens (signed, see secure.Previews).
func (s *Service) SetPreviews(p *secure.Previews) { s.previews = p }

// AuthorizePreview admits an admin preview of slug. Previews are not line
// connections and are not counted against any limit.
func (s *Service) AuthorizePreview(ctx context.Context, token, slug string) error {
	got, ok := s.previews.Resolve(token)
	if !ok {
		return ErrInvalidToken
	}
	if got != slug {
		return ErrStreamForbidden
	}
	return nil
}

// PreviewValid reports whether a preview token is still valid (session sweeps).
func (s *Service) PreviewValid(ctx context.Context, token string) (bool, error) {
	_, ok := s.previews.Resolve(token)
	return ok, nil
}

// denialReason names a refusal of a line for the support view ("" = none).
func denialReason(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrInvalidCredentials):
		return "wrong_password"
	case errors.Is(err, ErrDisabled):
		return "disabled"
	case errors.Is(err, ErrBanned):
		return "banned"
	case errors.Is(err, ErrExpired):
		return "expired"
	case errors.Is(err, ErrStreamForbidden):
		return "not_in_package"
	case errors.Is(err, ErrMaxConnections):
		return "max_connections"
	case errors.Is(err, ErrOtherHome):
		return "other_home"
	case errors.Is(err, ErrTakenOver):
		return "taken_over"
	case errors.Is(err, ErrFormat):
		return "format"
	case errors.Is(err, ErrTokenIP):
		return "token_ip"
	case errors.Is(err, ErrMagOnly):
		return "mag_only"
	case errors.Is(err, ErrSuspended):
		return "owner_suspended"
	case errors.Is(err, ErrIPNotAllowed):
		return "ip"
	case errors.Is(err, ErrCountryNotAllowed):
		return "country"
	case errors.Is(err, ErrClientNotAllowed):
		return "app"
	case errors.Is(err, ErrISPNotAllowed):
		return "isp_lock"
	case errors.Is(err, ErrVPNNotAllowed):
		return "vpn"
	}
	return ""
}

// Refused remembers a refusal that was decided outside this package (the
// connection limit, a link of a line that ran out). The same reason from the
// same address counts once a minute.
func (s *Service) Refused(ctx context.Context, u *store.User, err error, ip string) {
	s.deny(ctx, u, err, ip)
}

// RefusalLog counts refused requests for Monitor › Refusals (line 0: none).
type RefusalLog interface {
	Add(reason string, line int64, ip string)
}

// SetRefusalLog counts every refusal over all lines (nil = none).
func (s *Service) SetRefusalLog(l RefusalLog) { s.refusals = l }

// RefusedRequest counts a refusal that belongs to no line: an unknown user
// name, an address or a client refused before any sign-in.
func (s *Service) RefusedRequest(reason, ip string) {
	if s != nil && s.refusals != nil {
		s.refusals.Add(reason, 0, ip)
	}
}

// RefusedLine counts a refusal of a line that is no error of its sign-in
// (more playlists than it may fetch in an hour): for Monitor › Refusals only.
func (s *Service) RefusedLine(reason string, u *store.User, ip string) {
	if s != nil && s.refusals != nil && u != nil { // a handler without sign-ins (tests) has no service
		s.refusals.Add(reason, u.ID, ip)
	}
}

// deny remembers why a line was refused: the line's last refusals (tickets
// and its IP history show them) and the count over all lines.
func (s *Service) deny(ctx context.Context, u *store.User, err error, ip string) {
	r := denialReason(err)
	if u == nil || r == "" {
		return
	}
	if s.refusals != nil {
		s.refusals.Add(r, u.ID, ip)
	}
	if s.c != nil {
		s.c.RecordDenial(context.WithoutCancel(ctx), u.ID, r, ip)
	}
}
