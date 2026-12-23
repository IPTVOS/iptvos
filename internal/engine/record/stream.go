package record

import (
	"context"
	"errors"
	"io"
	"math"
	"time"
)

// ErrNotRecorded: the recording has nothing at the asked time.
var ErrNotRecorded = errors.New("record: not recorded")

// staleMs is how long without new data a writer still counts as recording.
func (a *Archive) staleMs() int64 {
	return max(a.opt.HoleMin.Milliseconds(), a.opt.MaxGOP.Milliseconds())
}

// Stream writes the recording of [from, to) (unix ms) to w as one MPEG-TS
// stream: from the GOP whose keyframe is the nearest at or before from,
// holes skipped. While to is in the future and the channel is being
// recorded it follows the recording. It returns when the span is done,
// nothing new came for idle, or ctx ends.
func (a *Archive) Stream(ctx context.Context, w io.Writer, from, to int64, idle time.Duration) (int64, error) {
	var total int64
	lastStart := int64(math.MinInt64)
	pos := from
	timer := time.NewTimer(idle)
	defer timer.Stop()
	for pos < to {
		wait := a.Wait()
		recs, err := a.Range(pos, to)
		if err != nil {
			return total, err
		}
		i := 0
		for i < len(recs) && recs[i].Start <= lastStart {
			i++
		}
		if recs = recs[i:]; len(recs) > 0 {
			n, err := a.Copy(w, recs)
			total += n
			if err != nil {
				return total, err
			}
			last := recs[len(recs)-1]
			lastStart, pos = last.Start, max(pos, last.End())
			timer.Reset(idle)
			continue
		}
		now := a.opt.Now().UnixMilli()
		if !a.Live(now, a.staleMs()) || now >= to+a.opt.MaxGOP.Milliseconds() {
			break
		}
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		case <-timer.C:
			return total, nil
		case <-wait:
		}
	}
	if total == 0 {
		return 0, ErrNotRecorded
	}
	return total, nil
}

// DelayReady reports whether the recording can play delay behind now: a
// recording reached the archive within the stale time (a recorder restart
// or a chunk change does not count as down) and the archive reaches back to
// now − delay.
func (a *Archive) DelayReady(delay time.Duration) bool {
	now := a.opt.Now()
	a.mu.Lock()
	recent := now.UnixMilli()-a.lastData <= a.staleMs()
	a.mu.Unlock()
	if !recent {
		return false
	}
	first, _, ok := a.Span()
	return ok && first <= now.Add(-delay).UnixMilli()
}

// Delayed writes the channel delay behind the wall clock: it starts at the
// GOP whose keyframe is the nearest at or before now − delay and sends each
// GOP lead before it is due, so the viewer stays delay behind live and
// nothing but a read buffer is held in memory. It returns when ctx ends or
// nothing was due for idle (the recording stopped).
func (a *Archive) Delayed(ctx context.Context, w io.Writer, delay, lead, idle time.Duration) (int64, error) {
	now := a.opt.Now()
	pos := now.Add(-delay).UnixMilli()
	recs, err := a.Range(pos, now.UnixMilli()+1)
	if err != nil {
		return 0, err
	}
	if len(recs) == 0 {
		return 0, ErrNotRecorded
	}
	lastStart := recs[0].Start - 1
	pos = recs[0].Start
	var total int64
	tick := time.NewTicker(min(100*time.Millisecond, max(lead/2, 10*time.Millisecond)))
	defer tick.Stop()
	lastSent := time.Now()
	for {
		wait := a.Wait()
		due := a.opt.Now().Add(lead - delay).UnixMilli()
		recs, err := a.Range(pos, due+1)
		if err != nil {
			return total, err
		}
		i := 0
		for i < len(recs) && recs[i].Start <= lastStart {
			i++
		}
		recs = recs[i:]
		if len(recs) > 0 {
			n, err := a.Copy(w, recs)
			total += n
			if err != nil {
				return total, err
			}
			last := recs[len(recs)-1]
			lastStart, pos = last.Start, last.End()
			lastSent = time.Now()
			continue
		}
		if time.Since(lastSent) >= idle {
			return total, nil
		}
		select {
		case <-ctx.Done():
			return total, ctx.Err()
		case <-wait:
		case <-tick.C:
		}
	}
}
