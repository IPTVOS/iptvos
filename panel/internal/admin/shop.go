package admin

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/analytics"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Shop categories (team) – the shop's top navigation:
//
//	GET    /api/admin/shop/categories
//	POST   /api/admin/shop/categories          {name, slug, icon, headline, description, enabled}
//	PUT    /api/admin/shop/categories/{id}
//	DELETE /api/admin/shop/categories/{id}     (its packages stay, without category)
//	POST   /api/admin/shop/categories/order    {ids}
func (h *Handler) registerShop(mux *http.ServeMux) {
	staff := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("viewer", f) }
	admin := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", f) }
	mux.HandleFunc("GET /api/admin/shop/categories", staff(h.listShopCategories))
	mux.HandleFunc("POST /api/admin/shop/categories", admin(func(w http.ResponseWriter, r *http.Request) { h.saveShopCategory(w, r, 0) }))
	mux.HandleFunc("PUT /api/admin/shop/categories/{id}", admin(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			h.badRequest(w, r, "invalid id")
			return
		}
		h.saveShopCategory(w, r, id)
	}))
	mux.HandleFunc("DELETE /api/admin/shop/categories/{id}", admin(h.deleteShopCategory))
	mux.HandleFunc("POST /api/admin/shop/categories/order", admin(h.orderShopCategories))
	mux.HandleFunc("GET /api/admin/shop/analytics", staff(h.shopAnalytics))
	mux.HandleFunc("GET /api/admin/shop/analytics/{part}", staff(h.shopAnalytics))
	mux.HandleFunc("GET /api/admin/shop/logos", staff(h.shopLogos))
	mux.HandleFunc("PUT /api/admin/shop/logos", admin(h.saveShopLogos))
	mux.HandleFunc("GET /api/admin/shop/logos/search", staff(h.searchShopLogos))
}

// Channel logos in the shop (team): which channels the plan pages and the
// restream page show; none picked = the daily automatic choice.
//
//	GET /api/admin/shop/logos              {main: [{id,name,logo}], restream: [...]}
//	PUT /api/admin/shop/logos              {main: [ids], restream: [ids]}
//	GET /api/admin/shop/logos/search?q=    channels with a logo to pick from
const (
	shopLogosMainMax     = 40
	shopLogosRestreamMax = 12 // the feed wall has 12 tiles
)

