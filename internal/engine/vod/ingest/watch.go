package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Folder is a Watch Folder of a server: a directory scanned for new
// movies or series.
type Folder struct {
	Path string `json:"path"`
	Kind string `json:"kind"` // movie or series
	// ID: the panel's folder (0: a folder of the config file). Off: not
	// scanned now.
	ID  int64 `json:"id,omitempty"`
	Off bool  `json:"off,omitempty"`
}

// VideoExts are the file types a Watch Folder picks up.
var VideoExts = map[string]bool{".mkv": true, ".mp4": true, ".m4v": true, ".avi": true, ".mov": true, ".ts": true,
	".m2ts": true, ".mts": true, ".wmv": true, ".mpg": true, ".mpeg": true, ".webm": true, ".flv": true, ".vob": true}

// besideExts are files that lie next to a video and are no video: a scan
// does not list them as not recognised.
var besideExts = map[string]bool{".srt": true, ".vtt": true, ".ass": true, ".ssa": true, ".sub": true, ".idx": true, ".nfo": true,
	".jpg": true, ".jpeg": true, ".png": true, ".txt": true, ".sfv": true, ".md5": true}

// Scan limits: the file names one result lists, and how a walk gives way
// to the viewers' disk reads (after every walkBatch entries it rests as
// long as they took, at most walkRest).
const (
	maxScanNames = 200
	// emptiedFor: how long a folder that had video files and has none is
	// reported as emptied (a drive that is not mounted; after it, the
	// operator has seen it or cleared the folder on purpose)
	emptiedFor = 24 * time.Hour
	// maxPanelFolders bounds the panel's folders on one server;
	// maxReportNames the file names of all results in one report (the
	// newest results keep theirs)
	maxPanelFolders = 200
	maxReportNames  = 2000
	// viewFor: how long the report goes by the last look at the folders'
	// directories before it asks for a new one
	viewFor   = 30 * time.Second
	walkBatch = 256
	walkRest  = 50 * time.Millisecond
)

// Watcher scans Watch Folders on an interval: the folders of the config
// file and the ones the panel manages (Order). A file is queued once it has
// the same size and time at two looks (a copy still running is left alone);
// hidden files and partial downloads are skipped. It only reads: a scan
// never creates, changes or deletes a file, and what a folder no longer has
// (emptied, or its drive not mounted) stays in the library.
//
// There are no change events: every folder is scanned every Interval, which
// is also what a network drive (NFS, SMB) needs. A scan reads the directory
// entries and one stat per video file; no file is opened.
type Watcher struct {
	Folders  []Folder      // of the config file
	Interval time.Duration // default 5 min
	// Settle: a file must have been the same for this long before it is
	// taken (0: since the scan before). A scan that was asked for looks at
	// new files again after it instead of leaving them to the next scan.
	Settle time.Duration
	// Roots are the directories the panel may name folders in; Own the
	// server's own directories (library, cache, recordings), which no
	// folder may be, be in or be above.
	Roots []string
	Own   []string
	// Index gives a lookup of the files the import knows (Pipeline.Index);
	// Add queues one, found by the panel's folder (0: one of the config).
	Index func() func(path string, size int64, mod time.Time) (Stage, bool)
	Add   func(path, kind string, folder int64) error
	// Away says why nothing can be taken in now (the library's disk); nil: never.
	Away func() error
	// File keeps the panel's folders over a restart ("": not kept).
	File string
	// Changed is called when an answer Main waits for is there.
	Changed func()
	Log     *slog.Logger

	scanning sync.Mutex // one scan at a time

	mu      sync.Mutex
	panel   []Folder
	seen    map[int64]map[string]fileState // folder → path → what the last look saw
	last    map[int64]*uplink.VODWatchResult
	dry     map[int64]*uplink.VODWatchResult
	busy    map[int64]bool
	full    map[int64]bool      // the folder had video files at its last scan that found any
	empty   map[int64]time.Time // since when it has none
	listing *uplink.VODWatchListing
	view    *watchView // the folders as last looked at (Report never touches the disk)
	dirty   bool       // the panel's list changed since
	viewing bool       // a look for the report is running
	reqs    chan uplink.VODWatchScan
}

type fileState struct {
	size  int64
	mod   time.Time
	since time.Time // first seen like this
}

// watchView is what the report says of the folders: checked against the
// disk by a scan or by a look in the background, never by the report
// itself (a network drive that hangs must not hold the server's reports).
type watchView struct {
	roots []string
	list  []watched
	at    time.Time
}

// watched is a folder as it is scanned.
type watched struct {
	Folder
	id      int64  // Folder.ID, or below 0 for a folder of the config
	root    string // what is walked ("": refused, or not there)
	refused string // uplink.VODWatchErr*
	detail  string
}

