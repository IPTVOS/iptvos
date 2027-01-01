package record

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// chunk is one pair of files: <id>.ts (the GOPs, back to back) and
// <id>.idx (one record per GOP). id is the wall time (unix ms) of its first
// start point.
type chunk struct {
	id       int64
	first    int64 // Start of the first record
	last     int64 // End of the last record
	firstSeq uint64
	lastSeq  uint64
	bytes    int64
	n        int
	open     bool  // the recorder writes to it
	recs     []Rec // kept in memory while open
}

func (c *chunk) add(r Rec) {
	if c.n == 0 {
		c.first, c.firstSeq = r.Start, r.Seq
	}
	c.last, c.lastSeq = r.End(), r.Seq
	c.bytes = r.Off + r.Size
	c.n++
}

// Hole is a span without recording, unix ms.
type Hole struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

// maxHoles is how many holes an archive remembers (newest kept).
const maxHoles = 1000

// Archive is one channel's recording on disk.
type Archive struct {
	clock clockWatch // for the deletion by age (mu)
	id    string
	dir   string
	opt   *Options

	mu        sync.Mutex
	chunks    []*chunk // oldest first
	cur       *chunk   // open chunk, nil when not recording
	tsf, idxf *os.File
	nextSeq   uint64
	discSeq   uint32
	holes     []Hole
	notify    chan struct{}
	retention int64 // ms; 0: kept until disk pressure
	num       uint64
	active    bool  // its channel is recorded on this node (Store.Use)
	writing   bool  // a writer is attached
	lastData  int64 // wall ms of the last data written
	segDone   bool  // the last segment takes no more GOPs
	target    int   // EXT-X-TARGETDURATION (s): only goes up while the archive lives
	pruned    uint64

	cacheMu sync.Mutex
	cache   map[int64][]Rec // records of recently read closed chunks (they never change)
	cacheQ  []int64
}

// cachedChunks is how many closed chunks' records an archive keeps in memory.
const cachedChunks = 6

// closedRecs returns the records of a closed chunk (cached: delayed viewers
// and playlists read the same chunks again and again).
func (a *Archive) closedRecs(id int64) ([]Rec, error) {
	a.cacheMu.Lock()
	recs, ok := a.cache[id]
	a.cacheMu.Unlock()
	if ok {
		return recs, nil
	}
	recs, _, err := readIndex(a.path(id, ".idx"), id, -1)
	if err != nil {
		return nil, err
	}
	a.cacheMu.Lock()
	defer a.cacheMu.Unlock()
	if a.cache == nil {
		a.cache = map[int64][]Rec{}
	}
	if _, ok := a.cache[id]; !ok {
		a.cache[id] = recs
		a.cacheQ = append(a.cacheQ, id)
		for len(a.cacheQ) > cachedChunks {
			delete(a.cache, a.cacheQ[0])
			a.cacheQ = a.cacheQ[1:]
		}
	}
	return recs, nil
}

