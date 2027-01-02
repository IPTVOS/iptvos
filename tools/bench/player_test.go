package main

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func feedFrames(p *player, g *tstest.Gen, n int, at time.Time, every time.Duration) time.Time {
	for i := 0; i < n; i++ {
		p.feed(g.Next(), at)
		at = at.Add(every)
	}
	return at
}

func TestPlayerSteadyNoStall(t *testing.T) {
	g := &tstest.Gen{}
	p := newPlayer(500*time.Millisecond, time.Second)
	t0 := time.UnixMilli(1_000_000)
	end := feedFrames(p, g, 250, t0, 40*time.Millisecond)
	p.finish(end)
	if !p.started || !p.firstKey.Equal(t0) {
		t.Fatalf("first keyframe at %v, want %v", p.firstKey, t0)
	}
	if p.stallN != 0 || len(p.gaps) != 0 {
		t.Fatalf("stalls %d gaps %v on a steady stream", p.stallN, p.gaps)
	}
	if w := p.watch(end); w != 10*time.Second {
		t.Fatalf("watch %v", w)
	}
}

func TestPlayerStartsAtKeyframe(t *testing.T) {
	g := &tstest.Gen{}
	g.Frames(5) // the viewer joins mid-GOP: frames 5..24 carry no keyframe
	p := newPlayer(500*time.Millisecond, 0)
	t0 := time.UnixMilli(1_000_000)
	feedFrames(p, g, 25, t0, 40*time.Millisecond)
	want := t0.Add(20 * 40 * time.Millisecond)
	if !p.firstByte.Equal(t0) || !p.firstKey.Equal(want) {
		t.Fatalf("first byte %v, first keyframe %v (want %v)", p.firstByte, p.firstKey, want)
	}
}

func TestPlayerStallAndGap(t *testing.T) {
	g := &tstest.Gen{}
	p := newPlayer(500*time.Millisecond, time.Second)
	t0 := time.UnixMilli(1_000_000)
	at := feedFrames(p, g, 50, t0, 40*time.Millisecond) // 2 s of media in 2 s
	at = at.Add(3 * time.Second)                        // the source pauses
	end := feedFrames(p, g, 50, at, 40*time.Millisecond)
	p.finish(end)
	if p.stallN != 1 {
		t.Fatalf("stalls %d, want 1", p.stallN)
	}
	// media ran out 0.5 s (jitter) after the last frame's start, minus that frame
	if got, want := p.stallSum, 3*time.Second+40*time.Millisecond-500*time.Millisecond; got != want {
		t.Fatalf("stall %v, want %v", got, want)
	}
	if len(p.gaps) != 1 || p.gaps[0][1]-p.gaps[0][0] != 3040 {
		t.Fatalf("gaps %v", p.gaps)
	}
}

func TestPlayerBurstThenSlow(t *testing.T) {
	// a GOP arrives at once, then frames come at half speed: the buffer
	// drains and the player stalls again and again
	g := &tstest.Gen{}
	p := newPlayer(0, 0)
	t0 := time.UnixMilli(1_000_000)
	feedFrames(p, g, 25, t0, 0)
	end := feedFrames(p, g, 100, t0, 80*time.Millisecond)
	p.finish(end)
	if p.stallN == 0 || p.stallSum < 2*time.Second {
		t.Fatalf("stalls %d (%v), want many", p.stallN, p.stallSum)
	}
}

func TestPlayerReconnectReplayAndJump(t *testing.T) {
	g := &tstest.Gen{}
	p := newPlayer(500*time.Millisecond, 0)
	t0 := time.UnixMilli(1_000_000)
	at := feedFrames(p, g, 50, t0, 40*time.Millisecond)
	// a reconnect replays the last GOP (timestamps already seen): no media added
	g2 := &tstest.Gen{}
	g2.Frames(25)
	p.newConnection()
	before := p.maxT
	at = feedFrames(p, g2, 25, at, 0)
	if p.maxT != before || p.jumps != 0 {
		t.Fatalf("replay changed the media end: %d -> %d, jumps %d", before, p.maxT, p.jumps)
	}
	// a new timeline (an hour ahead) is a jump, not an hour of media
	g.Base += 3600 * 90000
	end := feedFrames(p, g, 25, at, 40*time.Millisecond)
	p.finish(end)
	if p.jumps != 1 {
		t.Fatalf("jumps %d", p.jumps)
	}
	if media := time.Duration(p.maxT-p.p0) * time.Second / 90000; media > 4*time.Second {
		t.Fatalf("media %v after a jump", media)
	}
}

func TestPlayerResync(t *testing.T) {
	g := &tstest.Gen{}
	p := newPlayer(0, 0)
	b := append([]byte{1, 2, 3}, g.Frames(30)...)
	t0 := time.UnixMilli(1_000_000)
	for i := 0; i < len(b); i += 100 { // odd chunks, garbage first
		p.feed(b[i:min(i+100, len(b))], t0)
	}
	if !p.started {
		t.Fatal("no keyframe after garbage and odd chunks")
	}
}

// A player that wants 2.5 s in hand plays when it holds them: after 2.5 s
// when the stream comes at its own speed, at once when the seconds come in
// one piece. It is then as far behind live as the media it started with.
func TestPlayerNeedsMedia(t *testing.T) {
	t0 := time.UnixMilli(1_000_000)
	need := 2500 * time.Millisecond

	g := &tstest.Gen{}
	slow := newPlayer(0, time.Second)
	slow.need = need
	end := feedFrames(slow, g, 250, t0, 40*time.Millisecond)
	slow.finish(end)
	if d := slow.t0.Sub(t0); !slow.playing || d < need || d > need+40*time.Millisecond { // a frame more or less
		t.Fatalf("playing %v after %v, want after %v", slow.playing, d, need)
	}
	if slow.stallN != 0 {
		t.Fatalf("%d stalls: the wait for the first media is no stall", slow.stallN)
	}
	if b, ok := slow.behind(slow.maxT, end); !ok || b < need-80*time.Millisecond || b > need+80*time.Millisecond {
		t.Fatalf("behind %v %v, want about %v", b, ok, need)
	}

	g = &tstest.Gen{}
	fast := newPlayer(0, time.Second)
	fast.need = need
	at := feedFrames(fast, g, 75, t0, 0) // 3 s at once
	end = feedFrames(fast, g, 175, at.Add(40*time.Millisecond), 40*time.Millisecond)
	fast.finish(end)
	if !fast.playing || !fast.t0.Equal(t0) {
		t.Fatalf("playing %v after %v, want at once", fast.playing, fast.t0.Sub(t0))
	}
	if fast.stallN != 0 {
		t.Fatalf("%d stalls after a start with 3 s in hand", fast.stallN)
	}
	if b, ok := fast.behind(fast.maxT, end); !ok || b < 2900*time.Millisecond || b > 3100*time.Millisecond {
		t.Fatalf("behind %v %v, want about 3 s", b, ok)
	}

	never := newPlayer(0, time.Second)
	never.need = need
	feedFrames(never, &tstest.Gen{}, 25, t0, 40*time.Millisecond)
	if _, ok := never.behind(0, t0); ok || never.playing {
		t.Fatal("a player with one second of media plays")
	}
}
