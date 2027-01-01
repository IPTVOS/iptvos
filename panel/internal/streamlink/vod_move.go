package streamlink

// A new home for a VOD file (#34; the final plan, section 7: "Ev sunucusu
// düşerse dosyaya yeni ev atanır"). A ready file whose home server is lost
// for good moves: by the admin's "Move" (any time, also while the home is
// there), or by itself once its home has been away for
// engine_vod_move_days (0: never), or at once when its home server was
// deleted.
//
//   - The new home is a server with a library that can take a copy from
//     another server (VODStatus.Moves): the one asked for, else a mirror of
//     the file that has a library, else the one with the most free space.
//   - It imports the file from a server that holds it: the home while it
//     is there, else a mirror (from its cache, over the LBs' mutual TLS:
//     VODImport.Origin), and runs it through its own import (HLS, poster
//     and the rest made again there).
//   - Viewers keep watching meanwhile (the mirrors serve it). Once the copy
//     is ready the new server is the file's home; the copy on the former
//     home is deleted there when that server is back (VODFile.Left), and
//     never taken in as a Watch Folder file.
//   - Its subtitles come along: the origin lists them (vod.SubsList) and
//     the new home takes them as its own (#94).
//   - A stopped or given-up move, and a move started by itself, are on the
//     file's row (MoveStopped, MoveAuto): a panel restart keeps them.
//   - A file still importing when its home is lost starts its import again
//     on another server from its source (vodImportElsewhere).

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/place"
)

// The setting: days a home server may be away before its files move.
const (
	settingVODMoveDays = "engine_vod_move_days"
	vodMoveDaysDefault = 3
	vodMoveDaysLimit   = 365
)

// vodMoveDays is the setting (0: files never move by themselves).
func (e *Engine) vodMoveDays(ctx context.Context) (int, error) {
	v, err := e.d.setting(ctx, settingVODMoveDays, strconv.Itoa(vodMoveDaysDefault))
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > vodMoveDaysLimit {
		n = vodMoveDaysDefault
	}
	return n, nil
}

// vodMoveReq is the admin's request for a file, applied by the next tick:
// a move to server to (0: chosen), or cancel.
type vodMoveReq struct {
	to     uint32
	cancel bool
}

const vodMovePrefix = "move-"

// homeOf is the file's home as a list (none: its server was deleted).
func homeOf(f VODFile) []uint32 {
	if f.Home == nil {
		return nil
	}
	return []uint32{*f.Home}
}

// moveRef is the import request a new home gets for the file.
func (f VODFile) moveRef() string { return vodMovePrefix + f.ref() }

// moveRefID is the file of a move's import request.
func moveRefID(ref string) (int64, bool) {
	s, ok := strings.CutPrefix(ref, vodMovePrefix)
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(s, 10, 64)
	return id, err == nil
}

// vodServerAway is what the VOD part needs of every server row, connected
// or not (vodServers has only the ones that take part).
type vodServerAway struct {
	exists    bool
	connected bool
	lastSeen  *time.Time
}

func (e *Engine) vodServerRows() map[uint32]vodServerAway {
	e.vod.mu.Lock()
	e.vod.init()
	started := e.vod.started
	e.vod.mu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make(map[uint32]vodServerAway, len(e.servers))
	for id, s := range e.servers {
		a := vodServerAway{exists: true, lastSeen: s.LastReportAt}
		if l := e.live[id]; l != nil && l.connected {
			a.connected = true
		}
		if a.lastSeen == nil {
			a.lastSeen = s.EnrolledAt
		}
		if a.lastSeen != nil && a.lastSeen.Before(started) { // the panel was away too: not the server's fault
			t := started
			a.lastSeen = &t
		}
		out[id] = a
	}
	return out
}

// vodHomeLost: the file's home is gone for good: its server was deleted,
// or it has been away for days (0: never by itself).
func vodHomeLost(f VODFile, rows map[uint32]vodServerAway, days int, now time.Time) bool {
	if f.Home == nil {
		return f.FileID != nil // its server was deleted
	}
	s, ok := rows[*f.Home]
	if !ok {
		return true
	}
	if days <= 0 || s.connected || s.lastSeen == nil {
		return false
	}
	return now.Sub(*s.lastSeen) >= time.Duration(days)*24*time.Hour
}

