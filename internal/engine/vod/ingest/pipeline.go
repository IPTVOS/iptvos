// Package ingest is the VOD import: a visible queue that takes every
// uploaded or found file through its stages, one file per stage worker:
//
//	hash     quick hash (size, first and last 4 MB)
//	verify   only for a candidate duplicate: full SHA-256 of both files, in
//	         its own background worker; equal full hashes make a duplicate
//	probe    FFprobe and the conformance decision (ffx.Decide)
//	conform  remux into MP4 (faststart) when the codecs fit, else encode once
//	derive   HLS VOD with trickplay thumbnails, poster, subtitles; ETag
//	ready    listed; a file that is not ready is not listed
//
// Every job is a JSON file in the state directory, written whenever it
// enters a stage, so a restart resumes each job at the stage it was in.
// The conform and derive stages take an import slot (ffx.Slots), where
// variants go first.
package ingest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
)

// Stage of a job.
type Stage string

// Stages, in order; ready, duplicate, failed and removed are final.
const (
	StageHash      Stage = "hash"
	StageVerify    Stage = "verify"
	StageProbe     Stage = "probe"
	StageConform   Stage = "conform"
	StageDerive    Stage = "derive"
	StageReady     Stage = "ready"
	StageDuplicate Stage = "duplicate"
	StageFailed    Stage = "failed"
	// StageRemoved: Main deleted the file (Remove). The job stays, so a
	// Watch Folder does not queue its source again; nothing is served.
	StageRemoved Stage = "removed"
)

// Final reports whether no worker takes the job any more.
func (s Stage) Final() bool {
	return s == StageReady || s == StageDuplicate || s == StageFailed || s == StageRemoved
}

// Kinds of content (Watch Folder types).
const (
	KindMovie  = "movie"
	KindSeries = "series"
)

// Subtitle is a text subtitle turned into WebVTT.
type Subtitle struct {
	File     string `json:"file"` // relative to the job's directory
	Language string `json:"language,omitempty"`
	Codec    string `json:"codec"`
	Forced   bool   `json:"forced,omitempty"` // only what is foreign in the film
	// Added: Main gave it to the file later (added.go); its key.
	Added string `json:"added,omitempty"`
}

// Output is what an imported file became, under the library directory.
type Output struct {
	Dir          string     `json:"dir"` // <library>/<id>
	Size         int64      `json:"size"`
	ETag         string     `json:"etag"` // strong, quoted
	ModTime      time.Time  `json:"mod_time"`
	Duration     float64    `json:"duration"`
	Probe        *ffx.Probe `json:"probe,omitempty"` // of vod.mp4
	NeedsVariant bool       `json:"needs_variant"`   // old devices (ffx.CompatProfile) cannot play vod.mp4
	HLS          bool       `json:"hls,omitempty"`
	Trickplay    bool       `json:"trickplay,omitempty"`
	Poster       bool       `json:"poster,omitempty"`
	Subtitles    []Subtitle `json:"subtitles,omitempty"`
	SubsRev      string     `json:"subs_rev,omitempty"` // the set of added subtitles it has (SetAdded)
	Skipped      []string   `json:"skipped,omitempty"`  // what was not made, and why
}

