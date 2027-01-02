package billing

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Add-ons for a line in the shop (store/addonshop.go has the rules). They are
// called line add-ons here: "addon" alone is the VOD restream line of a
// checkout (CheckoutRequest.AddonID).

// soldAddon is an add-on a storefront sells: what a month costs the buyer
// there, and the selling reseller in credits.
type soldAddon struct {
	p       store.Package
	cents   int
	credits credit.Amount
}

// soldAddons are the add-ons storefront f sells (nil: the operator's shop):
// the enabled ones that have a price there. A reseller's sells those it may
// sell and that cost credits, as it sells packages; the buyer learns no more
// than that the others are not there.
func (s *Service) soldAddons(ctx context.Context, f *store.Storefront) (map[int]soldAddon, error) {
	list, err := s.st.ListAddons(ctx, true)
	if err != nil {
		return nil, err
	}
	out := map[int]soldAddon{}
	var may func(id int) bool
	var own map[int]credit.Amount
	free := false
	if f != nil && f.OwnerID != nil {
		a, err := s.st.AdminByID(ctx, *f.OwnerID)
		if err != nil || a.Disabled {
			return out, nil
		}
		rights, err := s.st.EffectiveRights(ctx, a, store.TrialDefaults{})
		if err != nil {
			return out, nil
		}
		plan, err := s.st.PlanAccess(ctx, a.ID, false)
		if err != nil {
			return out, nil // its plan is not paid: it sells nothing, as in the panel
		}
		if own, err = s.st.ResellerPrices(ctx, a.ID); err != nil {
			return nil, err
		}
		may, free = rights.MayPackage, plan != nil
	}
	cur := s.Currencies(ctx)
	for _, p := range list {
		sold := soldAddon{p: p}
		if may != nil {
			if !may(p.ID) || p.Credits <= 0 {
				continue
			}
			if sold.credits = p.Credits; free {
				sold.credits = 0
			} else if c, ok := own[p.ID]; ok {
				sold.credits = c
			}
		}
		var ok bool
		if sold.cents, ok = store.StorefrontAddonPrice(f, &p, cur); ok {
			out[p.ID] = sold
		}
	}
	return out, nil
}

// lineAddonShop is the storefront a line buys add-ons in; ok is false when
// it buys none: its owner sells nothing through payments, renewals are off
// or another shop bills it.
func (s *Service) lineAddonShop(ctx context.Context, u *store.User) (f *store.Storefront, ok bool) {
	if u.ExternalRef != "" || u.Kind == "restream" || !s.CanRenewLine(ctx, u) {
		return nil, false
	}
	f = s.frontOfLine(ctx, u)
	if s.ExternalIn(ctx, f) != nil || !s.OfferIn(ctx, f).RenewEnabled {
		return nil, false
	}
	return f, true
}

// LineAddonHas is an add-on a line has: it is included until Until.
type LineAddonHas struct {
	ID    int       `json:"id"`
	Name  string    `json:"name"`
	Until time.Time `json:"until"`
	// WithLine: it runs to the line's end (false: the line was renewed
	// without it, it ends sooner).
	WithLine bool `json:"with_line"`
}

// LineAddonOffer is an add-on a line can buy: the price a month, and for the
// days until the line's end.
type LineAddonOffer struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	MonthCents int    `json:"month_cents"`
	Days       int    `json:"days"`
	Cents      int    `json:"cents"`

	credits credit.Amount
	from    *time.Time
}

// LineAddonsView is what the customer area shows for a line.
type LineAddonsView struct {
	Currency string           `json:"currency"`
	Until    *time.Time       `json:"until"` // the line's end: what is bought runs to it
	Has      []LineAddonHas   `json:"has"`
	Offers   []LineAddonOffer `json:"offers"`
}

