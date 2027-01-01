package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The restore test: a backup is read with the stored passphrase and put into
// a database of its own next to the panel's, looked at and emptied again. It
// never touches the panel's database. That database, <name>_check, belongs to
// the panel's role, which may not create one: the server command does (db_check
// in deploy/panel/iptvos).

const (
	checkKey    = "backup_check"
	checkAuto   = "backup_check_auto" // the last one by itself: one by hand does not stand in for it
	checkSuffix = "_check"
	// the weekly test follows an automatic backup: a little less than a week,
	// so the same hour next week counts
	checkEvery = 7*24*time.Hour - 2*time.Hour
)

// Check is how the last restore test went.
type Check struct {
	At   time.Time `json:"at"` // when it began
	OK   bool      `json:"ok"`
	Auto bool      `json:"auto"`
	Name string    `json:"name"`
	// Reason is the key of the text that says what is wrong; Error what the
	// system said, for the owner.
	Reason string `json:"reason,omitempty"`
	Error  string `json:"error,omitempty"`
	// what was found in it
	Version  string `json:"version,omitempty"` // the panel that made it
	Accounts int64  `json:"accounts"`
	Lines    int64  `json:"lines"`
	Channels int64  `json:"channels"`
	Files    int    `json:"files"`
	Seconds  int64  `json:"seconds"`
}

// Why a test fails, as keys of texts.
const (
	checkPassphrase = "admin.bkt_reason_passphrase"
	checkDamaged    = "admin.bkt_reason_damaged"
	checkEmpty      = "admin.bkt_reason_empty"
	checkKeyGone    = "admin.bkt_reason_key"
	checkRoom       = "admin.bkt_reason_space"
	checkNoDatabase = "admin.bkt_reason_database"
	checkOther      = "admin.bkt_reason_other"
)

type checkError struct {
	reason string
	err    error
}

func (e *checkError) Error() string { return e.err.Error() }
func (e *checkError) Unwrap() error { return e.err }

// Checking is the backup being tested ("": none).
func (s *Service) Checking() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checking
}

// Busy tells whether a backup is being made or tested.
func (s *Service) Busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy()
}

func (s *Service) busy() bool { return s.running || s.checking != "" || s.clearing } // s.mu held

// LastCheck is how the last restore test went (nil: none yet).
func (s *Service) LastCheck(ctx context.Context) *Check { return s.readCheck(ctx, checkKey) }

func (s *Service) readCheck(ctx context.Context, key string) *Check {
	raw, err := s.st.Setting(ctx, key, "")
	if err != nil || raw == "" {
		return nil
	}
	var c Check
	if json.Unmarshal([]byte(raw), &c) != nil {
		return nil
	}
	return &c
}

// CheckProblem is why the last weekly test failed, as the key of a text, while
// they are on. One started by hand, maybe of an old backup, is no problem of
// the panel: its page shows it.
func (s *Service) CheckProblem(ctx context.Context) string {
	if v, err := s.Settings(ctx); err != nil || !v.Check || v.Schedule == "off" {
		return ""
	}
	if c := s.readCheck(ctx, checkAuto); c != nil && !c.OK {
		return c.Reason
	}
	return ""
}

// StartCheck tests a backup in the background (ErrBusy, ErrNoPassphrase,
// os.ErrNotExist).
func (s *Service) StartCheck(ctx context.Context, name string, auto bool) error {
	if !ValidName(name) {
		return os.ErrNotExist
	}
	v, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	pass, err := s.passphrase(v)
	if err != nil {
		return err
	}
	f, err := s.Open(name)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.busy() {
		s.mu.Unlock()
		f.Close()
		return ErrBusy
	}
	s.checking = name
	s.mu.Unlock()
	go func() {
		defer func() { s.mu.Lock(); s.checking = ""; s.mu.Unlock() }()
		defer f.Close()
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Hour)
		defer cancel()
		began := s.now()
		c := Check{Name: name, Auto: auto}
		err := s.check(cctx, f, pass, &c)
		c.At, c.OK = began.UTC(), err == nil
		c.Seconds = int64(s.now().Sub(began).Seconds())
		if err != nil {
			c.Reason, c.Error = checkOther, err.Error()
			var ce *checkError
			if errors.As(err, &ce) {
				c.Reason = ce.reason
			}
			s.log.Error("log.backup_check_failed", "name", name, "error", c.Error)
		} else {
			s.log.Info("log.backup_check_ok", "name", name, "lines", strconv.FormatInt(c.Lines, 10), "channels", strconv.FormatInt(c.Channels, 10))
		}
		b, _ := json.Marshal(c)
		keys := []string{checkKey}
		if auto {
			keys = append(keys, checkAuto)
		}
		for _, k := range keys {
			if err := s.st.SetSetting(context.WithoutCancel(ctx), k, string(b)); err != nil {
				s.log.Warn("log.backup_check_failed", "name", name, "error", err.Error())
			}
		}
	}()
	return nil
}

