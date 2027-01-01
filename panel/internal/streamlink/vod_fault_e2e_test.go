package streamlink

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// TestVODFaultyFile: a file that goes bad on its home server is marked on
// its title; a new file takes the title over and the old one is deleted; a
// faulty file deleted takes its title along.
func TestVODFaultyFile(t *testing.T) {
	r := newRig(t)
	pool := r.st.Pool()
	if _, err := pool.Exec(r.ctx, `DELETE FROM engine_vod_files`); err != nil {
		t.Fatal(err)
	}
	var lib int
	if err := pool.QueryRow(r.ctx, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`,
		fmt.Sprintf("Faulty films %d", time.Now().UnixNano()%1e9)).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM engine_vod_files`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, lib)
	})
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		seed := map[string]int{"/Test.Film.2020.mkv": 7, "/Other.Name.mkv": 11, "/Second.Film.2021.mkv": 13, "/Nopicture.One.mkv": 17, "/Nopicture.Two.mkv": 19}[req.URL.Path]
		if seed == 0 {
			http.NotFound(w, req)
			return
		}
		http.ServeContent(w, req, "", time.Unix(1_700_000_000, 0), bytes.NewReader(filmBytes(seed)))
	}))
	t.Cleanup(src.Close)
	dir, open := t.TempDir(), make(chan struct{})
	close(open)
	cfg := vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"), Media: fakeMedia{gate: open, slow: open}, VariantPrebuild: -1}
	home := r.addVODServer("home", cfg)

	imp := func(body map[string]any) vodFileView {
		t.Helper()
		var f VODFile
		if c := r.call("POST", "/api/admin/engine/vod", body, &f); c != http.StatusCreated {
			t.Fatalf("import: %d", c)
		}
		var v vodFileView
		waitUntil(t, "a title", 10*time.Second, func() bool { v = r.vodFile(f.ID); return v.State == vodReady && v.ItemID != nil })
		return v
	}
	film := imp(map[string]any{"library_id": lib, "url": src.URL + "/Test.Film.2020.mkv"})
	second := imp(map[string]any{"library_id": lib, "url": src.URL + "/Second.Film.2021.mkv"})
	path := func(f vodFileView) string { return filepath.Join(cfg.Library, *f.FileID, "vod.mp4") }
	check := func(f vodFileView) {
		t.Helper()
		if c := r.call("POST", fmt.Sprintf("/api/admin/engine/vod/%d/check", f.ID), nil, nil); c != http.StatusAccepted {
			t.Fatalf("check: %d", c)
		}
	}
	fault := func(f vodFileView, want string) {
		t.Helper()
		waitUntil(t, "fault "+want, 10*time.Second, func() bool { return r.vodFile(f.ID).Fault == want })
	}

	// other bytes of the same length, then the right ones again
	good, err := os.ReadFile(path(film))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(path(film), bytes.Repeat([]byte{0}, len(good)), 0o640)
	check(film)
	fault(film, uplink.VODFaultChanged)
	files, err := r.st.ItemFiles(r.ctx, *film.ItemID)
	if err != nil || len(files) != 1 || files[0].Fault != uplink.VODFaultChanged || files[0].FaultAt == nil {
		t.Fatalf("the title's file: %+v %v", files, err)
	}
	if n, err := r.st.FaultyTitles(r.ctx, "movie"); err != nil || n != 1 {
		t.Fatalf("faulty titles: %d %v", n, err)
	}
	os.WriteFile(path(film), good, 0o640)
	check(film)
	fault(film, "")
	os.WriteFile(path(film), good[:len(good)/2], 0o640)
	check(film)
	fault(film, uplink.VODFaultChanged)

	// a new file with something wrong does not: the old one stays until the
	// new one is deleted, or used all the same
	bad := func(name string) vodFileView {
		t.Helper()
		var f VODFile
		if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"replace": film.ID, "url": src.URL + name}, &f); c != http.StatusCreated {
			t.Fatalf("import: %d", c)
		}
		waitUntil(t, "the new file found faulty", 20*time.Second, func() bool {
			files, err := r.st.ItemFiles(r.ctx, *film.ItemID)
			return err == nil && len(files) == 1 && files[0].EngineID == film.ID && files[0].Replacing == "faulty" && files[0].ReplacingID == f.ID
		})
		return r.vodFile(f.ID)
	}
	first := bad("/Nopicture.One.mkv")
	if first.Fault != uplink.VODFaultNoVideo || first.ItemID != nil || r.vodFile(film.ID).State != vodReady {
		t.Fatalf("the faulty new file: %+v", first)
	}
	if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"replace": film.ID, "url": src.URL + "/Other.Name.mkv"}, nil); c != http.StatusConflict {
		t.Fatalf("a second new file beside it: %d", c)
	}
	if c := r.call("DELETE", fmt.Sprintf("/api/admin/engine/vod/%d", first.ID), nil, nil); c != http.StatusNoContent {
		t.Fatalf("delete the new file: %d", c)
	}
	used := bad("/Nopicture.Two.mkv")
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/vod/%d/use", used.ID), nil, nil); c != http.StatusAccepted {
		t.Fatalf("use: %d", c)
	}
	waitUntil(t, "the new file used", 10*time.Second, func() bool {
		v := r.vodFile(used.ID)
		return v.ItemID != nil && *v.ItemID == *film.ItemID
	})
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/vod/%d/use", used.ID), nil, nil); c != http.StatusConflict {
		t.Fatalf("used twice: %d", c)
	}
	film = r.vodFile(used.ID)

	// the library's disk away: no import to it and no delete from it, in words,
	// and its files are not marked
	gone := func(want bool) {
		t.Helper()
		waitUntil(t, fmt.Sprintf("library gone %v", want), 10*time.Second, func() bool {
			check(second) // the node looks when it is asked
			for _, s := range r.e.VODServers() {
				if s.ID == home.id {
					return (s.State == "library_gone") == want
				}
			}
			return false
		})
	}
	home.a.VOD().LibraryGone() // writes the marker, as the node does every minute
	if err := os.Rename(cfg.Library, cfg.Library+".away"); err != nil {
		t.Fatal(err)
	}
	gone(true)
	if c := r.call("DELETE", fmt.Sprintf("/api/admin/engine/vod/%d", film.ID), nil, nil); c != http.StatusConflict {
		t.Fatalf("delete without the disk: %d", c)
	}
	if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"library_id": lib, "server_id": home.id, "url": src.URL + "/Other.Name.mkv"}, nil); c != http.StatusConflict {
		t.Fatalf("import without the disk: %d", c)
	}
	if v := r.vodFile(second.ID); v.Fault != "" || v.State != vodReady {
		t.Fatalf("its files: %+v", v)
	}
	if err := os.Rename(cfg.Library+".away", cfg.Library); err != nil {
		t.Fatal(err)
	}
	gone(false)

	// a new file, whatever its name, takes the title over; the old one goes
	repl := imp(map[string]any{"replace": film.ID, "url": src.URL + "/Other.Name.mkv"})
	if *repl.ItemID != *film.ItemID || *repl.LibraryID != lib {
		t.Fatalf("the title was not taken over: %+v", repl)
	}
	waitUntil(t, "the old file deleted", 10*time.Second, func() bool {
		j, ok := home.a.VOD().Pipeline().Job(*film.FileID)
		return ok && j.Stage == ingest.StageRemoved && r.vodFile(film.ID).ID == 0
	})
	files, err = r.st.ItemFiles(r.ctx, *film.ItemID)
	if err != nil || len(files) != 1 || files[0].EngineID != repl.ID || files[0].Fault != "" {
		t.Fatalf("the title's file now: %+v %v", files, err)
	}
	if items, err := r.st.CatalogItems(r.ctx, lib); err != nil || len(items) != 2 {
		t.Fatalf("titles: %+v %v", items, err)
	}
	// the old one cannot be replaced twice
	if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"replace": film.ID, "url": src.URL + "/Other.Name.mkv"}, nil); c != http.StatusConflict {
		t.Fatalf("a deleted file replaced: %d", c)
	}

	// a faulty file deleted takes its title along
	os.Remove(path(second))
	check(second) // not there: the home node has nothing to read
	fault(second, uplink.VODFaultMissing)
	if c := r.call("DELETE", fmt.Sprintf("/api/admin/engine/vod/%d", second.ID), nil, nil); c != http.StatusNoContent {
		t.Fatalf("delete: %d", c)
	}
	if items, err := r.st.CatalogItems(r.ctx, lib); err != nil || len(items) != 1 {
		t.Fatalf("titles after the delete: %+v %v", items, err)
	}
}
