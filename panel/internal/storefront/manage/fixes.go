package manage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// One-click fixes of the content checks (findings.go): POST
// /storefronts/{id}/fix {"code", "page", "section", "field", "lang",
// "action"} – the finding as the health check gave it and one of its fixes –
// or {"all": true}, every finding's safe fix. Every action is deterministic
// in what it changes and idempotent: a finding that is gone is not fixed
// again. The storefront is checked again; the answer is the editor's, with
// how many fixes were applied.
//
// The actions:
//
//	relink        a broken link points to an existing page (a call to action to the plans)
//	drop_asset    a field that shows a deleted upload shows nothing
//	hero_gradient the hero without an image draws a gradient
//	hero_art      the hero gets the storefront's brand art as its image
//	add_page      the missing page is added from the theme's preset (terms and privacy from the copy bank) or switched on
//	shorten       a search engine text is cut at a word to the length shown
//	hide_section  the posts or reviews section is hidden until there is something to show
//	fill          the section (or the page's title and description) written from the copy bank
//	fill_lang     only the texts missing in the finding's languages written from the copy bank
//	keep_text     the sample or copied mark is taken off: the owner has read the text and keeps it

// fixActions are the actions a fix may ask for.
var fixActions = []string{"relink", "drop_asset", "hero_gradient", "hero_art", "add_page", "shorten", "hide_section", "fill", "fill_lang", "keep_text"}

// Rewriter writes the words of a storefront's sections and pages: every text
// anew (lang ""), or only the texts missing in the given languages
// (comma-separated) – what is there stays. A section keeps its images, links
// and settings, and a rewritten one (lang "") loses its sample and copied
// marks. false: nothing could be written.
//
// The text-producing fixes go through it and nothing else. The only one
// today is the copy bank's (bankRewriter); externalRewriter is where another
// can be plugged in later.
type Rewriter interface {
	Section(sec store.SFSection, lang string) (store.SFSection, bool)
	Heads(p store.StorefrontPage, lang string) (store.StorefrontPage, bool)
}

// externalRewriter is the hook for a rewriter outside the panel (a language
// model reached with the operator's own key): when it returns one, the fixes
// write with it instead of the copy bank, and the editor does not change. It
// is nil – no such rewriter exists, and none is to be added without the
// owner's decision. Legal pages are never written by it (add_page takes them
// from the copy bank).
var externalRewriter func(f *store.Storefront) Rewriter

// bankRewriter is the copy bank as a Rewriter: the storefront's writer (its
// name, theme, audience and tone), told what the site already says.
type bankRewriter struct {
	f     *store.Storefront
	write func(langs []string) (*storefront.Writer, error)
	avoid []store.StorefrontPage
	all   *storefront.Writer
}

func (b *bankRewriter) writer(langs []string) *storefront.Writer {
	if langs == nil && b.all != nil {
		return b.all
	}
	ls := langs
	if ls == nil {
		ls = storefront.LangsOf(b.f)
	}
	w, err := b.write(ls)
	if err != nil {
		return nil
	}
	w.AvoidPages(b.avoid, b.f.Name)
	if langs == nil {
		b.all = w
	}
	return w
}

func (b *bankRewriter) Section(sec store.SFSection, lang string) (store.SFSection, bool) {
	if lang == "" {
		w := b.writer(nil)
		return sec, w != nil && w.FillSection(&sec)
	}
	changed := false
	for _, l := range strings.Split(lang, ",") {
		w := b.writer([]string{l})
		if w == nil {
			continue
		}
		cp := sec
		if !w.FillSection(&cp) {
			continue
		}
		var ok bool
		if sec, ok = storefront.FillMissing(sec, cp, l); ok {
			changed = true
		}
	}
	return sec, changed
}

