package channel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// A source that needs 3 s to its first data plays, also with a backup.
func TestSlowFirstDataPlays(t *testing.T) {
	t.Parallel()
	for _, backup := range []bool{false, true} {
		var hits, other atomic.Int32
		slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.(http.Flusher).Flush()
			time.Sleep(3 * time.Second)
			tstest.Serve(&tstest.Gen{}, -1, 20*time.Millisecond)(w, r)
		}))
		defer slow.Close()
		next := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { other.Add(1) }))
		defer next.Close()
		srcs := []source.Spec{{URL: slow.URL}}
		if backup {
			srcs = append(srcs, source.Spec{URL: next.URL})
		}
		c := Start(context.Background(), Config{ID: "t", Sources: srcs}, fast(), source.NewReader(), nil)
		defer c.Stop()
		_, release, err := c.Attach(context.Background(), 8*time.Second)
		if err != nil {
			t.Fatalf("backup %v: %v after %d connections", backup, err, hits.Load())
		}
		release()
		if hits.Load() != 1 || other.Load() != 0 {
			t.Errorf("backup %v: %d connections, %d to the backup", backup, hits.Load(), other.Load())
		}
	}
}

// A source in bursts is opened once.
func TestBurstSourceOpenedOnce(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		for g := (&tstest.Gen{}); r.Context().Err() == nil; {
			w.Write(g.Frames(75))
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		}
	}))
	defer srv.Close()
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: srv.URL}}}, fast(), source.NewReader(), nil)
	defer c.Stop()
	_, release, err := c.Attach(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	time.Sleep(10 * time.Second)
	if n := hits.Load(); n != 1 {
		t.Errorf("%d connections in 10 s", n)
	}
}
