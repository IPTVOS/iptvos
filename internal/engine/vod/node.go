// Package vod is the VOD side of a stream server (docs/stream-engine.md,
// "Phase 6: VOD"). A node that holds a library imports files
// (internal/engine/vod/ingest) and is their home node; mirrors and LBs
// serve them through a pull-through cache (internal/engine/vod/cache) from
// the home node and its mirrors. Delivery is the file itself with HTTP
// Range requests: no transcoding on play. Old devices on lines set to
// "variant" get a compatibility variant (internal/engine/vod/variant).
//
// A VOD node only serves files: it never opens a live source, holds a
// live buffer or seeds a channel (the agent refuses channels in its
// config when vod.node is set).
package vod

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
	"github.com/IPTVOS/iptvos/internal/engine/vod/prepared"
	"github.com/IPTVOS/iptvos/internal/engine/vod/variant"
)

// Config is "vod" in the agent config.
type Config struct {
	// Node makes the server a VOD node: files only, no channels.
	Node bool `json:"node,omitempty"`
	// Library and StateDir turn the import on: the node is the home node
	// of what it imports. Both absolute.
	Library  string     `json:"library,omitempty"`
	StateDir string     `json:"state_dir,omitempty"`
	FFmpeg   ffx.Config `json:"ffmpeg"`
	// FFmpegSlots is how many FFmpeg runs go at once (default 2);
	// VariantSlots how many of them may be variants (default 1).
	FFmpegSlots  int                `json:"ffmpeg_slots,omitempty"`
	VariantSlots int                `json:"variant_slots,omitempty"`
	Profile      *ffx.Profile       `json:"profile,omitempty"` // conformance; default: keep the resolution
	Derivatives  ingest.Derivatives `json:"derivatives"`
	WatchFolders []ingest.Folder    `json:"watch_folders,omitempty"`
	// WatchInterval between scans, e.g. "5m" (default).
	WatchInterval string `json:"watch_interval,omitempty"`
	// WatchRoots are the directories the panel may name Watch Folders in
	// (ingest/watchpath.go). Absent: watch/ of a default layout, else none;
	// an empty list: none.
	WatchRoots []string `json:"watch_roots,omitempty"`
	// VariantPrebuild is how many of the most popular titles get their
	// variant in advance (default 20; -1 none).
	VariantPrebuild int `json:"variant_prebuild,omitempty"`
	// Cache is the pull-through cache of a mirror or an LB (its own pool,
	// apart from the live buffers).
	Cache *cache.Config `json:"cache,omitempty"`
	// RetryAfter of a 503 in seconds (default 30).
	RetryAfter int `json:"retry_after,omitempty"`
	// Writable says whether imports and variants may write now (the
	// recording store's disk check); nil: always.
	Writable func() bool `json:"-"`
	// CatchupFirst says that recordings on the library's disk are being
	// deleted for space: imports and variants wait; nil: never.
	CatchupFirst func() bool `json:"-"`
	// Media replaces FFmpeg in the import (tests); nil: FFmpeg.
	Media ingest.Media `json:"-"`
	// KeepDir is where the node remembers its library (library.go), on
	// another disk than the library's: the agent's state directory. "":
	// StateDir.
	KeepDir string `json:"-"`
	// Own are more directories of the server itself (recordings): no Watch
	// Folder of the panel in or above one. The library, the cache and the
	// agent's state (KeepDir) are own without being named here.
	Own []string `json:"-"`
}

// Validate checks the config.
func (c *Config) Validate() error {
	if (c.Library == "") != (c.StateDir == "") {
		return errors.New("vod: library and state_dir go together")
	}
	if c.Library != "" && (!filepath.IsAbs(c.Library) || !filepath.IsAbs(c.StateDir)) {
		return errors.New("vod: library and state_dir must be absolute")
	}
	if len(c.WatchFolders) > 0 && c.Library == "" {
		return errors.New("vod: watch folders need a library")
	}
	for _, f := range c.WatchFolders {
		if f.Kind != ingest.KindMovie && f.Kind != ingest.KindSeries {
			return fmt.Errorf("vod: watch folder %q: kind must be movie or series", f.Path)
		}
	}
	if c.WatchInterval != "" {
		if _, err := time.ParseDuration(c.WatchInterval); err != nil {
			return fmt.Errorf("vod: watch_interval: %w", err)
		}
	}
	return nil
}

