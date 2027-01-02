// Package prepared makes the copies of library files that 24/7 channels
// play instead of a file in another format than theirs: the same picture and
// sound with the channel's video and audio codec and the audio tracks the
// channel carries. A stream that has the codec already is copied, another
// one is encoded, once, in the background: one copy at a time in the lowest
// class of the node's FFmpeg slots (after variants and imports), at the
// import's low priority, and never while the disk is full. Nothing is
// converted while a channel plays.
//
// Main names every copy it needs (Set, the whole list, in the order they are
// to be made). A copy is a file beside the library file, named by its key;
// what is in it follows from the key alone, so channels with the same format
// share it. All copies together take Limit bytes at most. One Main no longer
// names is kept for a day (Keep), in case the channel's settings are changed
// back, and goes at once when another one needs the room, the oldest first.
// One whose library file is gone goes with it (it lies in that file's
// directory).
package prepared

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
)

// Spec is one copy Main asks for (uplink.VODCopy).
type Spec struct {
	File, Key    string
	Video, Audio string
	Tracks       []int
	Have         bool // Main takes it for ready
}

func (s Spec) id() string { return s.File + "/" + s.Key }

// States.
const (
	Queued   = "queued"
	Building = "building"
	Ready    = "ready"
	Failed   = "failed"
	NoRoom   = "no_room" // the copies take what they may already
)

// State is what a copy is now (uplink.VODCopyState).
type State struct {
	File, Key, State string
	Percent          int
	Size, DurationMS int64
	Error            string
}

// Meta is playout.<key>.json beside a ready copy.
type Meta struct {
	Size       int64 `json:"size"`
	DurationMS int64 `json:"duration_ms"`
}

// Manager makes and keeps the copies of a home node's files.
type Manager struct {
	Library string // the import's library directory (<id>/vod.mp4)
	R       *ffx.Runner
	Slots   *ffx.Slots
	Log     *slog.Logger
	// Source is what is in library file id; false: this node has no such
	// ready file.
	Source func(id string) (ffx.Probe, bool)
	// Writable: the disk has room to write (nil: always). Wait: other work
	// on the disk comes first (nil: never).
	Writable, Wait func() bool
	// Room checks that the disk has room for a copy of about size bytes
	// (nil: not checked).
	Room func(size int64) error
	// Limit is how many bytes all copies may take (nil, or 0: any number).
	Limit func() int64
	// Keep is how long a copy no channel needs stays (default a day).
	Keep time.Duration
	// Changed is called when a copy became ready or failed.
	Changed func()
	// RetryAfter is how long a failed copy waits for its next try (default
	// 10 min); each further one waits twice as long, at most a day.
	RetryAfter time.Duration
	// Make makes the copy of src at dst (nil: FFmpeg); tests set it.
	Make func(ctx context.Context, src, dst string, s Spec, p ffx.Probe, percent func(int)) error

	once   sync.Once
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	kick   chan struct{} // for the builder
	look   chan struct{} // for the sweeper
	tone   sync.Once
	canMap bool // FFmpeg can make an HDR picture an ordinary one

	mu      sync.Mutex
	set     bool // Main sent a list: before, nothing is made and nothing deleted
	want    []Spec
	jobs    map[string]*job
	looked  map[string]bool    // the copies of the list the disk was looked at for
	used    int64              // what the copies take
	limit   int64              // what they may (Limit, as the last look at the disk found it)
	spare   []spare            // the ones no channel needs, the oldest first
	running string             // the copy being made
	stop    context.CancelFunc // ends it
}

// spare is a copy no channel needs, since a time.
type spare struct {
	file, key string
	size      int64
	since     time.Time
}

type job struct {
	state   string
	percent int
	meta    Meta
	err     string
	failed  time.Time
	tries   int
}

func (m *Manager) init() {
	m.once.Do(func() {
		m.ctx, m.cancel = context.WithCancel(context.Background())
		m.jobs, m.looked = map[string]*job{}, map[string]bool{}
		m.kick, m.look = make(chan struct{}, 1), make(chan struct{}, 1)
		if m.Log == nil {
			m.Log = slog.Default()
		}
		if m.Slots == nil {
			m.Slots = ffx.NewSlots(1, 1)
		}
		if m.RetryAfter <= 0 {
			m.RetryAfter = 10 * time.Minute
		}
		if m.Keep <= 0 {
			m.Keep = 24 * time.Hour
		}
		m.wg.Add(2)
		go m.run()
		go m.watch()
	})
}

