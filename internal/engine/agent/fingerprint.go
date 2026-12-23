package agent

// The fingerprint (#108, owner decision K-224) in LB mode.
//
// Invisible mark: for a channel whose fingerprint option is on (Main's
// Channel.Fingerprint), every viewer's output carries its line's mark
// (package fpmark), signed with this server's mark key from Main's
// `fingerprint` message. It is added per viewer as the bytes are written: the
// channel, its buffer and its HLS segment files stay the same for everyone,
// and a channel without the option costs nothing. MPEG-TS viewers are marked
// at every keyframe and every 5 s; an HLS segment is marked once, at its
// start (a keyframe), with the segment's time, so every request of it,
// Range requests included, gets the same bytes. Turning the option on or
// off takes effect for the viewers already watching. Minute Delay viewers
// (MPEG-TS) are marked too. Not marked: relays to other servers (the mark is
// the viewer's), catch-up and the Minute Delay's HLS (archive files), and a
// Direct Stream channel (the source's bytes pass untouched).
//
// Visible fingerprint: an overlay of Main's list puts a text into the
// picture for one line on one channel (overlay.go).

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/fpmark"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// FingerprintConfig is the "fingerprint" block of the agent config.
type FingerprintConfig struct {
	// MaxOverlays is how many visible-fingerprint encodes may run at once
	// on this server (default 4; -1: none). A line beyond it gets the
	// channel without the text, and Main shows it as refused.
	MaxOverlays int `json:"max_overlays,omitempty"`
}

// ovKey names a visible fingerprint: a line on a channel (Main's numbers).
type ovKey struct{ line, ch uint64 }

// fpState is Main's fingerprint state on this server; never changed after
// it is stored.
type fpState struct {
	lb       uint32
	key      []byte
	overlays map[ovKey]fpmark.Overlay
}

// applyFingerprint takes Main's `fingerprint` message. The sessions of a
// line whose visible fingerprint on a channel started, changed or ended are
// ended, so its players come back to the new picture (they reconnect
// through the panel, as after Main's soft close).
func (l *LB) applyFingerprint(f *uplink.Fingerprints) {
	st := &fpState{lb: l.id.LB, overlays: map[ovKey]fpmark.Overlay{}}
	if f != nil {
		st.key = bytes.Clone(f.Key)
		for _, o := range f.Overlays {
			c, err := fpmark.Overlay{Text: o.Text, Size: o.Size, Pos: o.Pos, Opacity: o.Opacity, Period: o.Period, Visible: o.Visible}.Clean()
			if err != nil || o.Line == 0 || o.Channel == 0 {
				l.log.Warn("visible fingerprint from Main left out", "line", o.Line, "channel", o.Channel, "err", err)
				continue
			}
			st.overlays[ovKey{o.Line, o.Channel}] = c
		}
	}
	old := l.fp.Swap(st)
	var before map[ovKey]fpmark.Overlay
	if old != nil {
		before = old.overlays
	}
	changed := map[ovKey]bool{}
	for k, o := range st.overlays {
		if b, ok := before[k]; !ok || b != o {
			changed[k] = true
		}
	}
	for k := range before {
		if _, ok := st.overlays[k]; !ok {
			changed[k] = true
		}
	}
	l.a.ov.sync(st.overlays)
	if len(changed) == 0 {
		return
	}
	n := 0
	for _, s := range l.sess.Snapshot() {
		if changed[ovKey{s.Line, s.Channel}] {
			l.endSession(s.ID)
			n++
		}
	}
	l.log.Info("visible fingerprints from Main applied", "overlays", len(st.overlays), "changed", len(changed), "sessions_ended", n)
}

// fingerprint returns Main's state; nil before the first message or
// standalone.
func (a *Agent) fingerprint() *fpState {
	if a.lb == nil {
		return nil
	}
	return a.lb.fp.Load()
}

// markOn tells whether the viewers of channel id are marked now, with the
// state that signs.
func (a *Agent) markOn(id string) (*fpState, bool) {
	st := a.fingerprint()
	return st, st != nil && len(st.key) > 0 && a.tab().configs[id].Fingerprint
}

