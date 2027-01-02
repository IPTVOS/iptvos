package streamlink

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// callCode runs an admin API request and returns the status with the
// error's key.
func (r *rig) callCode(method, path string, in any) (int, string) {
	var body bytes.Buffer
	if in != nil {
		_ = json.NewEncoder(&body).Encode(in)
	}
	w := httptest.NewRecorder()
	r.api.ServeHTTP(w, httptest.NewRequest(method, path, &body))
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &e)
	return w.Code, e.Error.Code
}

type watchListView struct {
	Folders []watchFolderView `json:"folders"`
	Servers []watchServerView `json:"servers"`
}

func (r *rig) watchList() watchListView {
	r.t.Helper()
	var out watchListView
	if c := r.call("GET", "/api/admin/vod/watch-folders", nil, &out); c != http.StatusOK {
		r.t.Fatalf("watch folders: %d", c)
	}
	return out
}

// watchRow is the folder of the panel with this id (id 0: the config's
// folder with this path).
func (r *rig) watchRow(id int64, path string) watchFolderView {
	for _, f := range r.watchList().Folders {
		if id != 0 && f.ID == id || id == 0 && f.Config && f.Path == path {
			return f
		}
	}
	return watchFolderView{}
}

// TestWatchFoldersPanel: the panel manages the Watch Folders of a stream
// server beside the ones of its config: a pick list below the allowed
// roots, paths the panel and the server refuse, a dry run that names what
// the scan then imports and under which title, the folder's library,
// category, bouquets and language on the new title, switching off, and
// removing a folder without losing a file or a title.
func TestWatchFoldersPanel(t *testing.T) {
	r := newRig(t)
	pool := r.st.Pool()
	for _, q := range []string{`DELETE FROM engine_vod_files`, `DELETE FROM engine_watch_folders`} {
		if _, err := pool.Exec(r.ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	tag := time.Now().UnixNano() % 1e9
	var first, lib, shows, cat, showCat, second, bouquet int
	for _, q := range []struct {
		sql string
		id  *int
	}{
		// the first movie library: where files of the config's folders go
		{fmt.Sprintf(`INSERT INTO vod_libraries (name, kind, source, sort_order) VALUES ('WF first %d', 'movie', 'remote',
			(SELECT coalesce(min(sort_order), 0) - 1 FROM vod_libraries)) RETURNING id`, tag), &first},
		{fmt.Sprintf(`INSERT INTO vod_libraries (name, kind, source, sort_order) VALUES ('WF kids %d', 'movie', 'remote', 9000) RETURNING id`, tag), &lib},
		{fmt.Sprintf(`INSERT INTO vod_libraries (name, kind, source, sort_order) VALUES ('WF shows %d', 'series', 'remote', 9001) RETURNING id`, tag), &shows},
		{fmt.Sprintf(`INSERT INTO categories (name, category_type) VALUES ('WF kids %d', 'vod') RETURNING id`, tag), &cat},
		{fmt.Sprintf(`INSERT INTO categories (name, category_type) VALUES ('WF shows %d', 'series') RETURNING id`, tag), &showCat},
		{fmt.Sprintf(`INSERT INTO categories (name, category_type) VALUES ('WF family %d', 'vod') RETURNING id`, tag), &second},
		{fmt.Sprintf(`INSERT INTO bouquets (name) VALUES ('WF bouquet %d') RETURNING id`, tag), &bouquet},
	} {
		if err := pool.QueryRow(r.ctx, q.sql).Scan(q.id); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = pool.Exec(ctx, `DELETE FROM engine_vod_files`)
		_, _ = pool.Exec(ctx, `DELETE FROM engine_watch_folders`)
		_, _ = pool.Exec(ctx, `DELETE FROM vod_libraries WHERE id = ANY($1)`, []int32{int32(first), int32(lib), int32(shows)})
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE id = ANY($1)`, []int32{int32(cat), int32(showCat)})
		_, _ = pool.Exec(ctx, `DELETE FROM bouquets WHERE id = $1`, bouquet)
	})

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	media, conf, outside := filepath.Join(dir, "media"), filepath.Join(dir, "conf"), filepath.Join(dir, "outside")
	kids := filepath.Join(media, "kids")
	for _, d := range []string{kids, filepath.Join(media, "series"), conf, outside} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(media, "escape")); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	close(gate)
	home := r.addVODServer("watch home", vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"),
		Media: fakeMedia{gate: gate}, WatchFolders: []ingest.Folder{{Path: conf, Kind: ingest.KindMovie}}, WatchRoots: []string{media},
		WatchInterval: "100ms", VariantPrebuild: -1})

	// what the card shows first: the server with its roots, the config's folder
	var sv watchServerView
	waitUntil(t, "the server reports where folders may be", 10*time.Second, func() bool {
		for _, s := range r.watchList().Servers {
			if s.ID == home.id {
				sv = s
			}
		}
		return sv.State == watchOK && len(sv.Roots) == 1 && r.watchRow(0, conf).Config
	})
	if sv.Roots[0] != media {
		t.Fatalf("server: %+v", sv)
	}
	if c := r.watchRow(0, conf); !c.Config || c.ID != 0 || c.Agent >= 0 || c.State != "watching" {
		t.Fatalf("the config's folder: %+v", c)
	}

	// the pick list: the roots, then the directories below one; nothing else
	var dirs struct {
		Path  string   `json:"path"`
		Dirs  []string `json:"dirs"`
		Error string   `json:"error"`
	}
	q := func(p string) string {
		return fmt.Sprintf("/api/admin/vod/watch-folders/dirs?server_id=%d&path=%s", home.id, url.QueryEscape(p))
	}
	if c := r.call("GET", q(""), nil, &dirs); c != http.StatusOK || len(dirs.Dirs) != 1 || dirs.Dirs[0] != media {
		t.Fatalf("roots: %d %+v", c, dirs)
	}
	if c := r.call("GET", q(media), nil, &dirs); c != http.StatusOK || fmt.Sprint(dirs.Dirs) != "[kids series]" || dirs.Error != "" {
		t.Fatalf("below the root: %d %+v (a link is not listed)", c, dirs)
	}
	for p, want := range map[string]string{outside: uplink.VODWatchErrOutside, filepath.Join(media, "escape"): uplink.VODWatchErrOutside,
		"/usr": uplink.VODWatchErrOutside, "/nothing/there": uplink.VODWatchErrOutside, filepath.Join(dir, "lib"): uplink.VODWatchErrOutside,
		filepath.Join(dir, "none"): uplink.VODWatchErrOutside} { // outside the roots: one answer, whatever is there
		if c := r.call("GET", q(p), nil, &dirs); c != http.StatusOK || dirs.Error != want || len(dirs.Dirs) != 0 {
			t.Fatalf("%s: %d %+v, want %s", p, c, dirs, want)
		}
	}
	if c, key := r.callCode("GET", q(media+"/../outside"), nil); c != http.StatusBadRequest || key != "error.watch_path" {
		t.Fatalf("dot dot: %d %s", c, key)
	}
	// several pick lists at once: each request gets its own answer
	paths := []string{"", media, kids, outside, media, ""}
	answers := make([]string, len(paths))
	var wg sync.WaitGroup
	for i, p := range paths {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var d struct {
				Path  string   `json:"path"`
				Dirs  []string `json:"dirs"`
				Error string   `json:"error"`
			}
			w := httptest.NewRecorder()
			r.api.ServeHTTP(w, httptest.NewRequest("GET", q(p), nil))
			_ = json.Unmarshal(w.Body.Bytes(), &d)
			answers[i] = fmt.Sprint(w.Code, d.Path, d.Dirs, d.Error)
		}()
	}
	wg.Wait()
	for i, want := range []string{fmt.Sprint(200, "", []string{media}, ""), fmt.Sprint(200, media, []string{"kids", "series"}, ""),
		fmt.Sprint(200, kids, []string{}, ""), fmt.Sprint(200, outside, []string{}, uplink.VODWatchErrOutside),
		fmt.Sprint(200, media, []string{"kids", "series"}, ""), fmt.Sprint(200, "", []string{media}, "")} {
		if answers[i] != want {
			t.Fatalf("pick list %d of several at once (%q): %s, want %s", i, paths[i], answers[i], want)
		}
	}

	// what the panel refuses itself
	folder := func(path string, more map[string]any) map[string]any {
		m := map[string]any{"server_id": home.id, "path": path, "kind": "movie", "library_id": lib}
		for k, v := range more {
			m[k] = v
		}
		return m
	}
	for name, c := range map[string]struct {
		in     map[string]any
		status int
		key    string
	}{
		"outside the roots":            {folder(outside, nil), 400, "error.watch_outside"},
		"dot dot":                      {folder(media+"/../outside", nil), 400, "error.watch_path"},
		"not absolute":                 {folder("media/kids", nil), 400, "error.watch_path"},
		"in the config's folder":       {folder(conf+"/sub", nil), 400, "error.watch_outside"},
		"a library of the other kind":  {folder(kids, map[string]any{"library_id": shows}), 400, "error.watch_library"},
		"no library":                   {folder(kids, map[string]any{"library_id": nil}), 400, "error.watch_library"},
		"a category of the other kind": {folder(kids, map[string]any{"category_id": showCat}), 400, "error.watch_category"},
		"bouquets without a category":  {folder(kids, map[string]any{"bouquet_ids": []int{bouquet}}), 400, "error.watch_category"},
		"an unknown language":          {folder(kids, map[string]any{"language": "xx-XX"}), 400, "error.bad_request"},
		"an unknown server":            {folder(kids, map[string]any{"server_id": 999999}), 400, "error.bad_request"},
	} {
		if status, key := r.callCode("POST", "/api/admin/vod/watch-folders", c.in); status != c.status || key != c.key {
			t.Errorf("%s: %d %s, want %d %s", name, status, key, c.status, c.key)
		}
	}

	// a path the panel's check lets through and the server refuses: a link
	// out of the root. The server does not scan it and says why.
	var esc WatchFolder
	if c := r.call("POST", "/api/admin/vod/watch-folders", folder(filepath.Join(media, "escape"), nil), &esc); c != http.StatusCreated {
		t.Fatalf("add: %d", c)
	}
	os.WriteFile(filepath.Join(outside, "Secret Film (2001).mkv"), filmBytes(3), 0o640)
	waitUntil(t, "the server refuses the link out of the root", 10*time.Second, func() bool {
		f := r.watchRow(esc.ID, "")
		return f.State == "refused" && f.Refused == uplink.VODWatchErrOutside && f.Agent == 0
	})
	if c, _ := r.callCode("POST", "/api/admin/vod/watch-folders/scan", map[string]any{"server_id": home.id, "folder": esc.ID}); c != http.StatusNotFound {
		t.Fatalf("a scan of a refused folder: %d", c)
	}

	// the folder: library, category, bouquets, language
	var wf WatchFolder
	if c := r.call("POST", "/api/admin/vod/watch-folders", folder(kids, map[string]any{"category_ids": []int{cat, second, cat}, "bouquet_ids": []int{bouquet},
		"language": "de-DE"}), &wf); c != http.StatusCreated || !wf.Enabled || wf.CategoryID == nil || *wf.CategoryID != cat || !slices.Equal(wf.CategoryIDs, []int{cat, second}) {
		t.Fatalf("add: %d %+v", c, wf)
	}
	if c, key := r.callCode("POST", "/api/admin/vod/watch-folders", folder(kids, nil)); c != http.StatusConflict || key != "error.watch_overlap" {
		t.Fatalf("the same folder twice: %d %s", c, key)
	}
	if c, key := r.callCode("POST", "/api/admin/vod/watch-folders", folder(media, nil)); c != http.StatusConflict || key != "error.watch_overlap" {
		t.Fatalf("a folder above another: %d %s", c, key)
	}
	var row watchFolderView
	waitUntil(t, "the server watches the folder", 10*time.Second, func() bool {
		row = r.watchRow(wf.ID, "")
		return row.State == "watching" && row.Agent == wf.ID && row.Last != nil
	})

	// a dry run: what would come in and under which title; nothing does
	film := filepath.Join(kids, "Kids.Film.2019.1080p.mkv")
	os.WriteFile(film, filmBytes(5), 0o640)
	os.WriteFile(filepath.Join(kids, "notes.pdf"), []byte("x"), 0o640)
	scan := func(folder int64, dry bool) string {
		var out struct {
			Ref string `json:"ref"`
		}
		if c := r.call("POST", "/api/admin/vod/watch-folders/scan", map[string]any{"server_id": home.id, "folder": folder, "dry": dry}, &out); c != http.StatusAccepted || out.Ref == "" {
			t.Fatalf("scan: %d %+v", c, out)
		}
		return out.Ref
	}
	// (a periodic scan, every 100 ms here, may have taken the file before
	// the dry run looks on a slow machine: then it is known, not new;
	// ingest's TestWatchDryRun compares the two without a clock)
	ref := scan(wf.ID, true)
	var dry *watchResultView
	waitUntil(t, "the dry run's result", 10*time.Second, func() bool {
		dry = r.watchRow(wf.ID, "").Dry
		return dry != nil && dry.Ref == ref
	})
	if dry.Error != "" || dry.Found != 1 || dry.New+dry.Known != 1 || dry.Skipped[uplink.VODWatchSkipUnknown] != 1 {
		t.Fatalf("dry run: %+v", dry)
	}
	if dry.New == 1 && (len(dry.Files) != 2 || dry.Files[0].Name != "Kids.Film.2019.1080p.mkv" || dry.Files[0].Title != "Kids Film (2019)") {
		t.Fatalf("dry run files: %+v", dry.Files)
	}

	// the scan: the file is a title of the folder's library, with its
	// language, in its category, and the category is in the bouquet
	scan(wf.ID, false)
	var got vodFileView
	waitUntil(t, "the file a title of the folder's library", 15*time.Second, func() bool {
		for _, f := range r.vodFiles() {
			if f.Name == "Kids.Film.2019.1080p.mkv" {
				got = f
			}
		}
		return got.State == vodReady && got.ItemID != nil
	})
	if got.LibraryID == nil || *got.LibraryID != lib || got.Source != "watch" || got.WatchFolder == nil || *got.WatchFolder != wf.ID {
		t.Fatalf("the file: %+v", got.VODFile)
	}
	var title, lang string
	var year, inCat, inBouquet int
	if err := pool.QueryRow(r.ctx, `SELECT i.title, coalesce(i.year, 0), i.language,
		(SELECT count(*) FROM vod_item_categories ic WHERE ic.item_id = i.id AND ic.category_id = $2),
		(SELECT count(*) FROM bouquet_categories bc WHERE bc.category_id = $2 AND bc.bouquet_id = $3)
		FROM vod_items i WHERE i.id = $1`, *got.ItemID, cat, bouquet).Scan(&title, &year, &lang, &inCat, &inBouquet); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%s (%d)", title, year) != "Kids Film (2019)" || lang != "de-DE" || inCat != 1 || inBouquet != 1 {
		t.Fatalf("the title: %q %d language %q, in the category %d, the category in the bouquet %d", title, year, lang, inCat, inBouquet)
	}
	// both categories, the first one the main one, both in the bouquet
	var main, others, inBouquets int
	if err := pool.QueryRow(r.ctx, `SELECT (SELECT category_id FROM vod_item_categories WHERE item_id = $1 AND main),
		(SELECT count(*) FROM vod_item_categories WHERE item_id = $1 AND NOT main AND category_id = $2),
		(SELECT count(*) FROM bouquet_categories WHERE category_id = $2 AND bouquet_id = $3)`, *got.ItemID, second, bouquet).Scan(&main, &others, &inBouquets); err != nil {
		t.Fatal(err)
	}
	if main != cat || others != 1 || inBouquets != 1 {
		t.Fatalf("the categories: main %d (want %d), in the second %d, the second in the bouquet %d", main, cat, others, inBouquets)
	}
	if last := r.watchRow(wf.ID, "").Last; last == nil || last.Error != "" || last.Found != 1 {
		t.Fatalf("last result: %+v", last)
	}

	// a file of the config's folder goes where it always went: the first library
	os.WriteFile(filepath.Join(conf, "Config Film (2018).mkv"), filmBytes(7), 0o640)
	waitUntil(t, "the config folder's file a title of the first library", 15*time.Second, func() bool {
		for _, f := range r.vodFiles() {
			if f.Name == "Config Film (2018).mkv" {
				return f.State == vodReady && f.ItemID != nil && f.LibraryID != nil && *f.LibraryID == first && f.WatchFolder == nil
			}
		}
		return false
	})
	// nothing behind the link was taken
	for _, f := range r.vodFiles() {
		if f.Name == "Secret Film (2001).mkv" {
			t.Fatalf("a file outside the roots was imported: %+v", f.VODFile)
		}
	}

	// taken over: the panel's folder with the config's path replaces it
	var over WatchFolder
	if c := r.call("POST", "/api/admin/vod/watch-folders", map[string]any{"server_id": home.id, "path": conf, "kind": "movie", "library_id": lib}, &over); c != http.StatusCreated {
		t.Fatalf("take over: %d", c)
	}
	waitUntil(t, "the config's folder is the panel's now", 10*time.Second, func() bool {
		return r.watchRow(over.ID, "").State == "watching" && r.watchRow(0, conf).Path == ""
	})
	os.WriteFile(filepath.Join(conf, "Taken Film (2017).mkv"), filmBytes(9), 0o640)
	waitUntil(t, "a file of the folder taken over goes to its library", 15*time.Second, func() bool {
		for _, f := range r.vodFiles() {
			if f.Name == "Taken Film (2017).mkv" {
				return f.State == vodReady && f.LibraryID != nil && *f.LibraryID == lib
			}
		}
		return false
	})

	// switched off: nothing comes in; the defaults can still be changed
	off := false
	if c := r.call("PUT", fmt.Sprintf("/api/admin/vod/watch-folders/%d", wf.ID), map[string]any{"enabled": off}, nil); c != http.StatusOK {
		t.Fatalf("switch off: %d", c)
	}
	waitUntil(t, "the folder is off", 10*time.Second, func() bool { return r.watchRow(wf.ID, "").State == "off" })
	os.WriteFile(filepath.Join(kids, "Later Film (2020).mkv"), filmBytes(11), 0o640)
	time.Sleep(600 * time.Millisecond) // several scans
	for _, f := range r.vodFiles() {
		if f.Name == "Later Film (2020).mkv" {
			t.Fatalf("a folder that is off took a file: %+v", f.VODFile)
		}
	}
	// a change says which state of the folder it was made from: the dialog
	// that was open while someone else switched the folder off is told so
	if c, key := r.callCode("PUT", fmt.Sprintf("/api/admin/vod/watch-folders/%d", wf.ID),
		map[string]any{"library_id": lib, "language": "es-ES", "updated_at": wf.UpdatedAt}); c != http.StatusConflict || key != "error.watch_changed" {
		t.Fatalf("a change made from an old state: %d %s", c, key)
	}
	if now := r.watchRow(wf.ID, ""); now.Language != "de-DE" || now.Enabled || !now.UpdatedAt.After(wf.UpdatedAt) {
		t.Fatalf("the refused change changed the folder: %+v", now.WatchFolder)
	}
	stamp := r.watchRow(wf.ID, "").UpdatedAt
	if c := r.call("PUT", fmt.Sprintf("/api/admin/vod/watch-folders/%d", wf.ID),
		map[string]any{"library_id": lib, "language": "en-US", "updated_at": stamp}, &wf); c != http.StatusOK ||
		wf.CategoryID != nil || len(wf.BouquetIDs) != 0 || wf.Language != "en-US" || wf.Enabled || !wf.UpdatedAt.After(stamp) {
		t.Fatalf("change: %d %+v", c, wf)
	}

	// removed: the folder is gone from the panel and the server's list; its
	// files, the library's file and the title stay
	if c := r.call("DELETE", fmt.Sprintf("/api/admin/vod/watch-folders/%d", wf.ID), nil, nil); c != http.StatusNoContent {
		t.Fatalf("remove: %d", c)
	}
	waitUntil(t, "the server forgot the folder", 10*time.Second, func() bool {
		for _, f := range home.a.VOD().Watch().State().Folders {
			if f.ID == wf.ID {
				return false
			}
		}
		return r.watchRow(wf.ID, "").ID == 0
	})
	if _, err := os.Stat(film); err != nil {
		t.Fatalf("the source file: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	after := r.vodFile(got.ID)
	if after.State != vodReady || after.ItemID == nil || *after.ItemID != *got.ItemID || after.WatchFolder != nil {
		t.Fatalf("the file after its folder was removed: %+v", after.VODFile)
	}
	if j, ok := home.a.VOD().Pipeline().Job(*got.FileID); !ok || j.Stage != ingest.StageReady {
		t.Fatalf("the library's file after its folder was removed: %+v", j)
	}
	var n int
	if err := pool.QueryRow(r.ctx, `SELECT count(*) FROM vod_items WHERE id = $1`, *got.ItemID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the title after its folder was removed: %d %v", n, err)
	}
}

// TestWatchFoldersOldAgent: a server whose agent does not report its Watch
// Folders is shown as one to update, and the panel offers it nothing.
func TestWatchFoldersOldAgent(t *testing.T) {
	r := newRig(t)
	var out struct {
		Server Server `json:"server"`
		Code   string `json:"code"`
	}
	if c := r.call("POST", "/api/admin/engine/servers", map[string]any{"name": "older agent", "play_url": "http://127.0.0.1:9"}, &out); c != http.StatusCreated {
		t.Fatalf("create server: %d", c)
	}
	id, err := uplink.Enroll(r.ctx, r.e.LinkURL()+"/lb/v1/enroll", out.Code, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// its report as an agent before the Watch Folders sends it: a library, no Watch part
	report := func() {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		l := r.e.lb(id.LB)
		l.connected, l.repAt = true, time.Now()
		l.rep = uplink.Report{LB: id.LB, At: time.Now(), VOD: &uplink.VODStatus{Library: true, Capacity: 1 << 40, Free: 1 << 39}}
	}
	waitUntil(t, "the server is known", 10*time.Second, func() bool {
		report()
		for _, s := range r.watchList().Servers {
			if s.ID == id.LB {
				return s.State == watchOldAgent && len(s.Roots) == 0
			}
		}
		return false
	})
	for name, c := range map[string]func() (int, string){
		"add": func() (int, string) {
			return r.callCode("POST", "/api/admin/vod/watch-folders", map[string]any{"server_id": id.LB, "path": "/srv/media", "kind": "movie", "library_id": 1})
		},
		"scan": func() (int, string) {
			return r.callCode("POST", "/api/admin/vod/watch-folders/scan", map[string]any{"server_id": id.LB, "folder": -1})
		},
		"dirs": func() (int, string) {
			return r.callCode("GET", fmt.Sprintf("/api/admin/vod/watch-folders/dirs?server_id=%d", id.LB), nil)
		},
	} {
		report()
		if status, key := c(); status != http.StatusConflict || key != "error.watch_old_agent" {
			t.Errorf("%s: %d %s", name, status, key)
		}
	}
	// a folder it had from before (its agent was newer once) is shown as such
	if _, err := r.st.Pool().Exec(r.ctx, `INSERT INTO engine_watch_folders (server_id, path, kind) VALUES ($1, '/srv/media/old', 'movie')`, int32(id.LB)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM engine_watch_folders WHERE server_id = $1`, int32(id.LB))
	})
	// (the engine's own rounds may see the server away between the report and the list)
	waitUntil(t, "the folder of a server with an older agent", 10*time.Second, func() bool {
		report()
		for _, f := range r.watchList().Folders {
			if f.ServerID == id.LB {
				return f.State == watchOldAgent && f.Agent == 0
			}
		}
		return false
	})
	// nothing is sent to it
	r.e.vod.mu.Lock()
	_, sent := r.e.vod.watchSent[id.LB]
	r.e.vod.mu.Unlock()
	if sent {
		t.Fatal("the Watch Folders were sent to an agent that does not know them")
	}
}

