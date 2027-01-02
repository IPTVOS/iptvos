package streamlink

import (
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// registerWatch serves the admin API of the Watch Folders (the "Watch
// Folders" card of the Libraries page). The paths are the library's
// (/api/admin/vod/…): staff need the right for movies and series, resellers
// and the Viewer role get nothing (paths on a server's disk).
//
//	GET    /api/admin/vod/watch-folders           the folders (the panel's and the servers' own) with their last
//	                                              results, the servers, and what a folder can be given
//	POST   /api/admin/vod/watch-folders           {server_id, path, kind, library_id, category_ids, bouquet_ids, language}
//	                                              category_ids: the main category first (category_id alone: that one)
//	PUT    /api/admin/vod/watch-folders/{id}      {library_id, category_ids, bouquet_ids, language} and / or {enabled};
//	                                              updated_at: the folder as the change was made from (409 when it is another by now)
//	DELETE /api/admin/vod/watch-folders/{id}      the folder; no file and no title
//	POST   /api/admin/vod/watch-folders/scan      {server_id, folder, dry}: scan now; dry: only say what would come in
//	GET    /api/admin/vod/watch-folders/dirs      ?server_id=&path=: the directories below an allowed root (path "": the roots)
func (e *Engine) registerWatch(mux *http.ServeMux, protect func(http.HandlerFunc) http.HandlerFunc, b *i18n.Bundle) {
	a := api{e: e, b: b}
	mux.HandleFunc("GET /api/admin/vod/watch-folders", protect(a.watchList))
	mux.HandleFunc("POST /api/admin/vod/watch-folders", protect(a.watchAdd))
	mux.HandleFunc("PUT /api/admin/vod/watch-folders/{id}", protect(a.watchSave))
	mux.HandleFunc("DELETE /api/admin/vod/watch-folders/{id}", protect(a.watchDelete))
	mux.HandleFunc("POST /api/admin/vod/watch-folders/scan", protect(a.watchScan))
	mux.HandleFunc("GET /api/admin/vod/watch-folders/dirs", protect(a.watchDirs))
}

// watchServerView is a stream server for the Watch Folders card.
type watchServerView struct {
	ID    uint32   `json:"id"`
	Name  string   `json:"name"`
	State string   `json:"state"` // ok | offline | no_library | old_agent
	Roots []string `json:"roots"` // where the panel may name folders
	Every int      `json:"every"` // seconds between two scans
}

// watchFileView is a file of a scan with the title it becomes ("": none is
// read from its name).
type watchFileView struct {
	Name   string `json:"name"`
	Reason string `json:"reason,omitempty"` // uplink.VODWatchSkip*; "": new
	Title  string `json:"title,omitempty"`
}

type watchResultView struct {
	uplink.VODWatchResult
	Files []watchFileView `json:"files"`
}

// watchFolderView is a folder of the list: one of the panel (ID > 0), or
// one of a server's config (Config, ID 0).
type watchFolderView struct {
	WatchFolder
	ServerName string `json:"server_name"`
	Config     bool   `json:"config"`
	// Agent: the folder's number on its server, for a scan (0: the server
	// does not have it now).
	Agent int64 `json:"agent"`
	// State: watching | off | refused (Refused says why) | waiting (the
	// server has not taken it yet) | offline | no_library | old_agent.
	State    string           `json:"state"`
	Refused  string           `json:"refused,omitempty"`
	Scanning bool             `json:"scanning"`
	Last     *watchResultView `json:"last"`
	Dry      *watchResultView `json:"dry"`
}

// watchTitle is the title a file of a Watch Folder becomes, as the import
// reads it from its name (vodNamed).
func watchTitle(kind, file string) string {
	t, ok := vodNamed(kind, file, store.RemoteEpisode{})
	if !ok || strings.TrimSpace(t.Title) == "" {
		return ""
	}
	out := t.Title
	if t.Year > 0 {
		out += " (" + strconv.Itoa(t.Year) + ")"
	}
	if len(t.Episodes) > 0 {
		ep := t.Episodes[0]
		out += " · S" + pad2(ep.Season) + "E" + pad2(ep.Episode)
		if last := t.Episodes[len(t.Episodes)-1].Episode; last != ep.Episode {
			out += "–E" + pad2(last)
		}
	}
	return out
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

func watchResult(kind string, r *uplink.VODWatchResult) *watchResultView {
	if r == nil {
		return nil
	}
	v := &watchResultView{VODWatchResult: *r, Files: make([]watchFileView, 0, len(r.Files))}
	for _, f := range r.Files {
		fv := watchFileView{Name: f.Name, Reason: f.Reason}
		if f.Reason == "" {
			fv.Title = watchTitle(kind, f.Name[strings.LastIndex(f.Name, "/")+1:])
		}
		v.Files = append(v.Files, fv)
	}
	return v
}

func (a api) watchList(w http.ResponseWriter, r *http.Request) {
	e, ctx := a.e, r.Context()
	folders, err := e.d.watchFolders(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	libs, err := e.d.vodLibraries(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	st := store.New(e.o.Pool)
	cats, err := st.ListCategories(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	bouquets, err := st.BouquetNames(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	srv := e.vodServers(time.Now())
	e.mu.Lock()
	names := map[uint32]string{}
	for id, s := range e.servers {
		names[id] = s.Name
	}
	e.mu.Unlock()

	servers := []watchServerView{}
	out := []watchFolderView{}
	for id, s := range srv {
		sv := watchServerView{ID: id, Name: names[id], State: watchState(s), Roots: []string{}}
		if sv.State == watchOK {
			e.watchNames(id, s.st.Watch, time.Now())
			sv.Every = s.st.Watch.Every
			if s.st.Watch.Roots != nil {
				sv.Roots = s.st.Watch.Roots
			}
			for _, f := range s.st.Watch.Folders {
				if f.ID < 0 { // of the server's config
					v := watchFolderView{WatchFolder: WatchFolder{ServerID: id, Path: f.Path, Kind: f.Kind, BouquetIDs: []int{}, Enabled: true},
						ServerName: names[id], Config: true, Agent: f.ID, State: "watching", Scanning: f.Scanning,
						Last: watchResult(f.Kind, f.Last), Dry: watchResult(f.Kind, f.Dry)}
					out = append(out, v)
				}
			}
		}
		servers = append(servers, sv)
	}
	for _, f := range folders {
		s := srv[f.ServerID]
		v := watchFolderView{WatchFolder: f, ServerName: names[f.ServerID], State: watchState(s)}
		if v.State == watchOK {
			v.State = "waiting"
			for _, x := range s.st.Watch.Folders {
				if x.ID != f.ID || x.Key != f.Key { // another key: the server still has another folder under this number
					continue
				}
				v.Agent, v.Scanning, v.Refused = x.ID, x.Scanning, x.Refused
				v.Last, v.Dry = watchResult(f.Kind, x.Last), watchResult(f.Kind, x.Dry)
				switch {
				case x.Refused != "":
					v.State, v.Agent = "refused", 0
				case !f.Enabled:
					v.State = "off"
				default:
					v.State = "watching"
				}
			}
		}
		out = append(out, v)
	}
	sort.Slice(servers, func(i, j int) bool {
		return servers[i].Name < servers[j].Name || servers[i].Name == servers[j].Name && servers[i].ID < servers[j].ID
	})
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ServerName != out[j].ServerName {
			return out[i].ServerName < out[j].ServerName
		}
		return out[i].Path < out[j].Path
	})
	type named struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
		Kind string `json:"kind,omitempty"`
	}
	catList := []named{}
	for _, c := range cats {
		if c.Auto == nil && (c.Type == "vod" || c.Type == "series") { // a title is put in a category made by hand
			kind := "movie"
			if c.Type == "series" {
				kind = "series"
			}
			catList = append(catList, named{ID: c.ID, Name: c.Name, Kind: kind})
		}
	}
	bqList := []named{}
	for id, n := range bouquets {
		bqList = append(bqList, named{ID: id, Name: n})
	}
	sort.Slice(bqList, func(i, j int) bool {
		return bqList[i].Name < bqList[j].Name || bqList[i].Name == bqList[j].Name && bqList[i].ID < bqList[j].ID
	})
	httpx.JSON(w, http.StatusOK, map[string]any{"folders": out, "servers": servers, "libraries": libs, "categories": catList,
		"bouquets": bqList, "languages": vodparse.Languages})
}

// watchDefaults checks what a folder gives its titles: the library (of the
// folder's kind), the category (made by hand, of that kind), the bouquets
// (with a category only: it is the category that is in a bouquet) and the
// language. "": all good, else the error's key.
func (a api) watchDefaults(r *http.Request, f WatchFolder) (string, error) {
	ctx := r.Context()
	libs, err := a.e.d.vodLibraries(ctx)
	if err != nil {
		return "", err
	}
	if f.LibraryID == nil || !hasLibrary(libs, *f.LibraryID, f.Kind) {
		return "error.watch_library", nil
	}
	if !vodparse.ValidLanguage(f.Language) {
		return "error.bad_request", nil
	}
	if f.CategoryID == nil {
		if len(f.BouquetIDs) > 0 {
			return "error.watch_category", nil
		}
		return "", nil
	}
	typ := "vod"
	if f.Kind == "series" {
		typ = "series"
	}
	var n int
	if err := a.e.o.Pool.QueryRow(ctx, `SELECT count(*) FROM categories WHERE id = ANY($1) AND category_type = $2 AND auto_rule IS NULL`,
		int32s(f.CategoryIDs), typ).Scan(&n); err != nil {
		return "", err
	}
	if n != len(f.CategoryIDs) || n > watchMaxCategories {
		return "error.watch_category", nil
	}
	if err := a.e.o.Pool.QueryRow(ctx, `SELECT count(*) FROM bouquets WHERE id = ANY($1)`, int32s(f.BouquetIDs)).Scan(&n); err != nil {
		return "", err
	}
	if n != len(f.BouquetIDs) || len(f.BouquetIDs) > 200 {
		return "error.bad_request", nil
	}
	return "", nil
}

func uniqueInts(list []int) []int {
	out := []int{}
	seen := map[int]bool{}
	for _, v := range list {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Ints(out)
	return out
}

func (a api) watchAdd(w http.ResponseWriter, r *http.Request) {
	var in WatchFolder
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	in.ID, in.Enabled, in.Path, in.BouquetIDs = 0, true, strings.TrimSpace(in.Path), uniqueInts(in.BouquetIDs)
	in.setCategories()
	if in.Kind != "movie" && in.Kind != "series" {
		a.fail(w, r, errBadVOD)
		return
	}
	s, ok := a.e.vodServers(time.Now())[in.ServerID]
	switch st := watchState(s); {
	case !ok:
		a.fail(w, r, errBadVOD)
		return
	case st == watchOldAgent:
		httpx.Error(w, r, a.b, http.StatusConflict, "error.watch_old_agent")
		return
	case st != watchOK:
		httpx.Error(w, r, a.b, http.StatusConflict, "error.watch_server")
		return
	}
	if !cleanWatchPath(in.Path) {
		httpx.Error(w, r, a.b, http.StatusBadRequest, "error.watch_path")
		return
	}
	// the server decides (it checks the real directory, links resolved);
	// this check only says no sooner and in words
	allowed := false
	for _, root := range s.st.Watch.Roots {
		allowed = allowed || pathIn(in.Path, root)
	}
	var others []string
	for _, f := range s.st.Watch.Folders {
		if f.ID < 0 && f.Path == in.Path {
			allowed = true // a folder of the server's config: taken over
			continue
		}
		others = append(others, f.Path)
	}
	if !allowed {
		httpx.Error(w, r, a.b, http.StatusBadRequest, "error.watch_outside")
		return
	}
	folders, err := a.e.d.watchFolders(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	mine := 0
	for _, f := range folders {
		if f.ServerID == in.ServerID {
			others = append(others, f.Path)
			mine++
		}
	}
	if mine >= watchMax {
		httpx.Error(w, r, a.b, http.StatusConflict, "error.watch_too_many", "max", strconv.Itoa(watchMax))
		return
	}
	for _, o := range others {
		if pathIn(in.Path, o) || pathIn(o, in.Path) {
			httpx.Error(w, r, a.b, http.StatusConflict, "error.watch_overlap", "path", o)
			return
		}
	}
	if key, err := a.watchDefaults(r, in); err != nil || key != "" {
		if err != nil {
			a.fail(w, r, err)
		} else {
			httpx.Error(w, r, a.b, http.StatusBadRequest, key)
		}
		return
	}
	out, err := a.e.d.addWatchFolder(r.Context(), in)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.e.watchPush(r.Context(), out.ServerID)
	httpx.JSON(w, http.StatusCreated, out)
}

func (a api) watchSave(w http.ResponseWriter, r *http.Request) {
	id, err := vodID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	f, err := a.e.d.watchFolder(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	// with library_id: the four defaults as a whole (no category_id: none);
	// without: only enabled changes
	var in struct {
		LibraryID  *int `json:"library_id"`
		CategoryID *int `json:"category_id"`
		// CategoryIDs: all of them, the main one first (without: category_id alone)
		CategoryIDs []int  `json:"category_ids"`
		BouquetIDs  []int  `json:"bouquet_ids"`
		Language    string `json:"language"`
		Enabled     *bool  `json:"enabled"`
		// UpdatedAt: the folder as the admin saw it (WatchFolder.UpdatedAt)
		UpdatedAt *time.Time `json:"updated_at"`
	}
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	f.UpdatedAt = time.Time{}
	if in.UpdatedAt != nil {
		f.UpdatedAt = *in.UpdatedAt
	}
	defaults := in.LibraryID != nil
	if defaults {
		f.LibraryID, f.CategoryID, f.BouquetIDs, f.Language = in.LibraryID, in.CategoryID, uniqueInts(in.BouquetIDs), in.Language
		f.CategoryIDs = in.CategoryIDs
		f.setCategories()
	}
	if in.Enabled != nil {
		f.Enabled = *in.Enabled
	}
	if defaults { // switching a folder on or off does not ask whether its library is still there
		if key, err := a.watchDefaults(r, f); err != nil || key != "" {
			if err != nil {
				a.fail(w, r, err)
			} else {
				httpx.Error(w, r, a.b, http.StatusBadRequest, key)
			}
			return
		}
	}
	f, err = a.e.d.saveWatchFolder(r.Context(), f)
	if errors.Is(err, errWatchChanged) {
		httpx.Error(w, r, a.b, http.StatusConflict, "error.watch_changed")
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.e.watchPush(r.Context(), f.ServerID)
	httpx.JSON(w, http.StatusOK, f)
}

// watchDelete removes the folder from the panel and from the server's
// list: its files, the library's files and the titles stay.
func (a api) watchDelete(w http.ResponseWriter, r *http.Request) {
	id, err := vodID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	f, err := a.e.d.watchFolder(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.e.d.deleteWatchFolder(r.Context(), id); err != nil {
		a.fail(w, r, err)
		return
	}
	a.e.watchPush(r.Context(), f.ServerID)
	w.WriteHeader(http.StatusNoContent)
}

// watchServer is a server that manages Watch Folders now, else the answer
// is written.
func (a api) watchServer(w http.ResponseWriter, r *http.Request, id uint32) (vodSrv, bool) {
	s, ok := a.e.vodServers(time.Now())[id]
	switch st := watchState(s); {
	case !ok:
		a.fail(w, r, errNotFound)
	case st == watchOldAgent:
		httpx.Error(w, r, a.b, http.StatusConflict, "error.watch_old_agent")
	case st != watchOK:
		httpx.Error(w, r, a.b, http.StatusConflict, "error.watch_server")
	default:
		return s, true
	}
	return s, false
}

// watchScan asks a server to scan a folder now. The answer names the scan
// (ref); its result is in the list once the server reports it.
func (a api) watchScan(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ServerID uint32 `json:"server_id"`
		Folder   int64  `json:"folder"` // watchFolderView.Agent
		Dry      bool   `json:"dry"`
	}
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	s, ok := a.watchServer(w, r, in.ServerID)
	if !ok {
		return
	}
	found := false
	for _, f := range s.st.Watch.Folders {
		found = found || f.ID == in.Folder && in.Folder != 0 && !f.Off && f.Refused == ""
	}
	if !found {
		a.fail(w, r, errNotFound)
		return
	}
	ref := watchRef()
	if !a.e.hub.Send(in.ServerID, uplink.Message{Type: uplink.MsgVODWatch, VODWatch: &uplink.VODWatchOrder{
		Scan: []uplink.VODWatchScan{{Folder: in.Folder, Dry: in.Dry, Ref: ref}}}}) {
		httpx.Error(w, r, a.b, http.StatusConflict, "error.watch_server")
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]string{"ref": ref})
}

// watchMax is how many Watch Folders of the panel a server takes (the
// agent's own bound, ingest/watch.go).
const watchMax = 200

// watchAnswer is how long the panel waits for a server's directory listing.
var watchAnswer = 10 * time.Second

// watchDirs asks a server for the directories below a path (names only;
// the server lists nothing outside its allowed roots).
func (a api) watchDirs(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.ParseUint(r.URL.Query().Get("server_id"), 10, 32)
	p := r.URL.Query().Get("path")
	if p != "" && !cleanWatchPath(p) {
		httpx.Error(w, r, a.b, http.StatusBadRequest, "error.watch_path")
		return
	}
	if _, ok := a.watchServer(w, r, uint32(n)); !ok {
		return
	}
	deadline := time.NewTimer(watchAnswer)
	defer deadline.Stop()
	// one listing at a time per server: the next one waits its turn (and
	// gives up with the others' answer time), so no request takes another's
	// place on the server
	v := &a.e.vod
	v.mu.Lock()
	v.init()
	turn := v.watchLists[uint32(n)]
	if turn == nil {
		turn = make(chan struct{}, 1)
		v.watchLists[uint32(n)] = turn
	}
	v.mu.Unlock()
	select {
	case turn <- struct{}{}:
		defer func() { <-turn }()
	case <-r.Context().Done():
		return
	case <-deadline.C:
		httpx.Error(w, r, a.b, http.StatusGatewayTimeout, "error.watch_no_answer")
		return
	}
	ref := watchRef()
	if !a.e.hub.Send(uint32(n), uplink.Message{Type: uplink.MsgVODWatch, VODWatch: &uplink.VODWatchOrder{List: &uplink.VODWatchList{Ref: ref, Path: p}}}) {
		httpx.Error(w, r, a.b, http.StatusConflict, "error.watch_server")
		return
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-deadline.C:
			httpx.Error(w, r, a.b, http.StatusGatewayTimeout, "error.watch_no_answer")
			return
		case <-tick.C:
		}
		s := a.e.vodServers(time.Now())[uint32(n)]
		var l *uplink.VODWatchListing
		if s.st != nil && s.st.Watch != nil {
			for i := range s.st.Watch.Listings {
				if s.st.Watch.Listings[i].Ref == ref {
					l = &s.st.Watch.Listings[i]
				}
			}
		}
		if l == nil {
			continue
		}
		dirs := l.Dirs
		if dirs == nil {
			dirs = []string{}
		}
		// Error: the server's word for why it lists nothing there (uplink.VODWatchErr*)
		httpx.JSON(w, http.StatusOK, map[string]any{"path": l.Path, "dirs": dirs, "more": l.More, "error": l.Error})
		return
	}
}