func (h *Handler) shopLogos(w http.ResponseWriter, r *http.Request) {
	out := map[string][]store.ShopLogo{}
	for k, key := range map[string]string{"main": store.ShopLogosMain, "restream": store.ShopLogosRestream} {
		ids, err := h.st.ShopLogoIDs(r.Context(), key)
		if err == nil {
			out[k], err = h.st.ShopLogosByID(r.Context(), ids)
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) saveShopLogos(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Main     []int64 `json:"main"`
		Restream []int64 `json:"restream"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if len(in.Main) > shopLogosMainMax || len(in.Restream) > shopLogosRestreamMax {
		h.badRequest(w, r, "too many logos")
		return
	}
	if err := h.st.SetShopLogoIDs(r.Context(), store.ShopLogosMain, in.Main); err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.st.SetShopLogoIDs(r.Context(), store.ShopLogosRestream, in.Restream); err != nil {
		h.fail(w, r, err)
		return
	}
	h.shopLogos(w, r)
}

func (h *Handler) searchShopLogos(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.SearchShopLogos(r.Context(), strings.TrimSpace(r.URL.Query().Get("q")), 120)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

// ShopIcons are the icons a category can have.
var ShopIcons = map[string]bool{"tv": true, "users": true, "monitor": true, "radio": true, "globe": true, "trophy": true, "film": true, "star": true}

var shopSlugRe = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

// shopReservedSlugs are shop pages of their own (/shop/<slug>).
var shopReservedSlugs = map[string]bool{"checkout": true, "reseller": true, "order": true, "trial": true}

func (h *Handler) listShopCategories(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListShopCategories(r.Context(), false)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) saveShopCategory(w http.ResponseWriter, r *http.Request, id int) {
	var in store.ShopCategory
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.Name, in.Headline, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Headline), strings.TrimSpace(in.Description)
	in.Slug = strings.ToLower(strings.TrimSpace(in.Slug))
	if in.Icon == "" {
		in.Icon = "tv"
	}
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 60:
		h.badRequest(w, r, "name is required (max 60 characters)")
		return
	case shopReservedSlugs[in.Slug]:
		h.badRequest(w, r, "slug is reserved (checkout, reseller, order, trial)")
		return
	case !shopSlugRe.MatchString(in.Slug):
		h.badRequest(w, r, "slug: a-z, 0-9 and -, max 40")
		return
	case !ShopIcons[in.Icon]:
		h.badRequest(w, r, "unknown icon")
		return
	case utf8.RuneCountInString(in.Headline) > 200 || utf8.RuneCountInString(in.Description) > 1000 || !validTranslations(in.Translations):
		h.badRequest(w, r, "headline or description too long")
		return
	}
	c, err := h.st.SaveShopCategory(r.Context(), id, in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	httpx.JSON(w, status, c)
}

func (h *Handler) deleteShopCategory(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		h.badRequest(w, r, "invalid id")
		return
	}
	if err := h.st.DeleteShopCategory(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) orderShopCategories(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []int `json:"ids"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if err := h.st.MoveShopCategories(r.Context(), in.IDs); err != nil {
		h.fail(w, r, err)
		return
	}
	h.listShopCategories(w, r)
}

// validTranslations: at most 10 languages with short fields (shop content).
func validTranslations(t store.Translations) bool {
	if len(t) > 10 {
		return false
	}
	for lang, fields := range t {
		if len(lang) > 8 || len(fields) > 10 {
			return false
		}
		for _, v := range fields {
			if utf8.RuneCountInString(v) > 2000 {
				return false
			}
		}
	}
	return true
}

// Shop statistics (analytics.Report): the visitors of the panel's shop
// ("shop") and of every storefront ("sf:<slug>"), with the paid orders and
// the revenue of the same storefronts.
//
//	GET /api/admin/shop/analytics          the report: site (all | shop | sf:<slug>), range | from, to, filters, dc=1
//	GET /api/admin/shop/analytics/list     a breakdown's full list: dim, offset, limit
//	GET /api/admin/shop/analytics/export   the series or a list (dim) as CSV

// ShopExtras: the paid orders of the storefronts behind these sites in a
// window, and their revenue per currency (the hook analytics.Service.Extras).
// The shop of before ("shop") is the default storefront and the orders
// without a storefront.
func ShopExtras(st *store.Store) func(ctx context.Context, sites []string, from, to time.Time) ([]analytics.Extra, error) {
	const where = ` FROM orders WHERE status = 'paid' AND paid_at >= $1 AND paid_at < $2 AND (storefront_id = ANY($3) OR ($4 AND storefront_id IS NULL))`
	return func(ctx context.Context, sites []string, from, to time.Time) ([]analytics.Extra, error) {
		list, err := st.ListStorefronts(ctx, store.StorefrontFilter{})
		if err != nil {
			return nil, err
		}
		ids, older := []int64{}, slices.Contains(sites, "shop")
		for i := range list {
			if slices.Contains(sites, list[i].AnalyticsSite()) {
				ids = append(ids, list[i].ID)
			}
		}
		out := []analytics.Extra{{Key: "orders", Query: `SELECT paid_at AS at, 0 AS cents` + where, Args: []any{ids, older}}}
		rows, err := st.Pool().Query(ctx, `SELECT DISTINCT currency`+where+` ORDER BY 1`, from, to, ids, older)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var cur string
			if err := rows.Scan(&cur); err != nil {
				return nil, err
			}
			out = append(out, analytics.Extra{Key: "revenue", Currency: cur,
				Query: `SELECT paid_at AS at, COALESCE(paid_cents, amount_cents) AS cents` + where + ` AND currency = $5`, Args: []any{ids, older, cur}})
		}
		return out, rows.Err()
	}
}

// shopSites: the sites the request's report adds up and what the site
// switcher offers. No site or "all": every storefront.
func (h *Handler) shopSites(r *http.Request) (sites []string, options []analytics.SiteOption, site string, err error) {
	list, err := h.st.ListStorefronts(r.Context(), store.StorefrontFilter{})
	if err != nil {
		return nil, nil, "", err
	}
	options = []analytics.SiteOption{{Key: "all"}}
	all := []string{"shop"}
	for i := range list {
		if list[i].IsTemplate {
			continue
		}
		key := list[i].AnalyticsSite()
		if !slices.Contains(all, key) {
			all = append(all, key)
		}
		options = append(options, analytics.SiteOption{Key: key, Name: list[i].Name})
	}
	if !slices.ContainsFunc(options, func(o analytics.SiteOption) bool { return o.Key == "shop" }) {
		options = slices.Insert(options, 1, analytics.SiteOption{Key: "shop"}) // no default storefront: the shop is still a site
	}
	site = r.URL.Query().Get("site")
	switch {
	case site == "" || site == "all":
		return all, options, "all", nil
	case slices.Contains(all, site):
		return []string{site}, options, site, nil
	}
	return nil, nil, "", fmt.Errorf("%w: unknown site %q", analytics.ErrBadQuery, site)
}

// analyticsFail answers an error of the report: a bad query says what is
// wrong with it.
func (h *Handler) analyticsFail(w http.ResponseWriter, r *http.Request, err error) {
	switch analytics.HTTPStatus(err) {
	case http.StatusBadRequest:
		h.badRequest(w, r, err.Error())
	default:
		h.fail(w, r, err)
	}
}

func (h *Handler) shopAnalytics(w http.ResponseWriter, r *http.Request) {
	if h.an == nil {
		http.NotFound(w, r)
		return
	}
	sites, options, site, err := h.shopSites(r)
	if err != nil {
		h.analyticsFail(w, r, err)
		return
	}
	q := h.an.RequestQuery(r, sites, h.tz())
	switch r.PathValue("part") {
	case "":
		rep, err := h.an.Report(r.Context(), q)
		if err != nil {
			h.analyticsFail(w, r, err)
			return
		}
		rep.Sites, rep.Site = options, site
		httpx.JSON(w, http.StatusOK, rep)
	case "list":
		v := r.URL.Query()
		offset, _ := strconv.Atoi(v.Get("offset"))
		limit, _ := strconv.Atoi(v.Get("limit"))
		list, err := h.an.List(r.Context(), q, v.Get("dim"), offset, limit)
		if err != nil {
			h.analyticsFail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, list)
	case "export":
		if err := h.an.ServeCSV(w, r, q, "shop-statistics"); err != nil {
			h.analyticsFail(w, r, err)
		}
	default:
		http.NotFound(w, r)
	}
}