// Job is one file in the import.
type Job struct {
	ID          string     `json:"id"`
	Source      string     `json:"source"`
	Kind        string     `json:"kind,omitempty"`
	Size        int64      `json:"size"`
	ModTime     time.Time  `json:"mod_time"`
	Stage       Stage      `json:"stage"`
	Error       string     `json:"error,omitempty"`
	QuickHash   string     `json:"quick_hash,omitempty"`
	FullHash    string     `json:"full_hash,omitempty"`
	DuplicateOf string     `json:"duplicate_of,omitempty"`
	Probe       *ffx.Probe `json:"probe,omitempty"`
	Plan        *ffx.Plan  `json:"plan,omitempty"`
	Output      *Output    `json:"output,omitempty"`
	// Subs are WebVTT files that come with the source (absolute paths: the
	// subtitles of a file copied from another server, which vod.mp4 does
	// not carry); Derive takes them as the file's subtitles.
	Subs []Subtitle `json:"subs,omitempty"`
	// Sidecars are the subtitle files next to the source, read for Derive.
	Sidecars []Sidecar `json:"-"`
	// Pinned: Config.Pin opened the source when it was added; it is never
	// read by its path, also when Pin no longer knows it (fails closed).
	Pinned bool  `json:"pinned,omitempty"`
	Folder int64 `json:"folder,omitempty"` // the panel's Watch Folder that found the source (0: none, or one of the config)
	// FolderKey: that folder's key then (Folder.Key). Found: a Watch Folder
	// found the source (one of the config too): it is opened without
	// following a link at its name, and a file whose content was deleted
	// in the panel before is not imported under another name.
	FolderKey string    `json:"folder_key,omitempty"`
	Found     bool      `json:"found,omitempty"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
}

// Media is what the pipeline needs from FFmpeg (FFmedia; tests use fakes).
type Media interface {
	Probe(ctx context.Context, path string) (ffx.Probe, error)
	Conform(ctx context.Context, src string, plan ffx.Plan, prof ffx.Profile, dst string) error
	// Derive makes the derivatives of the job's vod.mp4 in dir and fills in
	// what it made (HLS, Trickplay, Poster, Subtitles, Skipped, Probe).
	Derive(ctx context.Context, j Job, mp4, dir string, out *Output) error
}

// Matcher is the hook for metadata matching (TMDB, later): called once a
// file is ready. Its error is logged; the file stays ready.
type Matcher interface {
	Match(ctx context.Context, j Job) error
}

// Config of the import.
type Config struct {
	StateDir   string      // jobs/<id>.json
	LibraryDir string      // <id>/vod.mp4 and its derivatives; absolute
	Profile    ffx.Profile // conformance; default ffx.DefaultProfile
	// Workers per stage (default 2; verify 1: the full hash is background
	// work). Conform and derive are bounded by the slots as well.
	HashWorkers, VerifyWorkers, ProbeWorkers, FFmpegWorkers int
	Matcher                                                 Matcher
	OnReady                                                 func(Job) // after the file is listed (catalog)
	// Pin opens the sources that must not be read by their path (files in
	// a folder another user controls, #128): a source it returns a file for
	// is read only through a file it opened (the hashes, and FFmpeg as
	// ffx.InputFD), never by its path, each time a stage needs it. A nil
	// file and no error: the path is read as it is. nil: every path.
	Pin func(path string) (*os.File, error)
	// Writable says whether the disk may be written now (the recording
	// store's check when they share a disk); conform and derive wait while
	// it is false. nil: always.
	Writable func() bool
	// CatchupFirst: the recordings on the same disk are being deleted for
	// space; conform and derive wait, as with Writable. nil: never.
	CatchupFirst func() bool
	// Faulty says that an imported file is broken on this node's disk: its
	// source may be imported again and is no duplicate of it. nil: none is.
	Faulty func(id string) bool
	// Away says why the library's disk is not there (nil: it is). Nothing is
	// taken in or removed then, and the queue waits. nil: it always is.
	Away func() error
	// Hold: Open makes no directory and reads no job; Load does, once the
	// library is there.
	Hold bool
}

// diskWait is how often a paused import checks the disk again.
var diskWait = 5 * time.Second

// Pipeline is the import queue of one node.
type Pipeline struct {
	cfg   Config
	media Media
	slots *ffx.Slots
	log   *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	cond    *sync.Cond
	jobs    map[string]*Job
	bySrc   map[string][]*Job // the jobs of a source path (Add asks for every file of a folder)
	gone    map[string]bool   // the content (goneKey) of the jobs that were removed
	queue   map[Stage][]string
	running map[string]time.Time // job → when its current stage started
	paused  bool                 // waiting for Writable
	loaded  bool
	closed  bool

	addedMu sync.Mutex // SetAdded, one at a time
}

var workStages = []Stage{StageHash, StageVerify, StageProbe, StageConform, StageDerive}

// Open loads the jobs of the state directory. Jobs that were in a stage
// when the node stopped are queued at that stage again.
func Open(cfg Config, media Media, slots *ffx.Slots, log *slog.Logger) (*Pipeline, error) {
	if log == nil {
		log = slog.Default()
	}
	if cfg.Profile.Name == "" {
		cfg.Profile = ffx.DefaultProfile
	}
	if !filepath.IsAbs(cfg.LibraryDir) {
		return nil, fmt.Errorf("ingest: library directory %q is not absolute", cfg.LibraryDir)
	}
	if slots == nil {
		slots = ffx.NewSlots(1, 1)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &Pipeline{cfg: cfg, media: media, slots: slots, log: log, ctx: ctx, cancel: cancel,
		jobs: map[string]*Job{}, bySrc: map[string][]*Job{}, gone: map[string]bool{}, queue: map[Stage][]string{}, running: map[string]time.Time{}}
	p.cond = sync.NewCond(&p.mu)
	if !cfg.Hold {
		if err := p.Load(); err != nil {
			cancel()
			return nil, err
		}
	}
	return p, nil
}

// Load makes the directories and reads the jobs (Config.Hold: later than Open).
func (p *Pipeline) Load() error {
	for _, d := range []string{filepath.Join(p.cfg.StateDir, "jobs"), p.cfg.LibraryDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return err
		}
	}
	list, err := ReadJobs(p.cfg.StateDir, p.log)
	if err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.loaded {
		return nil
	}
	for _, j := range list {
		p.jobs[j.ID] = &j
		p.bySrc[j.Source] = append(p.bySrc[j.Source], &j)
		p.markGone(&j)
		if !j.Stage.Final() {
			p.queue[j.Stage] = append(p.queue[j.Stage], j.ID)
		}
	}
	p.loaded = true
	p.cond.Broadcast()
	return nil
}

// Loaded reports whether the jobs were read.
func (p *Pipeline) Loaded() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.loaded
}

// ReadJobs reads the jobs of a state directory, the oldest first.
func ReadJobs(stateDir string, log *slog.Logger) ([]Job, error) {
	ents, err := os.ReadDir(filepath.Join(stateDir, "jobs"))
	if err != nil {
		return nil, err
	}
	var out []Job
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(stateDir, "jobs", e.Name()))
		if err != nil {
			return nil, err
		}
		j := Job{}
		if err := json.Unmarshal(b, &j); err != nil || j.ID+".json" != e.Name() {
			log.Warn("ingest: unreadable job state skipped", "file", e.Name(), "err", err)
			continue
		}
		out = append(out, j)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Created.Before(out[b].Created) })
	return out, nil
}

// Start runs the stage workers.
func (p *Pipeline) Start() {
	n := func(v, def int) int {
		if v <= 0 {
			return def
		}
		return v
	}
	counts := map[Stage]int{StageHash: n(p.cfg.HashWorkers, 2), StageVerify: n(p.cfg.VerifyWorkers, 1),
		StageProbe: n(p.cfg.ProbeWorkers, 2), StageConform: n(p.cfg.FFmpegWorkers, 2), StageDerive: n(p.cfg.FFmpegWorkers, 2)}
	for _, s := range workStages {
		for range counts[s] {
			p.wg.Add(1)
			go p.worker(s)
		}
	}
}

// Close stops the workers; a job in a stage stays there for the next start.
func (p *Pipeline) Close() {
	p.mu.Lock()
	p.closed = true
	p.cond.Broadcast()
	p.mu.Unlock()
	p.cancel()
	p.wg.Wait()
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// ErrNotFile is a path that is not a regular file.
var ErrNotFile = errors.New("ingest: not a regular file")

// Add queues a file (uploaded or found by a Watch Folder). The same path
// with the same size and modification time is queued once: Add then
// returns the existing job and false.
func (p *Pipeline) Add(path, kind string) (Job, bool, error) {
	return p.AddWithSubs(path, kind, nil)
}

// AddWithSubs is Add for a source that comes with its subtitles as WebVTT
// files (Job.Subs; they must stay until the job is final).
func (p *Pipeline) AddWithSubs(path, kind string, subs []Subtitle) (Job, bool, error) {
	return p.add(path, kind, subs, false, 0, "")
}

// AddFound is Add for a file a Watch Folder found (folder: the panel's
// folder, 0 for one of the config; key: that folder's key). The file is
// opened without following a link at its name and must be a regular file:
// whoever writes in the folder cannot put a link there between the scan
// and this.
func (p *Pipeline) AddFound(path, kind string, folder int64, key ...string) (Job, bool, error) {
	k := ""
	if len(key) > 0 {
		k = key[0]
	}
	return p.add(path, kind, nil, true, folder, k)
}

// openFound opens a source a Watch Folder found: no link at its name, a
// regular file, and never a wait (a pipe put in its place).
func openFound(path string) (*os.File, os.FileInfo, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EMLINK) {
			return nil, nil, fmt.Errorf("%w: %s is a link", ErrNotFile, path)
		}
		return nil, nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return nil, nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		unix.Close(fd)
		return nil, nil, ErrNotFile
	}
	if err := unix.SetNonblock(fd, false); err != nil {
		unix.Close(fd)
		return nil, nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

func (p *Pipeline) add(path, kind string, subs []Subtitle, found bool, folder int64, key string) (Job, bool, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Job{}, false, err
	}
	if err := p.away(); err != nil {
		return Job{}, false, err
	}
	st, pinned, err := p.stat(abs)
	if found && !pinned && err == nil {
		var f *os.File
		if f, st, err = openFound(abs); err == nil {
			f.Close()
		}
	}
	if err != nil {
		return Job{}, false, err
	}
	if !st.Mode().IsRegular() {
		return Job{}, false, ErrNotFile
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, j := range p.bySrc[abs] {
		// a removed job's file may come again when it is asked for (#71);
		// the Watch Folder asks Has first, so it never takes it back itself
		if j.Source == abs && j.Size == st.Size() && j.ModTime.Equal(st.ModTime()) && j.Stage != StageRemoved && !p.faulty(j) {
			return *j, false, nil
		}
	}
	now := time.Now().UTC()
	j := &Job{ID: newID(), Source: abs, Kind: kind, Size: st.Size(), ModTime: st.ModTime(), Stage: StageHash, Subs: subs, Pinned: pinned,
		Folder: folder, FolderKey: key, Found: found, Created: now, Updated: now}
	if err := p.save(j); err != nil {
		return Job{}, false, err
	}
	p.jobs[j.ID] = j
	p.bySrc[abs] = append(p.bySrc[abs], j)
	p.queue[StageHash] = append(p.queue[StageHash], j.ID)
	p.cond.Broadcast()
	return *j, true, nil
}

// errUnpinned is a pinned source Config.Pin no longer opens (its folder is
// gone from the config).
var errUnpinned = errors.New("ingest: the source was in a folder read without links and is no longer: not read by its path")

// pin opens a source Config.Pin says must not be read by its path (nil:
// read the path; never for a pinned job's source).
func (p *Pipeline) pin(path string, pinned bool) (*os.File, error) {
	var f *os.File
	var err error
	if p.cfg.Pin != nil {
		f, err = p.cfg.Pin(path)
	}
	if err == nil && f == nil && pinned {
		err = errUnpinned
	}
	return f, err
}

func (p *Pipeline) stat(path string) (os.FileInfo, bool, error) {
	f, err := p.pin(path, false)
	if err != nil {
		return nil, false, err
	}
	if f == nil {
		st, err := os.Stat(path)
		return st, false, err
	}
	defer f.Close()
	st, err := f.Stat()
	return st, true, err
}

// open opens a source for the hashes.
func (p *Pipeline) open(path string, pinned bool) (*os.File, error) {
	f, err := p.pin(path, pinned)
	if err != nil || f != nil {
		return f, err
	}
	return os.Open(path)
}

func goneKey(quick string, size int64) string { return quick + "/" + strconv.FormatInt(size, 10) }

// markGone remembers the content of a removed job (mu held).
func (p *Pipeline) markGone(j *Job) {
	if j.Stage == StageRemoved && j.QuickHash != "" {
		p.gone[goneKey(j.QuickHash, j.Size)] = true
	}
}

// openJob opens a job's source for the hashes: one a Watch Folder found
// as when it was added, with no link at its name.
func (p *Pipeline) openJob(j *Job) (*os.File, error) {
	if j.Found && !j.Pinned {
		f, _, err := openFound(j.Source)
		return f, err
	}
	return p.open(j.Source, j.Pinned)
}

// still says that the source a Watch Folder found is a regular file at
// its name before FFmpeg reads it by that name.
func (p *Pipeline) still(j *Job) error {
	if !j.Found || j.Pinned {
		return nil
	}
	st, err := os.Lstat(j.Source)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%w: %s", ErrNotFile, j.Source)
	}
	return nil
}

// source is what a stage's FFmpeg runs read of a source: a pinned one as
// ffx.InputFD with the file in the context (done closes it), else its path.
func (p *Pipeline) source(ctx context.Context, path string, pinned bool) (context.Context, string, func(), error) {
	f, err := p.pin(path, pinned)
	if err != nil {
		return ctx, "", nil, err
	}
	if f == nil {
		return ctx, path, func() {}, nil
	}
	return ffx.WithInput(ctx, f), ffx.InputFD, func() { f.Close() }, nil
}

func quickHash(f *os.File) (string, int64, error) {
	defer f.Close()
	return QuickHashFile(f)
}

func fullHash(ctx context.Context, f *os.File) (string, error) {
	defer f.Close()
	return FullHashFile(ctx, f)
}

// Index returns a lookup of the jobs as they are now, by source path, size
// and time: the stage of the newest job of that file. A scan of a large
// folder asks it for every file (one pass over the jobs, not one per file).
func (p *Pipeline) Index() func(path string, size int64, mod time.Time) (Stage, bool) {
	type known struct {
		size    int64
		mod     time.Time
		stage   Stage
		created time.Time
	}
	p.mu.Lock()
	by := make(map[string][]known, len(p.jobs))
	for _, j := range p.jobs {
		by[j.Source] = append(by[j.Source], known{j.Size, j.ModTime, j.Stage, j.Created})
	}
	p.mu.Unlock()
	return func(path string, size int64, mod time.Time) (Stage, bool) {
		var best *known
		for i, k := range by[path] {
			if k.size == size && k.mod.Equal(mod) && (best == nil || k.created.After(best.created)) {
				best = &by[path][i]
			}
		}
		if best == nil {
			return "", false
		}
		return best.stage, true
	}
}

// Retry queues a failed job again at its first stage.
func (p *Pipeline) Retry(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	j := p.jobs[id]
	if j == nil {
		return fmt.Errorf("ingest: no job %s", id)
	}
	if j.Stage != StageFailed {
		return fmt.Errorf("ingest: job %s is %s, not failed", id, j.Stage)
	}
	j.Stage, j.Error, j.Probe, j.Plan, j.Output = StageHash, "", nil, nil, nil
	j.Updated = time.Now().UTC()
	if err := p.save(j); err != nil {
		return err
	}
	p.queue[StageHash] = append(p.queue[StageHash], id)
	p.cond.Broadcast()
	return nil
}

// Remove deletes a file that is no longer wanted: the job becomes removed
// (a job still in a stage too: a running stage's result is dropped) and
// its library directory is deleted; the duplicates of it are removed too
// (they are the same content). Not while the library's disk is away: the
// files would stay on it, unknown to the panel.
func (p *Pipeline) Remove(id string) error {
	if err := p.away(); err != nil {
		return err
	}
	p.mu.Lock()
	j := p.jobs[id]
	if j == nil {
		p.mu.Unlock()
		return fmt.Errorf("ingest: no job %s", id)
	}
	now := time.Now().UTC()
	for _, d := range p.jobs {
		if d.ID != id && !(d.Stage == StageDuplicate && d.DuplicateOf == id) {
			continue
		}
		d.Stage, d.Error, d.Updated = StageRemoved, "", now
		p.markGone(d)
		if err := p.save(d); err != nil {
			p.mu.Unlock()
			return err
		}
	}
	dir := p.dir(j)
	p.mu.Unlock()
	return os.RemoveAll(dir) // outside the lock: a large directory takes a while
}

// Job returns a copy of one job.
func (p *Pipeline) Job(id string) (Job, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	j := p.jobs[id]
	if j == nil {
		return Job{}, false
	}
	return *j, true
}

// Ready lists the files that are ready (only those are listed anywhere).
func (p *Pipeline) Ready() []Job {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []Job
	for _, j := range p.jobs {
		if j.Stage == StageReady {
			out = append(out, *j)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Created.Before(out[b].Created) })
	return out
}

// JobView is one line of the visible queue.
type JobView struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"` // the source's file name
	Kind        string     `json:"kind,omitempty"`
	Stage       Stage      `json:"stage"`
	Running     bool       `json:"running"` // a worker has it (else it waits for one)
	Since       *time.Time `json:"since,omitempty"`
	Action      ffx.Action `json:"action,omitempty"`
	Error       string     `json:"error,omitempty"`
	DuplicateOf string     `json:"duplicate_of,omitempty"`
}

