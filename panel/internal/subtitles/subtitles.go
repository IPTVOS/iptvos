// Package subtitles gives movies and episodes subtitles after their import:
// uploaded by the operator, or taken from OpenSubtitles with the operator's
// own API key and account, by hand or by the panel itself within a daily
// budget. Each is stored once in the panel's database as clean WebVTT; the
// stream servers get them from there (streamlink), viewers never cause a
// download.
package subtitles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
)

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
}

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

	mu     sync.Mutex
	c      *opensubtitles.Client
	cKey   string
	found  map[string]foundSet // the last searches, by title
	paused time.Time           // no request before (the service asked for a pause)
	wake   chan struct{}
	gaps   []time.Duration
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
	Configured bool        `json:"configured"`
	Username   string      `json:"username"`
	Languages  []string    `json:"languages"`
	Auto       bool        `json:"auto"`
	Libraries  []int       `json:"libraries"`
	Budget     int         `json:"budget"`  // as set (0: the default)
	Reserve    int         `json:"reserve"` // as set (0: the default)
	Machine    bool        `json:"machine"`
	Limit      int         `json:"limit"`     // the account's downloads in 24 hours (0: not known yet)
	Remaining  int         `json:"remaining"` // -1: not known
	ResetAt    *time.Time  `json:"reset_at"`
	VIP        bool        `json:"vip"`
	Level      string      `json:"level"`
	Refused    bool        `json:"refused"`
	AutoBudget int         `json:"auto_budget"`  // in effect
	AutoUsed   int         `json:"auto_used"`    // taken by the panel itself in the last 24 hours
	KeptByHand int         `json:"kept_by_hand"` // in effect
	Waiting    int         `json:"waiting"`      // titles and languages still looked for
	All        [][2]string `json:"all"`          // the languages to choose from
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
	v.AutoBudget, v.KeptByHand = budget(c, st.Limit)
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FROM subtitle_downloads WHERE auto AND at > now() - interval '24 hours'`).Scan(&v.AutoUsed)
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
	c, st, err := s.config(ctx)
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
	switch {
	case in.Remove:
		c.APIKeyEnc, c.Username, c.PasswordEnc, c.Auto = "", "", "", false
		st = state{Remaining: -1}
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
		sess, err := s.apiFor(key).Login(ctx, in.Username, pass)
		if err != nil {
			return err
		}
		c.APIKeyEnc, c.Username, c.PasswordEnc = s.box.Seal(key), in.Username, s.box.Seal(pass)
		st = s.signedIn(sess)
		if a, err := s.apiFor(key).User(ctx, sess); err == nil { // what is left today (the sign-in does not say)
			st.Remaining = a.Remaining
		}
		s.uses.Forget(ctx, Use)
		s.uses.Note(Use, nil, "")
	}
	if err := s.save(ctx, configKey, c); err != nil {
		return err
	}
	if err := s.save(ctx, stateKey, st); err != nil {
		return err
	}
	s.Wake()
	return nil
}

func (s *Service) signedIn(sess opensubtitles.Session) state {
	st := state{TokenEnc: s.box.Seal(sess.Token), Base: sess.Base, Limit: sess.Account.Allowed, Remaining: sess.Account.Remaining,
		Level: sess.Account.Level, VIP: sess.Account.VIP}
	return st
}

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
	problem := ""
	switch {
	case errors.As(err, &re):
		s.mu.Lock()
		s.paused = time.Now().Add(re.Wait)
		s.mu.Unlock()
		return // slower, not broken
	case errors.As(err, &qe):
		if _, st, cerr := s.config(ctx); cerr == nil {
			st.Remaining = 0
			at := qe.ResetAt
			if at.IsZero() { // not told when: asked again in an hour
				at = time.Now().Add(time.Hour)
			}
			st.ResetAt = &at
			_ = s.save(ctx, stateKey, st)
		}
		return // used up, not broken
	case errors.Is(err, opensubtitles.ErrLogin):
		problem = "login"
	case errors.Is(err, opensubtitles.ErrKey):
		problem = "key"
	}
	s.uses.Note(Use, err, problem)
}

// call runs f with a sign-in: the stored one, or a new one when there is none
// or the service no longer takes it. A refused sign-in is not repeated.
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
	s.mu.Lock()
	paused := s.paused
	s.mu.Unlock()
	if d := time.Until(paused); d > 0 {
		return &opensubtitles.RateError{Wait: d}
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
		sess, err := c.Login(ctx, cfg.Username, pass)
		if errors.Is(err, opensubtitles.ErrLogin) {
			st.Refused, st.TokenEnc = true, ""
			_ = s.save(ctx, stateKey, st)
		}
		if err != nil {
			return sess, err
		}
		keep := st
		st = s.signedIn(sess)
		if st.Remaining < 0 { // the sign-in does not say what is left
			st.Remaining, st.ResetAt = keep.Remaining, keep.ResetAt
		}
		return sess, s.save(ctx, stateKey, st)
	}
	sess := opensubtitles.Session{Base: st.Base}
	if st.TokenEnc != "" {
		sess.Token, _ = s.box.Open(st.TokenEnc)
	}
	if sess.Token == "" {
		if sess, err = login(); err != nil {
			s.note(ctx, err)
			return err
		}
	}
	err = f(c, sess)
	if errors.Is(err, opensubtitles.ErrExpired) {
		if sess, err = login(); err == nil {
			err = f(c, sess)
		}
	}
	if ctx.Err() == nil {
		s.note(ctx, err)
	}
	return err
}

// Test signs in anew and asks what the account may download.
func (s *Service) Test(ctx context.Context) (View, error) {
	_, st, err := s.config(ctx)
	if err != nil {
		return View{}, err
	}
	st.TokenEnc, st.Refused = "", false
	if err := s.save(ctx, stateKey, st); err != nil {
		return View{}, err
	}
	err = s.call(ctx, func(c *opensubtitles.Client, sess opensubtitles.Session) error {
		a, err := c.User(ctx, sess)
		if err != nil {
			return err
		}
		return s.left(ctx, a.Allowed, a.Remaining, time.Time{}, a)
	})
	if err != nil {
		return View{}, err
	}
	return s.View(ctx)
}

// left stores what the service said is left.
func (s *Service) left(ctx context.Context, limit, remaining int, reset time.Time, a opensubtitles.Account) error {
	_, st, err := s.config(ctx)
	if err != nil {
		return err
	}
	if limit > 0 {
		st.Limit = limit
	}
	st.Remaining = remaining
	switch {
	case !reset.IsZero():
		st.ResetAt = &reset
	case remaining == 0 && st.ResetAt == nil: // not told when it is full again: asked again in an hour
		at := time.Now().Add(time.Hour)
		st.ResetAt = &at
	}
	if a.Level != "" {
		st.Level, st.VIP = a.Level, a.VIP
	}
	return s.save(ctx, stateKey, st)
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

const subCols = `id, item_id, COALESCE(episode_id, 0), lang, source, forced, hearing, machine, name, release, auto, created_by, created_at, octet_length(vtt)`

func scanSub(row pgx.Row) (Subtitle, error) {
	var x Subtitle
	err := row.Scan(&x.ID, &x.ItemID, &x.EpisodeID, &x.Lang, &x.Source, &x.Forced, &x.Hearing, &x.Machine, &x.Name, &x.Release, &x.Auto, &x.By, &x.At, &x.Size)
	return x, err
}

// List returns a title's added subtitles (a series: of all its episodes).
func (s *Service) List(ctx context.Context, itemID int64) ([]Subtitle, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+subCols+` FROM title_subtitles WHERE item_id = $1 ORDER BY episode_id NULLS FIRST, lang`, itemID)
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

// VTT returns an added subtitle's text with its title.
func (s *Service) VTT(ctx context.Context, id int64) (itemID, episodeID int64, lang string, vtt []byte, err error) {
	err = s.pool.QueryRow(ctx, `SELECT item_id, COALESCE(episode_id, 0), lang, vtt FROM title_subtitles WHERE id = $1`, id).Scan(&itemID, &episodeID, &lang, &vtt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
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
	Has             []string // languages of the subtitles in its files (ISO 639-2)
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
			if l := trackOf(x.Lang); x.Lang != "" && !slices.Contains(t.Has, l) {
				t.Has = append(t.Has, l)
			}
		}
	}
	return t, rows.Err()
}

func (t title) query(langs []string, machine bool) (opensubtitles.Query, error) {
	q := opensubtitles.Query{Languages: langs, Machine: machine}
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
// episode in one language ("": the wanted ones). It costs no download.
func (s *Service) Search(ctx context.Context, itemID, episodeID int64, lang string, machine bool) ([]opensubtitles.Hit, error) {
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
	q, err := t.query(langs, machine)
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
	return s.take(ctx, itemID, episodeID, h, by, false)
}

func (s *Service) take(ctx context.Context, itemID, episodeID int64, h opensubtitles.Hit, by string, auto bool) (Subtitle, error) {
	// the same file is never asked for twice: every request counts
	var have Subtitle
	row := s.pool.QueryRow(ctx, `SELECT `+subCols+` FROM title_subtitles WHERE item_id = $1 AND COALESCE(episode_id, 0) = $2 AND provider_id = $3 AND source = 'opensubtitles'`, itemID, episodeID, h.FileID)
	if have, err := scanSub(row); err == nil {
		return have, nil
	}
	var body []byte
	err := s.call(ctx, func(c *opensubtitles.Client, sess opensubtitles.Session) error {
		l, err := c.Download(ctx, sess, h.FileID)
		if !errors.Is(err, opensubtitles.ErrExpired) { // asked of the service: it counts
			_, _ = s.pool.Exec(ctx, `INSERT INTO subtitle_downloads (auto) VALUES ($1)`, auto)
		}
		if err != nil {
			return err
		}
		_ = s.left(ctx, 0, l.Remaining, l.ResetAt, opensubtitles.Account{})
		body, err = c.Fetch(ctx, l.URL)
		return err
	})
	if err != nil {
		return have, err
	}
	return s.store(ctx, Subtitle{ItemID: itemID, EpisodeID: episodeID, Lang: h.Language, Source: "opensubtitles", Forced: h.Forced, Hearing: h.Hearing,
		Machine: h.Machine, Name: h.Name, Release: h.Release, Auto: auto, By: by}, h.FileID, body)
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

// store cleans a file and makes it the title's subtitle in its language.
func (s *Service) store(ctx context.Context, x Subtitle, providerID int64, body []byte) (Subtitle, error) {
	vtt, err := ingest.SubtitleVTT(body, Track(x.Lang))
	if err != nil {
		return x, badFile(err)
	}
	sum := sha256.Sum256(vtt)
	var episode *int64
	if x.EpisodeID > 0 {
		episode = &x.EpisodeID
	}
	row := s.pool.QueryRow(ctx, `INSERT INTO title_subtitles (item_id, episode_id, lang, source, forced, hearing, machine, name, release, provider_id, key, vtt, auto, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		ON CONFLICT (item_id, COALESCE(episode_id, 0), lang) DO UPDATE SET source = EXCLUDED.source, forced = EXCLUDED.forced, hearing = EXCLUDED.hearing,
			machine = EXCLUDED.machine, name = EXCLUDED.name, release = EXCLUDED.release, provider_id = EXCLUDED.provider_id, key = EXCLUDED.key,
			vtt = EXCLUDED.vtt, auto = EXCLUDED.auto, created_by = EXCLUDED.created_by, created_at = now()
		RETURNING `+subCols, x.ItemID, episode, x.Lang, x.Source, x.Forced, x.Hearing, x.Machine, x.Name, x.Release, providerID,
		hex.EncodeToString(sum[:8]), vtt, x.Auto, x.By)
	out, err := scanSub(row)
	if err != nil {
		return x, err
	}
	_, _ = s.pool.Exec(ctx, `DELETE FROM subtitle_wants WHERE item_id = $1 AND episode_id = $2 AND lang = $3`, x.ItemID, x.EpisodeID, x.Lang)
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

// Missing are the wanted languages a movie or an episode has no subtitle in:
// neither in its own files nor added.
func (s *Service) missing(ctx context.Context, itemID, episodeID int64, t title, langs []string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT lang FROM title_subtitles WHERE item_id = $1 AND COALESCE(episode_id, 0) = $2`, itemID, episodeID)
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
