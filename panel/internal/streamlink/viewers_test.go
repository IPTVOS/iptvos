package streamlink

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// tempChannel adds a live channel that plays src, with days of catch-up.
func (r *rig) tempChannel(name, src string, days int) int64 {
	r.t.Helper()
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, archive_days) VALUES ($1, $1, $2, $3) RETURNING id`,
		fmt.Sprintf("%s-%d", name, time.Now().UnixNano()%1e9), src, days).Scan(&ch); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	return ch
}

// A server that sends at its Max bandwidth takes no new viewer of a library
// title either; who watches the title there already may seek.
func TestMaxBandwidthHoldsForLibraryTitles(t *testing.T) {
	r := newRig(t)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close)
	ch := r.tempChannel("busy", src.URL, 0)
	u := r.line("busyviewer", "busypass", 0)
	l1 := r.addServer("busy-one")
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE engine_servers SET max_mbps = 10 WHERE id = $1`, int32(l1.id)); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "a live viewer sent", 15*time.Second, func() bool {
		_, _, err := r.e.PlayURL(r.ctx, u.ID, 0, "127.0.0.1", ch, false)
		return err == nil
	})
	const item = 4242
	num := uint64(vodMovieOffset + item)
	home := l1.id
	movie := func(watching bool) error { // the server reports 50 Mbit/s sent, and holds the movie
		r.e.vod.mu.Lock()
		r.e.vod.byNum = map[uint64]VODFile{num: {Home: &home}}
		r.e.vod.mu.Unlock()
		r.e.mu.Lock()
		l := r.e.live[l1.id]
		l.rep.OutBps, l.rep.VOD, l.rep.Sessions = 50_000_000, &uplink.VODStatus{Library: true}, nil
		if watching {
			l.rep.Sessions = []uplink.ReportSession{{Session: "film", Line: uint64(u.ID), Channel: uplink.VODChannel(num), IP: "127.0.0.1", Started: time.Now()}}
		}
		r.e.mu.Unlock()
		_, _, _, err := r.e.VODPlayURL(r.ctx, u.ID, 0, "127.0.0.1", item, 0, false)
		return err
	}
	// a report of the agent may come in between: a few tries
	try := func(what string, watching bool, want error) {
		t.Helper()
		waitUntil(t, what, 3*time.Second, func() bool { return errors.Is(movie(watching), want) })
	}
	try("a new viewer refused", false, ErrNoServer)
	try("a seek allowed", true, nil)
}