// openArchive loads (and repairs) the archive in dir.
func openArchive(dir, id string, opt *Options) (*Archive, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	a := &Archive{id: id, dir: dir, opt: opt, notify: make(chan struct{}), target: opt.minTarget(),
		retention: maxRetentionMs}
	if m, ok := readMeta(dir); ok {
		a.retention, a.num = m.RetentionMs, m.Num
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	ids := map[int64]bool{}
	for _, e := range ents {
		name := e.Name()
		base, ext := strings.TrimSuffix(name, filepath.Ext(name)), filepath.Ext(name)
		n, err := strconv.ParseInt(base, 10, 64)
		if err != nil || (ext != ".ts" && ext != ".idx") {
			continue
		}
		ids[n] = true
	}
	sorted := make([]int64, 0, len(ids))
	for n := range ids {
		sorted = append(sorted, n)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	var prev *Rec
	var lost lostSeqs // records dropped at recovery whose numbers may have been handed out
	for _, n := range sorted {
		recs, l, err := recoverChunk(a.path(n, ".ts"), a.path(n, ".idx"), n)
		lost.add(l)
		if err != nil {
			opt.Log.Warn("record: chunk dropped", "channel", id, "chunk", n, "err", err)
			continue
		}
		if len(recs) == 0 {
			continue
		}
		c := &chunk{id: n}
		for i := range recs {
			r := recs[i]
			if i == 0 && prev != nil && r.Seq <= prev.Seq { // not newer than the chunk before: drop the chunk
				opt.Log.Warn("record: chunk out of order dropped", "channel", id, "chunk", n)
				c = nil
				break
			}
			c.add(r)
			if prev != nil && r.Start-prev.End() > opt.HoleMin.Milliseconds() {
				a.holes = append(a.holes, Hole{From: prev.End(), To: r.Start})
			}
			prev = &recs[i]
		}
		if c == nil {
			a.removeFiles(n)
			continue
		}
		for _, sg := range Segments(recs) { // a chunk starts a new segment
			a.target = max(a.target, sg.ceilSeconds())
		}
		a.chunks = append(a.chunks, c)
		if len(a.holes) > maxHoles {
			a.holes = a.holes[len(a.holes)-maxHoles:]
		}
		a.nextSeq, a.discSeq = prev.Seq+1, prev.DiscSeq
		a.lastData = prev.End()
	}
	// segment numbers of dropped records may have been handed out (a player
	// or cache may hold them): never reuse them for other bytes. A process
	// crash drops only the GOP being written, which had no number yet; when
	// numbers may be lost unread (a power loss), 1000 are skipped.
	if lost.known && lost.max >= a.nextSeq {
		a.nextSeq = lost.max + 1
	}
	if lost.unknown {
		a.nextSeq += 1000
	}
	return a, nil
}

func (a *Archive) path(id int64, ext string) string {
	return filepath.Join(a.dir, strconv.FormatInt(id, 10)+ext)
}

func (a *Archive) removeFiles(id int64) {
	a.cacheMu.Lock()
	delete(a.cache, id)
	a.cacheMu.Unlock()
	_ = os.Remove(a.path(id, ".ts"))
	_ = os.Remove(a.path(id, ".idx"))
}

// ID is the channel id.
func (a *Archive) ID() string { return a.id }

// SetRetention sets how long recordings are kept (0: until disk pressure);
// it is kept in the archive's directory, so it holds after a restart and
// after the channel stopped being recorded here.
func (a *Archive) SetRetention(ms int64) {
	a.mu.Lock()
	n := a.num
	a.mu.Unlock()
	a.setMeta(ms, n)
}

// setMeta sets the retention and the channel number and writes them when
// they changed.
func (a *Archive) setMeta(retention int64, num uint64) {
	a.mu.Lock()
	changed := a.retention != retention || a.num != num
	a.retention, a.num = retention, num
	a.mu.Unlock()
	if changed {
		if err := writeMeta(a.dir, archiveMeta{RetentionMs: retention, Num: num}); err != nil {
			a.opt.Log.Warn("record: archive settings not saved", "channel", a.id, "err", err)
		}
	}
}

// Num is the channel's number as last set (0: not known).
func (a *Archive) Num() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.num
}

// Retention is how long recordings are kept in ms (0: until disk pressure).
func (a *Archive) Retention() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.retention
}

// Wait returns a channel closed when the next record is added.
func (a *Archive) Wait() <-chan struct{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.notify
}

// --- writer side (one writer at a time) ---

var errBusy = errors.New("record: the archive has a writer")

func (a *Archive) attach() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.writing {
		return errBusy
	}
	a.writing = true
	return nil
}

func (a *Archive) detach() {
	a.mu.Lock()
	a.writing = false
	a.mu.Unlock()
}

// beginChunk opens a new chunk for a GOP starting at start (unix ms).
func (a *Archive) beginChunk(start int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	id := start
	if n := len(a.chunks); n > 0 && id <= a.chunks[n-1].id {
		id = a.chunks[n-1].id + 1
	}
	tsf, err := os.OpenFile(a.path(id, ".ts"), os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return err
	}
	idxf, err := os.OpenFile(a.path(id, ".idx"), os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		tsf.Close()
		_ = os.Remove(a.path(id, ".ts"))
		return err
	}
	if _, err := idxf.Write(indexHeader()); err != nil {
		tsf.Close()
		idxf.Close()
		a.removeFiles(id)
		return err
	}
	a.tsf, a.idxf = tsf, idxf
	a.cur = &chunk{id: id, open: true}
	a.chunks = append(a.chunks, a.cur)
	return nil
}

