package agent

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// A channel is too slow while one of its sessions is: the end of the one
// beside it does not take that back.
func TestTranscodeSlowCounts(t *testing.T) {
	var c counts
	c.add("a", 1)
	c.add("a", 1)
	c.add("a", -1)
	if !c.has("a") || c.has("b") {
		t.Error("one session is still slow")
	}
	if c.add("a", -1); c.has("a") {
		t.Error("none is slow")
	}
}

// TestOwnProfiles: Main's own profiles convert the channels that name them;
// the report says how; a profile that changes makes only its channels read
// their sources again, one after another, and their viewers stay.
func TestOwnProfiles(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	ffmpeg := filepath.Join(t.TempDir(), "ffmpeg")
	// a stand-in: it notes the bit rate it was started with and passes its input on
	script := "#!/bin/sh\ncase \" $* \" in *\" -encoders \"*) exit 0 ;; esac\nprev=\nfor a in \"$@\"; do [ \"$prev\" = -maxrate ] && echo \"$a\" >>" + log + "; prev=$a; done\nexec cat\n"
	if err := os.WriteFile(ffmpeg, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close) // after the agent's end: it reads it
	m := newTestMain(t)
	r := newLBRig(t, m, 9, uplink.Policy{}, func(a *Agent) {
		a.ff.FFmpeg = ffmpeg
		a.ff.Dir = t.TempDir()
		a.profileGap = 700 * time.Millisecond
	})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	chans := []uplink.Channel{
		{ID: "c1", Num: 201, Transcode: "p1", Sources: []uplink.Source{{URL: src.URL}}},
		{ID: "c2", Num: 202, Transcode: "p1", Sources: []uplink.Source{{URL: src.URL}}},
		{ID: "c3", Num: 203, Transcode: "p2", Sources: []uplink.Source{{URL: src.URL}}},
		{ID: "c4", Num: 204, Transcode: "bad", Sources: []uplink.Source{{URL: src.URL}}},
	}
	send := func(p1 int) {
		t.Helper()
		if !m.hub.Send(9, uplink.Message{Type: uplink.MsgChannels, Channels: chans, Transcoding: &uplink.Transcoding{MaxCPU: 90, Profiles: []uplink.TranscodeProfile{
			{ID: "p1", Height: 720, MaxKbps: p1, Hardware: "cpu"}, {ID: "p2", Codec: "hevc", MaxKbps: 900},
			{ID: "bad", Codec: "-i /etc/passwd", MaxKbps: 900}, {ID: "720p", MaxKbps: 1}}}}) {
			t.Fatal("not sent")
		}
	}
	send(3000)
	waitUntil(t, "list applied", 5*time.Second, func() bool { return len(r.a.tab().configs) == 4 })
	if _, ok := r.a.profile("bad"); ok {
		t.Error("a profile that breaks the rules was taken")
	}
	if p, _ := r.a.profile("720p"); p.MaxKbps != 3500 {
		t.Errorf("a built-in profile was replaced: %+v", p)
	}
	var vs []*viewer
	for n := uint64(201); n <= 204; n++ {
		vs = append(vs, play(t, r.srv.URL+"/live/"+strconv.FormatUint(n, 10)+".ts?t="+m.token(9, n, n, "127.0.0.1")))
	}
	waitUntil(t, "the report's conversions", 8*time.Second, func() bool {
		rep, ok := m.lastReport(9)
		if !ok || rep.Transcode == nil || rep.Transcode.Running != 3 || !rep.Transcode.Detected || len(rep.ChannelStates) != 4 {
			return false
		}
		for _, cs := range rep.ChannelStates {
			if converted := cs.ID != "c4"; converted != (cs.Transcode != nil && cs.Transcode.Encoder == "cpu") {
				return false
			}
		}
		return true
	})
	view := func(id string) ChannelView {
		for _, c := range r.a.Status().Channels {
			if c.ID == id {
				return c
			}
		}
		return ChannelView{}
	}
	before := map[string]ChannelView{}
	for _, id := range []string{"c1", "c2", "c3", "c4"} {
		before[id] = view(id)
	}

	send(3000) // nothing changed: nothing starts again
	send(4000)
	var at [2]time.Time
	waitUntil(t, "the channels of the profile read their sources again", 8*time.Second, func() bool {
		for i, id := range []string{"c1", "c2"} {
			if at[i].IsZero() && view(id).Joints > before[id].Joints {
				at[i] = time.Now()
			}
		}
		return !at[0].IsZero() && !at[1].IsZero()
	})
	if d := at[1].Sub(at[0]); d < 400*time.Millisecond {
		t.Errorf("the second one %v after the first: one after another", d)
	}
	for _, v := range vs {
		v.stillPlaying(t)
	}
	for _, id := range []string{"c1", "c2", "c3", "c4"} {
		now := view(id)
		if now.Starts != before[id].Starts || now.Failures != before[id].Failures {
			t.Errorf("%s: started again or failed: %+v → %+v", id, before[id], now)
		}
		if (id == "c3" || id == "c4") && now.Joints != before[id].Joints {
			t.Errorf("%s has another profile and read its source again", id)
		}
	}
	b, _ := os.ReadFile(log)
	if got := strings.Fields(string(b)); len(got) != 5 || got[3] != "4000k" || got[4] != "4000k" {
		t.Errorf("FFmpeg was started with %v: three times at first, then the two of the changed profile with 4000k", got)
	}
	if l := r.a.ff.State(time.Now()).Limits; l.CPU != 90 {
		t.Errorf("limits %+v", l)
	}
}