// QueueView is the visible queue.
type QueueView struct {
	Counts map[Stage]int `json:"counts"`
	Jobs   []JobView     `json:"jobs"` // oldest first
	Slots  ffx.Usage     `json:"slots"`
	Paused bool          `json:"paused,omitempty"` // the disk is full, or catch-up needs it: conform and derive wait
}

// Queue returns the visible queue.
func (p *Pipeline) Queue() QueueView {
	p.mu.Lock()
	defer p.mu.Unlock()
	v := QueueView{Counts: map[Stage]int{}, Slots: p.slots.Usage(), Paused: p.paused}
	for _, j := range p.jobs {
		v.Counts[j.Stage]++
		jv := JobView{ID: j.ID, Name: filepath.Base(j.Source), Kind: j.Kind, Stage: j.Stage, Error: j.Error, DuplicateOf: j.DuplicateOf}
		if at, ok := p.running[j.ID]; ok {
			jv.Running, jv.Since = true, &at
		}
		if j.Plan != nil {
			jv.Action = j.Plan.Action
		}
		v.Jobs = append(v.Jobs, jv)
	}
	sort.Slice(v.Jobs, func(a, b int) bool { return p.jobs[v.Jobs[a].ID].Created.Before(p.jobs[v.Jobs[b].ID].Created) })
	return v
}