// endChunk syncs and closes the open chunk; an empty one is removed.
func (a *Archive) endChunk() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.cur
	if c == nil {
		return nil
	}
	// the data and the records reach the disk before the seal, so a sealed
	// chunk need not be checked after a power loss
	err := errors.Join(a.tsf.Sync(), a.idxf.Sync())
	if err == nil && c.n > 0 {
		if err = appendRec(a.idxf, sealRec(c.bytes)); err == nil {
			err = a.idxf.Sync()
		}
	}
	err = errors.Join(err, a.tsf.Close(), a.idxf.Close())
	a.tsf, a.idxf, a.cur = nil, nil, nil
	c.open, c.recs = false, nil
	if c.n == 0 {
		a.removeFiles(c.id)
		a.dropChunk(c)
	}
	return err
}

func (a *Archive) dropChunk(c *chunk) {
	for i, x := range a.chunks {
		if x == c {
			a.chunks = append(a.chunks[:i], a.chunks[i+1:]...)
			return
		}
	}
}

// curBytes is the size of the open chunk's TS file.
func (a *Archive) curOff() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cur == nil {
		return 0
	}
	return a.cur.bytes
}

func (a *Archive) curID() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cur == nil {
		return 0
	}
	return a.cur.id
}

// writeData appends TS bytes to the open chunk (they become readable with
// the record that covers them).
func (a *Archive) writeData(b []byte) error {
	_, err := a.tsf.Write(b)
	return err
}

// cutData drops TS bytes after off (a GOP that is not recorded after all).
func (a *Archive) cutData(off int64) error {
	return a.tsf.Truncate(off)
}

// commit adds the record of a written GOP; segDone: its segment takes no
// more GOPs.
func (a *Archive) commit(r Rec, hole *Hole, segDone bool) error {
	if err := appendRec(a.idxf, r); err != nil {
		return err
	}
	a.mu.Lock()
	r.Chunk = a.cur.id
	a.cur.add(r)
	a.cur.recs = append(a.cur.recs, r)
	a.segDone = segDone
	i := len(a.cur.recs) - 1
	for i > 0 && a.cur.recs[i-1].Seq == r.Seq {
		i--
	}
	if sg := Segments(a.cur.recs[i:]); len(sg) == 1 {
		a.target = max(a.target, sg[0].ceilSeconds())
	}
	a.nextSeq, a.discSeq = r.Seq+1, r.DiscSeq
	a.lastData = r.End()
	if hole != nil {
		a.holes = append(a.holes, *hole)
		if len(a.holes) > maxHoles {
			a.holes = a.holes[len(a.holes)-maxHoles:]
		}
	}
	close(a.notify)
	a.notify = make(chan struct{})
	a.mu.Unlock()
	return nil
}

func (a *Archive) seqs() (next uint64, disc uint32, lastEnd int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.nextSeq, a.discSeq, a.lastData
}

// --- reader side ---