// vodCanHome: a server that can be a file's new home now.
func vodCanHome(s vodSrv, size int64) bool {
	if !s.usable || s.st == nil || !s.st.Library || !s.st.Moves || s.st.LibraryGone || s.st.CatchupFirst {
		return false
	}
	return s.st.Capacity <= 0 || s.st.Free-2*size >= int64(float64(s.st.Capacity)*place.Headroom)
}

// vodMoveTarget picks a file's new home: a mirror that can, else the
// server with the most free space; never its home.
func vodMoveTarget(f VODFile, srv map[uint32]vodSrv) (uint32, bool) {
	var cands []uint32
	for id, s := range srv {
		if (f.Home == nil || id != *f.Home) && vodCanHome(s, f.Size) {
			cands = append(cands, id)
		}
	}
	if len(cands) == 0 {
		return 0, false
	}
	sort.Slice(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if ma, mb := containsLB(f.Mirrors, a), containsLB(f.Mirrors, b); ma != mb {
			return ma
		}
		if fa, fb := srv[a].st.Free, srv[b].st.Free; fa != fb {
			return fa > fb
		}
		return a < b
	})
	return cands[0], true
}

// vodMoveOrigin is a server the new home copies the file from: the home
// while it is there, else a mirror; another server than the new home
// first. try turns through them after failed copies.
func vodMoveOrigin(f VODFile, to uint32, srv map[uint32]vodSrv, try int) (uint32, string, bool) {
	var list []uint32
	if f.Home != nil {
		list = append(list, *f.Home)
	}
	list = append(list, f.Mirrors...)
	var other, self []uint32
	for _, id := range list {
		s := srv[id]
		if !s.connected || s.st == nil || s.addr == "" {
			continue
		}
		if f.Home != nil && id == *f.Home && !s.st.Library || (f.Home == nil || id != *f.Home) && !s.st.Cache {
			continue
		}
		if id == to {
			self = append(self, id)
		} else {
			other = append(other, id)
		}
	}
	list = append(other, self...)
	if len(list) == 0 {
		return 0, "", false
	}
	id := list[try%len(list)]
	return id, srv[id].addr, true
}

// vodMoveTick takes a ready file towards a new home: the admin's request,
// the automatic move of a lost home, the copy.
func (e *Engine) vodMoveTick(f *VODFile, srv map[uint32]vodSrv, rows map[uint32]vodServerAway, known map[uint32]map[string]int64,
	days int, now time.Time) {
	v := &e.vod
	v.mu.Lock()
	v.init()
	req, asked := v.moves[f.ID]
	delete(v.moves, f.ID)
	v.mu.Unlock()
	lost := vodHomeLost(*f, rows, days, now)
	if !lost {
		f.MoveStopped = false
	}
	if asked {
		f.MoveStopped = req.cancel
	}
	auto := f.MoveAuto
	if asked || f.MoveTo == nil {
		f.MoveAuto, auto = false, false
	}
	switch {
	case auto && !lost && f.MoveTo != nil: // the home is back before the copy is ready
		e.log.Info("VOD file stays: its home is back", "id", f.ID, "to", *f.MoveTo)
		f.MoveTo, f.Stage, f.MoveAuto = nil, "", false
		return
	case asked && req.cancel:
		if f.MoveTo != nil {
			e.log.Info("VOD file move cancelled", "id", f.ID, "to", *f.MoveTo)
		}
		f.MoveTo, f.Stage = nil, ""
		return
	case asked:
		to, ok := req.to, req.to != 0
		if !ok {
			to, ok = vodMoveTarget(*f, srv)
		}
		if !ok {
			f.Stage = "no server can take it"
			return
		}
		f.MoveTo, f.Stage = &to, "waiting for a copy"
		e.log.Info("VOD file moves (the admin)", "id", f.ID, "to", to)
	case f.MoveTo == nil && lost && !f.MoveStopped:
		to, ok := vodMoveTarget(*f, srv)
		if !ok {
			f.Stage = "home lost: no server can take it"
			return
		}
		if _, _, ok := vodMoveOrigin(*f, to, srv, 0); !ok {
			f.Stage = "home lost: no copy reachable"
			return
		}
		f.MoveTo, f.Stage, f.MoveAuto = &to, "waiting for a copy", true
		home := "none (deleted)"
		if f.Home != nil {
			home = strconv.FormatUint(uint64(*f.Home), 10)
		}
		e.log.Warn("VOD file moves: its home server is lost", "id", f.ID, "home", home, "to", to)
	}
	if f.MoveTo == nil {
		if (strings.HasPrefix(f.Stage, "home lost") || f.Stage == "no server can take it") && !lost {
			f.Stage = "" // the home is back (or was there)
		}
		return
	}
	e.vodMoveFollow(f, srv, known, now)
}

