package channel

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// meterClock feeds a meter frames of a generator with a clock that moves
// one frame per frame.
type meterClock struct {
	m   *qualityMeter
	g   *tstest.Gen
	now time.Time
}

func newMeterClock() *meterClock {
	c := &meterClock{m: newQualityMeter(false), g: &tstest.Gen{}, now: time.Unix(1_000_000, 0)}
	c.m.now = func() time.Time { return c.now }
	return c
}

// frames feeds n frames; moving: every frame differs (the generator's
// frames are byte for byte the same otherwise: a still picture); video,
// audio: which streams carry them.
func (c *meterClock) frames(n int, moving, video, audio bool) {
	for range n {
		if moving {
			c.g.FrameSize = 700 + int(c.now.UnixMilli()/40%97)
		}
		b := c.g.Next()
		for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
			p := b[i : i+ts.PacketSize]
			pid := ts.PID(p)
			if (pid == c.g.VideoPID && !video) || (pid == c.g.AudioPID && !audio) {
				continue
			}
			c.m.packet(p)
		}
		c.now = c.now.Add(40 * time.Millisecond)
	}
}

func (c *meterClock) q() Quality { return c.m.quality(c.now) }

func TestQualityStillAndMoving(t *testing.T) {
	c := newMeterClock()
	c.frames(30*25, true, true, true)
	if q := c.q(); q != (Quality{}) {
		t.Fatalf("moving picture: %+v", q)
	}
	c.frames(25*25, false, true, true) // the same frames again and again
	if q := c.q(); !q.Frozen || q.NoAudio || q.Loops != 0 {
		t.Fatalf("still picture: %+v", q)
	}
	c.frames(25*25, true, true, true)
	if q := c.q(); q.Frozen {
		t.Fatalf("moving again: %+v", q)
	}
}

func TestQualityVideoStops(t *testing.T) {
	c := newMeterClock()
	c.frames(30*25, true, true, true)
	c.frames(5*25, true, false, true)
	if q := c.q(); q.Frozen {
		t.Fatalf("5 s without video: %+v", q)
	}
	c.frames(5*25, true, false, true)
	if q := c.q(); !q.Frozen || q.NoAudio {
		t.Fatalf("10 s without video, audio on: %+v", q)
	}
	// both stop: the source stalled (the channel reconnects), not frozen
	c.now = c.now.Add(5 * time.Second)
	if q := c.q(); q.Frozen {
		t.Fatalf("nothing comes: %+v", q)
	}
}

func TestQualityAudioStops(t *testing.T) {
	c := newMeterClock()
	c.frames(30*25, true, true, true)
	c.frames(8*25, true, true, false)
	if q := c.q(); q.NoAudio {
		t.Fatalf("8 s without audio: %+v", q)
	}
	c.frames(4*25, true, true, false)
	if q := c.q(); !q.NoAudio || q.Frozen {
		t.Fatalf("12 s without audio: %+v", q)
	}
	c.frames(25, true, true, true)
	if q := c.q(); q.NoAudio {
		t.Fatalf("audio back: %+v", q)
	}
}

func TestQualityNeverAudio(t *testing.T) {
	c := newMeterClock()
	c.frames(15*25, true, true, false)
	if q := c.q(); q.NoAudio {
		t.Fatalf("15 s: %+v (NoAudioAfter is 20 s)", q)
	}
	c.frames(10*25, true, true, false)
	if q := c.q(); !q.NoAudio {
		t.Fatalf("25 s without an audio frame: %+v", q)
	}
}

func TestQualityRestartForgetsPicture(t *testing.T) {
	c := newMeterClock()
	c.frames(30*25, false, true, true)
	if !c.q().Frozen {
		t.Fatal("still picture not frozen")
	}
	c.m.jumped(1)
	c.m.restart() // a new source session
	if q := c.q(); q.Frozen || q.Loops != 1 {
		t.Fatalf("after a restart: %+v (want not frozen, the loop kept)", q)
	}
}

func TestQualityJumpsAndLoopWindow(t *testing.T) {
	c := newMeterClock()
	c.frames(25, true, true, true)
	c.m.jumped(2)
	c.m.jumped(2) // no new jump
	if q := c.q(); q.Loops != 2 {
		t.Fatalf("loops %d, want 2", q.Loops)
	}
	c.now = c.now.Add(LoopWindow + time.Second)
	if q := c.q(); q.Loops != 0 {
		t.Fatalf("loops %d after the window, want 0", q.Loops)
	}
	for i := range 40 {
		c.m.jumped(uint64(3 + i))
	}
	if q := c.q(); q.Loops != loopSlots {
		t.Fatalf("loops %d, want the cap %d", q.Loops, loopSlots)
	}
}

// BenchmarkQualityMeter is the meter's cost per output packet (a 640x360
// H.264 picture with AAC audio from the generator).
func BenchmarkQualityMeter(b *testing.B) {
	g := &tstest.Gen{KeySize: 60000, FrameSize: 12000}
	data := g.Frames(250)
	m := newQualityMeter(false)
	n := len(data) / ts.PacketSize
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for range b.N {
		for i := range n {
			m.packet(data[i*ts.PacketSize : (i+1)*ts.PacketSize])
		}
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*n), "ns/packet")
}

// TestQualityDirectJoint: Direct Source sees the source's own timestamps; a
// new stream inside the session (an HLS discontinuity) is no loop, a jump
// without one is.
func TestQualityDirectJoint(t *testing.T) {
	c := newMeterClock()
	c.m = newQualityMeter(true)
	c.m.now = func() time.Time { return c.now }
	c.frames(50, true, true, true)
	c.g = &tstest.Gen{Base: 5_000_000}
	c.m.joint()
	c.frames(50, true, true, true)
	if q := c.q(); q.Loops != 0 {
		t.Fatalf("a joint counted as a loop: %+v", q)
	}
	c.g = &tstest.Gen{Base: 100}
	c.frames(50, true, true, true)
	if q := c.q(); q.Loops != 1 {
		t.Fatalf("a jump back: %+v, want one loop", q)
	}
}
