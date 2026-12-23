// Package variant makes the compatibility variant of a VOD file for old
// devices (old MAG boxes without HEVC): H.264 up to 1080p with stereo
// audio (ffx.CompatProfile). Each line plays "direct" or "variant"; direct
// comes first, and a line on "variant" gets the original too when it is
// already compatible. A variant is made once per file, on its home node,
// in the variant class of the node's FFmpeg slots (ahead of imports, with
// its own cap). Until it is ready the device gets a "preparing" answer.
// The most popular titles get their variant in advance.
package variant

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// Mode is how a line plays VOD.
type Mode string

// Modes.
const (
	Direct  Mode = "direct"
	Variant Mode = "variant"
)

// UseVariant reports whether a line in mode m gets the variant of a file.
func UseVariant(m Mode, needsVariant bool) bool { return m == Variant && needsVariant }

// FileName is the variant's name in the file's library directory.
const FileName = "compat.mp4"

// State of a variant.
type State string

// States.
const (
	None     State = ""
	Queued   State = "queued"
	Building State = "building"
	Ready    State = "ready"
	Failed   State = "failed"
)

// Encoder makes the variant of src at dst.
type Encoder interface {
	Make(ctx context.Context, src, dst string, p ffx.Probe) error
}

// FFencoder encodes with FFmpeg under ffx.CompatProfile.
type FFencoder struct{ R *ffx.Runner }

// Make encodes (or, when the file already fits, remuxes) src for old devices.
func (e FFencoder) Make(ctx context.Context, src, dst string, p ffx.Probe) error {
	pl, err := ffx.Decide(p, ffx.CompatProfile)
	if err != nil {
		return err
	}
	return e.R.FFmpegRun(ctx, pl.Args(src, dst, ffx.CompatProfile)...)
}

// Meta is compat.json next to the variant.
type Meta struct {
	Size    int64     `json:"size"`
	ETag    string    `json:"etag"`
	ModTime time.Time `json:"mod_time"`
}

// Manager makes and tracks the variants of a home node's files.
type Manager struct {
	Library string // the import's library directory (<id>/vod.mp4)
	Enc     Encoder
	Slots   *ffx.Slots
	Log     *slog.Logger
	// RetryAfter is how long a failed variant waits before a new request
	// tries again (default 10 min).
	RetryAfter time.Duration
	// Writable: as ingest.Config.Writable (nil: always).
	Writable func() bool
	// now is the clock for RetryAfter (nil: time.Now); tests set it.
	now func() time.Time

	once   sync.Once
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	mu     sync.Mutex
	state  map[string]*job
}

type job struct {
	state  State
	err    string
	failed time.Time
}

func (m *Manager) init() {
	m.once.Do(func() {
		m.ctx, m.cancel = context.WithCancel(context.Background())
		m.state = map[string]*job{}
		if m.Log == nil {
			m.Log = slog.Default()
		}
		if m.Slots == nil {
			m.Slots = ffx.NewSlots(1, 1)
		}
		if m.RetryAfter <= 0 {
			m.RetryAfter = 10 * time.Minute
		}
		if m.now == nil {
			m.now = time.Now
		}
	})
}

// Close stops the variants being made (they start over on the next
// request).
func (m *Manager) Close() {
	m.init()
	m.cancel()
	m.wg.Wait()
}

// Path is where file id's variant is.
func (m *Manager) Path(id string) string { return filepath.Join(m.Library, id, FileName) }

// Ready returns the variant's metadata when it exists.
func (m *Manager) Ready(id string) (Meta, bool) {
	b, err := os.ReadFile(filepath.Join(m.Library, id, "compat.json"))
	if err != nil {
		return Meta{}, false
	}
	var meta Meta
	if json.Unmarshal(b, &meta) != nil {
		return Meta{}, false
	}
	if st, err := os.Stat(m.Path(id)); err != nil || st.Size() != meta.Size {
		return Meta{}, false
	}
	return meta, true
}

// Status is the state of file id's variant.
func (m *Manager) Status(id string) (State, string) {
	m.init()
	if _, ok := m.Ready(id); ok {
		return Ready, ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if j := m.state[id]; j != nil {
		return j.state, j.err
	}
	return None, ""
}

// Request returns the variant when it is ready; otherwise it is queued
// (once) and the caller answers "preparing".
func (m *Manager) Request(id string, p ffx.Probe) (Meta, bool) {
	m.init()
	if meta, ok := m.Ready(id); ok {
		return meta, true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return Meta{}, false
	}
	if j := m.state[id]; j != nil {
		if j.state != Failed || m.now().Sub(j.failed) < m.RetryAfter {
			return Meta{}, false
		}
	}
	j := &job{state: Queued}
	m.state[id] = j
	m.wg.Add(1)
	go m.build(id, p, j)
	return Meta{}, false
}

func (m *Manager) build(id string, p ffx.Probe, j *job) {
	defer m.wg.Done()
	err := m.make(id, p, j)
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case err == nil:
		delete(m.state, id) // on disk now
		m.Log.Info("vod variant ready", "file", id)
	case m.ctx.Err() != nil:
		delete(m.state, id)
	default:
		j.state, j.err, j.failed = Failed, err.Error(), m.now()
		m.Log.Warn("vod variant failed", "file", id, "err", err)
	}
}

func (m *Manager) make(id string, p ffx.Probe, j *job) error {
	for m.Writable != nil && !m.Writable() {
		select {
		case <-m.ctx.Done():
			return m.ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	rel, err := m.Slots.Acquire(m.ctx, ffx.Variant)
	if err != nil {
		return err
	}
	defer rel()
	m.mu.Lock()
	j.state = Building
	m.mu.Unlock()
	dir := filepath.Join(m.Library, id)
	src := filepath.Join(dir, "vod.mp4")
	if _, err := os.Stat(src); err != nil {
		return err
	}
	part := filepath.Join(dir, ".compat.mp4.part")
	os.Remove(part)
	if err := m.Enc.Make(m.ctx, src, part, p); err != nil {
		os.Remove(part)
		return err
	}
	q, size, err := ingest.QuickHash(part)
	if err != nil {
		return err
	}
	st, err := os.Stat(part)
	if err != nil {
		return err
	}
	if err := os.Rename(part, m.Path(id)); err != nil {
		return err
	}
	b, _ := json.Marshal(Meta{Size: size, ETag: `"` + q[:32] + `"`, ModTime: st.ModTime().UTC()})
	tmp := filepath.Join(dir, ".compat.json.tmp")
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "compat.json"))
}

// File is a file the home node holds, for Prebuild.
type File struct {
	ID           string
	NeedsVariant bool
	Probe        ffx.Probe
}

// Prebuild queues the variants of the first n files that need one
// (popular first: the caller passes them in order of popularity).
func (m *Manager) Prebuild(popular []File, n int) int {
	queued := 0
	for _, f := range popular {
		if n <= 0 {
			break
		}
		if !f.NeedsVariant {
			continue
		}
		n--
		if _, ok := m.Request(f.ID, f.Probe); !ok {
			queued++
		}
	}
	return queued
}
