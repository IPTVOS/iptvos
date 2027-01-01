package backup

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// lockedStore: the settings as several goroutines use them.
type lockedStore struct {
	mu sync.Mutex
	m  memStore
}

func (l *lockedStore) Setting(ctx context.Context, k, def string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.m.Setting(ctx, k, def)
}
func (l *lockedStore) SetSetting(ctx context.Context, k, v string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.m.SetSetting(ctx, k, v)
}

// TestCheck: a backup is put into the test's own database with the login of a
// role that may not create one (as on a server), what it holds is counted, the
// database is empty afterwards and the panel's own is untouched. A wrong
// passphrase, a damaged file, a missing database and a second test at once are
// told apart.
func TestCheck(t *testing.T) {
	src := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if src == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	admin, err := db.Connect(ctx, db.PoolOptions{URL: src, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	pgBin := os.Getenv("PG_BIN_DIR")
	if msg := toolsMatch(ctx, admin, pgBin); msg != "" {
		t.Skip(msg)
	}
	sql := func(q string) {
		t.Helper()
		if _, err := admin.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// a panel's database and the test's, owned by a role without rights
	name := fmt.Sprintf("iptvos_bk_%d", os.Getpid())
	t.Cleanup(func() {
		for _, q := range []string{"DROP DATABASE IF EXISTS " + name + checkSuffix + " WITH (FORCE)", "DROP DATABASE IF EXISTS " + name + " WITH (FORCE)", "DROP ROLE IF EXISTS " + name} {
			_, _ = admin.Exec(context.Background(), q)
		}
	})
	sql("CREATE ROLE " + name + " LOGIN NOSUPERUSER NOCREATEDB PASSWORD 'made-up'")
	sql("CREATE DATABASE " + name + " OWNER " + name)
	u, _ := url.Parse(src)
	u.Path, u.User = "/"+name, url.UserPassword(name, "made-up")
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}

	data := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(data, "logos"), 0o750))
	must(t, os.WriteFile(filepath.Join(data, "logos", "a.png"), []byte("fake"), 0o640))
	st := &lockedStore{m: memStore{}}
	s := New(st, plainBox{}, filepath.Join(data, "backups"), Source{DatabaseURL: u.String(), PgBinDir: pgBin, Settings: map[string]string{"SECRET_KEY": "k-0123456789abcdef"}, DataDir: data, Version: "2.1.0-test"}, nil, nopLog{})
	pass := "a long passphrase"
	if _, err := s.SetSettings(ctx, Update{Passphrase: &pass}); err != nil {
		t.Fatal(err)
	}
	wait := func(busy func() bool) {
		t.Helper()
		for end := time.Now().Add(time.Minute); busy(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("it does not end")
			}
		}
	}
	backup := func() string {
		t.Helper()
		n, err := s.StartNamed(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		wait(s.Running)
		if r := s.Last(ctx); r == nil || !r.OK {
			t.Fatalf("the backup: %+v", r)
		}
		return n
	}
	check := func(n string) *Check {
		t.Helper()
		if err := s.StartCheck(ctx, n, false); err != nil {
			t.Fatal(err)
		}
		if err := s.StartCheck(ctx, n, false); err != ErrBusy {
			t.Errorf("a second test at once: %v", err)
		}
		if err := s.Start(ctx, false); err != ErrBusy {
			t.Errorf("a backup beside a test: %v", err)
		}
		wait(func() bool { return s.Checking() != "" })
		return s.LastCheck(ctx)
	}

	// before anybody made an account there is nothing worth restoring
	first := backup()
	if c := check(first); c.OK || c.Reason != checkNoDatabase {
		t.Errorf("without the test's database: %+v", c)
	}
	sql("CREATE DATABASE " + name + checkSuffix + " OWNER " + name)
	if c := check(first); c.OK || c.Reason != checkEmpty {
		t.Errorf("a backup without accounts: %+v", c)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO admins (username, email, password, role) VALUES ('owner', 'owner@example.test', 'x', 'owner')`); err != nil {
		t.Fatal(err)
	}
	// (the names carry the second)
	s.now = func() time.Time { return time.Now().Add(time.Minute) }
	good := backup()
	s.now = time.Now
	before := tableDigests(ctx, t, pool)
	c := check(good)
	if !c.OK || c.Accounts != 1 || c.Files != 1 || c.Version != "2.1.0-test" || c.Name != good || c.At.IsZero() {
		t.Errorf("a good backup: %+v", c)
	}
	after := tableDigests(ctx, t, pool)
	for tbl, d := range before {
		if after[tbl] != d {
			t.Errorf("the test changed the panel's table %s", tbl)
		}
	}
	cu := *u
	cu.Path += checkSuffix
	left, err := pgxpool.New(ctx, cu.String())
	if err != nil {
		t.Fatal(err)
	}
	defer left.Close()
	var n int
	must(t, left.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname = 'public'`).Scan(&n))
	if n != 0 {
		t.Errorf("%d tables are left in the test's database", n)
	}
	// what a restart left is cleared at the next start
	if _, err := left.Exec(ctx, `CREATE TABLE left_over (x int)`); err != nil {
		t.Fatal(err)
	}
	must(t, s.clearCheckDB(ctx))
	must(t, left.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname = 'public'`).Scan(&n))
	if n != 0 {
		t.Error("the leftovers stay")
	}

	// damaged in the middle
	p := filepath.Join(s.Dir(), good)
	raw, err := os.ReadFile(p)
	must(t, err)
	must(t, os.WriteFile(p, raw[:len(raw)-200], 0o600))
	if c := check(good); c.OK || c.Reason != checkDamaged {
		t.Errorf("a damaged backup: %+v", c)
	}
	must(t, os.WriteFile(p, raw, 0o600))
	// another passphrase since
	other := "another passphrase"
	if _, err := s.SetSettings(ctx, Update{Passphrase: &other}); err != nil {
		t.Fatal(err)
	}
	if c := check(good); c.OK || c.Reason != checkPassphrase {
		t.Errorf("another passphrase: %+v", c)
	}
	if err := s.StartCheck(ctx, "iptvos-20270101-000000-auto"+ext, false); !os.IsNotExist(err) {
		t.Errorf("a backup that is not there: %v", err)
	}
}