// Close stops the copy being made (it starts over with the next list).
func (m *Manager) Close() {
	m.init()
	m.cancel()
	m.wg.Wait()
}

// valid: a spec this node can keep as a file.
func valid(s Spec) bool {
	if !source.CopyKey(s.Key) || s.File == "" || len(s.File) > 128 || len(s.Tracks) > source.MaxPlayoutAudio {
		return false
	}
	for _, c := range s.File { // a library file id: it becomes a part of a path
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Set is Main's whole list: the copies to have, in the order to make them.
// One being made that is not in it is stopped.
func (m *Manager) Set(list []Spec) {
	m.init()
	var want []Spec
	seen := map[string]bool{}
	for _, s := range list {
		if !valid(s) || seen[s.id()] {
			continue
		}
		seen[s.id()] = true
		want = append(want, s)
	}
	m.mu.Lock()
	same := m.set && slices.EqualFunc(m.want, want, func(a, b Spec) bool {
		return a.id() == b.id() && a.Video == b.Video && a.Audio == b.Audio && slices.Equal(a.Tracks, b.Tracks)
	})
	m.set, m.want = true, want
	if !same {
		for id, j := range m.jobs {
			if !seen[id] {
				if j.state == Ready { // from now on no channel needs it: the disk keeps since when
					file, key, _ := strings.Cut(id, "/")
					now := time.Now()
					_ = os.Chtimes(m.metaPath(file, key), now, now)
				}
				delete(m.jobs, id)
			}
		}
		for id := range m.looked {
			if !seen[id] {
				delete(m.looked, id)
			}
		}
		if m.running != "" && !seen[m.running] && m.stop != nil {
			m.stop()
		}
	}
	m.mu.Unlock()
	if !same {
		wake(m.look)
	}
}

func wake(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func (m *Manager) path(file, key string) string {
	return filepath.Join(m.Library, file, "playout."+key+".mp4")
}

func (m *Manager) metaPath(file, key string) string {
	return filepath.Join(m.Library, file, "playout."+key+".json")
}

// onDisk reads a ready copy's metadata.
func (m *Manager) onDisk(file, key string) (Meta, bool) {
	b, err := os.ReadFile(m.metaPath(file, key))
	if err != nil {
		return Meta{}, false
	}
	var meta Meta
	if json.Unmarshal(b, &meta) != nil {
		return Meta{}, false
	}
	if st, err := os.Stat(m.path(file, key)); err != nil || st.Size() != meta.Size {
		return Meta{}, false
	}
	return meta, true
}

// Path is where the ready copy key of library file id is.
func (m *Manager) Path(file, key string) (string, bool) {
	if !valid(Spec{File: file, Key: key}) {
		return "", false
	}
	if _, ok := m.onDisk(file, key); !ok {
		return "", false
	}
	return m.path(file, key), true
}

// States reports the copies Main asked for: those that are not ready (the
// ones Main takes for ready first, then the one being made, the failed and
// the waiting ones; at most max) and the ready ones Main does not have yet.
// One the disk was not looked at for yet (right after a start) is not
// reported: nothing is known of it, and Main keeps what it knows.
func (m *Manager) States(max int) []State {
	m.init()
	m.mu.Lock()
	defer m.mu.Unlock()
	var lost, building, failed, queued, ready []State
	for _, s := range m.want {
		st := State{File: s.File, Key: s.Key, State: Queued}
		if j := m.jobs[s.id()]; j == nil && !m.looked[s.id()] {
			continue
		} else if j != nil {
			st.State, st.Percent, st.Size, st.DurationMS, st.Error = j.state, j.percent, j.meta.Size, j.meta.DurationMS, j.err
		}
		switch {
		case st.State == Ready && !s.Have:
			ready = append(ready, st)
		case st.State == Ready:
		case s.Have:
			lost = append(lost, st)
		case st.State == Building:
			building = append(building, st)
		case st.State == Failed || st.State == NoRoom:
			failed = append(failed, st)
		default:
			queued = append(queued, st)
		}
	}
	out := append(append(append(lost, building...), failed...), queued...)
	if len(out) > max {
		out = out[:max]
	}
	return append(out, ready...)
}

// Usage is what the copies take, and what they may (0: any number).
func (m *Manager) Usage() (used, limit int64) {
	m.init()
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.used, m.limit
}

// run makes the copies, one at a time.
func (m *Manager) run() {
	defer m.wg.Done()
	for {
		if m.next() {
			continue
		}
		select {
		case <-m.ctx.Done():
			return
		case <-m.kick:
		case <-time.After(30 * time.Second): // a failed copy's next try, a disk that has room again
		}
	}
}

// watch looks at the disk after every new list and now and then (a copy that
// was lost is made again), also while a copy is being made.
func (m *Manager) watch() {
	defer m.wg.Done()
	check := time.NewTicker(5 * time.Minute)
	defer check.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-m.look:
		case <-check.C:
		}
		m.sweep()
		wake(m.kick)
	}
}

// sweep looks at what is on the disk: the copies that are there, what they
// take, and the ones the list does not name, which go after a while.
func (m *Manager) sweep() {
	m.mu.Lock()
	if !m.set {
		m.mu.Unlock()
		return
	}
	want := slices.Clone(m.want)
	m.mu.Unlock()
	named := map[string]bool{}
	for _, s := range want {
		id := s.id()
		named[id] = true
		meta, ok := m.onDisk(s.File, s.Key)
		m.mu.Lock()
		j := m.jobs[id]
		if !ok && j != nil && j.state == Ready { // made a moment ago, or lost
			if meta, ok = m.onDisk(s.File, s.Key); !ok {
				delete(m.jobs, id)
			}
		}
		if ok && id != m.running && (j == nil || j.state != Ready) {
			m.jobs[id] = &job{state: Ready, meta: meta}
		}
		m.looked[id] = true
		m.mu.Unlock()
	}
	var used int64
	var spares []spare
	now := time.Now()
	for _, pat := range []string{"playout.*.mp4", ".playout.*.part"} {
		found, _ := filepath.Glob(filepath.Join(m.Library, "*", pat))
		for _, p := range found {
			base := strings.TrimPrefix(filepath.Base(p), ".")
			file, key := filepath.Base(filepath.Dir(p)), strings.TrimSuffix(strings.TrimPrefix(base, "playout."), filepath.Ext(base))
			m.mu.Lock()
			building := m.running == file+"/"+key
			m.mu.Unlock()
			if strings.HasSuffix(p, ".part") {
				if !building { // of a copy whose making was cut off
					os.Remove(p)
				}
				continue
			}
			st, err := os.Stat(p)
			if err != nil {
				continue
			}
			used += st.Size()
			if named[file+"/"+key] {
				continue
			}
			x := spare{file, key, st.Size(), st.ModTime()}
			if note, err := os.Stat(m.metaPath(file, key)); err == nil {
				x.since = note.ModTime()
			}
			if now.Sub(x.since) >= m.Keep {
				used -= m.remove(x)
				continue
			}
			spares = append(spares, x)
		}
	}
	slices.SortFunc(spares, func(a, b spare) int { return a.since.Compare(b.since) })
	limit := int64(0)
	if m.Limit != nil {
		limit = m.Limit()
	}
	m.mu.Lock()
	m.used, m.limit, m.spare = used, limit, spares
	m.mu.Unlock()
}

// remove deletes a copy no channel needs, unless the list names it again,
// and tells how much room that gives.
func (m *Manager) remove(x spare) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.ContainsFunc(m.want, func(s Spec) bool { return s.File == x.file && s.Key == x.key }) {
		return 0
	}
	if err := os.Remove(m.path(x.file, x.key)); err != nil {
		return 0
	}
	os.Remove(m.metaPath(x.file, x.key))
	m.Log.Info("prepared copy deleted: no channel needs it", "copy", x.file+"/"+x.key)
	return x.size
}

