package logos

import (
	"bytes"
	"context"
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
