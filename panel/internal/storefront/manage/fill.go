package manage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// Demo content: a storefront that is new, empty or still half sample text
// is filled from its theme and the copy bank – every standard page, the
// legal pages, a few posts and reviews to show what those look like, a
// picture of the demo set where the hero shows one. What the owner wrote
// stays, unless the pages are asked to be made again from the theme.

// standardPaths are the pages a storefront is filled with (the theme's
// sample pages; terms and privacy come from the copy bank).
var standardPaths = map[string]bool{"": true, "pricing": true, "faq": true, "devices": true, "contact": true, "channels": true}

// How much demo content a new storefront gets.
const (
	demoPosts      = 3
	demoReviewsMin = 4
	demoReviewsMax = 6
)

// errCopyBank: the copy bank cannot be read – no storefront can be written.
var errCopyBank = errors.New("copy bank")

// writerFor returns the copy bank's writer for a storefront, and the address
// of the account that asked (the support address of a new storefront).
func (s *Service) writerFor(ctx context.Context, f *store.Storefront, a actor) (*storefront.Writer, string, error) {
	email := ""
	if a.id != nil {
		if ad, err := s.st.AdminByID(ctx, *a.id); err == nil {
			email = ad.Email
		}
	}
	w, err := s.writer(f.Name, email, f.ThemeID, f.Audience, f.Langs)
	if err != nil {
		return nil, email, fmt.Errorf("%w: %v", errCopyBank, err)
	}
	return w, email, nil
}

// failFill answers an error of writing a storefront: a copy bank that cannot
// be read says so, the rest as any other error.
func (s *Service) failFill(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errCopyBank) {
		s.log.Error("log.sf_job_failed", "job", "copy bank", "error", err.Error())
		httpx.Error(w, r, s.b, http.StatusInternalServerError, "error.sf_copy_bank", "detail", err.Error())
		return
	}
	s.fail(w, r, err)
}

// fill: POST /storefronts/{id}/fill {"replace": false} – the missing standard
// pages from the theme, the sections that still carry sample or copied text
// (or none) rewritten, the legal pages, demo posts and reviews when there are
// none, the logo, site texts and support hours when they are empty. With
// replace the standard pages are made again from the theme (the legal and
// custom pages stay).
func (s *Service) fill(w http.ResponseWriter, r *http.Request) {
	f, a, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	if f.Status == "disabled" {
		httpx.Error(w, r, s.b, http.StatusConflict, "error.conflict")
		return
	}
	var in struct {
		Replace bool `json:"replace"`
	}
	if err := decode(w, r, &in, 1<<10); err != nil && !errors.Is(err, io.EOF) {
		s.bad(w, r, err.Error())
		return
	}
	ctx := r.Context()
	if err := s.fillDemo(ctx, f, a, in.Replace); err != nil {
		s.failFill(w, r, err)
		return
	}
	if _, err := s.check(ctx, f); err != nil {
		s.fail(w, r, err)
		return
	}
	s.changed()
	s.get(w, r)
}

// fillDemo writes the demo content of a storefront (fill).
func (s *Service) fillDemo(ctx context.Context, f *store.Storefront, a actor, replace bool) error {
	w, email, err := s.writerFor(ctx, f, a)
	if err != nil {
		return err
	}
	if err := s.writePages(ctx, f, w, replace); err != nil {
		return err
	}
	if err := s.addLegal(ctx, f, w); err != nil {
		return err
	}
	if err := s.addDemoContent(ctx, f, w); err != nil {
		return err
	}
	if err := s.heroImage(ctx, f); err != nil {
		return err
	}
	return s.identity(ctx, f, w, email)
}