// vodMoveMaxTries: failed copies before a move is given up.
const vodMoveMaxTries = 4

// vodMoveGiveUp ends a move that cannot finish; it is not started again by
// itself (an admin's Move starts it again).
func (e *Engine) vodMoveGiveUp(f *VODFile, stage string) {
	e.vod.mu.Lock()
	delete(e.vod.moveTries, f.ID)
	e.vod.mu.Unlock()
	f.MoveTo, f.Stage, f.MoveStopped, f.MoveAuto = nil, stage, true, false
}

// vodMoveFollow sends the copy to the new home and follows it; a ready copy
// makes the new server the file's home.
func (e *Engine) vodMoveFollow(f *VODFile, srv map[uint32]vodSrv, known map[uint32]map[string]int64, now time.Time) {
	to := *f.MoveTo
	s := srv[to]
	if !s.connected || s.st == nil {
		f.Stage = "waiting for the server"
		return
	}
	if s.st.LibraryGone {
		f.Stage = vodStageGone
		return
	}
	if !s.st.Library || !s.st.Moves {
		e.log.Warn("VOD file move stopped: the server cannot take it", "id", f.ID, "to", to)
		e.vodMoveGiveUp(f, "")
		return
	}
	ref := f.moveRef()
	var imp *uplink.VODImportState
	for i := range s.st.Imports {
		if s.st.Imports[i].Ref == ref {
			imp = &s.st.Imports[i]
		}
	}
	v := &e.vod
	if imp == nil {
		v.mu.Lock()
		try := v.moveTries[f.ID]
		max := v.maxBytes
		v.mu.Unlock()
		origin, addr, ok := vodMoveOrigin(*f, to, srv, try)
		if !ok || f.FileID == nil {
			f.Stage = "waiting for a copy"
			return
		}
		e.vodSend(to, []uplink.VODImport{{Ref: ref, Kind: f.Kind, Name: f.Name, MaxBytes: max, Origin: origin,
			URL: "https://" + addr + "/vod-origin/v1/" + *f.FileID}}, now, false)
		f.Stage = "copying"
		return
	}
	switch imp.State {
	case "downloading":
		f.Stage = "copying"
		return
	case "failed":
		v.mu.Lock()
		if now.Sub(v.failAt[f.ID]) >= vodResend { // one failure, however many reports still show it
			v.failAt[f.ID] = now
			v.moveTries[f.ID]++
		}
		tries := v.moveTries[f.ID]
		v.mu.Unlock()
		e.vodSend(to, []uplink.VODImport{{Ref: ref, Forget: true}}, now, false) // tried again (another origin) once it is gone
		if tries >= vodMoveMaxTries {
			e.log.Warn("VOD file move given up", "id", f.ID, "to", to, "err", imp.Error)
			e.vodMoveGiveUp(f, "move failed: "+imp.Error)
			return
		}
		f.Stage = "copy failed, trying again: " + imp.Error
		return
	}
	if imp.Job == "" {
		f.Stage = "importing"
		return
	}
	if other, ok := known[to][imp.Job]; ok && other != f.ID {
		e.log.Warn("VOD file move stopped: the server has the same file", "id", f.ID, "to", to, "other", other)
		e.vodMoveGiveUp(f, fmt.Sprintf("not moved: the server has the same file as #%d", other))
		return
	}
	for _, r := range s.ready {
		if r.ID != imp.Job {
			continue
		}
		if f.Home != nil && f.FileID != nil && *f.Home != to {
			f.Left = append(f.Left, fmt.Sprintf("%d/%s", *f.Home, *f.FileID))
		}
		job := r.ID
		from := "none (deleted)"
		if f.Home != nil {
			from = strconv.FormatUint(uint64(*f.Home), 10)
		}
		f.Home, f.FileID = &to, &job
		f.Size, f.ETag, f.Duration, f.NeedsVariant, f.HLS = r.Size, r.ETag, r.Duration, r.NeedsVariant, r.HLS
		mirrors := []uint32{}
		for _, m := range f.Mirrors {
			if m != to {
				mirrors = append(mirrors, m)
			}
		}
		f.Mirrors, f.MoveTo, f.Stage = mirrors, nil, ""
		left := []string{}
		for _, c := range f.Left {
			if c != fmt.Sprintf("%d/%s", to, job) { // moved back: that copy is the file again
				left = append(left, c)
			}
		}
		f.Left = left
		if known[to] == nil {
			known[to] = map[string]int64{}
		}
		known[to][job] = f.ID
		f.MoveAuto = false
		v.mu.Lock()
		delete(v.moveTries, f.ID)
		v.finished[f.ID] = true // its request is forgotten on a later tick, once the row says so
		v.mu.Unlock()
		e.log.Info("VOD file has a new home", "id", f.ID, "from", from, "home", to, "file", job)
		return
	}
	f.Stage = "importing"
	for _, j := range s.st.Queue {
		if j.ID == imp.Job && j.Stage != "" {
			f.Stage = "importing: " + j.Stage
		}
	}
}

