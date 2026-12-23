package manage

import (
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The pages of a storefront: saved whole (title, description, sections),
// one at a time, under their path – "_home" in the URL is the home page.

func (s *Service) savePage(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	ctx := r.Context()
	var p store.StorefrontPage
	if err := decode(w, r, &p, 4<<20); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	langs := s.b.Supported()
	if err := cleanPage(&p, pagePath(r.PathValue("path")), f.Slug, langs); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	pages, err := s.st.StorefrontPages(ctx, f.ID, false)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var old, elsewhere []store.SFSection
	isNew := true
	for _, x := range pages {
		if x.Path == p.Path {
			old, isNew = x.Sections, false
		} else {
			elsewhere = append(elsewhere, x.Sections...)
		}
	}
	if isNew && len(pages) >= maxPages {
		s.bad(w, r, "a storefront has at most 30 pages")
		return
	}
	// The sample/copied flags are the server's: they go when the text was rewritten.
	p.Sections = keepFlags(old, elsewhere, p.Sections, langs)
	p.ID, p.StorefrontID = 0, f.ID
	saved, err := s.st.SaveStorefrontPage(ctx, &p)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, test := range abChanged(old, saved.Sections) {
		_ = s.st.ResetAB(ctx, f.ID, test) // other texts: the counts of the old ones say nothing about them
	}
	d, err := s.check(ctx, f)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.changed()
	httpx.JSON(w, http.StatusOK, map[string]any{"page": saved, "distinct": d})
}

func (s *Service) deletePage(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	path := pagePath(r.PathValue("path"))
	if path == "" {
		s.bad(w, r, "the home page stays")
		return
	}
	if err := s.st.DeleteStorefrontPage(r.Context(), f.ID, path); err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.check(r.Context(), f); err != nil {
		s.log.Warn("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
	}
	s.changed()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) orderPages(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	var in struct {
		Paths []string `json:"paths"`
	}
	if err := decode(w, r, &in, 1<<14); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	if len(in.Paths) > maxPages+1 {
		s.bad(w, r, "too many paths")
		return
	}
	paths := make([]string, len(in.Paths))
	for i, p := range in.Paths {
		paths[i] = pagePath(p)
	}
	if err := s.st.OrderStorefrontPages(r.Context(), f.ID, paths); err != nil {
		s.fail(w, r, err)
		return
	}
	s.changed()
	w.WriteHeader(http.StatusNoContent)
}
