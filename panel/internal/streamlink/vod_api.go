package streamlink

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/place"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

// registerVOD serves the admin API of VOD on the stream servers (the
// "Movies and series" card of the Stream servers page).
//
//	GET    /api/admin/engine/vod                  files, remote libraries, servers with VOD and their queues
//	POST   /api/admin/engine/vod                  {library_id, server_id (0: chosen), url | path}: import a file
//	POST   /api/admin/engine/vod/upload           ?library_id=&server_id=&name=, the file as the body
//	POST   /api/admin/engine/vod/{id}/retry       a failed import again
//	POST   /api/admin/engine/vod/{id}/use         a new file takes the old one's place although it is faulty (vodfault.go)
//	DELETE /api/admin/engine/vod/{id}             the file, its title and its copy on the home node
//	POST   /api/admin/engine/vod/{id}/move        {server_id (0: chosen)}: a new home for a ready file (vod_move.go)
//	DELETE /api/admin/engine/vod/{id}/move        the move stops
//	PUT    /api/admin/engine/vod/settings         {max_gb, move_days}: the largest file an import takes; the
//	                                              days a home server may be away before its files move (0: never)
func (e *Engine) registerVOD(mux *http.ServeMux, protect func(http.HandlerFunc) http.HandlerFunc, b *i18n.Bundle) {
	a := api{e: e, b: b}
	mux.HandleFunc("GET /api/admin/engine/vod", protect(a.vodList))
	mux.HandleFunc("PUT /api/admin/engine/vod/settings", protect(a.vodSettings))
	mux.HandleFunc("POST /api/admin/engine/vod", protect(a.vodImport))
	mux.HandleFunc("POST /api/admin/engine/vod/upload", protect(a.vodUpload))
	mux.HandleFunc("GET /api/admin/engine/channels/{id}/recording", protect(a.keepList))
	mux.HandleFunc("POST /api/admin/engine/channels/{id}/recording", protect(a.keep))
	a.registerPlanned(mux, protect) // planned_api.go: recordings of programmes that have not begun
	mux.HandleFunc("POST /api/admin/engine/vod/{id}/retry", protect(a.vodRetry))
	mux.HandleFunc("POST /api/admin/engine/vod/{id}/check", protect(a.vodCheck))
	mux.HandleFunc("POST /api/admin/engine/vod/{id}/use", protect(a.vodUse))
	mux.HandleFunc("DELETE /api/admin/engine/vod/{id}", protect(a.vodDelete))
	mux.HandleFunc("POST /api/admin/engine/vod/{id}/move", protect(a.vodMove))
	mux.HandleFunc("DELETE /api/admin/engine/vod/{id}/move", protect(a.vodMoveCancel))
}

var (
	errBadVOD         = errors.New("streamlink: bad VOD import")
	errVODUploadAgain = errors.New("streamlink: the upload is gone: upload the file again")
)

// vodError is an import refused with words for the admin (#71).
type vodError struct {
	status int
	key    string
	args   []string
}

func (e *vodError) Error() string { return "streamlink: VOD import refused: " + e.key }

// vodFail answers a refused import in words, else as fail.
func (a api) vodFail(w http.ResponseWriter, r *http.Request, err error) {
	var ve *vodError
	switch {
	case errors.As(err, &ve):
		httpx.Error(w, r, a.b, ve.status, ve.key, ve.args...)
	case errors.Is(err, errVODUploadAgain):
		httpx.Error(w, r, a.b, http.StatusConflict, "error.engine_vod_upload_again")
	default:
		a.fail(w, r, err)
	}
}

func gbText(b int64) string { return strconv.FormatFloat(float64(b)/(1<<30), 'f', 1, 64) }

// vodFileView is a file with its title for the list.
type vodFileView struct {
	VODFile
	Title    string `json:"title"`
	HomeName string `json:"home_name"`
	MoveName string `json:"move_name,omitempty"` // the server it moves to
	// HomeAway: since when its home server is away (nil: it is there)
	HomeAway *time.Time `json:"home_away,omitempty"`
}

