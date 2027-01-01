package streamlink

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/picture"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// picEngine is an engine with live channels 1…n and servers that run some.
func picEngine(n int, runs map[uint32][]int64) *Engine {
	e := &Engine{servers: map[uint32]Server{}, live: map[uint32]*lbLive{}, chanInfo: map[string]liveChannel{}, confs: map[int64]chanConf{}}
	for i := int64(1); i <= int64(n); i++ {
		e.chanInfo[chanID(i)] = liveChannel{ID: i}
	}
	for id, chs := range runs {
		e.servers[id] = Server{ID: id, Status: StatusActive}
		l := &lbLive{connected: true, rep: uplink.Report{Pictures: true}}
		for _, ch := range chs {
			l.rep.ChannelStates = append(l.rep.ChannelStates, uplink.ChannelState{ID: chanID(ch), State: uplink.ChannelRunning})
		}
		e.live[id] = l
	}
	return e
}

// assign hands the lists out at now, with reports as fresh as that.
func (e *Engine) assignAt(now time.Time) map[uint32][]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, l := range e.live {
		l.repAt = now
	}
	return e.assignPictures(now)
}

func TestPictureServers(t *testing.T) {
	now := time.Now()
	e := picEngine(8, map[uint32][]int64{1: {1, 2, 3, 4, 5, 6, 7}, 2: {1, 2, 3, 4}, 3: {1}})
	e.confs[2] = chanConf{Thumbnail: 2}
	e.confs[3] = chanConf{Thumbnail: 3} // does not run it: another server that does
	e.chanInfo["c5"] = liveChannel{ID: 5, Adult: true}
	e.chanInfo["c6"] = liveChannel{ID: 6, Opts: store.ChannelOptions{DirectStream: true}}
	e.live[1].rep.ChannelStates[6].State = uplink.ChannelStarting // c7
	got := e.assignAt(now)
	// c2 is set to server 2; then each goes to the server with the fewest
	want := map[uint32][]string{1: {"c1", "c3"}, 2: {"c2", "c4"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lists %v, want %v", got, want)
	}
	if again := e.assignAt(now); !reflect.DeepEqual(again, want) {
		t.Fatalf("they moved: %v", again)
	}
	e.live[3].rep.ChannelStates = append(e.live[3].rep.ChannelStates, uplink.ChannelState{ID: "c3", State: uplink.ChannelRunning})
	e.live[2].rep.Pictures = false // FFmpeg is gone there
	got = e.assignAt(now)
	if want := map[uint32][]string{1: {"c1", "c2", "c4"}, 3: {"c3"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("lists %v, want %v", got, want)
	}
	e.live[1].connected = false
	if got := e.assignAt(now); !reflect.DeepEqual(got, map[uint32][]string{3: {"c1", "c3"}}) {
		t.Fatalf("server 1 is away: %v", got)
	}
	e.pics.off = true
	if got := e.assignAt(now); len(got) != 0 {
		t.Fatalf("live pictures are off: %v", got)
	}
}

func TestPictureStore(t *testing.T) {
	now := time.Now()
	e := picEngine(5, map[uint32][]int64{1: {1, 2, 3, 4}, 2: {1}})
	e.assignAt(now)
	pic := make([]byte, 1000)
	has := func(ids ...int64) {
		t.Helper()
		_, at := e.LivePictures()
		size := 0
		for _, s := range e.pics.shots {
			size += len(s.jpeg)
		}
		if size != e.pics.size {
			t.Fatalf("%d bytes counted, %d held", e.pics.size, size)
		}
		if len(at) != len(ids) {
			t.Fatalf("pictures of %v, want %v", at, ids)
		}
		for _, id := range ids {
			if _, _, ok := e.LivePicture(id); !ok || at[id].IsZero() {
				t.Fatalf("no picture of %d", id)
			}
		}
	}
	first, other := e.pics.assigned["c1"], uint32(3)-e.pics.assigned["c1"]
	for _, bad := range []struct {
		lb uint32
		ch string
	}{{other, "c1"}, {1, "c5"}, {1, "c99"}, {1, "x"}, {1, ""}, {9, "c2"}, {0, "c5"}, {2, "c2"}} {
		if e.onPicture(bad.lb, bad.ch, pic) {
			t.Errorf("taken: server %d, channel %q", bad.lb, bad.ch)
		}
	}
	has()
	if !e.onPicture(first, "c1", pic) || !e.onPicture(1, "c2", pic) || !e.onPicture(1, "c2", pic) {
		t.Fatal("refused")
	}
	has(1, 2)

	// the limit: the oldest goes
	e.pics.max = 2500
	e.pics.shots["c1"].at = now.Add(-time.Minute)
	if !e.onPicture(1, "c3", pic) {
		t.Fatal("refused")
	}
	has(2, 3)

	// switched to adult: gone at once, before the next list is made
	e.chanInfo["c2"] = liveChannel{ID: 2, Adult: true}
	has2, _, ok := e.LivePicture(2)
	if ok || has2 != nil || e.onPicture(1, "c2", pic) {
		t.Fatal("a picture of an adult channel")
	}
	e.assignAt(now)
	has(3)

	// stopped: it stays a while
	e.live[1].rep.ChannelStates = nil
	e.assignAt(now.Add(picAfterRun - time.Minute))
	has(3)
	e.assignAt(now.Add(picAfterRun + time.Minute))
	has()

	// deleted, and off
	e.live[1].rep.ChannelStates = []uplink.ChannelState{{ID: "c3", State: uplink.ChannelRunning}, {ID: "c4", State: uplink.ChannelRunning}}
	e.assignAt(now)
	e.onPicture(1, "c3", pic)
	e.onPicture(1, "c4", pic)
	has(3, 4)
	delete(e.chanInfo, "c3")
	e.assignAt(now)
	has(4)
	// it runs on without a new picture
	e.pics.shots["c4"].at = now.Add(-picMaxAge - time.Second)
	e.assignAt(now)
	has()
	e.onPicture(1, "c4", pic)
	e.pics.off = true
	if on, at := e.LivePictures(); on || len(at) != 0 {
		t.Fatal("still there after live pictures were turned off")
	}
	e.assignAt(now)
	e.pics.off = false
	has()
}

// TestLivePictures: a viewer's channel gets a picture, made by its thumbnail
// server from a real keyframe over the link, without a provider connection of
// its own; the server the viewer is not on is not started for it; the switch
// takes the picture away. Needs Postgres and FFmpeg.
func TestLivePictures(t *testing.T) {
	r := newRig(t)
	ff := ffxtest.Runner(t)
	path := t.TempDir() + "/in.ts"
	ffxtest.Source(t, ff, path, 40, 640, 360, "libx264", "aac", "-g", "25")
	media, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	prov := &countingProvider{h: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		const step = 50 * time.Millisecond
		part := len(media) / ts.PacketSize / int(40*time.Second/step) * ts.PacketSize
		for b := media; len(b) >= part; b = b[part:] {
			if _, err := w.Write(b[:part]); err != nil {
				return
			}
			_ = http.NewResponseController(w).Flush()
			select {
			case <-time.After(step):
			case <-q.Context().Done():
				return
			}
		}
		<-q.Context().Done()
	})}
	src := httptest.NewServer(prov)
	t.Cleanup(src.Close)
	slug := fmt.Sprintf("pictures-%d", time.Now().UnixNano()%1e9)
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`, slug, src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	a, b := r.addServer("one"), r.addServer("two")
	waitUntil(t, "two servers connected", 10*time.Second, func() bool { s := r.servers(); return s[a.id].Connected && s[b.id].Connected })
	// server two is the thumbnail server, and nobody watches there
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": a.id, "source": true}, {"id": b.id}}, "thumbnail_server": b.id})
	time.Sleep(time.Second)
	if n := prov.open.Load(); n != 0 {
		t.Fatalf("%d provider connections of a channel nobody watches", n)
	}
	r.line(slug, "pw", 3)
	var v *viewer
	waitUntil(t, "the viewer admitted", 10*time.Second, func() bool {
		code, u := r.panelPlay(slug, "pw", ch, "127.0.0.1")
		if code != http.StatusFound {
			return false
		}
		v = r.play(u, false)
		return true
	})
	waitUntil(t, "a picture", 20*time.Second, func() bool { _, _, ok := r.e.LivePicture(ch); return ok })
	jpg, at, _ := r.e.LivePicture(ch)
	if err := picture.Check(jpg); err != nil || time.Since(at) > time.Minute {
		t.Fatalf("%v, %v", err, at)
	}
	if c, err := jpeg.DecodeConfig(bytes.NewReader(jpg)); err != nil || c.Width != picture.Width || c.Height != picture.Height {
		t.Fatalf("%+v %v", c, err)
	}
	if n := prov.open.Load(); n != 1 {
		t.Fatalf("%d provider connections, want the viewer's", n)
	}
	// made where the channel runs: by the viewer's server, or by both's
	// source when that is the thumbnail server
	if p, _ := r.plan(ch); p.Roles.Thumbnail != v.lb.id && p.Roles.Thumbnail != b.id {
		t.Errorf("made by %d, the viewer is on %d", p.Roles.Thumbnail, v.lb.id)
	}
	v.playing(t)

	var out Settings
	if c := r.call("PUT", "/api/admin/engine/settings", map[string]any{"live_pictures": false}, &out); c != http.StatusOK || out.LivePictures {
		t.Fatalf("settings: %d %+v", c, out)
	}
	if on, at := r.e.LivePictures(); on || len(at) != 0 {
		t.Fatal("still a picture after the switch")
	}
	waitUntil(t, "no server is asked any more", 10*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		return len(r.e.pics.assigned) == 0 && len(r.e.pics.shots) == 0 && r.e.live[a.id].picHash == [32]byte{} && r.e.live[b.id].picHash == [32]byte{}
	})
	if c := r.call("PUT", "/api/admin/engine/settings", map[string]any{"live_pictures": true}, &out); c != http.StatusOK || !out.LivePictures {
		t.Fatalf("settings: %d %+v", c, out)
	}
	waitUntil(t, "a picture again", 20*time.Second, func() bool { _, _, ok := r.e.LivePicture(ch); return ok })
}
