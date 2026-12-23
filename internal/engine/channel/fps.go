package channel

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// fpsMeter is the second stall detector of the 2.0 plan (3.2, §8 "Restart
// on FPS Drop"): it counts the video frames of a channel's output and
// compares them with the frame rate the source's own timestamps give (the
// median DTS step of a frame), over one window of wall time. A source that
// delivers slower than real time, or drops pictures, falls below the
// threshold; one that catches up in a burst never does.
//
// It reads the output packets (normalized or passed through), so it finds
// the video by the PAT and PMT it sees.
type fpsMeter struct {
	mu sync.Mutex

	patSec, pmtSec ts.Section
	pmtPID         uint16
	videoPID       uint16

	frames  int
	steps   []int64 // DTS steps of this window (90 kHz)
	lastDTS int64
	haveDTS bool
	from    time.Time // the window began (its first frame)
	nominal float64   // frames per second by the timestamps (the last window's)
}

// packet takes one output packet.
func (m *fpsMeter) packet(p []byte, now time.Time) {
	pid := ts.PID(p)
	switch {
	case pid == ts.PIDPAT:
		if sec, ok := m.patSec.Write(p); ok {
			if _, pmt, ok := ts.ParsePAT(sec); ok && pmt != m.pmtPID {
				m.pmtPID, m.pmtSec = pmt, ts.Section{}
			}
		}
		return
	case m.pmtPID != 0 && pid == m.pmtPID:
		if sec, ok := m.pmtSec.Write(p); ok {
			if pm, ok := ts.ParsePMT(sec); ok {
				for _, s := range pm.Streams {
					if ts.IsVideo(s.Type) {
						if s.PID != m.videoPID {
							m.mu.Lock()
							m.videoPID = s.PID
							m.restartLocked()
							m.mu.Unlock()
						}
						break
					}
				}
			}
		}
		return
	case pid != m.videoPID || pid == 0 || !ts.PUSI(p):
		return
	}
	_, dts, ok := ts.PESTimes(p)
	if !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.from.IsZero() {
		m.from = now
	}
	m.frames++
	if m.haveDTS {
		if d := ts.Diff(dts, m.lastDTS); d > 0 && d < ts.ClockHz {
			m.steps = append(m.steps, d)
		}
	}
	m.lastDTS, m.haveDTS = dts, true
}

// restart begins anew (a new source session).
func (m *fpsMeter) restart() {
	m.mu.Lock()
	m.restartLocked()
	m.nominal = 0
	m.mu.Unlock()
}

func (m *fpsMeter) restartLocked() {
	m.frames, m.steps, m.haveDTS, m.from = 0, m.steps[:0], false, time.Time{}
}

// check ends a window that lasted window by now: an error when the frame
// rate was below threshold (a fraction) of the nominal one. A window
// without video yet, or before the nominal rate is known, checks nothing.
func (m *fpsMeter) check(now time.Time, window time.Duration, threshold float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.from.IsZero() || now.Sub(m.from) < window {
		return nil
	}
	if len(m.steps) >= 2 {
		s := slices.Clone(m.steps)
		slices.Sort(s)
		m.nominal = ts.ClockHz / float64(s[len(s)/2])
	}
	frames, nominal, took := m.frames, m.nominal, now.Sub(m.from)
	m.frames, m.steps, m.from = 0, m.steps[:0], now
	if nominal <= 0 {
		return nil
	}
	fps := float64(frames) / took.Seconds()
	if fps < threshold*nominal {
		return fmt.Errorf("frame rate %.1f fps, below %.0f %% of the nominal %.1f fps", fps, threshold*100, nominal)
	}
	return nil
}