// VODServerView is what the panel shows of a server's VOD part.
type VODServerView struct {
	ID       uint32          `json:"id"`
	Name     string          `json:"name"`
	Library  bool            `json:"library"`
	Cache    bool            `json:"cache"`
	Capacity int64           `json:"capacity"`
	Free     int64           `json:"free"`
	Queue    []uplink.VODJob `json:"queue"`
	// State in words for the card (#71): ok, low_space (less than
	// vodLowSpace beyond the headroom), catchup_first (imports wait: they
	// would push recordings off the disk), library_gone (none of its files is
	// there: its disk is not mounted, nothing is imported or deleted), no_library (VOD without one, or an
	// agent without VOD: it gets one with its next update), no_ffmpeg,
	// error (VOD could not start: Error says why).
	State      string `json:"state"`
	Error      string `json:"error,omitempty"`
	PinsTooBig int    `json:"pins_too_big,omitempty"`
	Moves      bool   `json:"moves"`  // can be a file's new home
	Checks     bool   `json:"checks"` // checks its files (vodfault.go)
}

// vodLowSpace: a library with less room than this (beyond the headroom)
// is shown as almost full.
const vodLowSpace = 10 << 30

// Full: no room for another file (the headroom is used up).
func (v VODServerView) Full() bool {
	return v.Capacity > 0 && v.Free <= int64(float64(v.Capacity)*place.Headroom)
}

// vodState words a server's VOD part (st nil: an agent without VOD).
func vodState(st *uplink.VODStatus) string {
	switch {
	case st == nil:
		return "no_library"
	case st.Error != "":
		return "error"
	case !st.Library:
		return "no_library"
	case st.LibraryGone:
		return "library_gone"
	case st.NoFFmpeg:
		return "no_ffmpeg"
	case st.CatchupFirst:
		return "catchup_first"
	case st.Capacity > 0 && st.Free-int64(float64(st.Capacity)*place.Headroom) < vodLowSpace:
		return "low_space"
	}
	return "ok"
}

// VODServers: the VOD part of the servers that report, by name.
func (e *Engine) VODServers() []VODServerView {
	srv := e.vodServers(time.Now())
	e.mu.Lock()
	names := map[uint32]string{}
	for id, s := range e.servers {
		names[id] = s.Name
	}
	e.mu.Unlock()
	servers := []VODServerView{}
	for id, s := range srv {
		if !s.connected || s.repAt.IsZero() {
			continue // offline, or no fresh report: nothing to say about it
		}
		v := VODServerView{ID: id, Name: names[id], Queue: []uplink.VODJob{}, State: vodState(s.st)}
		if st := s.st; st != nil {
			v.Library, v.Cache, v.Capacity, v.Free, v.Error, v.PinsTooBig = st.Library, st.Cache, st.Capacity, st.Free, st.Error, len(st.PinsTooBig)
			v.Moves = st.Library && st.Moves
			v.Checks = st.Checks
			if st.Queue != nil {
				v.Queue = st.Queue
			}
		}
		servers = append(servers, v)
	}
	sortServers(servers)
	return servers
}

