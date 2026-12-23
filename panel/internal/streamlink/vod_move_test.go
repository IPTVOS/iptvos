package streamlink

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// A home is lost for good when its server was deleted, or after the
// setting's days away; never by itself with 0 days, never while it is
// connected.
func TestVODHomeLost(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) *time.Time { x := now.Add(-d); return &x }
	home, fid := uint32(1), "f1"
	f := VODFile{Home: &home, FileID: &fid}
	day := 24 * time.Hour
	for _, c := range []struct {
		row  vodServerAway
		days int
		want bool
	}{
		{vodServerAway{exists: true, lastSeen: ago(4 * day)}, 3, true},
		{vodServerAway{exists: true, lastSeen: ago(2 * day)}, 3, false},
		{vodServerAway{exists: true, lastSeen: ago(40 * day)}, 0, false},
		{vodServerAway{exists: true, connected: true, lastSeen: ago(40 * day)}, 3, false},
		{vodServerAway{exists: true}, 3, false}, // never seen: not known how long
	} {
		if got := vodHomeLost(f, map[uint32]vodServerAway{1: c.row}, c.days, now); got != c.want {
			t.Errorf("%+v days %d: %v", c.row, c.days, got)
		}
	}
	if !vodHomeLost(f, map[uint32]vodServerAway{}, 3, now) {
		t.Error("a home whose server row is gone is not lost")
	}
	if !vodHomeLost(VODFile{FileID: &fid}, nil, 0, now) {
		t.Error("a file whose home was deleted is not lost")
	}
	if vodHomeLost(VODFile{}, nil, 3, now) {
		t.Error("a file never imported is lost")
	}
}

// The new home: a mirror that can take the file first, then the most free
// space; never the home, a server without a library or one that cannot
// take copies, or one without room. The copy comes from another server
// first (the home while it is there, then the mirrors).
func TestVODMoveTargetAndOrigin(t *testing.T) {
	const gb = int64(1) << 30
	lib := func(free int64, moves bool) vodSrv {
		return vodSrv{connected: true, usable: true, addr: "relay", st: &uplink.VODStatus{Library: true, Moves: moves, Capacity: 1000 * gb, Free: free}}
	}
	home, fid := uint32(1), "f1"
	f := VODFile{Home: &home, FileID: &fid, Mirrors: []uint32{3}, Size: 10 * gb}
	srv := map[uint32]vodSrv{
		1: lib(900*gb, true),  // the home
		2: lib(800*gb, true),  // most room
		3: lib(300*gb, true),  // the mirror, with a library
		4: lib(950*gb, false), // an older agent: no copies
		5: lib(55*gb, true),   // no room (the headroom)
	}
	srv[3].st.Cache = true
	if to, ok := vodMoveTarget(f, srv); !ok || to != 3 {
		t.Fatalf("target %d %v, want the mirror", to, ok)
	}
	f.Mirrors = []uint32{6}
	if to, ok := vodMoveTarget(f, srv); !ok || to != 2 {
		t.Fatalf("target %d %v, want the most free space", to, ok)
	}
	if _, ok := vodMoveTarget(f, map[uint32]vodSrv{1: lib(900*gb, true), 4: lib(950*gb, false), 5: lib(55*gb, true)}); ok {
		t.Fatal("a target without a server that can take it")
	}

	cacheSrv := vodSrv{connected: true, addr: "relay-6", st: &uplink.VODStatus{Cache: true}}
	srv[6] = cacheSrv
	if o, _, ok := vodMoveOrigin(f, 2, srv, 0); !ok || o != 1 {
		t.Fatalf("origin %d %v, want the home", o, ok)
	}
	if o, addr, ok := vodMoveOrigin(f, 2, srv, 1); !ok || o != 6 || addr != "relay-6" {
		t.Fatalf("second try %d %q %v, want the mirror", o, addr, ok)
	}
	away := srv[1]
	away.connected = false
	srv[1] = away
	if o, _, ok := vodMoveOrigin(f, 2, srv, 0); !ok || o != 6 {
		t.Fatalf("origin with the home away: %d %v", o, ok)
	}
	if o, _, ok := vodMoveOrigin(f, 6, srv, 0); !ok || o != 6 {
		t.Fatalf("the mirror itself as the last origin: %d %v", o, ok)
	}
	delete(srv, 6)
	if _, _, ok := vodMoveOrigin(f, 2, srv, 0); ok {
		t.Fatal("an origin with no copy reachable")
	}
}

func TestMoveRef(t *testing.T) {
	f := VODFile{ID: 42}
	if id, ok := moveRefID(f.moveRef()); !ok || id != 42 {
		t.Fatalf("%q: %d %v", f.moveRef(), id, ok)
	}
	if _, ok := moveRefID(f.ref()); ok {
		t.Fatal("an import's ref read as a move")
	}
}

// After a failed copy the panel forgets the request and asks again (same
// ref, the next origin): the Forget lets the new request go at once, not
// vodResend after the first one (#124).
func TestVODSendForgetClearsResend(t *testing.T) {
	e := &Engine{hub: &uplink.Hub{}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	sentAt := func(key string) (time.Time, bool) {
		e.vod.mu.Lock()
		defer e.vod.mu.Unlock()
		at, ok := e.vod.sent[7][key]
		return at, ok
	}
	now := time.Now()
	e.vodSend(7, []uplink.VODImport{{Ref: "move-1", URL: "https://a"}}, now, false)
	e.vodSend(7, []uplink.VODImport{{Ref: "move-1", URL: "https://b"}}, now.Add(time.Second), false)
	if at, ok := sentAt("move-1"); !ok || !at.Equal(now) {
		t.Fatalf("a request again before vodResend: %v %v", at, ok)
	}
	e.vodSend(7, []uplink.VODImport{{Ref: "move-1", Forget: true}}, now.Add(2*time.Second), false)
	if _, ok := sentAt("move-1"); ok {
		t.Fatal("the Forget kept the request's send time")
	}
	if _, ok := sentAt("forget:move-1"); !ok {
		t.Fatal("the Forget's own send time not kept")
	}
	e.vodSend(7, []uplink.VODImport{{Ref: "move-1", URL: "https://b"}}, now.Add(3*time.Second), false)
	if at, ok := sentAt("move-1"); !ok || !at.Equal(now.Add(3*time.Second)) {
		t.Fatalf("the next try held back: %v %v", at, ok)
	}
}
