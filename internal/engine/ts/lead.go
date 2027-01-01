package ts

import "time"

// Lead compares the content a stream has delivered (by its PCR) with the
// time that went by. A source that is fed in segments sends several seconds
// at once and then nothing until the next segment: the silence is no gap as
// long as what came before is still playing. Not safe for concurrent use.
type Lead struct {
	pid  uint16
	last int64
	seen time.Time // when that PID's last PCR came
	have bool

	at    time.Time     // the last data
	ahead time.Duration // content delivered less time gone by, at that moment
	hist  [leadSecs]time.Duration
	sec   int64 // the second hist was written for last (since start)
	start time.Time
}

const (
	leadSecs = 40
	leadBack = 30 * time.Second // how long ago counts for Burst: a head start of long ago says nothing about the silence now
	leadJump = ClockHz          // a longer step of the PCR is a jump of the clock or a loss, not content (one is due every 100 ms)
)

// Add takes packets that came at now.
func (l *Lead) Add(b []byte, now time.Time) {
	if l.start.IsZero() {
		l.start, l.at = now, now
	}
	l.ahead -= now.Sub(l.at)
	l.at = now
	sec := int64(now.Sub(l.start) / time.Second)
	if sec > l.sec { // the seconds without data had no lead of their own: the lowest point is now, before this data
		for s := max(l.sec+1, sec-leadSecs+1); s <= sec; s++ {
			l.hist[s%leadSecs] = l.ahead + time.Duration(sec-s)*time.Second
		}
		l.sec = sec
	} else {
		l.hist[sec%leadSecs] = min(l.hist[sec%leadSecs], l.ahead)
	}
	for i := 0; i+PacketSize <= len(b); i += PacketSize {
		p := b[i : i+PacketSize]
		pcr, ok := PCR(p)
		if !ok {
			continue
		}
		if pid := PID(p); !l.have || pid != l.pid {
			if l.have && now.Sub(l.seen) < 3*time.Second {
				continue // another programme's clock
			}
			l.pid, l.have = pid, true
		} else if d := Diff(pcr, l.last); d > 0 && d <= leadJump {
			l.ahead += time.Duration(d) * time.Second / ClockHz
		}
		l.last, l.seen = pcr, now
	}
}

// Burst is how much more content than time came with the last data, against
// the lowest point of the last leadBack: how long the source may be silent
// before what it sent has been played.
func (l *Lead) Burst() time.Duration {
	if l.start.IsZero() {
		return 0
	}
	low := l.ahead
	for s := max(0, l.sec-int64(leadBack/time.Second)); s <= l.sec; s++ {
		low = min(low, l.hist[s%leadSecs])
	}
	return l.ahead - low
}

// Ahead is the content delivered less the time gone by, since the start.
func (l *Lead) Ahead() time.Duration { return l.ahead }

// Since is how much Ahead grew in the last n seconds (n < 40).
func (l *Lead) Since(n int64) time.Duration {
	return l.ahead - l.hist[max(0, l.sec-n)%leadSecs]
}
