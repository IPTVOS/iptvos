package agent

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// eachPicture reads MPEG-TS from r and hands every picture's DTS to each; it
// ends when each returns false or the stream does.
func eachPicture(r io.Reader, each func(dts int64) bool) {
	pkt := make([]byte, ts.PacketSize)
	for {
		if _, err := io.ReadFull(r, pkt); err != nil {
			return
		}
		if ts.PID(pkt) == norm.OutFirstPID && ts.PUSI(pkt) {
			if _, dts, ok := ts.PESTimes(pkt); ok && !each(dts) {
				return
			}
		}
	}
}

// startRig keeps channels running with one viewer each, which knows the
// newest picture: the live edge a new viewer's first picture is compared to.
type startRig struct {
	t    *testing.T
	base string
	live map[string]*atomic.Int64
	held []io.Closer
}

func (g *startRig) close() {
	for _, c := range g.held {
		c.Close()
	}
}

func (g *startRig) hold(id string) {
	resp, err := http.Get(g.base + "/live/" + id + ".ts")
	if err != nil || resp.StatusCode != http.StatusOK {
		g.t.Fatalf("%s: %v", id, err)
	}
	g.held = append(g.held, resp.Body)
	e := new(atomic.Int64)
	g.live[id] = e
	go eachPicture(resp.Body, func(dts int64) bool { e.Store(dts); return true })
}

// behind opens u and tells how far behind the live edge its first picture
// is. The edge is read before the request, so a slow machine makes the
// answer smaller, never larger.
func (g *startRig) behind(id, query, userAgent string) time.Duration {
	g.t.Helper()
	edge := g.live[id].Load()
	req, _ := http.NewRequest(http.MethodGet, g.base+"/live/"+id+".ts"+query, nil)
	req.Header.Set("User-Agent", userAgent)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		g.t.Fatalf("%s: %v", id, err)
	}
	defer resp.Body.Close()
	first := int64(-1)
	eachPicture(resp.Body, func(dts int64) bool { first = dts; return false })
	if first < 0 {
		g.t.Fatalf("%s: no picture", id)
	}
	return time.Duration(ts.Diff(edge, first)) * time.Second / ts.ClockHz
}

