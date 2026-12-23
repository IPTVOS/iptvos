package manage

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The domains of a storefront. A storefront domain is a row of the panel's
// domains with the shop role and the storefront it belongs to; DNS and the
// certificate are checked by the panel's domain checks like every other
// domain. The operator's team and resellers add domains directly: a
// reseller's shop is meant to live on the reseller's own domain. The
// operator sees every one under Settings › Domains and can switch a domain
// off there; a switched-off domain does not count for publishing.

// maxDomains is the most domains one storefront can have.
const maxDomains = 5

func (s *Service) domainList(w http.ResponseWriter, r *http.Request, f *store.Storefront, a actor, status int) {
	ctx := r.Context()
	list, err := s.st.StorefrontDomains(ctx, f.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	free, err := s.st.BindableDomains(ctx, f.OwnerID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// never the address the panel itself is used on
	available := []store.StorefrontDomain{}
	for _, d := range free {
		if !s.panelHost(r, d.Host) {
			available = append(available, d)
		}
	}
	httpx.JSON(w, status, map[string]any{"domains": list, "available": available})
}

func (s *Service) listDomains(w http.ResponseWriter, r *http.Request) {
	f, a, ok := s.front(w, r, view)
	if !ok {
		return
	}
	s.domainList(w, r, f, a, http.StatusOK)
}

// panelHost: the host the panel is reached on. Making it a shop domain
// would lock the team out of the panel.
func (s *Service) panelHost(r *http.Request, host string) bool {
	return host == domains.HostOnly(r.Host) || (s.doms.PublicHost() != "" && host == s.doms.PublicHost())
}

func cleanHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.TrimPrefix(strings.TrimPrefix(h, "https://"), "http://")
	return domains.HostOnly(strings.TrimSuffix(strings.SplitN(h, "/", 2)[0], "."))
}

// bindable: the account may give this existing domain to its storefront.
func bindable(d *store.StorefrontDomain, owner *int64) bool {
	if d.StorefrontID != nil || !d.Enabled || (d.OwnerID == nil) != (owner == nil) || (owner != nil && *d.OwnerID != *owner) {
		return false
	}
	for _, role := range d.Roles {
		if role == "panel" || role == "delivery" || role == "login" {
			return false
		}
	}
	return true
}

func (s *Service) addDomain(w http.ResponseWriter, r *http.Request) {
	f, a, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	ctx := r.Context()
	var in struct {
		Host     string `json:"host"`
		DomainID int64  `json:"domain_id"`
		Primary  bool   `json:"primary"`
	}
	if err := decode(w, r, &in, 1<<12); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	have, err := s.st.StorefrontDomains(ctx, f.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(have) >= maxDomains {
		s.bad(w, r, "a storefront has at most 5 domains")
		return
	}
	var existing *store.StorefrontDomain
	host := cleanHost(in.Host)
	switch {
	case in.DomainID > 0:
		if existing, err = s.st.StorefrontDomainByID(ctx, in.DomainID); err != nil {
			s.fail(w, r, err)
			return
		}
		host = existing.Host
	case !domains.ValidHost(host):
		s.bad(w, r, "host must be a domain name like shop.example.com")
		return
	default:
		if d, err := s.st.StorefrontDomainByHost(ctx, host); err == nil {
			existing = d
		}
	}
	if s.panelHost(r, host) {
		s.bad(w, r, "this is the address of the panel: a storefront needs a domain of its own")
		return
	}
	var id int64
	if existing != nil {
		// a domain the panel knows: only a free one of the same owner
		if !bindable(existing, f.OwnerID) {
			httpx.Error(w, r, s.b, http.StatusConflict, "error.conflict")
			return
		}
		id = existing.ID
		if err = s.st.MakeShopDomain(ctx, id); err == nil {
			err = s.st.BindStorefrontDomain(ctx, id, f.ID, in.Primary)
		}
	} else {
		note := "storefront " + f.Slug
		if !a.staff {
			note += " – added by its reseller"
		}
		id, err = s.st.AddStorefrontDomain(ctx, f.ID, host, f.OwnerID, true, note, in.Primary)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.doms.Invalidate()
	s.changed()
	{
		go func() { // DNS and certificate: looked at now instead of at the next round
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			s.checkDomain(ctx, id)
		}()
	}
	s.domainList(w, r, f, a, http.StatusCreated)
}

// ownDomain loads the domain of the request when it belongs to the storefront.
func (s *Service) ownDomain(w http.ResponseWriter, r *http.Request, f *store.Storefront) (*store.StorefrontDomain, bool) {
	id, ok := pathInt(r, "domainID")
	if !ok {
		s.bad(w, r, "invalid id")
		return nil, false
	}
	d, err := s.st.StorefrontDomainByID(r.Context(), id)
	if err == nil && (d.StorefrontID == nil || *d.StorefrontID != f.ID) {
		err = store.ErrNotFound
	}
	if err != nil {
		s.fail(w, r, err)
		return nil, false
	}
	return d, true
}

func (s *Service) setPrimary(w http.ResponseWriter, r *http.Request) {
	f, a, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	d, ok := s.ownDomain(w, r, f)
	if !ok {
		return
	}
	var in struct {
		Primary bool `json:"primary"`
	}
	if err := decode(w, r, &in, 1<<10); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	if !in.Primary {
		s.bad(w, r, "primary must be true: pick the new main address instead of clearing the old one")
		return
	}
	if err := s.st.BindStorefrontDomain(r.Context(), d.ID, f.ID, true); err != nil {
		s.fail(w, r, err)
		return
	}
	s.changed()
	s.domainList(w, r, f, a, http.StatusOK)
}

// removeDomain takes a domain from the storefront. The operator's stays in
// the panel's domain list; one a reseller added for its storefront is deleted.
func (s *Service) removeDomain(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.front(w, r, edit)
	if !ok {
		return
	}
	d, ok := s.ownDomain(w, r, f)
	if !ok {
		return
	}
	if err := s.st.UnbindStorefrontDomain(r.Context(), f.ID, d.ID, d.OwnerID != nil); err != nil {
		s.fail(w, r, err)
		return
	}
	s.doms.Invalidate()
	s.changed()
	w.WriteHeader(http.StatusNoContent)
}

// checkDomain looks at DNS and certificate of a domain now and stores the result.
func (s *Service) checkDomain(ctx context.Context, id int64) {
	list, err := s.st.ListDomains(ctx)
	if err != nil {
		return
	}
	for i := range list {
		if list[i].ID != id {
			continue
		}
		status, detail, exp := s.doms.Check(ctx, &list[i])
		if err := s.st.SetDomainStatus(ctx, id, status, detail, exp); err == nil {
			s.doms.Report(&list[i], status, detail, exp)
			s.doms.Invalidate()
		}
		return
	}
}