func (b *bankRewriter) Heads(p store.StorefrontPage, lang string) (store.StorefrontPage, bool) {
	if lang == "" {
		w := b.writer(nil)
		return p, w != nil && w.Heads(&p)
	}
	changed := false
	for _, l := range strings.Split(lang, ",") {
		w := b.writer([]string{l})
		cp := p
		if w == nil || !w.Heads(&cp) {
			continue
		}
		var a, c bool
		p.Title, a = storefront.FillMissingL(p.Title, cp.Title, l)
		p.Description, c = storefront.FillMissingL(p.Description, cp.Description, l)
		changed = changed || a || c
	}
	return p, changed
}

// fixer applies fixes to a storefront and its pages in memory and notes what
// changed; the handler saves it.
type fixer struct {
	st *contentState
	rw Rewriter
	// legal is the copy bank's terms or privacy page.
	legal func(path string) (store.StorefrontPage, bool)
	// art stores the storefront's brand art as an upload and returns its path.
	art func() (string, error)

	front bool            // the storefront's fields changed
	pages map[string]bool // the paths of the pages that changed (or are new)
}

var (
	errCannotFix    = errors.New("this fix does not apply to the finding")
	errTooManyPages = errors.New("a storefront has at most 30 pages")
)

// fixRequest is a finding as the health check gave it, and the fix wanted.
type fixRequest struct {
	Code    string  `json:"code"`
	Page    *string `json:"page"`
	Section string  `json:"section"`
	Field   string  `json:"field"`
	Lang    string  `json:"lang"`
	Action  string  `json:"action"`
	All     bool    `json:"all"`
}

// run applies the fix asked for to the findings it names – or, all, the safe
// fix of every finding that has one – and returns how many were applied. A
// finding that is not there (any more) is nothing to do.
func (x *fixer) run(items []HealthItem, req fixRequest) (int, error) {
	n := 0
	if req.All {
		for _, it := range items {
			if it.Safe == "" {
				continue
			}
			ok, err := x.apply(it, it.Safe)
			if err != nil && !errors.Is(err, errCannotFix) {
				return n, err
			}
			if ok {
				n++
			}
		}
		return n, nil
	}
	want := itemKey(HealthItem{Code: req.Code, Page: req.Page, Section: req.Section, Field: req.Field, Lang: req.Lang})
	for _, it := range items {
		if itemKey(it) != want || (it.Level == "ok" && len(it.Fixes) == 0) {
			continue
		}
		if !slices.Contains(it.Fixes, req.Action) {
			return n, errCannotFix
		}
		ok, err := x.apply(it, req.Action)
		if err != nil {
			return n, err
		}
		if ok {
			n++
		}
	}
	return n, nil
}

// page returns the page of a finding (nil: none or not found).
func (x *fixer) page(path *string) *store.StorefrontPage {
	if path == nil {
		return nil
	}
	for i := range x.st.Pages {
		if x.st.Pages[i].Path == *path {
			return &x.st.Pages[i]
		}
	}
	return nil
}

// section returns the page and the section of a finding.
func (x *fixer) section(it HealthItem) (*store.StorefrontPage, *store.SFSection) {
	p := x.page(it.Page)
	if p == nil || it.Section == "" {
		return p, nil
	}
	for i := range p.Sections {
		if p.Sections[i].ID == it.Section {
			return p, &p.Sections[i]
		}
	}
	return p, nil
}

// editAs changes the data of a section as its type's struct.
func editAs[T any](sec *store.SFSection, fn func(*T)) bool {
	v, err := storefront.Decode(*sec)
	if err != nil {
		return false
	}
	d, ok := v.(*T)
	if !ok {
		return false
	}
	fn(d)
	raw, err := json.Marshal(d)
	if err != nil {
		return false
	}
	sec.Data = raw
	return true
}

