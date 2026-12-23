package site

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/analytics"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// Middleware serves the rendered pages. It runs after the storefront of
// the request is known and before the panel's routes:
//
//   - on a storefront's own host with rendered pages (landing = ssr): the
//     pages, posts, sitemap.xml and robots.txt; /shop leads to the plans;
//     the customer app's pages are kept out of search engines; other hosts
//     of the storefront lead to its main one; a storefront that is not
//     published answers "not available";
//   - on every host: the review form (/review/<token>) and the preview of
//     the panel's editor (/_sf/<slug>/…?preview=<token>).
//
// Everything else goes on to next.
func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if strings.HasPrefix(p, "/_sf/") {
			s.preview(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		var f *store.Storefront
		own := false
		if s.d.Fronts != nil {
			f, own = s.d.Fronts.ForHost(r.Context(), storefront.HostOf(r))
		}
		if strings.HasPrefix(p, "/review/") {
			// the link of a review invitation works on any host of the panel
			if rt := parse(p, nil, ""); rt.Kind == routeReview {
				s.reviewPage(w, r, f, rt.Token)
				return
			}
		}
		if f == nil || !own || f.Landing != "ssr" {
			next.ServeHTTP(w, r)
			return
		}
		langs, def := langsOf(f)
		rt := parse(p, langs, def)
		switch {
		case rt.Kind == routeNone:
			s.passOn(w, r, f, next)
			return
		case rt.Kind == routeRobots:
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "public, max-age=3600")
			_, _ = w.Write(robots(f.PrimaryHost, storefront.Open(f)))
			return
		}
		// one address per page: the storefront's main host
		if f.PrimaryHost != "" && storefront.HostOf(r) != f.PrimaryHost {
			http.Redirect(w, r, httpx.Scheme(r)+"://"+f.PrimaryHost+r.URL.RequestURI(), http.StatusMovedPermanently)
			return
		}
		if !storefront.Open(f) {
			s.closed(w, r, f)
			return
		}
		switch rt.Kind {
		case routeRedirect:
			to := rt.To
			if r.URL.RawQuery != "" {
				to += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, to, http.StatusMovedPermanently)
		case routeSitemap:
			s.sitemap(w, r, f)
		case routePage:
			s.page(w, r, f, rt, next)
		case routePosts, routePost:
			s.posts(w, r, f, rt)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// passOn hands a request of a storefront host to the panel's routes. The
// shop page of the customer app is the plans page here; what stays the
// customer app (checkout, orders, the customer area) is not for search
// engines.
func (s *Service) passOn(w http.ResponseWriter, r *http.Request, f *store.Storefront, next http.Handler) {
	p := strings.TrimSuffix(r.URL.Path, "/")
	first, rest, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
	if first == "shop" && storefront.Open(f) && !r.URL.Query().Has("trial") {
		l := links{def: f.DefaultLang}
		pricing, hasPricing := "", false
		for _, pg := range s.pagesOf(r.Context(), f) {
			if pg.Kind == "pricing" {
				pricing, hasPricing = pg.Path, true
				break
			}
		}
		to := ""
		switch {
		case rest == "":
			to = l.rel("", pricing)
			if !hasPricing {
				to = "/"
			}
		case rest == "faq":
			to = "/"
			for _, pg := range s.pagesOf(r.Context(), f) {
				if pg.Kind == "faq" {
					to = l.rel("", pg.Path)
				}
			}
		case !strings.Contains(rest, "/") && rest != "checkout" && rest != "reseller" && slugRe.MatchString(rest):
			// a category of the shop: its plans on the plans page
			to = l.rel("", pricing) + "#cat-" + rest
		}
		if to != "" {
			// not for ever: a storefront may go back to the shop page
			w.Header().Set("Cache-Control", "max-age=3600")
			http.Redirect(w, r, to, http.StatusMovedPermanently)
			return
		}
	}
	switch first {
	case "shop", "account", "status":
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	}
	next.ServeHTTP(w, r)
}

// pagesOf are the enabled pages of a storefront.
func (s *Service) pagesOf(ctx context.Context, f *store.Storefront) []store.StorefrontPage {
	if s.src == nil {
		return nil
	}
	return s.src.pages(ctx, f)
}

// Register adds the routes that do not depend on the host: the theme files,
// uploaded media and the small API of the pages. (The preview and the
// review form are served by Middleware: their paths would clash with the
// players' /{user}/{password}/{file}.)
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /sf/assets/{file}", s.asset)
	mux.HandleFunc("GET /sf/assets/fonts/{file}", s.asset)
	mux.HandleFunc("GET /sf/assets/thumbs/{file}", s.asset)
	mux.HandleFunc("GET /sf/art/hero.svg", s.art)
	mux.HandleFunc("GET /sf/media/{slug}/{file}", s.media)
	contact := http.HandlerFunc(s.contact)
	if s.d.Altcha != nil {
		contact = s.d.Altcha.Require(s.contact)
	}
	mux.Handle("POST /api/storefront/contact", contact)
	mux.HandleFunc("GET /api/storefront/review/{token}", s.reviewGet)
	mux.HandleFunc("POST /api/storefront/review/{token}", s.reviewPost)
}

// SiteOf names the visitor statistics' site of a request (the hook of
// analytics.Service): a storefront's own, "shop" for the default one.
func SiteOf(r *http.Request) string { return AnalyticsSite(storefront.From(r.Context())) }

// ---- pages ------------------------------------------------------------------------

// pageHeaders are the headers of every rendered page. Scripts and styles
// come from the panel only; nothing is loaded from a third party except
// pictures the catalogue itself links to (channel logos, posters).
func pageHeaders(w http.ResponseWriter, framed bool) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	anc := "'none'"
	if framed { // the preview is shown inside the panel's editor
		anc = "'self'"
		h.Set("X-Frame-Options", "SAMEORIGIN")
	} else {
		h.Set("X-Frame-Options", "DENY")
	}
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors "+anc+
		"; style-src 'self' 'unsafe-inline'; img-src 'self' https: data:; font-src 'self'; connect-src 'self'")
}