// TestWatchTitle: the title a dry run shows is the one the import makes.
func TestWatchTitle(t *testing.T) {
	for _, c := range []struct{ kind, file, want string }{
		{"movie", "Kids.Film.2019.1080p.mkv", "Kids Film (2019)"},
		{"movie", "Some Film.mkv", "Some Film"},
		{"series", "Made Up Show S02E05.mkv", "Made Up Show · S02E05"},
		{"series", "Made Up Show S01E01E02.mkv", "Made Up Show · S01E01–E02"},
		{"series", "no marker.mkv", ""},
	} {
		if got := watchTitle(c.kind, c.file); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.kind, c.file, got, c.want)
		}
	}
}

// TestWatchFolderMeetsAgain: a folder's number can meet another folder: the
// panel is restored from a backup and gives the number to a folder made
// after it. A file the server found under the old folder is then not the
// new folder's: it does not go to its library or its category. And the
// other small things a title's way depends on: a file deleted in the panel
// does not come back under another name, and while the panel cannot read
// its folders a found file waits instead of coming in without its folder.
func TestWatchFolderMeetsAgain(t *testing.T) {
	r := newRig(t)
	pool := r.st.Pool()
	for _, q := range []string{`DELETE FROM engine_vod_files`, `DELETE FROM engine_watch_folders`} {
		if _, err := pool.Exec(r.ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	tag := time.Now().UnixNano() % 1e9
	var first, lateLib, kidsLib, kidsCat int
	for _, q := range []struct {
		sql string
		id  *int
	}{
		{fmt.Sprintf(`INSERT INTO vod_libraries (name, kind, source, sort_order) VALUES ('WM first %d', 'movie', 'remote',
			(SELECT coalesce(min(sort_order), 0) - 1 FROM vod_libraries)) RETURNING id`, tag), &first},
		{fmt.Sprintf(`INSERT INTO vod_libraries (name, kind, source, sort_order) VALUES ('WM late %d', 'movie', 'remote', 9000) RETURNING id`, tag), &lateLib},
		{fmt.Sprintf(`INSERT INTO vod_libraries (name, kind, source, sort_order) VALUES ('WM kids %d', 'movie', 'remote', 9001) RETURNING id`, tag), &kidsLib},
		{fmt.Sprintf(`INSERT INTO categories (name, category_type) VALUES ('WM kids %d', 'vod') RETURNING id`, tag), &kidsCat},
	} {
		if err := pool.QueryRow(r.ctx, q.sql).Scan(q.id); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = pool.Exec(ctx, `ALTER TABLE IF EXISTS engine_watch_folders_away RENAME TO engine_watch_folders`)
		_, _ = pool.Exec(ctx, `DELETE FROM engine_vod_files`)
		_, _ = pool.Exec(ctx, `DELETE FROM engine_watch_folders`)
		_, _ = pool.Exec(ctx, `DELETE FROM vod_libraries WHERE id = ANY($1)`, []int32{int32(first), int32(lateLib), int32(kidsLib)})
		_, _ = pool.Exec(ctx, `DELETE FROM categories WHERE id = $1`, kidsCat)
	})
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	media := filepath.Join(dir, "media")
	late, kids := filepath.Join(media, "late"), filepath.Join(media, "kids")
	for _, d := range []string{late, kids} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	gate := make(chan struct{})
	close(gate)
	home := r.addVODServer("watch again", vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"),
		Media: fakeMedia{gate: gate}, WatchRoots: []string{media}, WatchInterval: "100ms", VariantPrebuild: -1})
	waitUntil(t, "the server manages Watch Folders", 10*time.Second, func() bool {
		for _, s := range r.watchList().Servers {
			if s.ID == home.id && s.State == watchOK {
				return true
			}
		}
		return false
	})
	file := func(name string) (out vodFileView) {
		for _, f := range r.vodFiles() {
			if f.Name == name && f.State == vodReady && f.ItemID != nil {
				out = f
			}
		}
		return
	}
	var a WatchFolder
	if c := r.call("POST", "/api/admin/vod/watch-folders", map[string]any{"server_id": home.id, "path": late, "kind": "movie", "library_id": lateLib}, &a); c != http.StatusCreated {
		t.Fatalf("add: %d", c)
	}
	const lateFilm = "Late Night Film (2015).mkv"
	if err := os.WriteFile(filepath.Join(late, lateFilm), filmBytes(3), 0o640); err != nil {
		t.Fatal(err)
	}
	// the new folder is scanned at once and then every 100 ms
	waitUntil(t, "the first import", 20*time.Second, func() bool { return file(lateFilm).ID != 0 })
	got := file(lateFilm)
	if got.LibraryID == nil || *got.LibraryID != lateLib || got.WatchFolder == nil || *got.WatchFolder != a.ID {
		t.Fatalf("the folder's file: %+v", got.VODFile)
	}

	// the panel is restored from a backup of before the folder and the file;
	// the number is given to another folder, with another library
	tx, err := pool.Begin(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DELETE FROM engine_vod_files`, `DELETE FROM engine_watch_folders`,
		fmt.Sprintf(`DELETE FROM vod_items WHERE id = %d`, *got.ItemID),
		fmt.Sprintf(`INSERT INTO engine_watch_folders (id, server_id, path, kind, library_id, category_id) VALUES (%d, %d, '%s', 'movie', %d, %d)`,
			a.ID, home.id, kids, kidsLib, kidsCat)} {
		if _, err := tx.Exec(r.ctx, q); err != nil {
			tx.Rollback(r.ctx)
			t.Fatal(err)
		}
	}
	if err := tx.Commit(r.ctx); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the server's file is listed again", 20*time.Second, func() bool { return file(lateFilm).ID != 0 })
	again := file(lateFilm)
	var inCat int
	if err := pool.QueryRow(r.ctx, `SELECT count(*) FROM vod_item_categories WHERE item_id = $1 AND category_id = $2`, *again.ItemID, kidsCat).Scan(&inCat); err != nil {
		t.Fatal(err)
	}
	if again.LibraryID == nil || *again.LibraryID != first || again.WatchFolder != nil || inCat != 0 {
		t.Fatalf("a file found in %s went to the folder %s that has its number now: library %v (first %d, kids %d), folder %v, in its category %d",
			late, kids, again.LibraryID, first, kidsLib, again.WatchFolder, inCat)
	}
	waitUntil(t, "the server has the new folder", 10*time.Second, func() bool { return r.watchRow(a.ID, "").State == "watching" })

	// the new folder's own files are its own
	const kidsFilm = "Kids Film (2019).mkv"
	if err := os.WriteFile(filepath.Join(kids, kidsFilm), filmBytes(5), 0o640); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the new folder's import", 20*time.Second, func() bool { return file(kidsFilm).ID != 0 })
	k := file(kidsFilm)
	if k.LibraryID == nil || *k.LibraryID != kidsLib || k.WatchFolder == nil || *k.WatchFolder != a.ID {
		t.Fatalf("the new folder's file: %+v", k.VODFile)
	}
	// and the first file did not move meanwhile
	if now := file(lateFilm); now.ID != again.ID || *now.LibraryID != first || now.WatchFolder != nil {
		t.Fatalf("the title that was there moved: %+v", now.VODFile)
	}

	// deleted in the panel, then the file gets another name: not imported again
	if c := r.call("DELETE", fmt.Sprintf("/api/admin/engine/vod/%d", k.ID), nil, nil); c/100 != 2 {
		t.Fatalf("delete: %d", c)
	}
	waitUntil(t, "the server removed the file", 10*time.Second, func() bool {
		j, ok := home.a.VOD().Pipeline().Job(*k.FileID)
		return ok && j.Stage == ingest.StageRemoved
	})
	const renamed = "Kids.Film.2019.REPACK.mkv"
	if err := os.Rename(filepath.Join(kids, kidsFilm), filepath.Join(kids, renamed)); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the scan names it as deleted before", 20*time.Second, func() bool {
		l := r.watchRow(a.ID, "").Last
		return l != nil && l.Found == 1 && l.Skipped[uplink.VODWatchSkipDeleted] == 1
	})
	// its row goes when Main hears that the server removed the file
	waitUntil(t, "the deleted file's row is gone", 10*time.Second, func() bool {
		return !slices.ContainsFunc(r.vodFiles(), func(f vodFileView) bool { return f.ID == k.ID })
	})
	for _, f := range r.vodFiles() {
		if f.Name == renamed || f.Name == kidsFilm {
			t.Fatalf("the deleted file came back: %+v", f.VODFile)
		}
	}

	// the panel cannot read its folders: a file a folder found waits
	if _, err := pool.Exec(r.ctx, `ALTER TABLE engine_watch_folders RENAME TO engine_watch_folders_away`); err != nil {
		t.Fatal(err)
	}
	const waits = "Waiting Film (2021).mkv"
	if err := os.WriteFile(filepath.Join(kids, waits), filmBytes(9), 0o640); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the server has the file ready", 20*time.Second, func() bool {
		for _, j := range home.a.VOD().Pipeline().Ready() {
			if filepath.Base(j.Source) == waits {
				return true
			}
		}
		return false
	})
	time.Sleep(time.Second) // several rounds of the panel
	for _, f := range r.vodFiles() {
		if f.Name == waits {
			t.Fatalf("listed without its folder: %+v", f.VODFile)
		}
	}
	if _, err := pool.Exec(r.ctx, `ALTER TABLE engine_watch_folders_away RENAME TO engine_watch_folders`); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "listed once the folders are known", 20*time.Second, func() bool { return file(waits).ID != 0 })
	if f := file(waits); f.LibraryID == nil || *f.LibraryID != kidsLib || f.WatchFolder == nil || *f.WatchFolder != a.ID {
		t.Fatalf("the file that waited: %+v", f.VODFile)
	}
}

// TestWatchNames: a server's reports leave a result's file names out once
// nothing changed; the panel keeps them, and asks when it has none.
func TestWatchNames(t *testing.T) {
	e := &Engine{hub: &uplink.Hub{}} // no server is connected: an order is not sent
	at := time.Now().UTC().Truncate(time.Second)
	files := []uplink.VODWatchFile{{Name: "a.mkv"}, {Name: "b.iso", Reason: uplink.VODWatchSkipUnknown}}
	rep := func(held bool, at time.Time) *uplink.VODWatch {
		res := &uplink.VODWatchResult{At: at, Found: 1, New: 1, Held: held}
		if !held {
			res.Files = files
		}
		return &uplink.VODWatch{Folders: []uplink.VODWatchState{{ID: 4, Path: "/media/a", Kind: "movie", Last: res}}}
	}
	now := time.Now()
	full := rep(false, at)
	e.watchNames(7, full, now)
	held := rep(true, at)
	e.watchNames(7, held, now)
	if got := held.Folders[0].Last; len(got.Files) != 2 || got.Held {
		t.Fatalf("held names not filled in: %+v", got)
	}
	// another scan whose names the panel never saw: asked for, and not again at once
	other := rep(true, at.Add(time.Minute))
	e.watchNames(7, other, now)
	if got := other.Folders[0].Last; len(got.Files) != 0 || !got.Held {
		t.Fatalf("names of another scan: %+v", got)
	}
	e.vod.mu.Lock()
	asked := e.vod.watchAsked[7]
	e.vod.mu.Unlock()
	if !asked.Equal(now) {
		t.Fatalf("not asked for the names: %v", asked)
	}
	e.watchNames(7, rep(true, at.Add(time.Minute)), now.Add(time.Second))
	e.vod.mu.Lock()
	asked = e.vod.watchAsked[7]
	e.vod.mu.Unlock()
	if !asked.Equal(now) {
		t.Fatal("asked again within seconds")
	}
	// the folder is gone: its names are too
	e.watchNames(7, &uplink.VODWatch{}, now)
	e.vod.mu.Lock()
	left := len(e.vod.watchNames)
	e.vod.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d results kept for a folder that is gone", left)
	}

	set := watchSet{{ID: 3, ServerID: 7, Key: "abc"}}
	if set.of(7, 3, "abc") == nil || set.of(7, 3, "other") != nil || set.of(7, 3, "") != nil || set.of(8, 3, "abc") != nil || set.of(7, 0, "abc") != nil {
		t.Fatal("a folder is its server, its number and its key")
	}
}
