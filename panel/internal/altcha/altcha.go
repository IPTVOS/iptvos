// Package altcha protects the public forms (sign-in, registration, password
// reset) with ALTCHA: the browser solves a small proof-of-work puzzle (no
// third party, no cookies, no tracking, never a picture puzzle). Each solution
// counts once, so every attempt at a form costs work – bots and password
// guessing get slow.
//
// Bot detection: an address that asks for many puzzles or sends invalid
// solutions gets ten times harder ones for a while (a few seconds of work
// instead of a fraction of one) – people hardly notice, scripts pay.
//
//	GET /api/altcha/config   {enabled}
//	GET /api/altcha          a new challenge (signed with the server's key)
//
// Protected endpoints read the solution from the X-Altcha header.
package altcha

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"net/http"
	"sort"
	"strconv"
	"time"

	altchalib "github.com/altcha-org/altcha-lib-go"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

const (
	// MaxNumber bounds the normal puzzle: about half of it is tried on
	// average – a fraction of a second in a browser.
	MaxNumber = 100_000
	// HardNumber is the puzzle for suspicious addresses (about ten times the work).
	HardNumber = 1_000_000
	ttl        = 10 * time.Minute
	Header     = "X-Altcha"

	// suspicious: more puzzles (or failures, counted 5×) than this per address and window
	suspicious = 30
	window     = 10 * time.Minute
	statsKeep  = 40 * 24 * time.Hour
)

// Store remembers used solutions and counts (Redis).
type Store interface {
	KVSetNX(ctx context.Context, key, val string, ttl time.Duration) (bool, error)
	Hit(ctx context.Context, key string, window time.Duration) (int64, error)
	HashIncr(ctx context.Context, key, field string, n int64, ttl time.Duration)
	HashGetAll(ctx context.Context, key string) map[string]string
}

type Service struct {
	key     string
	st      Store
	b       *i18n.Bundle
	enabled func() bool
	now     func() time.Time
}

// New derives the signing key from the panel's secret.
func New(secret string, st Store, b *i18n.Bundle, enabled func() bool) *Service {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("altcha"))
	return &Service{key: hex.EncodeToString(m.Sum(nil)), st: st, b: b, enabled: enabled, now: time.Now}
}

// Enabled tells whether the forms require a solution (settings).
func (s *Service) Enabled() bool { return s != nil && (s.enabled == nil || s.enabled()) }

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/altcha/config", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		httpx.JSON(w, http.StatusOK, map[string]any{"enabled": s.Enabled()})
	})
	mux.HandleFunc("GET /api/altcha", func(w http.ResponseWriter, r *http.Request) {
		c, err := s.ChallengeFor(r.Context(), httpx.ClientIP(r))
		if err != nil {
			httpx.Error(w, r, s.b, http.StatusInternalServerError, "error.internal")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		httpx.JSON(w, http.StatusOK, c)
	})
}

// Challenge is a normal puzzle, valid for 10 minutes.
func (s *Service) Challenge() (altchalib.Challenge, error) { return s.challenge(MaxNumber) }

func (s *Service) challenge(max int64) (altchalib.Challenge, error) {
	exp := s.now().Add(ttl)
	return altchalib.CreateChallenge(altchalib.ChallengeOptions{HMACKey: s.key, MaxNumber: max, Expires: &exp})
}

// ChallengeFor is the puzzle for an address: harder when it looks like a bot.
func (s *Service) ChallengeFor(ctx context.Context, ip string) (altchalib.Challenge, error) {
	n, _ := s.st.Hit(ctx, "altcha:rate:"+clientip.RateKey(ip), window)
	s.count(ctx, "issued")
	if n > suspicious {
		s.count(ctx, "hard")
		return s.challenge(HardNumber)
	}
	return s.challenge(MaxNumber)
}

// result of a check
const (
	passed   = "passed"
	missing  = "missing"
	invalid  = "invalid"
	replayed = "replayed"
)

// check verifies a solution (base64 JSON as the widget sends it) and that it
// was not used before.
func (s *Service) check(ctx context.Context, payload string) string {
	if payload == "" {
		return missing
	}
	if len(payload) > 2048 {
		return invalid
	}
	ok, err := altchalib.VerifySolutionSafe(payload, s.key, true)
	if err != nil || !ok {
		return invalid
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return invalid
	}
	var p altchalib.Payload
	if json.Unmarshal(raw, &p) != nil || p.Signature == "" {
		return invalid
	}
	fresh, err := s.st.KVSetNX(ctx, "altcha:used:"+p.Signature, "1", ttl+time.Minute)
	if err != nil || !fresh {
		return replayed
	}
	return passed
}

// Verify reports whether a solution is valid and unused.
func (s *Service) Verify(ctx context.Context, payload string) bool {
	return s.check(ctx, payload) == passed
}

// Require wraps a public form endpoint: without a valid solution it answers
// 400 error.altcha (when ALTCHA is switched on).
func (s *Service) Require(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.Enabled() {
			next(w, r)
			return
		}
		res := s.check(r.Context(), r.Header.Get(Header))
		s.count(r.Context(), res)
		if res != passed {
			// A failure weighs like five puzzles: the address soon gets hard ones.
			for i := 0; i < 5; i++ {
				_, _ = s.st.Hit(r.Context(), "altcha:rate:"+clientip.RateKey(httpx.ClientIP(r)), window)
			}
			httpx.Error(w, r, s.b, http.StatusBadRequest, "error.altcha")
			return
		}
		next(w, r)
	}
}

// ---- statistics -----------------------------------------------------------------------

func (s *Service) day(t time.Time) string { return t.UTC().Format("20060102") }

func (s *Service) count(ctx context.Context, field string) {
	s.st.HashIncr(ctx, "altcha:stats:"+s.day(s.now()), field, 1, statsKeep)
}

// Day is one day of the statistics.
type Day struct {
	Day      string `json:"day"` // YYYY-MM-DD (UTC)
	Issued   int64  `json:"issued"`
	Hard     int64  `json:"hard"`
	Passed   int64  `json:"passed"`
	Missing  int64  `json:"missing"`
	Invalid  int64  `json:"invalid"`
	Replayed int64  `json:"replayed"`
}

// Stats returns the last days, oldest first.
func (s *Service) Stats(ctx context.Context, days int) []Day {
	out := make([]Day, 0, days)
	now := s.now()
	for i := days - 1; i >= 0; i-- {
		t := now.AddDate(0, 0, -i)
		m := s.st.HashGetAll(ctx, "altcha:stats:"+s.day(t))
		get := func(k string) int64 { v, _ := strconv.ParseInt(m[k], 10, 64); return v }
		out = append(out, Day{Day: t.UTC().Format("2006-01-02"), Issued: get("issued"), Hard: get("hard"), Passed: get(passed),
			Missing: get(missing), Invalid: get(invalid), Replayed: get(replayed)})
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Day < out[b].Day })
	return out
}
