package streamlink

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// TestMoveAServersChannels: the preview names the channels that would move
// and changes nothing; the move puts the other server in each list, and the
// servers carry the channels accordingly. A channel that does not name the
// server stays where it is, and a proxy server or the server itself is no
// target.
func TestMoveAServersChannels(t *testing.T) {
	r := newRig(t)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	stamp := time.Now().UnixNano() % 1e9
	channel := func(name string) (id int64) {
		t.Helper()
		if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`,
			fmt.Sprintf("move-%s-%d", name, stamp), src.URL+"/"+name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, id) })
		return id
	}
	one, two, other := channel("one"), channel("two"), channel("other")
	a, b, c := r.addServer("move-a"), r.addServer("move-b"), r.addServer("move-c")
	set := func(id int64, servers ...map[string]any) {
		t.Helper()
		if code := r.call("PUT", fmt.Sprintf("/api/admin/engine/channels/%d", id), map[string]any{"servers": servers}, nil); code != http.StatusOK {
			t.Fatalf("servers of %d: %d", id, code)
		}
	}
	set(one, map[string]any{"id": a.id}, map[string]any{"id": c.id, "parent": a.id})
	set(two, map[string]any{"id": c.id}, map[string]any{"id": a.id, "parent": c.id}, map[string]any{"id": b.id})
	set(other, map[string]any{"id": c.id})

	path := fmt.Sprintf("/api/admin/engine/servers/%d/move-channels", a.id)
	var pre serverMove
	if code := r.call("GET", fmt.Sprintf("%s?to=%d", path, b.id), nil, &pre); code != http.StatusOK || pre.Total != 2 || len(pre.Move) != 2 || pre.StayTotal != 0 ||
		pre.Move[0].ID != one || pre.Move[1].ID != two || pre.Move[0].Name == "" {
		t.Fatalf("preview: %d %+v", code, pre)
	}
	confs, err := r.e.d.channelConfs(r.ctx)
	if err != nil || confs[one].Servers[0].ID != a.id {
		t.Fatalf("the preview moved a channel: %+v %v", confs[one], err)
	}
	for _, to := range []uint32{a.id, 0, 999999} {
		if code := r.call("POST", path, map[string]any{"to": to}, nil); code != http.StatusBadRequest {
			t.Errorf("a move to %d: %d", to, code)
		}
	}
	var done struct {
		Changed   int `json:"changed"`
		StayTotal int `json:"stay_total"`
	}
	if code := r.call("POST", path, map[string]any{"to": b.id}, &done); code != http.StatusOK || done.Changed != 2 || done.StayTotal != 0 {
		t.Fatalf("move: %d %+v", code, done)
	}
	confs, err = r.e.d.channelConfs(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := confs[one].Servers; len(got) != 2 || got[0] != (chanServer{ID: b.id}) || got[1] != (chanServer{ID: c.id, Parent: b.id}) {
		t.Fatalf("the first channel: %+v", got)
	}
	// the other server was in the list already: one entry, at the earlier place
	if got := confs[two].Servers; len(got) != 2 || got[0] != (chanServer{ID: c.id}) || got[1] != (chanServer{ID: b.id}) {
		t.Fatalf("the second channel: %+v", got)
	}
	if got := confs[other].Servers; len(got) != 1 || got[0].ID != c.id {
		t.Fatalf("a channel that did not name the server: %+v", got)
	}
	carries := func(lb *testLB, id int64) bool {
		for _, ch := range lb.a.Status().Channels {
			if ch.ID == chanID(id) {
				return true
			}
		}
		return false
	}
	waitUntil(t, "the servers carry the channels as moved", 15*time.Second, func() bool {
		return carries(b, one) && carries(b, two) && !carries(a, one) && !carries(a, two)
	})
	// nothing is left to move
	if code := r.call("GET", fmt.Sprintf("%s?to=%d", path, b.id), nil, &pre); code != http.StatusOK || pre.Total != 0 || len(pre.Move) != 0 {
		t.Fatalf("preview after the move: %d %+v", code, pre)
	}
}

// TestMoveNamesWhatStays: a channel whose list would not be a valid one with
// the other server stays and is named with why, in the preview and in the
// answer to the move; the preview warns when the other server is not
// connected and counts the recordings and Minute Delays that are left
// behind. The move is one step: a channel edited between the list and the
// move stops it, and no channel is moved.
func TestMoveNamesWhatStays(t *testing.T) {
	r := newRig(t)
	r.recorder()
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	good, recorded, broken := r.tempChannel("stay-good", src.URL+"/g", 0), r.tempChannel("stay-rec", src.URL+"/r", 1), r.tempChannel("stay-broken", src.URL+"/b", 0)
	a, b, c, d := r.addServer("stay-a"), r.addServer("stay-b"), r.addServer("stay-c"), r.addServer("stay-d")
	set := func(id int64, servers ...map[string]any) {
		t.Helper()
		if code := r.call("PUT", fmt.Sprintf("/api/admin/engine/channels/%d", id), map[string]any{"servers": servers}, nil); code != http.StatusOK {
			t.Fatalf("servers of %d: %d", id, code)
		}
	}
	set(good, map[string]any{"id": a.id})
	set(recorded, map[string]any{"id": a.id}, map[string]any{"id": c.id, "parent": a.id})
	set(broken, map[string]any{"id": a.id}, map[string]any{"id": d.id, "parent": a.id})
	// a list the editor would not save as it is: one of its servers was cancelled since
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE engine_servers SET status = 'cancelled' WHERE id = $1`, int32(d.id)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.Pool().Exec(r.ctx, `INSERT INTO engine_channel_delay (stream_id, minute_delay, delay_fallback) VALUES ($1, 5, 'live')`, recorded); err != nil {
		t.Fatal(err)
	}
	r.e.Replan(r.ctx)

	path := fmt.Sprintf("/api/admin/engine/servers/%d/move-channels", a.id)
	var pre serverMove
	waitUntil(t, "the preview counts the recordings on this server", 20*time.Second, func() bool {
		pre = serverMove{}
		return r.call("GET", fmt.Sprintf("%s?to=%d", path, b.id), nil, &pre) == http.StatusOK && pre.Archives == 1 && pre.Delays == 1
	})
	if pre.Total != 2 || pre.StayTotal != 1 || len(pre.Stay) != 1 || pre.Stay[0].ID != broken || pre.Stay[0].Why != stayList || pre.Stay[0].Name == "" || pre.ToOffline {
		t.Fatalf("preview: %+v", pre)
	}

	// somebody edits a channel's servers between the list and the move: nothing moves
	plan, err := r.e.planServerMove(r.ctx, a.id, b.id)
	if err != nil || len(plan.confs) != 2 {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	set(good, map[string]any{"id": a.id}, map[string]any{"id": c.id})
	if err := r.e.d.moveChannelConfs(r.ctx, plan.confs, plan.was); !errors.Is(err, errConfChanged) {
		t.Fatalf("a move after a channel was edited: %v", err)
	}
	confs, err := r.e.d.channelConfs(r.ctx)
	if err != nil || confs[recorded].Servers[0].ID != a.id || len(confs[good].Servers) != 2 || confs[good].Servers[0].ID != a.id {
		t.Fatalf("a refused move changed a channel: %+v %+v %v", confs[recorded], confs[good], err)
	}

	// the other server is away: the preview says so
	b.kill()
	waitUntil(t, "the preview warns that the other server is not connected", 15*time.Second, func() bool {
		pre = serverMove{}
		return r.call("GET", fmt.Sprintf("%s?to=%d", path, b.id), nil, &pre) == http.StatusOK && pre.ToOffline
	})

	// the move: the answer names what stayed, and it is as it was
	var done struct {
		Changed   int            `json:"changed"`
		StayTotal int            `json:"stay_total"`
		Stay      []movedChannel `json:"stay"`
	}
	if code := r.call("POST", path, map[string]any{"to": b.id}, &done); code != http.StatusOK || done.Changed != 2 || done.StayTotal != 1 ||
		len(done.Stay) != 1 || done.Stay[0].ID != broken || done.Stay[0].Why != stayList {
		t.Fatalf("move: %d %+v", code, done)
	}
	confs, err = r.e.d.channelConfs(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := confs[broken].Servers; len(got) != 2 || got[0].ID != a.id || got[1] != (chanServer{ID: d.id, Parent: a.id}) {
		t.Fatalf("the channel that stays: %+v", got)
	}
	if confs[good].Servers[0].ID != b.id || confs[recorded].Servers[0].ID != b.id || confs[recorded].Servers[1] != (chanServer{ID: c.id, Parent: b.id}) {
		t.Fatalf("the channels that moved: %+v %+v", confs[good], confs[recorded])
	}
}
