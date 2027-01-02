package record

import (
	"context"
	"errors"
	"hash/crc32"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// ErrDiskFull ends a recording: the disk reached the stop level.
var ErrDiskFull = errors.New("record: disk full, recording stopped")

// writer cuts a channel's output into GOP records. It reads the channel
// buffer like the HLS segmenter: every record starts at a start point (PAT,
// PMT, keyframe), so any record can be played on its own.
type writer struct {
	a   *Archive
	opt *Options
	ok  func() bool // the disk allows writing
	// leaves: the recording goes on in another process (Store.Leave)
	leaves *atomic.Bool

	first     bool // nothing written in this session yet
	lastSkips int
	lastData  int64 // wall ms of the last data (this or an earlier session)
	disc      bool  // the next GOP gets a discontinuity

	open     bool
	gop      Rec
	haveDTS  bool
	firstDTS int64
	lastDTS  int64
	frameDur int64
	segMedia int64 // media of the open segment so far (90 kHz)
	segWall  int64

	lastStart   int64 // Start of the last GOP (this or an earlier session)
	pendingHole *Hole // the hole before the open GOP

	pmtSec ts.Section
	pmtRaw []byte
	keyPID uint16
}

// lateStart: a start point read more than this many ms after it came counts
// from when it came.
const lateStart = 100

func newWriter(a *Archive, ok func() bool) *writer {
	_, _, last := a.seqs()
	return &writer{a: a, opt: a.opt, ok: ok, first: true, lastData: last, lastStart: last, disc: true, frameDur: 3600}
}

// run records from rd until ctx ends, the reader ends (the channel
// stopped) or the disk is full.
// The caller has attached the writer to the archive.
func (w *writer) run(ctx context.Context, rd *buffer.Reader) error {
	defer w.stop()
	buf := make([]byte, 348*ts.PacketSize)
	for {
		n, mark, err := rd.ReadMarked(ctx, buf, 500*time.Millisecond)
		switch {
		case errors.Is(err, buffer.ErrIdle):
			if err := w.idle(w.opt.Now().UnixMilli()); err != nil {
				return err
			}
			continue
		case err != nil:
			return err
		}
		if err := w.write(buf[:n], mark, rd.Skips, w.opt.Now().UnixMilli()); err != nil {
			return err
		}
	}
}

// stop commits the open GOP and closes the chunk. At an update of the agent
// the next process records that GOP from its start on (Store.Leave).
func (w *writer) stop() {
	if w.open && w.leaves != nil && w.leaves.Load() && w.a.cutData(w.gop.Off) == nil {
		w.open = false
	}
	if w.open {
		if err := w.closeGOP(w.lastData, true); err != nil {
			w.opt.Log.Warn("record: last GOP not committed", "channel", w.a.id, "err", err)
		}
	}
	if err := w.a.endChunk(); err != nil {
		w.opt.Log.Warn("record: closing chunk", "channel", w.a.id, "err", err)
	}
}

// idle is called while no data comes (at now, unix ms): once the pause is a
// hole the open GOP is committed and its segment closed, so the playlists
// can list it and the gap after it.
func (w *writer) idle(now int64) error {
	if !w.open || now-w.lastData <= w.opt.HoleMin.Milliseconds() {
		return nil
	}
	w.disc = true
	return w.closeGOP(w.lastData, true)
}

// write takes one ReadMarked result read at now (unix ms).
func (w *writer) write(b []byte, mark buffer.Mark, skips int, now int64) error {
	if skips != w.lastSkips { // the reader fell behind and jumped: data is missing
		w.lastSkips = skips
		if w.open {
			if err := w.closeGOP(w.lastData, true); err != nil {
				return err
			}
		}
		w.disc = true
	}
	if mark.Start {
		start := now
		if at := mark.At.UnixMilli(); !mark.At.IsZero() && now-at > lateStart && now-at < w.opt.MaxGOP.Milliseconds() {
			start = at // it was in the buffer already
		}
		if err := w.startGOP(mark, start); err != nil {
			return err
		}
	}
	if !w.open {
		return nil
	}
	if err := w.a.writeData(b); err != nil {
		return err
	}
	w.gop.Size += int64(len(b))
	w.gop.Sum = crc32.Update(w.gop.Sum, castagnoli, b)
	w.lastData = now
	for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
		w.scan(b[i : i+ts.PacketSize])
	}
	if now-w.gop.Start > w.opt.MaxGOP.Milliseconds() { // a GOP without end: keep what came, wait for the next start
		if err := w.closeGOP(now, true); err != nil {
			return err
		}
		w.disc = true
	}
	return nil
}

