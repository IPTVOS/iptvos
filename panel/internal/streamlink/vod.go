package streamlink

// VOD on the stream servers (#34, docs/stream-engine.md "Phase 6: VOD"):
// the panel decides where a file lives and what players see.
//
//   - Import: an admin adds a file (a URL, a file in a server's Watch
//     Folder, an upload); the panel picks its home node (a server with a
//     library: the one asked for, else the most free space, vod/place) and
//     sends it there (MsgVODImport). The home node's reports say how far it
//     is; the list shows queued, importing, ready or failed.
//   - Ready: a file the home node reports as ready (vod_ready) gets its
//     mirrors (servers with a cache, the fewest mirrored files first; they
//     pin it and fetch it ahead) and becomes a title of its library (a
//     remote vod_files row engine://<id>, with TMDB matching as for every
//     remote title). Files a Watch Folder found arrive the same way and go
//     to the first remote library of their kind. Only then do players see it.
//   - Catalog: every server with VOD gets the ready files (MsgVOD: num,
//     ETag, origins home first, pins), the lines on "variant" (a line's
//     VOD mode; by default MAG lines: old boxes) and the popular titles;
//     sent when it changes and on reconnect.
//   - Viewers: a movie or episode with a ready file goes to a server that
//     holds it or can pull it through (its home or a server with a cache)
//     with a VOD token (uplink.VODChannel), the line's limit counted as for
//     live (vodplay.go).

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/place"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

const (
	vodMirrors     = 1                // mirrors per file besides its home node
	vodPinPopular  = 20               // the most popular files are pinned on every cache
	vodPopular     = 50               // popular file ids sent (variants made ahead)
	vodResend      = 15 * time.Second // an import request the home node does not list yet goes again
	vodPopularLoad = 10 * time.Minute
	vodUploadGrace = 30 * time.Second // an upload row this young may not be registered yet
	vodRetryAck    = 12 * time.Second // a retried import's old failure is not believed for this long (two report intervals and more)
)

// vodMain is the panel's VOD state (guarded by its own mu, never held with e.mu).
type vodMain struct {
	mu      sync.Mutex
	byNum   map[uint64]VODFile              // ready titles: the newest file per title number
	sent    map[uint32]map[string]time.Time // import requests and forgets sent: server → ref → when
	catHash map[uint32][32]byte             // the catalog last sent per server
	modes   map[uint64]string               // lines on "variant"
	popular []int64                         // the most played titles (item ids)
	popAt   time.Time
	// the sets of subtitles added to titles (vodsubs.go)
	subRevs map[titleKey]string
	subsAt  time.Time
	retryAt map[int64]time.Time // files retried: a report from before says nothing about them
	// files retried while their server was away: the Retry goes when it is
	// back (the value: when it was retried; a tick whose rows were loaded
	// before that may still see the file failed and keeps it, #124)
	retryPending map[int64]time.Time
	// uploads coming in now (vodUpload); a row "uploading" that is not
	// here was cut off (a panel restart): it fails (#71)
	uploading map[int64]bool
	// new files to put in an old one's place although something is wrong
	// with them (vodUse)
	useAnyway map[int64]bool
	maxBytes  int64 // the largest file (setting engine_vod_max_gb), loaded with the files
	// the admin's move requests (vod_move.go), applied by the next tick; the
	// failed copies of a move (another origin next time)
	// (a stopped or given-up move and one started by itself are on the
	// file's row: VODFile.MoveStopped, MoveAuto)
	moves     map[int64]vodMoveReq
	moveTries map[int64]int
	failAt    map[int64]time.Time
	finished  map[int64]bool // moves done this tick: their request is forgotten once the row is saved (vodMoveCleanup)
	expanded  map[int64]bool // folder imports whose other files have rows (vodFolderFiles)
	started   time.Time      // the panel's start: a home's time away counts from here at the earliest

	watchSent  map[uint32]watchSent // the Watch Folders last sent per server (watch.go)
	watchNames map[watchNamesKey]watchNamed
	watchAsked map[uint32]time.Time     // when a server was asked for held names last
	watchLists map[uint32]chan struct{} // one directory listing at a time per server

	// the prepared copies of 24/7 channels (playoutcopies.go): what each
	// server should keep, what it was sent and what it said last
	copies      map[uint32][]uplink.VODCopy
	copiesKnown bool
	copiesHash  [32]byte
	copiesAt    time.Time
	copiesSent  map[uint32]watchSent
	copiesSeen  map[copySeen]uplink.VODCopyState // what was noted of them
	copiesWant  map[copySeen]bool                // the ones that are needed
	copiesUse   map[uint32][2]int64              // what they take on a server, and may
	dirsHash    map[uint32][32]byte              // the directories of Watch Folder files, as last noted
}