// Range returns the records that overlap [from, to) (unix ms), oldest
// first: the first one is the GOP whose keyframe is the nearest at or
// before from, unless from lies in a hole.
func (a *Archive) Range(from, to int64) ([]Rec, error) {
	a.mu.Lock()
	type part struct {
		id   int64
		recs []Rec
	}
	var parts []part
	for _, c := range a.chunks {
		if c.n == 0 || c.first >= to || c.last <= from {
			continue
		}
		if c.open {
			parts = append(parts, part{id: c.id, recs: append([]Rec(nil), c.recs...)})
		} else {
			parts = append(parts, part{id: c.id})
		}
	}
	a.mu.Unlock()
	var out []Rec
	for _, p := range parts {
		recs := p.recs
		if recs == nil {
			var err error
			if recs, err = a.closedRecs(p.id); err != nil {
				if errors.Is(err, os.ErrNotExist) { // pruned meanwhile
					continue
				}
				return nil, err
			}
		}
		for _, r := range recs {
			if r.Start < to && r.End() > from {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

// Segment returns the records of HLS segment seq; complete is false while
// more GOPs may still join it.
func (a *Archive) Segment(seq uint64) (recs []Rec, complete bool, err error) {
	a.mu.Lock()
	var c *chunk
	for _, x := range a.chunks {
		if x.n > 0 && x.firstSeq <= seq && seq <= x.lastSeq {
			c = x
			break
		}
	}
	if c == nil {
		a.mu.Unlock()
		return nil, false, os.ErrNotExist
	}
	id, open := c.id, c.open
	var all []Rec
	if open {
		all = append([]Rec(nil), c.recs...)
	}
	lastSeq, done := c.lastSeq, a.segDone
	a.mu.Unlock()
	if !open {
		if all, err = a.closedRecs(id); err != nil {
			return nil, false, err
		}
	}
	for _, r := range all {
		if r.Seq == seq {
			recs = append(recs, r)
		}
	}
	if len(recs) == 0 {
		return nil, false, os.ErrNotExist
	}
	return recs, !open || seq < lastSeq || done, nil
}

// Copy writes the TS bytes of recs (in order) to w.
func (a *Archive) Copy(w io.Writer, recs []Rec) (int64, error) {
	var total int64
	var f *os.File
	var fid int64
	defer func() {
		if f != nil {
			f.Close()
		}
	}()
	for _, r := range recs {
		if f == nil || fid != r.Chunk {
			if f != nil {
				f.Close()
			}
			var err error
			if f, err = os.Open(a.path(r.Chunk, ".ts")); err != nil {
				return total, err
			}
			fid = r.Chunk
		}
		n, err := io.Copy(w, io.NewSectionReader(f, r.Off, r.Size))
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// attached reports whether a writer is attached.
func (a *Archive) attached() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.writing
}

// Live reports whether a writer is recording now: one attached and data
// within the last staleMs.
func (a *Archive) Live(now, staleMs int64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.writing && now-a.lastData <= staleMs
}

// Span is the archive's first and last recorded time (unix ms); ok is false
// when it is empty.
func (a *Archive) Span() (first, last int64, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.chunks {
		if c.n > 0 {
			if !ok {
				first, ok = c.first, true
			}
			last = c.last
		}
	}
	return first, last, ok
}

// ArchiveStatus is a snapshot of an archive.
type ArchiveStatus struct {
	ID        string `json:"id"`
	Recording bool   `json:"recording"`
	First     int64  `json:"first,omitempty"` // unix ms
	Last      int64  `json:"last,omitempty"`
	Bytes     int64  `json:"bytes"`
	Chunks    int    `json:"chunks"`
	Holes     []Hole `json:"holes,omitempty"` // inside the archive, oldest first
	HoleMs    int64  `json:"hole_ms"`
	Pruned    uint64 `json:"pruned_chunks"` // deleted for disk space (not by age)
	// RetentionMs is how long its chunks are kept (0: until disk pressure);
	// Num the channel's number (0: not known).
	RetentionMs int64  `json:"retention_ms"`
	Num         uint64 `json:"num,omitempty"`
}

// Status returns a snapshot; holes are those inside the archive span.
func (a *Archive) Status() ArchiveStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := ArchiveStatus{ID: a.id, Recording: a.writing, Pruned: a.pruned, RetentionMs: a.retention, Num: a.num}
	for _, c := range a.chunks {
		if c.n == 0 {
			continue
		}
		if s.Chunks == 0 {
			s.First = c.first
		}
		s.Last = c.last
		s.Bytes += c.bytes
		s.Chunks++
	}
	for _, h := range a.holes {
		if h.To > s.First {
			s.Holes = append(s.Holes, h)
			s.HoleMs += h.To - max(h.From, s.First)
		}
	}
	return s
}

// --- retention ---

// clockWatch notices a step of the server's clock: what looks old by a clock
// that has just jumped may not be.
type clockWatch struct {
	wall int64     // unix ms at the last look
	mono time.Time // and by the monotonic clock
	hold time.Time // no deletion by age until then
}

const (
	clockStep = 10 * time.Minute
	clockHold = 6 * time.Hour // time to notice and correct it
)

func (c *clockWatch) steady(now int64, mono time.Time) bool {
	if !c.mono.IsZero() {
		d := time.Duration(now-c.wall)*time.Millisecond - mono.Sub(c.mono)
		if d > clockStep || d < -clockStep {
			c.hold = mono.Add(clockHold)
		}
	}
	c.wall, c.mono = now, mono
	return !mono.Before(c.hold)
}

// pruneOld deletes closed chunks that ended before cutoff (unix ms).
func (a *Archive) pruneOld(now int64) (n int, bytes int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.retention <= 0 {
		return 0, 0
	}
	if !a.clock.steady(now, time.Now()) {
		return 0, 0
	}
	cutoff := now - a.retention
	for len(a.chunks) > 0 {
		c := a.chunks[0]
		if c.open || c.last > cutoff {
			break
		}
		a.removeFiles(c.id)
		a.chunks = a.chunks[1:]
		n++
		bytes += c.bytes
	}
	a.trimHoles()
	return n, bytes
}

// removable: not recorded here, no writer and nothing left (Store.Check
// then removes it).
func (a *Archive) removable() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active || a.writing {
		return false
	}
	for _, c := range a.chunks {
		if c.n > 0 || c.open {
			return false
		}
	}
	return true
}

// oldest is the first record time of the oldest closed chunk.
func (a *Archive) oldest() (int64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.chunks) == 0 || a.chunks[0].open {
		return 0, false
	}
	return a.chunks[0].first, true
}

// dropOldest deletes the oldest closed chunk (disk pressure).
func (a *Archive) dropOldest() (int64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.chunks) == 0 || a.chunks[0].open {
		return 0, false
	}
	c := a.chunks[0]
	a.removeFiles(c.id)
	a.chunks = a.chunks[1:]
	a.pruned++
	a.trimHoles()
	return c.bytes, true
}

func (a *Archive) trimHoles() {
	first := int64(-1)
	for _, c := range a.chunks {
		if c.n > 0 {
			first = c.first
			break
		}
	}
	i := 0
	for i < len(a.holes) && (first < 0 || a.holes[i].To <= first) {
		i++
	}
	a.holes = a.holes[i:]
}

func (a *Archive) String() string { return fmt.Sprintf("archive %s", a.id) }

// chunkRecs returns the records of chunk c (a.mu not held by the caller;
// open and recs were read under it).
func (a *Archive) chunkRecs(id int64, open []Rec) ([]Rec, bool, error) {
	if open != nil {
		return open, true, nil
	}
	recs, err := a.closedRecs(id)
	if errors.Is(err, os.ErrNotExist) { // pruned meanwhile
		return nil, false, nil
	}
	return recs, err == nil, err
}

// before returns the newest record that starts at or before pos (unix ms),
// however far back.
func (a *Archive) before(pos int64) (Rec, bool, error) {
	a.mu.Lock()
	var id int64
	var open []Rec
	found := false
	for i := len(a.chunks) - 1; i >= 0; i-- {
		if c := a.chunks[i]; c.n > 0 && c.first <= pos {
			id, found = c.id, true
			if c.open {
				open = append([]Rec(nil), c.recs...)
			}
			break
		}
	}
	a.mu.Unlock()
	if !found {
		return Rec{}, false, nil
	}
	recs, ok, err := a.chunkRecs(id, open)
	if !ok {
		return Rec{}, false, err
	}
	for i := len(recs) - 1; i >= 0; i-- {
		if recs[i].Start <= pos {
			return recs[i], true, nil
		}
	}
	return Rec{}, false, nil
}

// after returns the first record of a segment numbered above seq.
func (a *Archive) after(seq uint64) (Rec, bool, error) {
	a.mu.Lock()
	var id int64
	var open []Rec
	found := false
	for _, c := range a.chunks {
		if c.n > 0 && c.lastSeq > seq {
			id, found = c.id, true
			if c.open {
				open = append([]Rec(nil), c.recs...)
			}
			break
		}
	}
	a.mu.Unlock()
	if !found {
		return Rec{}, false, nil
	}
	recs, ok, err := a.chunkRecs(id, open)
	if !ok {
		return Rec{}, false, err
	}
	for _, r := range recs {
		if r.Seq > seq {
			return r, true, nil
		}
	}
	return Rec{}, false, nil
}