func (a api) vodList(w http.ResponseWriter, r *http.Request) {
	e := a.e
	ctx := r.Context()
	files, err := e.d.vodFiles(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	libs, err := e.d.vodLibraries(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	titles, err := e.d.vodTitles(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	e.mu.Lock()
	names := map[uint32]string{}
	for id, s := range e.servers {
		names[id] = s.Name
	}
	e.mu.Unlock()
	rows := e.vodServerRows()
	out := make([]vodFileView, 0, len(files))
	for i := len(files) - 1; i >= 0; i-- { // newest first
		f := files[i]
		if f.State == vodDeleted {
			continue
		}
		v := vodFileView{VODFile: f, Title: titles[f.ID]}
		if f.Home != nil {
			v.HomeName = names[*f.Home]
			if row := rows[*f.Home]; !row.connected && row.lastSeen != nil {
				v.HomeAway = row.lastSeen
			}
		}
		if f.MoveTo != nil {
			v.MoveName = names[*f.MoveTo]
		}
		out = append(out, v)
	}
	servers := e.VODServers()
	max, err := e.vodMaxBytes(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	days, err := e.vodMoveDays(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"files": out, "libraries": libs, "servers": servers, "max_bytes": max, "move_days": days})
}

func (a api) vodSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		MaxGB    int  `json:"max_gb"`
		MoveDays *int `json:"move_days"` // absent: unchanged
	}
	if err := decode(r, &in); err != nil || in.MaxGB < 1 || in.MaxGB > vodMaxGBLimit ||
		in.MoveDays != nil && (*in.MoveDays < 0 || *in.MoveDays > vodMoveDaysLimit) {
		a.fail(w, r, errBadSetting)
		return
	}
	if err := a.e.d.setSetting(r.Context(), settingVODMaxGB, strconv.Itoa(in.MaxGB)); err != nil {
		a.fail(w, r, err)
		return
	}
	if in.MoveDays != nil {
		if err := a.e.d.setSetting(r.Context(), settingVODMoveDays, strconv.Itoa(*in.MoveDays)); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	days, err := a.e.vodMoveDays(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"max_bytes": int64(in.MaxGB) << 30, "move_days": days})
}

// vodMove asks for a new home for a ready file: the server given (it must
// be able to take it: connected, a library that takes copies, room for
// the file), or one the panel picks (vod_move.go); the next tick starts it.
func (a api) vodMove(w http.ResponseWriter, r *http.Request) {
	id, err := vodID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in struct {
		ServerID uint32 `json:"server_id"`
	}
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	f, err := a.e.d.vodFile(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if f.State != vodReady || f.FileID == nil {
		a.fail(w, r, errCancelled)
		return
	}
	srv := a.e.vodServers(time.Now())
	if in.ServerID != 0 {
		s, ok := srv[in.ServerID]
		if !ok || (f.Home != nil && *f.Home == in.ServerID) || !vodCanHome(s, 0) {
			a.fail(w, r, errBadVOD)
			return
		}
		if !vodCanHome(s, f.Size) {
			a.e.mu.Lock()
			name := a.e.servers[in.ServerID].Name
			a.e.mu.Unlock()
			httpx.Error(w, r, a.b, http.StatusInsufficientStorage, "error.engine_vod_no_space",
				"server", name, "free", gbText(s.st.Free), "size", gbText(f.Size))
			return
		}
	} else if _, ok := vodMoveTarget(f, srv); !ok {
		httpx.Error(w, r, a.b, http.StatusConflict, "error.engine_vod_no_new_home")
		return
	}
	v := &a.e.vod
	v.mu.Lock()
	v.init()
	v.moves[f.ID] = vodMoveReq{to: in.ServerID}
	v.mu.Unlock()
	w.WriteHeader(http.StatusAccepted)
}

func (a api) vodMoveCancel(w http.ResponseWriter, r *http.Request) {
	id, err := vodID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := a.e.d.vodFile(r.Context(), id); err != nil {
		a.fail(w, r, err)
		return
	}
	v := &a.e.vod
	v.mu.Lock()
	v.init()
	v.moves[id] = vodMoveReq{cancel: true}
	v.mu.Unlock()
	w.WriteHeader(http.StatusAccepted)
}

func sortServers(s []VODServerView) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j].ID < s[j-1].ID; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// vodTarget checks the library and the server of a new import and picks
// the home node: the server asked for (it must have a library), else by
// free space; none connected yet: it is picked when one is. With a size
// (an upload) the home must have room for it (twice, and the headroom):
// the server asked for, else any of them (#71).
func (e *Engine) vodTarget(ctx context.Context, libraryID int, serverID uint32, size int64) (vodLibrary, *uint32, error) {
	libs, err := e.d.vodLibraries(ctx)
	if err != nil {
		return vodLibrary{}, nil, err
	}
	var lib *vodLibrary
	for i := range libs {
		if libs[i].ID == libraryID {
			lib = &libs[i]
		}
	}
	if lib == nil {
		return vodLibrary{}, nil, errBadVOD
	}
	srv := e.vodServers(time.Now())
	noRoom := func(s vodSrv) error {
		e.mu.Lock()
		name := e.servers[s.id].Name
		e.mu.Unlock()
		return &vodError{http.StatusInsufficientStorage, "error.engine_vod_no_space",
			[]string{"server", name, "free", gbText(s.st.Free), "size", gbText(size)}}
	}
	if serverID != 0 {
		s, ok := srv[serverID]
		if !ok || (s.st != nil && !s.st.Library) {
			return *lib, nil, errBadVOD
		}
		if s.st != nil && s.st.LibraryGone {
			return *lib, nil, e.vodGone(serverID)
		}
		if size > 0 && s.st != nil && s.st.Capacity > 0 &&
			s.st.Free-2*size < int64(float64(s.st.Capacity)*place.Headroom) {
			return *lib, nil, noRoom(s)
		}
		return *lib, &serverID, nil
	}
	if home, err := e.vodPlaceHome(srv, size); err == nil {
		return *lib, &home, nil
	}
	if size > 0 { // homes there, none with room: the one with the most says so
		var best *vodSrv
		for _, s := range srv {
			if s.usable && s.st.Library && !s.st.LibraryGone && (best == nil || s.st.Free > best.st.Free) {
				best = &s
			}
		}
		if best != nil {
			return *lib, nil, noRoom(*best)
		}
	}
	return *lib, nil, nil
}

// vodGone refuses an import to, or a delete from, a library whose disk is away.
func (e *Engine) vodGone(server uint32) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return &vodError{http.StatusConflict, "error.engine_vod_library_gone", []string{"server", e.servers[server].Name}}
}

