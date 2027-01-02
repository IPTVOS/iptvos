// Package subtitles gives movies and episodes subtitles after their import:
// uploaded by the operator, or taken from OpenSubtitles with the operator's
// own API key and account, by hand or by the panel itself within a daily
// budget. Each is stored once in the panel's database as clean WebVTT; the
// stream servers get them from there (streamlink), viewers never cause a
// download.
package subtitles

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/lastuse"
	"github.com/IPTVOS/iptvos/panel/internal/mediainfo"
	"github.com/IPTVOS/iptvos/panel/internal/opensubtitles"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// Use is the service's name for Settings › Integrations (lastuse).
const Use = "opensubtitles"

const (
	configKey = "opensubtitles"
	stateKey  = "opensubtitles_state"
	// MaxLanguages is how many languages can be wanted.
	MaxLanguages = 8
)

var (
	ErrNotSetUp  = errors.New("subtitles: OpenSubtitles is not set up")
	ErrNoIDs     = errors.New("subtitles: the title has no TMDB or IMDb id")
	ErrNotFound  = errors.New("subtitles: not found")
	ErrLanguage  = errors.New("subtitles: unknown language")
	ErrStale     = errors.New("subtitles: search again")
	ErrNoFile    = errors.New("subtitles: the title has no link or file")
	ErrNoEpisode = errors.New("subtitles: a series has its subtitles at its episodes")
	// ErrAdult: titles of adult libraries get no subtitles here, and are
	// never named to the service.
	ErrAdult = errors.New("subtitles: not for titles of adult libraries")
	// ErrTooMany: the title has as many subtitles as one can be given.
	ErrTooMany = errors.New("subtitles: the title has as many as it can be given")
)

// MaxPerTitle is how many subtitles a movie or an episode can be given (as
// many as the stream servers take for a file).
const MaxPerTitle = ingest.MaxAdded

// LinkError: the service gave a link for a file (and counted the download),
// but the file did not come from it. The link is kept and read again; Gone:
// it is too old for that.
type LinkError struct {
	FileID int64
	Age    time.Duration // since the link was asked for
	Gone   bool
	Err    error
}

func (e *LinkError) Error() string {
	if e.Gone {
		return "opensubtitles: the file did not come while its link was good"
	}
	return "opensubtitles: the file did not come: " + e.Err.Error()
}
func (e *LinkError) Unwrap() error { return e.Err }

// BadFileError: a file that is not a usable subtitle. Reason is "large",
// "archive", "kind" (another kind of file) or "broken" (no subtitles can be
// read from it); Detail the reader's own words.
type BadFileError struct{ Reason, Detail string }

func (e *BadFileError) Error() string { return "subtitles: " + e.Detail }

func badFile(err error) *BadFileError {
	b := &BadFileError{Reason: "broken", Detail: err.Error()}
	switch {
	case errors.Is(err, ingest.ErrSubtitleLarge):
		b.Reason = "large"
	case errors.Is(err, ingest.ErrSubtitleArchive):
		b.Reason = "archive"
	case errors.Is(err, ingest.ErrSubtitleKind):
		b.Reason = "kind"
	}
	return b
}

// Config is what the operator set (setting "opensubtitles").
type Config struct {
	APIKeyEnc   string   `json:"api_key_enc,omitempty"`
	Username    string   `json:"username,omitempty"`
	PasswordEnc string   `json:"password_enc,omitempty"`
	Languages   []string `json:"languages"` // wanted, most wanted first
	Auto        bool     `json:"auto"`
	AutoSince   string   `json:"auto_since,omitempty"` // titles ready since then are looked at
	Libraries   []int    `json:"libraries"`
	Budget      int      `json:"budget"`  // downloads the panel takes by itself in 24 hours (0: half the account's)
	Reserve     int      `json:"reserve"` // downloads it leaves for use by hand (0: a tenth, at least 5)
	Machine     bool     `json:"machine"` // machine translations too
}

func (c Config) connected() bool { return c.APIKeyEnc != "" && c.Username != "" && c.PasswordEnc != "" }

// state is what the service told last (setting "opensubtitles_state").
type state struct {
	TokenEnc  string     `json:"token_enc,omitempty"`
	Base      string     `json:"base,omitempty"`
	Limit     int        `json:"limit"`
	Remaining int        `json:"remaining"` // -1: not known
	ResetAt   *time.Time `json:"reset_at,omitempty"`
	Level     string     `json:"level,omitempty"`
	VIP       bool       `json:"vip,omitempty"`
	Refused   bool       `json:"refused,omitempty"` // the sign-in was refused: not tried again until the account is saved anew
	// Logins are the sign-ins of the last hour: never more than maxLogins.
	Logins []time.Time `json:"logins,omitempty"`
	// PausedUntil: no request before (PauseWhy "rate": the service asked for
	// it; "token": it refused a fresh sign-in's token).
	PausedUntil *time.Time `json:"paused_until,omitempty"`
	PauseWhy    string     `json:"pause_why,omitempty"`
	// Fails are what went wrong in a row when the panel took subtitles by
	// itself; from maxFails on it stops until AutoPausedUntil (AutoPauseWhy:
	// the last of them).
	Fails           int        `json:"fails,omitempty"`
	AutoPausedUntil *time.Time `json:"auto_paused_until,omitempty"`
	AutoPauseWhy    string     `json:"auto_pause_why,omitempty"`
}

const (
	// maxLogins is how often the panel signs in within an hour, by hand and
	// by itself together (the service allows 30).
	maxLogins = 10
	// tokenPause: after a fresh sign-in's token was refused.
	tokenPause = time.Hour
	// maxFails failures in a row stop what the panel does by itself for
	// autoPause.
	maxFails  = 3
	autoPause = 6 * time.Hour
)

