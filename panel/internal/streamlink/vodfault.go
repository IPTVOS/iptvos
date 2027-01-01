package streamlink

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Files with something wrong. A film lies on one server, so there is no
// other source to play when its file goes bad: its home server checks its
// library (internal/engine/vod/check.go) and names such files in its
// reports; the panel keeps that on the file (Fault), shows it on the title,
// under Movies and Series and in Needs attention, and the operator deletes
// the file or has another one imported in its place (Replaces). The panel
// never deletes or replaces one by itself.

// vodFaultList is what the home servers say about their files now: server
// → file id → fault; a server that does not check its files, or whose
// library is gone as a whole, is not in it.
type vodFaultList map[uint32]vodFaultsOf

type vodFaultsOf struct {
	by   map[string]uplink.VODFault
	more bool // there are others the report had no room for
}

func vodFaults(srv map[uint32]vodSrv) vodFaultList {
	out := vodFaultList{}
	for id, s := range srv {
		if s.st == nil || !s.st.Checks || s.st.LibraryGone {
			continue
		}
		l := vodFaultsOf{by: map[string]uplink.VODFault{}, more: s.st.FaultsMore}
		for _, f := range s.st.Faults {
			l.by[f.ID] = f
		}
		out[id] = l
	}
	return out
}

// faultReasons are the reasons the panel has words for.
var faultReasons = map[string]bool{uplink.VODFaultMissing: true, uplink.VODFaultUnreadable: true, uplink.VODFaultChanged: true,
	uplink.VODFaultShort: true, uplink.VODFaultNoVideo: true, uplink.VODFaultDamaged: true}

// note writes what f's home server says about it; no word from it leaves it as it is.
func (l vodFaultList) note(f *VODFile) {
	if f.Home == nil || f.FileID == nil {
		return
	}
	of, ok := l[*f.Home]
	if !ok {
		return
	}
	v, bad := of.by[*f.FileID]
	switch {
	case bad:
		if !faultReasons[v.Reason] {
			v.Reason = uplink.VODFaultDamaged // a newer agent's: its detail says what
		}
		if len(v.Detail) > 200 {
			v.Detail = v.Detail[:200]
		}
		at := v.Since.UTC().Truncate(time.Microsecond) // as the database keeps it
		f.Fault, f.FaultDetail = v.Reason, v.Detail
		if f.FaultAt == nil || !f.FaultAt.Equal(at) {
			f.FaultAt = &at
		}
	case !of.more:
		f.Fault, f.FaultDetail, f.FaultAt = "", "", nil
	}
}