const (
	cachePublic  = "public, max-age=300, stale-while-revalidate=3600"
	cachePrivate = "private, no-cache"
	cacheNone    = "no-store"
)

// write sends a rendered page: compressed when the browser takes it, "not
// modified" when it has it already.
func write(w http.ResponseWriter, r *http.Request, c *cached, status int, cache string) {
	pageHeaders(w, false)
	h := w.Header()
	h.Set("Cache-Control", cache)
	h.Add("Vary", "Accept-Encoding")
	if status == http.StatusOK && cache != cacheNone {
		h.Set("ETag", c.etag)
		if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, c.etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	if c.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		h.Set("Content-Length", strconv.Itoa(len(c.gz)))
		w.WriteHeader(status)
		_, _ = w.Write(c.gz)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(c.html)))
	w.WriteHeader(status)
	_, _ = w.Write(c.html)
}

// pack compresses a rendered page and gives it its ETag.
func pack(html []byte, at time.Time) *cached {
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed+2)
	_, _ = zw.Write(html)
	_ = zw.Close()
	sum := sha256.Sum256(html)
	return &cached{html: html, gz: buf.Bytes(), etag: `"` + hex.EncodeToString(sum[:8]) + `"`, at: at}
}

// isBot: a request of no person (the shared expression of the visitor statistics).
func isBot(ua string) bool { return analytics.IsBot(ua) }

// page serves a page of the storefront (or passes on when it has none at
// the path).
func (s *Service) page(w http.ResponseWriter, r *http.Request, f *store.Storefront, rt route, next http.Handler) {
	ctx := r.Context()
	pages := s.pagesOf(ctx, f)
	var pg *store.StorefrontPage
	for i := range pages {
		if pages[i].Path == rt.Path {
			pg = &pages[i]
			break
		}
	}
	if pg == nil {
		if rt.Path == "" {
			s.closed(w, r, f) // a storefront without a home page has nothing to show
			return
		}
		s.passOn(w, r, f, next)
		return
	}
	// A/B: every visitor keeps the variant it saw first
	variant := map[string]string{}
	tests := abTests(pg)
	cache := cachePublic
	if len(tests) > 0 {
		cache = cachePrivate // the page differs per visitor
		have := map[string]string{}
		if c, err := r.Cookie(abCookie); err == nil {
			have = parseAB(c.Value)
		}
		page, keep, changed := assignAB(have, tests, coin)
		variant = page
		// a view of a version is counted once per session, when the page's
		// beacon names it (MarkSeen): a reload or a machine counts nothing
		if changed && !isBot(r.UserAgent()) {
			setABCookie(w, r, keep)
		}
	}
	key := strings.Join([]string{strconv.FormatInt(f.ID, 10), f.UpdatedAt.UTC().Format(time.RFC3339Nano), rt.Lang, "p", rt.Path, formatAB(variant)}, "|")
	c := s.cacheGet(key)
	if c == nil {
		html, err := s.Render(ctx, f, pg, rt.Lang, Options{Variant: variant, Pages: pages})
		if err != nil {
			httpx.Error(w, r, s.b, http.StatusInternalServerError, "error.internal")
			return
		}
		c = pack(html, s.now())
		s.cachePut(key, c)
	}
	write(w, r, c, http.StatusOK, cache)
}