// vodMoveCleanup drops the move requests no file needs any more (cancelled,
// done, the file deleted): forgotten on their server, and a copy already
// imported there deleted unless it is a file's.
func (e *Engine) vodMoveCleanup(files []VODFile, srv map[uint32]vodSrv, known map[uint32]map[string]int64, now time.Time) {
	byID := make(map[int64]*VODFile, len(files))
	for i := range files {
		byID[files[i].ID] = &files[i]
	}
	e.vod.mu.Lock()
	done := e.vod.finished
	e.vod.finished = map[int64]bool{}
	for id := range e.vod.moves {
		if f := byID[id]; f == nil || f.State != vodReady {
			delete(e.vod.moves, id) // only a ready file moves
		}
	}
	for id := range e.vod.moveTries {
		if f := byID[id]; f == nil || f.MoveTo == nil {
			delete(e.vod.moveTries, id)
		}
	}
	for id := range e.vod.failAt {
		if f := byID[id]; f == nil || f.MoveTo == nil {
			delete(e.vod.failAt, id)
		}
	}
	e.vod.mu.Unlock()
	for id, s := range srv {
		if !s.connected || s.st == nil || s.st.LibraryGone {
			continue
		}
		var reqs []uplink.VODImport
		for _, imp := range s.st.Imports {
			fid, ok := moveRefID(imp.Ref)
			if !ok {
				continue
			}
			if f := byID[fid]; f != nil && f.State == vodReady && f.MoveTo != nil && *f.MoveTo == id {
				continue // the copy going on
			}
			if done[fid] {
				continue // finished this tick: forgotten once the row is saved (else the copy would look like a Watch Folder file)
			}
			reqs = append(reqs, uplink.VODImport{Ref: imp.Ref, Forget: true})
			if _, owned := known[id][imp.Job]; imp.Job != "" && !owned {
				reqs = append(reqs, uplink.VODImport{Ref: imp.Job, Delete: true})
			}
		}
		if len(reqs) > 0 {
			e.vodSend(id, reqs, now, false)
		}
	}
}

// vodLeftImport marks an import request left on a former home
// (VODFile.Left "<server>/import:<ref>"): a file still importing when its
// home was lost imports on another server now (vodImportElsewhere).
const vodLeftImport = "import:"

// vodImportElsewhere starts the import of a file still importing (queued,
// downloading, in the import) whose home is lost for good again on another
// server, from its source (#94): a URL, or an upload the panel holds until
// the file is ready. A file of a Watch Folder (its source is on the lost
// server) waits for it. The request and its job on the old home are
// dropped there once it is back (VODFile.Left). false: the file stays.
func (e *Engine) vodImportElsewhere(f *VODFile, srv map[uint32]vodSrv) bool {
	if f.Source == "path" || f.Source == "watch" || f.Source == "record" {
		f.Stage = "home lost: the source is on that server"
		return false
	}
	old := *f.Home
	cands := make(map[uint32]vodSrv, len(srv))
	for id, s := range srv {
		if id != old {
			cands[id] = s
		}
	}
	home, err := e.vodPlaceHome(cands, f.Size)
	if err != nil {
		f.Stage = "home lost: no server can take it"
		return false
	}
	f.Left = append(f.Left, fmt.Sprintf("%d/%s%s", old, vodLeftImport, f.ref()))
	if f.FileID != nil {
		f.Left = append(f.Left, fmt.Sprintf("%d/%s", old, *f.FileID))
	}
	f.Home, f.FileID, f.State, f.Stage, f.Error = &home, nil, vodQueued, "", ""
	e.log.Warn("VOD import starts again on another server: its home is lost", "id", f.ID, "home", old, "to", home)
	return true
}

