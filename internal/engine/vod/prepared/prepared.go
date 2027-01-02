// Package prepared makes the copies of library files that 24/7 channels
// play instead of a file in another format than theirs: the same picture and
// sound with the channel's video and audio codec and the audio tracks the
// channel carries. A stream that has the codec already is copied, another
// one is encoded, once, in the background: one copy at a time in the lowest
// class of the node's FFmpeg slots (after variants and imports), at the
// import's low priority, and never while the disk is full. Nothing is
// converted while a channel plays.
//
// Main names every copy it needs (Set, the whole list). A copy is a file
// beside the library file, named by its key; what is in it follows from the
// key alone, so channels with the same format share it. A copy Main no
// longer names is deleted, and so is one whose library file is gone (it lies
// in that file's directory).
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
	// Changed is called when a copy became ready or failed.
	Changed func()
	// RetryAfter is how long a failed copy waits for its next try (default
	// 10 min).
	RetryAfter time.Duration
	// Make makes the copy of src at dst (nil: FFmpeg); tests set it.
	Make func(ctx context.Context, src, dst string, s Spec, p ffx.Probe, percent func(int)) error

	once   sync.Once
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	kick   chan struct{}

	mu      sync.Mutex
	set     bool // Main sent a list: before, nothing is made and nothing deleted
	want    []Spec
	jobs    map[string]*job
	clean   bool               // the list changed: copies it does not name are deleted
	running string             // the copy being made
	stop    context.CancelFunc // ends it
}

type job struct {
	state   string
	percent int
	meta    Meta
	err     string
	failed  time.Time
}

