package admin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/xuiimport"
)

// XUI importer (beta): migrating an XUI.one panel from its database backup.
//
//	POST   /api/admin/import/xui/upload       multipart "file" (.sql / .sql.gz, at most xuiMaxUpload) → {id, name, size}
//	POST   /api/admin/import/jobs/xui-analyze {id}  → 202 {id}; the job's result is the analysis
//	POST   /api/admin/import/jobs/xui-import  {id, name, dry_run, servers, start, only, ids, parts, vod_mode} → 202 {id}; the result counts what was (or would be) written
//	DELETE /api/admin/import/xui/{id}         removes an uploaded backup
//	GET    /api/admin/import/xui/runs         the latest import runs (counts) → [run]
//	GET    /api/admin/import/xui/runs/{id}    one run with its report's items
//
// A backup holds the lines' passwords in plain text, the resellers' password
// hashes and the provider logins: admins and owners only, the file is kept
// 0600 under DataDir/xui-imports with a random name, never logged, and
// removed after xuiKeep (or by DELETE). It is parsed, never executed.

const (
	xuiMaxUpload = int64(4) << 30
	xuiKeep      = 24 * time.Hour
	xuiExt       = ".dump"
)

func (h *Handler) registerXUI(mux *http.ServeMux) {
	admin := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", f) }
	mux.HandleFunc("POST /api/admin/import/xui/upload", admin(h.xuiUpload))
	mux.HandleFunc("POST /api/admin/import/jobs/xui-analyze", admin(h.importJob(h.xuiAnalyze)))
	mux.HandleFunc("POST /api/admin/import/jobs/xui-import", admin(h.importJob(h.xuiImport)))
	mux.HandleFunc("DELETE /api/admin/import/xui/{id}", admin(h.xuiDelete))
	mux.HandleFunc("GET /api/admin/import/xui/runs", admin(h.xuiRuns))
	mux.HandleFunc("GET /api/admin/import/xui/runs/{id}", admin(h.xuiRun))
}

// xuiRuns: the latest import runs, newest first (their reports to download).
func (h *Handler) xuiRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := h.st.XUIImportRuns(r.Context(), 50)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, runs)
}

func (h *Handler) xuiRun(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	run, err := h.st.XUIImportRun(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, run)
}

func (h *Handler) xuiDir() string { return filepath.Join(h.cfg.DataDir, "xui-imports") }

// xuiPath is the file of an uploaded backup ("" for an id that is not one of ours).
func (h *Handler) xuiPath(id string) string {
	if _, err := hex.DecodeString(id); err != nil || len(id) != 32 {
		return ""
	}
	return filepath.Join(h.xuiDir(), id+xuiExt)
}

// RunXUISweep removes uploaded XUI backups older than xuiKeep, at start and
// every 15 minutes: they hold the lines' passwords and must not outlive their day.
func (h *Handler) RunXUISweep(ctx context.Context) {
	t := time.NewTicker(15 * time.Minute)
	defer t.Stop()
	for {
		h.xuiSweep()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// xuiSweep removes backups older than xuiKeep.
func (h *Handler) xuiSweep() {
	old, err := os.ReadDir(h.xuiDir())
	if err != nil {
		return
	}
	for _, e := range old {
		if info, err := e.Info(); err == nil && !e.IsDir() && time.Since(info.ModTime()) > xuiKeep {
			_ = os.Remove(filepath.Join(h.xuiDir(), e.Name()))
		}
	}
}

func (h *Handler) xuiUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, xuiMaxUpload+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		h.badRequest(w, r, "multipart form with a \"file\" expected")
		return
	}
	var part *multipart.Part
	for {
		p, err := mr.NextPart()
		if err != nil {
			h.badRequest(w, r, "multipart field \"file\" is required")
			return
		}
		if p.FormName() == "file" {
			part = p
			break
		}
		_ = p.Close()
	}
	defer part.Close()
	dir := h.xuiDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		h.fail(w, r, err)
		return
	}
	h.xuiSweep()
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		h.fail(w, r, err)
		return
	}
	id := hex.EncodeToString(raw[:])
	dst, err := os.OpenFile(h.xuiPath(id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	n, err := io.Copy(dst, io.LimitReader(part, xuiMaxUpload+1))
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil || n == 0 || n > xuiMaxUpload {
		_ = os.Remove(dst.Name())
		var tooBig *http.MaxBytesError
		if n > xuiMaxUpload || errors.As(err, &tooBig) {
			h.badRequest(w, r, fmt.Sprintf("the file is larger than %d GB", xuiMaxUpload>>30))
			return
		}
		h.badRequest(w, r, "the upload was empty or did not finish – nothing was kept")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"id": id, "name": xuiFileName(part.FileName()), "size": n})
}

