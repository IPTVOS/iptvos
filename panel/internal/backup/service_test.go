package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type memStore map[string]string

func (m memStore) Setting(_ context.Context, k, def string) (string, error) {
	if v, ok := m[k]; ok {
		return v, nil
	}
	return def, nil
}
func (m memStore) SetSetting(_ context.Context, k, v string) error { m[k] = v; return nil }

type plainBox struct{}

func (plainBox) Seal(p string) string { return "sealed:" + p }
func (plainBox) Open(s string) (string, error) {
	if !strings.HasPrefix(s, "sealed:") {
		return "", errors.New("bad")
	}
	return strings.TrimPrefix(s, "sealed:"), nil
}

func newTestService(t *testing.T) (*Service, memStore) {
	st := memStore{}
	return New(st, plainBox{}, t.TempDir(), Source{}, nil, nopLog{}), st
}

type nopLog struct{}

func (nopLog) Info(string, ...string)  {}
func (nopLog) Warn(string, ...string)  {}
func (nopLog) Error(string, ...string) {}

func ptr[T any](v T) *T { return &v }

func TestSettings(t *testing.T) {
	s, st := newTestService(t)
	ctx := context.Background()
	v, err := s.Settings(ctx)
	if err != nil || v.Schedule != "off" || v.Keep != defaultKeep || v.Hour != defaultHour {
		t.Fatalf("defaults: %+v %v", v, err)
	}
	if _, err := s.SetSettings(ctx, Update{Schedule: ptr("daily")}); !errors.Is(err, ErrNoPassphrase) {
		t.Fatalf("a schedule without a passphrase: %v", err)
	}
	if _, err := s.SetSettings(ctx, Update{Passphrase: ptr("short")}); err == nil {
		t.Fatal("a short passphrase was taken")
	}
	for _, u := range []Update{{Schedule: ptr("hourly")}, {Hour: ptr(24)}, {Keep: ptr(0)}, {Keep: ptr(61)}} {
		if _, err := s.SetSettings(ctx, u); err == nil {
			t.Fatalf("taken: %+v", u)
		}
	}
	if _, err := s.SetSettings(ctx, Update{Passphrase: ptr("twelve chars"), Schedule: ptr("weekly"), Hour: ptr(4), Keep: ptr(3)}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(st[settingsKey], `"twelve chars"`) {
		t.Fatal("the passphrase is stored in plain text")
	}
	v, _ = s.Settings(ctx)
	if v.Schedule != "weekly" || v.Hour != 4 || v.Keep != 3 {
		t.Fatalf("stored: %+v", v)
	}
	if p, err := s.passphrase(v); err != nil || string(p) != "twelve chars" {
		t.Fatalf("passphrase: %q %v", p, err)
	}
}

func TestDue(t *testing.T) {
	v := Settings{Schedule: "daily", Hour: 3, Passphrase: "x"}
	at := time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC) // a Sunday
	if !due(v, at, time.Time{}) {
		t.Error("daily at 03:00 without any backup: not due")
	}
	if due(v, at, at.Add(-time.Hour)) {
		t.Error("due again an hour after the last")
	}
	if due(v, at.Add(time.Hour), time.Time{}) {
		t.Error("due at 04:00")
	}
	v.Schedule = "weekly"
	if !due(v, at, at.Add(-7*24*time.Hour)) || due(v, at.Add(24*time.Hour), time.Time{}) {
		t.Error("weekly: Sundays only")
	}
	v.Passphrase = ""
	if due(v, at, time.Time{}) {
		t.Error("due without a passphrase")
	}
}

func TestListPruneNames(t *testing.T) {
	s, _ := newTestService(t)
	names := []string{
		"iptvos-20261201-030000-auto.iptvos-backup",
		"iptvos-20261202-030000-auto.iptvos-backup",
		"iptvos-20261203-030000-auto.iptvos-backup",
		"iptvos-20261201-120000-manual.iptvos-backup",
		"notes.txt", ".partial-123",
	}
	for _, n := range names {
		must(t, os.WriteFile(filepath.Join(s.dir, n), []byte("x"), 0o600))
	}
	files, err := s.List()
	if err != nil || len(files) != 4 || files[0].Name != names[2] || !files[0].Created.Equal(time.Date(2026, 12, 3, 3, 0, 0, 0, time.UTC)) {
		t.Fatalf("list: %+v %v", files, err)
	}
	s.prune(1)
	files, _ = s.List()
	if len(files) != 2 || files[0].Name != names[2] || files[1].Name != names[3] {
		t.Fatalf("after prune(1): %+v", files)
	}
	for _, bad := range []string{"../etc/passwd", "notes.txt", "iptvos-20261201-030000-auto.iptvos-backup/../x"} {
		if err := s.Delete(bad); !os.IsNotExist(err) {
			t.Errorf("delete %q: %v", bad, err)
		}
		if _, err := s.Open(bad); !os.IsNotExist(err) {
			t.Errorf("open %q: %v", bad, err)
		}
	}
}

// The hour is the panel's time zone, also after it was changed; a backup
// that fails is a problem until one works, and is not tried every minute.
func TestAutomaticBackup(t *testing.T) {
	st, ctx := memStore{}, context.Background()
	zone := time.UTC
	s := New(st, plainBox{}, t.TempDir(), Source{DatabaseURL: "postgres://nobody@127.0.0.1:1/none", PgBinDir: "/nonexistent"},
		func() *time.Location { return zone }, nopLog{})
	now := time.Date(2026, 6, 1, 1, 5, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	if _, err := s.SetSettings(ctx, Update{Passphrase: ptr("twelve chars"), Schedule: ptr("daily"), Hour: ptr(3)}); err != nil {
		t.Fatal(err)
	}
	tick := func() *Result {
		t.Helper()
		delete(st, resultKey)
		s.auto(ctx)
		for i := 0; s.Running(); i++ {
			if i > 500 {
				t.Fatal("still running")
			}
			time.Sleep(10 * time.Millisecond)
		}
		return s.Last(ctx)
	}
	if r := tick(); r != nil {
		t.Fatalf("01:05 is not 3 o'clock: %+v", r)
	}
	zone = time.FixedZone("two hours ahead", 2*3600)
	r := tick()
	if r == nil || r.OK || !r.Auto || s.Problem(ctx) == "" {
		t.Fatalf("3 o'clock in the panel's new time zone: %+v, problem %q", r, s.Problem(ctx))
	}
	if now = now.Add(time.Minute); tick() != nil {
		t.Fatal("tried again after a minute")
	}
	if now = now.Add(15 * time.Minute); tick() == nil {
		t.Fatal("not tried again within its hour")
	}
	s.note(ctx, "x", false, nil)
	if p := s.Problem(ctx); p != "" {
		t.Fatalf("after a backup that worked: %q", p)
	}
	// a passphrase that cannot be read any more: no backup starts at all
	st[settingsKey] = strings.ReplaceAll(st[settingsKey], "sealed:", "other:")
	if now = now.Add(20 * time.Minute); tick() == nil || s.Problem(ctx) == "" {
		t.Fatal("an automatic backup that cannot start is not reported")
	}
}