// The start buffer: a new player of a running channel gets the seconds at
// once; a line that passes the channel on, VLC on Automatic and a channel with
// the setting off begin as before, FFmpeg's reader gets more. A change of
// the setting reaches the running channel without a restart.
func TestStartBuffer(t *testing.T) {
	srcs := map[string]string{}
	conf := func(id string, sb int) channel.Config {
		if srcs[id] == "" {
			src := httptest.NewServer(tstest.Serve(&tstest.Gen{GOP: 12}, -1, 40*time.Millisecond))
			t.Cleanup(src.Close)
			srcs[id] = src.URL
		}
		return channel.Config{ID: id, Sources: []source.Spec{{URL: srcs[id]}}, Options: channel.Options{StartBuffer: sb}}
	}
	a := New(Config{BufferBudgetMB: 512, HLS: HLSConfig{Dir: t.TempDir()},
		Channels: []channel.Config{conf("fixed", 2), conf("auto", channel.StartAuto), conf("off", 0), conf("hls", 8)}}, channel.Timing{}, nil)
	defer a.Close()
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()

	g := &startRig{t: t, base: srv.URL, live: map[string]*atomic.Int64{}}
	defer g.close()
	// a cold channel gives its first keyframe as fast as ever: long before
	// the 8 s of its start buffer could be there
	start := time.Now()
	for _, id := range []string{"hls", "fixed", "auto", "off"} {
		g.hold(id)
	}
	for g.live["hls"].Load() == 0 {
		if time.Since(start) > 3*time.Second {
			t.Fatal("a cold channel with a start buffer of 8 s had no picture after 3 s")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(6 * time.Second) // the buffers fill

	// the source has a keyframe every 0.48 s: as before a viewer begins 0.48
	// to 0.96 s back, with 2 s 2 to 2.48 s, with Automatic 3 to 3.48 s,
	// FFmpeg's reader 5 to 5.48 s
	const player, much, little, most = "SomePlayer/1.0", 1700 * time.Millisecond, 1400 * time.Millisecond, 4 * time.Second
	for _, c := range []struct {
		what, id, query, ua string
		from, to            time.Duration
	}{
		{"a player, 2 s", "fixed", "", player, much, most},
		{"a player, automatic", "auto", "", player, much, most},
		{"a player, off", "off", "", player, 0, little},
		{"a line that passes the channel on", "fixed", "?edge=1", player, 0, little},
		{"VLC, automatic", "auto", "", "VLC/3.0.20 LibVLC/3.0.20", 0, little},
		{"FFmpeg, automatic", "auto", "", "Lavf/60.16.100", 4600 * time.Millisecond, 6 * time.Second},
		{"VLC, 2 s: a number is for everybody", "fixed", "", "VLC/3.0.20 LibVLC/3.0.20", much, most},
	} {
		d := g.behind(c.id, c.query, c.ua)
		if d < c.from || d > c.to {
			t.Errorf("%s: begins %v behind live", c.what, d)
		}
	}
	// twice in a row: the second start is not further behind than the first
	if first, second := g.behind("fixed", "", player), g.behind("fixed", "", player); second > first+500*time.Millisecond {
		t.Errorf("a second start begins %v behind live, the first %v", second, first)
	}

	// a new HLS output of the running channel has whole segments at once (the
	// buffer holds all since the start: enough for two also where a busy
	// computer makes the test source slower than real time)
	resp, err := http.Get(srv.URL + "/live/hls/index.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	pl, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if n := strings.Count(string(pl), "#EXTINF"); resp.StatusCode != http.StatusOK || n < 2 {
		t.Errorf("the first playlist: status %d, %d segments\n%s", resp.StatusCode, n, pl)
	}

	// switched off while it runs: the same channel, the next viewer as before
	a.mu.Lock()
	was := a.running["fixed"]
	a.mu.Unlock()
	a.ApplyChannels([]channel.Config{conf("fixed", 0), conf("auto", channel.StartAuto), conf("off", 0), conf("hls", 8)})
	a.mu.Lock()
	is := a.running["fixed"]
	a.mu.Unlock()
	if is != was || was == nil {
		t.Fatal("a change of the start buffer restarted the channel")
	}
	if d := g.behind("fixed", "", player); d > little {
		t.Errorf("after switching it off: begins %v behind live", d)
	}
}

func TestAutoStart(t *testing.T) {
	for ua, want := range map[string]time.Duration{
		"VLC/3.0.20 LibVLC/3.0.20": 0, "Lavf/60.16.100": channel.LongStartBuffer, "libmpv": channel.LongStartBuffer, "mpv 0.37": channel.LongStartBuffer,
		"": channel.AutoStartBuffer, "Mozilla/5.0 (Linux; Android 13) ExoPlayerLib/2.19": channel.AutoStartBuffer, "AppleCoreMedia/1.0.0": channel.AutoStartBuffer, "SomeBox 2.20": channel.AutoStartBuffer,
	} {
		if d := autoStart(ua); d != want {
			t.Errorf("%q: %v, want %v", ua, d, want)
		}
	}
}

func TestStartBufferIsNoOtherStream(t *testing.T) {
	x := channel.Config{ID: "c", Sources: []source.Spec{{URL: "http://127.0.0.1/a"}}, Options: channel.Options{RestartOnEdit: true}}
	y := x
	y.StartBuffer = 5
	if !sameStream(x, y) {
		t.Error("another start buffer counts as another stream: Restart on Edit would cut the viewers")
	}
}

// A viewer that takes nothing is still ended by the write timeout, now that
// the deadline is renewed once a second and not with every write.
func TestViewerThatTakesNothingEnds(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{KeySize: 400_000, FrameSize: 200_000}, -1, 40*time.Millisecond))
	defer src.Close()
	a := New(Config{BufferBudgetMB: 512, Channels: []channel.Config{{ID: "demo", Sources: []source.Spec{{URL: src.URL}}}}}, channel.Timing{}, nil)
	defer a.Close()
	a.WriteTimeout = time.Second
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()

	conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.(*net.TCPConn).SetReadBuffer(8 << 10)
	if _, err := io.WriteString(conn, "GET /live/demo.ts HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	seen := false
	for start := time.Now(); ; time.Sleep(50 * time.Millisecond) {
		n := a.viewers.Load()
		seen = seen || n == 1
		if seen && n == 0 {
			break
		}
		if time.Since(start) > 30*time.Second {
			t.Fatalf("the viewer that reads nothing is still there (viewers %d, seen %v)", n, seen)
		}
	}
}