// xuiFileName: the uploaded file's base name, for display only.
func xuiFileName(s string) string {
	s = filepath.Base(strings.ReplaceAll(s, "\\", "/"))
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

type xuiRequest struct {
	ID string `json:"id"`
}

// xuiLoad opens and reads an uploaded backup; the error is for the operator.
func (h *Handler) xuiLoad(id string) (*xuiimport.Panel, int64, error) {
	path := h.xuiPath(id)
	if path == "" {
		return nil, 0, errors.New("unknown backup – upload it again")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, errors.New("the uploaded backup is gone (kept 24 hours) – upload it again")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || time.Since(info.ModTime()) > xuiKeep { // the sweep has not come round yet
		_ = os.Remove(path)
		return nil, 0, errors.New("the uploaded backup is gone (kept 24 hours) – upload it again")
	}
	p, err := xuiimport.Load(f)
	if err != nil {
		switch {
		case errors.Is(err, xuiimport.ErrNotDump):
			err = errors.New("not a MySQL / MariaDB backup (the .sql file XUI writes to /home/xui/backups, or a mysqldump of the xui database)")
		case errors.Is(err, xuiimport.ErrXtreamUI), errors.Is(err, xuiimport.ErrUnknownSchema), errors.Is(err, xuiimport.ErrTooLarge):
		default:
			err = fmt.Errorf("the backup could not be read: %v", err)
		}
		return nil, 0, err
	}
	return p, info.Size(), nil
}

func (h *Handler) xuiAnalyze(w http.ResponseWriter, r *http.Request) {
	var in xuiRequest
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, "invalid JSON body")
		return
	}
	importPhase(r.Context(), phaseRead)
	p, size, err := h.xuiLoad(in.ID)
	if err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	a := xuiimport.Analyze(p, time.Now().Unix())
	httpx.JSON(w, http.StatusOK, struct {
		xuiimport.Analysis
		Size int64 `json:"size"`
	}{a, size})
}

