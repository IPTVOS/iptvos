package xtream

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestAgeLock: a line's age lock marks the titles it holds for a player that
// asks for the PIN itself, and leaves them out of the lists of one that
// cannot – only when the line says so. Playing is not the lists' matter: the
// line's login still plays the title.
func TestAgeLock(t *testing.T) {
	r := newVODRig(t)
	films := r.library("movie")
	ids := r.titles(films, store.RemoteTitle{Key: "kids", Title: "For All", URL: "http://src.example/1.mkv"},
		store.RemoteTitle{Key: "teen", Title: "From Sixteen", URL: "http://src.example/2.mkv"},
		store.RemoteTitle{Key: "none", Title: "Not Rated", URL: "http://src.example/3.mkv"})
	r.exec(`UPDATE vod_items SET age = 0, age_text = '0 (DE)' WHERE id = $1`, ids["kids"])
	r.exec(`UPDATE vod_items SET age = 16, age_text = '16 (DE)' WHERE id = $1`, ids["teen"])
	bq := r.bouquet("all")
	r.exec(`INSERT INTO bouquet_libraries (bouquet_id, library_id) VALUES ($1, $2)`, bq, films)
	r.h.vod.Invalidate()
	u := r.line("age", bq)
	asks := withAsks(httptest.NewRequest("GET", "/", nil), true).Context()
	// list: which of the three titles a player is given, and the lock mark of each
	list := func(ctx context.Context) map[string]string {
		out := map[string]string{}
		for _, m := range r.h.libraryVODStreams(ctx, "", u, "", 0) {
			for key, id := range ids {
				if m["stream_id"].(int64)-movieOffset == id {
					lock, _ := m["age_lock"].(string) // an entry names only what there is to say (ageFields)
					age, _ := m["age"].(string)
					out[key] = lock + "/" + age
				}
			}
		}
		return out
	}
	same := func(step string, got, want map[string]string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: %v, want %v", step, got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("%s: %v, want %v", step, got, want)
			}
		}
	}
	open := map[string]string{"kids": "/0", "teen": "/16", "none": "/"}
	same("no lock", list(r.ctx), open)

	u.AgePin = 16
	held := map[string]string{"kids": "/0", "teen": "1/16", "none": "/"}
	same("a player that asks", list(asks), held)
	same("a player that cannot ask, nothing left out", list(r.ctx), held)

	u.AgeLeaveOut = true
	same("left out where nobody asks", list(r.ctx), map[string]string{"kids": "/0", "none": "/"})
	same("not left out where the player asks", list(asks), held)
	if !r.h.libraryAccess(r.ctx, u, ids["teen"], 0) {
		t.Error("leaving out of the lists took the title from the line")
	}

	u.AgeUnrated = true
	same("unrated too", list(asks), map[string]string{"kids": "/0", "teen": "1/16", "none": "1/"})
	same("unrated left out", list(r.ctx), map[string]string{"kids": "/0"})

	u.AgePin = 0 // the two switches alone do nothing
	same("off", list(r.ctx), open)
}

func TestAgeLockHolds(t *testing.T) {
	age := func(n int) *int { return &n }
	for _, c := range []struct {
		lock ageLock
		age  *int
		want bool
	}{
		{ageLock{}, age(18), false},
		{ageLock{unrated: true}, nil, false}, // off: the switch alone holds nothing
		{ageLock{from: 16}, age(16), true},
		{ageLock{from: 16}, age(12), false},
		{ageLock{from: 16}, nil, false},
		{ageLock{from: 16, unrated: true}, nil, true},
		{ageLock{from: 16, unrated: true}, age(0), false},
	} {
		if got := c.lock.holds(c.age); got != c.want {
			t.Errorf("%+v holds %v: %v", c.lock, c.age, got)
		}
	}
}
