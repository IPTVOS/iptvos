package mainmove

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type memStore struct {
	mu sync.Mutex
	m  map[string]string
}

func (m *memStore) Setting(_ context.Context, k, def string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.m[k]; ok {
		return v, nil
	}
	return def, nil
}

func (m *memStore) SetSetting(_ context.Context, k, v string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.m[k] = v
	return nil
}

// copyOf is what a restore brings to the new server: the database, never
// DATA_DIR/move (backup.skipDirs).
func copyOf(st *memStore) *memStore {
	st.mu.Lock()
	defer st.mu.Unlock()
	c := &memStore{m: map[string]string{}}
	for k, v := range st.m {
		c.m[k] = v
	}
	return c
}

func TestMoveFlow(t *testing.T) {
	ctx := context.Background()
	stA := &memStore{m: map[string]string{}}
	a := New(stA, t.TempDir())
	if _, _, err := a.Prepare(ctx, "203.0.113.7", "http://198.51.100.1:8444", "fp-1"); err == nil {
		t.Fatal("prepared with a plain HTTP link address")
	}
	for _, bad := range []string{"127.0.0.1", "::", "169.254.1.2", "fe80::1", "224.0.0.1", "::ffff:127.0.0.1", "http://x.example.com", "x", "a b.example.com", ""} {
		if _, _, err := a.Prepare(ctx, bad, "https://198.51.100.1:8444", "fp-1"); !errors.Is(err, ErrBadAddress) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	code, r, err := a.Prepare(ctx, " 203.0.113.7 ", "https://198.51.100.1:8444", "fp-1")
	if err != nil {
		t.Fatal(err)
	}
	if r.NewAddress != "203.0.113.7" || r.State != StatePrepared || len(NormalizeCode(code)) != 24 || strings.Contains(stA.m[settingKey], NormalizeCode(code)) {
		t.Fatalf("record %+v code %q", r, code)
	}
	if st, err := os.Stat(filepath.Join(a.dir, "source")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("marker: %v", err)
	}
	if _, src, _ := a.Get(ctx); !src {
		t.Fatal("the old Main does not know it prepared the move")
	}
	if !a.Pending() || r.ServersFP != "fp-1" {
		t.Fatalf("pending %v, servers %q", a.Pending(), r.ServersFP)
	}
	// a private address is the owner's choice (a move inside one network)
	if got, err := CleanAddress("10.0.0.5"); err != nil || got != "10.0.0.5" {
		t.Fatalf("a private address: %q %v", got, err)
	}

	// the new server: the restored database, its own DATA_DIR
	b := New(copyOf(stA), t.TempDir())
	if err := b.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, src, _ := b.Get(ctx); src || b.Pending() {
		t.Fatal("the restored copy counts as the source")
	}
	if _, err := b.CheckClaim(ctx, r.ID, code); !errors.Is(err, ErrNotSource) {
		t.Fatalf("the new server took a claim: %v", err)
	}
	if _, err := a.ForClaim(ctx); !errors.Is(err, ErrIsSource) {
		t.Fatalf("the old Main claims its own move: %v", err)
	}
	rb, err := b.ForClaim(ctx)
	if err != nil || rb.ID != r.ID || rb.SourceURL != "https://198.51.100.1:8444" {
		t.Fatalf("for claim: %+v %v", rb, err)
	}

	// wrong id, wrong code, then the right one (typed loosely)
	if _, err := a.CheckClaim(ctx, "00"+r.ID[2:], code); !errors.Is(err, ErrNotSource) {
		t.Fatalf("another move's id: %v", err)
	}
	if _, err := a.CheckClaim(ctx, r.ID, "AAAA-BBBB-CCCC-DDDD-EEEE-FFFF"); !errors.Is(err, ErrBadCode) {
		t.Fatalf("wrong code: %v", err)
	}
	got, err := a.CheckClaim(ctx, r.ID, strings.ToLower(strings.ReplaceAll(code, "-", " ")))
	if err != nil || got.ID != r.ID {
		t.Fatalf("right code: %v", err)
	}
	if ok, _ := a.Moved(); ok {
		t.Fatal("moved before MarkMoved")
	}
	if _, err := a.MarkMoved(ctx, r.ID, "https://203.0.113.7:8444", "https://panel.example.com", 2, false); err != nil {
		t.Fatal(err)
	}
	if ok, p := a.Moved(); !ok || p != "https://panel.example.com" || a.Pending() {
		t.Fatalf("moved: %v %q (pending %v)", ok, p, a.Pending())
	}
	// single use: the code is spent, the panel stays moved
	if _, err := a.CheckClaim(ctx, r.ID, code); !errors.Is(err, ErrMoved) {
		t.Fatalf("a second claim: %v", err)
	}
	if err := a.Cancel(ctx); !errors.Is(err, ErrMoved) {
		t.Fatalf("cancelled a done move: %v", err)
	}
	if _, _, err := a.Prepare(ctx, "203.0.113.8", "https://198.51.100.1:8444", "fp-1"); !errors.Is(err, ErrMoved) {
		t.Fatalf("a moved panel prepared again: %v", err)
	}
	// a restart keeps it
	a2 := New(stA, filepath.Dir(a.dir))
	if err := a2.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, _ := a2.Moved(); !ok {
		t.Fatal("moved state lost at a restart")
	}

	arrived, err := b.MarkArrived(ctx, r.ID, "https://203.0.113.7:8444")
	if err != nil {
		t.Fatal(err)
	}
	// again (the old Main's answer was lost, the claim repeated): the first note stays
	again, err := b.MarkArrived(ctx, r.ID, "https://203.0.113.7:8444")
	if err != nil || again.State != StateArrived || !again.ArrivedAt.Equal(*arrived.ArrivedAt) {
		t.Fatalf("a second MarkArrived: %+v %v", again, err)
	}
	if _, err := b.MarkArrived(ctx, "another", "https://203.0.113.7:8444"); !errors.Is(err, ErrNoMove) {
		t.Fatalf("another move arrived: %v", err)
	}
	if _, err := b.ForClaim(ctx); err == nil {
		t.Fatal("claimed twice on the new Main")
	}
	if ok, _ := b.Moved(); ok {
		t.Fatal("the new Main counts as moved")
	}
}

func TestMoveCodeLimits(t *testing.T) {
	ctx := context.Background()
	st := &memStore{m: map[string]string{}}
	s := New(st, t.TempDir())
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	code, r, err := s.Prepare(ctx, "new.example.com", "https://old.example.com:8444", "fp-1")
	if err != nil {
		t.Fatal(err)
	}
	// a new prepare voids the old code
	code2, r2, err := s.Prepare(ctx, "new.example.com", "https://old.example.com:8444", "fp-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CheckClaim(ctx, r.ID, code); !errors.Is(err, ErrNotSource) {
		t.Fatalf("the replaced move's code: %v", err)
	}
	for i := 1; i < MaxFailures; i++ {
		if _, err := s.CheckClaim(ctx, r2.ID, "WRONG"); !errors.Is(err, ErrBadCode) {
			t.Fatalf("wrong %d: %v", i, err)
		}
	}
	if _, err := s.CheckClaim(ctx, r2.ID, "WRONG"); !errors.Is(err, ErrVoided) {
		t.Fatalf("the last wrong code: %v", err)
	}
	if _, err := s.CheckClaim(ctx, r2.ID, code2); !errors.Is(err, ErrVoided) {
		t.Fatalf("the right code after the move was voided: %v", err)
	}
	// expiry
	code3, r3, _ := s.Prepare(ctx, "new.example.com", "https://old.example.com:8444", "fp-1")
	now = now.Add(CodeTTL + time.Second)
	if _, err := s.CheckClaim(ctx, r3.ID, code3); !errors.Is(err, ErrExpired) {
		t.Fatalf("an expired code: %v", err)
	}
	if !s.Pending() {
		t.Fatal("an expired move no longer locks the servers before it is cancelled")
	}
	if err := s.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	if r, _, _ := s.Get(ctx); r != nil || s.Pending() {
		t.Fatal("cancelled move still there")
	}
}