func (h *Handler) xuiDelete(w http.ResponseWriter, r *http.Request) {
	path := h.xuiPath(r.PathValue("id"))
	if path == "" {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type xuiImportRequest struct {
	ID     string `json:"id"`
	Name   string `json:"name"`    // the uploaded file's name, for the import's record
	DryRun bool   `json:"dry_run"` // write, then roll back: what an import would do
	// Servers: XUI server id → a server id, from before the 2.0 engine
	// servers (#132): taken as engine_servers for an XUI server that has no
	// mapping there when it names an enrolled stream server, else dropped.
	Servers map[string]int `json:"servers"`
	// EngineServers: XUI server id → 2.0 stream server (engine_servers.id; 0 or missing: none).
	EngineServers map[string]int `json:"engine_servers"`
	Only          string         `json:"only"` // "" all channels, always_on / on_demand: only those started so in XUI
	// AlwaysOn: the mode of the channels always on in XUI, live (also "") or on_demand.
	AlwaysOn string `json:"always_on"`
	IDs      string `json:"ids"` // keep_free (""), keep_all, new
	// Parts: live, movies, series, packages, resellers, lines (empty: all).
	Parts   []string `json:"parts"`
	VODMode string   `json:"vod_mode"` // new movie and series libraries: direct (""), relay
}

// xuiImport writes the catalog of a backup (categories, providers, EPG
// sources, live channels, movies, series, bouquets), or tries it in a dry run.
func (h *Handler) xuiImport(w http.ResponseWriter, r *http.Request) {
	var in xuiImportRequest
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, "invalid JSON body")
		return
	}
	servers := make(map[int]int, len(in.Servers))
	for k, v := range in.Servers {
		id, err := strconv.Atoi(k)
		if err != nil || v < 0 {
			h.badRequest(w, r, "servers: XUI server id → stream server id")
			return
		}
		servers[id] = v
	}
	engine := make(map[int]int, len(in.EngineServers))
	for k, v := range in.EngineServers {
		id, err := strconv.Atoi(k)
		if err != nil || v < 0 {
			h.badRequest(w, r, "engine_servers: XUI server id → stream server id (0 = none)")
			return
		}
		engine[id] = v
	}
	if len(servers) > 0 {
		enrolled, err := h.st.EnrolledStreamServers(r.Context())
		if err != nil {
			h.fail(w, r, err)
			return
		}
		for x, v := range servers {
			if _, set := engine[x]; !set && enrolled[v] {
				engine[x] = v
			}
		}
	}
	modes := map[string]bool{"": true, xuiimport.StartOnDemand: true, xuiimport.StartAlwaysOn: true}
	if !modes[in.Only] {
		h.badRequest(w, r, "only: on_demand, always_on or empty")
		return
	}
	if in.AlwaysOn != "" && in.AlwaysOn != store.RunLive && in.AlwaysOn != store.RunOnDemand {
		h.badRequest(w, r, "always_on: live or on_demand")
		return
	}
	if in.IDs == "" {
		in.IDs = store.XUIIDsKeepFree
	}
	if in.IDs != store.XUIIDsKeepFree && in.IDs != store.XUIIDsKeepAll && in.IDs != store.XUIIDsNew {
		h.badRequest(w, r, "ids: keep_free, keep_all or new")
		return
	}
	for _, x := range in.Parts {
		if !slices.Contains(xuiimport.CatalogParts, x) {
			h.badRequest(w, r, "parts: live, movies, series, packages, resellers, lines")
			return
		}
	}
	if in.VODMode != "" && in.VODMode != "direct" && in.VODMode != "relay" {
		h.badRequest(w, r, "vod_mode: direct or relay")
		return
	}
	importPhase(r.Context(), phaseRead)
	p, _, err := h.xuiLoad(in.ID)
	if err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	// live channels come with their XUI servers mapped to stream servers
	// (#188: no channel without one); a channel whose XUI servers are all
	// unmapped is reported and stays "No server" until it gets one
	if len(in.Parts) == 0 || slices.Contains(in.Parts, "live") {
		mapped := make([]int, 0, len(engine))
		for _, v := range engine {
			mapped = append(mapped, v)
		}
		if ok, err := h.liveServersOK(r.Context(), mapped); err != nil {
			h.fail(w, r, err)
			return
		} else if !ok {
			h.noServer(w, r)
			return
		}
	}
	importPhase(r.Context(), phaseStore)
	c := xuiimport.Catalog(p, xuiimport.Options{EngineServers: engine, Only: in.Only, AlwaysOnDemand: in.AlwaysOn == store.RunOnDemand, IDs: in.IDs, Parts: in.Parts, VODMode: in.VODMode, Seal: h.prov.Seal, SealPassword: h.guard.SealPassword})
	c.DryRun, c.AdminID, c.FileName = in.DryRun, adminID(r), xuiFileName(in.Name)
	// lines: created as the Lines form creates them; passwords hashed in the store, for the lines created only
	c.LineAdultMode, c.LineLang, c.HashPassword = h.set.Get().DefaultAdultMode, h.b.Default(), auth.HashPassword
	c.OpenPassword = h.guard.OpenPassword // a later run compares the lines' passwords
	c.PanelURL = h.cfg.PublicURL          // no reseller takes the panel's own domain
	res, err := h.st.ImportXUICatalog(r.Context(), c)
	var taken *store.XUIIDsTaken
	if errors.As(err, &taken) {
		h.badRequest(w, r, taken.Error()+" – nothing was imported; choose \"Keep the XUI id where it is free\" or \"New ids\" under Channel ids")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if !in.DryRun {
		// what an M3U import does after it writes: caches, guides
		h.c.FlushAccessCache(r.Context())
		if h.epg != nil {
			for _, id := range res.EPGSources {
				if src, err := h.st.EPGSourceByID(r.Context(), id); err == nil {
					go func(s store.EPGSource) { _, _, _ = h.epg.Import(context.Background(), &s) }(*src)
				}
			}
			if res.Counts["live"]["created"] > 0 {
				go h.epg.MapNew(context.Background())
			}
		}
		if res.NewTitles && h.vod != nil {
			h.vod.Wake() // metadata for the new movies and series
		}
	}
	httpx.JSON(w, http.StatusOK, res)
}
