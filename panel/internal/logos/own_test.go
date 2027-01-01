package logos

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestSaveOwn(t *testing.T) {
	l := &Library{dir: t.TempDir()}
	pic := func(w, h int) image.Image {
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		for i := range min(w, h) {
			m.Set(i, i, color.NRGBA{200, 30, 30, 255})
		}
		return m
	}
	enc := func(m image.Image) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, m); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	u, err := l.SaveOwn(enc(pic(1600, 400)))
	if err != nil || !strings.HasPrefix(u, "/logos/own/channels/") {
		t.Fatal(u, err)
	}
	w := httptest.NewRecorder()
	l.ServeHTTP(w, httptest.NewRequest("GET", u, nil))
	got, _, err := image.Decode(w.Body)
	if err != nil || got.Bounds().Dx() != 512 || got.Bounds().Dy() != 128 {
		t.Fatal(w.Code, err)
	}
	if _, _, _, a := got.At(500, 5).RGBA(); a != 0 {
		t.Error("the transparent part is not kept")
	}
	// a title's picture: the same checks, a JPEG of at most 1280 px
	tu, err := l.SaveTitlePicture(enc(pic(2000, 3000)))
	if err != nil || !strings.HasPrefix(tu, "/logos/own/titles/") || !strings.HasSuffix(tu, ".jpg") {
		t.Fatal(tu, err)
	}
	w = httptest.NewRecorder()
	l.ServeHTTP(w, httptest.NewRequest("GET", tu, nil))
	if got, format, err := image.Decode(w.Body); err != nil || format != "jpeg" || got.Bounds().Dx() != 853 || got.Bounds().Dy() != 1280 || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatal(w.Code, format, err, w.Header().Get("Content-Type"))
	}
	if _, err := l.SaveTitlePicture([]byte("<svg xmlns='http://www.w3.org/2000/svg'/>")); !errors.Is(err, ErrImage) {
		t.Error("a title's picture that is no picture:", err)
	}
	if again, err := l.SaveOwn(enc(pic(1600, 400))); again != u || err != nil {
		t.Error("the same logo has two addresses", again, err)
	}
	var j bytes.Buffer
	_ = jpeg.Encode(&j, pic(64, 64), nil)
	if _, err := l.SaveOwn(j.Bytes()); err != nil {
		t.Error(err)
	}
	for name, b := range map[string][]byte{"svg": []byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), "cut off": enc(pic(99, 99))[:80],
		"tiny": enc(pic(8, 64)), "huge": enc(pic(4001, 16)), "empty": nil} {
		if _, err := l.SaveOwn(b); !errors.Is(err, ErrImage) {
			t.Errorf("%s: %v", name, err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(l.dir, "own", "channels", "*"))
	if len(files) != 2 {
		t.Error(files)
	}
	if fi, err := os.Stat(files[0]); err != nil || fi.Mode().Perm() != 0o644 {
		t.Error(fi.Mode(), err)
	}
}

// A library logo comes from the library by its escaped address, whatever its
// name, and then from the panel's copy.
func TestLogoURL(t *testing.T) {
	var asked []string
	l := &Library{dir: t.TempDir(), inflight: map[string]*sync.Mutex{}, client: &http.Client{Transport: roundTrip(func(r *http.Request) *http.Response {
		asked = append(asked, r.URL.String())
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("png"))}
	})}}
	for p, want := range map[string]string{"countries/x/100%-demo.png": "countries/x/100%25-demo.png", "countries/x/a-b.png": "countries/x/a-b.png"} {
		if got := URL(p); got != URLPrefix+want {
			t.Errorf("%s, want %s", got, want)
		}
		asked = nil
		if err := l.fetch(context.Background(), p); err != nil || len(asked) != 1 || asked[0] != RawBase+want {
			t.Errorf("%s: %v, asked %v", p, err, asked)
		}
		w := httptest.NewRecorder()
		l.ServeHTTP(w, httptest.NewRequest("GET", URL(p), nil))
		if w.Code != 200 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}

type roundTrip func(*http.Request) *http.Response

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