// spareRoom deletes the oldest copy no channel needs; false: there is none.
func (m *Manager) spareRoom() bool {
	m.mu.Lock()
	if len(m.spare) == 0 {
		m.mu.Unlock()
		return false
	}
	x := m.spare[0]
	m.spare = m.spare[1:]
	m.mu.Unlock()
	n := m.remove(x)
	m.mu.Lock()
	m.used -= n
	m.mu.Unlock()
	return true
}

// fits tells whether a copy of about size bytes may be made; copies no
// channel needs make room for it.
func (m *Manager) fits(size int64) bool {
	for {
		used, limit := m.Usage()
		if limit <= 0 || used+size <= limit {
			return true
		}
		if !m.spareRoom() {
			return false
		}
	}
}

// Estimate is about what a copy takes: the file's size when its picture is
// copied, else what H.264 of its height usually needs for its length, with
// the sound.
func Estimate(size int64, length time.Duration, height int, copied bool, tracks int) int64 {
	if copied {
		return size
	}
	kbit := int64(1500)
	for _, x := range []struct {
		h    int
		kbit int64
	}{{1800, 16000}, {1200, 9000}, {900, 5000}, {600, 2800}} {
		if height >= x.h {
			kbit = x.kbit
			break
		}
	}
	return int64(length/time.Second) * (kbit + int64(tracks)*192) * 1000 / 8
}