// closed answers for a storefront that takes no visitors (a draft, a closed
// one, one without a home page).
func (s *Service) closed(w http.ResponseWriter, r *http.Request, f *store.Storefront) {
	lang := s.b.Resolve(r.Header.Get("Accept-Language"))
	if !f.HasLang(lang) {
		_, lang = langsOf(f)
	}
	v := s.newView(context.WithoutCancel(r.Context()), f, lang, Options{Pages: []store.StorefrontPage{}})
	v.Kind, v.Title, v.Heading, v.Intro = "gone", f.Name, v.T("closed_title"), v.T("closed_text")
	html, err := s.exec("closed", v)
	if err != nil {
		http.Error(w, "not available", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Retry-After", "3600")
	write(w, r, &cached{html: html}, http.StatusServiceUnavailable, cacheNone)
}

// notFound is the storefront's own "no such page".
func (s *Service) notFound(w http.ResponseWriter, r *http.Request, f *store.Storefront, lang string, o Options) {
	v := s.newView(r.Context(), f, lang, o)
	v.Kind, v.Title, v.Heading, v.Intro = "gone", v.T("notfound_title")+" – "+f.Name, v.T("notfound_title"), v.T("notfound_text")
	v.NotFound = true
	v.Robots = "noindex, nofollow"
	v.finish("", "")
	v.Canonical, v.Alternates, v.LD = "", nil, nil
	html, err := s.exec("doc", v)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	write(w, r, &cached{html: html}, http.StatusNotFound, cacheNone)
}

// ---- posts ------------------------------------------------------------------------

type postsView struct {
	Title string
	Items []postCard
}

type postView struct {
	Title, Summary, Cover, Kind, Date, ISO, BackHref string
	Body                                             template.HTML
}

// renderPosts draws the list of a kind of posts, or one post (nil = there
// is no such post).
func (s *Service) renderPosts(ctx context.Context, f *store.Storefront, rt route, o Options) ([]byte, error) {
	v := s.newView(ctx, f, rt.Lang, o)
	seg := postSegment(rt.PostKind)
	label := v.T("posts_" + rt.PostKind)
	if rt.Kind == routePosts {
		v.Kind, v.Posts = "posts", &postsView{Title: label}
		for _, p := range s.src.posts(ctx, f, rt.PostKind, v.Lang, 100, v.Preview) {
			v.Posts.Items = append(v.Posts.Items, v.postCard(&p))
		}
		v.Title, v.Description = label+" – "+f.Name, v.T("posts_desc_"+rt.PostKind, "name", f.Name)
		v.finish(seg, label)
		return s.exec("doc", v)
	}
	p := s.src.post(ctx, f, rt.PostKind, rt.Slug, v.Lang, v.Preview)
	if p == nil {
		return nil, nil
	}
	c := v.postCard(p)
	v.Kind, v.OGType = "post", "article"
	v.Post = &postView{Title: p.Title, Summary: p.Summary, Cover: c.Cover, Kind: label, Date: c.Date, ISO: c.ISO, BackHref: v.L.rel(v.Lang, seg), Body: richHTML(p.Body)}
	v.Title = p.Title + " – " + f.Name
	v.Description = p.Summary
	if v.Description == "" {
		v.Description = clip(stripTags(p.Body), 160)
	}
	if c.Cover != "" {
		v.OGImage = c.Cover
	}
	if f.PrimaryHost != "" {
		_, def := langsOf(f)
		v.Crumbs = []crumb{{Name: label, URL: abs(f.PrimaryHost, v.Lang, def, seg)}}
	}
	v.finish(seg+"/"+p.Slug, p.Title)
	return s.exec("doc", v)
}

func (s *Service) posts(w http.ResponseWriter, r *http.Request, f *store.Storefront, rt route) {
	if s.src == nil {
		http.NotFound(w, r)
		return
	}
	key := strings.Join([]string{strconv.FormatInt(f.ID, 10), f.UpdatedAt.UTC().Format(time.RFC3339Nano), rt.Lang, "b", rt.PostKind, rt.Slug}, "|")
	c := s.cacheGet(key)
	if c == nil {
		html, err := s.renderPosts(r.Context(), f, rt, Options{})
		if err != nil {
			httpx.Error(w, r, s.b, http.StatusInternalServerError, "error.internal")
			return
		}
		if html == nil {
			s.notFound(w, r, f, rt.Lang, Options{})
			return
		}
		c = pack(html, s.now())
		s.cachePut(key, c)
	}
	write(w, r, c, http.StatusOK, cachePublic)
}

// ---- sitemap ----------------------------------------------------------------------

func (s *Service) sitemap(w http.ResponseWriter, r *http.Request, f *store.Storefront) {
	langs, def := langsOf(f)
	var entries []sitemapEntry
	for _, p := range s.pagesOf(r.Context(), f) {
		entries = append(entries, sitemapEntry{Path: p.Path, LastMod: p.UpdatedAt})
	}
	if s.src != nil {
		kinds := map[string]time.Time{}
		for _, l := range langs {
			for _, p := range s.src.posts(r.Context(), f, "", l, 500, false) {
				mod := p.UpdatedAt
				entries = append(entries, sitemapEntry{Path: postSegment(p.Kind) + "/" + p.Slug, Lang: l, LastMod: mod})
				if mod.After(kinds[p.Kind+"|"+l]) {
					kinds[p.Kind+"|"+l] = mod
				}
			}
		}
		// the list of each kind, in the languages that have posts of it
		for _, k := range []string{"blog", "news", "offer", "help"} {
			for _, l := range langs {
				if mod, ok := kinds[k+"|"+l]; ok {
					entries = append(entries, sitemapEntry{Path: postSegment(k), Lang: l, LastMod: mod})
				}
			}
		}
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(sitemap(f.PrimaryHost, def, langs, entries))
}

// ---- theme files and uploads ------------------------------------------------------

func (s *Service) asset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	for _, dir := range []string{"fonts/", "thumbs/"} {
		if strings.HasPrefix(r.URL.Path, "/sf/assets/"+dir) {
			name = dir + name
		}
	}
	a, ok := s.as.files[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", a.ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	// with the version of this build in the address the file never changes
	if r.URL.Query().Get("v") == s.as.ver {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "public, max-age=3600")
	}
	h.Add("Vary", "Accept-Encoding")
	if a.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		_, _ = w.Write(a.gz)
		return
	}
	_, _ = w.Write(a.data)
}

var (
	mediaSlug = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	mediaFile = regexp.MustCompile(`^[a-f0-9]{16,64}\.(webp|png|jpg|svg)$`)
	mediaType = map[string]string{".webp": "image/webp", ".png": "image/png", ".jpg": "image/jpeg", ".svg": "image/svg+xml"}
)

var artColors = regexp.MustCompile(`^[0-9a-f]{6}(-[0-9a-f]{6}){3}$`)

// art draws the brand art of an address made by assets.artURL: primary,
// accent, bg and fg in c, the seed in s, the grid in g.
func (s *Service) art(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c, g := q.Get("c"), q.Get("g")
	seed, err := strconv.ParseInt(q.Get("s"), 10, 64)
	if err != nil || !artColors.MatchString(c) || (g != "0" && g != "1") {
		http.NotFound(w, r)
		return
	}
	p := strings.Split(c, "-")
	data := storefront.HeroArtSVG(map[string]string{"primary": "#" + p[0], "accent": "#" + p[1], "bg": "#" + p[2], "fg": "#" + p[3]}, seed, g == "1")
	h := w.Header()
	h.Set("Content-Type", "image/svg+xml")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	// the drawing may change with a release: kept for good only with its version
	if q.Get("v") == s.as.ver {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "public, max-age=3600")
	}
	_, _ = w.Write(data)
}