// viewerMark marks one MPEG-TS viewer's output.
type viewerMark struct {
	segmentAt time.Time
	seq       uint64
	a         *Agent
	id        string
	num       uint64
	line      uint64
	m         *fpmark.Marker
	key       []byte
	counted   uint64
	out       []byte
}

// viewerMark returns the marker of a viewer of channel id watching for
// line; nil when nothing can mark it (standalone, no line).
func (a *Agent) viewerMark(id string, line uint64) *viewerMark {
	if a.lb == nil || line == 0 {
		return nil
	}
	return &viewerMark{a: a, id: id, line: line, num: a.tab().configs[id].Num}
}

// apply returns b with the mark when the channel's option is on. The result
// is valid until the next call.
func (v *viewerMark) apply(b []byte) []byte {
	if v == nil {
		return b
	}
	st, on := v.a.markOn(v.id)
	if v.m == nil {
		if !on {
			return b
		}
		v.m = fpmark.NewMarker(fpmark.NewSigner(st.key, st.lb), v.line, v.num)
		if !v.segmentAt.IsZero() {
			v.m.Now = func() time.Time { return v.segmentAt }
			v.m.Limit = 1
			v.m.SetCCOffset(uint8(v.seq))
		}
		v.key = st.key
	} else if on && !bytes.Equal(v.key, st.key) {
		v.m.SetSigner(fpmark.NewSigner(st.key, st.lb))
		v.key = st.key
	}
	v.m.Pause = !on // the counters it moved stay moved
	v.out = v.m.Append(v.out[:0], b)
	if d := v.m.Inserted - v.counted; d > 0 {
		v.a.fpMarks.Add(d)
		v.counted = v.m.Inserted
	}
	return v.out
}

var segBufs = sync.Pool{New: func() any { b := make([]byte, 0, 4<<20); return &b }}

// serveMarkedSegment serves an HLS segment file with line's mark when the
// channel's option is on; false: the caller serves the file as it is.
func (a *Agent) serveMarkedSegment(w http.ResponseWriter, r *http.Request, id string, line, seq uint64, f *os.File, fi os.FileInfo) (int64, bool) {
	st, on := a.markOn(id)
	if !on || line == 0 || fi.Size() > 64<<20 {
		return 0, false
	}
	in := segBufs.Get().(*[]byte)
	defer segBufs.Put(in)
	out := segBufs.Get().(*[]byte)
	defer segBufs.Put(out)
	buf := bytes.NewBuffer((*in)[:0])
	if _, err := buf.ReadFrom(f); err != nil {
		return 0, false
	}
	*in = buf.Bytes()
	m := fpmark.NewMarker(fpmark.NewSigner(st.key, st.lb), line, a.tab().configs[id].Num)
	at := fi.ModTime()
	m.Now = func() time.Time { return at }
	m.Limit = 1
	m.SetCCOffset(uint8(seq)) // one mark per segment: segment n continues n-1's counters
	*out = m.Append((*out)[:0], *in)
	a.fpMarks.Add(m.Inserted)
	cw := &countWriter{ResponseWriter: w}
	http.ServeContent(cw, r, "", at, bytes.NewReader(*out))
	return cw.n, true
}

// markWriter marks what goes to w (MPEG-TS in pieces of any size: a
// partial packet waits for its rest).
type markWriter struct {
	w     io.Writer
	v     *viewerMark
	carry []byte
}

func (m *markWriter) Write(p []byte) (int, error) {
	b := p
	if len(m.carry) > 0 {
		m.carry = append(m.carry, p...)
		b = m.carry
	}
	whole := len(b) / ts.PacketSize * ts.PacketSize
	if whole > 0 {
		if _, err := m.w.Write(m.v.apply(b[:whole])); err != nil {
			return 0, err
		}
	}
	m.carry = append(m.carry[:0], b[whole:]...)
	return len(p), nil
}

// sessionLine is the line of LB session sid (0: none).
func (a *Agent) sessionLine(sid string) uint64 {
	if a.lb == nil || sid == "" {
		return 0
	}
	for _, s := range a.lb.sess.Snapshot() {
		if s.ID == sid {
			return s.Line
		}
	}
	return 0
}
