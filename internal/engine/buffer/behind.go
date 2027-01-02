package buffer

import "time"

// Behind tells how far behind the buffer's newest data the reader is, in
// time: the age of the data it reads next, 0 when it has read everything.
// It is an estimate between two start points. Anyone may call it (the
// report does, every few seconds); reading itself does nothing for it.
func (r *Reader) Behind() time.Duration {
	b := r.b
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || r.seq >= b.next || r.seq < b.first {
		return 0 // nothing waits, or its place is gone: the next read jumps to the newest start point
	}
	now := b.now()
	// the start points around the reader's place: it lies between from
	// (at fromAt) and to (at toAt; the newest data, now)
	from, fromAt := b.first, time.Time{}
	to, toAt := b.next, now
	for _, s := range b.starts {
		if s.seq <= r.seq {
			from, fromAt = s.seq, s.at
		} else {
			to, toAt = s.seq, s.at
			break
		}
	}
	if fromAt.IsZero() { // before the oldest start point: at least as old as that one
		if len(b.starts) == 0 {
			return 0
		}
		return max(0, now.Sub(b.starts[0].at))
	}
	at := fromAt
	if to > from {
		at = fromAt.Add(time.Duration(float64(toAt.Sub(fromAt)) * float64(r.seq-from) / float64(to-from)))
	}
	return max(0, now.Sub(at))
}

// Made is how many packets the buffer got so far: the channel's output as
// r's viewer is to receive it, whatever the source sends beside it.
func (r *Reader) Made() int64 { return r.b.Seq() }
