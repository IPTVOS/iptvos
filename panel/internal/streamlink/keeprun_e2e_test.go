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

// TestKeepRunningOnAServer: a channel with "Keep running" starts on its
// server without a viewer and is not checked like one nobody watches; when a
// viewer of another channel needs the provider's only connection, it gives it
// away and is not started again while the viewer has it; Stop ends it.
func TestKeepRunningOnAServer(t *testing.T) {
	r := newRig(t)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	stamp := time.Now().UnixNano() % 1e9
	exec := func(q string, args ...any) (id int64) {
		t.Helper()
		if err := r.st.Pool().QueryRow(r.ctx, q, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	prov := exec(`INSERT INTO providers (name, url_enc, max_connections, enforce_limit) VALUES ($1, '', 1, true) RETURNING id`, fmt.Sprintf("k%d", stamp))
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM providers WHERE id = $1`, prov) })
	channel := func(name, options string) int64 {
		id := exec(`INSERT INTO streams (name, stream_slug, source_url, provider_id, engine_options) VALUES ($1, $1, $2, $3, $4) RETURNING id`,
			fmt.Sprintf("keep-%s-%d", name, stamp), src.URL+"/"+name, prov, options)
		t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, id) })
		return id
	}
	kept, other := channel("kept", `{"keep_running":true}`), channel("other", `{}`)
	// a provider with a limit the panel does not hand out: its channel is not kept running
	loose := exec(`INSERT INTO providers (name, url_enc, max_connections, enforce_limit) VALUES ($1, '', 3, false) RETURNING id`, fmt.Sprintf("kl%d", stamp))
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM providers WHERE id = $1`, loose) })
	notKept := exec(`INSERT INTO streams (name, stream_slug, source_url, provider_id, engine_options) VALUES ($1, $1, $2, $3, '{"keep_running":true}') RETURNING id`,
		fmt.Sprintf("keep-loose-%d", stamp), src.URL+"/loose", loose)
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, notKept) })
	lb := r.addServer("keep")
	runs := func(id int64) bool { return r.e.LiveChannels()[id].Online }
	waitUntil(t, "the kept channel runs without a viewer", 20*time.Second, func() bool { return runs(kept) })
	if !r.e.KeptRunning()[kept] || r.e.KeptRunning()[other] || r.e.KeptRunning()[notKept] || runs(notKept) {
		t.Fatalf("kept running: %v (the channel of a provider whose limit is not handed out: %d, runs %v)", r.e.KeptRunning(), notKept, runs(notKept))
	}
	if c := lb.a.Status(); c.Viewers != 0 {
		t.Fatalf("viewers: %d", c.Viewers)
	}
	if _, done := r.e.CheckIdle(r.ctx, kept); done {
		t.Fatal("a channel that is kept running was checked like one nobody watches")
	}
	waitUntil(t, "it has the provider's connection", 10*time.Second, func() bool { n, ok := r.e.PoolRoom(prov, other); return ok && n == 0 })

	// a viewer's channel comes first
	u := r.line("keepline", "keep-pass", 1)
	code, loc := r.panelPlay(u.Username, "keep-pass", other, "127.0.0.1")
	if code != http.StatusFound {
		t.Fatalf("the viewer of another channel of the provider: %d", code)
	}
	v := r.play(loc, false)
	v.playing(t)
	waitUntil(t, "the kept channel gave its connection away", 10*time.Second, func() bool { return !runs(kept) && runs(other) })
	waitUntil(t, "it is not started while the viewer has the connection", 10*time.Second, func() bool { return !r.e.KeptRunning()[kept] })
	v.playing(t)

	// Stop ends the keeping too
	if _, err := r.st.SetStreamStopped(r.ctx, []int64{kept}, 0, true); err != nil {
		t.Fatal(err)
	}
	r.e.Replan(r.ctx)
	waitUntil(t, "a stopped channel is not on the server", 15*time.Second, func() bool {
		for _, c := range lb.a.Status().Channels {
			if c.ID == chanID(kept) {
				return false
			}
		}
		return true
	})
}