// apply takes one action on one finding. It reports whether it changed
// anything; errCannotFix: the action does not fit the finding.
func (x *fixer) apply(it HealthItem, action string) (bool, error) {
	f := x.st.F
	p, sec := x.section(it)
	touch := func() bool {
		if p != nil {
			x.pages[p.Path] = true
		}
		return true
	}
	switch action {
	case "relink":
		to := relinkTo(f, x.st.Pages, it)
		switch {
		case to == "":
			return false, errCannotFix
		case it.Field == "legal.terms_url":
			f.Legal.TermsURL, x.front = to, true
		case it.Field == "legal.privacy_url":
			f.Legal.PrivacyURL, x.front = to, true
		case it.Field == "legal.imprint_url":
			f.Legal.ImprintURL, x.front = to, true
		case it.Field == "announcement":
			f.Options.Announcement.Link, x.front = to, true
		case sec == nil:
			return false, errCannotFix
		case it.Field == "cta_url":
			return editAs(sec, func(h *storefront.Hero) { h.CTATarget, h.CTAURL = to, "" }) && touch(), nil
		case it.Field == "url":
			return editAs(sec, func(c *storefront.CTA) { c.Target, c.URL = to, "" }) && touch(), nil
		default: // a link in a rich text
			return editAs(sec, func(r *storefront.RichText) {
				for l, h := range r.HTML {
					r.HTML[l] = strings.ReplaceAll(h, `href="`+it.Field+`"`, `href="`+to+`"`)
				}
			}) && touch(), nil
		}
		return true, nil

	case "drop_asset":
		switch it.Field {
		case "logo":
			f.Logo = ""
		case "logo_dark":
			f.LogoDark = ""
		case "favicon":
			f.Favicon = ""
		case "og_image":
			f.OGImage = ""
		default:
			if sec == nil {
				return false, errCannotFix
			}
			data, ok := dropPath(sec.Data, it.Field)
			if !ok {
				return false, nil
			}
			sec.Data = data
			return touch(), nil
		}
		x.front = true
		return true, nil

	case "hero_gradient", "hero_art":
		if sec == nil || sec.Type != "hero" {
			return false, errCannotFix
		}
		if action == "hero_gradient" {
			return editAs(sec, func(h *storefront.Hero) { h.Style = "gradient" }) && touch(), nil
		}
		path, err := x.art()
		if err != nil {
			return false, err
		}
		x.st.Assets[path] = true
		return editAs(sec, func(h *storefront.Hero) { h.Image = path }) && touch(), nil

	case "add_page":
		if it.Page == nil {
			return false, errCannotFix
		}
		return x.addPage(*it.Page)

	case "shorten":
		max := seoDescMax
		if strings.HasSuffix(it.Field, "title") {
			max = seoTitleMax
		}
		var m map[string]string
		switch it.Field {
		case "seo.title":
			m = f.SEO.Title
		case "seo.description":
			m = f.SEO.Description
		case "title", "description":
			if p == nil {
				return false, errCannotFix
			}
			m = p.Title
			if it.Field == "description" {
				m = p.Description
			}
		default:
			return false, errCannotFix
		}
		if m == nil || m[it.Lang] == "" {
			return false, nil
		}
		short := shorten(m[it.Lang], max)
		if short == m[it.Lang] {
			return false, nil
		}
		m[it.Lang] = short
		if p != nil {
			return touch(), nil
		}
		x.front = true
		return true, nil

	case "hide_section":
		if sec == nil {
			return false, errCannotFix
		}
		if sec.Hidden {
			return false, nil
		}
		sec.Hidden = true
		return touch(), nil

	case "fill", "fill_lang":
		lang := ""
		if action == "fill_lang" {
			lang = it.Lang
		}
		if sec != nil {
			out, ok := x.rw.Section(*sec, lang)
			if !ok {
				return false, nil
			}
			*sec = out
			return touch(), nil
		}
		if p == nil || it.Section != "" {
			return false, errCannotFix
		}
		out, ok := x.rw.Heads(*p, lang)
		if !ok {
			return false, nil
		}
		*p = out
		return touch(), nil

	case "keep_text":
		if sec == nil {
			return false, errCannotFix
		}
		if !sec.Sample && !sec.Copied {
			return false, nil
		}
		sec.Sample, sec.Copied = false, false
		return touch(), nil
	}
	return false, errCannotFix
}

