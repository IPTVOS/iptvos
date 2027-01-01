package streamlink

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// The faulty files of many titles at once (Movies and Series). Only files
// with something wrong are touched, never a healthy one or a link; a file a
// new one is being imported for is left to that import.

// VODFaultyResult is what became of them.
type VODFaultyResult struct {
	Files   int             // files checked again, or deleted
	Done    int             // titles all of whose faulty files were
	Removed int             // titles that had nothing else to play and went with their files
	Skipped int             // titles with no faulty file to act on
	Failed  map[int64]error // titles with a file that could not be, and why
}

type vodFaultyFile struct {
	id, item int64
	home     uint32
	file     string
	last     bool // nothing else of the title's would be left
}

// Message names the text of a refusal (i18n key and its arguments).
func (e *vodError) Message() (string, []string) { return e.key, e.args }

// vodNotReplaced: no new file waits to take f's place.
const vodNotReplaced = `NOT EXISTS (SELECT 1 FROM engine_vod_files nw WHERE nw.replaces = f.id AND (nw.state IN ('queued', 'importing') OR nw.state = 'ready' AND NOT nw.titled))`

// vodFaulty lists the files to act on; res has the titles without one.
func (e *Engine) vodFaulty(ctx context.Context, items []int64) (map[int64][]vodFaultyFile, VODFaultyResult, error) {
	res := VODFaultyResult{Failed: map[int64]error{}}
	rows, err := e.d.pool.Query(ctx, `SELECT f.id, f.item_id, COALESCE(f.home_lb, 0), COALESCE(f.file_id, ''),
			NOT EXISTS (SELECT 1 FROM vod_files x WHERE x.item_id = f.item_id AND NOT EXISTS (SELECT 1 FROM engine_vod_files o
				WHERE x.source_url = 'engine://' || o.id AND o.state = 'ready' AND o.fault <> '' AND `+strings.ReplaceAll(vodNotReplaced, "f.id", "o.id")+`))
		FROM engine_vod_files f WHERE f.item_id = ANY($1) AND f.state = 'ready' AND f.fault <> '' AND `+vodNotReplaced+` ORDER BY f.id`, items)
	if err != nil {
		return nil, res, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (f vodFaultyFile, err error) {
		var home int64
		err = row.Scan(&f.id, &f.item, &home, &f.file, &f.last)
		f.home = uint32(home)
		return f, err
	})
	if err != nil {
		return nil, res, err
	}
	by := map[int64][]vodFaultyFile{}
	for _, f := range list {
		by[f.item] = append(by[f.item], f)
	}
	seen := map[int64]bool{}
	for _, it := range items {
		if !seen[it] && len(by[it]) == 0 {
			res.Skipped++
		}
		seen[it] = true
	}
	return by, res, nil
}

// CheckFaultyVOD has the home servers check the titles' faulty files again.
func (e *Engine) CheckFaultyVOD(ctx context.Context, items []int64) (VODFaultyResult, error) {
	by, res, err := e.vodFaulty(ctx, items)
	if err != nil {
		return res, err
	}
	now := time.Now()
	srv := e.vodServers(now)
	homes := map[uint32][]vodFaultyFile{}
	for _, files := range by {
		for _, f := range files {
			homes[f.home] = append(homes[f.home], f)
		}
	}
	for home, files := range homes {
		s := srv[home]
		var why error
		switch {
		case s.st != nil && s.st.LibraryGone:
			why = e.vodGone(home)
		case !s.connected || s.st == nil || !s.st.Checks:
			why = e.vodNoCheck(home)
		default:
			var reqs []uplink.VODImport
			for _, f := range files {
				if f.file != "" {
					reqs = append(reqs, uplink.VODImport{Ref: f.file, Check: true})
				}
			}
			if !e.vodSend(home, reqs, now, true) {
				why = e.vodNoCheck(home)
			}
		}
		for _, f := range files {
			if why != nil {
				res.Failed[f.item] = why
				continue
			}
			res.Files++
		}
	}
	res.Done = len(by) - len(res.Failed)
	return res, nil
}

func (e *Engine) vodNoCheck(server uint32) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return &vodError{http.StatusConflict, "error.engine_vod_no_check_on", []string{"server", e.servers[server].Name}}
}

func (e *Engine) vodNotConnected(server uint32) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return &vodError{http.StatusConflict, "error.engine_vod_not_connected", []string{"server", e.servers[server].Name}}
}

// DeleteFaultyVOD deletes the titles' faulty files, and a title with nothing
// else to play. preview: only counts them. The fault is looked at again in
// the delete itself: a file found healthy meanwhile stays.
func (e *Engine) DeleteFaultyVOD(ctx context.Context, items []int64, preview bool) (VODFaultyResult, error) {
	by, res, err := e.vodFaulty(ctx, items)
	if err != nil {
		return res, err
	}
	srv := e.vodServers(time.Now())
	for item, files := range by {
		var ids []int64
		for _, f := range files {
			if s := srv[f.home]; f.home != 0 && (!s.connected || s.st == nil) {
				res.Failed[item] = e.vodNotConnected(f.home) // what was wrong may be over when it is back
				continue
			} else if s.st != nil && s.st.LibraryGone {
				res.Failed[item] = e.vodGone(f.home) // the file would stay on its disk
				continue
			}
			ids = append(ids, f.id)
		}
		if preview {
			res.Files += len(ids)
			if files[0].last && len(ids) == len(files) {
				res.Removed++
			}
		} else if len(ids) > 0 {
			n, removed, err := e.d.deleteFaultyVOD(ctx, item, ids)
			if err != nil {
				if ctx.Err() != nil {
					return res, err
				}
				e.log.Warn("faulty VOD files not deleted", "item", item, "err", err)
				res.Failed[item] = errVODNotDeleted
				continue
			}
			for _, id := range n {
				os.Remove(e.vodUploadPath(id))
			}
			res.Files += len(n)
			if removed {
				res.Removed++
			}
			if len(n) == 0 && res.Failed[item] == nil { // healthy by now
				res.Skipped++
				continue
			}
		}
		if res.Failed[item] == nil {
			res.Done++
		}
	}
	return res, nil
}

var errVODNotDeleted = &vodError{http.StatusInternalServerError, "error.internal", nil}

// deleteFaultyVOD gives the files of one title that are deleted now, and
// whether the title went with them.
func (d db) deleteFaultyVOD(ctx context.Context, item int64, ids []int64) (gone []int64, removed bool, err error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT `+vodCols+` FROM engine_vod_files f WHERE id = ANY($1) AND item_id = $2 AND state = 'ready' AND fault <> ''
		AND `+vodNotReplaced+` ORDER BY id FOR UPDATE`, ids, item)
	if err != nil {
		return nil, false, err
	}
	files, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (VODFile, error) { return scanVOD(row) })
	if err != nil {
		return nil, false, err
	}
	for _, f := range files {
		if _, err := tx.Exec(ctx, `UPDATE engine_vod_files SET state = 'deleting', stage = '', item_id = NULL, episode_id = NULL, updated_at = now() WHERE id = $1`, f.ID); err != nil {
			return nil, false, err
		}
		if err := dropVODTitleIn(ctx, tx, f); err != nil {
			return nil, false, err
		}
		gone = append(gone, f.ID)
	}
	if len(gone) > 0 {
		if err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM vod_items WHERE id = $1)`, item).Scan(&removed); err != nil {
			return nil, false, err
		}
	}
	return gone, removed, tx.Commit(ctx)
}
