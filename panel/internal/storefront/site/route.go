package site

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// The addresses of a storefront's pages. The default language lives at bare
// paths (/pricing), every other language under its code (/de/pricing). Posts
// have a list per kind (/blog, /news, /offers, /help) and a page per post.

// What a path of a storefront host is.
const (
	routeNone     = ""         // not ours: the panel's routes answer
	routePage     = "page"     // a page of the storefront
	routePosts    = "posts"    // the list of a kind of posts
	routePost     = "post"     // one post
	routeReview   = "review"   // the form behind a review invitation
	routeSitemap  = "sitemap"  // /sitemap.xml
	routeRobots   = "robots"   // /robots.txt
	routeRedirect = "redirect" // the same page at its proper address
)

type route struct {
	Kind     string
	Lang     string
	Path     string // page path ("" = home)
	PostKind string // blog | news | offer | help
	Slug     string // a post's slug
	Token    string // a review token
	To       string // routeRedirect: where to
}

// postSegments are the first path segments of the post lists and the kind
// of post each one shows.
var postSegments = map[string]string{"blog": "blog", "news": "news", "offers": "offer", "help": "help"}

// postSegment is the path segment of a kind of post.
func postSegment(kind string) string {
	if kind == "offer" {
		return "offers"
	}
	return kind
}

// locales are the language codes a path may start with (the languages the
// pages can be written in), whether or not a storefront offers them.
var locales = map[string]bool{"en": true, "de": true, "tr": true, "es": true, "fr": true}

var (
	slugRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)
	tokenRe = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)
)

// parse reads a request path of a storefront with the languages langs
// (def = the default one).
func parse(path string, langs []string, def string) route {
	if path == "" || path[0] != '/' || strings.Contains(path, "//") {
		return route{}
	}
	if path == "/sitemap.xml" {
		return route{Kind: routeSitemap}
	}
	if path == "/robots.txt" {
		return route{Kind: routeRobots}
	}
	trimmed := strings.Trim(path, "/")
	var segs []string
	if trimmed != "" {
		segs = strings.Split(trimmed, "/")
	}
	lang, prefixed := def, false
	if len(segs) > 0 && locales[segs[0]] {
		code := segs[0]
		rest := "/" + strings.Join(segs[1:], "/")
		switch {
		case code == def:
			// the default language has no prefix
			return route{Kind: routeRedirect, To: strings.TrimSuffix(rest, "/") + emptyAs(rest, "/")}
		case !has(langs, code):
			// a language the storefront does not speak: the default one
			return route{Kind: routeRedirect, To: strings.TrimSuffix(rest, "/") + emptyAs(rest, "/")}
		}
		lang, prefixed, segs = code, true, segs[1:]
	}
	r := route{Lang: lang}
	switch {
	case len(segs) == 0:
		r.Kind = routePage
	case len(segs) == 1 && postSegments[segs[0]] != "":
		r.Kind, r.PostKind = routePosts, postSegments[segs[0]]
	case len(segs) == 2 && postSegments[segs[0]] != "" && slugRe.MatchString(segs[1]):
		r.Kind, r.PostKind, r.Slug = routePost, postSegments[segs[0]], segs[1]
	case len(segs) == 2 && segs[0] == "review" && !prefixed && tokenRe.MatchString(segs[1]):
		r.Kind, r.Token = routeReview, segs[1]
	case len(segs) == 1 && storefront.ValidPath(segs[0]):
		r.Kind, r.Path = routePage, segs[0]
	default:
		return route{}
	}
	// one address per page: no trailing slash (the home page of the default
	// language is "/")
	if strings.HasSuffix(path, "/") && path != "/" {
		return route{Kind: routeRedirect, To: strings.TrimRight(path, "/")}
	}
	return r
}

// emptyAs returns alt when rest is only "/" (so a redirect goes to "/").
func emptyAs(rest, alt string) string {
	if rest == "/" {
		return alt
	}
	return ""
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// links builds the addresses of a storefront's pages: on its own host, or –
// in the preview – below /_sf/<slug>/ with the preview token.
type links struct {
	def     string // the default language
	slug    string // preview: the storefront's slug
	preview string // preview: the token ("" = the live site)
}

// rel is the path of a page (path "" = home; it may hold several segments:
// "blog/my-post") in a language.
func (l links) rel(lang, path string) string {
	p := "/"
	if lang != "" && lang != l.def {
		p += lang
		if path != "" {
			p += "/"
		}
	}
	p += path
	if l.preview != "" {
		return "/_sf/" + l.slug + p + "?preview=" + url.QueryEscape(l.preview)
	}
	return p
}

// anchor is rel with a fragment.
func (l links) anchor(lang, path, id string) string { return l.rel(lang, path) + "#" + id }

// abs is the public address of a page on the storefront's main host ("" when
// it has none yet).
func abs(host, lang, def, path string) string {
	if host == "" {
		return ""
	}
	return "https://" + host + links{def: def}.rel(lang, path)
}

// checkoutPath is where a plan is bought: the checkout of the customer area
// (with the period it is sold for; 0 = the package's own term).
func checkoutPath(packageID, months int) string {
	if months > 0 {
		return "/shop/checkout?plan=line:" + strconv.Itoa(packageID) + ":" + strconv.Itoa(months)
	}
	return "/shop/checkout?plan=line:" + strconv.Itoa(packageID)
}

// trialPath is where a free trial is asked for: the shop page of the customer
// area, at its trial card (the query keeps a storefront host from sending
// the visitor back to the pricing page).
const trialPath = "/shop?trial=1#trial"
