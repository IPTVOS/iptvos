package streamlink

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestVODFaultyBulk: the faulty files of many titles checked again and
// deleted at once; healthy files, links and files being replaced stay.
func TestVODFaultyBulk(t *testing.T) {
	r := newRig(t)
	pool := r.st.Pool()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(r.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	id := func(sql string, args ...any) (n int64) {
		t.Helper()
		if err := pool.QueryRow(r.ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	exec(`DELETE FROM engine_vod_files`)
	lib := int(id(`INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`, fmt.Sprintf("Bulk films %d", time.Now().UnixNano()%1e9)))
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM engine_vod_files`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, lib)
	})
	names := []string{"First.Film.2020.mkv", "Second.Film.2021.mkv", "Third.Film.2022.mkv", "Fourth.Film.2023.mkv"}
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		for i, n := range names {
			if req.URL.Path == "/"+n {
				http.ServeContent(w, req, "", time.Unix(1_700_000_000, 0), bytes.NewReader(filmBytes(7+4*i)))
				return
			}
		}
		http.NotFound(w, req)
	}))
	t.Cleanup(src.Close)
	dir, open := t.TempDir(), make(chan struct{})
	close(open)
	cfg := vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"), Media: fakeMedia{gate: open, slow: open}, VariantPrebuild: -1}
	home := r.addVODServer("home", cfg)
	var films []vodFileView
	var items []int64
	for _, n := range names {
		var f VODFile
		if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"library_id": lib, "url": src.URL + "/" + n}, &f); c != http.StatusCreated {
			t.Fatalf("import: %d", c)
		}
		var v vodFileView
		waitUntil(t, "a title", 10*time.Second, func() bool { v = r.vodFile(f.ID); return v.State == vodReady && v.ItemID != nil })
		films, items = append(films, v), append(items, *v.ItemID)
	}
	path := func(f vodFileView) string { return filepath.Join(cfg.Library, *f.FileID, "vod.mp4") }
	// the first two go bad; the third stays healthy, the fourth is being replaced
	good, err := os.ReadFile(path(films[0]))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []vodFileView{films[0], films[1], films[3]} {
		os.WriteFile(path(f), []byte("x"), 0o640)
		r.call("POST", fmt.Sprintf("/api/admin/engine/vod/%d/check", f.ID), nil, nil)
		waitUntil(t, "a fault", 10*time.Second, func() bool { return r.vodFile(f.ID).Fault == uplink.VODFaultChanged })
	}
	exec(`INSERT INTO engine_vod_files (kind, library_id, source, source_ref, name, state, replaces) VALUES ('movie', $1, 'url', 'http://192.0.2.1/new.mkv', 'new.mkv', 'queued', $2)`, lib, films[3].ID)
	// the second also has a link: it stays with it
	exec(`INSERT INTO vod_files (item_id, source_url, rel_path, size, mtime, added_at) VALUES ($1, 'http://192.0.2.1/second.mkv', 'second.mkv', 0, 0, now())`, items[1])

	// the first stands for two episodes, as a file named S01E01E02 does
	episode := id(`INSERT INTO vod_episodes (item_id, season, episode) VALUES ($1, 1, 2) RETURNING id`, items[0])
	exec(`INSERT INTO vod_files (item_id, episode_id, source_url, rel_path, size, mtime, added_at) VALUES ($1, $2, $3, '', 0, 0, now())`, items[0], episode, vodSourceURL(films[0].ID))

	same := func(what string, got VODFaultyResult, err error, files, done, removed, skipped, failed int) {
		t.Helper()
		if err != nil || got.Files != files || got.Done != done || got.Removed != removed || got.Skipped != skipped || len(got.Failed) != failed {
			t.Fatalf("%s: %+v %v", what, got, err)
		}
	}
	res, err := r.e.DeleteFaultyVOD(r.ctx, items, true)
	same("preview", res, err, 2, 2, 1, 2, 0)
	if r.vodFile(films[0].ID).State != vodReady {
		t.Fatal("the preview deleted")
	}

	// whole again: checked, and kept by a delete that was chosen before
	os.WriteFile(path(films[0]), good, 0o640)
	res, err = r.e.CheckFaultyVOD(r.ctx, items)
	same("check", res, err, 2, 2, 0, 2, 0)
	waitUntil(t, "the first healthy", 10*time.Second, func() bool { return r.vodFile(films[0].ID).Fault == "" })
	if gone, _, err := r.e.d.deleteFaultyVOD(r.ctx, items[0], []int64{films[0].ID}); err != nil || len(gone) != 0 {
		t.Fatalf("a healthy file deleted: %v %v", gone, err)
	}

	// the disk away: none is deleted, and it says where
	home.a.VOD().LibraryGone()
	if err := os.Rename(cfg.Library, cfg.Library+".away"); err != nil {
		t.Fatal(err)
	}
	gone := func(want bool) {
		t.Helper()
		waitUntil(t, fmt.Sprintf("library gone %v", want), 10*time.Second, func() bool {
			r.call("POST", fmt.Sprintf("/api/admin/engine/vod/%d/check", films[2].ID), nil, nil) // the node looks
			for _, s := range r.e.VODServers() {
				if s.ID == home.id {
					return (s.State == "library_gone") == want
				}
			}
			return false
		})
	}
	gone(true)
	for _, f := range []func() (VODFaultyResult, error){
		func() (VODFaultyResult, error) { return r.e.DeleteFaultyVOD(r.ctx, items, false) },
		func() (VODFaultyResult, error) { return r.e.CheckFaultyVOD(r.ctx, items) },
	} {
		res, err = f()
		same("disk away", res, err, 0, 0, 0, 3, 1)
		var ve *vodError
		if !errors.As(res.Failed[items[1]], &ve) || ve.key != "error.engine_vod_library_gone" {
			t.Fatalf("why: %v", res.Failed)
		}
	}
	if err := os.Rename(cfg.Library+".away", cfg.Library); err != nil {
		t.Fatal(err)
	}
	gone(false)

	os.WriteFile(path(films[0]), []byte("x"), 0o640)
	r.call("POST", fmt.Sprintf("/api/admin/engine/vod/%d/check", films[0].ID), nil, nil)
	waitUntil(t, "a fault again", 10*time.Second, func() bool { return r.vodFile(films[0].ID).Fault != "" })
	res, err = r.e.DeleteFaultyVOD(r.ctx, items, false)
	same("delete", res, err, 2, 2, 1, 2, 0)
	if n := id(`SELECT count(*) FROM vod_items WHERE id = ANY($1)`, items); n != 3 {
		t.Fatalf("%d titles left", n)
	}
	if n := id(`SELECT count(*) FROM vod_files WHERE item_id = $1 AND source_url LIKE 'http://%'`, items[1]); n != 1 {
		t.Fatal("the link went too")
	}
	waitUntil(t, "the files gone from the disk", 10*time.Second, func() bool {
		_, a := os.Stat(path(films[0]))
		_, b := os.Stat(path(films[1]))
		return os.IsNotExist(a) && os.IsNotExist(b)
	})
	for _, f := range films[2:] {
		if _, err := os.Stat(path(f)); err != nil || r.vodFile(f.ID).State != vodReady {
			t.Fatalf("%s: %v", f.Name, err)
		}
	}
}

// TestVODFaultyBulkAway: a server that is not connected is named, and its
// files stay: they may be fine when it is back.
func TestVODFaultyBulkAway(t *testing.T) {
	r := newRig(t)
	pool := r.st.Pool()
	tag := fmt.Sprintf("away %d", time.Now().UnixNano()%1e9)
	var lib int
	var srv, item int64
	for _, q := range []struct {
		dst  any
		sql  string
		args []any
	}{
		{&lib, `INSERT INTO vod_libraries (name, kind, source) VALUES ($1, 'movie', 'remote') RETURNING id`, []any{tag}},
		{&srv, `INSERT INTO engine_servers (name, status) VALUES ($1, 'active') RETURNING id`, []any{tag}},
		{&item, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ((SELECT id FROM vod_libraries WHERE name = $1), 'movie', $1, $1) RETURNING id`, []any{tag}},
	} {
		if err := pool.QueryRow(r.ctx, q.sql, q.args...).Scan(q.dst); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM engine_vod_files WHERE name = $1`, tag)
		_, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, lib)
		_, _ = pool.Exec(context.Background(), `DELETE FROM engine_servers WHERE id = $1`, srv)
	})
	if _, err := pool.Exec(r.ctx, `INSERT INTO engine_vod_files (kind, library_id, source, source_ref, name, state, item_id, home_lb, file_id, fault, titled) VALUES ('movie', $1, 'url', '', $2, 'ready', $3, $4, 'f1', 'missing', true)`, lib, tag, item, srv); err != nil {
		t.Fatal(err)
	}
	res, err := r.e.CheckFaultyVOD(r.ctx, []int64{item})
	var ve *vodError
	if err != nil || res.Done != 0 || !errors.As(res.Failed[item], &ve) || ve.key != "error.engine_vod_no_check_on" {
		t.Fatalf("check: %+v %v", res, err)
	}
	for _, preview := range []bool{true, false} {
		res, err := r.e.DeleteFaultyVOD(r.ctx, []int64{item}, preview)
		if err != nil || res.Done != 0 || res.Files != 0 || !errors.As(res.Failed[item], &ve) || ve.key != "error.engine_vod_not_connected" {
			t.Fatalf("delete (preview %v): %+v %v", preview, res, err)
		}
	}
}

// TestVODDeleteRight: an account with the right for movies and series, and
// not the servers, deletes a title's file but no import on its way.
func TestVODDeleteRight(t *testing.T) {
	r := newRig(t)
	tag := fmt.Sprintf("right %d", time.Now().UnixNano()%1e9)
	t.Cleanup(func() {
		_, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM engine_vod_files WHERE name = $1`, tag)
	})
	for _, c := range []struct {
		state, area string
		want        int
	}{{"ready", "vod", http.StatusNoContent}, {"queued", "vod", http.StatusForbidden}, {"queued", "servers", http.StatusNoContent}} {
		var id int64
		if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO engine_vod_files (kind, source, source_ref, name, state) VALUES ('movie', 'url', '', $1, $2) RETURNING id`, tag, c.state).Scan(&id); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("DELETE", fmt.Sprintf("/api/admin/engine/vod/%d", id), nil)
		req = req.WithContext(adminauth.WithPrincipal(req.Context(), &adminauth.Principal{Role: "staff", Admin: &store.Admin{Permissions: map[string]string{c.area: "write"}}}))
		w := httptest.NewRecorder()
		r.api.ServeHTTP(w, req)
		if w.Code != c.want {
			t.Errorf("%s with the right %s: %d, want %d", c.state, c.area, w.Code, c.want)
		}
	}
}