func (v *vodMain) init() {
	if v.byNum == nil {
		v.byNum, v.sent, v.catHash, v.modes = map[uint64]VODFile{}, map[uint32]map[string]time.Time{}, map[uint32][32]byte{}, map[uint64]string{}
		v.retryAt, v.uploading, v.retryPending = map[int64]time.Time{}, map[int64]bool{}, map[int64]time.Time{}
		v.moves, v.moveTries = map[int64]vodMoveReq{}, map[int64]int{}
		v.failAt, v.finished, v.started = map[int64]time.Time{}, map[int64]bool{}, time.Now()
		v.expanded, v.useAnyway = map[int64]bool{}, map[int64]bool{}
		v.watchSent = map[uint32]watchSent{}
		v.copiesSent, v.copiesSeen, v.dirsHash = map[uint32]watchSent{}, map[copySeen]uplink.VODCopyState{}, map[uint32][32]byte{}
		v.copiesWant, v.copiesUse = map[copySeen]bool{}, map[uint32][2]int64{}
		v.watchNames, v.watchAsked, v.watchLists = map[watchNamesKey]watchNamed{}, map[uint32]time.Time{}, map[uint32]chan struct{}{}
	}
}

// VOD import errors the card words itself (VODFile.Error starts with one;
// the agent's too_big and no_space are uplink.VODErrTooBig and
// uplink.VODErrNoSpace).
const (
	vodErrNoLibrary = "no_library" // the home server has no VOD library
	vodErrUploadCut = "upload_cut" // the upload did not finish (a panel restart)
)

// vodStageGone: the home server's library is away (VODStatus.LibraryGone).
const vodStageGone = "waiting for the library's disk"

// vodSrv is a server as the VOD part sees it.
type vodSrv struct {
	id        uint32
	connected bool
	usable    bool // takes viewers: connected, a fresh report, not draining, a play address
	st        *uplink.VODStatus
	ready     []uplink.VODReady
	media     []uplink.VODMedia // what is in the files the catalog asked about (vodmedia.go)
	subs      []uplink.VODSubsState
	protocol  int
	repAt     time.Time // when the panel got the report
	addr      string    // relay listener (origin requests)
}

// vodServers snapshots the servers.
func (e *Engine) vodServers(now time.Time) map[uint32]vodSrv {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[uint32]vodSrv{}
	for id, s := range e.servers {
		if !takesPart(s) { // Main too (#69): the planner's rule
			continue
		}
		vs := vodSrv{id: id, addr: relayAddr(s)}
		if l := e.live[id]; l != nil && l.connected {
			vs.connected = true
			fresh := !l.repAt.IsZero() && now.Sub(l.repAt) <= reportFresh
			if fresh {
				vs.st, vs.ready, vs.media, vs.repAt = l.rep.VOD, l.rep.VODReady, l.rep.VODMedia, l.repAt
				vs.subs, vs.protocol = l.rep.VODSubs, l.rep.Protocol
			}
			vs.usable = e.usable(id, now) && s.PlayURL != "" && l.rep.VOD != nil // as the planner
		}
		out[id] = vs
	}
	return out
}

// vodConnected: a server's control stream is new: its catalog and the
// import requests go again.
func (e *Engine) vodConnected(id uint32) {
	v := &e.vod
	v.mu.Lock()
	defer v.mu.Unlock()
	v.init()
	delete(v.catHash, id)
	delete(v.sent, id)
	delete(v.watchSent, id)
	delete(v.copiesSent, id)
	clear(v.copiesSeen) // and says anew what it has
	delete(v.copiesUse, id)
}

// vodSend sends import requests to a server, at most every vodResend per
// ref unless force; false: they could not be sent (the server is away).
func (e *Engine) vodSend(id uint32, reqs []uplink.VODImport, now time.Time, force bool) bool {
	v := &e.vod
	v.mu.Lock()
	v.init()
	if v.sent[id] == nil {
		v.sent[id] = map[string]time.Time{}
	}
	var out []uplink.VODImport
	for _, r := range reqs {
		key := r.Ref
		switch {
		case r.Forget:
			key = "forget:" + key
		case r.Delete:
			key = "delete:" + key
		case r.Check:
			key = "check:" + key
		}
		if at, ok := v.sent[id][key]; ok && !force && now.Sub(at) < vodResend {
			continue
		}
		v.sent[id][key] = now
		if r.Forget {
			// the request may go again as soon as the server no longer lists
			// it (a move's next try, from another origin), not vodResend after
			// the first one (#124)
			delete(v.sent[id], r.Ref)
		}
		out = append(out, r)
	}
	v.mu.Unlock()
	if len(out) > 0 && !e.hub.Send(id, uplink.Message{Type: uplink.MsgVODImport, VODImports: out}) {
		e.log.Warn("VOD import requests not sent", "lb", id, "requests", len(out))
		return false
	}
	return true
}

