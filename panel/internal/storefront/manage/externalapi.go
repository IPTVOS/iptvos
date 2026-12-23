package manage

import (
	"context"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The external-shop addresses for the Reseller API (apiv1, GET and PUT
// /api/v1/storefront/external-urls): a billing system's setup wizard (the
// WHMCS module) fills in its order address per package. Only the account's
// own storefronts – the operator's for the team – and with the checks of
// the storefront editor.

// ExternalShops lists the storefronts of p's account (no templates, none
// that are closed).
func (s *Service) ExternalShops(ctx context.Context, p *adminauth.Principal) ([]store.Storefront, error) {
	f := store.StorefrontFilter{Owned: true, NotClosed: true}
	if p.Admin != nil && !p.IsStaff() {
		id := p.Admin.ID
		f.OwnerID = &id
	}
	list, err := s.st.ListStorefronts(ctx, f)
	if err != nil {
		return nil, err
	}
	out := list[:0]
	for _, x := range list {
		if !x.IsTemplate {
			out = append(out, x)
		}
	}
	return out, nil
}

// SetExternalShop sets how storefront id of p's account sells through
// another shop: e replaces the addresses; on switches selling there on
// (true) or back to the checkout (false; nil = as it is). bad is the
// reason a value is refused (nothing is saved); a storefront that is not
// the account's is store.ErrNotFound.
func (s *Service) SetExternalShop(ctx context.Context, p *adminauth.Principal, id int64, on *bool, e store.SFExternal) (saved *store.Storefront, bad string, err error) {
	mine, err := s.ExternalShops(ctx, p)
	if err != nil {
		return nil, "", err
	}
	var f *store.Storefront
	for i := range mine {
		if mine[i].ID == id {
			f = &mine[i]
		}
	}
	if f == nil {
		return nil, "", store.ErrNotFound
	}
	cat, err := s.catalog(ctx, f)
	if err != nil {
		return nil, "", err
	}
	if e, err = cleanExternal(e, cat); err != nil {
		return nil, err.Error(), nil
	}
	via := &f.Options.OrderVia
	wasExternal := via.Mode == "external"
	via.External = e
	switch {
	case on == nil:
	case *on:
		via.Mode = "external"
	case wasExternal:
		via.Mode = ""
	}
	if via.Mode == "external" {
		if err := sellsElsewhere(e); err != nil {
			return nil, err.Error(), nil
		}
	}
	if f.OwnerID != nil && !wasExternal && via.Mode == "external" && !s.st.ExternalShopForResellers(ctx) {
		return nil, "selling through another shop is switched off for reseller storefronts", nil
	}
	if saved, err = s.st.SaveStorefront(ctx, f); err != nil {
		return nil, "", err
	}
	if _, err := s.check(ctx, saved); err != nil {
		return nil, "", err
	}
	s.changed()
	return saved, "", nil
}
