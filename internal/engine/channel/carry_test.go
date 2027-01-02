package channel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// oneAtATime serves g to one client at a time and counts who else came.
func oneAtATime(t *testing.T, g *tstest.Gen, every time.Duration) (url string, conns, refused *atomic.Int32) {
	t.Helper()
	conns, refused = new(atomic.Int32), new(atomic.Int32)
	var open atomic.Int32
	serve := tstest.Serve(g, -1, every)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer open.Add(-1)
		if open.Add(1) > 1 {
			refused.Add(1)
			http.Error(w, "one connection only", http.StatusForbidden)
			return
		}
		conns.Add(1)
		serve(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, conns, refused
}

// readAll reads what rd has until nothing comes for idle.
func readAll(t *testing.T, rd *buffer.Reader, upTo int, idle time.Duration) (out []byte) {
	t.Helper()
	b := make([]byte, 64*188)
	for len(out) < upTo {
		n, err := rd.Read(context.Background(), b, idle)
		if err != nil {
			break
		}
		out = append(out, b[:n]...)
	}
	return out
}

// travel is c as the next process gets it.
func travel(t *testing.T, c *Carried, tl norm.Timeline) (*Carried, *norm.Timeline) {
	t.Helper()
	type state struct {
		C Carried
		S *source.HandedState
		T norm.Timeline
	}
	st := state{C: *c, T: tl}
	st.C.Handed = nil
	if c.Handed != nil {
		st.S = &c.Handed.State
	}
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var back state
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if c.Handed != nil {
		back.C.Handed = &source.Handed{File: c.Handed.File, State: *back.S}
	}
	return &back.C, &back.T
}

// TestHandOverGoesOn hands a channel on three times: its source sees one
// connection, and a viewer gets every packet once, without a joint.
func TestHandOverGoesOn(t *testing.T) {
	url, conns, refused := oneAtATime(t, &tstest.Gen{FPS: 25, GOP: 50}, 5*time.Millisecond)
	cfg := Config{ID: "ch", Sources: []source.Spec{{URL: "http://127.0.0.1:1/none"}, {URL: url}}}
	c := Start(context.Background(), cfg, Timing{}, source.NewReader(), nil)
	rd, release, err := c.Attach(context.Background(), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	out := readAll(t, rd, 200_000, 5*time.Second)
	var f *Failures
	for range 3 {
		carried := c.HandOver()
		if carried == nil || carried.Handed == nil || carried.Session == nil || carried.Source != 1 {
			t.Fatalf("carried %+v", carried)
		}
		tl, ok := c.Timeline()
		if !ok {
			t.Fatal("no timeline")
		}
		out = append(out, readAll(t, rd, 1<<30, 10*time.Millisecond)...)
		release()
		c.CloseBuffer()
		from, line := travel(t, carried, tl)
		c = f.StartAt(context.Background(), cfg, Timing{}, source.NewReader(), nil, line, from)
		if rd, release, err = c.AttachFirst(context.Background(), 5*time.Second); err != nil {
			t.Fatal(err)
		}
		out = append(out, readAll(t, rd, 200_000, 5*time.Second)...)
	}
	if st := c.Status(); st.ActiveSource != 1 || st.Joints != 0 {
		t.Fatalf("status %+v", st)
	}
	release()
	c.Stop()
	rep, err := tstest.Check(out, norm.OutFirstPID, 0x1B)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(rep.DTS); i++ {
		if d := rep.DTS[i] - rep.DTS[i-1]; d != 3600 {
			t.Fatalf("frame %d of %d comes %d after the one before", i, len(rep.DTS), d)
		}
	}
	if conns.Load() != 1 || refused.Load() != 0 {
		t.Fatalf("%d connections, %d refused", conns.Load(), refused.Load())
	}
}

// TestHandOverToAnotherList: the channel's sources changed meanwhile: the
// handed connection is closed and the new source joined as usual.
func TestHandOverToAnotherList(t *testing.T) {
	url, _, _ := oneAtATime(t, &tstest.Gen{FPS: 25, GOP: 10}, 5*time.Millisecond)
	other, conns, _ := oneAtATime(t, &tstest.Gen{FPS: 25, GOP: 10, Base: 5_000_000}, 5*time.Millisecond)
	c := Start(context.Background(), Config{ID: "ch", Sources: []source.Spec{{URL: url}}}, Timing{}, source.NewReader(), nil)
	rd, release, err := c.Attach(context.Background(), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	out := readAll(t, rd, 50_000, 5*time.Second)
	carried := c.HandOver()
	tl, _ := c.Timeline()
	out = append(out, readAll(t, rd, 1<<30, 10*time.Millisecond)...)
	release()
	from, line := travel(t, carried, tl)
	var f *Failures
	c = f.StartAt(context.Background(), Config{ID: "ch", Sources: []source.Spec{{URL: other}}}, Timing{}, source.NewReader(), nil, line, from)
	rd, release, err = c.AttachFirst(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, readAll(t, rd, 50_000, 5*time.Second)...)
	release()
	if st := c.Status(); st.Joints != 1 {
		t.Fatalf("joints %d", st.Joints)
	}
	c.Stop()
	if _, err := tstest.Check(out, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatal(err)
	}
	if conns.Load() != 1 || from.Handed.File != nil {
		t.Fatalf("connections %d, the old one closed: %v", conns.Load(), from.Handed.File == nil)
	}
}

// TestHandOverIdle: a channel that waits for its sources lets go at once.
func TestHandOverIdle(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	c := Start(context.Background(), Config{ID: "ch", Sources: []source.Spec{{URL: srv.URL}}}, Timing{}, source.NewReader(), nil)
	for end := time.Now().Add(5 * time.Second); c.Status().Failures == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the source did not fail")
		}
	}
	start := time.Now()
	if carried := c.HandOver(); carried != nil && carried.Handed != nil || time.Since(start) > time.Second {
		t.Fatalf("carried %+v after %s", carried, time.Since(start))
	}
}

// letGoRunner is the worker pool's side of an upgrade: its sessions end as
// stopped when the pool lets its workers go.
type letGoRunner struct {
	Runner
	gone chan struct{}
}

func (r letGoRunner) Run(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-r.gone:
			cancel()
		case <-ctx.Done():
		}
	}()
	return r.Runner.Run(ctx, spec, stall, sink)
}

// A channel whose worker is let go ends before Halt is called; its viewers
// still read all it made.
func TestKeepBufferOutlivesTheSource(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer src.Close()
	rd := letGoRunner{source.NewReader(), make(chan struct{})}
	c := Start(context.Background(), Config{ID: "t", Sources: []source.Spec{{URL: src.URL}}}, fast(), rd, nil)
	r, release, err := c.Attach(context.Background(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	waitFor(t, "output", func() bool { return r.Pending() > 50 })
	c.KeepBuffer()
	close(rd.gone)
	<-c.done // it ended by itself
	if from := c.HandOver(); from == nil || from.Spec != source.SpecHash(source.Spec{URL: src.URL}) || from.Handed != nil {
		t.Errorf("the next process hears %+v of the source", from)
	}
	if r.Pending() < 50 {
		t.Fatalf("%d packets pending", r.Pending())
	}
	if got := len(readFor(t, r, 100*time.Millisecond)) / 188; got < 50 || r.Pending() != 0 {
		t.Errorf("read %d packets, %d are left", got, r.Pending())
	}
	c.CloseBuffer()
}
