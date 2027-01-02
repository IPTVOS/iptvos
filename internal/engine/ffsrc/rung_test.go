package ffsrc

import (
	"strings"
	"testing"
	"time"
)

// A lower quality gives its room to the conversion a channel needs, but not
// when that would not help, and it is counted as any other conversion.
func TestLowerQualityGivesWay(t *testing.T) {
	r := testRunner(t)
	r.cores = 4
	devices(t, r)
	r.Detected(t.Context())
	r.SetLimits(Limits{Channels: 2})
	p := Profile{Height: 480, MaxKbps: 1500, Hardware: HardwareCPU}
	stopped := make(chan string, 4)
	rung := func(name string) *Rung {
		g := r.Rung(name, p)
		r.runs(g.j, 1, func() { stopped <- name })
		return g
	}
	a, b := rung("a#720p"), rung("a#480p")
	if s := r.State(time.Now()); a.State().Encoder != EncCPU || b.State().Encoder != EncCPU || s.Extras != 2 || s.Running != 0 {
		t.Fatalf("%+v %+v %+v", a.State(), b.State(), s)
	}
	if c := rung("a#p3"); c.State().Encoder != "" || c.State().Note != NoteLimit {
		t.Errorf("a third one runs: %+v", c.State())
	} else {
		c.Leave()
	}
	first := &conv{channel: "b"}
	r.admit(first, p)
	if got := <-stopped; first.enc != EncCPU || got != "a#480p" || b.State().Note != NoteLimit || a.State().Encoder != EncCPU {
		t.Errorf("the channel has %q, %s ended, left %+v", first.enc, got, a.State())
	}
	second := &conv{channel: "c"}
	r.admit(second, p)
	if got := <-stopped; second.enc != EncCPU || got != "a#720p" {
		t.Errorf("the channel has %q, %s ended", second.enc, got)
	}
	b.Leave()
	a.Leave()

	// two channels are all there is room for: no quality runs, and a third
	// channel ends none for nothing
	r.leave(second)
	keep := rung("b#480p")
	r.SetLimits(Limits{Channels: 1})
	third := &conv{channel: "d"}
	if r.admit(third, p); third.enc != "" || keep.State().Encoder != EncCPU || len(stopped) != 0 {
		t.Errorf("the channel has %q, the quality %+v", third.enc, keep.State())
	}
	keep.Failed("x", 0) // it says so once
	if st := keep.State(); st.Encoder != "" || st.Note != NoteFailed || st.Detail != "x" {
		t.Errorf("%+v", st)
	}
}

// Over the processor's limit a lower quality ends before a channel's own
// conversion, though that one started later.
func TestLowerQualityEndsFirst(t *testing.T) {
	x, y := &conv{extra: true, enc: EncNVENC, seq: 1}, &conv{enc: EncCPU, seq: 2}
	if !goesBefore(x, y) || goesBefore(y, x) {
		t.Error("the channel goes first")
	}
}

func TestRungArgs(t *testing.T) {
	p := Profiles["720p"]
	args := strings.Join(p.rungArgs(EncCPU, ""), " ")
	for _, want := range []string{"-copyts ", "-map 0:v:0 ", " -an ", "-fps_mode passthrough", "-force_key_frames source", "min(720,ih)", "-maxrate 3500k", "-c:v libx264"} {
		if !strings.Contains(args, want) {
			t.Errorf("no %q in %s", want, args)
		}
	}
	if strings.Contains(args, "expr:") {
		t.Errorf("keyframes of its own: %s", args)
	}
	if card := strings.Join(p.rungArgs(EncVAAPI, "/dev/dri/renderD128"), " "); !strings.Contains(card, "-vaapi_device /dev/dri/renderD128") || !strings.Contains(card, "hwupload") {
		t.Errorf("on a card: %s", card)
	}
}
