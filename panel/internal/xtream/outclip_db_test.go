package xtream

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// outTestEngine: every channel's sources fail (out), or no server takes a
// viewer (full).
type outTestEngine struct {
	catchupEngine
	out, full bool
}

func (e outTestEngine) ChannelOut(int64) bool { return e.out }

func (e outTestEngine) PlayURL(ctx context.Context, line int64, maxConn int, ip string, ch int64, hls bool) (string, bool, error) {
	if e.full {
		return "", false, errors.New("no server")
	}
	return e.catchupEngine.PlayURL(ctx, line, maxConn, ip, ch, hls)
}

// A channel that does not play shows the offline video, the maintenance one
// while a window of the channels runs; a restream line gets the error.
func TestOutClip(t *testing.T) {
	p := newPlayerPanel(t)
	ctx := context.Background()
	id := p.channel("out", 0, false)
	u := p.line("line", "pw", id)
	get := func() string {
		t.Helper()
		p.h.maint.at = time.Time{}
		w := p.do("GET", fmt.Sprintf("/live/%s/pw/%d.m3u8", u.Username, id), nil)
		return fmt.Sprintf("%d %s", w.Code, w.Header().Get("X-Status-Clip"))
	}
	want := func(name, answer string) {
		t.Helper()
		if got := get(); got != answer {
			t.Errorf("%s: %q, want %q", name, got, answer)
		}
	}
	p.h.SetStreamEngine(outTestEngine{})
	want("plays", "302 ")
	p.h.SetStreamEngine(outTestEngine{full: true})
	want("no server", "200 offline")
	p.h.SetStreamEngine(outTestEngine{out: true})
	want("sources fail", "200 offline")

	window := func(state string, components ...string) int64 {
		return p.insert(`INSERT INTO status_maintenance (title, components, starts_at, ends_at, state)
			VALUES ('Work', $1, now() - interval '1 minute', now() + interval '1 hour', $2)`, append([]string{}, components...), state)
	}
	t.Cleanup(func() { _, _ = p.pool.Exec(ctx, `DELETE FROM status_maintenance WHERE title = 'Work'`) })
	window("running", "shop", "vod")
	window("scheduled")
	want("maintenance of something else", "200 offline")
	w := window("running", "server:3")
	want("maintenance", "200 maintenance")
	p.h.SetStreamEngine(outTestEngine{})
	want("plays during maintenance", "302 ")
	p.h.SetStreamEngine(outTestEngine{out: true})
	if _, err := p.pool.Exec(ctx, `UPDATE status_maintenance SET state = 'done' WHERE id = $1`, w); err != nil {
		t.Fatal(err)
	}
	want("maintenance over", "200 offline")

	// stopped from the panel: the web player is told, at once, a box sees the
	// offline video; started again it plays at once
	p.h.SetStreamEngine(outTestEngine{})
	want("before it is stopped", "302 ")
	if _, err := p.st.SetRunMode(ctx, []int64{id}, store.RunStopped, nil, 0); err != nil {
		t.Fatal(err)
	}
	want("stopped", "200 offline")
	if w := p.do("GET", fmt.Sprintf("/live/%s/pw/%d.m3u8?player=web", u.Username, id), nil); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "This channel is stopped.") {
		t.Errorf("the web player of a stopped channel: %d %s", w.Code, w.Body)
	}
	box, _ := http.NewRequest("GET", "http://panel.example/portal.php", nil)
	box.RemoteAddr = "192.0.2.1:1"
	if got := p.h.directLiveLink(box, u, id); got != "" {
		t.Errorf("a box goes to %q for a stopped channel", got)
	}
	if _, err := p.st.SetStreamStopped(ctx, []int64{id}, 0, false); err != nil {
		t.Fatal(err)
	}
	want("started again", "302 ")
	if got := p.h.directLiveLink(box, u, id); got == "" {
		t.Error("a box gets no stream server for a channel that was started again")
	}
	p.h.SetStreamEngine(outTestEngine{out: true})

	r, _ := http.NewRequest("GET", "http://panel.example/portal.php", nil)
	r.RemoteAddr = "192.0.2.1:1"
	if got := p.h.engine2Link(r, u, &store.Stream{ID: id, StreamType: "live"}); got != "" {
		t.Errorf("a box goes to %q", got)
	}
	u = p.line("line", "pw", id) // a new one: the other is cached
	if _, err := p.pool.Exec(ctx, `UPDATE users SET kind = 'restream' WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	p.h.SetStreamEngine(outTestEngine{full: true})
	want("restream line", "503 ")
}