// vodLeftTick deletes a file's copies on its former homes once their
// server is back; a copy is done with when the server, after a delete was
// sent, reports it no more (or the server row is gone). An import request
// left there is forgotten and its job deleted.
func (e *Engine) vodLeftTick(f *VODFile, srv map[uint32]vodSrv, rows map[uint32]vodServerAway, known map[uint32]map[string]int64,
	now time.Time) {
	if len(f.Left) == 0 {
		return
	}
	keep := []string{}
	for _, c := range f.Left {
		lbStr, fid, _ := strings.Cut(c, "/")
		n, err := strconv.ParseUint(lbStr, 10, 32)
		if err != nil || fid == "" {
			continue
		}
		lb := uint32(n)
		if _, ok := rows[lb]; !ok {
			continue // the server was deleted
		}
		if f.Home != nil && *f.Home == lb && f.FileID != nil && *f.FileID == fid {
			continue // the file moved back there: its copy is the file again
		}
		s := srv[lb]
		if !s.connected || s.st == nil || s.st.LibraryGone {
			keep = append(keep, c)
			continue
		}
		if ref, ok := strings.CutPrefix(fid, vodLeftImport); ok {
			if e.vodLeftImportTick(f, lb, ref, s, known, now) {
				keep = append(keep, c)
			}
			continue
		}
		if f.MoveTo != nil && *f.MoveTo == lb {
			keep = append(keep, c) // the file moves back there: its copy may be the file again (the same content)
			continue
		}
		has := false
		for _, r := range s.ready {
			has = has || r.ID == fid
		}
		for _, j := range s.st.Queue {
			has = has || j.ID == fid
		}
		e.vod.mu.Lock()
		e.vod.init()
		sentAt, sent := e.vod.sent[lb]["delete:"+fid]
		e.vod.mu.Unlock()
		if sent && !has && s.repAt.After(sentAt) {
			e.log.Info("VOD copy on a former home deleted", "id", f.ID, "lb", lb, "file", fid)
			continue
		}
		if has || !sent {
			e.vodSend(lb, []uplink.VODImport{{Ref: fid, Delete: true}}, now, false)
		}
		keep = append(keep, c)
	}
	f.Left = keep
}

// vodLeftImportTick drops an import request of the file on a former home
// (connected): its job deleted unless it is another file's, the request
// forgotten. false: the server no longer has it.
func (e *Engine) vodLeftImportTick(f *VODFile, lb uint32, ref string, s vodSrv, known map[uint32]map[string]int64, now time.Time) bool {
	if f.Home != nil && *f.Home == lb && (f.State == vodQueued || f.State == vodImporting) {
		return false // the file imports there again: the request is its own
	}
	var imp *uplink.VODImportState
	for i := range s.st.Imports {
		if s.st.Imports[i].Ref == ref {
			imp = &s.st.Imports[i]
		}
	}
	if imp == nil {
		return false
	}
	if imp.Job == "" && imp.State == "downloading" {
		// not forgotten mid-download: a download that ends as the request is
		// forgotten would leave a job no request claims (a Watch Folder
		// file); its job is deleted once it has one
		return true
	}
	var reqs []uplink.VODImport
	if imp.Job != "" && vodLeftJobOurs(f, lb, imp.Job, s, known) {
		reqs = append(reqs, uplink.VODImport{Ref: imp.Job, Delete: true})
	}
	reqs = append(reqs, uplink.VODImport{Ref: ref, Forget: true})
	e.log.Info("VOD import request on a former home dropped", "id", f.ID, "lb", lb, "job", imp.Job)
	e.vodSend(lb, reqs, now, false)
	return true
}

// vodLeftJobOurs: the job an import request left on a former home names
// is the file's own there (deleted with the request). A request whose
// file turned out a duplicate names the job it duplicates: that one is
// another file's (a Watch Folder's, taken in once the request is
// forgotten), never deleted.
func vodLeftJobOurs(f *VODFile, lb uint32, job string, s vodSrv, known map[uint32]map[string]int64) bool {
	if other, owned := known[lb][job]; owned {
		return other == f.ID
	}
	for _, j := range s.st.Queue {
		if j.DuplicateOf == job {
			return false
		}
	}
	return true
}
