package store

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"testing"
	"time"
)

// Lines with the same rights share one list, and a list nobody asks for any
// more leaves the memory.
func TestListsInMemory(t *testing.T) {
	s, ctx := listStore(t)
	const lines, channels = 40, 2000
	if _, err := s.pool.Exec(ctx, `INSERT INTO streams (name, stream_slug, source_url, stream_type)
		SELECT 'Channel ' || g, 'lm-' || g, 'http://example.com/' || g, 'live' FROM generate_series(1, $1) g`, channels); err != nil {
		t.Fatal(err)
	}
	var bouquet int
	if err := s.pool.QueryRow(ctx, `INSERT INTO bouquets (name) VALUES ('lm') RETURNING id`).Scan(&bouquet); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO bouquet_streams SELECT $1, id FROM streams WHERE stream_slug LIKE 'lm-%'`, bouquet); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := range lines {
		u, err := s.CreateUser(ctx, NewUser{Username: fmt.Sprintf("lm-%d", i), PasswordHash: "x", Status: "active", MaxConnections: 1, BouquetIDs: []int{bouquet}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, u.ID)
	}
	heap := func() int64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	ask := func(ids []int64) {
		t.Helper()
		for _, id := range ids {
			if l, err := s.StreamsForUser(ctx, id, ""); err != nil || len(l) != channels {
				t.Fatalf("%d channels, %v", len(l), err)
			}
		}
	}
	begin := heap()
	ask(ids[:1])
	one := heap() - begin
	ask(ids)
	if all := heap() - begin; all > 3*one {
		t.Fatalf("one line's list takes %d KB, those of %d lines %d KB", one>>10, lines, all>>10)
	}
	runtime.KeepAlive(s)
}

func TestListsLeaveTheMemory(t *testing.T) {
	var c cached[int64, []Stream]
	for i := range int64(100) {
		c.put(i, 0, 20*time.Millisecond, make([]Stream, 1))
	}
	time.Sleep(30 * time.Millisecond)
	c.put(100, 0, time.Second, make([]Stream, 1))
	if n := len(c.m); n != 1 {
		t.Fatalf("%d lists in memory, one of them is good", n)
	}
	if _, ok := c.get(100, 1); ok {
		t.Fatal("a list of the generation before")
	}
}

// What a line sees follows its own bouquets and its adult setting, also next
// to lines with other rights.
func TestListsFollowTheRights(t *testing.T) {
	s, ctx := listStore(t)
	cat, err := s.CreateCategory(ctx, "lm adult", "live", nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DeleteCategory(context.Background(), cat.ID) })
	add := func(slug string, cats []int) int64 {
		st, err := s.CreateStream(ctx, NewStream{Name: slug, Slug: slug, SourceURL: "http://example.com/x", StreamType: "live", CategoryIDs: cats})
		if err != nil {
			t.Fatal(err)
		}
		return st.ID
	}
	a, adult := add("lm-a", nil), add("lm-adult", []int{cat.ID})
	add("lm-none", nil)
	name := "lm"
	byStream, err := s.SaveBouquet(ctx, 0, &name, []int64{a}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	other := "lm 2"
	byCat, err := s.SaveBouquet(ctx, 0, &other, nil, []int{cat.ID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	line := func(user, mode string, bouquets ...int) int64 {
		u, err := s.CreateUser(ctx, NewUser{Username: user, PasswordHash: "x", Status: "active", MaxConnections: 1, BouquetIDs: bouquets}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.pool.Exec(ctx, `UPDATE users SET adult_mode = $2 WHERE id = $1`, u.ID, mode); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	both, hidden := line("lm-both", "allow", byStream.ID, byCat.ID), line("lm-hidden", "hide", byCat.ID, byStream.ID)
	one, all := line("lm-one", "allow", byStream.ID), line("lm-all", "allow")
	for range 2 { // from the database, then from memory
		for id, want := range map[int64][]int64{both: {a, adult}, hidden: {a}, one: {a}} {
			var got []int64
			l, err := s.StreamsForUser(ctx, id, "live")
			for _, st := range l {
				got = append(got, st.ID)
			}
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("%v, %v, want %v", got, err, want)
			}
		}
		if l, err := s.StreamsForUser(ctx, all, "live"); err != nil || len(l) < 3 {
			t.Fatalf("a line without bouquets: %d, %v", len(l), err)
		}
	}
	if ok, err := s.SlugVisibleTo(ctx, hidden, "lm-adult"); ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := s.SlugVisibleTo(ctx, both, "lm-adult"); !ok || err != nil {
		t.Fatal(ok, err)
	}
}

func listStore(t *testing.T) (*Store, context.Context) {
	s, ctx := vodTestStore(t)
	t.Cleanup(func() {
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM users WHERE username LIKE 'lm-%'`)
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM streams WHERE stream_slug LIKE 'lm-%'`)
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM bouquets WHERE name LIKE 'lm%'`)
	})
	return s, ctx
}
