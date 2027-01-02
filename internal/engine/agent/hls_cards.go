package agent

// A card for HLS viewers. A live segment is the channel's own bytes between
// two of its start points, and the carded stream has a start point wherever
// the variant made a keyframe at one of them. So the carded stream is kept as
// one file per part (start point to start point, in the HLS directory), and
// a segment that lies wholly inside a show is, for the show's lines, the
// parts of the same span put together once: the same sequence number, the
// same length, the same timestamps, so the channel's playlist serves
// everybody and nothing is marked as a discontinuity. Segments at the edges
// of a show stay the channel's own: an HLS viewer sees the card for whole
// segments only.

import (
	"context"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/card"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/hls"
)

const (
	cardSegmentWait = card.PaceLeave   // a request waits this long for the variant to reach its segment
	cardFilesLinger = 40 * time.Second // the files outlive the show: players ask late
)

// cardHLS is a show's carded stream as files.
type cardHLS struct {
	dir   string
	ended bool // hlsEnd ran (the show's own goroutine)

	mu     sync.Mutex
	parts  []cardPart // oldest first
	cur    *os.File
	from   int64 // the channel's position of the first start point viewers could enter at
	to     int64 // the channel's position where the show ended (0: it runs)
	made   map[uint64]string
	notify chan struct{}
	saw    map[uint64]hlsSeen // by line
	failed bool
}

// hlsSeen is how much of the card a line got, up to segment last.
type hlsSeen struct {
	last uint64
	d    time.Duration
}

// cardPart is the carded stream from one start point to the next.
type cardPart struct {
	at   int64 // the channel's position of the start point
	path string
}

// hlsTee has the merger write the carded stream's parts while the channel
// has an HLS output (nobody else can ask for a segment); the returned func
// ends that.
func (j *cardJob) hlsTee(mg *card.Merger, ch *channel.Channel, seq0 int64) func() {
	a := j.m.a
	if a.hls.running(j.id) == nil {
		return func() {}
	}
	rd, unhold, ok := ch.ReaderAt(seq0)
	if !ok {
		return func() {}
	}
	dir := filepath.Join(a.hls.dir, hlsDirName(j.id+"-card"+strconv.FormatUint(j.show.ID, 10)))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		unhold()
		return func() {}
	}
	h := &cardHLS{dir: dir, from: math.MaxInt64, made: map[uint64]string{}, saw: map[uint64]hlsSeen{}, notify: make(chan struct{})}
	j.hls = h
	j.m.lingering.Add(1)
	mg.Beside(rd, func(p []byte, start bool, at int64) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.failed || h.to != 0 {
			return
		}
		if start {
			if h.cur != nil {
				_ = h.cur.Close()
				h.cur = nil
			}
			if end, over := mg.End(); over && at >= end { // the show ended: the part before was its last
				h.to = at
				close(h.notify)
				h.notify = make(chan struct{})
				return
			}
			name := filepath.Join(dir, "p"+strconv.FormatInt(at, 10)+".ts")
			f, err := os.Create(name)
			if err != nil {
				h.failed = true
				return
			}
			h.cur = f
			h.parts = append(h.parts, cardPart{at, name})
			close(h.notify)
			h.notify = make(chan struct{})
		}
		if h.cur != nil {
			if _, err := h.cur.Write(p); err != nil {
				h.failed = true
			}
		}
	})
	return func() {
		unhold()
		j.hlsEnd()
	}
}

// hlsFrom notes where the show begins for viewers: the parts before it were
// the variant's start.
func (j *cardJob) hlsFrom(at int64) {
	if h := j.hls; h != nil {
		h.mu.Lock()
		h.from = at
		h.mu.Unlock()
	}
}

