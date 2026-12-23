package manage

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// The editor's words from the copy bank: a section or a page that is added
// comes written, a section's text can be shuffled, and a finding of the
// distinctness check can be rewritten. The first three only answer – the
// editor puts what it gets into the page and saves it as any edit; a
// rewrite saves the pages and checks the storefront again.

// siteWriter is the writer of a storefront that knows its texts: what a new
// section or page says does not repeat what the site already says.
func (s *Service) siteWriter(ctx context.Context, f *store.Storefront, a actor) (*storefront.Writer, []store.StorefrontPage, error) {
	wr, _, err := s.writerFor(ctx, f, a)
	if err != nil {
		return nil, nil, err
	}
	pages, err := s.st.StorefrontPages(ctx, f.ID, false)
	if err != nil {
		return nil, nil, err
	}
	wr.AvoidPages(pages, f.Name)
	return wr, pages, nil
}

// sampleSection: GET /storefronts/{id}/sections/sample?type=hero – a section
// of the type written for the storefront, in each of its languages.
func (s *Service) sampleSection(w http.ResponseWriter, r *http.Request) {
	f, a, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	typ := r.URL.Query().Get("type")
	if !in(storefront.SectionTypes, typ) {
		s.bad(w, r, "type: unknown section type")
		return
	}
	wr, _, err := s.siteWriter(r.Context(), f, a)
	if err != nil {
		s.failFill(w, r, err)
		return
	}
	sec, err := wr.Section(typ)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"section": sec})
}

// shuffleSection: POST /storefronts/{id}/sections/shuffle {"section": {…}} –
// the section as the editor has it, with other words; its images, links and
// settings stay.
func (s *Service) shuffleSection(w http.ResponseWriter, r *http.Request) {
	f, a, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	var in struct {
		Section store.SFSection `json:"section"`
	}
	if err := decode(w, r, &in, 1<<20); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	sec := in.Section
	if _, err := storefront.Decode(sec); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	wr, _, err := s.siteWriter(r.Context(), f, a)
	if err != nil {
		s.failFill(w, r, err)
		return
	}
	if !wr.Shuffle(&sec) {
		s.bad(w, r, "the section cannot be read")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"section": sec})
}

// samplePage: GET /storefronts/{id}/pages/sample?kind=faq – a new page of the
// kind with its sections, written for the storefront (the editor gives it its
// path and saves it).
func (s *Service) samplePage(w http.ResponseWriter, r *http.Request) {
	f, a, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	kind := r.URL.Query().Get("kind")
	if !in(storefront.PageKinds, kind) {
		s.bad(w, r, "kind: unknown page kind")
		return
	}
	wr, _, err := s.siteWriter(r.Context(), f, a)
	if err != nil {
		s.failFill(w, r, err)
		return
	}
	p, err := wr.Page(kind)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"page": p})
}

// rewrite: POST /storefronts/{id}/rewrite {"code", "page", "section", "other",
// "detail"} – a finding of the distinctness check, as the check gave it,
// rewritten from the copy bank: the section it names, else the page (its
// sections, title and description), else – a finding about the whole site –
// every page but the legal ones; a title found elsewhere gets a new title
// and description (the page's, or the site's). The new words avoid the storefront the finding
// names. The storefront is checked again; the answer is the editor's.
func (s *Service) rewrite(w http.ResponseWriter, r *http.Request) {
	f, a, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	if f.Status == "disabled" {
		httpx.Error(w, r, s.b, http.StatusConflict, "error.conflict")
		return
	}
	var in store.SFReason
	if err := decode(w, r, &in, 4<<10); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	if !storefront.Rewritable(in.Code) {
		s.bad(w, r, "code: this finding is not fixed by new words")
		return
	}
	ctx := r.Context()
	wr, pages, err := s.siteWriter(ctx, f, a)
	if err != nil {
		s.failFill(w, r, err)
		return
	}
	if err := s.avoidOther(ctx, f, wr, in.Other); err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.rewriteFinding(ctx, f, wr, pages, in); err != nil {
		if errors.Is(err, errNothing) {
			s.bad(w, r, err.Error())
			return
		}
		s.fail(w, r, err)
		return
	}
	if _, err := s.check(ctx, f); err != nil {
		s.fail(w, r, err)
		return
	}
	s.changed()
	s.get(w, r)
}

var errNothing = errors.New("the finding names nothing that can be rewritten")

// avoidOther tells the writer the texts of the storefront a finding names.
func (s *Service) avoidOther(ctx context.Context, f *store.Storefront, wr *storefront.Writer, other string) error {
	if other == "" {
		return nil
	}
	list, err := s.st.ListStorefronts(ctx, store.StorefrontFilter{NotClosed: true, ExcludeIDs: []int64{f.ID}})
	if err != nil {
		return err
	}
	for i := range list {
		if list[i].Name != other {
			continue
		}
		op, err := s.st.StorefrontPages(ctx, list[i].ID, false)
		if err != nil {
			return err
		}
		wr.AvoidPages(op, list[i].Name)
	}
	return nil
}

// rewriteFinding writes and saves what a finding is about (rewrite).
func (s *Service) rewriteFinding(ctx context.Context, f *store.Storefront, wr *storefront.Writer, pages []store.StorefrontPage, in store.SFReason) error {
	if in.Code == "same_title" && strings.HasPrefix(in.Detail, "site ") {
		f.SEO = wr.SEO()
		saved, err := s.st.SaveStorefront(ctx, f)
		if err != nil {
			return err
		}
		*f = *saved
		return nil
	}
	whole := in.Code == "text_overlap" && in.Page == "" && in.Sect == "" && strings.HasPrefix(in.Detail, "site ")
	done := false
	for i := range pages {
		p := &pages[i]
		switch {
		case whole && storefront.LegalPage(f, p.Path):
			continue
		case !whole && p.Path != in.Page:
			continue
		case in.Sect != "" && !hasSection(p, in.Sect):
			continue
		}
		old := append([]store.SFSection(nil), p.Sections...)
		if in.Code == "same_title" { // the page's title or description: only those
			if !wr.Heads(p) {
				continue
			}
		} else if !wr.Rewrite(p, in.Sect, in.Sect == "") {
			continue
		}
		clean, err := storefront.Clean(p.Sections)
		if err != nil {
			return err
		}
		p.Sections = clean
		saved, err := s.st.SaveStorefrontPage(ctx, p)
		if err != nil {
			return err
		}
		for _, test := range abChanged(old, saved.Sections) {
			_ = s.st.ResetAB(ctx, f.ID, test)
		}
		done = true
	}
	if !done {
		return errNothing
	}
	return nil
}

func hasSection(p *store.StorefrontPage, id string) bool {
	for _, sec := range p.Sections {
		if sec.ID == id {
			return true
		}
	}
	return false
}