// media serves an uploaded picture of a storefront. Its name is the hash of
// its content, so it is kept for good.
func (s *Service) media(w http.ResponseWriter, r *http.Request) {
	slug, file := r.PathValue("slug"), r.PathValue("file")
	if s.d.DataDir == "" || !mediaSlug.MatchString(slug) || !mediaFile.MatchString(file) {
		http.NotFound(w, r)
		return
	}
	fh, err := os.Open(filepath.Join(s.d.DataDir, "storefronts", slug, file))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", mediaType[filepath.Ext(file)])
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	// an SVG is a document: it may draw, nothing else
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	http.ServeContent(w, r, "", st.ModTime(), fh)
}

// ---- preview ----------------------------------------------------------------------

// previewFront finds the storefront of a preview request: the token of the
// panel's editor names it, the slug in the path has to match.
func (s *Service) previewFront(r *http.Request, slug string) *store.Storefront {
	token := r.URL.Query().Get("preview")
	if s.d.Cache == nil || s.d.Store == nil || !tokenRe.MatchString(token) || !mediaSlug.MatchString(slug) {
		return nil
	}
	val, ok, err := s.d.Cache.KVGet(r.Context(), "sf:preview:"+token)
	if err != nil || !ok {
		return nil
	}
	id, err := strconv.ParseInt(val, 10, 64)
	if err != nil {
		return nil
	}
	// fresh from the database: the editor has just saved
	f, err := s.d.Store.StorefrontByID(r.Context(), id)
	if err != nil || f.Slug != slug {
		return nil
	}
	return f
}