// vodTick follows the imports, makes titles of ready files and sends the
// catalogs (the main loop, every tick).
func (e *Engine) vodTick(ctx context.Context, now time.Time) {
	loaded := time.Now() // the rows are from this moment or later
	files, err := e.d.vodFiles(ctx)
	if err != nil {
		if ctx.Err() == nil {
			e.log.Warn("VOD files not loaded", "err", err)
		}
		return
	}
	if max, err := e.vodMaxBytes(ctx); err == nil {
		e.vod.mu.Lock()
		e.vod.maxBytes = max
		e.vod.mu.Unlock()
	}
	days, err := e.vodMoveDays(ctx)
	if err != nil {
		days = 0 // not known now: nothing moves by itself
	}
	srv := e.vodServers(now)
	rows := e.vodServerRows()
	watch, watchKnown := e.watchTick(ctx, srv, now)
	known := map[uint32]map[string]int64{} // server → file id → row (also the copies on former homes)
	note := func(lb uint32, fid string, row int64) {
		if known[lb] == nil {
			known[lb] = map[string]int64{}
		}
		known[lb][fid] = row
	}
	for _, f := range files {
		if f.Home != nil && f.FileID != nil {
			note(*f.Home, *f.FileID, f.ID)
		}
		for _, c := range f.Left {
			if lb, fid, ok := strings.Cut(c, "/"); ok {
				if n, err := strconv.ParseUint(lb, 10, 32); err == nil {
					note(uint32(n), fid, f.ID)
				}
			}
		}
	}
	var libs []vodLibrary
	libsLoaded := false
	library := func(kind string) *int {
		if !libsLoaded {
			libsLoaded = true
			if libs, err = e.d.vodLibraries(ctx); err != nil {
				e.log.Warn("VOD libraries not loaded", "err", err)
			}
		}
		for _, l := range libs {
			if l.Kind == kind {
				id := l.ID
				return &id
			}
		}
		return nil
	}
	// files a Watch Folder found (ready, not known here, not one of the
	// panel's own import requests: vodFollow maps those)
	owners := map[string]bool{}
	for _, f := range files {
		if f.FileID != nil {
			owners[*f.FileID] = true
		}
	}
	for id, s := range srv {
		if s.st == nil || !s.st.Library || !s.usable {
			continue // an agent without the VOD status (older): it cannot play them
		}
		claimed := map[string]bool{}
		for _, imp := range s.st.Imports {
			claimed[imp.Job] = true
		}
		for _, r := range s.ready {
			if _, ok := known[id][r.ID]; ok || claimed[r.ID] || owners[r.ID] || r.ID == "" || strings.ContainsAny(r.ID, "/\\") || r.ID == "." || r.ID == ".." || r.Size < 0 {
				continue
			}
			kind := r.Kind
			if kind != "series" {
				kind = "movie"
			}
			fid, home, at := r.ID, id, now
			lib := library(kind)
			var folder *int64
			if r.Folder > 0 && !watchKnown {
				continue // the folders are not known now: listed with its folder in the next round
			}
			if wf := watch.of(id, r.Folder, r.FolderKey); wf != nil { // found by a folder of the panel: its library
				folder = &wf.ID
				if wf.LibraryID != nil && library(kind) != nil && hasLibrary(libs, *wf.LibraryID, kind) {
					lib = wf.LibraryID
				}
			}
			f, err := e.d.addVOD(ctx, VODFile{Kind: kind, LibraryID: lib, Source: "watch", SourceRef: r.Name, Name: r.Name,
				Home: &home, FileID: &fid, State: vodReady, Size: r.Size, ETag: r.ETag, Duration: r.Duration, NeedsVariant: r.NeedsVariant,
				HLS: r.HLS, ReadyAt: &at, WatchFolder: folder})
			if err != nil {
				e.log.Warn("VOD file of a Watch Folder not added", "lb", id, "file", r.ID, "err", err)
				continue
			}
			if known[id] == nil {
				known[id] = map[string]int64{}
			}
			known[id][r.ID] = f.ID
			owners[r.ID] = true
			files = append(files, f)
			e.log.Info("VOD file of a Watch Folder added", "lb", id, "file", r.ID, "name", r.Name)
		}
	}
	homes := make(map[int64]uint32, len(files))
	for _, f := range files {
		if f.Home != nil {
			homes[f.ID] = *f.Home
		}
	}
	e.watchDirs(ctx, srv, known, homes)
	e.copiesTick(ctx, srv, known, homes, now)
	media := map[int64]*ffx.Probe{}
	for id, s := range srv {
		for _, m := range s.media {
			if row, ok := known[id][m.ID]; ok {
				media[row] = m.Probe
			}
		}
	}
	subsHave := map[int64]string{} // by the file's row, as its home server says
	subsFrom := map[int64]uint32{}
	for id, s := range srv {
		for _, x := range s.subs {
			if row, ok := known[id][x.ID]; ok {
				subsHave[row], subsFrom[row] = x.Rev, id
			}
		}
	}
	faults := vodFaults(srv)
	mirrored := map[uint32]int{}
	for _, f := range files {
		for _, m := range f.Mirrors {
			mirrored[m]++
		}
	}
	for i := range files {
		f := &files[i]
		before := fmt.Sprintf("%+v", *f)
		switch f.State {
		case vodQueued, vodImporting:
			e.vodFollow(ctx, f, srv, rows, known, days, now)
			if f.State == vodFailed {
				e.eventImportFailed(f)
			}
		case vodDeleting, vodDeleted:
			e.vodDeleteOn(ctx, f, srv, now)
		}
		if f.State == vodReady {
			if f.LibraryID == nil && !f.Titled && f.Source == "watch" {
				f.LibraryID = library(f.Kind) // a library of its kind made since
			}
			e.vodMoveTick(f, srv, rows, known, days, now)
			faults.note(f)
			if f.Replaces == nil || f.Titled || e.vodMayReplace(f, files, srv, now) && e.vodReplace(ctx, f) {
				e.vodReadyFile(ctx, f, srv, mirrored, now)
			}
			if p := media[f.ID]; p != nil && f.Media == nil {
				f.Media = mediaOf(p)
			}
			if rev, ok := subsHave[f.ID]; ok && f.Home != nil && *f.Home == subsFrom[f.ID] {
				f.SubsHave = rev
			}
		}
		if f.State != vodQueued && f.State != vodImporting {
			e.vod.mu.Lock()
			delete(e.vod.expanded, f.ID)
			if at, ok := e.vod.retryPending[f.ID]; ok && at.Before(loaded) {
				delete(e.vod.retryPending, f.ID) // else retried after this row was read
			}
			e.vod.mu.Unlock()
		}
		e.vodLeftTick(f, srv, rows, known, now)
		if fmt.Sprintf("%+v", *f) != before {
			if err := e.d.saveVOD(ctx, *f); err != nil && ctx.Err() == nil {
				e.log.Warn("VOD file not saved", "id", f.ID, "err", err)
			}
		}
	}
	e.vodMoveCleanup(files, srv, known, now)
	e.vodPublish(ctx, files, srv, now)
}

