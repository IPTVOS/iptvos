// Package record is the stream engine's recording: catch-up (timeshift) and
// Minute Delay. A recorder is one more reader of a channel's buffer, never a
// second connection to its source.
//
// On disk, per channel, the output is kept in chunks: <id>.ts holds whole
// GOPs back to back, each starting at a start point (PAT, PMT, keyframe);
// <id>.idx holds a header and one fixed-size record per GOP (wall time,
// offset, size, durations, HLS segment number, flags, CRC-32C of the GOP's
// data, CRC of the record). The index is append-only and written after the
// GOP's data. A chunk that is closed is synced and then sealed (a last
// record that says so); after a crash an unsealed chunk's data is checked
// against the CRCs and the chunk is cut back to its last intact record, so
// data a power loss left zeroed or torn is never served. Chunks are deleted
// whole: by age (the channel's timeshift days) and, under disk pressure,
// oldest first across all channels.
//
// An archive keeps its retention and channel number in archive.json. When
// its channel is no longer recorded on the node (moved to another server,
// catch-up turned off, channel removed) the archive stays and can still be
// served; its chunks expire by that retention (365 days when it is not
// known) or go earlier under disk pressure, and the empty archive is
// removed.
//
// Disk rules: at WarnPct used a warning (status and metrics); at PrunePct, or
// with less than FloorBytes free, the oldest chunks go regardless of age; at
// StopPct, or below the floor with nothing left to delete, recording stops
// (Writable is false; imports must check it too). Imports to the same disk
// wait from the prune level on (CatchupFirst): they would push recordings
// out. Only the recording directory is touched.
package record

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
)

// Options of a store.
type Options struct {
	Now        func() time.Time
	ChunkSpan  time.Duration // a new chunk this often (default 10 min)
	HoleMin    time.Duration // a pause in the data longer than this is a hole (default 3 s)
	MinSegment time.Duration // GOPs are joined into one HLS segment while shorter (default 4 s)
	MaxGOP     time.Duration // a GOP longer than this is cut off (default 30 s)
	Log        *slog.Logger
	Disk       DiskOptions
}

// DiskOptions are the disk thresholds.
type DiskOptions struct {
	WarnPct    float64       // default 85
	PrunePct   float64       // default 92
	StopPct    float64       // default 97
	FloorBytes uint64        // default 5 GB
	Every      time.Duration // check interval (default 10 s)
	Usage      UsageFunc     // default: the file system of the directory
}

// Usage is a file system's size and free space in bytes.
type Usage struct {
	Total uint64
	Free  uint64
}

// UsedPct is the used share in percent.
func (u Usage) UsedPct() float64 {
	if u.Total == 0 {
		return 0
	}
	return float64(u.Total-min(u.Free, u.Total)) * 100 / float64(u.Total)
}

// UsageFunc measures the file system that holds dir.
type UsageFunc func(dir string) (Usage, error)

func (o Options) withDefaults() Options {
	if o.Now == nil {
		o.Now = time.Now
	}
	d := func(v *time.Duration, def time.Duration) {
		if *v <= 0 {
			*v = def
		}
	}
	d(&o.ChunkSpan, 10*time.Minute)
	d(&o.HoleMin, 3*time.Second)
	d(&o.MinSegment, 4*time.Second)
	d(&o.MaxGOP, 30*time.Second)
	d(&o.Disk.Every, 10*time.Second)
	f := func(v *float64, def float64) {
		if *v <= 0 {
			*v = def
		}
	}
	f(&o.Disk.WarnPct, 85)
	f(&o.Disk.PrunePct, 92)
	f(&o.Disk.StopPct, 97)
	if o.Disk.FloorBytes == 0 {
		o.Disk.FloorBytes = 5 << 30
	}
	if o.Disk.Usage == nil {
		o.Disk.Usage = DiskUsage
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return o
}

// gapMs is the length of a gap entry in a playlist: a hole of H ms gets
// ceil(H / gapMs) of them (1.5 × MinSegment: 6 s by default, below the
// lowest target duration).
func (o *Options) gapMs() int64 { return o.MinSegment.Milliseconds() * 3 / 2 }

// minTarget is the lowest EXT-X-TARGETDURATION in seconds: twice the
// joining length (a segment is GOPs joined while shorter than MinSegment,
// plus one GOP), so it rarely has to go up.
func (o *Options) minTarget() int {
	return max(1, int((2*o.MinSegment+time.Second-1)/time.Second))
}

// Level is the disk state.
type Level int

// Disk levels.
const (
	LevelOK    Level = iota
	LevelWarn        // WarnPct reached
	LevelPrune       // PrunePct reached or below the floor: oldest catch-up deleted
	LevelStop        // StopPct reached, or below the floor with nothing left to delete: no recording
)

func (l Level) String() string {
	return [...]string{"ok", "warn", "prune", "stop"}[l]
}

// DiskStatus is the last disk check.
type DiskStatus struct {
	Dir       string    `json:"dir"`
	Total     uint64    `json:"total_bytes"`
	Free      uint64    `json:"free_bytes"`
	UsedPct   float64   `json:"used_pct"`
	Level     string    `json:"level"`
	WarnPct   float64   `json:"warn_pct"`
	PrunePct  float64   `json:"prune_pct"`
	StopPct   float64   `json:"stop_pct"`
	Floor     uint64    `json:"floor_bytes"`
	Pruned    uint64    `json:"pruned_chunks"` // deleted for space since the start
	Expired   uint64    `json:"expired_chunks"`
	CheckedAt time.Time `json:"checked_at"`
	Err       string    `json:"error,omitempty"`
}

// Store is a node's recording directory.
type Store struct {
	dir string
	opt Options

	mu       sync.Mutex
	archives map[string]*Archive
	level    Level
	last     DiskStatus
	pruned   uint64
	expired  uint64
	futile   futile
	first    bool        // CatchupFirst
	leaves   atomic.Bool // Leave
}

// futile: deleting a chunk freed nothing (something else fills the disk, a
// snapshot or an open file keeps the space): the next one waits, longer each
// time, or until there is more free space after all.
type futile struct {
	free  uint64 // after that deletion
	wait  time.Duration
	until time.Time
}

const (
	futileWait    = 10 * time.Minute
	futileMaxWait = 6 * time.Hour
)

// Open opens (and repairs) every archive in dir.
func Open(dir string, opt Options) (*Store, error) {
	opt = opt.withDefaults()
	if d := opt.Disk; !(0 < d.WarnPct && d.WarnPct <= d.PrunePct && d.PrunePct < d.StopPct && d.StopPct <= 100) {
		return nil, fmt.Errorf("record: disk thresholds must be 0 < warn ≤ prune < stop ≤ 100 (got %g, %g, %g)", d.WarnPct, d.PrunePct, d.StopPct)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, opt: opt, archives: map[string]*Archive{}}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if _, err := s.Archive(e.Name()); err != nil { // not a channel's archive: left alone
			opt.Log.Warn("record: directory skipped", "dir", e.Name(), "err", err)
		}
	}
	s.Check()
	return s, nil
}

