package manage

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// Every demo picture, the heroes first, is listed with its purpose, an
// address that serves it and the themes it belongs to; an unknown name is not
// found.
func TestDemoImages(t *testing.T) {
	list := DemoImages()
	if len(list) != len(storefront.DemoPictures("")) || len(list) <= len(storefront.DemoHeroes()) {
		t.Fatalf("%d demo pictures listed", len(list))
	}
	purposes := map[string]int{}
	for i, d := range list {
		if !in(storefront.DemoPurposes, d.Purpose) {
			t.Errorf("%s: purpose %q", d.Name, d.Purpose)
		}
		if (i < len(storefront.DemoHeroes())) != (d.Purpose == storefront.DemoHeroPurpose) {
			t.Errorf("%d %s (%s): the heroes are not first", i, d.Name, d.Purpose)
		}
		if d.Purpose != storefront.DemoHeroPurpose && len(d.Themes) != 0 {
			t.Errorf("%s: a section picture names themes %v", d.Name, d.Themes)
		}
		purposes[d.Purpose]++
	}
	for _, p := range storefront.DemoPurposes {
		if purposes[p] == 0 {
			t.Errorf("no %s picture listed", p)
		}
	}
	s := &Service{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/admin/storefront-demo-images/{name}", s.demoImage)
	for _, d := range list {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, d.URL, nil))
		if h, _ := storefront.DemoHeroByName(d.Name); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/webp" || !bytes.Equal(rec.Body.Bytes(), h.WebP) {
			t.Errorf("%s: %d %s", d.Name, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
	kits := 0
	for _, d := range list {
		kits += len(d.Themes)
	}
	if kits == 0 {
		t.Error("no demo picture names a theme")
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/storefront-demo-images/nope", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown picture: %d", rec.Code)
	}
}

// A demo picture taken into a storefront is stored as an upload: once, under
// the storefront's media, of the kind asked for.
func TestAddDemoImage(t *testing.T) {
	s, st, ctx := fillService(t)
	f, err := st.CreateStorefront(ctx, &store.Storefront{Slug: "library", Name: "Harbour TV", ThemeID: "clean", Landing: "ssr", DefaultLang: "en", Langs: []string{"en"}, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/admin/storefronts/{id}/assets/demo", s.addDemoImage)
	add := func(body string) (int, store.StorefrontAsset) {
		req := httptest.NewRequest(http.MethodPost, "/api/admin/storefronts/"+strconv.FormatInt(f.ID, 10)+"/assets/demo", strings.NewReader(body))
		req = req.WithContext(adminauth.WithPrincipal(req.Context(), &adminauth.Principal{APIKey: true, Role: "owner"}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var a store.StorefrontAsset
		_ = json.Unmarshal(rec.Body.Bytes(), &a)
		return rec.Code, a
	}
	code, a := add(`{"name":"morning","kind":"section"}`)
	if code != http.StatusCreated || a.Kind != "section" || !storefront.ValidAsset(a.Path) || !strings.HasPrefix(a.Path, "/sf/media/library/") {
		t.Fatalf("add: %d %+v", code, a)
	}
	want, _ := storefront.DemoHeroByName("morning")
	if data, err := os.ReadFile(filepath.Join(s.mediaDir(f.Slug), filepath.Base(a.Path))); err != nil || !bytes.Equal(data, want.WebP) {
		t.Errorf("stored file: %v", err)
	}
	if code, again := add(`{"name":"morning"}`); code != http.StatusOK || again.Path != a.Path {
		t.Errorf("the same picture again: %d %+v", code, again)
	}
	if code, b := add(`{"name":"app-guide","kind":"section"}`); code != http.StatusCreated || b.Kind != "section" || b.Path == a.Path {
		t.Errorf("a section picture: %d %+v", code, b)
	}
	if list, _ := st.StorefrontAssets(ctx, f.ID); len(list) != 2 {
		t.Errorf("%d images stored", len(list))
	}
	for _, bad := range []string{`{"name":"nope"}`, `{"name":"morning","kind":"logo"}`, `{"name":"morning","kind":"favicon"}`} {
		if code, _ := add(bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, code)
		}
	}
}