// Service does the work.
type Service struct {
	st    *store.Store
	pool  *pgxpool.Pool
	box   *secure.Box
	log   *i18n.Logger
	uses  *lastuse.Tracker
	agent string
	// client makes the API client for a key (tests: a stand-in)
	client  func(key string) *opensubtitles.Client
	changed func() // the subtitles of a title changed (the stream servers follow)

	mu    sync.Mutex
	c     *opensubtitles.Client
	cKey  string
	found map[string]foundSet // the last searches, by title
	wake  chan struct{}
	gaps  []time.Duration
	stMu  sync.Mutex // one change of the state at a time
	// one round and one take at a time in this process; the database's locks
	// (locked) are for another panel process. So a process never opens more
	// than two connections for them, however many ask at once.
	roundMu, takeMu sync.Mutex
}

type foundSet struct {
	at   time.Time
	hits map[int64]opensubtitles.Hit
}

// New returns the service. version names the panel in the User-Agent.
func New(st *store.Store, box *secure.Box, log *i18n.Logger, uses *lastuse.Tracker, version string) *Service {
	s := &Service{st: st, pool: st.Pool(), box: box, log: log, uses: uses, agent: "IPTVOS v" + strings.TrimPrefix(version, "v"),
		found: map[string]foundSet{}, wake: make(chan struct{}, 1),
		gaps: []time.Duration{24 * time.Hour, 3 * 24 * time.Hour, 7 * 24 * time.Hour, 14 * 24 * time.Hour, 30 * 24 * time.Hour}}
	s.client = func(key string) *opensubtitles.Client {
		return opensubtitles.New(key, s.agent, webhooks.GuardedClient(30*time.Second))
	}
	return s
}

// OnChange is called when a title's added subtitles changed.
func (s *Service) OnChange(f func()) {
	s.mu.Lock()
	s.changed = f
	s.mu.Unlock()
}

// SetClient replaces how the API client is made (tests).
func (s *Service) SetClient(f func(key string) *opensubtitles.Client) { s.client = f }

func (s *Service) config(ctx context.Context) (Config, state, error) {
	var c Config
	st := state{Remaining: -1}
	raw, err := s.st.Setting(ctx, configKey, "")
	if err != nil {
		return c, st, err
	}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &c)
	}
	if raw, err = s.st.Setting(ctx, stateKey, ""); err != nil {
		return c, st, err
	}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &st)
	}
	return c, st, nil
}

func (s *Service) save(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.st.SetSetting(ctx, key, string(b))
}

// Configured: key and account are entered.
func (s *Service) Configured(ctx context.Context) bool {
	c, _, err := s.config(ctx)
	return err == nil && c.connected()
}

// View is the connection as the panel shows it; no secret is in it.
type View struct {
	Configured bool       `json:"configured"`
	Username   string     `json:"username"`
	Languages  []string   `json:"languages"`
	Auto       bool       `json:"auto"`
	Libraries  []int      `json:"libraries"`
	Budget     int        `json:"budget"`  // as set (0: the default)
	Reserve    int        `json:"reserve"` // as set (0: the default)
	Machine    bool       `json:"machine"`
	Limit      int        `json:"limit"`     // the account's downloads in 24 hours (0: not known yet)
	Remaining  int        `json:"remaining"` // -1: not known
	ResetAt    *time.Time `json:"reset_at"`
	VIP        bool       `json:"vip"`
	Level      string     `json:"level"`
	Refused    bool       `json:"refused"`
	// PausedUntil: no request to the service before (PauseWhy: rate | token).
	PausedUntil *time.Time `json:"paused_until"`
	PauseWhy    string     `json:"pause_why"`
	// AutoPausedUntil: the panel takes nothing by itself before, after
	// several failures in a row (AutoPauseWhy: the last one).
	AutoPausedUntil *time.Time  `json:"auto_paused_until"`
	AutoPauseWhy    string      `json:"auto_pause_why"`
	Failed          int         `json:"failed"`       // download requests of the last 24 hours the service did not count
	AutoBudget      int         `json:"auto_budget"`  // in effect
	AutoUsed        int         `json:"auto_used"`    // taken by the panel itself in the last 24 hours
	KeptByHand      int         `json:"kept_by_hand"` // in effect
	Waiting         int         `json:"waiting"`      // titles and languages still looked for
	All             [][2]string `json:"all"`          // the languages to choose from
}

// budget is what the panel may take by itself in 24 hours and what it leaves.
func budget(c Config, limit int) (auto, keep int) {
	auto, keep = c.Budget, c.Reserve
	if auto <= 0 {
		auto = limit / 2
	}
	if keep <= 0 {
		keep = max(5, limit/10)
	}
	if limit > 0 {
		keep = min(keep, limit)
		auto = min(auto, limit-keep)
	}
	return max(auto, 0), keep
}

// View returns the connection.
func (s *Service) View(ctx context.Context) (View, error) {
	c, st, err := s.config(ctx)
	if err != nil {
		return View{}, err
	}
	v := View{Configured: c.connected(), Username: c.Username, Languages: c.Languages, Auto: c.Auto, Libraries: c.Libraries, Budget: c.Budget,
		Reserve: c.Reserve, Machine: c.Machine, Limit: st.Limit, Remaining: st.Remaining, ResetAt: st.ResetAt, VIP: st.VIP, Level: st.Level,
		Refused: st.Refused, All: Languages}
	if v.Languages == nil {
		v.Languages = []string{}
	}
	if v.Libraries == nil {
		v.Libraries = []int{}
	}
	if st.ResetAt != nil && time.Now().After(*st.ResetAt) { // the day is over: full again until the service says otherwise
		v.ResetAt = nil
		if st.Limit > 0 {
			v.Remaining = st.Limit
		}
	}
	if st.PausedUntil != nil && time.Now().Before(*st.PausedUntil) {
		v.PausedUntil, v.PauseWhy = st.PausedUntil, st.PauseWhy
	}
	if st.AutoPausedUntil != nil && time.Now().Before(*st.AutoPausedUntil) {
		v.AutoPausedUntil, v.AutoPauseWhy = st.AutoPausedUntil, st.AutoPauseWhy
	}
	v.AutoBudget, v.KeptByHand = budget(c, st.Limit)
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE auto AND counted), count(*) FILTER (WHERE NOT counted) FROM subtitle_downloads
		WHERE at > now() - interval '24 hours'`).Scan(&v.AutoUsed, &v.Failed)
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FROM subtitle_wants`).Scan(&v.Waiting)
	return v, nil
}