// preview shows any storefront – a draft too – to the holder of a preview
// token: GET /_sf/<slug>/<path>?preview=<token> draws the saved pages, POST
// /_sf/<slug>/render?preview=<token> a page the editor has not saved yet.
// Never cached, never indexed.
func (s *Service) preview(w http.ResponseWriter, r *http.Request) {
	slug, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/_sf/"), "/")
	f := s.previewFront(r, slug)
	if f == nil {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		http.Error(w, s.b.T(i18n.LangFrom(r.Context()), "sf.preview_expired"), http.StatusForbidden)
		return
	}
	token := r.URL.Query().Get("preview")
	o := Options{Preview: token}
	ctx := r.Context()
	send := func(html []byte, status int) {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		c := &cached{html: html}
		pageHeaders(w, true)
		w.Header().Set("Cache-Control", cacheNone)
		w.WriteHeader(status)
		_, _ = w.Write(c.html)
	}
	langs, def := langsOf(f)
	if r.Method == http.MethodPost && rest == "render" {
		var in struct {
			Path    string                `json:"path"`
			Lang    string                `json:"lang"`
			Page    *store.StorefrontPage `json:"page"`
			Tokens  map[string]string     `json:"tokens"`
			ThemeID string                `json:"theme_id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil || in.Page == nil {
			httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request", "detail", "page")
			return
		}
		// the same rules as saving: nothing unknown, rich text cleaned
		secs, err := storefront.Clean(in.Page.Sections)
		if err != nil {
			httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request", "detail", err.Error())
			return
		}
		in.Page.Sections = secs
		in.Page.Path = strings.Trim(in.Path, "/")
		if in.Page.Path == "_home" {
			in.Page.Path = ""
		}
		in.Page.Enabled = true
		if in.Tokens != nil {
			if clean, err := storefront.CleanTokens(firstOf(in.ThemeID, f.ThemeID), in.Tokens); err == nil {
				o.Tokens = clean
			}
		}
		o.ThemeID = in.ThemeID
		if !has(langs, in.Lang) {
			in.Lang = def
		}
		// the menu shows the page being edited even before it is saved
		pages, found := s.allPages(ctx, f), false
		for i := range pages {
			if pages[i].Path == in.Page.Path {
				pages[i], found = *in.Page, true
			}
		}
		if !found {
			pages = append(pages, *in.Page)
		}
		o.Pages = pages
		html, err := s.Render(ctx, f, in.Page, in.Lang, o)
		if err != nil {
			httpx.Error(w, r, s.b, http.StatusInternalServerError, "error.internal")
			return
		}
		send(html, http.StatusOK)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rt := parse("/"+rest, langs, def)
	switch rt.Kind {
	case routeRedirect:
		http.Redirect(w, r, "/_sf/"+slug+rt.To+"?preview="+token, http.StatusFound)
	case routePage:
		pages := s.allPages(ctx, f)
		o.Pages = pages
		for i := range pages {
			if pages[i].Path == rt.Path {
				html, err := s.Render(ctx, f, &pages[i], rt.Lang, o)
				if err != nil {
					httpx.Error(w, r, s.b, http.StatusInternalServerError, "error.internal")
					return
				}
				send(html, http.StatusOK)
				return
			}
		}
		s.previewNotFound(w, r, f, rt.Lang, o, send)
	case routePosts, routePost:
		if s.src == nil {
			http.NotFound(w, r)
			return
		}
		html, err := s.renderPosts(ctx, f, rt, o)
		if err != nil {
			httpx.Error(w, r, s.b, http.StatusInternalServerError, "error.internal")
			return
		}
		if html == nil {
			s.previewNotFound(w, r, f, rt.Lang, o, send)
			return
		}
		send(html, http.StatusOK)
	default:
		s.previewNotFound(w, r, f, def, o, send)
	}
}

func (s *Service) previewNotFound(w http.ResponseWriter, r *http.Request, f *store.Storefront, lang string, o Options, send func([]byte, int)) {
	v := s.newView(r.Context(), f, lang, o)
	v.Kind, v.Title, v.Heading, v.Intro = "gone", v.T("notfound_title"), v.T("notfound_title"), v.T("notfound_text")
	v.finish("", "")
	html, err := s.exec("doc", v)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	send(html, http.StatusNotFound)
}

// allPages are the pages of a storefront for the preview: the disabled
// ones too, as the editor shows them.
func (s *Service) allPages(ctx context.Context, f *store.Storefront) []store.StorefrontPage {
	if s.d.Store == nil {
		return s.pagesOf(ctx, f)
	}
	list, _ := s.d.Store.StorefrontPages(ctx, f.ID, false)
	for i := range list {
		list[i].Enabled = true
	}
	return list
}

func firstOf(v ...string) string {
	for _, x := range v {
		if x != "" {
			return x
		}
	}
	return ""
}

// ---- contact form -----------------------------------------------------------------

// contact takes the contact form of a page: POST /api/storefront/contact
// {name, email, message, lang}. The message goes to the storefront's
// support address (answers go to the visitor).
func (s *Service) contact(w http.ResponseWriter, r *http.Request) {
	f := storefront.From(r.Context())
	if f == nil || !s.canContact(f) {
		httpx.Error(w, r, s.b, http.StatusNotFound, "error.not_found")
		return
	}
	var in struct {
		Name    string `json:"name"`
		Email   string `json:"email"`
		Message string `json:"message"`
		Lang    string `json:"lang"`
		Website string `json:"website"` // a field people do not see: filled in by scripts
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request", "detail", "json")
		return
	}
	lang := in.Lang
	if !locales[lang] {
		lang = f.DefaultLang
	}
	fail := func(status int, key string) {
		httpx.JSON(w, status, map[string]any{"error": map[string]string{"code": key, "message": s.b.T(lang, key)}})
	}
	in.Name, in.Email, in.Message = strings.TrimSpace(in.Name), cleanEmail(in.Email), strings.TrimSpace(in.Message)
	if in.Name == "" || len([]rune(in.Name)) > 100 || strings.ContainsAny(in.Name, "\r\n") || in.Email == "" || len(in.Email) > 200 ||
		len([]rune(in.Message)) < 10 || len([]rune(in.Message)) > 5000 {
		fail(http.StatusBadRequest, "sf.form_invalid")
		return
	}
	ip := httpx.ClientIP(r)
	if !s.allow("contact", ip, 5, time.Hour) {
		fail(http.StatusTooManyRequests, "sf.form_limit")
		return
	}
	ok := map[string]any{"ok": true, "message": s.b.T(lang, "sf.form_sent")}
	if in.Website != "" {
		httpx.JSON(w, http.StatusOK, ok) // a script: it learns nothing
		return
	}
	msg := ContactMessage{Name: in.Name, Email: in.Email, Message: in.Message, Lang: lang, IP: ip}
	var err error
	if s.d.Contact != nil {
		err = s.d.Contact(r.Context(), f, msg)
	} else {
		err = s.d.Mail.Send(r.Context(), mailer.Message{
			To:       cleanEmail(f.Support.Email),
			Subject:  mailer.Subject(s.b.T(f.DefaultLang, "sf.mail_contact_subject", "name", in.Name, "shop", f.Name)),
			Text:     s.b.T(f.DefaultLang, "sf.mail_contact_body", "name", in.Name, "email", in.Email, "shop", f.Name, "message", in.Message),
			FromName: f.Name,
			ReplyTo:  in.Email,
		})
	}
	if err != nil {
		fail(http.StatusBadGateway, "sf.form_failed")
		return
	}
	httpx.JSON(w, http.StatusOK, ok)
}

// ---- hero tests: views and clicks, once per session -----------------------------

// MarkSeen counts a hero test's version seen or its button clicked: the
// hook of the visitor statistics (analytics.Service.OnMark), called the
// first time a session's page names the mark "ab:<test>:<variant>" (seen) or
// "abc:<test>:<variant>" (clicked). Views and clicks so count the same
// thing – sessions – and reach the panel the same way. site is the
// storefront's statistics name ("shop" or "sf:<slug>"). Only tests the
// storefront really runs are counted.
func (s *Service) MarkSeen(site, mark string) {
	test, variant, click, ok := abMark(mark)
	if !ok || s.d.Store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var f *store.Storefront
	var err error
	if slug, ok := strings.CutPrefix(site, "sf:"); ok {
		f, err = s.d.Store.StorefrontBySlug(ctx, slug)
	} else {
		f, err = s.d.Store.DefaultStorefront(ctx)
	}
	if err != nil || f == nil {
		return
	}
	for _, pg := range s.pagesOf(ctx, f) {
		if has(abTests(&pg), test) {
			views, clicks := 1, 0
			if click {
				views, clicks = 0, 1
			}
			_ = s.d.Store.CountAB(ctx, f.ID, test, variant, views, clicks, 0)
			return
		}
	}
}

// abMark reads the mark a page's beacon sends for a hero under test:
// "ab:<test>:<variant>" when it is shown, "abc:<test>:<variant>" when its
// button is clicked.
func abMark(mark string) (test, variant string, click, ok bool) {
	parts := strings.Split(mark, ":")
	if len(parts) != 3 || (parts[0] != "ab" && parts[0] != "abc") || !abTestRe.MatchString(parts[1]) || (parts[2] != "a" && parts[2] != "b") {
		return "", "", false, false
	}
	return parts[1], parts[2], parts[0] == "abc", true
}

// OwnHosts lists the storefront's own domains for a request (the hook
// analytics.Service.OwnHosts): a visitor who comes from another name of the
// same storefront has no referrer. Remembered for a minute per storefront.
func (s *Service) OwnHosts(r *http.Request) []string {
	f := storefront.From(r.Context())
	if f == nil || s.d.Store == nil {
		return nil
	}
	if v, ok := s.ownHosts.Load(f.ID); ok && s.now().Sub(v.(ownHosts).at) < time.Minute {
		return v.(ownHosts).hosts
	}
	doms, err := s.d.Store.StorefrontDomains(r.Context(), f.ID)
	if err != nil {
		return nil
	}
	hosts := make([]string, 0, len(doms))
	for _, d := range doms {
		hosts = append(hosts, d.Host)
	}
	s.ownHosts.Store(f.ID, ownHosts{hosts: hosts, at: s.now()})
	return hosts
}

type ownHosts struct {
	hosts []string
	at    time.Time
}

// ---- reviews ----------------------------------------------------------------------

type reviewView struct {
	State   string // form | done | closed | gone
	Action  string
	Name    string
	Text    string
	Error   string
	Choices []starChoice
}

type starChoice struct {
	N       int
	Label   string
	Checked bool
}

// reviewOf finds the invitation behind a review link (the database keeps
// the hash of the token only).
func (s *Service) reviewOf(ctx context.Context, token string) *store.StorefrontReview {
	if s.d.Store == nil || !tokenRe.MatchString(token) {
		return nil
	}
	sum := sha256.Sum256([]byte(token))
	rv, err := s.d.Store.ReviewByToken(ctx, hex.EncodeToString(sum[:]))
	if err != nil {
		return nil
	}
	return rv
}

// reviewFront is the storefront a review belongs to.
func (s *Service) reviewFront(ctx context.Context, rv *store.StorefrontReview) *store.Storefront {
	if rv == nil || s.d.Fronts == nil {
		return nil
	}
	return s.d.Fronts.ByID(ctx, rv.StorefrontID)
}

// reviewPage shows the form behind a review invitation: stars, a name, a
// few words. What is written waits for the owner's look.
func (s *Service) reviewPage(w http.ResponseWriter, r *http.Request, host *store.Storefront, token string) {
	ctx := r.Context()
	rv := s.reviewOf(ctx, token)
	f := s.reviewFront(ctx, rv)
	if f == nil {
		f = host
	}
	if f == nil {
		http.NotFound(w, r)
		return
	}
	lang := ""
	if rv != nil {
		lang = rv.Lang
	}
	if q := r.URL.Query().Get("lang"); locales[q] {
		lang = q
	}
	v := s.newView(ctx, f, lang, Options{})
	v.Kind, v.Robots = "review", "noindex, nofollow"
	v.Title = v.T("review_title", "name", f.Name)
	st := &reviewView{State: "gone", Action: "/api/storefront/review/" + token}
	status := http.StatusNotFound
	if rv != nil {
		status = http.StatusOK
		switch {
		case r.URL.Query().Has("done"):
			st.State = "done"
		case rv.Status == "invited" || rv.Status == "pending":
			st.State, st.Name, st.Text = "form", rv.Name, rv.Body
			if r.URL.Query().Has("error") {
				st.Error = v.T("review_error")
			}
			for n := 5; n >= 1; n-- {
				st.Choices = append(st.Choices, starChoice{N: n, Label: v.T("stars_of", "n", strconv.Itoa(n)), Checked: rv.Stars != nil && *rv.Stars == n})
			}
		default:
			st.State = "closed"
		}
	}
	v.Review = st
	v.finish("", "")
	v.Canonical, v.Alternates, v.LD = "", nil, nil
	html, err := s.exec("doc", v)
	if err != nil {
		httpx.Error(w, r, s.b, http.StatusInternalServerError, "error.internal")
		return
	}
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Referrer-Policy", "no-referrer") // the token stays out of other sites' logs
	write(w, r, &cached{html: html}, status, cacheNone)
}

// reviewGet tells what a review link is good for:
// GET /api/storefront/review/{token} → {status, storefront, stars, name, body}.
func (s *Service) reviewGet(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	rv := s.reviewOf(r.Context(), r.PathValue("token"))
	if rv == nil {
		httpx.Error(w, r, s.b, http.StatusNotFound, "error.not_found")
		return
	}
	out := map[string]any{"status": rv.Status, "stars": rv.Stars, "name": rv.Name, "body": rv.Body, "lang": rv.Lang}
	if f := s.reviewFront(r.Context(), rv); f != nil {
		out["storefront"] = f.Name
	}
	httpx.JSON(w, http.StatusOK, out)
}

// reviewPost stores what the buyer wrote: POST /api/storefront/review/{token}
// as a form (the page's own, answered with a redirect back to it) or as
// JSON {stars, name, body}. It then waits as pending for the owner.
func (s *Service) reviewPost(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token := r.PathValue("token")
	isJSON := strings.HasPrefix(r.Header.Get("Content-Type"), "application/json")
	back := func(q string) {
		http.Redirect(w, r, "/review/"+token+"?"+q, http.StatusSeeOther)
	}
	rv := s.reviewOf(r.Context(), token)
	if rv == nil {
		if isJSON {
			httpx.Error(w, r, s.b, http.StatusNotFound, "error.not_found")
		} else {
			http.NotFound(w, r)
		}
		return
	}
	var in struct {
		Stars int    `json:"stars"`
		Name  string `json:"name"`
		Body  string `json:"body"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if isJSON {
		_ = json.NewDecoder(r.Body).Decode(&in)
	} else if err := r.ParseForm(); err == nil {
		in.Stars, in.Name, in.Body = atoi(r.PostForm.Get("stars")), r.PostForm.Get("name"), r.PostForm.Get("body")
	}
	in.Name, in.Body = strings.TrimSpace(in.Name), strings.TrimSpace(in.Body)
	bad := in.Stars < 1 || in.Stars > 5 || len([]rune(in.Name)) > 60 || len([]rune(in.Body)) > 2000 || strings.ContainsAny(in.Name, "\r\n<>")
	if !bad && !s.allow("review", httpx.ClientIP(r), 10, time.Hour) {
		bad = true
	}
	if !bad {
		// written once, or again while it waits for the owner's look
		if err := s.d.Store.WriteReview(r.Context(), rv.ID, in.Stars, in.Name, in.Body, rv.Lang); err != nil {
			bad = true
		}
	}
	switch {
	case isJSON && bad:
		httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request", "detail", "review")
	case isJSON:
		httpx.JSON(w, http.StatusOK, map[string]any{"ok": true, "status": "pending"})
	case bad:
		back("error=1")
	default:
		back("done=1")
	}
}