// save writes a job's state (temporary file, synced, renamed). Called with
// mu held or before the job is shared.
func (p *Pipeline) save(j *Job) error {
	b, err := json.MarshalIndent(j, "", " ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(p.cfg.StateDir, "jobs", j.ID+".json"), b)
}

func writeAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// next takes the oldest job waiting at stage s; "" when closed.
func (p *Pipeline) next(s Stage) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for {
		if p.closed {
			return ""
		}
		if q := p.queue[s]; len(q) > 0 {
			id := q[0]
			p.queue[s] = q[1:]
			if j := p.jobs[id]; j != nil && j.Stage == s {
				p.running[id] = time.Now().UTC()
				return id
			}
			continue
		}
		p.cond.Wait()
	}
}

func (p *Pipeline) worker(s Stage) {
	defer p.wg.Done()
	for {
		id := p.next(s)
		if id == "" {
			return
		}
		p.run(id, s)
	}
}

func (p *Pipeline) away() error {
	if p.cfg.Away == nil {
		return nil
	}
	return p.cfg.Away()
}

// waitLibrary holds a stage while the library's disk is away.
func (p *Pipeline) waitLibrary() {
	for said := false; ; said = true {
		err := p.away()
		if err == nil {
			return
		}
		if !said {
			p.log.Warn("vod import waits", "err", err)
		}
		select {
		case <-p.ctx.Done():
			return
		case <-time.After(diskWait):
		}
	}
}