func (m *Manager) estimate(s Spec) int64 {
	p, ok := m.Source(s.File)
	if !ok {
		return 0 // the build says so
	}
	size := p.Size
	if st, err := os.Stat(filepath.Join(m.Library, s.File, "vod.mp4")); err == nil {
		size = st.Size()
	}
	v, _ := p.Video()
	return Estimate(size, time.Duration(p.Duration*float64(time.Second)), v.Height, v.Codec == s.Video, len(s.Tracks))
}

// wait is how long a copy that failed tries times waits for the next try.
func (m *Manager) wait(tries int) time.Duration {
	d := m.RetryAfter
	for range min(tries-1, 20) {
		d = min(2*d, max(24*time.Hour, m.RetryAfter))
	}
	return d
}

// next makes the first copy that waits; false: none does.
func (m *Manager) next() bool {
	if m.ctx.Err() != nil {
		return false
	}
	var spec Spec
	var j *job
	var ctx context.Context
	var stop context.CancelFunc
	m.mu.Lock()
	want := slices.Clone(m.want)
	m.mu.Unlock()
	now := time.Now()
	full := false
	for _, s := range want {
		m.mu.Lock()
		if !m.looked[s.id()] { // the disk is being looked at: the next ones would be made before this one
			m.mu.Unlock()
			break
		}
		old := m.jobs[s.id()]
		waits := old == nil || old.state == Queued || old.state == NoRoom || old.state == Failed && now.Sub(old.failed) >= m.wait(old.tries)
		m.mu.Unlock()
		if !waits {
			continue
		}
		fits := m.fits(m.estimate(s))
		m.mu.Lock()
		if m.jobs[s.id()] != old || !slices.ContainsFunc(m.want, func(x Spec) bool { return x.id() == s.id() }) { // found, or no longer needed
			m.mu.Unlock()
			continue
		}
		if !fits {
			full = full || old == nil || old.state != NoRoom
			m.jobs[s.id()] = &job{state: NoRoom}
			m.mu.Unlock()
			continue
		}
		spec, j = s, &job{state: Queued}
		if old != nil {
			j.tries = old.tries
		}
		m.jobs[s.id()] = j
		ctx, stop = context.WithCancel(m.ctx)
		m.running, m.stop = s.id(), stop
		m.mu.Unlock()
		break
	}
	if j == nil {
		if full {
			m.Log.Warn("the prepared copies take as much of the disk as they may: some are not made")
			if m.Changed != nil {
				m.Changed()
			}
		}
		return false
	}

	err := m.build(ctx, spec, j)
	stopped := ctx.Err() != nil
	stop()
	m.mu.Lock()
	m.running, m.stop = "", nil
	switch {
	case err == nil:
		m.used += j.meta.Size
		m.Log.Info("prepared copy ready", "copy", spec.id())
	case stopped: // the node stops, or no channel needs it any more
		if m.jobs[spec.id()] == j {
			delete(m.jobs, spec.id())
		}
	default:
		j.state, j.err, j.failed, j.percent = Failed, err.Error(), time.Now(), 0
		j.tries++
		m.Log.Warn("prepared copy failed", "copy", spec.id(), "err", err)
	}
	m.mu.Unlock()
	if !stopped && m.Changed != nil {
		m.Changed()
	}
	return m.ctx.Err() == nil
}

// errFull: the disk filled up while a copy was made.
var errFull = errors.New("no_space: the disk is full")