// writePages fills the standard pages of a storefront from its theme's
// samples: a missing one is added, an existing one gets what it lacks
// (Writer.FillGaps) or – replace – is made again (it keeps whether it is
// switched on). Other pages of the storefront get what they lack as well,
// the legal ones excepted.
func (s *Service) writePages(ctx context.Context, f *store.Storefront, w *storefront.Writer, replace bool) error {
	pages, err := s.st.StorefrontPages(ctx, f.ID, false)
	if err != nil {
		return err
	}
	have := map[string]*store.StorefrontPage{}
	for i := range pages {
		have[pages[i].Path] = &pages[i]
	}
	count := len(pages)
	save := func(p *store.StorefrontPage) error {
		clean, err := storefront.Clean(p.Sections)
		if err != nil {
			return err
		}
		p.Sections, p.StorefrontID = clean, f.ID // stored as an edit would store them
		_, err = s.st.SaveStorefrontPage(ctx, p)
		return err
	}
	for _, p := range storefront.SamplePages(f.ThemeID, f.Langs, f.Audience) {
		old := have[p.Path]
		switch {
		case old != nil && !replace:
			continue // below, with the other pages
		case old == nil && count >= maxPages:
			continue
		case old == nil:
			count++
			p.SortOrder = 0 // after the pages there are
		default:
			p.Enabled = old.Enabled
		}
		w.Fill(&p)
		w.ShuffleHome(&p)
		if err := save(&p); err != nil {
			return err
		}
		delete(have, p.Path)
	}
	copied, err := s.copiedHeads(ctx, f)
	if err != nil {
		return err
	}
	for _, p := range have {
		if storefront.LegalPage(f, p.Path) {
			continue
		}
		if w.FillGaps(p, copied(p)) {
			if err := save(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// copiedHeads returns a test "does this page still carry the title or the
// description of the storefront it was copied from" (a template, a
// duplicated storefront): those are rewritten like copied sections.
func (s *Service) copiedHeads(ctx context.Context, f *store.Storefront) (func(*store.StorefrontPage) bool, error) {
	if f.CopiedFrom == nil {
		return func(*store.StorefrontPage) bool { return false }, nil
	}
	src, err := s.st.StorefrontPages(ctx, *f.CopiedFrom, false)
	if err != nil {
		return nil, err
	}
	by := map[string]*store.StorefrontPage{}
	for i := range src {
		by[src[i].Path] = &src[i]
	}
	same := func(a, b map[string]string) bool { return len(a) > 0 && maps.Equal(a, b) }
	return func(p *store.StorefrontPage) bool {
		o := by[p.Path]
		return o != nil && (same(p.Title, o.Title) || same(p.Description, o.Description))
	}, nil
}

// rewriteCopied writes new texts into the pages a storefront took over from
// its template: the build of the pages stays, the words become its own (the
// legal pages keep the template's text).
func (s *Service) rewriteCopied(ctx context.Context, f *store.Storefront, w *storefront.Writer) error {
	pages, err := s.st.StorefrontPages(ctx, f.ID, false)
	if err != nil {
		return err
	}
	for i := range pages {
		p := &pages[i]
		if storefront.LegalPage(f, p.Path) {
			continue
		}
		w.Fill(p)
		if clean, err := storefront.Clean(p.Sections); err == nil {
			p.Sections = clean
		}
		if _, err := s.st.SaveStorefrontPage(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// addLegal gives a storefront terms and privacy pages when it has none, and
// links the ones it has from the checkout when no link is set yet.
func (s *Service) addLegal(ctx context.Context, f *store.Storefront, w *storefront.Writer) error {
	pages, err := s.st.StorefrontPages(ctx, f.ID, false)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, p := range pages {
		have[p.Path] = true
	}
	link := func(path string) {
		switch path {
		case "terms":
			if f.Legal.TermsURL == "" {
				f.Legal.TermsURL = "/terms"
			}
		case "privacy":
			if f.Legal.PrivacyURL == "" {
				f.Legal.PrivacyURL = "/privacy"
			}
		}
	}
	count := len(pages)
	for _, p := range w.LegalPages(0) {
		if have[p.Path] {
			link(p.Path)
			continue
		}
		if count >= maxPages {
			continue
		}
		p.StorefrontID, p.SortOrder = f.ID, 0
		if clean, err := storefront.Clean(p.Sections); err == nil {
			p.Sections = clean
		}
		if _, err := s.st.SaveStorefrontPage(ctx, &p); err != nil {
			return err
		}
		count++
		link(p.Path)
	}
	return nil
}

// addDemoContent gives a storefront without posts a few demo posts of the
// post bank in each of its languages, and one without reviews a few demo
// reviews. Both are marked as sample: the preview shows them, the live site
// never does.
func (s *Service) addDemoContent(ctx context.Context, f *store.Storefront, w *storefront.Writer) error {
	posts, reviews, err := s.st.HasPostsOrReviews(ctx, f.ID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if !posts {
		if _, err := s.saveSamplePosts(ctx, f, w.SamplePosts(demoPosts), now.Add(-2*24*time.Hour)); err != nil {
			return err
		}
	}
	if !reviews {
		for i, r := range w.SampleReviews(w.N(demoReviewsMin, demoReviewsMax), f.DefaultLang) {
			token, err := randomToken()
			if err != nil {
				return err
			}
			sum := sha256.Sum256([]byte(token))
			at := now.Add(-time.Duration(1+i*4) * 24 * time.Hour)
			if err := s.st.AddSampleReview(ctx, f.ID, r.Stars, r.Name, r.Text, r.Lang, hex.EncodeToString(sum[:]), at); err != nil {
				return err
			}
		}
	}
	return nil
}

// saveSamplePosts stores demo posts of the post bank, published and marked
// as sample: the first post dated newest, the next ones a few days before
// (one date for all languages of a post).
func (s *Service) saveSamplePosts(ctx context.Context, f *store.Storefront, list []storefront.SamplePost, newest time.Time) ([]store.StorefrontPost, error) {
	out := []store.StorefrontPost{}
	nth := map[string]int{}
	for _, sp := range list {
		if _, ok := nth[sp.Slug]; !ok {
			nth[sp.Slug] = len(nth)
		}
		at := newest.Add(-time.Duration(nth[sp.Slug]*5) * 24 * time.Hour)
		p := store.StorefrontPost{StorefrontID: f.ID, Kind: sp.Kind, Slug: sp.Slug, Lang: sp.Lang, Title: sp.Title, Summary: sp.Summary, Body: sp.Body,
			Status: "published", PublishedAt: &at, Sample: true}
		if err := cleanPost(&p, f, nil); err != nil {
			continue // a language the storefront does not have, a text too long: left out
		}
		saved, err := s.st.SaveStorefrontPost(ctx, p)
		if errors.Is(err, store.ErrConflict) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, *saved)
	}
	return out, nil
}

// addSamplePost: POST /storefronts/{id}/posts/sample – one more demo post of
// the post bank, one the storefront does not have yet, in each of its
// languages (marked as sample, like the posts of fill). 409 when it has them
// all.
func (s *Service) addSamplePost(w http.ResponseWriter, r *http.Request) {
	f, a, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	ctx := r.Context()
	wr, _, err := s.writerFor(ctx, f, a)
	if err != nil {
		s.failFill(w, r, err)
		return
	}
	have, err := s.st.StorefrontPosts(ctx, f.ID, store.PostFilter{})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	slugs := map[string]bool{}
	for _, p := range have {
		slugs[p.Slug] = true
	}
	list := wr.SamplePostsExcept(1, func(slug string) bool { return slugs[slug] })
	if len(list) == 0 {
		httpx.Error(w, r, s.b, http.StatusConflict, "error.sf_no_sample_post")
		return
	}
	saved, err := s.saveSamplePosts(ctx, f, list, time.Now().UTC())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(saved) == 0 {
		httpx.Error(w, r, s.b, http.StatusConflict, "error.sf_no_sample_post")
		return
	}
	s.changed()
	httpx.JSON(w, http.StatusCreated, saved)
}

// heroImage gives the home page's hero a picture when it shows an image but
// has none: the storefront's demo picture (storefront.DemoHeroFor – one of
// its theme's, the same one every time), stored as an upload is, so the
// owner swaps or deletes it like one. A picture that cannot be stored is
// said in the log and left out: the hero shows the brand art instead.
func (s *Service) heroImage(ctx context.Context, f *store.Storefront) error {
	pages, err := s.st.StorefrontPages(ctx, f.ID, false)
	if err != nil {
		return err
	}
	for i := range pages {
		p := &pages[i]
		if p.Path != "" {
			continue
		}
		at, hero := imageHero(f, p)
		if hero == nil {
			return nil
		}
		path, err := s.addDemoHero(ctx, f)
		if err != nil {
			s.log.Warn("log.sf_job_failed", "job", "hero image of "+f.Slug, "error", err.Error())
			return nil
		}
		hero.Image = path
		if p.Sections[at].Data, err = json.Marshal(hero); err != nil {
			return err
		}
		clean, err := storefront.Clean(p.Sections)
		if err != nil {
			return err
		}
		p.Sections = clean
		_, err = s.st.SaveStorefrontPage(ctx, p)
		return err
	}
	return nil
}

// addDemoHero stores the demo picture of a storefront as a hero image and
// returns its path.
func (s *Service) addDemoHero(ctx context.Context, f *store.Storefront) (string, error) {
	out, ext, width, height, err := readImage(storefront.DemoHeroFor(f.ThemeID, f.ID).WebP, "hero")
	if err != nil {
		return "", err
	}
	rec, _, err := s.storeAsset(ctx, f, "hero", out, ext, width, height)
	if err != nil {
		return "", err
	}
	return rec.Path, nil
}

// imageHero returns the first visible hero of a page when it shows an image
// but has none (nil = it does not).
func imageHero(f *store.Storefront, p *store.StorefrontPage) (int, *storefront.Hero) {
	for i, sec := range p.Sections {
		if sec.Type != "hero" || sec.Hidden {
			continue
		}
		v, err := storefront.Decode(sec)
		if err != nil {
			return 0, nil
		}
		h := v.(*storefront.Hero)
		style := h.Style
		if style == "" {
			style = storefront.Tokens(f.ThemeID, f.Tokens)["hero_style"]
		}
		if style != "image" || h.Image != "" {
			return 0, nil
		}
		return i, h
	}
	return 0, nil
}