func (a api) vodImport(w http.ResponseWriter, r *http.Request) {
	var in struct {
		LibraryID int    `json:"library_id"`
		ServerID  uint32 `json:"server_id"`
		URL       string `json:"url"`
		Path      string `json:"path"`
		Replace   int64  `json:"replace"` // the file whose title it takes over (the library is that file's)
	}
	var err error
	if err = decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	in.URL, in.Path = strings.TrimSpace(in.URL), strings.TrimSpace(in.Path)
	f := VODFile{State: vodQueued}
	switch {
	case in.URL != "" && in.Path == "":
		u, err := url.Parse(in.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(in.URL) > 2000 {
			a.fail(w, r, errBadVOD)
			return
		}
		f.Source, f.SourceRef, f.Name = "url", in.URL, path.Base(u.Path)
	case in.Path != "" && in.URL == "":
		if !strings.HasPrefix(in.Path, "/") || len(in.Path) > 1000 || path.Clean(in.Path) != in.Path {
			a.fail(w, r, errBadVOD)
			return
		}
		f.Source, f.SourceRef, f.Name = "path", in.Path, path.Base(in.Path)
	default:
		a.fail(w, r, errBadVOD)
		return
	}
	if f.Replaces, in.LibraryID, err = a.e.vodReplaceTarget(r.Context(), in.Replace, in.LibraryID); err != nil {
		a.vodFail(w, r, err)
		return
	}
	lib, home, err := a.e.vodTarget(r.Context(), in.LibraryID, in.ServerID, 0)
	if err != nil {
		a.vodFail(w, r, err)
		return
	}
	f.Kind, f.LibraryID, f.Home = lib.Kind, &lib.ID, home
	out, err := a.e.d.addVOD(r.Context(), f)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, out)
}

// vodUpload takes a file as the request body; the home node fetches it from
// the link port (vodplay.go) and the panel's copy goes once it is imported.
// Before a byte is taken (#71): the size limit, room on the panel for its
// copy and room on the home server; the limit holds also while it comes.
func (a api) vodUpload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	libID, _ := strconv.Atoi(q.Get("library_id"))
	srvID, _ := strconv.ParseUint(q.Get("server_id"), 10, 32)
	replace, _ := strconv.ParseInt(q.Get("replace"), 10, 64)
	name := strings.TrimSpace(path.Base(strings.ReplaceAll(q.Get("name"), "\\", "/")))
	if name == "" || name == "." || name == "/" || len(name) > 200 {
		a.fail(w, r, errBadVOD)
		return
	}
	max, err := a.e.vodMaxBytes(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	size := r.ContentLength
	if size > max {
		a.vodFail(w, r, &vodError{http.StatusRequestEntityTooLarge, "error.engine_vod_too_big", []string{"size", gbText(size), "limit", gbText(max)}})
		return
	}
	dir := filepath.Dir(a.e.vodUploadPath(0))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		a.fail(w, r, err)
		return
	}
	if u, err := vodDiskUsage(dir); err == nil && size > 0 && int64(u.Free) < size+vodPanelReserve {
		a.vodFail(w, r, &vodError{http.StatusInsufficientStorage, "error.engine_vod_panel_space", []string{"free", gbText(int64(u.Free)), "size", gbText(size)}})
		return
	}
	replaces, libID, err := a.e.vodReplaceTarget(r.Context(), replace, libID)
	if err != nil {
		a.vodFail(w, r, err)
		return
	}
	lib, home, err := a.e.vodTarget(r.Context(), libID, uint32(srvID), max64(size, 0))
	if err != nil {
		a.vodFail(w, r, err)
		return
	}
	// the row first (its id names the file), queued only once the file is here
	f, err := a.e.d.addVOD(r.Context(), VODFile{Kind: lib.Kind, LibraryID: &lib.ID, Source: "upload", SourceRef: name, Name: name,
		Home: home, State: vodQueued, Stage: "uploading", Replaces: replaces})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	v := &a.e.vod
	v.mu.Lock()
	v.init()
	v.uploading[f.ID] = true
	v.mu.Unlock()
	defer func() {
		v.mu.Lock()
		delete(v.uploading, f.ID)
		v.mu.Unlock()
	}()
	p := a.e.vodUploadPath(f.ID)
	var n int64
	out, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640)
	if err == nil {
		n, err = io.Copy(out, http.MaxBytesReader(w, r.Body, max))
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}
	if err == nil && n == 0 {
		err = errBadVOD
	}
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		err = &vodError{http.StatusRequestEntityTooLarge, "error.engine_vod_too_big", []string{"size", gbText(n), "limit", gbText(max)}}
	}
	if err != nil {
		os.Remove(p)
		_ = a.e.d.deleteVOD(context.WithoutCancel(r.Context()), f.ID)
		a.vodFail(w, r, err)
		return
	}
	f.Stage, f.Size = "", n
	if err := a.e.d.saveVOD(r.Context(), f); err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, f)
}

