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
	return New(st, plainBox{}, t.TempDir(), Source{}, time.UTC, nopLog{}), st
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