// vodFollow moves a queued or importing file along by its home node's report.
func (e *Engine) vodFollow(ctx context.Context, f *VODFile, srv map[uint32]vodSrv, rows map[uint32]vodServerAway,
	known map[uint32]map[string]int64, days int, now time.Time) {
	if f.Source == "upload" && f.Stage == "uploading" {
		e.vod.mu.Lock()
		e.vod.init()
		coming := e.vod.uploading[f.ID]
		e.vod.mu.Unlock()
		// cut off: the panel restarted while it came in. The row is failed in
		// the database only while it still says uploading (this tick's copy
		// may be older than an upload that just finished).
		if !coming && now.Sub(f.CreatedAt) > vodUploadGrace {
			if cut, err := e.d.failCutUpload(ctx, f.ID, vodErrUploadCut); err == nil && cut {
				os.Remove(e.vodUploadPath(f.ID))
			}
		}
		return // else the file is still coming in (vodUpload)
	}
	if f.Home != nil && vodHomeLost(*f, rows, days, now) && !e.vodImportElsewhere(f, srv) {
		return
	}
	if f.Home == nil && (f.FileID != nil && (f.Source == "path" || f.Source == "watch") || f.Source == "record") {
		f.Stage = "home lost: the source is on that server" // its server was deleted
		return
	}
	if f.Home == nil {
		f.FileID = nil // its server was deleted (or none yet): the import starts on another
		home, err := e.vodPlaceHome(srv, 0)
		if err != nil {
			f.Stage = "waiting for a server"
			return
		}
		f.Home = &home
	}
	s := srv[*f.Home]
	if !s.connected || s.st == nil {
		f.Stage = "waiting for the server"
		return
	}
	if s.st.LibraryGone {
		f.Stage = vodStageGone
		return
	}
	e.vod.mu.Lock()
	_, pending := e.vod.retryPending[f.ID]
	e.vod.mu.Unlock()
	if pending { // a Retry the server did not get (it was away): sent now
		if e.vodSend(*f.Home, []uplink.VODImport{{Ref: f.ref(), Retry: true}}, now, true) {
			e.vod.mu.Lock()
			delete(e.vod.retryPending, f.ID)
			e.vod.retryAt[f.ID] = now
			e.vod.mu.Unlock()
		}
		return
	}
	e.vod.mu.Lock()
	retried, ok := e.vod.retryAt[f.ID]
	e.vod.mu.Unlock()
	if ok && !s.repAt.After(retried) {
		return // the report is from before the retry
	}
	if !s.st.Library {
		f.State, f.Error = vodFailed, vodErrNoLibrary
		return
	}
	var imp *uplink.VODImportState
	for i := range s.st.Imports {
		if s.st.Imports[i].Ref == f.ref() {
			imp = &s.st.Imports[i]
			break
		}
	}
	if ok {
		// A report the server made before it took the Retry may still come
		// after it: the old failure counts only once the server has shown the
		// request again (not failed), or after vodRetryAck.
		if imp != nil && imp.State == "failed" && now.Sub(retried) < vodRetryAck {
			return
		}
		e.vod.mu.Lock()
		delete(e.vod.retryAt, f.ID)
		e.vod.mu.Unlock()
	}
	if imp == nil {
		if f.FileID == nil { // not asked yet, or the server lost the request
			e.vodSend(*f.Home, []uplink.VODImport{e.vodRequest(*f)}, now, false)
			f.Stage = "sent"
			return
		}
	} else {
		if !e.vodFolderFiles(ctx, f, imp) {
			return // its other files have no rows yet: tried again next tick
		}
		switch imp.State {
		case "downloading":
			f.State, f.Stage, f.Error = vodQueued, "downloading", ""
			return
		case "failed":
			f.State, f.Stage, f.Error = vodFailed, "", imp.Error
			return
		}
		if imp.Job != "" && (f.FileID == nil || *f.FileID != imp.Job) {
			if other, ok := known[*f.Home][imp.Job]; ok && other != f.ID {
				f.State, f.Stage, f.Error = vodDuplicate, "", fmt.Sprintf("the same file as #%d", other)
				e.vodSend(*f.Home, []uplink.VODImport{{Ref: f.ref(), Forget: true}}, now, false)
				return
			}
			job := imp.Job
			f.FileID = &job
			if known[*f.Home] == nil {
				known[*f.Home] = map[string]int64{}
			}
			known[*f.Home][job] = f.ID
		}
	}
	if f.FileID == nil {
		return
	}
	for _, r := range s.ready {
		if r.ID == *f.FileID {
			at := now
			f.State, f.Stage, f.Error, f.ReadyAt = vodReady, "", "", &at
			f.Size, f.ETag, f.Duration, f.NeedsVariant, f.HLS = r.Size, r.ETag, r.Duration, r.NeedsVariant, r.HLS
			return
		}
	}
	for _, j := range s.st.Queue {
		if j.ID != *f.FileID {
			continue
		}
		switch {
		case j.Stage == "failed":
			f.State, f.Stage, f.Error = vodFailed, "", j.Error
		case j.Running || j.Stage != "hash":
			f.State, f.Stage, f.Error = vodImporting, j.Stage, ""
		default:
			f.State, f.Stage = vodQueued, j.Stage
		}
		return
	}
}

