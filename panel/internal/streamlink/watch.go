package streamlink

// Watch Folders of the stream servers, managed in the panel.
//
// A Watch Folder is a directory on a server with a VOD library that its
// agent scans for new movies or series (internal/engine/vod/ingest,
// watch.go). The panel keeps the folders (engine_watch_folders) and sends
// each server its list (MsgVODWatch); the agent checks every path itself
// (below a root its own config allows, no link out of it, no system
// directory) and only reads the folder. What it finds comes in as before
// (a ready file becomes a title, vod.go) and goes to the folder's library;
// the new title gets the folder's language, its category, and the category
// is kept in the folder's bouquets.
//
// The folders of a server's own config file go on as they are and are
// shown, not changed: the panel never writes a server's config. A folder of
// the panel with the same path takes the place of the config's (the server
// then scans it once, with the panel's settings); removing it in the panel
// gives it back to the config. Removing a folder removes no file and no
// title, on the server or here.
//
// A server whose agent does not report its Watch Folders (VODStatus.Watch,
// protocol 28) gets none of this: the panel says to update it.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// WatchFolder is a Watch Folder the panel manages (engine_watch_folders).
// Server, path and kind stay as they were made.
type WatchFolder struct {
	ID         int64  `json:"id"`
	ServerID   uint32 `json:"server_id"`
	Path       string `json:"path"`
	Kind       string `json:"kind"` // movie | series
	LibraryID  *int   `json:"library_id"`
	CategoryID *int   `json:"category_id"`
	BouquetIDs []int  `json:"bouquet_ids"`
	Language   string `json:"language"`
	Enabled    bool   `json:"enabled"`
}

const watchCols = `id, server_id, path, kind, library_id, category_id, bouquet_ids, language, enabled`

func scanWatch(row pgx.Row) (WatchFolder, error) {
	var f WatchFolder
	var server int32
	var bouquets []int32
	err := row.Scan(&f.ID, &server, &f.Path, &f.Kind, &f.LibraryID, &f.CategoryID, &bouquets, &f.Language, &f.Enabled)
	f.ServerID = uint32(server)
	f.BouquetIDs = make([]int, 0, len(bouquets))
	for _, b := range bouquets {
		f.BouquetIDs = append(f.BouquetIDs, int(b))
	}
	return f, err
}

func (d db) watchFolders(ctx context.Context) ([]WatchFolder, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+watchCols+` FROM engine_watch_folders ORDER BY id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (WatchFolder, error) { return scanWatch(row) })
}

func (d db) watchFolder(ctx context.Context, id int64) (WatchFolder, error) {
	f, err := scanWatch(d.pool.QueryRow(ctx, `SELECT `+watchCols+` FROM engine_watch_folders WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return f, errNotFound
	}
	return f, err
}

func int32s(list []int) []int32 {
	out := make([]int32, len(list))
	for i, v := range list {
		out[i] = int32(v)
	}
	return out
}

func (d db) addWatchFolder(ctx context.Context, f WatchFolder) (WatchFolder, error) {
	return scanWatch(d.pool.QueryRow(ctx, `INSERT INTO engine_watch_folders (server_id, path, kind, library_id, category_id, bouquet_ids, language, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING `+watchCols,
		int32(f.ServerID), f.Path, f.Kind, f.LibraryID, f.CategoryID, int32s(f.BouquetIDs), f.Language, f.Enabled))
}

func (d db) saveWatchFolder(ctx context.Context, f WatchFolder) error {
	_, err := d.pool.Exec(ctx, `UPDATE engine_watch_folders SET library_id = $2, category_id = $3, bouquet_ids = $4, language = $5, enabled = $6,
		updated_at = now() WHERE id = $1`, f.ID, f.LibraryID, f.CategoryID, int32s(f.BouquetIDs), f.Language, f.Enabled)
	return err
}