// File is a VOD file as Main lists it to a node.
type File struct {
	ID           string
	Num          uint64 // what tokens and play URLs name
	Size         int64
	ETag         string
	NeedsVariant bool
	Pinned       bool
	HLS          bool
	WantMedia    bool           // Main asks what is in it (WantedMedia)
	SubsRev      string         // the set of subtitles Main added to it ("": none), subs.go
	SubsURL      string         // where its home node reads them from Main
	SubsAsk      bool           // Main asks its home node which set it has (SubsTaken)
	DurationMS   int64          // its length (0: Main did not say); what it is paced by
	Origins      []cache.Origin // home node first, then mirrors (the node itself left out)
}

// watchSettle: a file in a Watch Folder must have been the same for this
// long before it is taken (ingest.Watcher.Settle).
const watchSettle = 10 * time.Second

// Node is the VOD part of an agent.
type Node struct {
	cfg      Config
	log      *slog.Logger
	pipe     *ingest.Pipeline // nil without a library
	watch    *ingest.Watcher
	variants *variant.Manager
	copies   *prepared.Manager // the 24/7 channels' prepared copies (nil without a library)
	lib      *library
	pull     atomic.Pointer[puller] // nil without a cache
	client   *http.Client
	runner   *ffx.Runner
	slots    *ffx.Slots

	mu      sync.Mutex
	byNum   map[uint64]File
	byID    map[string]File
	lines   map[uint64]variant.Mode
	popular []string
	alarms  []cache.Alarm
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	masterMissed map[string]time.Time // master playlists whose named set the home did not have (subs.go)

	prefetch   chan struct{}       // a pinned file may be missing from the cache
	fetching   map[string]bool     // pinned files being fetched
	pinsTooBig map[string]bool     // pinned files larger than the cache (mirror.go)
	pinRetry   map[string]pinRetry // pinned files that failed: their next try
	noSubs     map[string]bool     // pinned files whose origins have no subtitle list (older servers): not asked again
	subsKick   chan struct{}       // the list of files changed: added subtitles may have (subs.go)
	subsRetry  map[string]pinRetry // files whose added subtitles failed: their next try
	subsFetch  func(ctx context.Context, url string) ([]byte, error)
	ffmpeg     bool     // the import uses FFmpeg (not a test's fake)
	check      *checker // the library's files (nil without one)
	onLoad     func()   // the library is back (OnLoad)
	clientFor  func(cache.Origin) *http.Client
}

// puller is the cache and what fills it.
type puller struct {
	store *cache.Store
	*cache.Puller
}

func (n *Node) store() *cache.Store {
	if p := n.pull.Load(); p != nil {
		return p.store
	}
	return nil
}

// openCache opens the cache, unless it is open or there is none.
func (n *Node) openCache() error {
	if n.cfg.Cache == nil || n.pull.Load() != nil {
		return nil
	}
	s, err := cache.Open(*n.cfg.Cache, n.log)
	if err != nil {
		return err
	}
	n.pull.Store(&puller{s, &cache.Puller{Store: s, Client: n.client, ClientFor: n.clientFor, Log: n.log, RetryAfter: n.cfg.RetryAfter, OnAlarm: n.alarm}})
	n.setPins()
	return nil
}

// New sets up the node: import (with a library), cache (with a cache
// config). Origin requests of the cache use client (mutual TLS between
// LBs); nil: http.DefaultClient.
func New(cfg Config, client *http.Client, log *slog.Logger) (*Node, error) {
	return newNode(cfg, client, log, cfg.Media, nil)
}

