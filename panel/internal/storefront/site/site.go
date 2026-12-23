// Package site renders the pages of the panel's storefronts: the home page,
// plans, FAQ and the other marketing pages of a shop, on the shop's own
// domains. The pages are plain HTML from the server (html/template) – fast,
// readable without scripts and by search engines – in one of five themes;
// everything with a session (checkout, customer area) stays the customer
// app, which the pages link to.
package site

import (
	"context"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/altcha"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// Billing is what the pages need of the payments: what a storefront sells
// and at which prices.
type Billing interface {
	OfferIn(ctx context.Context, f *store.Storefront) billing.Offer
	PackagesIn(ctx context.Context, f *store.Storefront) ([]store.Package, error)
	TrialPackages(ctx context.Context, f *store.Storefront) []*store.Package
	ShopOptionsIn(ctx context.Context, f *store.Storefront) store.ShopOptions
	TrialURLIn(ctx context.Context, f *store.Storefront) string
}

// KV reads the preview tokens the panel's editor issues (cache.Cache).
type KV interface {
	KVGet(ctx context.Context, key string) (string, bool, error)
}

// ContactMessage is what a visitor sent with the contact form.
type ContactMessage struct {
	Name, Email, Message string
	Lang                 string
	IP                   string
}

// Deps are what the pages are built from.
type Deps struct {
	Store   *store.Store
	Fronts  *storefront.Resolver
	Billing Billing
	Bundle  *i18n.Bundle
	Cache   KV              // preview tokens; nil = no preview
	Altcha  *altcha.Service // protects the contact form; nil = unprotected
	Mail    *mailer.Mailer  // sends contact messages to the storefront's support address; nil = no form
	DataDir string          // uploads are read from <DataDir>/storefronts/<slug>/
	// Contact takes the messages of the contact form instead of the mail to
	// the storefront's support address (nil = the mail).
	Contact func(ctx context.Context, f *store.Storefront, m ContactMessage) error
}

// Service renders and serves the storefront pages.
type Service struct {
	d   Deps
	b   *i18n.Bundle
	src source
	tpl *templates
	as  *assets

	mu    sync.Mutex
	pages map[string]*cached
	now   func() time.Time

	limMu sync.Mutex
	lim   map[string]*bucket

	ownHosts sync.Map // storefront id → ownHosts: its domains, for the statistics' referrer rule
}

// New builds the service. The templates and theme files are embedded; a
// mistake in them is a programming error and stops the start.
func New(d Deps) *Service {
	s := &Service{d: d, b: d.Bundle, tpl: mustTemplates(), as: loadAssets(), pages: map[string]*cached{}, now: time.Now, lim: map[string]*bucket{}}
	if d.Store != nil {
		s.src = &storeSource{st: d.Store, bill: d.Billing}
	}
	return s
}

// ---- rendered pages ---------------------------------------------------------------

// A rendered page is kept for a minute: long enough to carry a burst of
// visitors, short enough that a changed price or a new post shows up
// without anybody clearing anything. Saves in the panel drop it at once.
const (
	cacheTTL = time.Minute
	cacheMax = 600 // pages × languages × variants of a handful of storefronts
)

type cached struct {
	html, gz []byte
	etag     string
	at       time.Time
}

// InvalidateCache drops every rendered page (after a storefront, a page, a
// post or a price changed).
func (s *Service) InvalidateCache() {
	s.mu.Lock()
	s.pages = map[string]*cached{}
	s.mu.Unlock()
}

func (s *Service) cacheGet(key string) *cached {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.pages[key]
	if c == nil || s.now().Sub(c.at) > cacheTTL {
		return nil
	}
	return c
}

func (s *Service) cachePut(key string, c *cached) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pages) >= cacheMax {
		// drop what has expired; still full (a flood of odd addresses): start over
		now := s.now()
		for k, v := range s.pages {
			if now.Sub(v.at) > cacheTTL {
				delete(s.pages, k)
			}
		}
		if len(s.pages) >= cacheMax {
			s.pages = map[string]*cached{}
		}
	}
	s.pages[key] = c
}

// ---- small rate limit ---------------------------------------------------------------

// The forms and beacons of the pages are open to everyone; an address gets
// a few of each per window.
type bucket struct {
	n     int
	since time.Time
}

func (s *Service) allow(kind, ip string, max int, window time.Duration) bool {
	s.limMu.Lock()
	defer s.limMu.Unlock()
	now := s.now()
	if len(s.lim) > 20_000 {
		s.lim = map[string]*bucket{}
	}
	k := kind + "|" + ip
	b := s.lim[k]
	if b == nil || now.Sub(b.since) > window {
		s.lim[k] = &bucket{n: 1, since: now}
		return true
	}
	b.n++
	return b.n <= max
}
