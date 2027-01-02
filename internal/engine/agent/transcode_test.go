package agent

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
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
	waitUntil(t, "list applied", 20*time.Second, func() bool { return len(r.a.tab().configs) == 4 })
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
	waitUntil(t, "the report's conversions", 30*time.Second, func() bool {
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
	sent := time.Now()
	send(4000)
	var at [2]time.Time
	waitUntil(t, "the channels of the profile read their sources again", 30*time.Second, func() bool {
		for i, id := range []string{"c1", "c2"} {
			if at[i].IsZero() && view(id).Joints > before[id].Joints {
				at[i] = time.Now()
			}
		}
		return !at[0].IsZero() && !at[1].IsZero()
	})
	// one after another: the second one cannot have joined before the gap was
	// over (when each of them joined after it was told depends on the machine)
	if d := at[1].Sub(sent); d < 700*time.Millisecond {
		t.Errorf("the second one joined %v after the profile changed: one after another", d)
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

// TestProfileArrivesLater: a channel that runs before this agent knows its
// profile (an agent that took over from an older one has the channels, not
// the profiles) is passed on as it is; when the profile comes it is
// converted, and its viewer stays. The process that takes over next gets the
// profiles and the limits with the channels.
func TestProfileArrivesLater(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	ffmpeg := filepath.Join(t.TempDir(), "ffmpeg")
	script := "#!/bin/sh\ncase \" $* \" in *\" -encoders \"*) exit 0 ;; esac\necho started >>" + log + "\nexec cat\n"
	if err := os.WriteFile(ffmpeg, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	m := newTestMain(t)
	r := newLBRig(t, m, 9, uplink.Policy{}, func(a *Agent) {
		a.ff.FFmpeg = ffmpeg
		a.ff.Dir = t.TempDir()
	})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	chans := []uplink.Channel{{ID: "c1", Num: 201, Transcode: "p1", Sources: []uplink.Source{{URL: src.URL}}}}
	r.a.ApplyChannels(fromUplink(chans))
	v := play(t, r.srv.URL+"/live/201.ts?t="+m.token(9, 201, 201, "127.0.0.1"))
	v.stillPlaying(t)
	if b, _ := os.ReadFile(log); len(b) != 0 {
		t.Fatalf("FFmpeg started without a profile: %q", b)
	}
	tc := &uplink.Transcoding{MaxChannels: 7, Profiles: []uplink.TranscodeProfile{{ID: "p1", Height: 720, MaxKbps: 3000, Hardware: "cpu"}}}
	if !m.hub.Send(9, uplink.Message{Type: uplink.MsgChannels, Channels: chans, Transcoding: tc}) {
		t.Fatal("not sent")
	}
	waitUntil(t, "the channel is converted", 30*time.Second, func() bool {
		rep, ok := m.lastReport(9)
		if !ok || rep.Transcode == nil || rep.Transcode.Running != 1 {
			return false
		}
		for _, cs := range rep.ChannelStates {
			if cs.ID == "c1" {
				return cs.Transcode != nil && cs.Transcode.Encoder == "cpu"
			}
		}
		return false
	})
	waitUntil(t, "FFmpeg runs", 30*time.Second, func() bool {
		b, _ := os.ReadFile(log)
		return strings.Count(string(b), "started") == 1
	})
	v.stillPlaying(t)
	if !m.hub.Send(9, uplink.Message{Type: uplink.MsgChannels, Channels: chans, Transcoding: tc}) { // the same again: nothing starts again
		t.Fatal("not sent")
	}
	time.Sleep(500 * time.Millisecond)
	if b, _ := os.ReadFile(log); strings.Count(string(b), "started") != 1 {
		t.Errorf("FFmpeg after the same list: %q", b)
	}

	r.srv.Listener.Close()
	res, err := r.a.Freeze(Freezing{Sources: true})
	if err != nil {
		t.Fatal(err)
	}
	var st handoverState
	if err := json.Unmarshal(res.State, &st); err != nil || st.Transcoding == nil || st.Transcoding.MaxChannels != 7 || len(st.Transcoding.Profiles) != 1 || st.Transcoding.Profiles[0].ID != "p1" {
		t.Fatalf("handed over: %+v %v", st.Transcoding, err)
	}
	state := t.TempDir()
	id, err := uplink.Enroll(context.Background(), m.enrollS.URL, m.enroll.NewCode(10), state)
	if err != nil {
		t.Fatal(err)
	}
	a2 := New(Config{BufferBudgetMB: 256}, channel.Timing{}, nil)
	defer a2.Close()
	if _, err := a2.EnableLB(LBOptions{Identity: id, CertDir: state + "/play", PlayNames: []string{"play.test"}, Version: "test-1"}); err != nil {
		t.Fatal(err)
	}
	if err := a2.ResumeFrom(res.State, res.Conns); err != nil {
		t.Fatal(err)
	}
	if p, ok := a2.profile("p1"); !ok || p.Height != 720 {
		t.Errorf("the process that took over has no profile: %+v", p)
	}
	if l := a2.ff.State(time.Now()).Limits; l.Channels != 7 {
		t.Errorf("limits %+v", l)
	}
}