func (m *Manager) build(ctx context.Context, s Spec, j *job) error {
	for m.Writable != nil && !m.Writable() || m.Wait != nil && m.Wait() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	rel, err := m.Slots.Acquire(ctx, ffx.Prepare)
	if err != nil {
		return err
	}
	defer rel()
	p, ok := m.Source(s.File)
	if !ok {
		return errors.New("the library file is not on this server")
	}
	dir := filepath.Join(m.Library, s.File)
	src := filepath.Join(dir, "vod.mp4")
	if _, err := os.Stat(src); err != nil {
		return err
	}
	if m.Room != nil {
		size := m.estimate(s)
		for err = m.Room(size); err != nil && m.spareRoom(); {
			err = m.Room(size)
		}
		if err != nil {
			return err
		}
	}
	m.mu.Lock()
	j.state = Building
	m.mu.Unlock()
	part := filepath.Join(dir, ".playout."+s.Key+".part")
	os.Remove(part)
	mk := m.Make
	if mk == nil {
		mk = m.ffmpeg
	}
	making, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	if m.Writable != nil { // the disk is not filled up by a copy
		go func() {
			t := time.NewTicker(m.diskEvery())
			defer t.Stop()
			for {
				select {
				case <-making.Done():
					return
				case <-t.C:
					if !m.Writable() {
						cancel(errFull)
					}
				}
			}
		}()
	}
	if err := mk(making, src, part, s, p, func(pct int) {
		m.mu.Lock()
		j.percent = min(max(pct, j.percent), 99)
		m.mu.Unlock()
	}); err != nil {
		os.Remove(part)
		if context.Cause(making) == errFull {
			return errFull
		}
		return err
	}
	out, err := os.Stat(part)
	if err != nil {
		return err
	}
	meta := Meta{Size: out.Size(), DurationMS: int64(p.Duration * 1000)}
	if m.R != nil && m.Make == nil { // the copy's own length: the guide counts with it
		q, err := m.R.ProbeSource(ctx, part)
		if err == nil {
			err = whole(s, p, q)
		}
		if err != nil {
			os.Remove(part)
			return err
		}
		if q.Duration > 0 {
			meta.DurationMS = int64(q.Duration * 1000)
		}
	}
	if err := os.Rename(part, m.path(s.File, s.Key)); err != nil {
		os.Remove(part)
		return err
	}
	b, _ := json.Marshal(meta)
	tmp := filepath.Join(dir, ".playout."+s.Key+".json.tmp")
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	if err := os.Rename(tmp, m.metaPath(s.File, s.Key)); err != nil {
		return err
	}
	m.mu.Lock()
	j.state, j.percent, j.meta, j.err, j.tries = Ready, 100, meta, "", 0
	m.mu.Unlock()
	return nil
}

func (m *Manager) diskEvery() time.Duration { return min(10*time.Second, m.RetryAfter) }

// whole checks that copy q is as long as what it was made of in file p:
// FFmpeg ends without an error where a damaged file does.
func whole(s Spec, p, q ffx.Probe) error {
	want := 0.0 // the longest of the streams that are in it
	if v, ok := p.Video(); ok {
		want = v.Duration
	}
	if audio := p.Of("audio"); s.Audio != "" {
		for _, t := range s.Tracks {
			if t >= 0 && t < len(audio) {
				want = max(want, audio[t].Duration)
			}
		}
	}
	if want == 0 || p.Duration > 0 && p.Duration < want {
		want = p.Duration
	}
	if short := want - q.Duration; short > max(2, want/50) {
		return fmt.Errorf("the copy is %.0f s long, the file says %.0f s: the file is damaged", q.Duration, want)
	}
	return nil
}

func (m *Manager) ffmpeg(ctx context.Context, src, dst string, s Spec, p ffx.Probe, percent func(int)) error {
	if q, err := m.R.ProbeSource(ctx, src); err == nil { // the import's record may be from before it noted the picture's kind
		for i := range q.Streams {
			if i < len(p.Streams) && p.Streams[i].Index == q.Streams[i].Index && p.Streams[i].Codec == q.Streams[i].Codec {
				p.Streams = slices.Clone(p.Streams)
				p.Streams[i].Transfer, p.Streams[i].FieldOrder = q.Streams[i].Transfer, q.Streams[i].FieldOrder
			}
		}
	}
	m.tone.Do(func() { m.canMap = m.R.Filters(m.ctx, "zscale", "tonemap", "sidedata") })
	args, err := Args(src, dst, s, p, m.canMap)
	if err != nil {
		return err
	}
	return m.R.FFmpegProgress(ctx, func(at time.Duration) {
		if p.Duration > 0 {
			percent(int(at.Seconds() / p.Duration * 100))
		}
	}, args...)
}

// audioEncoders are the audio codecs a copy can be encoded to, with the
// bit rate of a track.
var audioEncoders = map[string]string{"aac": "192k", "ac3": "384k", "eac3": "384k"}