// newNode is New with the media work replaceable (tests): nil means FFmpeg.
func newNode(cfg Config, client *http.Client, log *slog.Logger, media ingest.Media, enc variant.Encoder) (*Node, error) {
	if log == nil {
		log = slog.Default()
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	n := &Node{cfg: cfg, client: client, log: log.With("part", "vod"), byNum: map[uint64]File{}, byID: map[string]File{}, lines: map[uint64]variant.Mode{},
		prefetch: make(chan struct{}, 1), fetching: map[string]bool{}, pinsTooBig: map[string]bool{}, pinRetry: map[string]pinRetry{},
		noSubs: map[string]bool{}, subsKick: make(chan struct{}, 1), subsRetry: map[string]pinRetry{}}
	total, vcap := cfg.FFmpegSlots, cfg.VariantSlots
	if total <= 0 {
		total = 2
	}
	if vcap <= 0 {
		vcap = 1
	}
	n.slots = ffx.NewSlots(total, vcap)
	n.runner = ffx.NewRunner(cfg.FFmpeg, n.log)
	if cfg.Library != "" {
		prof := ffx.DefaultProfile
		if cfg.Profile != nil {
			prof = *cfg.Profile
		}
		if media == nil {
			media = &ingest.FFmedia{R: n.runner, Make: cfg.Derivatives}
			n.ffmpeg = true
		}
		if enc == nil {
			enc = variant.FFencoder{R: n.runner}
		}
		p, err := ingest.Open(ingest.Config{StateDir: cfg.StateDir, LibraryDir: cfg.Library, Profile: prof, Writable: cfg.Writable,
			CatchupFirst: cfg.CatchupFirst, Hold: true, Away: n.present, Faulty: func(id string) bool { return n.check.faulty(id) }}, media, n.slots, n.log)
		if err != nil {
			return nil, err
		}
		n.pipe = p
		n.lib = newLibrary(cfg, n.log)
		n.check = newChecker(n)
		n.variants = &variant.Manager{Library: cfg.Library, Enc: enc, Slots: n.slots, Log: n.log, Writable: n.writable}
		n.copies = &prepared.Manager{Library: cfg.Library, R: n.runner, Slots: n.slots, Log: n.log, Writable: n.writable, Wait: n.CatchupFirst,
			Source: func(id string) (ffx.Probe, bool) {
				j, ok := n.local(id)
				if !ok || j.Output.Probe == nil || n.present() != nil {
					return ffx.Probe{}, false
				}
				return *j.Output.Probe, true
			}}
		iv, _ := time.ParseDuration(cfg.WatchInterval)
		if iv <= 0 {
			iv = 5 * time.Minute
		}
		roots := cfg.WatchRoots
		if r := cfg.LayoutRoot(); roots == nil && r != "" && (cfg.WatchFolders == nil || len(cfg.WatchFolders) > 0) {
			// "watch_folders": [] says this server has none: then the panel
			// gets a root only when "watch_roots" names one
			roots = []string{filepath.Join(r, "watch")}
		}
		keep := cfg.KeepDir
		if keep == "" {
			keep = cfg.StateDir
		}
		// the agent's state is the server's own: no Watch Folder in it (its
		// keys and certificates are there), but for the "watch" directory a
		// default layout has inside it
		var free []string
		if r := cfg.LayoutRoot(); r != "" {
			free = []string{filepath.Join(r, "watch")}
		}
		n.watch = &ingest.Watcher{Folders: cfg.WatchFolders, Interval: iv, Settle: min(iv, watchSettle), Roots: roots,
			Own: append(append(cfg.dirs(), keep), cfg.Own...), Free: free, Index: p.Index, Away: n.present, File: filepath.Join(keep, "watch-folders.json"), Log: n.log,
		}
		w := n.watch
		w.Add = func(path, kind string, folder int64) error {
			_, _, err := p.AddFound(path, kind, folder, w.KeyOf(folder))
			return err
		}
		n.watch.Load()
	}
	if n.pipe != nil {
		if err := n.lib.look(readyJobs(cfg.StateDir, n.log)); err != nil {
			n.check.away(err)
		} else if err := n.load(); err != nil {
			return nil, err
		}
	}
	// a cache beside a library that is away waits for the same disk
	if n.pipe == nil || n.pipe.Loaded() || !n.cacheBeside() {
		if err := n.openCache(); err != nil {
			return nil, err
		}
	}
	return n, nil
}

// writable: the disk has room. A variant is made for a viewer who waits for
// it, so unlike an import it does not wait for catch-up's disk space.
func (n *Node) writable() bool { return n.cfg.Writable == nil || n.cfg.Writable() }

// CatchupFirst: imports wait because catch-up needs the disk.
func (n *Node) CatchupFirst() bool { return n.cfg.CatchupFirst != nil && n.cfg.CatchupFirst() }

// readyJobs are the files a library should have, from its state directory.
func readyJobs(stateDir string, log *slog.Logger) []ingest.Job {
	list, _ := ingest.ReadJobs(stateDir, log)
	return slices.DeleteFunc(list, func(j ingest.Job) bool { return j.Stage != ingest.StageReady || j.Output == nil })
}

func (n *Node) cacheBeside() bool {
	if n.cfg.Cache == nil {
		return false
	}
	root := filepath.Dir(filepath.Clean(n.cfg.Library))
	return under(filepath.Clean(n.cfg.Cache.Hot.Dir), root) || n.cfg.Cache.Cold != nil && under(filepath.Clean(n.cfg.Cache.Cold.Dir), root)
}

// SetClientFor sets how origin requests pick their client (per origin,
// at request time). Call it before serving.
func (n *Node) SetClientFor(f func(cache.Origin) *http.Client) {
	n.clientFor = f
	if p := n.pull.Load(); p != nil {
		p.ClientFor = f
	}
}

// Start runs the import and the Watch Folders.
func (n *Node) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	n.cancel = cancel
	if n.pipe != nil {
		if err := n.runner.Available(); err != nil {
			n.log.Error("vod: FFmpeg not found: the import waits", "err", err)
		}
		n.pipe.Start()
		n.wg.Add(1)
		go func() { defer n.wg.Done(); n.subsLoop(ctx) }()
	}
	if n.check != nil {
		n.wg.Add(1)
		go func() { defer n.wg.Done(); n.check.run(ctx) }()
	}
	if n.watch != nil {
		n.wg.Add(1)
		go func() { defer n.wg.Done(); n.watch.Run(ctx) }()
	}
	if n.cfg.Cache != nil {
		n.wg.Add(1)
		go func() { defer n.wg.Done(); n.prefetchLoop(ctx) }()
	}
}