// Settings is what Save takes. An empty APIKey or Password keeps the stored
// one; Remove forgets key, account and sign-in.
type Settings struct {
	APIKey    string   `json:"api_key"`
	Username  string   `json:"username"`
	Password  string   `json:"password"`
	Remove    bool     `json:"remove"`
	Languages []string `json:"languages"`
	Auto      bool     `json:"auto"`
	Libraries []int    `json:"libraries"`
	Budget    int      `json:"budget"`
	Reserve   int      `json:"reserve"`
	Machine   bool     `json:"machine"`
}

// Save stores the settings. New sign-in data is tried at the service first
// (opensubtitles.ErrLogin, ErrKey).
func (s *Service) Save(ctx context.Context, in Settings) error {
	c, _, err := s.config(ctx)
	if err != nil {
		return err
	}
	var langs []string
	for _, l := range in.Languages {
		if Track(l) == "" {
			return ErrLanguage
		}
		if !slices.Contains(langs, l) {
			langs = append(langs, l)
		}
	}
	if len(langs) > MaxLanguages || in.Budget < 0 || in.Budget > 100000 || in.Reserve < 0 || in.Reserve > 100000 {
		return ErrLanguage
	}
	if in.Auto && !c.Auto || c.AutoSince == "" {
		c.AutoSince = time.Now().UTC().Format(time.RFC3339) // what is there already is not fetched in one sweep
	}
	if !in.Auto && c.Auto { // what it looked for by itself is no longer wanted
		if _, err := s.pool.Exec(ctx, `DELETE FROM subtitle_wants WHERE NOT manual`); err != nil {
			return err
		}
	}
	c.Languages, c.Auto, c.Libraries, c.Budget, c.Reserve, c.Machine = langs, in.Auto, in.Libraries, in.Budget, in.Reserve, in.Machine
	in.Username = strings.TrimSpace(in.Username)
	var change func(st *state) // the sign-ins of the last hour stay counted whatever changes
	switch {
	case in.Remove:
		c.APIKeyEnc, c.Username, c.PasswordEnc, c.Auto = "", "", "", false
		change = func(st *state) { *st = state{Remaining: -1, Logins: st.Logins} }
		s.uses.Forget(ctx, Use)
	case in.APIKey != "" || in.Password != "" || in.Username != c.Username:
		key, pass := strings.TrimSpace(in.APIKey), in.Password
		if key == "" {
			key, _ = s.box.Open(c.APIKeyEnc)
		}
		if pass == "" && in.Username == c.Username {
			pass, _ = s.box.Open(c.PasswordEnc)
		}
		if key == "" || in.Username == "" || pass == "" {
			return ErrNotSetUp
		}
		sess, err := s.signIn(ctx, s.apiFor(key), in.Username, pass)
		if err != nil {
			return err
		}
		c.APIKeyEnc, c.Username, c.PasswordEnc = s.box.Seal(key), in.Username, s.box.Seal(pass)
		fresh := s.signedIn(sess)
		if a, err := s.apiFor(key).User(ctx, sess); err == nil { // what is left today (the sign-in does not say)
			fresh.Remaining = a.Remaining
		}
		change = func(st *state) { fresh.Logins = st.Logins; *st = fresh }
		s.uses.Forget(ctx, Use)
		s.uses.Note(Use, nil, "")
	}
	if err := s.save(ctx, configKey, c); err != nil {
		return err
	}
	if change != nil {
		if _, err := s.update(ctx, change); err != nil {
			return err
		}
	}
	s.Wake()
	return nil
}

func (s *Service) signedIn(sess opensubtitles.Session) state {
	st := state{TokenEnc: s.box.Seal(sess.Token), Base: sess.Base, Limit: sess.Account.Allowed, Remaining: sess.Account.Remaining,
		Level: sess.Account.Level, VIP: sess.Account.VIP}
	return st
}

// update changes what is stored of the service's answers.
func (s *Service) update(ctx context.Context, f func(st *state)) (state, error) {
	s.stMu.Lock()
	defer s.stMu.Unlock()
	_, st, err := s.config(ctx)
	if err != nil {
		return st, err
	}
	f(&st)
	return st, s.save(ctx, stateKey, st)
}

// signIn signs in, by hand or by the panel itself at most maxLogins times an
// hour: a third of what the service allows.
func (s *Service) signIn(ctx context.Context, c *opensubtitles.Client, user, pass string) (opensubtitles.Session, error) {
	var wait time.Duration
	now := time.Now()
	if _, err := s.update(ctx, func(st *state) {
		st.Logins = slices.DeleteFunc(st.Logins, func(t time.Time) bool { return now.Sub(t) > time.Hour })
		if len(st.Logins) >= maxLogins {
			wait = time.Hour - now.Sub(st.Logins[0])
			return
		}
		st.Logins = append(st.Logins, now)
	}); err != nil {
		return opensubtitles.Session{}, err
	}
	if wait > 0 {
		return opensubtitles.Session{}, &opensubtitles.RateError{Wait: wait}
	}
	return c.Login(ctx, user, pass)
}

// TokenError: the service took the sign-in and refused its token. Nothing is
// asked of it until Until.
type TokenError struct{ Until time.Time }

func (e *TokenError) Error() string { return "opensubtitles: the sign-in's token is refused" }

// apiFor is the API client for key (kept while the key stays).
func (s *Service) apiFor(key string) *opensubtitles.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.c == nil || s.cKey != key {
		s.c, s.cKey = s.client(key), key
	}
	return s.c
}

