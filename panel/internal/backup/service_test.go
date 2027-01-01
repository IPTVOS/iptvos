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
	is := func(want bool, what string, now, last time.Time) {
		t.Helper()
		if due(v, now, last) != want {
			t.Errorf("%s: due is not %v", what, want)
		}
	}
	is(true, "daily at 03:00 without any backup", at, time.Time{})
	is(false, "again at 03:30", at.Add(30*time.Minute), at.Add(time.Second))
	is(false, "at 02:59 the next day", at.Add(24*time.Hour-time.Minute), at.Add(time.Second))
	is(true, "at 03:00 the next day", at.Add(24*time.Hour), at.Add(time.Second))
	is(true, "the panel was down at 03:00: at 07:20", at.Add(4*time.Hour+20*time.Minute), at.Add(-24*time.Hour))
	is(true, "made up for at 07:20, the next at 03:00", at.Add(24*time.Hour), at.Add(4*time.Hour+20*time.Minute))
	v.Since = at.Add(5 * time.Hour)
	is(false, "switched on at 08:00: not before 03:00", at.Add(6*time.Hour), time.Time{})
	is(true, "switched on at 08:00: at 03:00", at.Add(24*time.Hour), time.Time{})
	v.Since = time.Time{}

	v.Schedule = "weekly"
	is(true, "weekly on Sunday", at, at.Add(-7*24*time.Hour))
	is(false, "weekly on Monday, made on Sunday", at.Add(24*time.Hour), at.Add(time.Second))
	is(true, "weekly on Wednesday, down on Sunday", at.Add(3*24*time.Hour), at.Add(-7*24*time.Hour))
	is(false, "weekly on Saturday", at.Add(-24*time.Hour), at.Add(-7*24*time.Hour).Add(time.Second))
	v.Passphrase = ""
	is(false, "without a passphrase", at, time.Time{})
}

// A clock change skips an hour in spring and repeats one in autumn: there is
// one backup each day.
func TestDueClockChange(t *testing.T) {
	for _, c := range []struct {
		zone     string
		from     time.Time // UTC, before the change
		hour     int
		wantHour int // of the backup on the day the hour is skipped or repeated
	}{
		{"Europe/Berlin", time.Date(2026, 3, 27, 12, 0, 0, 0, time.UTC), 2, 3},
		{"America/New_York", time.Date(2026, 3, 6, 17, 0, 0, 0, time.UTC), 2, 3},
		{"America/Santiago", time.Date(2026, 9, 4, 17, 0, 0, 0, time.UTC), 0, 1},
		{"Europe/Berlin", time.Date(2026, 10, 23, 12, 0, 0, 0, time.UTC), 2, 2},
	} {
		loc, err := time.LoadLocation(c.zone)
		if err != nil {
			t.Fatal(err)
		}
		v, last := Settings{Schedule: "daily", Hour: c.hour, Passphrase: "x", Since: c.from}, time.Time{}
		var got []time.Time
		for now := c.from; now.Before(c.from.Add(4 * 24 * time.Hour)); now = now.Add(time.Minute) {
			if due(v, now.In(loc), last) {
				last = now
				got = append(got, now.In(loc))
			}
		}
		if len(got) != 4 {
			t.Errorf("%s: %d backups in four days: %v", c.zone, len(got), got)
			continue
		}
		if g := got[1]; g.Hour() != c.wantHour || g.Minute() != 0 {
			t.Errorf("%s: the backup of the day of the change at %s", c.zone, g)
		}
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
	if v, err := s.SetSettings(ctx, Update{Keep: ptr(5)}); err != nil || !v.Since.Equal(now) {
		t.Fatalf("the schedule counts from %v, %v", v.Since, err)
	}
	now = now.Add(22 * time.Hour)
	if s.note(ctx, "x", true, nil); s.lastAuto(ctx) != now { // yesterday's
		t.Fatal("the last automatic backup")
	}
	now = now.Add(2 * time.Hour)
	tick := func() *Result {
		t.Helper()
		s.auto(ctx)
		for i := 0; s.Running(); i++ {
			if i > 500 {
				t.Fatal("still running")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if r := s.Last(ctx); r != nil && r.At.Equal(now) {
			return r
		}
		return nil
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
	if now = now.Add(2 * time.Hour); tick() == nil {
		t.Fatal("not tried again after its hour")
	}
	if now = now.Add(16 * time.Minute); tick() != nil {
		t.Fatal("after the first hour once an hour is enough")
	}
	s.note(ctx, "x", false, nil)
	if p := s.Problem(ctx); p != "" {
		t.Fatalf("after a backup that worked: %q", p)
	}
	// one that worked and was deleted is not made again
	now = now.Add(time.Hour)
	s.note(ctx, "x", true, nil)
	s.note(ctx, "y", false, nil)
	if now = now.Add(time.Hour); tick() != nil {
		t.Fatal("made again after it was deleted")
	}
	now = now.Add(24 * time.Hour)
	// the server's clock was ahead for a while: that backup, its file and the
	// last try do not count
	right := now
	now = now.Add(9000 * time.Hour)
	s.note(ctx, "x", true, nil)
	s.tried = now
	for _, at := range []time.Time{now, right.Add(-30 * time.Hour)} {
		if err := os.WriteFile(filepath.Join(s.dir, "iptvos-"+at.UTC().Format("20060102-150405")+"-auto"+ext), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now = right
	if got := s.lastAuto(ctx); !got.Equal(right.Add(-30 * time.Hour)) {
		t.Fatalf("the last automatic backup while the clock was ahead: %v", got)
	}
	if tick() == nil {
		t.Fatal("no backup until the clock's old time comes")
	}
	now = now.Add(24 * time.Hour)
	// a passphrase that cannot be read any more: no backup starts at all
	st[settingsKey] = strings.ReplaceAll(st[settingsKey], "sealed:", "other:")
	if tick() == nil || s.Reason(ctx) != "admin.bks_reason_passphrase" {
		t.Fatal("an automatic backup that cannot start is not reported")
	}
}

// TestCheckDue: once a week, and again with the next backup after a failure; one
// made by hand since changes nothing.
func TestCheckDue(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2027, 1, 10, 3, 0, 30, 0, time.UTC)
	st := memStore{}
	s := New(st, plainBox{}, t.TempDir(), Source{}, nil, nopLog{})
	s.now = func() time.Time { return now }
	st[checkKey] = `{"at":"2027-01-10T02:00:00Z","ok":true,"auto":false}`
	if s.checkDue(ctx) {
		t.Error("due while it is off")
	}
	if _, err := s.SetSettings(ctx, Update{Passphrase: ptr("a long passphrase"), Schedule: ptr("daily"), Check: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		last string
		due  bool
		why  string
	}{
		{"", true, ""},
		{`{"at":"2027-01-09T03:10:00Z","ok":true,"auto":true}`, false, ""},
		{`{"at":"2027-01-03T03:10:00Z","ok":true,"auto":true}`, true, ""}, // the same hour a week ago, and the minutes the test took
		{`{"at":"2027-01-09T03:10:00Z","ok":false,"auto":true,"reason":"admin.bkt_reason_damaged"}`, true, "admin.bkt_reason_damaged"},
		{`{"at":"2027-02-09T03:10:00Z","ok":true,"auto":true}`, true, ""}, // the clock was ahead
	} {
		st[checkAuto] = c.last
		if got := s.checkDue(ctx); got != c.due {
			t.Errorf("%s: due is %v", c.last, got)
		}
		if got := s.CheckProblem(ctx); got != c.why {
			t.Errorf("%s: problem %q", c.last, got)
		}
	}
}