// Close stops the import, the variants and the downloads.
func (n *Node) Close() {
	if n.cancel != nil {
		n.cancel()
	}
	n.wg.Wait()
	if n.pipe != nil {
		n.pipe.Close()
		n.variants.Close()
		n.copies.Close()
	}
	if p := n.pull.Load(); p != nil {
		p.Close()
	}
}

// Pipeline is the import (nil without a library).
func (n *Node) Pipeline() *ingest.Pipeline { return n.pipe }

// SetCatalog takes Main's list of files: full replaces the list, else the
// files are added or updated and removed ones dropped. Pins follow.
func (n *Node) SetCatalog(files []File, removed []string, full bool) {
	n.mu.Lock()
	if full {
		n.byNum, n.byID = map[uint64]File{}, map[string]File{}
	}
	for _, id := range removed {
		if f, ok := n.byID[id]; ok {
			delete(n.byNum, f.Num)
			delete(n.byID, id)
		}
	}
	for _, f := range files {
		if old, ok := n.byID[f.ID]; ok {
			delete(n.byNum, old.Num)
		}
		n.byID[f.ID] = f
		if f.Num != 0 {
			n.byNum[f.Num] = f
		}
	}
	n.mu.Unlock()
	n.setPins()
	n.kickSubs()
}

func (n *Node) setPins() {
	s := n.store()
	if s == nil {
		return
	}
	n.mu.Lock()
	var pins []string
	for id, f := range n.byID {
		if f.Pinned {
			pins = append(pins, id)
		}
	}
	n.mu.Unlock()
	s.SetPins(pins)
	select { // a mirror fills its cache with its pinned files
	case n.prefetch <- struct{}{}:
	default:
	}
}

// SetLines sets the lines' VOD modes (absent: direct).
func (n *Node) SetLines(modes map[uint64]variant.Mode, full bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if full {
		n.lines = map[uint64]variant.Mode{}
	}
	for l, m := range modes {
		if m == variant.Direct || m == "" {
			delete(n.lines, l)
		} else {
			n.lines[l] = m
		}
	}
}

// SetPopular takes the most popular file ids (most first); the home node
// makes variants for the first ones in advance.
func (n *Node) SetPopular(ids []string) {
	n.mu.Lock()
	n.popular = append([]string(nil), ids...)
	n.mu.Unlock()
	if n.pipe == nil || n.cfg.VariantPrebuild < 0 {
		return
	}
	limit := n.cfg.VariantPrebuild
	if limit == 0 {
		limit = 20
	}
	var files []variant.File
	for _, id := range ids {
		if j, ok := n.pipe.Job(id); ok && j.Stage == ingest.StageReady && j.Output != nil && j.Output.Probe != nil {
			files = append(files, variant.File{ID: id, NeedsVariant: j.Output.NeedsVariant, Probe: *j.Output.Probe})
		}
	}
	n.variants.Prebuild(files, limit)
}

// Lookup finds a file by the id in a play URL: Main's number, or (for a
// file of this node's own library) its id.
func (n *Node) Lookup(pathID string) (File, bool) {
	n.mu.Lock()
	if num, err := strconv.ParseUint(pathID, 10, 64); err == nil {
		if f, ok := n.byNum[num]; ok {
			n.mu.Unlock()
			return f, true
		}
	}
	f, ok := n.byID[pathID]
	n.mu.Unlock()
	if ok {
		return f, true
	}
	if j, ok := n.local(pathID); ok {
		return File{ID: j.ID, Size: j.Output.Size, ETag: j.Output.ETag, NeedsVariant: j.Output.NeedsVariant, HLS: j.Output.HLS}, true
	}
	return File{}, false
}

// LocalFile is the path of a ready file of this node's own library (a
// playout list names it by id).
func (n *Node) LocalFile(id string) (string, bool) {
	j, ok := n.local(id)
	if !ok {
		return "", false
	}
	return filepath.Join(n.cfg.Library, j.ID, "vod.mp4"), true
}

