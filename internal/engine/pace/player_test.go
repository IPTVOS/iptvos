package pace

import (
	"fmt"
	"testing"
	"time"
)

// A player simulated against a budget: the film has a stretch far above its
// average bitrate, the player keeps some seconds of film ahead, starts once
// it holds 2.5 s and stalls when it runs dry. No player may ever stall, at
// any multiple the setting offers.

// simFilm has one bitrate (bytes per second) and a peak for a while.
type simFilm struct {
	avg, peak      float64
	peakAt, peakLn float64 // seconds of film
	dur            float64
}

// off is the place in the file of the film's second t.
func (f simFilm) off(t float64) float64 {
	b := f.avg * t
	if t > f.peakAt {
		b += (f.peak - f.avg) * min(t-f.peakAt, f.peakLn)
	}
	return b
}

func (f simFilm) title() Title {
	return Title{Size: int64(f.off(f.dur)), DurationMS: int64(f.dur * 1000)}
}

type simPlayer struct {
	speed, ahead float64 // playback speed; seconds of film it keeps ahead
	got, pos     float64 // bytes it has; seconds of film played
	stalls       int
	stalled      bool
	started      bool
	first        bool
	wake         time.Time
}

// simulate lets the players, each a session of its own, watch the film on
// one budget for wall seconds.
func simulate(f simFilm, mult int, players []*simPlayer, wall float64) {
	l := &limiter{}
	now := time.Unix(1000, 0)
	end := now.Add(time.Duration(wall * float64(time.Second)))
	const chunk = 32 << 10
	const step = 5 * time.Millisecond
	t := f.title()
	for i, p := range players {
		l.begin(t.Rate(), mult, fmt.Sprint(i), t.Size, now)
		p.wake, p.first = now, true
	}
	have := func(p *simPlayer) float64 { // seconds of film it holds beyond what it played
		lo, hi := 0.0, f.dur
		for i := 0; i < 40; i++ {
			if m := (lo + hi) / 2; f.off(m) <= p.got {
				lo = m
			} else {
				hi = m
			}
		}
		return lo - p.pos
	}
	for now.Before(end) {
		for _, p := range players {
			for !p.wake.After(now) && have(p) < p.ahead && p.got < float64(t.Size) {
				d := l.take(chunk, mult, false, p.first, now)
				p.first = false
				p.got += chunk
				if d > 0 {
					p.wake = now.Add(d)
				}
			}
			h := have(p)
			switch {
			case !p.started:
				p.started = h >= 2.5
			case p.stalled:
				p.stalled = h < 2.5
			case h < p.speed*step.Seconds() && p.pos < f.dur-1:
				p.stalled = true
				p.stalls++
			default:
				p.pos += p.speed * step.Seconds()
			}
		}
		now = now.Add(step)
	}
}

const mbit = 1e6 / 8

func TestNoPlayerStalls(t *testing.T) {
	remux := simFilm{avg: 50 * mbit, peak: 120 * mbit, peakAt: 600, peakLn: 30, dur: 7200}
	uhd := simFilm{avg: 25 * mbit, peak: 60 * mbit, peakAt: 600, peakLn: 60, dur: 7200}
	hd := simFilm{avg: 8 * mbit, peak: 19 * mbit, peakAt: 600, peakLn: 30, dur: 7200}
	loud := simFilm{avg: 70 * mbit, peak: 110 * mbit, peakAt: 600, peakLn: 120, dur: 7200}
	sd := simFilm{avg: 1.5 * mbit, peak: 6 * mbit, peakAt: 300, peakLn: 60, dur: 2700}
	pl := func(speed, ahead float64) *simPlayer { return &simPlayer{speed: speed, ahead: ahead} }
	for _, mult := range []int{3, 5, 8} {
		for _, c := range []struct {
			name    string
			f       simFilm
			players []*simPlayer
			wall    float64
		}{
			{"4K remux 50/120", remux, []*simPlayer{pl(1, 50)}, 900},
			{"4K remux, a player with a buffer of 3 s", remux, []*simPlayer{pl(1, 3)}, 900},
			{"4K remux at double speed", remux, []*simPlayer{pl(2, 50)}, 450},
			{"4K remux, two viewers of a line at one address", remux, []*simPlayer{pl(1, 50), pl(1, 50)}, 900},
			{"4K remux, two viewers, small buffers", remux, []*simPlayer{pl(1, 3), pl(1, 3)}, 900},
			{"4K remux, two viewers at double speed", remux, []*simPlayer{pl(2, 50), pl(2, 50)}, 450},
			{"UHD 25/60 for a minute", uhd, []*simPlayer{pl(1, 50)}, 900},
			{"UHD, small buffer, double speed", uhd, []*simPlayer{pl(2, 3)}, 450},
			{"HD 8/19", hd, []*simPlayer{pl(1, 50)}, 900},
			{"HD at double speed", hd, []*simPlayer{pl(2, 50)}, 450},
			{"HD, an app that keeps five minutes ahead", hd, []*simPlayer{pl(1, 300)}, 900},
			{"70/110 for two minutes", loud, []*simPlayer{pl(1, 50)}, 900},
			{"70/110 at double speed", loud, []*simPlayer{pl(2, 50)}, 450},
			{"SD 1.5/6 for a minute", sd, []*simPlayer{pl(1, 30)}, 600},
			{"SD at double speed, small buffer", sd, []*simPlayer{pl(2, 3)}, 300},
		} {
			if c.f.title().Rate() == 0 {
				t.Fatalf("%s: not paced at all", c.name)
			}
			for _, p := range c.players {
				p.got, p.pos, p.stalls, p.stalled, p.started = 0, 0, 0, false, false
			}
			simulate(c.f, mult, c.players, c.wall)
			for i, p := range c.players {
				if p.stalls > 0 || !p.started || p.pos < c.wall*p.speed*0.98-3 {
					t.Errorf("%d x, %s: player %d stalled %d times, played %.0f s of film in %.0f s", mult, c.name, i, p.stalls, p.pos, c.wall)
				}
			}
		}
	}
}

// A title whose length is not the file's own (a runtime from a provider or
// from metadata can be twice the film's) would be sent too slowly: the
// player stalls. That is why only a measured length is ever given to Title,
// and a title without one is not paced.
func TestAWrongLengthWouldStall(t *testing.T) {
	hd := simFilm{avg: 8 * mbit, peak: 19 * mbit, peakAt: 600, peakLn: 30, dur: 7200}
	wrong := hd
	wrong.dur = 14400 // believed twice as long: half the bitrate
	l := &limiter{}
	now := time.Unix(1000, 0)
	title := Title{Size: hd.title().Size, DurationMS: 14400_000}
	l.begin(title.Rate(), 3, "s", -1, now)
	// at double speed the player needs 2 × 8 Mbit/s, the budget gives 3 × 4
	var waited time.Duration
	for i := 0; i < 900; i++ {
		now = now.Add(time.Second)
		for n := 0; n < int(2*hd.avg); n += 64 << 10 {
			d := l.take(64<<10, 3, false, false, now)
			now = now.Add(d)
			waited += d
		}
	}
	if waited < time.Minute {
		t.Fatalf("a length twice the film's did no harm here (waited %v): the test no longer shows why unmeasured lengths are left out", waited)
	}
	if (Title{Size: title.Size}).Rate() != 0 {
		t.Fatal("a title without a measured length is paced")
	}
}