// Archive returns the archive of channel id, opening it on first use.
func (s *Store) Archive(id string) (*Archive, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.archiveLocked(id)
}

func (s *Store) archiveLocked(id string) (*Archive, error) {
	if a := s.archives[id]; a != nil {
		return a, nil
	}
	if id == "" || strings.ContainsAny(id, "/\\. ") {
		return nil, os.ErrInvalid
	}
	a, err := openArchive(filepath.Join(s.dir, id), id, &s.opt)
	if err != nil {
		return nil, err
	}
	s.archives[id] = a
	return a, nil
}

// Use returns the archive of a channel recorded on this node, opening it on
// first use, and sets its retention (ms) and channel number. An archive in
// use is never removed.
func (s *Store) Use(id string, retentionMs int64, num uint64) (*Archive, error) {
	s.mu.Lock()
	a, err := s.archiveLocked(id)
	if err == nil {
		a.mu.Lock()
		a.active = true
		a.mu.Unlock()
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	a.setMeta(retentionMs, num)
	return a, nil
}

// Release marks channel id as no longer recorded on this node: its archive
// stays (it can still be served) and keeps its retention; once its chunks
// have expired (or were deleted for space) the archive is removed.
func (s *Store) Release(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.archives[id]; a != nil {
		a.mu.Lock()
		a.active = false
		a.mu.Unlock()
	}
}

// Archives returns every archive, by id.
func (s *Store) Archives() []*Archive {
	out := s.list()
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// ByNum returns the archive of channel number num (0: none).
func (s *Store) ByNum(num uint64) *Archive {
	if num == 0 {
		return nil
	}
	for _, a := range s.Archives() {
		if a.Num() == num {
			return a
		}
	}
	return nil
}

// Lookup returns the archive of id if it exists.
func (s *Store) Lookup(id string) *Archive {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.archives[id]
}

// Writable reports whether recording (and importing) may write now.
func (s *Store) Writable() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.level < LevelStop
}

// CatchupFirst reports that whatever else is written to this disk now costs
// catch-up: its recordings are being deleted for space. Imports wait then. It
// stays so until there is clearly room again (importRoom), or no recording
// is left to lose.
func (s *Store) CatchupFirst() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.first
}

// importRoom is how far below the prune level and above the floor the disk
// must be for imports to go on, in percent of it.
const importRoom = 2

func (s *Store) recorded() bool {
	for _, a := range s.list() {
		if _, ok := a.oldest(); ok {
			return true
		}
	}
	return false
}

// Disk returns the last disk check.
func (s *Store) Disk() DiskStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.last
	d.Pruned, d.Expired = s.pruned, s.expired
	return d
}

// Now is the store's clock.
func (s *Store) Now() time.Time { return s.opt.Now() }

// Options returns the store's options (defaults applied).
func (s *Store) Options() Options { return s.opt }

// Run checks the disk and the retention every Disk.Every until ctx ends.
func (s *Store) Run(ctx context.Context) {
	t := time.NewTicker(s.opt.Disk.Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Check()
		}
	}
}

