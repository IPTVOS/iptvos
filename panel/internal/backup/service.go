package backup

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Settings is the owner's choice (stored in the settings table as
// backup_config; the passphrase sealed with SECRET_KEY's box, never sent to
// the browser).
type Settings struct {
	Schedule   string `json:"schedule"` // off | daily | weekly (Sundays)
	Hour       int    `json:"hour"`     // 0–23, the panel's time zone
	Keep       int    `json:"keep"`     // automatic backups kept, 1–60
	Passphrase string `json:"passphrase,omitempty"`
	Check      bool   `json:"check,omitempty"` // once a week an automatic backup is tested (check.go)
	// Since is when the schedule or the hour was set: a time before that was
	// not missed.
	Since time.Time `json:"since,omitzero"`
}

// File is one backup on the server.
type File struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created_at"`
	Auto    bool      `json:"auto"`
}

// Result is how the last backup went.
type Result struct {
	At    time.Time `json:"at"`
	OK    bool      `json:"ok"`
	Auto  bool      `json:"auto"`
	Name  string    `json:"name,omitempty"`
	Error string    `json:"error,omitempty"`
	// AutoAt is when the last automatic backup that worked was made, kept
	// when others follow or its file is deleted.
	AutoAt time.Time `json:"auto_at,omitzero"`
	// Missing: the backup is made, but without this many files the panel may
	// not read (MissingFirst is one of them).
	Missing      int    `json:"missing,omitempty"`
	MissingFirst string `json:"missing_first,omitempty"`
}

