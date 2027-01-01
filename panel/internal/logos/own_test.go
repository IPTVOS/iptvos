package logos

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func TestLogoURL(t *testing.T) {
	l := &Library{dir: t.TempDir()}
	for p, want := range map[string]string{"countries/x/100%-demo.png": "/logos/countries/x/100%25-demo.png", "countries/x/a-b.png": "/logos/countries/x/a-b.png"} {
		dst := filepath.Join(l.dir, p)
		_ = os.MkdirAll(filepath.Dir(dst), 0o755)
		if err := os.WriteFile(dst, []byte("png"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := URL(p); got != want {
			t.Errorf("%s, want %s", got, want)
		}
		w := httptest.NewRecorder()
		l.ServeHTTP(w, httptest.NewRequest("GET", URL(p), nil))
		if w.Code != 200 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}