// run does one stage of a job and moves it on.
func (p *Pipeline) run(id string, s Stage) {
	p.waitLibrary()
	p.mu.Lock()
	j := *p.jobs[id]
	p.mu.Unlock()
	var err error
	switch s {
	case StageHash:
		err = p.hash(&j)
	case StageVerify:
		err = p.verify(&j)
	case StageProbe:
		err = p.probe(&j)
	case StageConform:
		err = p.conform(&j)
	case StageDerive:
		err = p.derive(&j)
	}
	if (err != nil || s == StageConform || s == StageDerive) && p.ctx.Err() == nil && p.away() != nil {
		// the disk went meanwhile: what was written is on the empty mount
		// point, or nowhere. The stage runs again once the disk is back (a
		// derive needs the file conform makes)
		if s == StageConform || s == StageDerive {
			os.RemoveAll(p.dir(&j))
			s = StageConform
		}
		j.Stage, j.Output, err = s, nil, nil
	}
	p.mu.Lock()
	delete(p.running, id)
	if p.ctx.Err() != nil { // stopping: the job stays at its stage
		p.mu.Unlock()
		return
	}
	if p.jobs[id].Stage == StageRemoved { // removed while this stage ran: its result goes
		dir := p.dir(&j)
		p.mu.Unlock()
		os.RemoveAll(dir)
		return
	}
	if err != nil {
		j.Stage, j.Error = StageFailed, err.Error()
		p.log.Warn("vod import failed", "job", id, "stage", s, "source", j.Source, "err", err)
	}
	j.Updated = time.Now().UTC()
	if j.FullHash == "" { // another job's verify may have hashed this one meanwhile
		j.FullHash = p.jobs[id].FullHash
	}
	*p.jobs[id] = j
	if err := p.save(&j); err != nil {
		p.log.Error("vod import: job state not saved", "job", id, "err", err)
	}
	if !j.Stage.Final() {
		p.queue[j.Stage] = append(p.queue[j.Stage], id)
		p.cond.Broadcast()
	}
	if j.Stage == StageFailed {
		p.releaseDuplicates(id)
	}
	p.mu.Unlock()
	if j.Stage == StageReady {
		p.ready(j)
	}
}

