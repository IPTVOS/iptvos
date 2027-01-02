package card

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// paced feeds a pace with a channel of 25 pictures a second that comes in
// pieces of so many pictures, and a variant lag behind it, for d.
func paced(p *pace, t0 time.Time, from, to time.Duration, piece int, lag func(time.Duration) time.Duration) {
	const frame = 40 * time.Millisecond
	type ev struct {
		at  time.Duration
		dts int64
		out bool
	}
	var evs []ev
	for i := int64(from / frame); i < int64(to/frame); i++ {
		at := time.Duration((i/int64(piece)+1)*int64(piece)) * frame
		evs = append(evs, ev{at, i * 3600, false})
		if l := lag(at); l >= 0 {
			evs = append(evs, ev{at + l, i * 3600, true})
		}
	}
	for now := from; now < to+2*time.Second; now += 10 * time.Millisecond {
		for _, e := range evs {
			if e.at >= now && e.at < now+10*time.Millisecond {
				if e.out {
					p.variant(e.dts, t0.Add(e.at), true)
				} else {
					p.channel(e.dts, t0.Add(e.at))
				}
			}
		}
	}
}

func TestPace(t *testing.T) {
	t0 := time.Now()
	const sec = time.Second
	steady := func(l time.Duration) func(time.Duration) time.Duration {
		return func(time.Duration) time.Duration { return l }
	}
	for _, tc := range []struct {
		name  string
		piece int
		lag   time.Duration
		ready bool
	}{
		{"close behind", 1, 200 * time.Millisecond, true},
		{"close behind a channel that comes in pieces of a second", 25, 200 * time.Millisecond, true},
		{"too far behind", 1, 400 * time.Millisecond, false},
		{"far too slow", 1, 900 * time.Millisecond, false},
	} {
		var p pace
		paced(&p, t0, 0, 6*sec, tc.piece, steady(tc.lag))
		if got := p.ready(t0.Add(6*sec + tc.lag)); got != tc.ready {
			t.Errorf("%s: ready %v, behind %v", tc.name, got, p.behind(t0.Add(6*sec+tc.lag)))
		}
	}
	// it stands still from the sixth second on, the channel goes on
	for _, piece := range []int{1, 10} {
		var p pace
		paced(&p, t0, 0, 6*sec, piece, steady(200*time.Millisecond))
		if now := t0.Add(6*sec + 200*time.Millisecond); p.still(now) || p.behind(now) > PaceLeave {
			t.Errorf("pieces of %d: late before it was", piece)
		}
		late := time.Duration(0)
		for i := int64(150); i < 200 && late == 0; i++ {
			at := time.Duration(i+1) * 40 * time.Millisecond
			p.channel(i*3600, t0.Add(at))
			if now := t0.Add(at); p.still(now) || p.behind(now) > PaceLeave {
				late = at - 6*sec - 200*time.Millisecond
			}
		}
		if late <= 0 || late > PaceLeave {
			t.Errorf("pieces of %d: noticed after %v", piece, late)
		}
	}
	// the channel itself is quiet: that is not the variant's fault
	var p pace
	paced(&p, t0, 0, 6*sec, 1, steady(200*time.Millisecond))
	p.out = ts.Add(p.fed, -3*3600) // FFmpeg keeps the last pictures
	if now := t0.Add(9 * sec); p.still(now) || p.behind(now) > PaceLeave || !p.gone(now, 2*sec) || p.gone(now, 5*sec) {
		t.Errorf("a quiet channel: still %v, behind %v, gone %v", p.still(now), p.behind(now), p.gone(now, 2*sec))
	}
}