// Copies is what makes the 24/7 channels' prepared copies of this node's
// files (nil: the node has no library).
func (n *Node) Copies() *prepared.Manager { return n.copies }

// local is a ready file of this node's library.
func (n *Node) local(id string) (ingest.Job, bool) {
	if n.pipe == nil {
		return ingest.Job{}, false
	}
	j, ok := n.pipe.Job(id)
	if !ok || j.Stage != ingest.StageReady || j.Output == nil {
		return ingest.Job{}, false
	}
	return j, true
}

// Mode is a line's VOD mode.
func (n *Node) Mode(line uint64) variant.Mode {
	n.mu.Lock()
	defer n.mu.Unlock()
	if m, ok := n.lines[line]; ok {
		return m
	}
	return variant.Direct
}

var derivName = regexp.MustCompile(`^(hls/[A-Za-z0-9_-]+\.(m3u8|ts|m4s|mp4|vtt)|hls/trick/[A-Za-z0-9_-]+\.(jpg|m3u8)|subs/[A-Za-z0-9_-]+\.vtt|poster\.jpg|trick\.vtt)$`)

// SubsList names the list of a file's subtitles for another server
// (origin requests only, JSON: SubList): a new home that copies the file
// takes its subtitles too, which vod.mp4 does not carry (#94).
const SubsList = "subs.json"

// SubList is a file's subtitles (SubsList).
type SubList struct {
	Subtitles []SubFile `json:"subtitles"`
}

// SubFile is one subtitle: its derivative name (subs/<n>-<lang>.vtt) and
// language.
type SubFile struct {
	Name     string `json:"name"`
	Language string `json:"language,omitempty"`
	Forced   bool   `json:"forced,omitempty"`
}

func subsList(subs []ingest.Subtitle) SubList {
	out := SubList{Subtitles: []SubFile{}}
	for _, s := range subs {
		if s.Added != "" { // Main gives them to a new home itself
			continue
		}
		out.Subtitles = append(out.Subtitles, SubFile{Name: s.File, Language: s.Language, Forced: s.Forced})
	}
	return out
}

// Valid reports whether its name is a subtitle's derivative name.
func (s SubFile) Valid() bool { return strings.HasPrefix(s.Name, "subs/") && ValidName(s.Name) }

// Segment reports whether the derivative name is a piece of the film's HLS
// (not a playlist, a subtitle or a trickplay picture).
func Segment(name string) bool {
	if !strings.HasPrefix(name, "hls/") || strings.HasPrefix(name, "hls/trick/") {
		return false
	}
	switch path.Ext(name) {
	case ".ts", ".m4s", ".mp4":
		return true
	}
	return false
}

// ValidName reports whether name is a derivative a viewer may ask for.
func ValidName(name string) bool { return derivName.MatchString(name) && path.Clean(name) == name }

func contentType(name string) string {
	switch path.Ext(name) {
	case ".m3u8":
		return "application/vnd.apple.mpegurl"
	case ".ts":
		return "video/mp2t"
	case ".m4s":
		return "video/iso.segment"
	case ".vtt":
		return "text/vtt; charset=utf-8"
	case ".mp4":
		return "video/mp4"
	}
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		return t
	}
	return "application/octet-stream"
}

// rewritable files carry links that need the viewer's session.
func rewritable(name string) bool {
	return name == "trick.vtt" || strings.HasSuffix(name, ".m3u8")
}

// Serve answers a viewer: name "" is the file itself (the variant for a
// line on "variant" when the file needs one), else a derivative. query
// ("s=<session>") is added to the links in playlists.
func (n *Node) Serve(w http.ResponseWriter, r *http.Request, f File, name string, line uint64, query string) {
	key, want := f.ID, cache.Want{ETag: f.ETag, ContentType: "video/mp4"}
	useVariant := name == "" && variant.UseVariant(n.Mode(line), f.NeedsVariant)
	switch {
	case useVariant:
		key, want = f.ID+"/"+variant.FileName, cache.Want{ContentType: "video/mp4"}
	case name != "":
		if !ValidName(name) {
			http.NotFound(w, r)
			return
		}
		key, want = f.ID+"/"+name, cache.Want{ContentType: contentType(name)}
	}
	if j, ok := n.local(f.ID); ok { // the home node
		n.serveLocal(w, r, j, key, query, true)
		return
	}
	if n.pull.Load() == nil {
		n.unavailable(w, key, errors.New("not in the library and no cache"))
		return
	}
	if name == masterName {
		want = n.masterWant(r.Context(), f, key, want)
	}
	if name != "" && rewritable(name) && query != "" {
		n.serveRewritten(w, r, key, f.Origins, want, query)
		return
	}
	n.pull.Load().ServeHTTP(w, r, key, f.Origins, want)
}