// vodPanelReserve stays free on the panel's disk beside an upload.
const vodPanelReserve = 2 << 30

var vodDiskUsage = record.DiskUsage

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func vodID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errNotFound
	}
	return id, nil
}

func (a api) vodRetry(w http.ResponseWriter, r *http.Request) {
	id, err := vodID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.e.RetryVOD(r.Context(), id); err != nil {
		a.vodFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RetryVOD imports a failed VOD file again (the admin's Retry).
func (e *Engine) RetryVOD(ctx context.Context, id int64) error {
	f, err := e.d.vodFile(ctx, id)
	if err != nil {
		return err
	}
	if f.State != vodFailed {
		return errCancelled
	}
	if f.Source == "upload" && f.FileID == nil { // the home node fetches it from the panel: it must be here
		if _, err := os.Stat(e.vodUploadPath(f.ID)); err != nil {
			return errVODUploadAgain
		}
	}
	f.State, f.Stage, f.Error = vodQueued, "", ""
	if err := e.d.saveVOD(ctx, f); err != nil {
		return err
	}
	e.vod.mu.Lock()
	e.vod.init()
	e.vod.retryAt[f.ID] = time.Now()
	delete(e.vod.retryPending, f.ID)
	e.vod.mu.Unlock()
	// a request the server knows is retried there; one it does not know goes
	// again (vodFollow); a server away gets the Retry when it is back
	if f.Home != nil && !e.vodSend(*f.Home, []uplink.VODImport{{Ref: f.ref(), Retry: true}}, time.Now(), true) {
		e.vod.mu.Lock()
		e.vod.retryPending[f.ID] = time.Now()
		e.vod.mu.Unlock()
	}
	return nil
}

func (a api) vodDelete(w http.ResponseWriter, r *http.Request) {
	id, err := vodID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	ctx := r.Context()
	f, err := a.e.d.vodFile(ctx, id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	// the right for movies and series covers their files, not the imports on the way
	if p := adminauth.PrincipalFrom(ctx); p != nil && f.State != vodReady && !p.Writes("servers") {
		httpx.Error(w, r, a.b, http.StatusForbidden, "error.insufficient_role")
		return
	}
	if f.State == vodReady && f.Home != nil {
		if s := a.e.vodServers(time.Now())[*f.Home]; s.st != nil && s.st.LibraryGone {
			a.vodFail(w, r, a.e.vodGone(*f.Home)) // the file would stay on its disk
			return
		}
	}
	if err := a.e.d.dropVODTitle(ctx, f); err != nil {
		a.fail(w, r, err)
		return
	}
	os.Remove(a.e.vodUploadPath(f.ID))
	f.State, f.Stage, f.ItemID, f.EpisodeID = vodDeleting, "", nil, nil
	if err := a.e.d.saveVOD(ctx, f); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
