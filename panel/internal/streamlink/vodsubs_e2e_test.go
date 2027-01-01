package streamlink

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod"
)

// TestVODAddedSubtitles: a subtitle added to a title after its import
// reaches the title's file on its home server without a new import, a second
// one joins it, and a deleted one leaves the server again. Only the file's
// home server, by its link certificate, reads a title's subtitles from the
// panel.
func TestVODAddedSubtitles(t *testing.T) {
	r := newRig(t)
	pool := r.st.Pool()
	if _, err := pool.Exec(r.ctx, `DELETE FROM engine_vod_files`); err != nil {
		t.Fatal(err)
	}
	var lib int
	if err := pool.QueryRow(r.ctx, `INSERT INTO vod_libraries (name, kind, source, sort_order)
		VALUES ($1, 'movie', 'remote', (SELECT coalesce(min(sort_order), 0) - 1 FROM vod_libraries)) RETURNING id`,
		fmt.Sprintf("Subtitled later %d", time.Now().UnixNano()%1e9)).Scan(&lib); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM engine_vod_files`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM vod_libraries WHERE id = $1`, lib)
	})
	film := filmBytes(23)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.ServeContent(w, req, "", time.Unix(1_700_000_000, 0), bytes.NewReader(film))
	}))
	t.Cleanup(src.Close)
	gate := make(chan struct{})
	close(gate)
	dir := t.TempDir()
	home := r.addVODServer("home", vod.Config{Library: filepath.Join(dir, "lib"), StateDir: filepath.Join(dir, "state"), Media: fakeMedia{gate: gate}, VariantPrebuild: -1})

	var made VODFile
	if c := r.call("POST", "/api/admin/engine/vod", map[string]any{"library_id": lib, "url": src.URL + "/films/Later.Film.2021.mkv"}, &made); c != http.StatusCreated {
		t.Fatalf("import: %d", c)
	}
	var ready vodFileView
	waitUntil(t, "ready, a title", 15*time.Second, func() bool {
		ready = r.vodFile(made.ID)
		return ready.State == vodReady && ready.ItemID != nil && ready.FileID != nil
	})
	at := func(key, lang string) (int, string) {
		code, body := originGet(home, *ready.FileID+"/subs/a-"+key+"-"+lang+".vtt")
		return code, string(body)
	}
	add := func(lang, key, text string) {
		t.Helper()
		if _, err := pool.Exec(r.ctx, `INSERT INTO title_subtitles (item_id, lang, source, key, vtt) VALUES ($1, $2, 'upload', $3, $4)`,
			*ready.ItemID, lang, key, []byte(text)); err != nil {
			t.Fatal(err)
		}
		r.e.SubsChanged()
	}
	english, german := fakeVTT, strings.Replace(fakeVTT, "A made-up line", "Eine erfundene Zeile", 1)
	add("en", "00000000000000a1", english)
	waitUntil(t, "the subtitle on the home server", 15*time.Second, func() bool { c, b := at("00000000000000a1", "eng"); return c == http.StatusOK && b == english })
	add("de", "00000000000000b2", german)
	waitUntil(t, "a second one beside it", 15*time.Second, func() bool {
		c, b := at("00000000000000b2", "ger")
		c2, _ := at("00000000000000a1", "eng")
		return c == http.StatusOK && b == german && c2 == http.StatusOK
	})
	if f := r.vodFile(made.ID); f.State != vodReady || *f.FileID != *ready.FileID {
		t.Fatalf("the file was imported again: %+v", f)
	}

	// the link port: no certificate, no subtitles
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/lb/v1/vod-subs/"+strconv.FormatInt(made.ID, 10), nil)
	req.SetPathValue("id", strconv.FormatInt(made.ID, 10))
	if r.e.serveVODSubs(w, req); w.Code != http.StatusForbidden {
		t.Fatalf("without a link certificate: %d", w.Code)
	}

	if _, err := pool.Exec(r.ctx, `DELETE FROM title_subtitles WHERE item_id = $1 AND lang = 'en'`, *ready.ItemID); err != nil {
		t.Fatal(err)
	}
	r.e.SubsChanged()
	waitUntil(t, "the deleted one gone, the other still there", 15*time.Second, func() bool {
		c, _ := at("00000000000000a1", "eng")
		c2, _ := at("00000000000000b2", "ger")
		return c == http.StatusNotFound && c2 == http.StatusOK
	})
	if _, err := pool.Exec(r.ctx, `DELETE FROM title_subtitles WHERE item_id = $1`, *ready.ItemID); err != nil {
		t.Fatal(err)
	}
	r.e.SubsChanged()
	waitUntil(t, "none left", 15*time.Second, func() bool { c, _ := at("00000000000000b2", "ger"); return c == http.StatusNotFound })
}