// TestSweepTitlePictures: an uploaded title picture goes when it is older
// than a day and no title, season or episode shows it or holds it as the
// found value; nothing else in the data directory is touched.
func TestSweepTitlePictures(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	l := &Library{st: st, dir: t.TempDir()}
	if n, err := l.SweepTitlePictures(ctx); n != 0 || err != nil {
		t.Fatal("no directory yet:", n, err)
	}
	name, kind, remote := "Sweep "+t.Name(), "series", "remote"
	lib, err := st.SaveLibrary(ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, Source: &remote})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.DeleteLibrary(ctx, lib.ID) })
	show := store.RemoteTitle{Key: "sweep:1", Title: "Harbour Nights", Episodes: []store.RemoteEpisode{{Season: 1, Episode: 1, URL: "http://files.test/sweep1.mkv"}}}
	res, err := st.UpsertRemoteTitles(ctx, lib.ID, []store.RemoteTitle{show})
	if err != nil {
		t.Fatal(err)
	}
	id := res.ItemIDs[show.Ref()]
	eps, err := st.ItemEpisodes(ctx, id)
	if err != nil || len(eps) != 1 {
		t.Fatal(eps, err)
	}

	dir := filepath.Join(l.dir, "own", "titles")
	old := time.Now().Add(-25 * time.Hour)
	file := func(base, name string, at time.Time) string {
		p := filepath.Join(base, name)
		if err := os.MkdirAll(base, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	names := map[string]string{}
	for _, n := range []string{"poster", "backdrop", "found", "still", "stillfound", "season", "unused", "fresh"} {
		names[n] = hex.EncodeToString([]byte(n + "............")[:12]) + ".jpg"
		at := old
		if n == "fresh" {
			at = time.Now().Add(-time.Hour) // uploaded, its form not saved yet
		}
		file(dir, names[n], at)
	}
	u := func(n string) *string { s := URLPrefix + "own/titles/" + names[n]; return &s }
	// the poster: first one of the operator's, then another: the first is the found value no more, "found" is
	if err := st.SaveItemMetadata(ctx, id, store.ItemMetadata{TMDB: 900051, Title: "Harbour Nights", Poster: *u("found")}); err != nil {
		t.Fatal(err)
	}
	if err := st.EditItem(ctx, id, store.ItemEdit{Poster: u("poster"), Backdrop: u("backdrop")}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveEpisodeMeta(ctx, id, []store.EpisodeMeta{{Season: 1, Episode: 1, Still: *u("stillfound")}}); err != nil {
		t.Fatal(err)
	}
	if err := st.EditEpisode(ctx, id, eps[0].ID, store.EpisodeEdit{Still: u("still")}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSeason(ctx, id, store.Season{Season: 1, Poster: *u("season")}); err != nil {
		t.Fatal(err)
	}
	// what is not the sweep's: a channel logo, a directory, a file behind a link, a link
	logo := file(filepath.Join(l.dir, "own", "channels"), "aaaaaaaaaaaaaaaaaaaaaaaa.png", old)
	deep := file(filepath.Join(dir, "deeper"), "bbbbbbbbbbbbbbbbbbbbbbbb.jpg", old)
	outside := file(t.TempDir(), "cccccccccccccccccccccccc.jpg", old)
	if err := os.Symlink(outside, filepath.Join(dir, "dddddddddddddddddddddddd.jpg")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	other := file(dir, "notes.txt", old)
	stale := file(dir, "123.tmp", old)

	n, err := l.SweepTitlePictures(ctx)
	if err != nil || n != 2 {
		t.Fatal("removed:", n, err)
	}
	for what, p := range map[string]string{"unused": filepath.Join(dir, names["unused"]), "a write that never ended": stale} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Error(what, "is still there")
		}
	}
	for _, p := range append([]string{logo, deep, outside, other, filepath.Join(dir, "dddddddddddddddddddddddd.jpg"), filepath.Join(dir, "linked")},
		filepath.Join(dir, names["poster"]), filepath.Join(dir, names["backdrop"]), filepath.Join(dir, names["found"]), filepath.Join(dir, names["still"]),
		filepath.Join(dir, names["stillfound"]), filepath.Join(dir, names["season"]), filepath.Join(dir, names["fresh"])) {
		if _, err := os.Lstat(p); err != nil {
			t.Error("gone:", p)
		}
	}
	// the title goes: its pictures with the next sweep; an upload of the same picture again counts as new
	if err := st.DeleteLibrary(ctx, lib.ID); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	_ = os.Chtimes(filepath.Join(dir, names["poster"]), now, now)
	if n, err := l.SweepTitlePictures(ctx); err != nil || n != 5 {
		t.Fatal("after the title is deleted:", n, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, names["poster"])); err != nil {
		t.Error("the fresh one went")
	}
}
