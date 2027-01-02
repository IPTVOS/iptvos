// Package manage is the panel's side of the storefronts: creating and
// editing them, their pages, images, posts, reviews and domains, the checks
// before one goes live and the hourly jobs behind them. Storefronts are free
// and open (K-97, K-128): every account may run as many as it likes.
//
// The operator's team manages the operator's storefronts and sees
// everyone's; it may close, restore and delete any. A reseller account
// manages only its own, with the reduced field set: no restream packages,
// its own prices instead of a percentage, no templates.
package manage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/analytics"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// Deps is what the service works with.
type Deps struct {
	Store   *store.Store
	Cache   *cache.Cache     // the preview tokens
	Billing *billing.Service // prices, packages on sale, the owners' payment setup
	Domains *domains.Service // checks of DNS and certificate
	Mailer  *mailer.Mailer   // review invitations; nil = none are sent
	I18n    *i18n.Bundle
	Log     *i18n.Logger
	DataDir string // uploads live in <DataDir>/storefronts/<slug>/
	// Analytics: the visitor statistics (a storefront's site is "sf:<slug>");
	// nil = no figures. Zone: the time zone its days are cut in (nil = UTC).
	Analytics *analytics.Service
	Zone      func() *time.Location
}

type Service struct {
	st      *store.Store
	c       *cache.Cache
	bill    *billing.Service
	doms    *domains.Service
	mail    *mailer.Mailer
	b       *i18n.Bundle
	log     *i18n.Logger
	dataDir string
	an      *analytics.Service
	zone    func() *time.Location
	// writer writes the texts of a storefront (storefront.NewWriter; the
	// tests break it)
	writer func(name, email, theme string, aud store.SFAudience, langs []string) (*storefront.Writer, error)

	mu       sync.RWMutex
	onChange func()
}

func New(d Deps) *Service {
	s := &Service{st: d.Store, c: d.Cache, bill: d.Billing, doms: d.Domains, mail: d.Mailer, b: d.I18n, log: d.Log, dataDir: d.DataDir,
		an: d.Analytics, zone: d.Zone, writer: storefront.NewWriter}
	if s.zone == nil {
		s.zone = func() *time.Location { return time.UTC }
	}
	// new storefronts are written from the copy bank: a bank that cannot be
	// read is said at the start, not first when someone creates one
	if err := storefront.CheckCopyBank(); err != nil && s.log != nil {
		s.log.Error("log.sf_job_failed", "job", "copy bank", "error", err.Error())
	}
	return s
}