// Store keeps the settings (the panel's settings table).
type Store interface {
	Setting(ctx context.Context, key, def string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Logger is the panel's translated log (i18n.Logger).
type Logger interface {
	Info(key string, kv ...string)
	Warn(key string, kv ...string)
	Error(key string, kv ...string)
}

// Sealer seals the passphrase at rest (secure.Box).
type Sealer interface {
	Seal(plain string) string
	Open(sealed string) (string, error)
}

const (
	settingsKey = "backup_config"
	resultKey   = "backup_last"
	ext         = ".iptvos-backup"
	defaultKeep = 7
	defaultHour = 3
)

var nameRe = regexp.MustCompile(`^iptvos-[0-9]{8}-[0-9]{6}-(auto|manual)\` + ext + `$`)

// ValidName tells a backup's file name (the only names download and delete take).
func ValidName(n string) bool { return nameRe.MatchString(n) }

// ErrNoPassphrase: no passphrase set yet.
var ErrNoPassphrase = errors.New("set a passphrase first")

// ErrBusy: a backup is being made.
var ErrBusy = errors.New("a backup is being made")

var errPassphrase = errors.New("the stored passphrase cannot be read (SECRET_KEY changed?): set it again")

// Service makes, lists and prunes the panel's backups.
type Service struct {
	st      Store
	box     Sealer
	dir     string
	src     Source
	loc     func() *time.Location // the panel's time zone now
	log     Logger
	now     func() time.Time
	mu      sync.Mutex
	running bool
	// the backup being tested ("": none); never beside a backup being made
	checking string
	clearing bool      // what a cut-off test left is being removed (Run)
	tried    time.Time // the last automatic backup's start (Run only)

	// the second place (remote.go)
	dial     func(ctx context.Context, r Remote) (remoteTarget, error)
	remoteMu sync.Mutex // the state file
	copying  atomic.Bool
	kick     chan struct{}
}

// New: dir is where the backups are kept (DATA_DIR/backups); src what they hold.
func New(st Store, box Sealer, dir string, src Source, loc func() *time.Location, log Logger) *Service {
	if loc == nil {
		loc = func() *time.Location { return time.UTC }
	}
	return &Service{st: st, box: box, dir: dir, src: src, loc: loc, log: log, now: time.Now, dial: dialRemote, kick: make(chan struct{}, 1)}
}

// Dir is the backups' folder.
func (s *Service) Dir() string { return s.dir }

// Settings returns the settings with the defaults filled in (the passphrase
// stays sealed).
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	raw, err := s.st.Setting(ctx, settingsKey, "")
	if err != nil {
		return Settings{}, err
	}
	v := Settings{Schedule: "off", Hour: defaultHour, Keep: defaultKeep}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return Settings{}, err
		}
	}
	return v, nil
}

// Update is a change of the settings; a nil field stays.
type Update struct {
	Schedule   *string `json:"schedule"`
	Hour       *int    `json:"hour"`
	Keep       *int    `json:"keep"`
	Passphrase *string `json:"passphrase"`
	Check      *bool   `json:"check"`
}

// SetSettings validates and stores a change.
func (s *Service) SetSettings(ctx context.Context, u Update) (Settings, error) {
	v, err := s.Settings(ctx)
	if err != nil {
		return v, err
	}
	was := v
	if u.Schedule != nil {
		switch *u.Schedule {
		case "off", "daily", "weekly":
			v.Schedule = *u.Schedule
		default:
			return v, errors.New("schedule: off, daily or weekly")
		}
	}
	if u.Hour != nil {
		if *u.Hour < 0 || *u.Hour > 23 {
			return v, errors.New("hour: 0 to 23")
		}
		v.Hour = *u.Hour
	}
	if u.Keep != nil {
		if *u.Keep < 1 || *u.Keep > 60 {
			return v, errors.New("keep: 1 to 60")
		}
		v.Keep = *u.Keep
	}
	if u.Passphrase != nil {
		if len([]rune(*u.Passphrase)) < MinPassphrase {
			return v, fmt.Errorf("the passphrase needs at least %d characters", MinPassphrase)
		}
		v.Passphrase = s.box.Seal(*u.Passphrase)
	}
	if u.Check != nil {
		v.Check = *u.Check
	}
	if v.Schedule != "off" && v.Passphrase == "" {
		return v, ErrNoPassphrase
	}
	if v.Schedule != was.Schedule || v.Hour != was.Hour {
		v.Since = s.now().UTC()
	}
	b, _ := json.Marshal(v)
	return v, s.st.SetSetting(ctx, settingsKey, string(b))
}

// Last is the result of the last backup (nil: none yet).
func (s *Service) Last(ctx context.Context) *Result {
	raw, err := s.st.Setting(ctx, resultKey, "")
	if err != nil || raw == "" {
		return nil
	}
	var r Result
	if json.Unmarshal([]byte(raw), &r) != nil {
		return nil
	}
	return &r
}

// Problem is why the last backup failed, while automatic backups are on
// ("" = it did not): the panel's health reports it until a backup works.
func (s *Service) Problem(ctx context.Context) string {
	if v, err := s.Settings(ctx); err != nil || v.Schedule == "off" {
		return ""
	}
	r := s.Last(ctx)
	if r == nil || r.OK {
		return ""
	}
	return r.Error
}

// Missing is how many files the last backup had to leave out, while automatic
// backups are on.
func (s *Service) Missing(ctx context.Context) int {
	if v, err := s.Settings(ctx); err != nil || v.Schedule == "off" {
		return 0
	}
	if r := s.Last(ctx); r != nil && r.OK {
		return r.Missing
	}
	return 0
}

// Reason is Problem in short, as the key of a text: for those who are not the
// owner and for notifications, without what pg_dump or the system said.
func (s *Service) Reason(ctx context.Context) string {
	switch e := s.Problem(ctx); {
	case e == "":
		return ""
	case strings.Contains(strings.ToLower(e), "no space left"):
		return "admin.bks_reason_space"
	case strings.HasPrefix(e, "pg_dump"):
		return "admin.bks_reason_database"
	case e == errPassphrase.Error():
		return "admin.bks_reason_passphrase"
	}
	return "admin.bks_reason_other"
}

// Running tells whether a backup is being made.
func (s *Service) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// List returns the backups, newest first.
func (s *Service) List() ([]File, error) {
	ents, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return []File{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []File{}
	for _, e := range ents {
		if !e.Type().IsRegular() || !ValidName(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, File{Name: e.Name(), Size: fi.Size(), Created: createdOf(e.Name(), fi.ModTime()), Auto: strings.HasSuffix(e.Name(), "-auto"+ext)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

func createdOf(name string, def time.Time) time.Time {
	if len(name) < len("iptvos-20060102-150405") {
		return def
	}
	t, err := time.ParseInLocation("20060102-150405", name[len("iptvos-"):len("iptvos-20060102-150405")], time.UTC)
	if err != nil {
		return def
	}
	return t
}

// Open opens a backup for download.
func (s *Service) Open(name string) (*os.File, error) {
	if !ValidName(name) {
		return nil, os.ErrNotExist
	}
	return os.Open(filepath.Join(s.dir, name))
}

// Delete removes a backup.
func (s *Service) Delete(name string) error {
	if !ValidName(name) {
		return os.ErrNotExist
	}
	return os.Remove(filepath.Join(s.dir, name))
}

// Start makes a backup in the background (ErrBusy, ErrNoPassphrase).
func (s *Service) Start(ctx context.Context, auto bool) error {
	_, err := s.StartNamed(ctx, auto)
	return err
}

// StartNamed is Start that returns the name the backup's file will have
// (a move of Main waits for that one, #147).
func (s *Service) StartNamed(ctx context.Context, auto bool) (string, error) {
	v, err := s.Settings(ctx)
	if err != nil {
		return "", err
	}
	pass, err := s.passphrase(v)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	if s.busy() {
		s.mu.Unlock()
		return "", ErrBusy
	}
	s.running = true
	name := s.nameFor(auto)
	s.mu.Unlock()
	go func() {
		bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Hour)
		defer cancel()
		ok := s.make(bctx, name, pass, auto, v.Keep)
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
		if ok && auto && s.checkDue(bctx) {
			if err := s.StartCheck(bctx, name, true); err != nil && !errors.Is(err, ErrBusy) {
				s.log.Warn("log.backup_check_failed", "name", name, "error", err.Error())
			}
		}
	}()
	return name, nil
}

// CheckPassphrase tells whether p is the stored passphrase (the move of Main
// asks for it before its backup, so the owner is sure to have it, #147).
func (s *Service) CheckPassphrase(ctx context.Context, p string) (bool, error) {
	v, err := s.Settings(ctx)
	if err != nil {
		return false, err
	}
	stored, err := s.passphrase(v)
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(stored, []byte(p)) == 1, nil
}

func (s *Service) nameFor(auto bool) string {
	kind := "manual"
	if auto {
		kind = "auto"
	}
	return "iptvos-" + s.now().UTC().Format("20060102-150405") + "-" + kind + ext
}

func (s *Service) passphrase(v Settings) ([]byte, error) {
	if v.Passphrase == "" {
		return nil, ErrNoPassphrase
	}
	p, err := s.box.Open(v.Passphrase)
	if err != nil {
		return nil, errPassphrase
	}
	return []byte(p), nil
}

// made: the file is there, if maybe without some of the panel's files.
func made(err error) bool {
	var unread *UnreadError
	return err == nil || errors.As(err, &unread)
}

// Make makes a backup now and waits for it (the background job's
// body) and tells whether it is there.
func (s *Service) make(ctx context.Context, name string, pass []byte, auto bool, keep int) bool {
	err := s.write(ctx, name, pass)
	if made(err) {
		s.log.Info("log.backup_made", "name", name)
		if auto {
			s.prune(keep)
		}
		defer s.kickRemote()
	}
	s.note(ctx, name, auto, err)
	return made(err)
}

// note keeps how a backup went (Last).
func (s *Service) note(ctx context.Context, name string, auto bool, err error) {
	res := Result{At: s.now().UTC(), OK: made(err), Auto: auto, Name: name}
	if last := s.Last(ctx); last != nil {
		res.AutoAt = last.AutoAt
	}
	if auto && res.OK {
		res.AutoAt = res.At
	}
	var unread *UnreadError
	if errors.As(err, &unread) {
		res.Missing, res.MissingFirst = unread.Files, unread.First
		s.log.Warn("log.backup_files", "n", strconv.Itoa(unread.Files), "file", unread.First)
	} else if err != nil {
		res.Error = err.Error()
		s.log.Error("log.backup_failed", "error", err.Error())
	}
	b, _ := json.Marshal(res)
	if err := s.st.SetSetting(context.WithoutCancel(ctx), resultKey, string(b)); err != nil {
		s.log.Warn("log.backup_failed", "error", err.Error())
	}
}

func (s *Service) write(ctx context.Context, name string, pass []byte) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, ".partial-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	wrote := Write(ctx, s.room(ctx, tmp), pass, s.src)
	if !made(wrote) {
		tmp.Close()
		return wrote
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(s.dir, name)); err != nil {
		return err
	}
	return wrote
}

// prune keeps the newest keep automatic backups; the ones made by hand stay.
func (s *Service) prune(keep int) {
	files, err := s.List()
	if err != nil {
		return
	}
	n := 0
	for _, f := range files {
		if !f.Auto {
			continue
		}
		n++
		if n > keep {
			if err := os.Remove(filepath.Join(s.dir, f.Name)); err == nil {
				s.log.Info("log.backup_pruned", "name", f.Name)
			}
		}
	}
}

// hourOn is hour o'clock on a day in loc. When the clock change skips that
// hour, it is the first moment after it.
func hourOn(y int, m time.Month, d, hour int, loc *time.Location) time.Time {
	t := time.Date(y, m, d, hour, 0, 0, 0, loc)
	if day := time.Date(y, m, d, 12, 0, 0, 0, loc).Day(); t.Day() != day || t.Hour() < hour {
		t = t.Add(time.Hour) // time.Date chose the time before the gap
	}
	return t
}

// target is the last time up to now that the schedule asked for a backup.
func target(v Settings, now time.Time) time.Time {
	y, m, d := now.Date()
	for i := 0; ; i++ {
		if v.Schedule == "weekly" && time.Date(y, m, d-i, 12, 0, 0, 0, now.Location()).Weekday() != time.Sunday {
			continue
		}
		if t := hourOn(y, m, d-i, v.Hour, now.Location()); !t.After(now) {
			return t
		}
	}
}

// due tells whether an automatic backup is due at now (local time) given the
// last automatic one: from the schedule's time on until there is one, so a
// time that passed while the panel was down is made up for.
func due(v Settings, now time.Time, lastAuto time.Time) bool {
	if v.Schedule == "off" || v.Passphrase == "" {
		return false
	}
	t := target(v, now)
	return lastAuto.Before(t) && !t.Before(v.Since)
}

// Run makes the automatic backups (checked every minute) and removes
// leftovers of a backup cut off by a restart.
func (s *Service) Run(ctx context.Context) {
	if ents, err := os.ReadDir(s.dir); err == nil {
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), ".partial-") {
				os.Remove(filepath.Join(s.dir, e.Name()))
			}
		}
	}
	if s.src.DatabaseURL != "" { // what a test left that a restart cut off
		s.mu.Lock()
		s.clearing = true
		s.mu.Unlock()
		if err := s.clearCheckDB(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("log.backup_check_left", "error", err.Error())
		}
		s.mu.Lock()
		s.clearing = false
		s.mu.Unlock()
	}
	go s.runRemote(ctx)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.auto(ctx)
	}
}

// A failed automatic backup is tried again: every quarter of an hour in the
// first hour, then once an hour.
const (
	retryAfter = 15 * time.Minute
	retryLater = time.Hour
)

// lastAuto is when the last automatic backup was made (zero: never).
// One dated later than now, from a time the server's clock was ahead, does not count.
func (s *Service) lastAuto(ctx context.Context) time.Time {
	now := s.now()
	var at time.Time
	if r := s.Last(ctx); r != nil && !r.AutoAt.After(now) {
		at = r.AutoAt
	}
	files, _ := s.List()
	for _, f := range files {
		if f.Auto && f.Created.After(at) && !f.Created.After(now) {
			at = f.Created
		}
	}
	return at
}

// auto starts the automatic backup when it is due.
func (s *Service) auto(ctx context.Context) {
	v, err := s.Settings(ctx)
	if err != nil || v.Schedule == "off" {
		return
	}
	now := s.now()
	local := now.In(s.loc())
	if !due(v, local, s.lastAuto(ctx)) {
		return
	}
	wait := retryAfter
	if now.Sub(target(v, local)) >= time.Hour {
		wait = retryLater
	}
	if ago := now.Sub(s.tried); ago >= 0 && ago < wait {
		return
	}
	err = s.Start(ctx, true)
	if errors.Is(err, ErrBusy) {
		return
	}
	s.tried = now
	if err != nil { // it did not even start (the passphrase cannot be read)
		s.note(ctx, "", true, err)
	}
}