// hlsEnd closes the show's files and removes them a while later.
func (j *cardJob) hlsEnd() {
	h := j.hls
	if h == nil || h.ended {
		return
	}
	h.ended = true
	h.mu.Lock()
	if h.cur != nil {
		_ = h.cur.Close()
		h.cur = nil
	}
	if h.to == 0 {
		h.to = -1 // no part after the last one: it is not complete
	}
	close(h.notify)
	h.notify = make(chan struct{})
	h.mu.Unlock()
	m := j.m
	m.mu.Lock()
	m.past = append(m.past, j)
	m.mu.Unlock()
	time.AfterFunc(m.filesLinger, func() {
		m.mu.Lock()
		for i, p := range m.past {
			if p == j {
				m.past = append(m.past[:i], m.past[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
		m.lingering.Add(-1)
		_ = os.RemoveAll(h.dir)
	})
}

// segment returns the file of the carded segment of the channel's bytes
// [at, end), making it from the parts; "" when the show does not cover the
// whole of it. It waits a moment for the variant to come that far.
func (h *cardHLS) segment(ctx context.Context, seq uint64, at, end int64) string {
	t := time.NewTimer(cardSegmentWait)
	defer t.Stop()
	for {
		h.mu.Lock()
		if name, ok := h.made[seq]; ok {
			h.mu.Unlock()
			return name
		}
		first, last, complete := -1, -1, false
		for i, p := range h.parts {
			switch {
			case p.at == at:
				first = i
			case p.at > at && p.at < end:
				last = i
			case p.at == end:
				complete = true
			}
		}
		if first >= 0 && last < first {
			last = first
		}
		complete = complete || h.to == end
		gone := h.failed || at < h.from || first < 0 && (len(h.parts) > 0 && h.parts[len(h.parts)-1].at > at || h.to != 0) ||
			h.to != 0 && !complete
		if gone {
			h.mu.Unlock()
			return ""
		}
		if first >= 0 && complete {
			name, err := joinParts(h.dir, seq, h.parts[first:last+1])
			if err != nil {
				name = ""
			} else {
				h.made[seq] = name
			}
			h.mu.Unlock()
			return name
		}
		wait := h.notify
		h.mu.Unlock()
		select {
		case <-wait:
		case <-t.C:
			return ""
		case <-ctx.Done():
			return ""
		}
	}
}

// joinParts writes the parts one after another into the segment's file.
func joinParts(dir string, seq uint64, parts []cardPart) (string, error) {
	name := filepath.Join(dir, "s"+strconv.FormatUint(seq, 10)+".ts")
	out, err := os.Create(name + ".tmp")
	if err != nil {
		return "", err
	}
	for _, p := range parts {
		f, err := os.Open(p.path)
		if err == nil {
			_, err = io.Copy(out, f)
			f.Close()
		}
		if err != nil {
			out.Close()
			os.Remove(name + ".tmp")
			return "", err
		}
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return name, os.Rename(name+".tmp", name)
}

// serveCardSegment serves segment seq of channel id with the card a show
// has for line; false: the line has none for it (the channel's own segment
// is served).
func (a *Agent) serveCardSegment(w http.ResponseWriter, r *http.Request, id, sid string, line, seq uint64, out *hls.Output) bool {
	m := a.cards
	if m.active.Load() == 0 && m.lingering.Load() == 0 {
		return false
	}
	if ss, ok := a.lb.sess.Touch(sid, a.tab().configs[id].Num, peerIP(r)); !ok || time.Since(ss.Started) < m.minWatch {
		return false // a channel start, a zap
	}
	m.mu.Lock()
	var shows []*cardJob
	if j := m.jobs[id]; j != nil {
		shows = append(shows, j)
	}
	for _, j := range m.past {
		if j.id == id {
			shows = append(shows, j)
		}
	}
	m.mu.Unlock()
	for _, j := range shows {
		if _, ok := j.lines[line]; !ok || j.hls == nil || j.merger.Load() == nil {
			continue
		}
		at, end, ok := out.Span(seq)
		if _, marked := a.markOn(id); !ok || marked { // a marked channel keeps its marks: no card over HLS
			return false
		}
		name := j.hls.segment(r.Context(), seq, at, end)
		if name == "" {
			continue
		}
		f, err := os.Open(name)
		if err != nil {
			continue
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			continue
		}
		st := out.Status()
		j.hls.mu.Lock()
		sn := j.hls.saw[line]
		if seq > sn.last {
			sn.last, sn.d = seq, sn.d+time.Duration(st.SegmentSeconds*float64(time.Second))
			j.hls.saw[line] = sn
		}
		enough := sn.d >= j.sight
		j.hls.mu.Unlock()
		if enough {
			j.sawBy(line)
		}
		w.Header().Set("Content-Type", "video/mp2t")
		w.Header().Set("Cache-Control", "private, max-age="+strconv.Itoa(2*st.Segments*st.TargetDuration))
		cw := &countWriter{ResponseWriter: w}
		http.ServeContent(cw, r, "", fi.ModTime(), f)
		if o := a.tab().bytesOut[id]; o != nil {
			o.Add(uint64(cw.n))
		}
		if a.lb != nil && validSID(sid) {
			a.lb.addSent(sid, cw.n)
			a.lb.noteQuality(sid, "") // the copy is of the channel, no lower quality
		}
		return true
	}
	return false
}