// note keeps how a use of the service went, and its pauses.
func (s *Service) note(ctx context.Context, err error) {
	var re *opensubtitles.RateError
	var qe *opensubtitles.QuotaError
	var te *TokenError
	problem := ""
	switch {
	case errors.As(err, &re):
		until := time.Now().Add(re.Wait)
		_, _ = s.update(ctx, func(st *state) {
			if st.PausedUntil == nil || st.PausedUntil.Before(until) {
				st.PausedUntil, st.PauseWhy = &until, "rate"
			}
		})
		return // slower, not broken
	case errors.As(err, &qe):
		_, _ = s.update(ctx, func(st *state) {
			st.Remaining = 0
			at := qe.ResetAt
			if !at.After(time.Now().Add(time.Minute)) { // not told when, or a time that is over here: asked again in an hour
				at = time.Now().Add(time.Hour)
			}
			st.ResetAt = &at
		})
		return // used up, not broken
	case errors.Is(err, opensubtitles.ErrLogin):
		problem = "login"
	case errors.Is(err, opensubtitles.ErrKey):
		problem = "key"
	case errors.As(err, &te):
		problem = "token"
	}
	s.uses.Note(Use, err, problem)
}

// call runs f with a sign-in: the stored one, or a new one when there is none
// or the service no longer takes it. A refused sign-in is not repeated, and
// when the service refuses the token of a sign-in it has just taken, nothing
// is asked of it for tokenPause: the panel never signs in again and again.
func (s *Service) call(ctx context.Context, f func(c *opensubtitles.Client, sess opensubtitles.Session) error) error {
	cfg, st, err := s.config(ctx)
	if err != nil {
		return err
	}
	if !cfg.connected() {
		return ErrNotSetUp
	}
	if st.Refused {
		return opensubtitles.ErrLogin
	}
	if st.PausedUntil != nil {
		if d := time.Until(*st.PausedUntil); d > 0 && st.PauseWhy == "token" {
			return &TokenError{Until: *st.PausedUntil}
		} else if d > 0 {
			return &opensubtitles.RateError{Wait: d}
		}
	}
	key, err := s.box.Open(cfg.APIKeyEnc)
	if err != nil {
		return err
	}
	c := s.apiFor(key)
	login := func() (opensubtitles.Session, error) {
		pass, err := s.box.Open(cfg.PasswordEnc)
		if err != nil {
			return opensubtitles.Session{}, err
		}
		sess, err := s.signIn(ctx, c, cfg.Username, pass)
		if errors.Is(err, opensubtitles.ErrLogin) {
			_, _ = s.update(ctx, func(st *state) { st.Refused, st.TokenEnc = true, "" })
		}
		if err != nil {
			return sess, err
		}
		_, err = s.update(ctx, func(st *state) {
			n := s.signedIn(sess)
			st.TokenEnc, st.Base, st.Level, st.VIP = n.TokenEnc, n.Base, n.Level, n.VIP
			if n.Limit > 0 {
				st.Limit = n.Limit
			}
		})
		return sess, err
	}
	sess := opensubtitles.Session{Base: st.Base}
	if st.TokenEnc != "" {
		sess.Token, _ = s.box.Open(st.TokenEnc)
	}
	fresh := false
	if sess.Token == "" {
		if sess, err = login(); err != nil {
			s.note(ctx, err)
			return err
		}
		fresh = true
	}
	err = f(c, sess)
	if errors.Is(err, opensubtitles.ErrExpired) && !fresh {
		if sess, err = login(); err == nil {
			fresh = true
			err = f(c, sess)
		}
	}
	if errors.Is(err, opensubtitles.ErrExpired) && fresh {
		until := time.Now().Add(tokenPause)
		_, _ = s.update(ctx, func(st *state) { st.TokenEnc, st.PausedUntil, st.PauseWhy = "", &until, "token" })
		err = &TokenError{Until: until}
	}
	if ctx.Err() == nil {
		s.note(ctx, err)
	}
	return err
}

// Test asks what the account may download, with the sign-in the panel has
// (a new one only when the service no longer takes it). Asked by hand, it
// ends a stop after failures: the panel tries again.
func (s *Service) Test(ctx context.Context) (View, error) {
	if _, err := s.update(ctx, func(st *state) {
		st.Refused = false
		if st.PauseWhy == "token" {
			st.PausedUntil, st.PauseWhy = nil, ""
		}
	}); err != nil {
		return View{}, err
	}
	err := s.call(ctx, func(c *opensubtitles.Client, sess opensubtitles.Session) error {
		a, err := c.User(ctx, sess)
		if err != nil {
			return err
		}
		return s.left(ctx, a.Allowed, a.Remaining, time.Time{}, a)
	})
	if err != nil {
		return View{}, err
	}
	if _, err := s.update(ctx, func(st *state) { st.Fails, st.AutoPausedUntil, st.AutoPauseWhy = 0, nil, "" }); err != nil {
		return View{}, err
	}
	s.Wake()
	return s.View(ctx)
}

// left stores what the service said is left: its own count and its own time
// (reset, on this machine's clock) are what the panel goes by. remaining -1:
// it did not say.
func (s *Service) left(ctx context.Context, limit, remaining int, reset time.Time, a opensubtitles.Account) error {
	_, err := s.update(ctx, func(st *state) {
		if limit > 0 {
			st.Limit = limit
		}
		if remaining >= 0 {
			st.Remaining = remaining
		}
		switch {
		case !reset.IsZero():
			st.ResetAt = &reset
		case st.Remaining == 0 && (st.ResetAt == nil || !st.ResetAt.After(time.Now())): // not told when it is full again: asked again in an hour
			at := time.Now().Add(time.Hour)
			st.ResetAt = &at
		case st.Remaining > 0 && st.ResetAt != nil && time.Now().After(*st.ResetAt):
			st.ResetAt = nil
		}
		if a.Level != "" {
			st.Level, st.VIP = a.Level, a.VIP
		}
	})
	return err
}