// addPage adds a needed page that is missing (findings.go: neededPages), or
// switches it on when it is there but off. Terms and privacy come from the
// copy bank and are linked from the checkout when no link is set; the FAQ
// and contact page are the theme's preset written for the storefront.
func (x *fixer) addPage(need string) (bool, error) {
	f := x.st.F
	if hasPage(f, x.st.Pages, need) {
		return false, nil
	}
	for i := range x.st.Pages {
		p := &x.st.Pages[i]
		if p.Path == need || (p.Kind == need && need != "terms" && need != "privacy") {
			p.Enabled = true
			x.pages[p.Path] = true
			x.linkLegal(need, p.Path)
			return true, nil
		}
	}
	if len(x.st.Pages) >= maxPages {
		return false, errTooManyPages
	}
	var page store.StorefrontPage
	switch need {
	case "terms", "privacy":
		lp, ok := x.legal(need)
		if !ok {
			return false, errCopyBank
		}
		page = lp
	default:
		found := false
		for _, sp := range storefront.SamplePages(f.ThemeID, f.Langs, f.Audience) {
			if sp.Kind == need {
				page, found = sp, true
				break
			}
		}
		if !found {
			return false, errCannotFix
		}
		if p, ok := x.rw.Heads(page, ""); ok {
			page = p
		}
		for i := range page.Sections {
			if sec, ok := x.rw.Section(page.Sections[i], ""); ok {
				page.Sections[i] = sec
			}
		}
	}
	page.ID, page.StorefrontID, page.Enabled, page.SortOrder = 0, f.ID, true, len(x.st.Pages)+1
	x.st.Pages = append(x.st.Pages, page)
	x.pages[page.Path] = true
	x.linkLegal(need, page.Path)
	return true, nil
}

// linkLegal links a legal page from the checkout when no link is set.
func (x *fixer) linkLegal(need, path string) {
	f := x.st.F
	switch {
	case need == "terms" && f.Legal.TermsURL == "":
		f.Legal.TermsURL, x.front = "/"+path, true
	case need == "privacy" && f.Legal.PrivacyURL == "":
		f.Legal.PrivacyURL, x.front = "/"+path, true
	}
}

// dropPath takes an upload out of a section's data: a field that is the
// path becomes empty, an image in a rich text goes.
func dropPath(data []byte, path string) ([]byte, bool) {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return data, false
	}
	img := regexp.MustCompile(`<img[^>]*` + regexp.QuoteMeta(path) + `[^>]*>`)
	changed := false
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			if strings.Contains(x, path) {
				changed = true
				if x == path {
					return ""
				}
				return strings.ReplaceAll(img.ReplaceAllString(x, ""), path, "")
			}
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
		case map[string]any:
			for k := range x {
				x[k] = walk(x[k])
			}
		}
		return v
	}
	v = walk(v)
	if !changed {
		return data, false
	}
	out, err := json.Marshal(v)
	if err != nil {
		return data, false
	}
	return out, true
}

// fix: POST /storefronts/{id}/fix (see the top of the file).
func (s *Service) fix(w http.ResponseWriter, r *http.Request) {
	f, a, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	if f.Status == "disabled" {
		httpx.Error(w, r, s.b, http.StatusConflict, "error.conflict")
		return
	}
	var req fixRequest
	if err := decode(w, r, &req, 8<<10); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	if !req.All && !in(fixActions, req.Action) {
		s.bad(w, r, "action: unknown fix")
		return
	}
	n, err := s.applyFix(r.Context(), f, a, req)
	switch {
	case errors.Is(err, errCannotFix), errors.Is(err, errTooManyPages):
		s.bad(w, r, err.Error())
		return
	case err != nil:
		s.failFill(w, r, err)
		return
	}
	s.changed()
	s.answerDetail(w, r, f, map[string]any{"applied": n})
}