// releaseDuplicates: when a job fails, the oldest file deduplicated
// against it is imported after all and the other duplicates point to that
// one. Called with mu held.
func (p *Pipeline) releaseDuplicates(failed string) {
	var dups []*Job
	for _, d := range p.jobs {
		if d.Stage == StageDuplicate && d.DuplicateOf == failed {
			dups = append(dups, d)
		}
	}
	if len(dups) == 0 {
		return
	}
	sort.Slice(dups, func(a, b int) bool { return dups[a].Created.Before(dups[b].Created) })
	now := time.Now().UTC()
	first := dups[0]
	first.Stage, first.DuplicateOf, first.Updated = StageProbe, "", now
	p.queue[StageProbe] = append(p.queue[StageProbe], first.ID)
	for _, d := range dups[1:] {
		d.DuplicateOf, d.Updated = first.ID, now
	}
	for _, d := range dups {
		if err := p.save(d); err != nil {
			p.log.Error("vod import: job state not saved", "job", d.ID, "err", err)
		}
	}
	p.cond.Broadcast()
}

func (p *Pipeline) ready(j Job) {
	p.log.Info("vod file ready", "job", j.ID, "source", j.Source, "action", j.Plan.Action)
	if p.cfg.OnReady != nil {
		p.cfg.OnReady(j)
	}
	if p.cfg.Matcher != nil {
		if err := p.cfg.Matcher.Match(p.ctx, j); err != nil {
			p.log.Warn("vod metadata match failed", "job", j.ID, "err", err)
		}
	}
}

