package streamlink

import (
	"context"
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