// applyFix applies a fix request to a storefront, saves what changed and
// checks the storefront again; it returns how many fixes were applied.
func (s *Service) applyFix(ctx context.Context, f *store.Storefront, a actor, req fixRequest) (int, error) {
	pages, err := s.st.StorefrontPages(ctx, f.ID, false)
	if err != nil {
		return 0, err
	}
	before := map[string][]store.SFSection{}
	for _, p := range pages {
		before[p.Path] = append([]store.SFSection(nil), p.Sections...)
	}
	cs, err := s.contentState(ctx, f, pages)
	if err != nil {
		return 0, err
	}
	x, err := s.fixerFor(ctx, f, a, &cs)
	if err != nil {
		return 0, err
	}
	n, err := x.run(contentFindings(cs), req)
	if err != nil {
		return n, err
	}
	if x.front {
		saved, err := s.st.SaveStorefront(ctx, f)
		if err != nil {
			return n, err
		}
		*f = *saved
	}
	for i := range cs.Pages {
		p := &cs.Pages[i]
		if !x.pages[p.Path] {
			continue
		}
		clean, err := storefront.Clean(p.Sections)
		if err != nil {
			return n, err
		}
		p.Sections, p.StorefrontID = clean, f.ID // stored as an edit would store them
		saved, err := s.st.SaveStorefrontPage(ctx, p)
		if err != nil {
			return n, err
		}
		for _, test := range abChanged(before[p.Path], saved.Sections) {
			_ = s.st.ResetAB(ctx, f.ID, test)
		}
	}
	_, err = s.check(ctx, f)
	return n, err
}

// fixerFor returns the fixer of a storefront: the external rewriter when one
// is plugged in, else the copy bank's.
func (s *Service) fixerFor(ctx context.Context, f *store.Storefront, a actor, cs *contentState) (*fixer, error) {
	w, email, err := s.writerFor(ctx, f, a)
	if err != nil {
		return nil, err
	}
	var rw Rewriter = &bankRewriter{f: f, avoid: cs.Pages, write: func(langs []string) (*storefront.Writer, error) {
		return s.writer(f.Name, email, f.ThemeID, f.Audience, langs)
	}}
	if externalRewriter != nil {
		if ext := externalRewriter(f); ext != nil {
			rw = ext
		}
	}
	return &fixer{st: cs, rw: rw, pages: map[string]bool{},
		legal: func(path string) (store.StorefrontPage, bool) {
			for _, p := range w.LegalPages(0) {
				if p.Path == path {
					return p, true
				}
			}
			return store.StorefrontPage{}, false
		},
		art: func() (string, error) { return s.brandArt(ctx, f, cs.Assets) },
	}, nil
}

// brandArt stores the storefront's brand art (storefront.HeroArtFor) as a
// hero upload and returns its path; the same art is stored once.
func (s *Service) brandArt(ctx context.Context, f *store.Storefront, have map[string]bool) (string, error) {
	svg := storefront.HeroArtFor(f.ThemeID, f.Tokens, f.ID)
	sum := sha256.Sum256(svg)
	name := hex.EncodeToString(sum[:])[:32] + ".svg"
	path := "/sf/media/" + f.Slug + "/" + name
	if err := s.writeMedia(f.Slug, name, svg); err != nil {
		return "", err
	}
	if have[path] {
		return path, nil
	}
	if _, err := s.st.AddStorefrontAsset(ctx, store.StorefrontAsset{StorefrontID: f.ID, Path: path, Kind: "hero",
		Width: storefront.HeroArtW, Height: storefront.HeroArtH, Bytes: len(svg)}); err != nil && !errors.Is(err, store.ErrConflict) {
		return "", err
	}
	return path, nil
}