func (p *Pipeline) faulty(j *Job) bool {
	return j.Stage == StageReady && p.cfg.Faulty != nil && p.cfg.Faulty(j.ID)
}

// candidates are other live jobs with the same quick hash. Called with mu
// held.
func (p *Pipeline) candidates(j *Job) []*Job {
	var out []*Job
	for _, o := range p.jobs {
		if o.ID == j.ID || o.QuickHash != j.QuickHash || o.Stage == StageFailed || o.Stage == StageDuplicate || o.Stage == StageHash ||
			o.Stage == StageRemoved || p.faulty(o) {
			continue
		}
		out = append(out, o)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Created.Before(out[b].Created) })
	return out
}

func (p *Pipeline) hash(j *Job) error {
	f, err := p.openJob(j)
	if err != nil {
		return err
	}
	q, size, err := quickHash(f)
	if err != nil {
		return err
	}
	j.QuickHash, j.Size = q, size
	if j.Found {
		// the same content was deleted in the panel before (under this or
		// another name): a Watch Folder does not bring it back. An import
		// asked for by its path does.
		p.mu.Lock()
		gone := p.gone[goneKey(q, size)]
		if gone {
			p.jobs[j.ID].QuickHash = q
		}
		p.mu.Unlock()
		if gone {
			j.Stage = StageRemoved
			return nil
		}
	}
	// the lookup and this job's entry in the index are one step under mu
	// (in run), so of two equal files hashed at once one sees the other
	p.mu.Lock()
	found := len(p.candidates(j)) > 0
	p.jobs[j.ID].QuickHash = q // visible to the next hash at once
	p.jobs[j.ID].Stage = StageProbe
	if found {
		p.jobs[j.ID].Stage = StageVerify
	}
	p.mu.Unlock()
	j.Stage = StageProbe
	if found {
		j.Stage = StageVerify
	}
	return nil
}

// verify decides a candidate duplicate on the full hashes.
func (p *Pipeline) verify(j *Job) error {
	if j.FullHash == "" {
		f, err := p.openJob(j)
		if err != nil {
			return err
		}
		h, err := fullHash(p.ctx, f)
		if err != nil {
			return err
		}
		j.FullHash = h
	}
	p.mu.Lock()
	cands := p.candidates(j)
	type cand struct {
		id, src, full string
		pinned        bool
	}
	cs := make([]cand, 0, len(cands))
	for _, c := range cands {
		cs = append(cs, cand{c.ID, c.Source, c.FullHash, c.Pinned})
	}
	p.mu.Unlock()
	for _, c := range cs {
		full := c.full
		if full == "" {
			f, err := p.open(c.src, c.pinned)
			var h string
			if err == nil {
				h, err = fullHash(p.ctx, f)
			}
			if err != nil {
				if p.ctx.Err() != nil {
					return err
				}
				p.log.Info("vod import: candidate's source unreadable, not a duplicate", "job", j.ID, "candidate", c.id, "err", err)
				continue
			}
			full = h
			p.mu.Lock()
			if o := p.jobs[c.id]; o != nil && o.FullHash == "" {
				o.FullHash = h
				_ = p.save(o)
			}
			p.mu.Unlock()
		}
		if full == j.FullHash {
			j.Stage, j.DuplicateOf = StageDuplicate, c.id
			p.log.Info("vod import: duplicate", "job", j.ID, "of", c.id, "source", j.Source)
			return nil
		}
	}
	j.Stage = StageProbe
	return nil
}

func (p *Pipeline) probe(j *Job) error {
	if err := p.still(j); err != nil {
		return err
	}
	ctx, src, done, err := p.source(p.ctx, j.Source, j.Pinned)
	if err != nil {
		return err
	}
	pr, err := p.media.Probe(ctx, src)
	done()
	if err != nil {
		return fmt.Errorf("probe: %w", err)
	}
	if err := pr.CheckFormat(); err != nil {
		return err
	}
	pl, err := ffx.Decide(pr, p.cfg.Profile)
	if err != nil {
		return err
	}
	j.Probe, j.Plan, j.Stage = &pr, &pl, StageConform
	return nil
}