// startGOP closes the open GOP and opens the next one at a start point.
func (w *writer) startGOP(mark buffer.Mark, now int64) error {
	hole := !w.first && now-w.lastData > w.opt.HoleMin.Milliseconds()
	var h *Hole
	if w.lastData > 0 && now-w.lastData > w.opt.HoleMin.Milliseconds() {
		h = &Hole{From: w.lastData, To: now}
	}
	if w.open {
		end := now
		if hole {
			end = w.lastData
		}
		id := w.a.curID()
		next := hole || mark.Joint || w.disc || id == 0 || now-id >= w.opt.ChunkSpan.Milliseconds() // the next GOP starts a segment
		if err := w.closeGOP(end, next); err != nil {
			return err
		}
	}
	if !w.ok() {
		return ErrDiskFull
	}
	disc := w.disc || mark.Joint || h != nil
	newChunk := false
	if id := w.a.curID(); id == 0 || now-id >= w.opt.ChunkSpan.Milliseconds() {
		if id != 0 {
			if err := w.a.endChunk(); err != nil {
				return err
			}
		}
		if err := w.a.beginChunk(now); err != nil {
			return err
		}
		newChunk = true
	}
	// the wall clock may step back (NTP, a resumed VM): start times only go up
	now = max(now, w.lastStart+1)
	seq, discSeq, lastEnd := w.a.seqs()
	if !newChunk && !disc && !w.segFull() {
		seq-- // the GOP joins the open segment
	}
	if h != nil && lastEnd > 0 && now > lastEnd {
		// the hole's gap entries take the numbers before this segment's, so
		// a playlist can list the hole and keep every number stable
		seq += uint64(gapCount(now-lastEnd, w.opt.gapMs()))
	}
	flags := uint16(0)
	if disc {
		flags |= FlagDisc
		discSeq++
	}
	if newChunk || disc || w.segFull() {
		flags |= FlagSegStart
		w.segMedia, w.segWall = 0, 0
	}
	w.lastStart = now
	w.gop = Rec{Start: now, Off: w.a.curOff(), Seq: seq, DiscSeq: discSeq, Flags: flags}
	w.pendingHole = h
	w.open, w.haveDTS, w.disc, w.first = true, false, false, false
	return nil
}

// segFull: the open segment is long enough; the next GOP starts a new one.
func (w *writer) segFull() bool {
	min := w.opt.MinSegment
	if w.segMedia > 0 {
		return w.segMedia >= int64(min)*ts.ClockHz/int64(time.Second)
	}
	return w.segWall >= min.Milliseconds()
}

// closeGOP commits the open GOP; end is the wall time it lasted to; last:
// the next GOP starts a new segment (else it joins this one unless the
// segment is long enough).
func (w *writer) closeGOP(end int64, last bool) error {
	w.open = false
	r := w.gop
	if r.Size == 0 {
		return nil
	}
	r.Wall = max(end-r.Start, 1)
	if w.haveDTS {
		r.Media = ts.Diff(w.lastDTS, w.firstDTS) + w.frameDur
	}
	w.segMedia += r.Media
	w.segWall += r.Wall
	h := w.pendingHole
	w.pendingHole = nil
	return w.a.commit(r, h, last || w.segFull())
}

// scan follows the PMT (to know the key stream) and the key stream's DTS.
func (w *writer) scan(p []byte) {
	pid := ts.PID(p)
	if pid == norm.OutPMTPID {
		if sec, ok := w.pmtSec.Write(p); ok && string(sec) != string(w.pmtRaw) {
			if m, ok := ts.ParsePMT(sec); ok {
				w.pmtRaw = append(w.pmtRaw[:0], sec...)
				w.keyPID = 0
				for _, st := range m.Streams {
					if ts.IsVideo(st.Type) {
						w.keyPID = st.PID
						break
					}
					if w.keyPID == 0 && ts.IsAudio(st) {
						w.keyPID = st.PID
					}
				}
			}
		}
		return
	}
	if pid != w.keyPID || pid == 0 || !ts.PUSI(p) {
		return
	}
	if _, dts, ok := ts.PESTimes(p); ok {
		if w.haveDTS {
			if d := ts.Diff(dts, w.lastDTS); d > 0 && d < ts.ClockHz {
				w.frameDur = d
			}
		} else {
			w.firstDTS, w.haveDTS = dts, true
		}
		w.lastDTS = dts
	}
}

// gapCount is how many gap entries a hole of ms milliseconds gets.
func gapCount(ms, gapMs int64) int64 {
	if ms <= 0 {
		return 0
	}
	return (ms + gapMs - 1) / gapMs
}