func (s *Store) list() []*Archive {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Archive, 0, len(s.archives))
	for _, a := range s.archives {
		out = append(out, a)
	}
	return out
}

// Check applies the retention, measures the disk, deletes the oldest
// chunks while it is over the prune level or below the floor, and sets the
// level.
func (s *Store) Check() Level {
	now := s.opt.Now().UnixMilli()
	for _, a := range s.list() {
		if n, _ := a.pruneOld(now); n > 0 {
			s.mu.Lock()
			s.expired += uint64(n)
			s.mu.Unlock()
		}
	}
	s.removeEmpty()
	o := s.opt.Disk
	u, err := o.Usage(s.dir)
	pressed := func(u Usage) bool { return u.UsedPct() >= o.PrunePct || u.Free < o.FloorBytes }
	s.mu.Lock()
	stuck, first := s.futile, s.first
	s.mu.Unlock()
	first = first || err == nil && pressed(u)
	if err == nil && (!pressed(u) || u.Free > stuck.free) {
		stuck = futile{}
	}
	for err == nil && pressed(u) && !s.opt.Now().Before(stuck.until) {
		if !s.dropOldest() {
			break
		}
		prev := u.Free
		if u, err = o.Usage(s.dir); err == nil && u.Free <= prev {
			// do not wipe every archive for nothing
			stuck.wait = min(max(2*stuck.wait, futileWait), futileMaxWait)
			stuck.free, stuck.until = u.Free, s.opt.Now().Add(stuck.wait)
			s.opt.Log.Warn("ALARM record: deleting catch-up frees no space", "dir", s.dir, "used_pct", u.UsedPct(), "next_try_in", stuck.wait.String())
			break
		}
		stuck = futile{}
	}
	st := DiskStatus{Dir: s.dir, WarnPct: o.WarnPct, PrunePct: o.PrunePct, StopPct: o.StopPct, Floor: o.FloorBytes,
		CheckedAt: s.opt.Now()}
	lvl := LevelOK
	if err != nil {
		st.Err = err.Error()
		lvl = LevelStop // a disk that cannot be measured is not written to
	} else {
		st.Total, st.Free, st.UsedPct = u.Total, u.Free, u.UsedPct()
		switch {
		case u.UsedPct() >= o.StopPct || u.Free < o.FloorBytes:
			lvl = LevelStop
		case u.UsedPct() >= o.PrunePct:
			lvl = LevelPrune
		case u.UsedPct() >= o.WarnPct:
			lvl = LevelWarn
		}
	}
	if err == nil && u.UsedPct() < o.PrunePct-importRoom && u.Free >= o.FloorBytes+u.Total/100*importRoom || !s.recorded() {
		first = false
	}
	st.Level = lvl.String()
	s.mu.Lock()
	if lvl != s.level {
		s.opt.Log.Warn("record: disk level", "dir", s.dir, "level", lvl.String(), "used_pct", st.UsedPct, "free", st.Free)
	}
	s.level, s.last, s.futile, s.first = lvl, st, stuck, first
	s.mu.Unlock()
	return lvl
}

// removeEmpty removes the archives that are not recorded here and have
// nothing left: their settings file and their directory (when empty).
func (s *Store) removeEmpty() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, a := range s.archives {
		if !a.removable() {
			continue
		}
		delete(s.archives, id)
		_ = os.Remove(filepath.Join(a.dir, metaFile))
		if err := os.Remove(a.dir); err != nil && !os.IsNotExist(err) {
			s.opt.Log.Warn("record: directory of an expired archive left", "channel", id, "err", err)
		}
		s.opt.Log.Info("record: archive of a channel no longer recorded here expired", "channel", id)
	}
}

// dropOldest deletes the oldest closed chunk of any channel.
func (s *Store) dropOldest() bool {
	var best *Archive
	var bestT int64
	for _, a := range s.list() {
		if t, ok := a.oldest(); ok && (best == nil || t < bestT) {
			best, bestT = a, t
		}
	}
	if best == nil {
		return false
	}
	if _, ok := best.dropOldest(); !ok {
		return false
	}
	s.mu.Lock()
	s.pruned++
	s.mu.Unlock()
	s.opt.Log.Warn("record: oldest catch-up deleted for disk space", "channel", best.id, "from", time.UnixMilli(bestT).UTC())
	return true
}

// Leave tells the store that its recordings go on in another process, which
// has the open GOP of each from its start on: they end before it. Call it
// before their contexts end.
func (s *Store) Leave() { s.leaves.Store(true) }

// Record records rd (a reader of the channel buffer) into channel id's
// archive until ctx ends, the reader ends (the channel stopped) or the disk
// is full (ErrDiskFull). One recording per channel at a time.
func (s *Store) Record(ctx context.Context, id string, rd *buffer.Reader) error {
	if !s.Writable() {
		return ErrDiskFull
	}
	// the archive is taken and the writer attached at once, so an archive
	// just released is not removed in between
	s.mu.Lock()
	a, err := s.archiveLocked(id)
	if err == nil {
		err = a.attach()
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	defer a.detach()
	w := newWriter(a, s.Writable)
	w.leaves = &s.leaves
	return w.run(ctx, rd)
}