func (p *Pipeline) dir(j *Job) string { return filepath.Join(p.cfg.LibraryDir, j.ID) }

// waitWritable holds a writing stage while the disk may not be written.
func (p *Pipeline) waitWritable() error {
	for {
		full, catchup := p.cfg.Writable != nil && !p.cfg.Writable(), p.cfg.CatchupFirst != nil && p.cfg.CatchupFirst()
		if !full && !catchup {
			break
		}
		p.mu.Lock()
		if !p.paused && full {
			p.log.Warn("vod import paused: the disk is full")
		} else if !p.paused {
			p.log.Warn("vod import paused: it would push catch-up recordings off the disk")
		}
		p.paused = true
		p.mu.Unlock()
		select {
		case <-p.ctx.Done():
			return p.ctx.Err()
		case <-time.After(diskWait):
		}
	}
	p.mu.Lock()
	if p.paused {
		p.log.Info("vod import goes on: the disk has room again")
	}
	p.paused = false
	p.mu.Unlock()
	return nil
}

func (p *Pipeline) conform(j *Job) error {
	if err := p.waitWritable(); err != nil {
		return err
	}
	rel, err := p.slots.Acquire(p.ctx, ffx.Import)
	if err != nil {
		return err
	}
	defer rel()
	if err := p.away(); err != nil { // the wait was long enough for the disk to go
		return err
	}
	dir := p.dir(j)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	part := filepath.Join(dir, ".vod.mp4.part")
	os.Remove(part) // a run cut off by a restart starts over
	if err := p.still(j); err != nil {
		return err
	}
	ctx, src, done, err := p.source(p.ctx, j.Source, j.Pinned)
	if err != nil {
		return err
	}
	err = p.media.Conform(ctx, src, *j.Plan, p.cfg.Profile, part)
	done()
	if err != nil {
		os.Remove(part)
		return fmt.Errorf("%s: %w", j.Plan.Action, err)
	}
	if err := os.Rename(part, filepath.Join(dir, "vod.mp4")); err != nil {
		return err
	}
	j.Stage = StageDerive
	return nil
}

// Meta is meta.json next to vod.mp4: what a node needs to serve the file.
type Meta struct {
	ID     string `json:"id"`
	Kind   string `json:"kind,omitempty"`
	Output Output `json:"output"`
}

func (p *Pipeline) derive(j *Job) error {
	if err := p.waitWritable(); err != nil {
		return err
	}
	rel, err := p.slots.Acquire(p.ctx, ffx.Import)
	if err != nil {
		return err
	}
	defer rel()
	if err := p.away(); err != nil { // the wait was long enough for the disk to go
		return err
	}
	dir := p.dir(j)
	mp4 := filepath.Join(dir, "vod.mp4")
	out := &Output{Dir: dir}
	if j.Probe != nil {
		out.Duration = j.Probe.Duration
	}
	// the source is read again only for its subtitles (FFmedia)
	ctx, dj := p.ctx, *j
	if j.Probe != nil && len(j.Probe.Of("subtitle")) > 0 {
		c, src, done, err := p.source(p.ctx, j.Source, j.Pinned)
		if err != nil {
			return err
		}
		defer done()
		ctx, dj.Source = c, src
	}
	if len(j.Subs) == 0 { // a copy from another server brings them itself
		dj.Sidecars = sidecars(j.Source, func(path string) (*os.File, error) { return p.openSidecar(path, j.Pinned) })
	}
	if err := p.media.Derive(ctx, dj, mp4, dir, out); err != nil {
		return fmt.Errorf("derive: %w", err)
	}
	q, size, err := QuickHash(mp4)
	if err != nil {
		return err
	}
	st, err := os.Stat(mp4)
	if err != nil {
		return err
	}
	// the file under an id never changes, so the quick hash of the
	// output is a strong validator; mirrors serve the same ETag
	out.Size, out.ETag, out.ModTime = size, `"`+q[:32]+`"`, st.ModTime().UTC()
	if out.Probe != nil {
		if pl, err := ffx.Decide(*out.Probe, ffx.CompatProfile); err == nil {
			out.NeedsVariant = pl.Action == ffx.Encode
		}
	}
	b, err := json.MarshalIndent(Meta{ID: j.ID, Kind: j.Kind, Output: *out}, "", " ")
	if err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(dir, "meta.json"), b); err != nil {
		return err
	}
	j.Output, j.Stage = out, StageReady
	return nil
}
