package agent

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/hls"
	"github.com/IPTVOS/iptvos/internal/engine/logring"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// How well a viewer's connection keeps up (the report's LagMS, StartMS,
// NeedBytes, Late and Missed), from what the server knows anyway. Nothing is
// measured while data goes out: an MPEG-TS connection only leaves its reader
// here once, and the report asks the reader how far behind it is and how much
// there was to read; an HLS session notes one number per segment request.

// tsReader is the reader of an MPEG-TS connection and where it began.
type tsReader struct {
	rd    *buffer.Reader
	card  atomic.Pointer[buffer.Reader] // what it reads while a card shows (card_view.go)
	made  int64                         // the output's packets when it began
	start time.Duration                 // how far behind the newest data it began (its start buffer)
}

// noteReader keeps the reader of a session's MPEG-TS connection until the
// connection ends (the returned func). It is called before the first read.
func (l *LB) noteReader(sid string, rd *buffer.Reader) func() {
	if l == nil || sid == "" || rd == nil {
		return func() {}
	}
	tr := &tsReader{rd: rd, made: rd.Made(), start: rd.Behind()}
	l.readers.Store(sid, tr)
	return func() { l.readers.CompareAndDelete(sid, tr) }
}

// keptQuality is the same of a viewer the process before an update still
// serves, as that one tells it (kept.go).
type keptQuality struct {
	Lag   int64 `json:"lag,omitempty"`
	Start int64 `json:"start,omitempty"`
	Need  int64 `json:"need,omitempty"`
}

// readsFrom notes that the connection of a session reads rd now: a card's copy
// of the channel, where it is as close to the newest data as before, or the
// channel again.
func (l *LB) readsFrom(sid string, rd *buffer.Reader) {
	if l == nil {
		return
	}
	if v, ok := l.readers.Load(sid); ok {
		tr := v.(*tsReader)
		if rd == tr.rd {
			rd = nil
		}
		tr.card.Store(rd)
	}
}

// segQuality is an HLS session's segment requests.
type segQuality struct {
	last   atomic.Uint64 // the newest segment it asked for
	lagMS  atomic.Int64  // how old that one was then, against the newest
	late   atomic.Int32
	missed atomic.Int32
}

// lateSegments: a request this many segments behind the newest one is late.
// A player keeps about three segments; one that asks for the fifth from the
// end is about to lose its place in the playlist.
const lateSegments = 4

// maxMissed is what one jump counts at most (a player that was away for
// minutes did not lose hundreds of segments one by one).
const maxMissed = 10

func (l *LB) segQ(sid string) *segQuality {
	q, ok := l.segq.Load(sid)
	if !ok {
		q, _ = l.segq.LoadOrStore(sid, &segQuality{})
	}
	return q.(*segQuality)
}

// noteSegment: session sid asked for segment seq of an output in state st.
func (l *LB) noteSegment(sid string, seq uint64, st hls.Status) {
	if l == nil || !validSID(sid) || st.Segments == 0 {
		return
	}
	newest := st.MediaSequence + uint64(st.Segments) - 1
	if seq > newest {
		return
	}
	q := l.segQ(sid)
	last := q.last.Load()
	if seq <= last { // the same segment again (a range request), or an older one
		return
	}
	q.last.Store(seq)
	behind := newest - seq
	secs := st.SegmentSeconds
	if secs <= 0 {
		secs = float64(st.TargetDuration)
	}
	q.lagMS.Store(int64(float64(behind) * secs * 1000))
	if behind >= lateSegments {
		q.late.Add(1)
	}
	if last != 0 && seq > last+1 {
		q.missed.Add(int32(min(seq-last-1, maxMissed)))
	}
}

// noteSegmentGone: session sid asked for a segment that is deleted already.
func (l *LB) noteSegmentGone(sid string) {
	if l == nil || !validSID(sid) {
		return
	}
	l.segQ(sid).missed.Add(1)
}

// qualityReport fills a session's part of the report (l.mu not needed).
func (l *LB) qualityReport(rs *uplink.ReportSession) {
	if v, ok := l.readers.Load(rs.Session); ok {
		tr := v.(*tsReader)
		rd := tr.rd
		if c := tr.card.Load(); c != nil {
			rd = c
		}
		rs.LagMS, rs.StartMS = rd.Behind().Milliseconds(), tr.start.Milliseconds()
		rs.NeedBytes = (tr.rd.Made() - tr.made) * ts.PacketSize
		return
	}
	if v, ok := l.keptq.Load(rs.Session); ok {
		q := v.(keptQuality)
		rs.LagMS, rs.StartMS, rs.NeedBytes = q.Lag, q.Start, q.Need
		return
	}
	if q, ok := l.segq.Load(rs.Session); ok {
		q := q.(*segQuality)
		rs.LagMS, rs.Late, rs.Missed = q.lagMS.Load(), int(q.late.Load()), int(q.missed.Load())
	}
}

// ---- the agent's log for the panel -------------------------------------------

// SetLogRing gives the agent the ring its log is kept in (logring.Handler):
// Main may ask for its last lines (MsgLogs). Without one the report does not
// say Logs and Main does not ask.
func (a *Agent) SetLogRing(r *logring.Ring) { a.logRing.Store(r) }

// answerLogs sends Main the lines it asked for.
func (l *LB) answerLogs(req *uplink.LogsRequest) {
	ring := l.a.logRing.Load()
	if req == nil || req.Ref == "" || ring == nil {
		return
	}
	lines := ring.Read(logring.Filter{Level: req.Level, Contains: req.Contains, Limit: min(req.Limit, uplink.MaxLogLines)})
	ans := uplink.LogsAnswer{Ref: req.Ref, Lines: make([]uplink.LogLine, len(lines))}
	for i, ln := range lines {
		ans.Lines[i] = uplink.LogLine{At: ln.At, Level: ln.Level, Text: ln.Text}
	}
	go func() { // never holds up the control stream
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = l.client.Logs(ctx, ans)
	}()
}