// Can tells whether a file with these codecs can get a copy with video and
// audio: a stream is copied when it has the codec, a picture is encoded to
// H.264 only, sound to AAC, AC-3 or E-AC-3 ("" drops the sound).
func Can(fileVideo string, fileAudio []string, video, audio string) bool {
	if fileVideo == "" || fileVideo != video && video != "h264" {
		return false
	}
	if audio == "" {
		return true
	}
	if len(fileAudio) == 0 {
		return false // a file without sound gets none
	}
	for _, a := range fileAudio {
		if a != audio && audioEncoders[audio] == "" {
			return false
		}
	}
	return true
}

// Args are the FFmpeg arguments that make the copy s of src (which is p) at
// dst: an MP4 with the picture and the tracks of s, in its codecs. The
// picture's size and frame rate stay; an encoded one gets a keyframe every
// two seconds, so a channel starts quickly in it. Interlaced pictures become
// whole ones, and an HDR picture one for ordinary screens (tone: FFmpeg has
// the filters for it; else it stays what it is, and says so).
//
// The threads are few on purpose: with one per core a 4K film needs more
// memory than the library's FFmpeg may take.
func Args(src, dst string, s Spec, p ffx.Probe, tone bool) ([]string, error) {
	v, ok := p.Video()
	if !ok {
		return nil, errors.New("the file has no picture")
	}
	audio := p.Of("audio")
	var codecs []string
	for _, t := range s.Tracks {
		if t < 0 || t >= len(audio) {
			return nil, fmt.Errorf("the file has no audio track %d", t+1)
		}
		codecs = append(codecs, audio[t].Codec)
	}
	if s.Audio == "" {
		codecs = nil
	} else if len(s.Tracks) == 0 {
		return nil, errors.New("no audio track named")
	}
	if !Can(v.Codec, codecs, s.Video, s.Audio) {
		return nil, fmt.Errorf("a copy with %s/%s cannot be made of this file", s.Video, s.Audio)
	}
	var args []string
	if v.Codec != s.Video {
		args = append(args, "-threads", "4", "-filter_threads", "2")
	}
	args = append(append(args, ffx.SourceInput(src)...), "-map", "0:"+strconv.Itoa(v.Index))
	if s.Audio != "" {
		for _, t := range s.Tracks {
			args = append(args, "-map", "0:"+strconv.Itoa(audio[t].Index))
		}
	}
	args = append(args, "-map_chapters", "-1", "-sn", "-dn")
	if v.Codec == s.Video {
		args = append(args, "-c:v:0", "copy")
		if v.Codec == "hevc" {
			args = append(args, "-tag:v:0", "hvc1")
		}
	} else {
		var filters []string
		if v.FieldOrder != "progressive" {
			filters = append(filters, "bwdif=mode=send_frame:deint=interlaced")
		}
		if v.HDR() && tone {
			filters = append(filters, "zscale=tin="+v.Transfer+":min=bt2020nc:pin=bt2020:t=linear:npl=100", "format=gbrpf32le", "zscale=p=bt709",
				"tonemap=tonemap=hable:desat=0", "zscale=t=bt709:m=bt709:r=tv", "format=yuv420p",
				"sidedata=mode=delete:type=MASTERING_DISPLAY_METADATA", "sidedata=mode=delete:type=CONTENT_LIGHT_LEVEL")
		}
		if len(filters) > 0 {
			args = append(args, "-filter:v:0", strings.Join(filters, ","))
		}
		args = append(args, "-c:v:0", "libx264", "-preset", "fast", "-crf", "20", "-threads:v:0", "4", "-pix_fmt", "yuv420p", "-profile:v:0", "high",
			"-force_key_frames:v:0", "expr:gte(t,n_forced*2)")
	}
	if s.Audio != "" {
		for i, t := range s.Tracks {
			n := strconv.Itoa(i)
			if audio[t].Codec == s.Audio {
				args = append(args, "-c:a:"+n, "copy")
				continue
			}
			args = append(args, "-c:a:"+n, s.Audio, "-b:a:"+n, audioEncoders[s.Audio])
			if audio[t].Channels > 6 { // none of them takes more than 5.1
				args = append(args, "-ac:a:"+n, "6")
			}
		}
	}
	return append(args, "-max_muxing_queue_size", "4096", "-movflags", "+faststart", "-f", "mp4", ffx.FileArg(dst)), nil
}