// Subtitle is a subtitle added to a title.
type Subtitle struct {
	ID        int64     `json:"id"`
	ItemID    int64     `json:"item_id"`
	EpisodeID int64     `json:"episode_id"` // 0: the movie
	Lang      string    `json:"lang"`
	Source    string    `json:"source"` // upload | opensubtitles
	Forced    bool      `json:"forced"`
	Hearing   bool      `json:"hearing"`
	Machine   bool      `json:"machine"`
	Name      string    `json:"name"`
	Release   string    `json:"release"`
	Auto      bool      `json:"auto"`
	By        string    `json:"created_by"`
	At        time.Time `json:"created_at"`
	Size      int       `json:"size"`
}

const subCols = `id, item_id, COALESCE(episode_id, 0), lang, source, forced, hearing, machine, name, release, auto, created_by, created_at, size`

func scanSub(row pgx.Row) (Subtitle, error) {
	var x Subtitle
	err := row.Scan(&x.ID, &x.ItemID, &x.EpisodeID, &x.Lang, &x.Source, &x.Forced, &x.Hearing, &x.Machine, &x.Name, &x.Release, &x.Auto, &x.By, &x.At, &x.Size)
	return x, err
}

// List returns a title's added subtitles (a series: of all its episodes).
func (s *Service) List(ctx context.Context, itemID int64) ([]Subtitle, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+subCols+` FROM title_subtitles WHERE item_id = $1 ORDER BY episode_id NULLS FIRST, lang, forced`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Subtitle{}
	for rows.Next() {
		x, err := scanSub(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// Pack compresses a subtitle's WebVTT as it is stored (title_subtitles.vtt_gz).
func Pack(vtt []byte) []byte {
	var b bytes.Buffer
	w, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	_, _ = w.Write(vtt)
	_ = w.Close()
	return b.Bytes()
}

// Unpack is a stored subtitle's WebVTT.
func Unpack(gz []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	vtt, err := io.ReadAll(io.LimitReader(r, ingest.MaxSubtitleBytes+1))
	if err == nil && len(vtt) > ingest.MaxSubtitleBytes {
		err = errors.New("subtitles: a stored subtitle is larger than one can be")
	}
	return vtt, err
}

// VTT returns an added subtitle's text with its title and the name of its
// content (key).
func (s *Service) VTT(ctx context.Context, id int64) (itemID, episodeID int64, lang, key string, vtt []byte, err error) {
	var gz []byte
	err = s.pool.QueryRow(ctx, `SELECT item_id, COALESCE(episode_id, 0), lang, key, vtt_gz FROM title_subtitles WHERE id = $1`, id).Scan(&itemID, &episodeID, &lang, &key, &gz)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, "", "", nil, ErrNotFound
	}
	if err == nil {
		vtt, err = Unpack(gz)
	}
	return
}

// title is what a search needs of a movie or an episode.
type title struct {
	Kind            string
	TMDB            int
	IMDB            string
	Season, Episode int
	Library         int
	Name            string
	Own, Files      int      // files on the stream servers; links and files
	Has             []string // languages its files have whole subtitles in (ISO 639-2): a forced track is not the language being there
	Tracks          []mediainfo.Sub
}

func (s *Service) title(ctx context.Context, itemID, episodeID int64) (title, error) {
	var t title
	var tmdb *int
	var adult bool
	err := s.pool.QueryRow(ctx, `SELECT i.kind, i.tmdb_id, i.imdb_id, i.library_id, i.title, COALESCE(e.season, 0), COALESCE(e.episode, 0), l.adult
		FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id LEFT JOIN vod_episodes e ON e.item_id = i.id AND e.id = $2
		WHERE i.id = $1 AND ($2 = 0 OR e.id IS NOT NULL)`, itemID, episodeID).Scan(&t.Kind, &tmdb, &t.IMDB, &t.Library, &t.Name, &t.Season, &t.Episode, &adult)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	if adult {
		return t, ErrAdult
	}
	if (t.Kind == "series") != (episodeID > 0) {
		return t, ErrNoEpisode
	}
	if tmdb != nil {
		t.TMDB = *tmdb
	}
	// its links and files, and the subtitles its own files carry
	rows, err := s.pool.Query(ctx, `SELECT f.source_url LIKE 'engine://%', COALESCE(ev.media, f.media)
		FROM vod_files f LEFT JOIN engine_vod_files ev ON f.source_url = 'engine://' || ev.id AND ev.state = 'ready'
		WHERE f.root_id IS NULL AND (($2 = 0 AND f.item_id = $1 AND f.episode_id IS NULL) OR ($2 > 0 AND f.episode_id = $2))`, itemID, episodeID)
	if err != nil {
		return t, err
	}
	defer rows.Close()
	for rows.Next() {
		var own bool
		var media []byte
		if err := rows.Scan(&own, &media); err != nil {
			return t, err
		}
		t.Files++
		if own {
			t.Own++
		}
		var mi mediainfo.Info
		_ = json.Unmarshal(media, &mi)
		for _, x := range mi.Subs {
			if !slices.Contains(t.Tracks, x) && len(t.Tracks) < 64 {
				t.Tracks = append(t.Tracks, x)
			}
			if l := trackOf(x.Lang); x.Lang != "" && !x.Forced && !slices.Contains(t.Has, l) {
				t.Has = append(t.Has, l)
			}
		}
	}
	return t, rows.Err()
}

func (t title) query(langs []string, machine, whole bool) (opensubtitles.Query, error) {
	q := opensubtitles.Query{Languages: langs, Machine: machine, NoForced: whole}
	switch {
	case t.Kind == "series" && t.TMDB > 0:
		q.ParentTMDB, q.Season, q.Episode = t.TMDB, t.Season, t.Episode
	case t.Kind == "series" && t.IMDB != "":
		q.ParentIMDB, q.Season, q.Episode = t.IMDB, t.Season, t.Episode
	case t.TMDB > 0:
		q.TMDB = t.TMDB
	case t.IMDB != "":
		q.IMDB = t.IMDB
	default:
		return q, ErrNoIDs
	}
	return q, nil
}

func foundKey(itemID, episodeID int64) string { return fmt.Sprintf("%d/%d", itemID, episodeID) }

// Search asks the service for subtitles of a movie (episodeID 0) or an
// episode in one language ("": the wanted ones). It costs no download. Those
// with only what is foreign in the film are among them, marked (Hit.Forced).
func (s *Service) Search(ctx context.Context, itemID, episodeID int64, lang string, machine bool) ([]opensubtitles.Hit, error) {
	return s.search(ctx, itemID, episodeID, lang, machine, false)
}

// search: whole leaves out the subtitles with only what is foreign in the
// film (what the panel takes by itself is a language's whole text).
func (s *Service) search(ctx context.Context, itemID, episodeID int64, lang string, machine, whole bool) ([]opensubtitles.Hit, error) {
	t, err := s.title(ctx, itemID, episodeID)
	if err != nil {
		return nil, err
	}
	cfg, _, err := s.config(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.connected() {
		return nil, ErrNotSetUp
	}
	langs := cfg.Languages
	if lang != "" {
		if Track(lang) == "" {
			return nil, ErrLanguage
		}
		langs = []string{lang}
	}
	q, err := t.query(langs, machine, whole)
	if err != nil {
		return nil, err
	}
	var hits []opensubtitles.Hit
	err = s.call(ctx, func(c *opensubtitles.Client, sess opensubtitles.Session) error {
		hits, err = c.Search(ctx, sess, q)
		return err
	})
	if err != nil {
		return nil, err
	}
	hits = slices.DeleteFunc(hits, func(h opensubtitles.Hit) bool { return Track(h.Language) == "" })
	if len(hits) > 50 {
		hits = hits[:50]
	}
	set := foundSet{at: time.Now(), hits: map[int64]opensubtitles.Hit{}}
	for _, h := range hits {
		set.hits[h.FileID] = h
	}
	s.mu.Lock()
	for k, f := range s.found {
		if time.Since(f.at) > 30*time.Minute {
			delete(s.found, k)
		}
	}
	s.found[foundKey(itemID, episodeID)] = set
	s.mu.Unlock()
	if hits == nil {
		hits = []opensubtitles.Hit{}
	}
	return hits, nil
}

// Take downloads a file of the last search for the title and makes it the
// title's subtitle in its language (one that is there is replaced).
func (s *Service) Take(ctx context.Context, itemID, episodeID, fileID int64, by string) (Subtitle, error) {
	s.mu.Lock()
	h, ok := s.found[foundKey(itemID, episodeID)].hits[fileID]
	s.mu.Unlock()
	if !ok {
		return Subtitle{}, ErrStale
	}
	x, _, err := s.take(ctx, itemID, episodeID, h, by, false, true)
	if err == nil { // it works: what the panel does by itself may go on
		_, _ = s.update(ctx, func(st *state) { st.Fails = 0 })
	}
	return x, err
}

// locked runs f while this process holds the database's lock name: two panel
// processes on one database do not do the same work twice. wait false: when
// another holds it, f is not run (held false). The lock lives on a connection
// of its own, not one of the pool's: a small pool is never used up by those
// that wait, and the lock goes when this process does.
func (s *Service) locked(ctx context.Context, name string, wait bool, f func() error) (held bool, err error) {
	conn, err := pgx.ConnectConfig(ctx, s.pool.Config().ConnConfig)
	if err != nil {
		return false, err
	}
	defer conn.Close(context.Background())
	if wait {
		if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtext($1))`, name); err != nil {
			return false, err
		}
	} else if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, name).Scan(&held); err != nil || !held {
		return false, err
	}
	return true, f()
}

const (
	lockRound = "iptvos.subtitles.round"
	lockTake  = "iptvos.subtitles.take"
	// linkGood is how long a link is read again (the service: three hours).
	linkGood = opensubtitles.LinkLife - 10*time.Minute
)

// take makes file h of the service the title's subtitle. A download request
// counts against the account whatever comes of it, so each file is asked for
// once: the link is kept and read again while it is good, and only byHand is
// a file whose link was asked before asked for anew. auto: within the
// panel's own budget. asked: a download request went to the service.
func (s *Service) take(ctx context.Context, itemID, episodeID int64, h opensubtitles.Hit, by string, auto, byHand bool) (out Subtitle, asked bool, err error) {
	s.takeMu.Lock()
	defer s.takeMu.Unlock()
	_, err = s.locked(ctx, lockTake, true, func() error {
		var err error
		out, err = s.takeOne(ctx, itemID, episodeID, h, by, auto, byHand, &asked)
		return err
	})
	return out, asked, err
}

func (s *Service) takeOne(ctx context.Context, itemID, episodeID int64, h opensubtitles.Hit, by string, auto, byHand bool, asked *bool) (Subtitle, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+subCols+` FROM title_subtitles WHERE item_id = $1 AND COALESCE(episode_id, 0) = $2 AND provider_id = $3 AND source = 'opensubtitles'`, itemID, episodeID, h.FileID)
	if have, err := scanSub(row); err == nil {
		return have, nil // the title has this file
	}
	forget := func() { _, _ = s.pool.Exec(ctx, `DELETE FROM subtitle_links WHERE file_id = $1`, h.FileID) }
	var enc string
	var since time.Time
	err := s.pool.QueryRow(ctx, `SELECT link_enc, asked_at FROM subtitle_links WHERE file_id = $1`, h.FileID).Scan(&enc, &since)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Subtitle{}, err
	}
	var body []byte
	got := false
	if err == nil {
		age := time.Since(since)
		link, _ := s.box.Open(enc)
		if link != "" && age < linkGood {
			if body, err = s.fetch(ctx, link); err == nil || errors.Is(err, opensubtitles.ErrLarge) {
				got = true
			}
		} else {
			err = nil
		}
		if !got && !byHand {
			return Subtitle{}, &LinkError{FileID: h.FileID, Age: age, Gone: err == nil, Err: err}
		}
	}
	if !got {
		var l opensubtitles.Link
		err = s.call(ctx, func(c *opensubtitles.Client, sess opensubtitles.Session) error {
			var err error
			l, err = c.Download(ctx, sess, h.FileID)
			if errors.Is(err, opensubtitles.ErrExpired) {
				return err // asked again with a new sign-in
			}
			*asked = true
			// only what the service counted counts; what failed is kept apart
			// (a link that is not the service's: it answered, so it counted)
			_, _ = s.pool.Exec(ctx, `INSERT INTO subtitle_downloads (auto, counted) VALUES ($1, $2)`, auto, err == nil || errors.Is(err, opensubtitles.ErrHost))
			if err != nil {
				return err
			}
			hit, _ := json.Marshal(h)
			if _, err := s.pool.Exec(ctx, `INSERT INTO subtitle_links (file_id, link_enc, hit) VALUES ($1, $2, $3)
				ON CONFLICT (file_id) DO UPDATE SET link_enc = EXCLUDED.link_enc, hit = EXCLUDED.hit, asked_at = now()`, h.FileID, s.box.Seal(l.URL), hit); err != nil {
				s.log.Warn("log.subtitles_link_not_kept", "error", err.Error())
			}
			_, _ = s.update(ctx, func(st *state) {
				if l.Remaining < 0 && st.Remaining > 0 {
					st.Remaining-- // it did not say what is left: one less
				}
			})
			return s.left(ctx, 0, l.Remaining, l.ResetAt, opensubtitles.Account{})
		})
		if err != nil {
			return Subtitle{}, err
		}
		if body, err = s.fetch(ctx, l.URL); err != nil && !errors.Is(err, opensubtitles.ErrLarge) {
			return Subtitle{}, &LinkError{FileID: h.FileID, Err: err}
		}
	}
	if errors.Is(err, opensubtitles.ErrLarge) {
		forget()
		return Subtitle{}, badFile(ingest.ErrSubtitleLarge)
	}
	x, err := s.store(ctx, Subtitle{ItemID: itemID, EpisodeID: episodeID, Lang: h.Language, Source: "opensubtitles", Forced: h.Forced, Hearing: h.Hearing,
		Machine: h.Machine, Name: h.Name, Release: h.Release, Auto: auto, By: by}, h.FileID, body)
	var bad *BadFileError
	if err == nil || errors.As(err, &bad) {
		forget() // it is here, or it is no subtitle: the link is of no use any more
	}
	return x, err
}

// fetch reads the file of a link the service gave; it costs nothing.
func (s *Service) fetch(ctx context.Context, link string) ([]byte, error) {
	cfg, st, err := s.config(ctx)
	if err != nil {
		return nil, err
	}
	if st.PausedUntil != nil && st.PauseWhy == "rate" {
		if d := time.Until(*st.PausedUntil); d > 0 {
			return nil, &opensubtitles.RateError{Wait: d}
		}
	}
	key, err := s.box.Open(cfg.APIKeyEnc)
	if err != nil || key == "" {
		return nil, ErrNotSetUp
	}
	return s.apiFor(key).Fetch(ctx, link, ingest.MaxSubtitleBytes)
}

// Upload makes a subtitle file (.srt or .vtt) the title's subtitle in lang.
func (s *Service) Upload(ctx context.Context, itemID, episodeID int64, lang string, forced, hearing bool, name string, body []byte, by string) (Subtitle, error) {
	if Track(lang) == "" {
		return Subtitle{}, ErrLanguage
	}
	t, err := s.title(ctx, itemID, episodeID)
	if err != nil {
		return Subtitle{}, err
	}
	if t.Files == 0 {
		return Subtitle{}, ErrNoFile
	}
	if r := []rune(name); len(r) > 200 {
		name = string(r[:200])
	}
	return s.store(ctx, Subtitle{ItemID: itemID, EpisodeID: episodeID, Lang: lang, Source: "upload", Forced: forced, Hearing: hearing, Name: name, By: by}, 0, body)
}

// contentKey names a subtitle's files on the stream servers by what is in
// them; a forced one with the same text is another.
func contentKey(vtt []byte, forced bool) string {
	h := sha256.New()
	h.Write(vtt)
	if forced {
		h.Write([]byte{0, 'f'})
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// store cleans a file and makes it the title's subtitle in its language: the
// whole text, or (forced) only what is foreign in the film. One of the same
// kind that is there is replaced; a title takes MaxPerTitle (ErrTooMany).
func (s *Service) store(ctx context.Context, x Subtitle, providerID int64, body []byte) (Subtitle, error) {
	vtt, err := ingest.SubtitleVTT(body, Track(x.Lang))
	if err != nil {
		return x, badFile(err)
	}
	var episode *int64
	if x.EpisodeID > 0 {
		episode = &x.EpisodeID
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return x, err
	}
	defer tx.Rollback(context.Background())
	// one at a time per title, so that the count holds
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('iptvos.subtitles.title'), hashtext($1))`, foundKey(x.ItemID, x.EpisodeID)); err != nil {
		return x, err
	}
	var others int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM title_subtitles WHERE item_id = $1 AND COALESCE(episode_id, 0) = $2 AND NOT (lang = $3 AND forced = $4)`,
		x.ItemID, x.EpisodeID, x.Lang, x.Forced).Scan(&others); err != nil {
		return x, err
	}
	if others >= MaxPerTitle {
		return x, ErrTooMany
	}
	row := tx.QueryRow(ctx, `INSERT INTO title_subtitles (item_id, episode_id, lang, source, forced, hearing, machine, name, release, provider_id, key, vtt_gz, size, auto, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (item_id, COALESCE(episode_id, 0), lang, forced) DO UPDATE SET source = EXCLUDED.source, hearing = EXCLUDED.hearing,
			machine = EXCLUDED.machine, name = EXCLUDED.name, release = EXCLUDED.release, provider_id = EXCLUDED.provider_id, key = EXCLUDED.key,
			vtt_gz = EXCLUDED.vtt_gz, size = EXCLUDED.size, auto = EXCLUDED.auto, created_by = EXCLUDED.created_by, created_at = now()
		RETURNING `+subCols, x.ItemID, episode, x.Lang, x.Source, x.Forced, x.Hearing, x.Machine, x.Name, x.Release, providerID,
		contentKey(vtt, x.Forced), Pack(vtt), len(vtt), x.Auto, x.By)
	out, err := scanSub(row)
	if err != nil {
		return x, err
	}
	if !x.Forced { // the language is there now; a forced one is not the language being there
		if _, err := tx.Exec(ctx, `DELETE FROM subtitle_wants WHERE item_id = $1 AND episode_id = $2 AND lang = $3`, x.ItemID, x.EpisodeID, x.Lang); err != nil {
			return x, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return x, err
	}
	s.tell()
	return out, nil
}

func (s *Service) tell() {
	s.mu.Lock()
	f := s.changed
	s.mu.Unlock()
	if f != nil {
		f()
	}
}

// Delete removes an added subtitle of the title.
func (s *Service) Delete(ctx context.Context, itemID, id int64) (Subtitle, error) {
	x, err := scanSub(s.pool.QueryRow(ctx, `DELETE FROM title_subtitles WHERE id = $1 AND item_id = $2 RETURNING `+subCols, id, itemID))
	if errors.Is(err, pgx.ErrNoRows) {
		return x, ErrNotFound
	}
	if err == nil {
		s.tell()
	}
	return x, err
}

// Missing are the wanted languages a movie or an episode has no whole
// subtitle in: neither in its own files nor added. A forced one (only what is
// foreign in the film) is not the language being there.
func (s *Service) missing(ctx context.Context, itemID, episodeID int64, t title, langs []string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT lang FROM title_subtitles WHERE item_id = $1 AND COALESCE(episode_id, 0) = $2 AND NOT forced`, itemID, episodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	has := slices.Clone(t.Has)
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		has = append(has, Track(l))
	}
	var out []string
	for _, l := range langs {
		if !slices.Contains(has, Track(l)) {
			out = append(out, l)
		}
	}
	return out, rows.Err()
}

// WantSeason queues every episode of a season that has no subtitle in one of
// langs (nil: the wanted languages); the panel takes them one after the
// other, within what the account has left. It returns how many are queued.
func (s *Service) WantSeason(ctx context.Context, itemID int64, season int, langs []string) (int, error) {
	cfg, _, err := s.config(ctx)
	if err != nil {
		return 0, err
	}
	if !cfg.connected() {
		return 0, ErrNotSetUp
	}
	if len(langs) == 0 {
		langs = cfg.Languages
	}
	for _, l := range langs {
		if Track(l) == "" {
			return 0, ErrLanguage
		}
	}
	rows, err := s.pool.Query(ctx, `SELECT id FROM vod_episodes WHERE item_id = $1 AND season = $2 ORDER BY episode`, itemID, season)
	if err != nil {
		return 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		t, err := s.title(ctx, itemID, id)
		if err != nil || t.Files == 0 {
			continue
		}
		miss, err := s.missing(ctx, itemID, id, t, langs)
		if err != nil {
			return n, err
		}
		for _, l := range miss {
			if _, err := s.pool.Exec(ctx, `INSERT INTO subtitle_wants (item_id, episode_id, lang, manual) VALUES ($1, $2, $3, true)
				ON CONFLICT (item_id, episode_id, lang) DO UPDATE SET manual = true, next_at = now()`, itemID, id, l); err != nil {
				return n, err
			}
			n++
		}
	}
	s.Wake()
	return n, nil
}

// Want is a subtitle the panel still looks for.
type Want struct {
	EpisodeID int64     `json:"episode_id"`
	Lang      string    `json:"lang"`
	Manual    bool      `json:"manual"`
	Tries     int       `json:"tries"`
	NextAt    time.Time `json:"next_at"`
	Error     string    `json:"error"`
}

// Wants lists what is still looked for of a title.
func (s *Service) Wants(ctx context.Context, itemID int64) ([]Want, error) {
	rows, err := s.pool.Query(ctx, `SELECT episode_id, lang, manual, tries, next_at, last_error FROM subtitle_wants WHERE item_id = $1 ORDER BY episode_id, lang`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Want{}
	for rows.Next() {
		var w Want
		if err := rows.Scan(&w.EpisodeID, &w.Lang, &w.Manual, &w.Tries, &w.NextAt, &w.Error); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// Info says what adding a subtitle to a movie or an episode does.
type Info struct {
	// Delivery: "server" (its file on the stream servers gets it, apps see it
	// in the film's HLS), "external" (no file of ours: the web player only),
	// "none" (no link or file).
	Delivery string `json:"delivery"`
	// Tracks are the subtitles its files carry: in the file, or from a file
	// beside it at the import.
	Tracks []mediainfo.Sub `json:"tracks"`
}

// Info of a movie (episodeID 0) or an episode.
func (s *Service) Info(ctx context.Context, itemID, episodeID int64) (Info, error) {
	t, err := s.title(ctx, itemID, episodeID)
	if err != nil {
		return Info{}, err
	}
	in := Info{Delivery: "none", Tracks: t.Tracks}
	switch {
	case t.Own > 0:
		in.Delivery = "server"
	case t.Files > 0:
		in.Delivery = "external"
	}
	if in.Tracks == nil {
		in.Tracks = []mediainfo.Sub{}
	}
	return in, nil
}