func partial(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	for _, s := range []string{".part", ".tmp", ".crdownload", ".!qb", ".partial"} {
		if strings.HasSuffix(strings.ToLower(name), s) {
			return true
		}
	}
	return false
}

func (w *Watcher) log() *slog.Logger {
	if w.Log == nil {
		return slog.Default()
	}
	return w.Log
}

// Load reads the panel's folders kept by an earlier run.
func (w *Watcher) Load() {
	if w.File == "" {
		return
	}
	b, err := os.ReadFile(w.File)
	if err != nil {
		return
	}
	var list []Folder
	if err := json.Unmarshal(b, &list); err != nil {
		w.log().Warn("watch folders: the panel's list is unreadable, dropped", "err", err)
		return
	}
	w.mu.Lock()
	w.panel = list
	w.mu.Unlock()
}

// Order applies what Main asks: its folders, scans, a directory listing.
func (w *Watcher) Order(o uplink.VODWatchOrder) {
	if o.Set {
		list := make([]Folder, 0, len(o.Folders))
		for _, f := range o.Folders {
			if f.ID > 0 && len(list) < maxPanelFolders {
				list = append(list, Folder{Path: f.Path, Kind: f.Kind, ID: f.ID, Off: f.Off})
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		w.mu.Lock()
		w.panel, w.dirty = list, true
		for _, m := range []map[int64]*uplink.VODWatchResult{w.last, w.dry} {
			for id := range m {
				if id > 0 && !hasFolder(list, id) {
					delete(m, id)
				}
			}
		}
		for id := range w.seen {
			if id > 0 && !hasFolder(list, id) {
				delete(w.seen, id)
				delete(w.full, id)
				delete(w.empty, id)
			}
		}
		w.mu.Unlock()
		if w.File != "" {
			b, _ := json.Marshal(list)
			tmp := w.File + ".tmp"
			if err := os.WriteFile(tmp, b, 0o640); err == nil {
				err = os.Rename(tmp, w.File)
				if err != nil {
					w.log().Warn("watch folders: the panel's list not kept", "err", err)
				}
			}
		}
		w.log().Info("watch folders: the panel's list applied", "folders", len(list))
	}
	if o.List != nil {
		go func(q uplink.VODWatchList) { // reads a directory: not on the control stream's goroutine
			l := w.List(q.Path)
			l.Ref = q.Ref
			w.mu.Lock()
			w.listing = &l
			w.mu.Unlock()
			w.changed()
		}(*o.List)
	}
	for _, s := range o.Scan {
		w.mu.Lock()
		reqs := w.reqs
		w.mu.Unlock()
		if reqs == nil {
			continue // not running
		}
		select {
		case reqs <- s:
		default:
			w.log().Warn("watch folders: too many scans asked for, one dropped", "folder", s.Folder)
		}
	}
}

func hasFolder(list []Folder, id int64) bool {
	for _, f := range list {
		if f.ID == id {
			return true
		}
	}
	return false
}

func (w *Watcher) changed() {
	if w.Changed != nil {
		w.Changed()
	}
}

// folders are the folders in force: the config's, then the panel's, each
// with the directory to walk or why it is refused. A folder of the panel
// with the path of one of the config takes its place (the operator took it
// over); a refused one changes nothing.
func (w *Watcher) folders() []watched {
	at := time.Now()
	w.mu.Lock()
	panel := append([]Folder(nil), w.panel...)
	w.dirty = false
	w.mu.Unlock()
	list := w.check(panel)
	roots := w.roots()
	w.mu.Lock()
	if w.view == nil || !at.Before(w.view.at) { // two looks at once: the newer one stays
		w.view = &watchView{roots: roots, list: list, at: at}
	}
	w.mu.Unlock()
	return list
}

func (w *Watcher) check(panel []Folder) []watched {
	conf := make([]watched, 0, len(w.Folders))
	for i, f := range w.Folders {
		root, err := filepath.Abs(f.Path)
		if err != nil {
			continue
		}
		conf = append(conf, watched{Folder: f, id: -int64(i + 1), root: root})
	}
	var taken []string // what accepted folders cover
	var out []watched
	for _, f := range panel {
		x := watched{Folder: f, id: f.ID}
		over := -1
		for i, c := range conf {
			if c.root == f.Path {
				over = i
			}
		}
		var others []string
		for i, c := range conf {
			if i != over {
				others = append(others, resolved(c.root))
			}
		}
		x.root, x.refused, x.detail = w.allowed(f.Path, over >= 0, append(others, taken...))
		if x.refused == "" && f.Kind != KindMovie && f.Kind != KindSeries {
			x.root, x.refused, x.detail = "", uplink.VODWatchErrPath, "kind must be movie or series"
		}
		if !refusal(x.refused) {
			if over >= 0 {
				conf = append(conf[:over], conf[over+1:]...)
			}
			if x.root != "" {
				taken = append(taken, x.root)
			} else {
				taken = append(taken, f.Path)
			}
		}
		out = append(out, x)
	}
	return append(conf, out...)
}

// refusal: the code says the folder breaks a rule (else it only cannot be
// read now).
func refusal(code string) bool {
	switch code {
	case uplink.VODWatchErrPath, uplink.VODWatchErrOutside, uplink.VODWatchErrSystem, uplink.VODWatchErrOverlap:
		return true
	}
	return false
}

// ImportFolders are the directories a file may be imported from by its
// path: the folders that are scanned.
func (w *Watcher) ImportFolders() []string {
	var out []string
	for _, f := range w.folders() {
		if !f.Off && f.root != "" && !refusal(f.refused) {
			out = append(out, f.root)
		}
	}
	return out
}

// State looks at the folders and returns them with their last results.
func (w *Watcher) State() *uplink.VODWatch {
	w.folders()
	return w.Report()
}

// Report is the folders with their last results, for the server's report.
// It goes by the last look at the folders and never reads the disk itself;
// when that look is old, or the panel's list changed since, one starts in
// the background and Changed says when it is there.
func (w *Watcher) Report() *uplink.VODWatch {
	iv := w.Interval
	if iv <= 0 {
		iv = 5 * time.Minute
	}
	st := &uplink.VODWatch{Every: int(iv / time.Second)}
	w.mu.Lock()
	defer w.mu.Unlock()
	v := w.view
	if (v == nil || w.dirty || time.Since(v.at) > viewFor) && !w.viewing {
		w.viewing = true
		tell := v == nil || w.dirty
		go func() {
			w.folders()
			w.mu.Lock()
			w.viewing = false
			w.mu.Unlock()
			if tell {
				w.changed()
			}
		}()
	}
	if v == nil {
		return st
	}
	st.Roots = v.roots
	names := 0
	for _, f := range v.list {
		s := uplink.VODWatchState{ID: f.id, Path: f.Path, Kind: f.Kind, Off: f.Off, Scanning: w.busy[f.id], Last: w.last[f.id], Dry: w.dry[f.id]}
		if refusal(f.refused) {
			s.Refused, s.Detail = f.refused, f.detail
		}
		st.Folders = append(st.Folders, s)
		names += resultNames(s.Last) + resultNames(s.Dry)
	}
	if names > maxReportNames { // the newest results keep their names
		var all []**uplink.VODWatchResult
		for i := range st.Folders {
			for _, r := range []**uplink.VODWatchResult{&st.Folders[i].Last, &st.Folders[i].Dry} {
				if resultNames(*r) > 0 {
					all = append(all, r)
				}
			}
		}
		sort.SliceStable(all, func(i, j int) bool { return (*all[i]).At.After((*all[j]).At) })
		left := maxReportNames
		for _, r := range all {
			if n := len((*r).Files); n <= left {
				left -= n
				continue
			}
			short := **r // the kept result is not changed
			short.Files, short.More = nil, true
			*r, left = &short, 0
		}
	}
	st.Listing = w.listing
	return st
}

func resultNames(r *uplink.VODWatchResult) int {
	if r == nil {
		return 0
	}
	return len(r.Files)
}

// Scan does one pass over every folder and returns how many files it
// queued.
func (w *Watcher) Scan(ctx context.Context) int {
	added := 0
	for _, f := range w.folders() {
		if ctx.Err() != nil {
			break
		}
		if f.Off || refusal(f.refused) {
			continue
		}
		added += w.scan(ctx, f, uplink.VODWatchScan{Folder: f.id}).New
	}
	return added
}

// ScanFolder scans one folder now (req.Dry: only says what it would take)
// and returns the result; nil: no such folder, or it is off or refused.
func (w *Watcher) ScanFolder(ctx context.Context, req uplink.VODWatchScan) *uplink.VODWatchResult {
	for _, f := range w.folders() {
		if f.id == req.Folder && !f.Off && !refusal(f.refused) {
			return w.scan(ctx, f, req)
		}
	}
	return nil
}

// scan is one scan of a folder. asked (a Ref, or a dry run): new files are
// looked at again after Settle instead of waiting for the next scan.
func (w *Watcher) scan(ctx context.Context, f watched, req uplink.VODWatchScan) *uplink.VODWatchResult {
	w.scanning.Lock()
	defer w.scanning.Unlock()
	log := w.log()
	w.mu.Lock()
	if w.busy == nil {
		w.busy, w.seen = map[int64]bool{}, map[int64]map[string]fileState{}
		w.full, w.empty = map[int64]bool{}, map[int64]time.Time{}
		w.last, w.dry = map[int64]*uplink.VODWatchResult{}, map[int64]*uplink.VODWatchResult{}
	}
	w.busy[f.id] = true
	seen := w.seen[f.id]
	w.mu.Unlock()

	start := time.Now()
	res := &uplink.VODWatchResult{Ref: req.Ref, At: start.UTC(), Skipped: map[string]int{}}
	var news, skipped []uplink.VODWatchFile
	skip := func(name, reason string) {
		res.Skipped[reason]++
		if len(skipped) < maxScanNames {
			skipped = append(skipped, uplink.VODWatchFile{Name: name, Reason: reason})
		}
	}
	now := map[string]fileState{}
	type file struct {
		path, name string
		st         fileState
	}
	var take, fresh []file
	fail := func(code string, err error) {
		res.Error = code
		if err != nil {
			res.Detail = err.Error()
		}
	}
	root := f.root
	var away error
	if w.Away != nil {
		away = w.Away()
	}
	switch {
	case f.refused != "": // not there, or not readable (a rule broken: not scanned at all)
		res.Error, res.Detail = f.refused, f.detail
	case away != nil:
		fail(uplink.VODWatchErrLibrary, away)
	default:
		if st, err := os.Stat(root); err != nil {
			fail(statCode(err), err)
		} else if !st.IsDir() {
			fail(uplink.VODWatchErrNotDir, nil)
		}
	}
	if res.Error == "" {
		lookup := func(string, int64, time.Time) (Stage, bool) { return "", false }
		if w.Index != nil {
			lookup = w.Index()
		}
		n, batch := 0, time.Now()
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if n++; n%walkBatch == 0 { // give way to the viewers' reads
				rest := min(time.Since(batch), walkRest)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(rest):
				}
				batch = time.Now()
			}
			name := relName(root, path)
			if err != nil {
				if path == root {
					return err
				}
				log.Warn("watch folder: not readable", "path", path, "err", err)
				skip(name, uplink.VODWatchSkipUnread)
				return nil
			}
			if path == root {
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") { // hidden: not even counted
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if partial(d.Name()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				skip(name, uplink.VODWatchSkipWriting)
				return nil
			}
			if d.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(path))
			if !d.Type().IsRegular() { // a link is never followed: it may lead out of the folder
				if !besideExts[ext] {
					skip(name, uplink.VODWatchSkipLink)
				}
				return nil
			}
			if !VideoExts[ext] {
				if !besideExts[ext] {
					skip(name, uplink.VODWatchSkipUnknown)
				}
				return nil
			}
			info, err := d.Info()
			if err != nil {
				skip(name, uplink.VODWatchSkipUnread)
				return nil
			}
			res.Found++
			st := fileState{size: info.Size(), mod: info.ModTime(), since: start}
			prev, was := seen[path]
			same := was && prev.size == st.size && prev.mod.Equal(st.mod)
			if same {
				st.since = prev.since
			}
			now[path] = st
			if stage, ok := lookup(path, st.size, st.mod); ok {
				switch stage {
				case StageRemoved:
					skip(name, uplink.VODWatchSkipDeleted)
				case StageDuplicate:
					skip(name, uplink.VODWatchSkipDuplicate)
				case StageFailed:
					skip(name, uplink.VODWatchSkipFailed)
				default:
					res.Known++
				}
				return nil
			}
			switch {
			case st.size == 0:
				skip(name, uplink.VODWatchSkipWriting)
			case same && start.Sub(st.since) >= w.Settle:
				take = append(take, file{path, name, st})
			default: // new or changed: not yet
				fresh = append(fresh, file{path, name, st})
			}
			return nil
		})
		if err != nil {
			if ctx.Err() != nil {
				fail(uplink.VODWatchErrCanceled, nil)
			} else {
				log.Warn("watch folder: scan", "folder", root, "err", err)
				fail(statCode(err), err)
			}
		}
	}
	// a scan that was asked for does not leave new files to the next one:
	// it looks at them again after Settle
	asked := req.Ref != "" || req.Dry
	if res.Error == "" && asked && len(fresh) > 0 {
		select {
		case <-ctx.Done():
		case <-time.After(w.Settle):
		}
		var still []file
		for _, x := range fresh {
			if info, err := os.Lstat(x.path); err == nil && info.Mode().IsRegular() && info.Size() == x.st.size && info.ModTime().Equal(x.st.mod) {
				take = append(take, x)
			} else {
				delete(now, x.path) // changed meanwhile: seen anew by the next scan
				still = append(still, x)
			}
		}
		fresh = still
	}
	for _, x := range fresh {
		skip(x.name, uplink.VODWatchSkipWriting)
	}
	if res.Error == "" {
		sort.Slice(take, func(i, j int) bool { return take[i].path < take[j].path })
		for _, x := range take {
			if !req.Dry {
				if err := w.Add(x.path, f.Kind, max(f.id, 0)); err != nil {
					log.Warn("watch folder: not queued", "path", x.path, "err", err)
					skip(x.name, uplink.VODWatchSkipUnread)
					continue
				}
			}
			res.New++
			if len(news) < maxScanNames {
				news = append(news, uplink.VODWatchFile{Name: x.name})
			}
		}
		first := false
		w.mu.Lock()
		switch since, was := w.empty[f.id]; {
		case req.Dry:
			res.Emptied = res.Found == 0 && w.full[f.id]
		case res.Found > 0:
			w.full[f.id] = true
			delete(w.empty, f.id)
		case !w.full[f.id]:
		case !was:
			w.empty[f.id], res.Emptied, first = start, true, true
		case start.Sub(since) < emptiedFor:
			res.Emptied = true
		default:
			delete(w.full, f.id)
			delete(w.empty, f.id)
		}
		w.mu.Unlock()
		if first {
			log.Warn("watch folder: it had video files and has none now (emptied, or its drive is not mounted): nothing is removed", "folder", root)
		}
	}
	sort.SliceStable(skipped, func(i, j int) bool { return skipped[i].Name < skipped[j].Name })
	res.Files = append(news, skipped...)
	total := res.New
	for _, c := range res.Skipped {
		total += c
	}
	if len(res.Files) > maxScanNames {
		res.Files = res.Files[:maxScanNames]
	}
	res.More = total > len(res.Files)
	if len(res.Skipped) == 0 {
		res.Skipped = nil
	}
	res.Ms = time.Since(start).Milliseconds()

	w.mu.Lock()
	delete(w.busy, f.id)
	if res.Error == "" { // a folder that could not be read keeps what was seen of it
		w.seen[f.id] = now
	}
	if req.Dry {
		w.dry[f.id] = res
	} else {
		w.last[f.id] = res
	}
	w.mu.Unlock()
	if asked {
		w.changed()
	}
	return res
}