// LineAddons lists the add-ons of a line and those it can buy, priced to its
// end by the one price function (store.AddonPrice: every day that has begun
// counts, rounded up to the currency's smallest unit).
func (s *Service) LineAddons(ctx context.Context, u *store.User) (*LineAddonsView, error) {
	v := &LineAddonsView{Has: []LineAddonHas{}, Offers: []LineAddonOffer{}, Until: u.ExpDate}
	has, err := s.st.ShopLineAddons(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for _, a := range has {
		h := LineAddonHas{ID: a.ID, Name: a.Name, WithLine: a.EndsAt == nil}
		switch {
		case a.EndsAt != nil:
			h.Until = *a.EndsAt
		case u.ExpDate != nil && u.ExpDate.After(now):
			h.Until = *u.ExpDate
		default:
			continue // the line has ended, and its add-ons with it
		}
		v.Has = append(v.Has, h)
	}
	f, ok := s.lineAddonShop(ctx, u)
	if !ok {
		return v, nil
	}
	v.Currency = s.OfferIn(ctx, f).Currency
	own, err := s.st.LineHasOwnBouquets(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	if store.AddonBlock(u, own, now) != "" {
		return v, nil
	}
	sold, err := s.soldAddons(ctx, f)
	if err != nil {
		return nil, err
	}
	for _, x := range sold {
		o := LineAddonOffer{ID: x.p.ID, Name: x.p.Name, MonthCents: x.cents, credits: x.credits}
		from := now
		if i := slices.IndexFunc(has, func(a store.LineAddon) bool { return a.ID == x.p.ID }); i >= 0 {
			if has[i].EndsAt == nil {
				continue // it has it to its end
			}
			o.from, from = has[i].EndsAt, *has[i].EndsAt
		}
		if !x.p.Fits(*u.PackageID) {
			continue
		}
		if o.Days = store.AddonDays(u.ExpDate.Sub(from)); o.Days <= 0 {
			continue
		}
		o.Cents = int(store.AddonPrice(int64(x.cents), o.Days))
		o.credits = credit.Amount(store.AddonPrice(int64(x.credits), o.Days))
		v.Offers = append(v.Offers, o)
	}
	slices.SortFunc(v.Offers, func(a, b LineAddonOffer) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return a.ID - b.ID
	})
	return v, nil
}

// sellerHas reports whether the selling account of o (nil: the operator,
// who pays nothing) has the credits the order costs it.
func (s *Service) sellerHas(ctx context.Context, o *store.Order) bool {
	if o.SellerID == nil || o.Credits <= 0 {
		return true
	}
	a, err := s.st.AdminByID(ctx, *o.SellerID)
	return err == nil && a.Credits >= o.Credits
}

// draftLineAddons builds the order that puts add-ons ids on line u, and its
// summary.
func (s *Service) draftLineAddons(ctx context.Context, u *store.User, ids []int) (*store.Order, *CheckoutPrice, error) {
	if u.ExternalRef != "" || s.LineBilledExternally(ctx, u) {
		return nil, nil, ErrBilledExternally
	}
	if err := renewable(u); err != nil {
		return nil, nil, err
	}
	f, ok := s.lineAddonShop(ctx, u)
	if !ok {
		return nil, nil, ErrNotOffered
	}
	v, err := s.LineAddons(ctx, u)
	if err != nil {
		return nil, nil, err
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	if len(ids) == 0 || len(ids) > 50 {
		return nil, nil, &InputError{"line_addon_ids: pick at least one add-on"}
	}
	p := &CheckoutPrice{Items: []PriceItem{}, Currency: v.Currency}
	o := &store.Order{Kind: "line_addons", UserID: &u.ID, CustomerID: u.CustomerID, Currency: v.Currency}
	if f != nil {
		o.StorefrontID, o.SellerID = &f.ID, f.OwnerID
	}
	var names []string
	for _, id := range ids {
		i := slices.IndexFunc(v.Offers, func(x LineAddonOffer) bool { return x.ID == id })
		if i < 0 {
			return nil, nil, ErrNotOffered // not sold here, not for the line's package, or the line has it
		}
		a := v.Offers[i]
		o.LineAddons = append(o.LineAddons, store.OrderLineAddon{ID: a.ID, Name: a.Name, Days: a.Days, Cents: a.Cents, Credits: a.credits, From: a.from, Until: u.ExpDate})
		p.Items = append(p.Items, PriceItem{Type: "line_addon", ID: a.ID, Name: a.Name, N: a.Days, Cents: a.Cents})
		p.Total += a.Cents
		o.Credits += a.credits
		names = append(names, a.Name)
	}
	if !s.sellerHas(ctx, o) {
		return nil, nil, ErrNotOffered
	}
	p.Days = o.LineAddons[0].Days
	o.AmountCents, o.Description = p.Total, "Add-ons: "+strings.Join(names, ", ")+" – "+u.Username
	return o, p, nil
}

// QuoteLineAddons prices add-ons for a line.
func (s *Service) QuoteLineAddons(ctx context.Context, u *store.User, ids []int, useRewards bool) (*CheckoutPrice, error) {
	o, p, err := s.draftLineAddons(ctx, u, ids)
	if err != nil {
		return nil, err
	}
	if useRewards && o.SellerID == nil && o.Currency == s.Currencies(ctx).Base {
		if spend := s.rewardSpend(ctx, o.CustomerID, p.Total); spend > 0 {
			p.Items = append(p.Items, PriceItem{Type: "rewards", Cents: -spend})
			p.Total -= spend
		}
	}
	return p, nil
}

// OrderLineAddons opens the order that puts add-ons on a line: paid like a
// renewal, delivered when the money is there (store.FulfilOrder). Coupons
// are for packages.
func (s *Service) OrderLineAddons(ctx context.Context, u *store.User, ids []int, pay Pay, base, ip string) (*store.Order, error) {
	o, _, err := s.draftLineAddons(ctx, u, ids)
	if err != nil {
		return nil, err
	}
	if err := s.limit(ctx, "u"+strconv.FormatInt(u.ID, 10), 10); err != nil {
		return nil, err
	}
	pay.Coupon = ""
	o.IP = ip
	return s.open(ctx, o, "renew", pay, func(ref string) string { return base + "/account?order=" + ref })
}

// LineAddonPrice is an add-on of a line in the summary of its renewal.
type LineAddonPrice struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	// Sold: it can be renewed with the line here, for Cents; Picked: it is.
	// Ends: the day it ends when it is not renewed (nil: with this renewal –
	// the line has ended, or the package is not one the add-on is for:
	// Unfit).
	Sold   bool       `json:"sold"`
	Picked bool       `json:"picked"`
	Unfit  bool       `json:"unfit"`
	Cents  int        `json:"cents"`
	Ends   *time.Time `json:"ends,omitempty"`
}

// renewLineAddons adds the add-ons of line u to the renewal o: each one the
// line has to its end and the storefront sells for the new package, unless
// want (nil: all of them) leaves it out. The others are listed with the day
// they end, so that no renewal ends one without saying so. A selling
// reseller whose credits cover the line but not an add-on too still renews
// the line: that add-on is not sold. strict (an order, not its price): one
// that is wanted and not renewed here refuses it – the page names the add-ons
// of its last summary, and nobody pays for other things than it showed.
func (s *Service) renewLineAddons(ctx context.Context, o *store.Order, p *CheckoutPrice, u *store.User, f *store.Storefront, pkgID, termDays int, want *[]int, strict bool) error {
	has, err := s.st.ShopLineAddons(ctx, u.ID)
	if err != nil {
		return err
	}
	var sold map[int]soldAddon
	own := false
	var left credit.Amount // what the seller has beside the line's price
	if len(has) > 0 {
		if sold, err = s.soldAddons(ctx, f); err != nil {
			return err
		}
		if own, err = s.st.LineHasOwnBouquets(ctx, u.ID); err != nil {
			return err
		}
		if o.SellerID != nil {
			a, err := s.st.AdminByID(ctx, *o.SellerID)
			if err != nil {
				return ErrNotOffered
			}
			left = a.Credits - o.Credits
		}
	}
	runs := u.ExpDate.After(time.Now())
	picked, known := map[int]bool{}, map[int]bool{}
	for _, a := range has {
		known[a.ID] = true
		row := LineAddonPrice{ID: a.ID, Name: a.Name, Unfit: !a.Fits(pkgID)}
		x, ok := sold[a.ID]
		credits := credit.Amount(store.AddonPrice(int64(x.credits), termDays))
		if runs && !row.Unfit {
			if row.Ends = u.ExpDate; a.EndsAt != nil {
				row.Ends = a.EndsAt // left out before: it can be bought again to the line's end
			}
		}
		if ok && own && !row.Unfit && a.EndsAt == nil && (o.SellerID == nil || credits <= left) {
			row.Sold, row.Cents = true, int(store.AddonPrice(int64(x.cents), termDays))
			row.Picked = want == nil || slices.Contains(*want, a.ID)
		}
		if !row.Sold && !runs {
			continue // the line has ended and it with it: nothing to say
		}
		p.LineAddons = append(p.LineAddons, row)
		if !row.Picked {
			continue
		}
		picked[a.ID] = true
		left -= credits
		o.LineAddons = append(o.LineAddons, store.OrderLineAddon{ID: a.ID, Name: a.Name, Days: termDays, Cents: row.Cents, Credits: credits})
		p.Items = append(p.Items, PriceItem{Type: "line_addon", ID: a.ID, Name: a.Name, N: termDays, Cents: row.Cents})
		p.Total += row.Cents
		o.Credits += credits
		o.Description += " + " + a.Name
	}
	if want != nil {
		for _, id := range *want {
			if !known[id] || strict && !picked[id] {
				return ErrNotOffered // not an add-on of the line, or not renewed here
			}
		}
	}
	return nil
}
