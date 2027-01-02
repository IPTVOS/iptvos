package agent

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

func TestMain(m *testing.M) {
	tstest.Encoder()
	os.Exit(m.Run())
}

// testEncoder is a program line that stands for an FFmpeg that makes H.264 of
// any picture.
func testEncoder(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return tstest.EncoderEnv + "=0 exec '" + self + "'"
}

func hevcGen() *tstest.Gen { return &tstest.Gen{FPS: 100, ADTS: true, VideoType: 0x24} }

// The channel's start with a conversion that hangs, dies or has no room: the
// master and every list it names are there at once, whatever the codec is.
func TestQualitiesDelayNoStart(t *testing.T) {
	for _, program := range []string{"exec sleep 1000", "exit 1"} {
		for codec, gen := range map[string]func() *tstest.Gen{"h264": func() *tstest.Gen { return &tstest.Gen{FPS: 100, ADTS: true} }, "hevc": hevcGen} {
			a, srv := ladderAgentOf(t, gen(), program, channel.Options{Qualities: []string{"720p", "480p"}})
			for _, h := range [][]string{{"User-Agent", "Lavf/61.7.100"}, {"User-Agent", "SomeBox/1.0", "Icy-MetaData", "1"}} {
				if _, b := get(t, http.DefaultClient, srv.URL+"/live/demo.m3u8", h...); !plainMaster.Match(b) || a.hls.running("demo").current() != nil {
					t.Error("a player that stays with one picture starts the qualities")
				}
			}
			for range 5 {
				began := time.Now()
				_, b := get(t, http.DefaultClient, srv.URL+"/live/demo.m3u8")
				list, _, _ := uris(b)
				if codec == "hevc" && !plainMaster.Match(b) {
					t.Errorf("hevc: the first list is not the one without qualities\n%s", b)
				}
				for _, u := range append(list, "demo/480p.m3u8?s=0123456789abcdef") {
					r, _ := get(t, http.DefaultClient, srv.URL+"/live/"+u)
					if r.StatusCode != http.StatusOK && (codec == "h264" || strings.Contains(u, "index")) {
						t.Errorf("%s: %s: %d", codec, u, r.StatusCode)
					}
				}
				if d := time.Since(began); d > 500*time.Millisecond {
					t.Errorf("%s, %q: the lists took %s", codec, program, d)
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
	}
}

// A channel in HEVC: the qualities are in the list once a player can begin
// with them, and when they go their viewers are sent to the channel itself.
func TestQualitiesOfAnHEVCChannel(t *testing.T) {
	a, srv := ladderAgentOf(t, hevcGen(), testEncoder(t), channel.Options{Qualities: []string{"480p"}})
	if _, b := get(t, http.DefaultClient, srv.URL+"/live/demo.m3u8"); !plainMaster.Match(b) {
		t.Errorf("the first list\n%s", b)
	}
	var list []string
	waitUntil(t, "the quality in the list", 15*time.Second, func() bool {
		_, b := get(t, http.DefaultClient, srv.URL+"/live/demo.m3u8")
		list, _, _ = uris(b)
		return len(list) == 2
	})
	base := srv.URL + "/live/demo.m3u8"
	own, media := resolve(t, base, list[0]), resolve(t, base, list[1])
	r, b := get(t, http.DefaultClient, media)
	segs, _, _ := uris(b)
	if r.StatusCode != http.StatusOK || len(segs) < 2 {
		t.Fatalf("its list: %d\n%s", r.StatusCode, b)
	}

	cfg := a.tab().configs["demo"]
	cfg.Qualities = nil
	a.ApplyChannels([]channel.Config{cfg})
	a.tendLadders(time.Now())
	if r, b := get(t, http.DefaultClient, media); r.StatusCode != http.StatusNotFound {
		t.Errorf("switched off, its list: %d\n%s", r.StatusCode, b)
	}
	// a segment of the channel under the quality's name would be in the wrong codec
	_, b = get(t, http.DefaultClient, own)
	now, _, _ := uris(b)
	if c := status(t, resolve(t, media, "480p-"+now[len(now)-1])); c != http.StatusNotFound {
		t.Errorf("switched off, a segment of it: %d", c)
	}
	if c := status(t, resolve(t, own, now[len(now)-1])); c != http.StatusOK {
		t.Errorf("the channel's own: %d", c)
	}
}

// No quality runs any more: a player that can is sent to the channel, which
// its list names with the right bit rate; any other one plays on.
func TestQualitiesGoneForLong(t *testing.T) {
	was := bridgeFor
	t.Cleanup(func() { bridgeFor = was })
	bridgeFor = 1500 * time.Millisecond
	_, srv := ladderAgent(t, "exit 1", channel.Options{Qualities: []string{"480p"}})
	_, b := get(t, http.DefaultClient, srv.URL+"/live/demo.m3u8")
	list, _, _ := uris(b)
	if len(list) != 2 {
		t.Fatalf("master\n%s", b)
	}
	media := resolve(t, srv.URL+"/live/demo.m3u8", list[1])
	code := func(ua string) int {
		r, _ := get(t, http.DefaultClient, media, "User-Agent", ua)
		return r.StatusCode
	}
	const browser = "Mozilla/5.0 (X11; Linux x86_64) Chrome/140"
	if c := code(browser); c != http.StatusOK {
		t.Errorf("at once: %d", c)
	}
	waitUntil(t, "the browser is sent to the channel", 5*time.Second, func() bool { return code(browser) == http.StatusNotFound })
	if c := code("SomeBox/1.0"); c != http.StatusOK {
		t.Errorf("a player nobody knows: %d", c)
	}
}

// Two servers, the second one reads the first: each makes the qualities for
// its own viewers, the provider is read once, and a viewer of a quality at the
// second one goes on when the first one is gone.
func TestQualitiesOverARelay(t *testing.T) {
	prov := &countingProvider{h: tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond)}
	src := httptest.NewServer(prov)
	t.Cleanup(src.Close)
	ca, err := uplink.NewCA("test link CA")
	if err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(f, []byte("#!/bin/sh\n"+testEncoder(t)+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	start := func(id uint32) *testLB {
		l := startLB(t, ca, id, src.URL)
		l.a.ff.FFmpeg, l.a.ff.Dir, l.a.ff.RlimitAS = f, t.TempDir(), 0
		l.a.hls.dir, l.a.HLSOptions.MinSegment = t.TempDir(), 250*time.Millisecond
		l.a.mainUp = func() bool { return true }
		cfg := l.a.tab().configs["ch"]
		cfg.Qualities = []string{"480p"}
		l.a.ApplyChannels([]channel.Config{cfg})
		return l
	}
	a, b := start(1), start(2)
	a.a.AssignSeed("ch")
	b.a.ApplyRoutes([]uplink.Route{{Channel: "ch", Role: uplink.RoleRelay, ParentLB: 1, ParentAddr: a.up().Addr, Fallback: true}})
	media := func(l *testLB) string {
		_, body := get(t, http.DefaultClient, l.view.URL+"/live/ch.m3u8")
		list, _, _ := uris(body)
		if len(list) != 2 {
			t.Fatalf("lb %d: master\n%s", l.id, body)
		}
		return resolve(t, l.view.URL+"/live/ch.m3u8", list[1])
	}
	mb, ma := media(b), media(a)
	runs := func(l *testLB, m string) func() bool {
		return func() bool {
			get(t, http.DefaultClient, m)
			s := l.a.hls.running("ch").current().States()
			return len(s) == 1 && s[0].On && s[0].Measured
		}
	}
	waitUntil(t, "the relay's own quality", 15*time.Second, runs(b, mb))
	waitUntil(t, "the source server's own quality", 15*time.Second, runs(a, ma))
	if n := prov.total.Load(); n != 1 {
		t.Errorf("%d connections to the provider", n)
	}
	_, body := get(t, http.DefaultClient, mb)
	_, was, _ := uris(body)
	a.kill()
	waitUntil(t, "the relay's viewer plays on", 20*time.Second, func() bool {
		r, body := get(t, http.DefaultClient, mb)
		segs, seq, _ := uris(body)
		if r.StatusCode != http.StatusOK || seq < was || len(segs) == 0 {
			t.Fatalf("its list: %d, from %d to %d\n%s", r.StatusCode, was, seq, body)
		}
		return b.a.RelayStatus()["ch"].Fallback && seq > was+12 && runs(b, mb)()
	})
}