// vodReplaceTarget checks the file a new one is to replace (0: none) and
// gives its library, where the new file goes.
func (e *Engine) vodReplaceTarget(ctx context.Context, id int64, library int) (*int64, int, error) {
	if id == 0 {
		return nil, library, nil
	}
	old, err := e.d.vodFile(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	if old.State != vodReady || old.ItemID == nil || old.LibraryID == nil {
		return nil, 0, errCancelled
	}
	var busy bool
	if err := e.o.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM engine_vod_files WHERE replaces = $1 AND (state IN ('queued', 'importing') OR state = 'ready' AND NOT titled))`, id).Scan(&busy); err != nil {
		return nil, 0, err
	}
	if busy {
		return nil, 0, &vodError{http.StatusConflict, "error.engine_vod_replacing", nil}
	}
	return &id, *old.LibraryID, nil
}

// vodMayReplace reports whether a ready file may take the old one's place: once
// its home server has checked it and found nothing wrong, or the operator uses
// it anyway (vodUse). Else the old file stays and the new one waits beside it.
// An agent that does not say what it checked (older) has no word in it.
func (e *Engine) vodMayReplace(f *VODFile, files []VODFile, srv map[uint32]vodSrv, now time.Time) bool {
	if !slices.ContainsFunc(files, func(old VODFile) bool { return old.ID == *f.Replaces && old.State == vodReady }) {
		return true // nothing to keep: it gets its own title
	}
	e.vod.mu.Lock()
	use := e.vod.useAnyway[f.ID]
	e.vod.mu.Unlock()
	if use {
		return true
	}
	if f.Home == nil || f.FileID == nil {
		return false
	}
	s := srv[*f.Home]
	switch {
	case !s.connected || s.st == nil || f.Fault != "":
		return false
	case !s.st.Checks || s.st.Checked == nil:
		return true
	case s.st.LibraryGone:
		return false
	case slices.Contains(s.st.Checked, *f.FileID):
		return true // a fault just found is among the newest, which the report always has
	}
	e.vodSend(*f.Home, []uplink.VODImport{{Ref: *f.FileID, Check: true}}, now, false)
	return false
}

// vodUse puts a new file in the old one's place although something is wrong
// with it, or before it was checked.
func (a api) vodUse(w http.ResponseWriter, r *http.Request) {
	id, err := vodID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	f, err := a.e.d.vodFile(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if f.State != vodReady || f.Replaces == nil || f.Titled {
		a.fail(w, r, errCancelled)
		return
	}
	a.e.vod.mu.Lock()
	a.e.vod.init()
	a.e.vod.useAnyway[id] = true // the next tick does it
	a.e.vod.mu.Unlock()
	w.WriteHeader(http.StatusAccepted)
}

// vodReplace gives a ready file the title of the one it replaces, and
// deletes that one. The title keeps its id: viewers' lists, favorites and
// where they stopped stay. Was the old file deleted meanwhile, the new one
// gets its title from its name as any other. false: the database; tried
// again on the next tick.
func (e *Engine) vodReplace(ctx context.Context, f *VODFile) bool {
	done, err := e.d.replaceVOD(ctx, f)
	if err != nil {
		if ctx.Err() == nil {
			e.log.Warn("VOD file not put in the old one's place", "id", f.ID, "old", *f.Replaces, "err", err)
		}
		return false
	}
	if done {
		e.log.Info("VOD file replaced", "old", *f.Replaces, "new", f.ID, "item", *f.ItemID)
	}
	e.vod.mu.Lock()
	delete(e.vod.useAnyway, f.ID)
	e.vod.mu.Unlock()
	return true
}

func (d db) replaceVOD(ctx context.Context, f *VODFile) (bool, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	old, err := scanVOD(tx.QueryRow(ctx, `SELECT `+vodCols+` FROM engine_vod_files WHERE id = $1 FOR UPDATE`, *f.Replaces))
	if err != nil {
		return false, err
	}
	if old.State != vodReady || old.ItemID == nil {
		return false, nil
	}
	tag, err := tx.Exec(ctx, `UPDATE vod_files SET source_url = $3, container = 'mp4', media = NULL
		WHERE item_id = $1 AND source_url = $2 AND root_id IS NULL`, *old.ItemID, vodSourceURL(old.ID), vodSourceURL(f.ID))
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE engine_vod_files SET state = 'deleting', stage = '', item_id = NULL, episode_id = NULL, updated_at = now()
		WHERE id = $1`, old.ID); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE engine_vod_files SET item_id = $2, episode_id = $3, titled = true, updated_at = now() WHERE id = $1`,
		f.ID, old.ItemID, old.EpisodeID); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	f.ItemID, f.EpisodeID, f.Titled = old.ItemID, old.EpisodeID, true
	return true, nil
}

// vodCheck has a file's home server check it again at once.
func (a api) vodCheck(w http.ResponseWriter, r *http.Request) {
	id, err := vodID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	f, err := a.e.d.vodFile(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if f.State != vodReady || f.Home == nil || f.FileID == nil {
		a.fail(w, r, errCancelled)
		return
	}
	s := a.e.vodServers(time.Now())[*f.Home]
	if !s.connected || s.st == nil || !s.st.Checks ||
		!a.e.vodSend(*f.Home, []uplink.VODImport{{Ref: *f.FileID, Check: true}}, time.Now(), true) {
		a.vodFail(w, r, &vodError{http.StatusConflict, "error.engine_vod_no_check", nil})
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