// OnChange sets what runs after every change of a storefront, its pages or
// its domains (the server drops its caches there).
func (s *Service) OnChange(fn func()) {
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

func (s *Service) changed() {
	s.mu.RLock()
	fn := s.onChange
	s.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

// Register adds the endpoints (all under /api/admin). Every signed-in
// account reaches them; what it sees and may change is decided per storefront.
func (s *Service) Register(mux *http.ServeMux, guard *adminauth.Service) {
	h := func(pattern string, fn http.HandlerFunc) { mux.HandleFunc(pattern, guard.ProtectAny(fn)) }
	const sf = "/api/admin/storefronts"
	h("GET "+sf, s.list)
	h("POST "+sf, s.create)
	h("GET "+sf+"/suggest", s.suggest)
	h("GET "+sf+"/{id}", s.get)
	h("PUT "+sf+"/{id}", s.update)
	h("DELETE "+sf+"/{id}", s.remove)
	h("POST "+sf+"/{id}/publish", s.publish)
	h("POST "+sf+"/{id}/unpublish", s.unpublish)
	h("POST "+sf+"/{id}/close", s.closeFront)
	h("POST "+sf+"/{id}/restore", s.restore)
	h("POST "+sf+"/{id}/duplicate", s.duplicate)
	h("POST "+sf+"/{id}/reset", s.reset)
	h("POST "+sf+"/{id}/fill", s.fill)
	h("POST "+sf+"/{id}/rewrite", s.rewrite)
	h("POST "+sf+"/{id}/fix", s.fix)
	h("GET "+sf+"/{id}/sections/sample", s.sampleSection)
	h("POST "+sf+"/{id}/sections/shuffle", s.shuffleSection)
	h("GET "+sf+"/{id}/pages/sample", s.samplePage)
	h("PUT "+sf+"/{id}/pages/{path}", s.savePage)
	h("DELETE "+sf+"/{id}/pages/{path}", s.deletePage)
	h("POST "+sf+"/{id}/pages/order", s.orderPages)
	h("GET "+sf+"/{id}/assets", s.listAssets)
	h("POST "+sf+"/{id}/assets", s.uploadAsset)
	h("POST "+sf+"/{id}/assets/demo", s.addDemoImage)
	h("DELETE "+sf+"/{id}/assets/{assetID}", s.deleteAsset)
	h("POST "+sf+"/{id}/preview", s.preview)
	h("GET "+sf+"/{id}/distinct", s.distinctNow)
	h("GET "+sf+"/{id}/health", s.healthNow)
	h("GET "+sf+"/{id}/stats", s.stats)
	h("GET "+sf+"/{id}/analytics", s.analytics)
	h("GET "+sf+"/{id}/analytics/{part}", s.analytics)
	h("GET "+sf+"/{id}/offer", s.offer)
	h("GET "+sf+"/{id}/domains", s.listDomains)
	h("POST "+sf+"/{id}/domains", s.addDomain)
	h("PUT "+sf+"/{id}/domains/{domainID}", s.setPrimary)
	h("DELETE "+sf+"/{id}/domains/{domainID}", s.removeDomain)
	h("GET "+sf+"/{id}/posts", s.listPosts)
	h("GET "+sf+"/{id}/posts/{postID}", s.getPost)
	h("POST "+sf+"/{id}/posts", s.savePost)
	h("POST "+sf+"/{id}/posts/sample", s.addSamplePost)
	h("PUT "+sf+"/{id}/posts/{postID}", s.savePost)
	h("DELETE "+sf+"/{id}/posts/{postID}", s.deletePost)
	h("GET "+sf+"/{id}/reviews", s.listReviews)
	h("PUT "+sf+"/{id}/reviews/{reviewID}", s.moderateReview)
	h("DELETE "+sf+"/{id}/reviews/{reviewID}", s.deleteReview)
	h("GET /api/admin/storefront-demo-images", s.listDemoImages)
	h("GET /api/admin/storefront-demo-images/{name}", s.demoImage)
	h("GET /api/admin/storefront-settings", s.getSettings)
	h("PUT /api/admin/storefront-settings", s.putSettings)
}

// ---- who asks ------------------------------------------------------------------------

// actor is the signed-in account as the storefronts see it.
type actor struct {
	staff bool
	id    *int64 // the account (nil = the panel's API token)
	owner *int64 // whose storefronts it creates and edits: nil = the operator's
	role  string
}

func who(r *http.Request) actor {
	p := adminauth.PrincipalFrom(r.Context())
	a := actor{staff: p.IsStaff(), role: p.Role}
	if p.Admin != nil {
		id := p.Admin.ID
		a.id = &id
		if !a.staff {
			a.owner = &id
		}
	}
	return a
}

// canWrite: a read-only team account sees the screens but changes nothing
// (the guard already refuses its writes; lists use it for "can_create").
func (a actor) canWrite() bool { return a.role != "viewer" }

// mayManage reports whether a reseller may do what it wants with a
// storefront: anything with its own; close, restore, delete or reset one
// of an account below it (the whole parent_id tree).
func (a actor) mayManage(ctx context.Context, st *store.Store, f *store.Storefront, want int) bool {
	if f.OwnerID == nil || a.owner == nil {
		return false
	}
	if *f.OwnerID == *a.owner {
		return true
	}
	return (want == life || want == reset) && st.InChain(ctx, *a.owner, *f.OwnerID)
}

// What a request wants to do with a storefront.
const (
	view  = iota // read it
	edit         // change it, its pages, images, posts, domains
	life         // close, restore, delete
	reset        // write it again from a theme (reset.go)
)

// front loads the storefront of the request and checks that the account
// may do what it asks: a reseller works with its own and may close, delete
// and reset those of its sub-resellers (the others do not exist for it);
// the team reads all, edits the operator's and may close or reset any.
func (s *Service) front(w http.ResponseWriter, r *http.Request, want int) (*store.Storefront, actor, bool) {
	a := who(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.bad(w, r, "invalid id")
		return nil, a, false
	}
	f, err := s.st.StorefrontByID(r.Context(), id)
	if err != nil {
		s.fail(w, r, err)
		return nil, a, false
	}
	if !a.staff && !a.mayManage(r.Context(), s.st, f, want) {
		s.fail(w, r, store.ErrNotFound)
		return nil, a, false
	}
	if a.staff && want == edit && f.OwnerID != nil {
		httpx.Error(w, r, s.b, http.StatusForbidden, "error.insufficient_role")
		return nil, a, false
	}
	return f, a, true
}

// ---- answers -------------------------------------------------------------------------

func (s *Service) bad(w http.ResponseWriter, r *http.Request, msg string) {
	httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request", "detail", msg)
}

// code answers one of the API's own error codes ({"error": "not_ready", …}).
func code(w http.ResponseWriter, status int, name string, extra map[string]any) {
	body := map[string]any{"error": name}
	for k, v := range extra {
		body[k] = v
	}
	httpx.JSON(w, status, body)
}

func (s *Service) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		httpx.Error(w, r, s.b, http.StatusNotFound, "error.not_found")
	case errors.Is(err, store.ErrConflict):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.conflict")
	case errors.Is(err, store.ErrInvalid), errors.Is(err, store.ErrInvalidRef):
		s.bad(w, r, "a value is not allowed")
	default:
		s.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
		httpx.Error(w, r, s.b, http.StatusInternalServerError, "error.internal")
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	return json.NewDecoder(r.Body).Decode(v)
}

func pathInt(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

// ---- what a storefront may refer to ----------------------------------------------------

// catalog is what storefront f may refer to (its owner's packages only, when
// a reseller owns it).
func (s *Service) catalog(ctx context.Context, f *store.Storefront) (catalog, error) {
	cat := catalog{cur: s.bill.Currencies(ctx), langs: s.b.Supported(), pkgs: map[int]*store.Package{}, restream: map[int]bool{}, cats: map[int]bool{},
		addons: map[int]*store.Package{}, hiddenAddons: map[int]bool{}}
	var owner *store.Admin
	if f != nil && f.OwnerID != nil {
		seller, err := s.st.SellerPrices(ctx, *f.OwnerID)
		if err != nil {
			return cat, err
		}
		cat.seller = seller
		// a missing account sells nothing: a role no add-on is listed for
		if owner, err = s.st.AdminByID(ctx, *f.OwnerID); errors.Is(err, store.ErrNotFound) {
			owner = nil
		} else if err != nil {
			return cat, err
		}
	}
	if f == nil || f.OwnerID == nil || owner != nil {
		addons, err := s.st.AddonsFor(ctx, owner, store.TrialDefaults{})
		if err != nil {
			return cat, err
		}
		for i := range addons {
			cat.addons[addons[i].ID] = &addons[i]
		}
	}
	every, err := s.st.ListAddons(ctx, false)
	if err != nil {
		return cat, err
	}
	for _, p := range every {
		if cat.addons[p.ID] == nil {
			cat.hiddenAddons[p.ID] = true
		}
	}
	pkgs, err := s.st.ListPackages(ctx, false)
	if err != nil {
		return cat, err
	}
	for i := range pkgs {
		cat.pkgs[pkgs[i].ID] = &pkgs[i]
	}
	rp, err := s.st.ListRestreamPackages(ctx, false)
	if err != nil {
		return cat, err
	}
	for _, p := range rp {
		cat.restream[p.ID] = true
	}
	cats, err := s.st.ListShopCategories(ctx, false)
	if err != nil {
		return cat, err
	}
	for _, c := range cats {
		cat.cats[c.ID] = true
	}
	return cat, nil
}

// assetCheck returns a test "is this path an upload of the storefront".
func (s *Service) assetCheck(ctx context.Context, f *store.Storefront) (func(string) bool, error) {
	list, err := s.st.StorefrontAssets(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, a := range list {
		have[a.Path] = true
	}
	return func(p string) bool { return have[p] }, nil
}

// ---- the distinctness check -------------------------------------------------------------

// check compares a storefront with every other one that is not closed,
// stores the result and returns it.
func (s *Service) check(ctx context.Context, f *store.Storefront) (store.SFDistinct, error) {
	pages, err := s.st.StorefrontPages(ctx, f.ID, false)
	if err != nil {
		return store.SFDistinct{}, err
	}
	list, err := s.st.ListStorefronts(ctx, store.StorefrontFilter{NotClosed: true, ExcludeIDs: []int64{f.ID}})
	if err != nil {
		return store.SFDistinct{}, err
	}
	others := make([]storefront.Site, 0, len(list))
	for i := range list {
		op, err := s.st.StorefrontPages(ctx, list[i].ID, false)
		if err != nil {
			return store.SFDistinct{}, err
		}
		others = append(others, storefront.Site{F: &list[i], Pages: op})
	}
	d := storefront.Distinct(storefront.Site{F: f, Pages: pages}, others)
	now := time.Now().UTC()
	d.CheckedAt = &now
	if err := s.st.SetStorefrontDistinct(ctx, f.ID, d); err != nil {
		return d, err
	}
	f.Distinct = d
	return d, nil
}