func (s *Service) check(ctx context.Context, f *os.File, pass []byte, c *Check) error {
	if err := s.checkRoom(ctx); err != nil {
		return err
	}
	u, conn, err := s.checkDB(ctx, true)
	if err != nil {
		return err
	}
	// (the connection rests while pg_restore works: a new one looks at the result)
	err = emptyCheckDB(ctx, conn)
	conn.Close(ctx)
	if err != nil {
		return &checkError{checkNoDatabase, err}
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		if err := s.clearCheckDB(cctx); err != nil {
			s.log.Warn("log.backup_check_left", "error", err.Error())
		}
	}()

	var seen Contents
	man, err := Restore(ctx, f, pass, RestoreOptions{DatabaseURL: u, PgBinDir: s.src.PgBinDir, Seen: &seen})
	if man != nil {
		c.Version = man.Version
	}
	c.Files = seen.Files
	switch {
	case errors.Is(err, ErrPassphrase):
		return &checkError{checkPassphrase, err}
	case errors.Is(err, ErrDamaged), errors.Is(err, ErrFormat):
		return &checkError{checkDamaged, err}
	case err != nil:
		return err
	}
	if !seen.Keys["SECRET_KEY"] {
		return &checkError{checkKeyGone, errors.New("the backup holds no SECRET_KEY")}
	}
	conn, err = pgx.Connect(ctx, u)
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM admins), (SELECT count(*) FROM users), (SELECT count(*) FROM streams)`).
		Scan(&c.Accounts, &c.Lines, &c.Channels); err != nil {
		return &checkError{checkEmpty, err}
	}
	if c.Accounts == 0 {
		return &checkError{checkEmpty, errors.New("the backup holds no account")}
	}
	return nil
}

// checkRoom: the test needs about as much room as the database takes, and as
// much stays free as with a backup.
func (s *Service) checkRoom(ctx context.Context) error {
	size, dir := s.database(ctx)
	free, ok := freeBytes(dir)
	if !ok { // the panel may not look into the database's folder: usually the same disk
		free, ok = freeBytes(s.dir)
	}
	if need := size + size/4 + reserveFor(size, true); ok && free < need {
		return &checkError{checkRoom, fmt.Errorf("%w: %d MB are free and the test needs %d MB", ErrNoRoom, free>>20, need>>20)}
	}
	return nil
}

// checkDB connects to the test's database; create: makes it where the panel's
// role may (a development panel; else the server command did).
func (s *Service) checkDB(ctx context.Context, create bool) (string, *pgx.Conn, error) {
	u, err := url.Parse(s.src.DatabaseURL)
	name := ""
	if err == nil {
		name = strings.TrimPrefix(u.Path, "/")
	}
	if name == "" {
		return "", nil, &checkError{checkNoDatabase, errors.New("DATABASE_URL names no database")}
	}
	u.Path = "/" + name + checkSuffix
	conn, err := pgx.Connect(ctx, u.String())
	if missingDB(err) && create {
		main, merr := pgx.Connect(ctx, s.src.DatabaseURL)
		if merr != nil {
			return "", nil, merr
		}
		_, merr = main.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name + checkSuffix}.Sanitize())
		main.Close(ctx)
		if merr != nil {
			return "", nil, &checkError{checkNoDatabase, merr}
		}
		conn, err = pgx.Connect(ctx, u.String())
	}
	if err != nil {
		return "", nil, &checkError{checkNoDatabase, err}
	}
	return u.String(), conn, nil
}

func missingDB(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "3D000"
}

// emptyCheckDB removes what a test left. It looks first that this is the
// test's database.
func emptyCheckDB(ctx context.Context, conn *pgx.Conn) error {
	var name string
	if err := conn.QueryRow(ctx, `SELECT current_database()`).Scan(&name); err != nil {
		return err
	}
	if !strings.HasSuffix(name, checkSuffix) {
		return fmt.Errorf("%s is not the test's database", name)
	}
	_, err := conn.Exec(ctx, `SET client_min_messages = warning; DROP SCHEMA IF EXISTS public CASCADE; CREATE SCHEMA public`)
	return err
}

// clearCheckDB empties the test's database, if there is one.
func (s *Service) clearCheckDB(ctx context.Context) error {
	_, conn, err := s.checkDB(ctx, false)
	if missingDB(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	var n int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = 'public'`).Scan(&n); err != nil || n == 0 {
		return err
	}
	return emptyCheckDB(ctx, conn)
}

// checkDue: the weekly test follows an automatic backup.
func (s *Service) checkDue(ctx context.Context) bool {
	v, err := s.Settings(ctx)
	if err != nil || !v.Check {
		return false
	}
	c := s.readCheck(ctx, checkAuto)
	// a failed one is tried again with the next automatic backup
	return c == nil || !c.OK || c.At.After(s.now()) || s.now().Sub(c.At) >= checkEvery
}
