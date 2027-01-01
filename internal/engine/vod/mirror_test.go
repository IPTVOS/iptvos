package vod

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
)

// TestPinnedFiles (#71): a pinned file larger than the cache is never
// fetched (one alarm, listed in the status, not again every minute); one
// whose origin fails waits longer after each failure and is fetched once
// the origin answers; an unpinned file leaves the status.
func TestPinnedFiles(t *testing.T) {
	oldRetry, oldMax := prefetchRetry, prefetchMaxWait
	prefetchRetry, prefetchMaxWait = 20*time.Millisecond, 80*time.Millisecond
	defer func() { prefetchRetry, prefetchMaxWait = oldRetry, oldMax }()

	var mu sync.Mutex
	hits := map[string][]time.Time{}
	body := strings.Repeat("v", 1000)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/o/")
		mu.Lock()
		hits[key] = append(hits[key], time.Now())
		n := len(hits[key])
		mu.Unlock()
		if key != "small" || n <= 3 {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		w.Header().Set("ETag", `"e1"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write([]byte(body))
	}))
	defer origin.Close()
	count := func(key string) int {
		mu.Lock()
		defer mu.Unlock()
		return len(hits[key])
	}

	l := lb(t) // a hot tier of 10 MB
	o := []cache.Origin{{Name: "home", URL: origin.URL + "/o/"}}
	l.SetCatalog([]File{{ID: "huge", Num: 1, Size: 11 << 20, ETag: `"e0"`, Pinned: true, Origins: o},
		{ID: "small", Num: 2, Size: int64(len(body)), ETag: `"e1"`, Pinned: true, Origins: o}}, nil, true)

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := l.store().Has("small"); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("small not cached after %d tries", count("small"))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if count("huge") != 0 {
		t.Fatalf("the file larger than the cache was fetched %d times", count("huge"))
	}
	// the waits grew: 20, 40, 80 ms (at most) between the failed tries
	mu.Lock()
	tries := append([]time.Time(nil), hits["small"]...)
	mu.Unlock()
	if len(tries) != 4 || tries[2].Sub(tries[1]) < 35*time.Millisecond || tries[3].Sub(tries[2]) < 70*time.Millisecond {
		t.Fatalf("tries %v", tries)
	}
	st := l.Status(10)
	if len(st.PinsTooBig) != 1 || st.PinsTooBig[0] != "huge" {
		t.Fatalf("status %+v", st)
	}
	time.Sleep(100 * time.Millisecond) // more rounds: still one alarm
	al := l.TakeAlarms()
	n := 0
	for _, a := range al {
		if a.Key == "huge" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("alarms for the huge file: %d (%+v)", n, al)
	}
	// no longer pinned: no longer a problem
	l.SetCatalog([]File{{ID: "huge", Num: 1, Size: 11 << 20, ETag: `"e0"`, Origins: o}}, nil, true)
	deadline = time.Now().Add(5 * time.Second)
	for len(l.Status(10).PinsTooBig) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("still listed")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