// vodFolderFiles: a folder import lists its video files; f is the first (it takes the file's name: its title is read
// from it), each other one gets a row of its own, imported by its path.
func (e *Engine) vodFolderFiles(ctx context.Context, f *VODFile, imp *uplink.VODImportState) bool {
	if len(imp.Files) == 0 {
		return true
	}
	if name := path.Base(imp.Files[0]); name != "" && f.Name != name {
		f.Name = name
	}
	if len(imp.Files) == 1 {
		return true
	}
	e.vod.mu.Lock()
	e.vod.init()
	done := e.vod.expanded[f.ID]
	e.vod.mu.Unlock()
	if done {
		return true
	}
	for _, rel := range imp.Files[1:] {
		p := path.Join(f.SourceRef, rel)
		if !strings.HasPrefix(p, f.SourceRef+"/") {
			continue // not below the folder
		}
		var exists bool
		if err := e.o.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM engine_vod_files WHERE home_lb = $1 AND source = 'path'
			AND source_ref = $2 AND state NOT IN ('deleting', 'deleted'))`, i32p(f.Home), p).Scan(&exists); err != nil {
			return false
		}
		if exists {
			continue
		}
		sib := VODFile{Kind: f.Kind, LibraryID: f.LibraryID, Source: "path", SourceRef: p, Name: path.Base(p), Home: f.Home,
			State: vodQueued}
		if _, err := e.d.addVOD(ctx, sib); err != nil {
			e.log.Warn("VOD file of a folder import not added", "id", f.ID, "file", p, "err", err)
			return false
		}
	}
	e.vod.mu.Lock()
	e.vod.expanded[f.ID] = true
	e.vod.mu.Unlock()
	return true
}

// vodRequest is the import request of a file.
func (e *Engine) vodRequest(f VODFile) uplink.VODImport {
	e.vod.mu.Lock()
	max := e.vod.maxBytes
	e.vod.mu.Unlock()
	r := uplink.VODImport{Ref: f.ref(), Kind: f.Kind, Name: f.Name, MaxBytes: max, Largest: f.Replaces != nil}
	switch f.Source {
	case "path":
		r.Path = f.SourceRef
	case "upload":
		r.URL = e.vodUploadURL(f.ID)
	case "record":
		r.Record = &uplink.VODRecord{}
		if err := json.Unmarshal([]byte(f.SourceRef), r.Record); err != nil {
			e.log.Error("a kept programme without its time", "id", f.ID, "err", err)
		}
	default:
		r.URL = f.SourceRef
	}
	return r
}

// vodReadyFile: a ready file's title and mirrors; its import request is
// forgotten on the home node, an uploaded source removed.
func (e *Engine) vodReadyFile(ctx context.Context, f *VODFile, srv map[uint32]vodSrv, mirrored map[uint32]int, now time.Time) {
	if f.Home != nil {
		s := srv[*f.Home]
		if s.st != nil {
			for _, imp := range s.st.Imports {
				if imp.Ref == f.ref() {
					e.vodSend(*f.Home, []uplink.VODImport{{Ref: f.ref(), Forget: true}}, now, false)
				}
			}
		}
	}
	if f.Source == "upload" {
		if err := os.Remove(e.vodUploadPath(f.ID)); err == nil {
			e.log.Info("uploaded VOD file removed from the panel: its home node has it", "id", f.ID)
		}
	}
	if len(f.Mirrors) < vodMirrors {
		var cands []uint32
		for id, s := range srv {
			if s.usable && s.st.Cache && (f.Home == nil || id != *f.Home) && !containsLB(f.Mirrors, id) {
				cands = append(cands, id)
			}
		}
		sort.Slice(cands, func(i, j int) bool {
			if mirrored[cands[i]] != mirrored[cands[j]] {
				return mirrored[cands[i]] < mirrored[cands[j]]
			}
			return cands[i] < cands[j]
		})
		for _, id := range cands {
			if len(f.Mirrors) >= vodMirrors {
				break
			}
			f.Mirrors = append(f.Mirrors, id)
			mirrored[id]++
		}
	}
	if f.LibraryID != nil && !f.Titled && f.Error == "" {
		err := e.vodTitle(ctx, f)
		var ne vodNameError
		switch {
		case err == nil:
			f.Titled = true // once: a title deleted later is not made again
		case errors.As(err, &ne):
			f.Error = err.Error()
		default: // the database: tried again on the next tick
			e.log.Warn("VOD file not made a title", "id", f.ID, "name", f.Name, "err", err)
		}
	}
}

func containsLB(list []uint32, id uint32) bool {
	for _, x := range list {
		if x == id {
			return true
		}
	}
	return false
}

// vodNameError is a file name a title cannot be read from (kept on the file).
type vodNameError string

func (e vodNameError) Error() string { return string(e) }

// vodTitle makes a ready file a title of its library: a movie, or an
// episode of a series (the season and episode from the file name; a file of
// two episodes plays for both). Its
// metadata (TMDB) is fetched as for every remote title.
func (e *Engine) vodTitle(ctx context.Context, f *VODFile) error {
	st := store.New(e.o.Pool)
	runtime := int(f.Duration / 60)
	src := vodSourceURL(f.ID)
	var t store.RemoteTitle
	var kept keptRef
	if f.Source == "record" && json.Unmarshal([]byte(f.SourceRef), &kept) == nil && kept.Title != "" {
		t = kept.title(f, store.RemoteEpisode{URL: src, Container: "mp4", Runtime: runtime, Key: "ep"})
	} else {
		var ok bool
		if t, ok = vodNamed(f.Kind, f.Name, store.RemoteEpisode{URL: src, Container: "mp4", Runtime: runtime, Key: "ep"}); !ok {
			return vodNameError("no season and episode in the file name")
		}
		if f.Kind != "series" {
			t.URL, t.Container, t.Runtime = src, "mp4", runtime
		}
	}
	wf := e.watchFolderOf(ctx, f)
	if wf != nil {
		t.Language = wf.Language // as a playlist import sets it
	}
	if t.Key == "" {
		t.Key = store.RemoteKey(t.Title, t.Year)
	}
	if t.TMDB > 0 { // the title the library has under this TMDB id, whatever its name
		var folder string
		if err := e.o.Pool.QueryRow(ctx, `SELECT folder FROM vod_items WHERE library_id = $1 AND tmdb_id = $2 ORDER BY id LIMIT 1`,
			*f.LibraryID, t.TMDB).Scan(&folder); err == nil && folder != "" {
			t.Key = folder
		}
	}
	res, err := st.UpsertRemoteTitles(ctx, *f.LibraryID, []store.RemoteTitle{t})
	if err != nil {
		return err
	}
	item, ok := res.ItemIDs[t.Ref()]
	if !ok {
		return fmt.Errorf("no title made")
	}
	f.ItemID = &item
	e.watchPlace(ctx, st, wf, item)
	if f.Kind == "series" {
		ep, ok := res.EpisodeIDs["ep"]
		if !ok {
			return fmt.Errorf("no episode made")
		}
		f.EpisodeID = &ep
	}
	e.log.Info("VOD file is a title now", "id", f.ID, "item", item)
	return nil
}

// vodNamed reads a title from a file's name: a movie's title and year, or
// the series with the season and episode of the file (a file of two
// episodes plays for both; ep is what they share). false: a series file
// without a season and an episode in its name.
func vodNamed(kind, file string, ep store.RemoteEpisode) (store.RemoteTitle, bool) {
	name := strings.TrimSuffix(file, filepath.Ext(file))
	if kind == "series" {
		n, ok := vodparse.EpisodeName(name)
		if !ok {
			return store.RemoteTitle{}, false
		}
		ids := vodparse.Parse(file, false) // {tmdb-…}, {imdb-tt…} or {tvdb-…} in the name
		return store.RemoteTitle{Title: n.Show, Year: n.Year, TMDB: ids.TMDB, IMDB: ids.IMDB, TVDB: ids.TVDB, Episodes: store.EpisodesIn(n, ep)}, true
	}
	info := vodparse.Parse(file, false)
	title, year := info.Title, info.Year
	if title == "" {
		title, year = vodparse.MovieName(name)
	}
	return store.RemoteTitle{Title: title, Year: year, TMDB: info.TMDB, IMDB: info.IMDB}, true
}

// vodDeleteOn tells the home node to delete a deleted file: once when the
// node is connected, and again whenever its report still has the file (the
// request, the import job, a ready file). A file the node no longer
// reports is "deleted" and stays as a tombstone, so it is never taken in
// as a Watch Folder file.
func (e *Engine) vodDeleteOn(ctx context.Context, f *VODFile, srv map[uint32]vodSrv, now time.Time) {
	if f.State == vodDeleting {
		_ = e.d.dropVODTitle(ctx, *f) // again: a tick may have made it as the admin deleted the file
	}
	f.MoveTo = nil // a copy on its way is dropped (vodMoveCleanup)
	if f.Home == nil {
		f.State, f.Stage = vodDeleted, ""
		return
	}
	s := srv[*f.Home]
	if !s.connected || s.st == nil || s.st.LibraryGone {
		return // when it is back
	}
	var jobs []string
	if f.FileID != nil {
		jobs = append(jobs, *f.FileID)
	}
	trace := false
	for _, imp := range s.st.Imports {
		if imp.Ref == f.ref() {
			trace = true
			if imp.Job != "" {
				jobs = append(jobs, imp.Job)
			}
		}
	}
	has := func(id string) bool {
		for _, j := range jobs {
			if j == id {
				return true
			}
		}
		return false
	}
	for _, r := range s.ready {
		trace = trace || has(r.ID)
	}
	for _, j := range s.st.Queue {
		trace = trace || has(j.ID)
	}
	first := f.State == vodDeleting && f.Stage == ""
	if !first && !trace {
		f.State, f.Stage = vodDeleted, ""
		return
	}
	reqs := []uplink.VODImport{{Ref: f.ref(), Forget: true}}
	for _, j := range jobs {
		reqs = append(reqs, uplink.VODImport{Ref: j, Delete: true})
	}
	e.vodSend(*f.Home, reqs, now, false)
	f.State, f.Stage = vodDeleting, "sent to the server"
}

// vodPlaceHome picks a home node for a file of size bytes: a connected
// server with a library, by free space (vod/place). A file needs its size
// twice on its home (the download and the imported copy) and the
// headroom.
func (e *Engine) vodPlaceHome(srv map[uint32]vodSrv, size int64) (uint32, error) {
	var nodes, waiting []place.Node // waiting: catch-up needs the disk, imports wait there
	for id, s := range srv {
		if s.usable && s.st.Library && !s.st.LibraryGone {
			n := place.Node{ID: lbID(id), Online: true, Capacity: s.st.Capacity, Free: s.st.Free}
			if s.st.CatchupFirst {
				waiting = append(waiting, n)
			} else {
				nodes = append(nodes, n)
			}
		}
	}
	size *= 2
	p, err := place.Place(nodes, place.Request{Size: size})
	if err != nil && len(waiting) > 0 {
		p, err = place.Place(waiting, place.Request{Size: size})
	}
	if err != nil {
		return 0, err
	}
	return uint32(lbNum(p.Home)), nil
}

// vodPublish keeps the ready titles for the viewers and sends each server
// its catalog when it changed.
func (e *Engine) vodPublish(ctx context.Context, files []VODFile, srv map[uint32]vodSrv, now time.Time) {
	v := &e.vod
	v.mu.Lock()
	v.init()
	loadPop := now.Sub(v.popAt) >= vodPopularLoad
	v.mu.Unlock()
	if loadPop {
		pop, err := e.d.vodPopular(ctx, vodPopular)
		v.mu.Lock()
		v.popAt = now
		if err == nil {
			v.popular = pop
		}
		v.mu.Unlock()
	}
	byNum := map[uint64]VODFile{}
	var ready []VODFile
	for _, f := range files {
		if f.State != vodReady || f.FileID == nil || (f.Home == nil && len(f.Mirrors) == 0) {
			continue
		}
		ready = append(ready, f)
		if n := f.Num(); n != 0 {
			if old, ok := byNum[n]; !ok || old.ReadyAt == nil || (f.ReadyAt != nil && f.ReadyAt.After(*old.ReadyAt)) {
				byNum[n] = f
			}
		}
	}
	v.mu.Lock()
	v.byNum = byNum
	popular := append([]int64(nil), v.popular...)
	modes := make(map[uint64]string, len(v.modes))
	for k, m := range v.modes {
		modes[k] = m
	}
	v.mu.Unlock()
	// the popular titles' files, most played first
	rank := map[int64]int{}
	for i, id := range popular {
		rank[id] = i + 1
	}
	var pop []VODFile
	for _, f := range ready {
		if f.ItemID != nil && rank[*f.ItemID] > 0 {
			pop = append(pop, f)
		}
	}
	sort.SliceStable(pop, func(i, j int) bool { return rank[*pop[i].ItemID] < rank[*pop[j].ItemID] })
	if len(pop) > vodPopular {
		pop = pop[:vodPopular]
	}
	popIDs := make([]string, 0, len(pop))
	pinned := map[int64]bool{}
	for i, f := range pop {
		popIDs = append(popIDs, *f.FileID)
		if i < vodPinPopular {
			pinned[f.ID] = true
		}
	}
	// a file goes under its title's number only for the newest one
	current := map[int64]bool{}
	for _, f := range byNum {
		current[f.ID] = true
	}
	ids := make([]uint32, 0, len(srv))
	for id := range srv {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	subRevs := e.vodSubRevs(ctx, now)
	for _, id := range ids {
		s := srv[id]
		if !s.connected || s.st == nil {
			continue
		}
		msg := &uplink.VOD{Full: true, Files: []uplink.VODFile{}, Lines: modes, LinesFull: true, Popular: popIDs}
		for _, f := range ready {
			vf := uplink.VODFile{ID: *f.FileID, Size: f.Size, ETag: f.ETag, NeedsVariant: f.NeedsVariant, HLS: f.HLS, DurationMS: int64(f.Duration * 1000),
				WantMedia: f.Media == nil && f.Home != nil && *f.Home == id,
				Pinned:    s.st.Cache && (containsLB(f.Mirrors, id) || pinned[f.ID])}
			if current[f.ID] {
				vf.Num = f.Num()
			}
			vf.SubsRev, vf.SubsURL, vf.SubsAsk = e.vodSubsFor(f, id, subRevs, srv)
			for _, o := range append(homeOf(f), f.Mirrors...) {
				if origin, ok := srv[o]; ok && origin.addr != "" {
					vf.Origins = append(vf.Origins, uplink.VODOrigin{LB: o, Addr: origin.addr})
				}
			}
			msg.Files = append(msg.Files, vf)
		}
		body, _ := json.Marshal(msg)
		h := sha256.Sum256(body)
		v.mu.Lock()
		same := v.catHash[id] == h
		v.mu.Unlock()
		if same {
			continue
		}
		if e.hub.Send(id, uplink.Message{Type: uplink.MsgVOD, VOD: msg}) {
			v.mu.Lock()
			v.catHash[id] = h
			v.mu.Unlock()
		}
	}
}

// vodModes notes the lines on "variant" (their VOD mode; "auto": MAG
// lines, old boxes) for the catalog. Build calls it.
func (e *Engine) vodModes(lines []line) {
	v := &e.vod
	modes := map[uint64]string{}
	for _, l := range lines {
		if l.VODMode == "variant" || (l.VODMode != "direct" && l.Kind == "mag") {
			modes[uint64(l.ID)] = "variant"
		}
	}
	v.mu.Lock()
	v.init()
	v.modes = modes
	v.mu.Unlock()
}

// ---- uploads ----------------------------------------------------------------

func (e *Engine) vodUploadPath(id int64) string {
	return filepath.Join(e.o.DataDir, "engine-vod", strconv.FormatInt(id, 10)+".upload")
}

func (e *Engine) vodUploadMAC(id int64) string {
	k := hmac.New(sha256.New, e.keys.Token.Seed()) // the link's token key: the links survive a panel restart
	k.Write([]byte("vod-upload-key"))
	m := hmac.New(sha256.New, k.Sum(nil))
	m.Write([]byte("vod-upload/" + strconv.FormatInt(id, 10)))
	return hex.EncodeToString(m.Sum(nil))
}

// vodUploadURL is where the home node fetches an uploaded file: the link
// port, with its link certificate.
func (e *Engine) vodUploadURL(id int64) string {
	return e.mainURL + "/lb/v1/vod-upload/" + strconv.FormatInt(id, 10) + "?t=" + e.vodUploadMAC(id)
}
