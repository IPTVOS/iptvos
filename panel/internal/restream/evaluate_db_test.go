package restream

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

type fakeWatch struct {
	err  error
	mins map[int64]int
	top  map[int64]cache.StreamMinutes
}

func (f *fakeWatch) WatchMinutes(context.Context, string) (map[int64]int, error) {
	return f.mins, f.err
}
func (f *fakeWatch) TopStreams(context.Context, string, []int64) (map[int64]cache.StreamMinutes, error) {
	return f.top, f.err
}

type noHosting struct{}

func (noHosting) Hosting(string) (bool, string) { return false, "" }

// TestEvaluateKeepsTheListWithoutData runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL): a run that cannot read what the lines played
// changes nothing (a suspect does not leave the list and is not reported a
// second time after it), and a line deleted meanwhile does not stop a run.
func TestEvaluateKeepsTheListWithoutData(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var uid int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password) VALUES ('restream-eval', 'x') RETURNING id`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, uid)
	if _, err := pool.Exec(ctx, `INSERT INTO line_ips (user_id, ip) VALUES ($1, '192.0.2.7')`, uid); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	w := &fakeWatch{mins: map[int64]int{uid: 1400}, top: map[int64]cache.StreamMinutes{uid: {Thing: "s:one", Minutes: 1400}}}
	s := New(st, noHosting{}, w, nil, func() *time.Location { return time.UTC })
	score := func() int {
		t.Helper()
		list, err := st.RestreamSuspects(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range list {
			if x.UserID == uid {
				return x.Score
			}
		}
		return 0
	}
	if err := s.Evaluate(ctx); err != nil || score() != 60 {
		t.Fatalf("first run: %v, score %d", err, score())
	}
	w.err = errors.New("connection refused")
	if err := s.Evaluate(ctx); err == nil || score() != 60 {
		t.Fatalf("without the watch minutes: %v, score %d", err, score())
	}
	if err := st.SaveRestreamScores(ctx, map[int64]store.RestreamScore{uid: {Score: 70, Reasons: []byte("[]")}, 1 << 40: {Score: 90, Reasons: []byte("[]")}}); err != nil || score() != 70 {
		t.Fatalf("with a line that is gone: %v, score %d", err, score())
	}
}

func TestTrimKeepsWholeLetters(t *testing.T) {
	for n := 1; n < 8; n++ {
		if got := trim("äöüşğ", n); !utf8.ValidString(got) {
			t.Errorf("trim to %d: %q", n, got)
		}
	}
	if got := trim("abc", 3); got != "abc" {
		t.Errorf("short text: %q", got)
	}
}