// relName is a path below root as a result lists it.
func relName(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.Base(path)
	}
	rel = filepath.ToSlash(rel)
	if len(rel) > 300 {
		rel = "…" + strings.ToValidUTF8(rel[len(rel)-300:], "")
	}
	return rel
}

// statCode words why a directory cannot be read.
func statCode(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return uplink.VODWatchErrMissing
	case errors.Is(err, fs.ErrPermission):
		return uplink.VODWatchErrDenied
	}
	return uplink.VODWatchErrUnread
}

// Run scans until ctx ends: once at the start, then every interval, and
// when Main asks for a scan (Order).
func (w *Watcher) Run(ctx context.Context) {
	iv := w.Interval
	if iv <= 0 {
		iv = 5 * time.Minute
	}
	reqs := make(chan uplink.VODWatchScan, 32)
	w.mu.Lock()
	w.reqs = reqs
	w.mu.Unlock()
	t := time.NewTicker(iv)
	defer t.Stop()
	w.Scan(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.Scan(ctx)
		case r := <-reqs:
			if r.Ref == "" {
				r.Ref = "-"
			}
			w.ScanFolder(ctx, r)
		}
	}
}

// FolderVideos are the video files of a folder imported by path (#109):
// for a movie the largest one, for a series every one (a season pack), by
// name. Samples (a "sample" file or
// folder), hidden files and partial downloads are left out.
func FolderVideos(dir, kind string) ([]string, error) {
	root := filepath.Clean(dir)
	type video struct {
		path string
		size int64
	}
	var list []video
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		name := d.Name()
		if partial(name) || strings.Contains(strings.ToLower(name), "sample") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !VideoExts[strings.ToLower(filepath.Ext(name))] {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		list = append(list, video{path, info.Size()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errors.New("no video file in the folder")
	}
	if kind != KindSeries {
		best := list[0]
		for _, v := range list[1:] {
			if v.size > best.size {
				best = v
			}
		}
		return []string{best.path}, nil
	}
	out := make([]string, len(list))
	for i, v := range list {
		out[i] = v.path
	}
	sort.Strings(out)
	return out, nil
}
