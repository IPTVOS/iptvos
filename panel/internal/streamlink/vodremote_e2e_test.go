package streamlink

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
)

// TestRemoteTitlesPlayFromTheirServers: a movie of a playlist plays from the
// stream server it is assigned to, with ranges, the limit of the line counted
// over the servers and the panel, and its session on the admin's list as an
// ordinary viewer. Without a server, or with none that can take it, the
// panel passes it on (found is false).
func TestRemoteTitlesPlayFromTheirServers(t *testing.T) {
	r := newRig(t)
	film := filmBytes(23)
	var agentSaw atomic.Value
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		agentSaw.Store(req.UserAgent())
		w.Header().Set("Content-Type", "application/x-matroska")
		http.ServeContent(w, req, "", time.Unix(1, 0), bytes.NewReader(film))
	}))
	t.Cleanup(src.Close)
	a, b := r.addServer("films-a"), r.addServer("films-b")
	var servers atomic.Value
	servers.Store([]int{0})
	r.e.SetRemoteTitles(func(_ context.Context, item, episode int64) (RemoteTitle, error) {
		if item != 7 && episode != 9 {
			return RemoteTitle{}, ErrNoRemote
		}
		id := int64(7)
		if episode == 9 {
			id = 70 // its series
		}
		return RemoteTitle{ItemID: id, Servers: servers.Load().([]int), Container: "mkv", Source: func(context.Context) (vodremote.Source, error) {
			return vodremote.Source{URL: src.URL + "/user/pass/7.mkv", UserAgent: "Box/2", Private: true}, nil
		}}, nil
	})
	var onPanel atomic.Int32
	r.e.SetPanelConnections(func(context.Context, int64, string) int { return int(onPanel.Load()) })

	one, two, three := r.line("films1", "pw", 1).ID, r.line("films2", "pw", 1).ID, r.line("films3", "pw", 0).ID
	if err := r.e.refresh(r.ctx); err != nil {
		t.Fatal(err)
	}
	play := func(line int64, max int, ip string, item, episode int64) (string, bool, bool, error) {
		return r.e.VODPlayURL(r.ctx, line, max, ip, item, episode, false)
	}
	if _, _, found, _ := play(one, 1, "127.0.0.1", 7, 0); found {
		t.Fatal("a title of the panel went to a server")
	}
	servers.Store([]int{int(b.id)})
	waitUntil(t, "the server takes viewers", 10*time.Second, func() bool {
		_, _, found, err := play(three, 0, "127.0.0.9", 7, 0)
		return found && err == nil
	})
	u, limited, found, err := play(one, 1, "127.0.0.1", 7, 0)
	if err != nil || limited || !found || !strings.HasPrefix(u, "http://"+b.v4+"/vod/remote/100000007.mkv?t=") || strings.Contains(u, "pass") {
		t.Fatalf("%q %v %v %v", u, limited, found, err)
	}
	get := func(u, rng string) (*http.Response, []byte) {
		req, _ := http.NewRequest("GET", u, nil)
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp, body
	}
	resp, body := get(u, "bytes=1000-1999")
	if resp.StatusCode != 206 || !bytes.Equal(body, film[1000:2000]) || agentSaw.Load() != "Box/2" {
		t.Fatalf("%d, %d bytes, source saw %v", resp.StatusCode, len(body), agentSaw.Load())
	}
	sess := resp.Request.URL.String()
	if _, body = get(sess, ""); !bytes.Equal(body, film) {
		t.Fatalf("the whole film: %d bytes", len(body))
	}
	waitUntil(t, "a viewer of the film", 5*time.Second, func() bool {
		for _, s := range r.e.Sessions() {
			if s.Line == one && s.ItemID == 7 && s.Server == b.id && s.Bytes > int64(len(film)) {
				return true
			}
		}
		return false
	})
	// the line's only connection is in use: another device is refused, the
	// viewer's own reconnect is not
	if _, limited, _, _ := play(one, 1, "127.0.0.2", 7, 0); !limited {
		t.Fatal("a second device")
	}
	if _, limited, found, err := play(one, 1, "127.0.0.1", 7, 0); limited || !found || err != nil {
		t.Fatal("the viewer's own reconnect", limited, found, err)
	}
	if n := r.e.LineConnectionsElsewhere(one, "127.0.0.2"); n != 1 {
		t.Fatalf("seen from the panel: %d", n)
	}
	// the film is over: the viewer's next one starts at once on a line with
	// one connection, and the last one is closed
	servers.Store([]int{int(b.id)})
	next, limited, found, err := play(one, 1, "127.0.0.1", 0, 9)
	if limited || !found || err != nil {
		t.Fatal("the next film", limited, found, err)
	}
	if resp, _ := get(next, "bytes=0-9"); resp.StatusCode != 206 {
		t.Fatalf("the next film: %d", resp.StatusCode)
	}
	waitUntil(t, "the last film is closed", 5*time.Second, func() bool { resp, _ := get(sess, "bytes=0-9"); return resp.StatusCode == 403 })
	// and back, for the rest of the test
	u, limited, found, err = play(one, 1, "127.0.0.1", 7, 0)
	if limited || !found || err != nil {
		t.Fatal("back to the first film", limited, found, err)
	}
	resp, _ = get(u, "bytes=0-9")
	sess = resp.Request.URL.String()
	waitUntil(t, "the film in the report", 5*time.Second, func() bool { return r.e.LineConnectionsElsewhere(one, "127.0.0.2") == 1 })
	// a title the panel passes on counts as well
	onPanel.Store(1)
	if _, limited, _, _ := play(two, 1, "127.0.0.1", 7, 0); !limited {
		t.Fatal("the panel's own connection is not counted")
	}
	if _, limited, _ := r.e.TimeshiftURL(r.ctx, two, 1, "127.0.0.1", 1, time.Now().Add(-time.Hour), 30, false); !limited {
		t.Fatal("the panel's own connection is not counted for catch-up")
	}
	onPanel.Store(0)

	// an episode: its series on the list
	servers.Store([]int{0, int(a.id)})
	u, _, _, err = play(three, 0, "127.0.0.1", 0, 9)
	if err != nil || !strings.HasPrefix(u, "http://"+a.v4+"/vod/remote/200000009.mkv?t=") {
		t.Fatalf("%q %v", u, err)
	}
	get(u, "bytes=0-9")
	waitUntil(t, "the episode's series", 5*time.Second, func() bool {
		for _, s := range r.e.Sessions() {
			if s.EpisodeID == 9 && s.ItemID == 70 {
				return true
			}
		}
		return false
	})
	// a kick ends it for good
	for _, s := range r.e.Sessions() {
		if s.Line == one {
			if err := r.e.Kick(s.Server, s.Session); err != nil {
				t.Fatal(err)
			}
		}
	}
	waitUntil(t, "kicked", 5*time.Second, func() bool { resp, _ := get(sess, "bytes=0-9"); return resp.StatusCode == 403 })

	// a token for one title does not open another one
	bad, _ := url.Parse(u)
	bad.Path = "/vod/remote/100000007.mkv"
	if resp, _ := get(bad.String(), ""); resp.StatusCode != 403 {
		t.Fatalf("another title: %d", resp.StatusCode)
	}
	// its server is away: the panel
	a.stop()
	waitUntil(t, "the panel takes over", 15*time.Second, func() bool { _, _, found, _ := play(three, 0, "127.0.0.1", 0, 9); return !found })
	if _, err := r.e.remoteTitles(r.ctx, 1, 0); !errors.Is(err, ErrNoRemote) {
		t.Fatal(err)
	}
}