// ServeOrigin answers another node (a mirror or an LB filling its cache):
// from the library or this node's cache only, never pulled from further.
func (n *Node) ServeOrigin(w http.ResponseWriter, r *http.Request, key string) {
	id, name, _ := strings.Cut(key, "/")
	if name != "" && name != variant.FileName && name != SubsList && !ValidName(name) {
		http.NotFound(w, r)
		return
	}
	if j, ok := n.local(id); ok {
		n.serveLocal(w, r, j, key, "", false)
		return
	}
	if n.store() != nil {
		if name == SubsList && n.subsMissing(id) {
			http.NotFound(w, r) // a list without all its subtitles here: none (the copy goes on without them)
			return
		}
		if f, m, ok := n.store().Open(key); ok {
			defer f.Close()
			cache.Serve(w, r, f, m)
			return
		}
	}
	http.NotFound(w, r)
}

func (n *Node) serveLocal(w http.ResponseWriter, r *http.Request, j ingest.Job, key, query string, viewer bool) {
	_, name, _ := strings.Cut(key, "/")
	dir := filepath.Join(n.cfg.Library, j.ID)
	var p string
	m := cache.Meta{Key: key, ContentType: contentType(name)}
	switch name {
	case "":
		p, m.ETag, m.Size, m.ModTime, m.ContentType = filepath.Join(dir, "vod.mp4"), j.Output.ETag, j.Output.Size, j.Output.ModTime, "video/mp4"
	case SubsList:
		b, _ := json.Marshal(subsList(j.Output.Subtitles))
		sum := sha256.Sum256(b)
		m.ETag, m.Size, m.ModTime = `"`+hex.EncodeToString(sum[:16])+`"`, int64(len(b)), j.Output.ModTime
		cache.Serve(w, r, bytes.NewReader(b), m)
		return
	case variant.FileName:
		if !j.Output.NeedsVariant { // nothing to make: the file itself plays
			n.serveLocal(w, r, j, j.ID, query, viewer)
			return
		}
		vm, ok := n.variants.Request(j.ID, *j.Output.Probe)
		if !ok {
			preparing(w, n.cfg.RetryAfter)
			return
		}
		p, m.ETag, m.Size, m.ModTime = n.variants.Path(j.ID), vm.ETag, vm.Size, vm.ModTime
	default:
		p = filepath.Join(dir, filepath.FromSlash(name))
		if name == masterName && j.Output.SubsRev != "" { // a mirror tells by it which set the playlist lists
			m.ETag = subsETag(j.Output.SubsRev)
		}
	}
	f, err := os.Open(p)
	if err != nil {
		if name == "" { // the file itself: say so soon, not at the next round
			n.check.soon(j.ID, false)
		}
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	if m.ETag == "" { // a derivative: its size and time (it never changes under its id)
		if st, err := f.Stat(); err == nil {
			m.ModTime = st.ModTime()
			m.ETag = fmt.Sprintf(`"%x-%x"`, st.Size(), st.ModTime().UnixNano())
		}
	}
	if viewer && query != "" && rewritable(name) {
		b, err := io.ReadAll(io.LimitReader(f, maxPlaylist))
		if err != nil {
			http.Error(w, "read error", http.StatusInternalServerError)
			return
		}
		serveBytes(w, r, rewrite(name, b, query), m)
		return
	}
	cache.Serve(w, r, f, m)
}

const maxPlaylist = 8 << 20

// serveRewritten fills the cache with a small text file at once and
// serves it with the session in its links.
func (n *Node) serveRewritten(w http.ResponseWriter, r *http.Request, key string, origins []cache.Origin, want cache.Want, query string) {
	f, m, err := n.pull.Load().Get(r.Context(), key, origins, want)
	if err != nil {
		var ue *cache.UnavailableError
		if errors.As(err, &ue) && ue.Preparing {
			preparing(w, n.cfg.RetryAfter)
			return
		}
		n.unavailable(w, key, nil) // Get raised the alarm
		return
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxPlaylist))
	if err != nil {
		http.Error(w, "read error", http.StatusInternalServerError)
		return
	}
	_, name, _ := strings.Cut(key, "/")
	serveBytes(w, r, rewrite(name, b, query), m)
}

func serveBytes(w http.ResponseWriter, r *http.Request, b []byte, m cache.Meta) {
	m.ETag = "" // it differs per session
	w.Header().Set("Cache-Control", "no-store")
	cache.Serve(w, r, bytes.NewReader(b), m)
}

