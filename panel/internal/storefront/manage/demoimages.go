package manage

import (
	"errors"
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// The demo pictures of the panel (storefront.DemoPictures: the heroes, then
// the section pictures) in the editor's image library: listed with what each
// is drawn for, so the editor shows the ones that suit the field first, shown from the panel, and taken into a storefront as an upload is
// (so it is swapped or deleted like one).
//
//	GET  /api/admin/storefront-demo-images            [{name, dark, purpose, url, themes}]
//	GET  /api/admin/storefront-demo-images/{name}     the picture (WebP)
//	POST /api/admin/storefronts/{id}/assets/demo      {"name": "ember", "kind": "hero"} → the asset

// DemoImage is a demo picture as the library lists it.
type DemoImage struct {
	Name string `json:"name"`
	Dark bool   `json:"dark"`
	// Purpose is what it is drawn for (storefront.DemoPurposes).
	Purpose string `json:"purpose"`
	URL     string `json:"url"`
	// Themes are the themes it is one of the pictures of (the theme's best first).
	Themes []string `json:"themes"`
}

const demoImageURL = "/api/admin/storefront-demo-images/"

// demoImageKinds are the images a demo picture may become: the wide ones.
var demoImageKinds = []string{"hero", "section", "og", "post"}

// DemoImages lists the demo pictures.
func DemoImages() []DemoImage {
	all := storefront.DemoPictures("")
	out := make([]DemoImage, 0, len(all))
	for _, h := range all {
		d := DemoImage{Name: h.Name, Dark: h.Dark, Purpose: h.Purpose, URL: demoImageURL + h.Name, Themes: []string{}}
		for _, th := range storefront.Themes() {
			for _, n := range storefront.HeroKitOf(th.ID).Images {
				if n == h.Name {
					d.Themes = append(d.Themes, th.ID)
				}
			}
		}
		out = append(out, d)
	}
	return out
}

func (s *Service) listDemoImages(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, DemoImages())
}

func (s *Service) demoImage(w http.ResponseWriter, r *http.Request) {
	h, ok := storefront.DemoHeroByName(r.PathValue("name"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/webp")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(h.WebP)
}

// addDemoImage stores a demo picture among the storefront's images.
func (s *Service) addDemoImage(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
	}
	if err := decode(w, r, &body, 4<<10); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	if body.Kind == "" {
		body.Kind = "hero"
	}
	if !in(demoImageKinds, body.Kind) {
		s.bad(w, r, "kind must be hero, section, og or post")
		return
	}
	h, found := storefront.DemoHeroByName(body.Name)
	if !found {
		s.bad(w, r, "name: no such demo picture")
		return
	}
	out, ext, width, height, err := readImage(h.WebP, body.Kind)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rec, created, err := s.storeAsset(r.Context(), f, body.Kind, out, ext, width, height)
	switch {
	case errors.Is(err, errMediaFull):
		s.bad(w, r, err.Error())
	case err != nil:
		s.fail(w, r, err)
	case created:
		httpx.JSON(w, http.StatusCreated, rec)
	default:
		httpx.JSON(w, http.StatusOK, rec)
	}
}
