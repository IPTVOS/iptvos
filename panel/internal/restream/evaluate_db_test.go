package restream

import (
	"context"
	"encoding/json"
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

// TestEvaluateCopy runs against a throwaway database: a line that fetched a
// dozen films nearly whole within an hour is a suspect with a reason the
// team can read; one that watched them over two days, and one that looked
// into them, are not.
func TestEvaluateCopy(t *testing.T) {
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
	tag := time.Now().Format("150405.000000")
	var lib int
	if err := pool.QueryRow(ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`, "copy-"+tag).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, `DELETE FROM vod_libraries WHERE id = $1`, lib)
	const size = 1 << 30
	var films []int64
	for i := 0; i < 24; i++ {
		var id int64
		name := "copy-" + tag + "-" + string(rune('a'+i))
		if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'movie', $2, $2) RETURNING id`, lib, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO vod_files (rel_path, size, mtime, item_id, container, source_url, duration_ms)
			VALUES ($1, 1, 1, $2, 'mp4', 'http://203.0.113.9/' || $1, 5400000)`, name, id); err != nil {
			t.Fatal(err)
		}
		films = append(films, id)
	}
	line := func(name string) int64 {
		var uid int64
		if err := pool.QueryRow(ctx, `INSERT INTO users (username, password, max_connections) VALUES ($1, 'x', 1) RETURNING id`, name+tag).Scan(&uid); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, uid) })
		if _, err := pool.Exec(ctx, `INSERT INTO line_ips (user_id, ip) VALUES ($1, '192.0.2.7')`, uid); err != nil {
			t.Fatal(err)
		}
		return uid
	}
	copier, viewer, looker, looper := line("copier"), line("viewer"), line("looker"), line("looper")
	now := time.Now()
	fs := &fetchedStore{got: map[int64][]cache.Fetched{}}
	for i, id := range films {
		title := fetchTitle(id, 0)
		at := now.Add(-2*time.Hour + time.Duration(i)*5*time.Minute)
		fs.got[copier] = append(fs.got[copier], cache.Fetched{Title: title, Bytes: size * 9 / 10, Size: size, Parts: 1<<58 - 1, First: at, Last: at.Add(4 * time.Minute)})
		// the same bytes, but the first tenth of the file read nine times: not fetched
		fs.got[looper] = append(fs.got[looper], cache.Fetched{Title: title, Bytes: size * 9 / 10, Size: size, Parts: 1<<7 - 1, First: at, Last: at.Add(4 * time.Minute)})
		at = now.Add(-23*time.Hour + time.Duration(i)*55*time.Minute)
		fs.got[viewer] = append(fs.got[viewer], cache.Fetched{Title: title, Bytes: size, Size: size, Parts: ^uint64(0), First: at, Last: at.Add(50 * time.Minute)})
		fs.got[looker] = append(fs.got[looker], cache.Fetched{Title: title, Bytes: size / 5, Size: size, Parts: 1<<13 - 1, First: at, Last: at.Add(time.Minute)})
	}
	st := store.New(pool)
	s := New(st, noHosting{}, &fakeWatch{}, nil, func() *time.Location { return time.UTC })
	s.SetFetches(NewFetches(fs))
	if err := s.Evaluate(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := st.RestreamSuspects(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range list {
		switch x.UserID {
		case copier:
			found = true
			var rs []Reason
			if err := json.Unmarshal(x.Reasons, &rs); err != nil || x.Score != copyPoints || len(rs) != 1 ||
				rs[0] != (Reason{Key: "library", Points: copyPoints, Detail: "24 titles, 36 h of film in 2 h"}) {
				t.Errorf("the copier: %d %s", x.Score, x.Reasons)
			}
		case viewer, looker, looper:
			t.Errorf("a viewer is a suspect: %d %s", x.Score, x.Reasons)
		}
	}
	if !found {
		t.Error("the copier is no suspect")
	}
}

type fetchedStore struct{ got map[int64][]cache.Fetched }

func (f *fetchedStore) AddFetched(context.Context, []cache.Fetched) error { return nil }
func (f *fetchedStore) FetchedSince(_ context.Context, lines []int64, _ time.Time) (map[int64][]cache.Fetched, error) {
	out := map[int64][]cache.Fetched{}
	for _, l := range lines {
		if list := f.got[l]; list != nil {
			out[l] = list
		}
	}
	return out, nil
}