// unavailable answers 503 with Retry-After; with err it raises an alarm.
func (n *Node) unavailable(w http.ResponseWriter, key string, err error) {
	if err != nil {
		n.alarm(cache.Alarm{Key: key, At: time.Now().UTC(), Error: err.Error()})
		n.log.Error("vod: file unavailable", "key", key, "err", err)
	}
	ra := n.cfg.RetryAfter
	if ra <= 0 {
		ra = 30
	}
	w.Header().Set("Retry-After", fmt.Sprint(ra))
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "file unavailable", http.StatusServiceUnavailable)
}

// preparing is the answer while a variant is being made.
func preparing(w http.ResponseWriter, retry int) {
	if retry <= 0 {
		retry = 30
	}
	w.Header().Set(cache.StateHeader, cache.Preparing)
	w.Header().Set("Retry-After", fmt.Sprint(retry))
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "preparing", http.StatusServiceUnavailable)
}

// rewrite adds query to every link of a playlist (URI lines and URI="…"
// attributes) or of the trickplay WebVTT (before the #xywh fragment).
func rewrite(name string, b []byte, query string) []byte {
	add := func(u string) string {
		if u == "" || strings.Contains(u, "://") || strings.HasPrefix(u, "/") {
			return u
		}
		frag := ""
		if i := strings.IndexByte(u, '#'); i >= 0 {
			u, frag = u[:i], u[i:]
		}
		if strings.Contains(u, "?") {
			return u + "&" + query + frag
		}
		return u + "?" + query + frag
	}
	lines := strings.Split(string(b), "\n")
	for i, l := range lines {
		t := strings.TrimRight(l, "\r")
		switch {
		case strings.HasSuffix(name, ".vtt"):
			if strings.Contains(t, "#xywh=") {
				lines[i] = add(t)
			}
		case t == "":
		case strings.HasPrefix(t, "#"):
			if j := strings.Index(t, `URI="`); j >= 0 {
				rest := t[j+5:]
				if k := strings.IndexByte(rest, '"'); k >= 0 {
					lines[i] = t[:j+5] + add(rest[:k]) + rest[k:]
				}
			}
		default:
			lines[i] = add(t)
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

func (n *Node) alarm(a cache.Alarm) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.alarms = append(n.alarms, a)
	if len(n.alarms) > 100 {
		n.alarms = n.alarms[len(n.alarms)-100:]
	}
}

// TakeAlarms returns the alarms since the last call (for the report).
func (n *Node) TakeAlarms() []cache.Alarm {
	n.mu.Lock()
	defer n.mu.Unlock()
	a := n.alarms
	n.alarms = nil
	return a
}

// Ready is a file of this node's library Main has not listed yet (it goes
// into the reports until Main lists it).
type Ready struct {
	ID           string  `json:"id"`
	Kind         string  `json:"kind,omitempty"`
	Name         string  `json:"name"`
	Size         int64   `json:"size"`
	ETag         string  `json:"etag"`
	Duration     float64 `json:"duration"`
	NeedsVariant bool    `json:"needs_variant"`
	HLS          bool    `json:"hls"`
	Folder       int64   `json:"folder,omitempty"` // the panel's Watch Folder that found it
	FolderKey    string  `json:"folder_key,omitempty"`
	FolderDir    string  `json:"folder_dir,omitempty"` // the directory it lies in below that folder ("": in it)
}

// Unlisted returns up to max ready files Main has not listed.
func (n *Node) Unlisted(max int) []Ready {
	if n.pipe == nil {
		return nil
	}
	n.mu.Lock()
	listed := make(map[string]bool, len(n.byID))
	for id := range n.byID {
		listed[id] = true
	}
	n.mu.Unlock()
	var out []Ready
	for _, j := range n.pipe.Ready() {
		if listed[j.ID] {
			continue
		}
		r := Ready{ID: j.ID, Kind: j.Kind, Name: filepath.Base(j.Source), Size: j.Output.Size, ETag: j.Output.ETag,
			Duration: j.Output.Duration, NeedsVariant: j.Output.NeedsVariant, HLS: j.Output.HLS}
		// the folder is named only while this server still has that very
		// folder (its number and its key) and the file's path is in it: a
		// number that meets another folder must not give the file to that
		// folder's library
		if n.watch != nil {
			if dir, ok := n.watch.Inside(j.Folder, j.FolderKey, j.Source); ok {
				r.Folder, r.FolderKey, r.FolderDir = j.Folder, j.FolderKey, dir
			}
		}
		out = append(out, r)
		if len(out) >= max {
			break
		}
	}
	return out
}

// Media is what is in a file: its video and audio, and the subtitles beside it.
type Media struct {
	ID    string
	Probe *ffx.Probe
}

// WantedMedia describes up to max of this home node's files Main asks about.
func (n *Node) WantedMedia(max int) []Media {
	if n.pipe == nil {
		return nil
	}
	n.mu.Lock()
	var ids []string
	for id, f := range n.byID {
		if f.WantMedia {
			ids = append(ids, id)
		}
	}
	n.mu.Unlock()
	sort.Strings(ids)
	var out []Media
	for _, id := range ids {
		j, ok := n.pipe.Job(id)
		if !ok || j.Output == nil || j.Output.Probe == nil {
			continue
		}
		p := *j.Output.Probe // subtitles are files of their own beside vod.mp4
		p.Streams = slices.DeleteFunc(slices.Clone(p.Streams), func(s ffx.Stream) bool { return s.Type == "subtitle" })
		for i, s := range j.Output.Subtitles {
			if s.Added != "" { // Main knows its own
				continue
			}
			p.Streams = append(p.Streams, ffx.Stream{Index: i, Type: "subtitle", Codec: s.Codec, Language: s.Language, Forced: s.Forced})
		}
		if out = append(out, Media{ID: id, Probe: &p}); len(out) >= max {
			break
		}
	}
	return out
}

// View is the VOD state for the status page and metrics.
type View struct {
	Queue  *ingest.QueueView `json:"queue,omitempty"`
	Cache  *cache.View       `json:"cache,omitempty"`
	Files  int               `json:"files"` // listed by Main
	Alarms uint64            `json:"alarms"`
}

// View returns the node's VOD state.
func (n *Node) View() View {
	v := View{}
	if n.pipe != nil {
		q := n.pipe.Queue()
		v.Queue = &q
	}
	if n.store() != nil {
		c := n.store().View()
		v.Cache = &c
		v.Alarms = n.pull.Load().Alarms()
	}
	n.mu.Lock()
	v.Files = len(n.byID)
	n.mu.Unlock()
	return v
}

// sortedStages lists the stages in pipeline order (metrics).
func sortedStages(m map[ingest.Stage]int) []ingest.Stage {
	order := map[ingest.Stage]int{ingest.StageHash: 0, ingest.StageVerify: 1, ingest.StageProbe: 2, ingest.StageConform: 3,
		ingest.StageDerive: 4, ingest.StageReady: 5, ingest.StageDuplicate: 6, ingest.StageFailed: 7, ingest.StageRemoved: 8}
	var out []ingest.Stage
	for s := range m {
		out = append(out, s)
	}
	sort.Slice(out, func(a, b int) bool { return order[out[a]] < order[out[b]] })
	return out
}

// Metrics writes the VOD lines of /metrics.
func (n *Node) Metrics(w io.Writer) {
	v := n.View()
	if v.Queue != nil {
		fmt.Fprintf(w, "# HELP iptv_vod_import_jobs VOD import jobs per stage\n# TYPE iptv_vod_import_jobs gauge\n")
		for _, s := range sortedStages(v.Queue.Counts) {
			fmt.Fprintf(w, "iptv_vod_import_jobs{stage=%q} %d\n", s, v.Queue.Counts[s])
		}
		fmt.Fprintf(w, "# HELP iptv_vod_ffmpeg_running FFmpeg runs per class\n# TYPE iptv_vod_ffmpeg_running gauge\n")
		for _, c := range []string{"variant", "import"} {
			fmt.Fprintf(w, "iptv_vod_ffmpeg_running{class=%q} %d\n", c, v.Queue.Slots.Running[c])
		}
	}
	if c := v.Cache; c != nil {
		fmt.Fprintf(w, "# HELP iptv_vod_cache_bytes bytes cached per tier\n# TYPE iptv_vod_cache_bytes gauge\n")
		for i, t := range c.Tiers {
			fmt.Fprintf(w, "iptv_vod_cache_bytes{tier=%q} %d\n", []string{"hot", "cold"}[i], t.Used)
		}
		fmt.Fprintf(w, "# HELP iptv_vod_cache_hits_total cache hits\n# TYPE iptv_vod_cache_hits_total counter\niptv_vod_cache_hits_total %d\n", c.Stats.Hits)
		fmt.Fprintf(w, "# HELP iptv_vod_cache_misses_total cache misses\n# TYPE iptv_vod_cache_misses_total counter\niptv_vod_cache_misses_total %d\n", c.Stats.Misses)
		fmt.Fprintf(w, "# HELP iptv_vod_unavailable_total requests no node could serve (alarms)\n# TYPE iptv_vod_unavailable_total counter\niptv_vod_unavailable_total %d\n", v.Alarms)
	}
}
