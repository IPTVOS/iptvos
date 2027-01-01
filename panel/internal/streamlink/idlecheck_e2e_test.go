package streamlink

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestCheckIdle checks channels nobody watches on a real stream server: one
// that works, one whose backup works, one whose sources are gone; the channel
// is stopped again and its failures raise no alarm. A channel somebody
// watches, a Direct Stream and a provider without a connection for it say
// nothing.
func TestCheckIdle(t *testing.T) {
	r := newRig(t)
	health := &healthRec{}
	r.e.SetHealth(health)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	gone := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(gone.Close)
	stamp := time.Now().UnixNano() % 1e9
	exec := func(q string, args ...any) (id int64) {
		t.Helper()
		if err := r.st.Pool().QueryRow(r.ctx, q, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	prov := exec(`INSERT INTO providers (name, url_enc, max_connections, enforce_limit) VALUES ($1, '', 2, true) RETURNING id`, fmt.Sprintf("p%d", stamp))
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM providers WHERE id = $1`, prov) })
	channel := func(name, url string, provider any) int64 {
		id := exec(`INSERT INTO streams (name, stream_slug, source_url, provider_id) VALUES ($1, $1, $2, $3) RETURNING id`, fmt.Sprintf("idle-%s-%d", name, stamp), url, provider)
		t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, id) })
		return id
	}
	good, backed, dead, direct := channel("good", src.URL, prov), channel("backed", gone.URL, nil), channel("dead", gone.URL, nil), channel("direct", src.URL, nil)
	exec(`INSERT INTO stream_sources (stream_id, source_url, sort_order) VALUES ($1, $2, 1) RETURNING id`, backed, src.URL)
	exec(`UPDATE streams SET engine_options = '{"direct_stream":true}' WHERE id = $1 RETURNING id`, direct)

	lb := r.addServer("idle")
	waitUntil(t, "the channels on the server", 15*time.Second, func() bool {
		n := 0
		for _, c := range lb.a.Status().Channels {
			if c.ID == chanID(good) || c.ID == chanID(backed) || c.ID == chanID(dead) || c.ID == chanID(direct) {
				n++
			}
		}
		return n == 4 && r.servers()[lb.id].Connected
	})
	waitUntil(t, "the provider's room", 10*time.Second, func() bool { n, ok := r.e.PoolRoom(prov, good); return ok && n == 2 })
	runs := func(id int64) bool {
		_, on := r.e.LiveChannels()[id]
		return on
	}

	if res, done := r.e.CheckIdle(r.ctx, good); !done || !res.OK || res.Source != 0 {
		t.Fatalf("good: %+v %v", res, done)
	}
	waitUntil(t, "the channel stopped after its check", 10*time.Second, func() bool { return !runs(good) })
	waitUntil(t, "its connection is free", 10*time.Second, func() bool { n, _ := r.e.PoolRoom(prov, good); return n == 2 })
	if res, done := r.e.CheckIdle(r.ctx, backed); !done || !res.OK || res.Source != 1 {
		t.Fatalf("backed: %+v %v", res, done)
	}
	if res, done := r.e.CheckIdle(r.ctx, dead); !done || res.OK || !strings.Contains(res.Error, "404") {
		t.Fatalf("dead: %+v %v", res, done)
	}
	if _, done := r.e.CheckIdle(r.ctx, direct); done {
		t.Fatal("a Direct Stream was checked")
	}
	time.Sleep(500 * time.Millisecond) // the reports after it
	if health.has(dead) || health.has(backed) {
		t.Fatal("a check's failure reached the stream health by itself")
	}

	// somebody watches it
	u := r.line("idleline", "idle-pass", 1)
	code, loc := r.panelPlay(u.Username, "idle-pass", good, "127.0.0.1")
	if code != http.StatusFound {
		t.Fatalf("panel: %d", code)
	}
	v := r.play(loc, false)
	v.playing(t)
	waitUntil(t, "the channel runs", 10*time.Second, func() bool { return runs(good) })
	if _, done := r.e.CheckIdle(r.ctx, good); done {
		t.Fatal("a running channel was checked")
	}
	if n, _ := r.e.PoolRoom(prov, good); n != 1 {
		t.Fatalf("room %d", n)
	}
	v.playing(t)
}

// TestPoolRoomOfAChannel: an account that cannot open the channel's address
// has no room for it.
func TestPoolRoomOfAChannel(t *testing.T) {
	for msg, want := range map[string]bool{"All connections of this channel's provider are in use. Try again later.": true,
		"no provider connection: the panel did not answer": true, "source: status 429 Too Many Requests": true,
		"source: status 404 Not Found": false, "dial tcp: connection refused": false} {
		if noVerdict(msg) != want {
			t.Errorf("%q: %v", msg, !want)
		}
	}
	e := &Engine{pools: map[int64]*provPool{7: {lineUser: "u", linePass: "p", accounts: []poolAccount{{max: 1}, {id: 5, user: "u2", pass: "p2", max: 3}}}},
		slots: map[slotKey]*poolSlot{}, chanSrc: map[string][]uplink.Source{
			chanID(1): {{URL: "http://tv.example.test/u/p/1", Provider: 7, Pool: true}}, chanID(2): {{URL: "http://tv.example.test/other/login/2", Provider: 7, Pool: true}}}}
	for ch, want := range map[int64]int{1: 4, 2: 1, 3: 0} {
		if n, ok := e.PoolRoom(7, ch); !ok || n != want {
			t.Errorf("channel %d: room %d %v, want %d", ch, n, ok, want)
		}
	}
	now := time.Now()
	e.idleChecks = map[string]time.Time{"c1": now.Add(time.Minute)}
	rep := uplink.Report{ChannelStates: []uplink.ChannelState{{ID: "c1"}, {ID: "c2"}}}
	if got := e.withoutChecks(rep, now).ChannelStates; len(got) != 1 || got[0].ID != "c2" || len(rep.ChannelStates) != 2 || rep.ChannelStates[0].ID != "c1" {
		t.Errorf("without checks: %+v, the report %+v", got, rep.ChannelStates)
	}
}