func (m *Manager) init() {
	m.once.Do(func() {
		m.ctx, m.cancel = context.WithCancel(context.Background())
		m.jobs = map[string]*job{}
		m.kick = make(chan struct{}, 1)
		if m.Log == nil {
			m.Log = slog.Default()
		}
		if m.Slots == nil {
			m.Slots = ffx.NewSlots(1, 1)
		}
		if m.RetryAfter <= 0 {
			m.RetryAfter = 10 * time.Minute
		}
		m.wg.Add(1)
		go m.run()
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

// Set is Main's whole list: the copies to have. One that is not in it is
// deleted, one being made for nothing is stopped.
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
		m.clean = true
		for id := range m.jobs {
			if !seen[id] {
				delete(m.jobs, id)
			}
		}
		if m.running != "" && !seen[m.running] && m.stop != nil {
			m.stop()
		}
	}
	m.mu.Unlock()
	if !same {
		m.wake()
	}
}

func (m *Manager) wake() {
	select {
	case m.kick <- struct{}{}:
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
func (m *Manager) States(max int) []State {
	m.init()
	m.mu.Lock()
	defer m.mu.Unlock()
	var lost, building, failed, queued, ready []State
	for _, s := range m.want {
		st := State{File: s.File, Key: s.Key, State: Queued}
		if j := m.jobs[s.id()]; j != nil {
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
		case st.State == Failed:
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

// run makes the copies, one at a time.
func (m *Manager) run() {
	defer m.wg.Done()
	check := time.NewTicker(5 * time.Minute) // a copy that was lost is made again
	defer check.Stop()
	for {
		m.sweep()
		if m.next() {
			continue
		}
		select {
		case <-m.ctx.Done():
			return
		case <-m.kick:
		case <-check.C:
		case <-time.After(30 * time.Second): // a failed copy's next try, a disk that has room again
		}
	}
}

// sweep looks at what is on the disk: the copies that are there, and after a
// new list the ones it does not name, which are deleted.
func (m *Manager) sweep() {
	m.mu.Lock()
	if !m.set {
		m.mu.Unlock()
		return
	}
	want, clean := slices.Clone(m.want), m.clean
	m.clean = false
	m.mu.Unlock()
	named := map[string]bool{}
	for _, s := range want {
		named[s.id()] = true
		meta, ok := m.onDisk(s.File, s.Key)
		m.mu.Lock()
		j := m.jobs[s.id()]
		switch {
		case ok && (j == nil || j.state != Ready):
			m.jobs[s.id()] = &job{state: Ready, meta: meta}
		case !ok && j != nil && j.state == Ready: // it was there
			delete(m.jobs, s.id())
		}
		m.mu.Unlock()
	}
	if !clean {
		return
	}
	for _, pat := range []string{"playout.*.mp4", "playout.*.json", ".playout.*.part"} {
		found, _ := filepath.Glob(filepath.Join(m.Library, "*", pat))
		for _, p := range found {
			base := strings.TrimPrefix(filepath.Base(p), ".")
			key := strings.TrimSuffix(strings.TrimPrefix(base, "playout."), filepath.Ext(base))
			if id := filepath.Base(filepath.Dir(p)) + "/" + key; !named[id] {
				if err := os.Remove(p); err == nil && strings.HasSuffix(p, ".mp4") {
					m.Log.Info("prepared copy deleted: no channel needs it", "copy", id)
				}
			}
		}
	}
}

// next makes the first copy that waits; false: none does.
func (m *Manager) next() bool {
	if m.ctx.Err() != nil {
		return false
	}
	m.mu.Lock()
	var s *Spec
	now := time.Now()
	for i := range m.want {
		j := m.jobs[m.want[i].id()]
		if j == nil || j.state == Queued || j.state == Failed && now.Sub(j.failed) >= m.RetryAfter {
			s = &m.want[i]
			break
		}
	}
	if s == nil {
		m.mu.Unlock()
		return false
	}
	spec := *s
	j := &job{state: Queued}
	m.jobs[spec.id()] = j
	ctx, stop := context.WithCancel(m.ctx)
	m.running, m.stop = spec.id(), stop
	m.mu.Unlock()

	err := m.build(ctx, spec, j)
	stopped := ctx.Err() != nil
	stop()
	m.mu.Lock()
	m.running, m.stop = "", nil
	switch {
	case err == nil:
		m.Log.Info("prepared copy ready", "copy", spec.id())
	case stopped: // the node stops, or no channel needs it any more
		if m.jobs[spec.id()] == j {
			delete(m.jobs, spec.id())
		}
	default:
		j.state, j.err, j.failed, j.percent = Failed, err.Error(), time.Now(), 0
		m.Log.Warn("prepared copy failed", "copy", spec.id(), "err", err)
	}
	m.mu.Unlock()
	if !stopped && m.Changed != nil {
		m.Changed()
	}
	return m.ctx.Err() == nil
}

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
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	if m.Room != nil {
		if err := m.Room(st.Size()); err != nil {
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
	if err := mk(ctx, src, part, s, p, func(pct int) {
		m.mu.Lock()
		j.percent = min(max(pct, j.percent), 99)
		m.mu.Unlock()
	}); err != nil {
		os.Remove(part)
		return err
	}
	out, err := os.Stat(part)
	if err != nil {
		return err
	}
	meta := Meta{Size: out.Size(), DurationMS: int64(p.Duration * 1000)}
	if m.R != nil && m.Make == nil { // the copy's own length: the guide counts with it
		if q, err := m.R.ProbeSource(ctx, part); err == nil && q.Duration > 0 {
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
	j.state, j.percent, j.meta, j.err = Ready, 100, meta, ""
	m.mu.Unlock()
	return nil
}

func (m *Manager) ffmpeg(ctx context.Context, src, dst string, s Spec, p ffx.Probe, percent func(int)) error {
	args, err := Args(src, dst, s, p)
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
// two seconds, so a channel starts quickly in it.
func Args(src, dst string, s Spec, p ffx.Probe) ([]string, error) {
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
	args := append(ffx.SourceInput(src), "-map", "0:"+strconv.Itoa(v.Index))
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
		args = append(args, "-c:v:0", "libx264", "-preset", "fast", "-crf", "20", "-pix_fmt", "yuv420p", "-profile:v:0", "high",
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