func (d db) deleteWatchFolder(ctx context.Context, id int64) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM engine_watch_folders WHERE id = $1`, id)
	return err
}

// watchSent is the list of folders a server was sent last.
type watchSent struct {
	hash [32]byte
	at   time.Time
}

// watchSet is the panel's Watch Folders of one tick.
type watchSet []WatchFolder

// of is the folder id of server that found a file (nil: none of the panel's).
func (w watchSet) of(server uint32, id int64) *WatchFolder {
	for i := range w {
		if id > 0 && w[i].ID == id && w[i].ServerID == server {
			return &w[i]
		}
	}
	return nil
}

// wire is a server's folders as its agent gets them.
func (w watchSet) wire(server uint32) []uplink.VODWatchFolder {
	out := []uplink.VODWatchFolder{}
	for _, f := range w {
		if f.ServerID == server {
			out = append(out, uplink.VODWatchFolder{ID: f.ID, Path: f.Path, Kind: f.Kind, Off: !f.Enabled})
		}
	}
	return out
}

func hasLibrary(libs []vodLibrary, id int, kind string) bool {
	for _, l := range libs {
		if l.ID == id && l.Kind == kind {
			return true
		}
	}
	return false
}

// watchTick loads the panel's Watch Folders and sends each server that
// manages them its list when it has another one (the main loop, with the
// VOD files).
func (e *Engine) watchTick(ctx context.Context, srv map[uint32]vodSrv, now time.Time) watchSet {
	folders, err := e.d.watchFolders(ctx)
	if err != nil {
		if ctx.Err() == nil {
			e.log.Warn("Watch Folders not loaded", "err", err)
		}
		return nil
	}
	set := watchSet(folders)
	for id, s := range srv {
		if !s.connected || s.st == nil || s.st.Watch == nil {
			continue // away, no library, or an older agent: it scans its config's folders
		}
		want := set.wire(id)
		var has []uplink.VODWatchFolder
		for _, f := range s.st.Watch.Folders {
			if f.ID > 0 {
				has = append(has, uplink.VODWatchFolder{ID: f.ID, Path: f.Path, Kind: f.Kind, Off: f.Off})
			}
		}
		sort.Slice(has, func(i, j int) bool { return has[i].ID < has[j].ID })
		a, _ := json.Marshal(want)
		b, _ := json.Marshal(append([]uplink.VODWatchFolder{}, has...))
		if string(a) == string(b) {
			continue
		}
		e.watchSend(id, want, now, false)
	}
	return set
}

// watchSend sends a server its folders: at once (force), else when the
// list is another one than the last sent or that one is vodResend old.
func (e *Engine) watchSend(id uint32, want []uplink.VODWatchFolder, now time.Time, force bool) bool {
	b, _ := json.Marshal(want)
	h := sha256.Sum256(b)
	v := &e.vod
	v.mu.Lock()
	v.init()
	last, ok := v.watchSent[id]
	if ok && !force && last.hash == h && now.Sub(last.at) < vodResend {
		v.mu.Unlock()
		return true
	}
	v.watchSent[id] = watchSent{h, now}
	v.mu.Unlock()
	if !e.hub.Send(id, uplink.Message{Type: uplink.MsgVODWatch, VODWatch: &uplink.VODWatchOrder{Set: true, Folders: want}}) {
		e.log.Warn("Watch Folders not sent", "lb", id)
		return false
	}
	return true
}

// watchPush sends a server its folders now (the admin changed one).
func (e *Engine) watchPush(ctx context.Context, server uint32) {
	folders, err := e.d.watchFolders(ctx)
	if err != nil {
		return // the next tick sends them
	}
	if s := e.vodServers(time.Now())[server]; s.connected && s.st != nil && s.st.Watch != nil {
		e.watchSend(server, watchSet(folders).wire(server), time.Now(), true)
	}
}

// watchFolderOf is the Watch Folder that found f (nil: none, or removed).
func (e *Engine) watchFolderOf(ctx context.Context, f *VODFile) *WatchFolder {
	if f.WatchFolder == nil {
		return nil
	}
	wf, err := e.d.watchFolder(ctx, *f.WatchFolder)
	if err != nil {
		return nil
	}
	return &wf
}

// watchPlace puts a new title where its Watch Folder says: into the
// category (a title that is in one already stays there), and the category
// into the folder's bouquets. A failure leaves the title where every new
// one is: it is logged, the title stays.
func (e *Engine) watchPlace(ctx context.Context, st *store.Store, wf *WatchFolder, item int64) {
	if wf == nil || wf.CategoryID == nil {
		return
	}
	if _, err := st.GiveItemsCategory(ctx, []int64{item}, *wf.CategoryID); err != nil {
		e.log.Warn("title of a Watch Folder not put in its category", "folder", wf.ID, "item", item, "err", err)
		return
	}
	if err := st.PutCategoryInBouquets(ctx, *wf.CategoryID, wf.BouquetIDs); err != nil {
		e.log.Warn("category of a Watch Folder not put in its bouquets", "folder", wf.ID, "err", err)
	}
}

// cleanWatchPath: an absolute path written the one way there is (the
// agent's own rule, ingest/watchpath.go).
func cleanWatchPath(p string) bool {
	return strings.HasPrefix(p, "/") && p != "/" && len(p) <= 1000 && path.Clean(p) == p && !strings.ContainsRune(p, 0)
}

func pathIn(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }

// watchRef names a scan or a listing the panel waits for.
func watchRef() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Watch server states (watchServerView.State).
const (
	watchOK        = "ok"
	watchOffline   = "offline"    // not connected, or no fresh report
	watchNoLibrary = "no_library" // no VOD library on it
	watchOldAgent  = "old_agent"  // its agent does not manage Watch Folders: update it
)

func watchState(s vodSrv) string {
	switch {
	case !s.connected || s.repAt.IsZero():
		return watchOffline
	case s.st == nil || !s.st.Library:
		return watchNoLibrary
	case s.st.Watch == nil:
		return watchOldAgent
	}
	return watchOK
}
