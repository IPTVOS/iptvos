package billing

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// The checkout: what the buyer picked (plan and options) becomes an order
// priced by the panel – the same function prices the checkout page (quote)
// and the order, so the page never shows another amount than is charged.

// ErrLineKind: the package is not for this kind of line (lines with a user
// name and password, or MAG lines).
var ErrLineKind = errors.New("this package is not for this kind of line")

// ErrFirstOnly: the package is for a customer's first order only.
var ErrFirstOnly = errors.New("this package is for your first order only")

// CheckoutRequest is the plan and the options picked on the checkout page.
type CheckoutRequest struct {
	Kind       string `json:"kind"`              // line | mag | restream
	PackageID  int    `json:"package_id"`        // line package, or restream package
	MAC        string `json:"mac"`               // mag
	Months     int    `json:"months"`            // the period: months the storefront sells the package for (0 = a line package's own term)
	Extra      int    `json:"extra_connections"` // line packages: extra connections
	AddonID    int    `json:"addon_package_id"`  // live restream: a VOD restream package with it
	Coupon     string `json:"coupon"`            // line packages
	UseRewards bool   `json:"use_rewards"`       // pay part from the reward balance
	// LineAddons (renewals of a line): the add-ons of the line to renew with
	// it (nil = all it has; those left out end with the old term). Not
	// AddonID: that is a second, restream line.
	LineAddons *[]int `json:"line_addon_ids"`
	// AB: the variants of the storefront's A/B tests the buyer saw ({"<section>": "a"}).
	AB map[string]string `json:"ab,omitempty"`

	quote bool // the price only (Quote), no order
}

// PriceItem is a row of the checkout summary; the page words it by type.
type PriceItem struct {
	Type  string `json:"type"`         // plan | extra | upgrade (a bigger package for the time left) | period_discount | addon (a VOD restream line) | addon_discount | line_addon (an add-on of the line) | coupon | rewards
	ID    int    `json:"id,omitempty"` // line_addon: the add-on
	Name  string `json:"name,omitempty"`
	N     int    `json:"n,omitempty"` // months, connections, percent or (line_addon) days
	Cents int    `json:"cents"`       // negative for discounts
}

// CheckoutPrice is the priced checkout.
type CheckoutPrice struct {
	Items       []PriceItem `json:"items"`
	Total       int         `json:"total_cents"`
	Currency    string      `json:"currency"`
	CouponValid bool        `json:"coupon_valid"`
	Months      int         `json:"months,omitempty"`
	Days        int         `json:"days,omitempty"`
	// LineAddons (renewals): the add-ons the line has, renewed or ending.
	LineAddons []LineAddonPrice `json:"line_addons,omitempty"`
}

// draft builds the order a checkout makes for a customer (new line) or a line
// (renewal) – without the coupon, which open() applies – and its summary.
func (s *Service) draft(ctx context.Context, c *store.Customer, u *store.User, req CheckoutRequest) (*store.Order, *CheckoutPrice, error) {
	// A line a billing system made is paid there (in any mode).
	if u != nil && u.ExternalRef != "" {
		return nil, nil, ErrBilledExternally
	}
	// The storefront decides the currency, the prices and the seller: the
	// request's for a new line, the line owner's for a renewal.
	f := storefront.From(ctx)
	if u != nil {
		if f = s.frontOfLine(ctx, u); f == nil && u.OwnerID != nil {
			return nil, nil, ErrNotOffered
		}
	}
	// One that sells through another shop takes no money at all: no line
	// package, no restream, no renewal, package change or extra connections.
	if s.ExternalIn(ctx, f) != nil {
		return nil, nil, ErrBilledExternally
	}
	if u != nil {
		if err := renewable(u); err != nil {
			return nil, nil, err
		}
	}
	off, cur := s.OfferIn(ctx, f), s.Currencies(ctx)
	p := &CheckoutPrice{Items: []PriceItem{}, Currency: off.Currency}
	o := &store.Order{Currency: off.Currency, AB: cleanAB(req.AB)}
	if f != nil {
		o.StorefrontID, o.SellerID = &f.ID, f.OwnerID
	}
	if c != nil {
		o.CustomerID, o.Email, o.Kind = &c.ID, c.Email, "line"
	}
	if u != nil {
		o.UserID, o.CustomerID, o.Kind = &u.ID, u.CustomerID, "renew"
		if u.Kind == "restream" {
			req.Kind = "restream"
		} else if req.Kind == "restream" {
			return nil, nil, ErrNotOffered
		}
	}

	if req.Kind == "restream" {
		if !off.Restream {
			return nil, nil, ErrNotOffered
		}
		pkg, err := s.restreamPackage(ctx, req.PackageID)
		if err != nil {
			return nil, nil, err
		}
		if f != nil && !f.SellsRestream(pkg.ID) {
			return nil, nil, ErrNotOffered
		}
		var sold bool
		if pkg.PriceCents, sold = store.StorefrontRestreamPrice(f, pkg, cur); !sold { // in the storefront's currency
			return nil, nil, ErrNotOffered
		}
		o.LineKind, o.RestreamPackageID = "restream", &pkg.ID
		desc := pkg.Name
		if pkg.TrialDays > 0 {
			// A paid trial: once per customer and kind, never as a renewal.
			if u != nil {
				return nil, nil, ErrNotOffered
			}
			if c != nil {
				if used, err := s.st.CustomerRestreamTrial(ctx, c.ID, pkg.Kind); err != nil {
					return nil, nil, err
				} else if used {
					return nil, nil, ErrTrialUsed
				}
			}
			o.Days, p.Days = pkg.TrialDays, pkg.TrialDays
			p.Items = append(p.Items, PriceItem{Type: "plan", Name: pkg.Name, N: pkg.TrialDays, Cents: pkg.PriceCents})
			p.Total = pkg.PriceCents
		} else {
			// the periods the storefront sells the package for, each with its price
			var per *store.Period
			periods := restreamPeriods(f, pkg, cur)
			for i := range periods {
				if periods[i].Months == req.Months {
					per = &periods[i]
				}
			}
			if per == nil {
				return nil, nil, &InputError{"months: not a period of this package here"}
			}
			full, price := pkg.PriceCents*req.Months, per.PriceCents
			o.Months, p.Months = req.Months, req.Months
			p.Items = append(p.Items, PriceItem{Type: "plan", Name: pkg.Name, N: req.Months, Cents: full})
			if price < full {
				p.Items = append(p.Items, PriceItem{Type: "period_discount", N: (full - price) * 100 / full, Cents: price - full})
			} else if price > full {
				p.Items[len(p.Items)-1].Cents = price // a period's own price above the monthly rate
			}
			p.Total = price
			desc += " · " + strconv.Itoa(req.Months) + " × " + strconv.Itoa(pkg.MaxConnections) + " connections"
			// VOD with a new live line, at a discount.
			if req.AddonID > 0 {
				if u != nil || pkg.Kind != "live" {
					return nil, nil, ErrNotOffered
				}
				vod, err := s.restreamPackage(ctx, req.AddonID)
				if err != nil || vod.Kind != "vod" || vod.TrialDays > 0 || (f != nil && !f.SellsRestream(vod.ID)) {
					return nil, nil, ErrNotOffered
				}
				vfull, _, ok := store.RestreamPeriodPrice(f, vod, req.Months, cur)
				if !ok {
					return nil, nil, ErrNotOffered
				}
				vdisc := (vfull*pkg.VODDiscount + 50) / 100 // the live package sets the discount
				o.AddonPackageID = &vod.ID
				p.Items = append(p.Items, PriceItem{Type: "addon", Name: vod.Name, N: vod.MaxConnections, Cents: vfull})
				if vdisc > 0 {
					p.Items = append(p.Items, PriceItem{Type: "addon_discount", N: pkg.VODDiscount, Cents: -vdisc})
				}
				p.Total += vfull - vdisc
				desc += " + " + vod.Name
			}
		}
		o.Description = desc
		if u != nil {
			if err := s.addUpgrade(ctx, o, p, u, f, cur); err != nil {
				return nil, nil, err
			}
			o.Description += " – " + u.Username
		}
		o.AmountCents = p.Total
		return o, p, nil
	}

	// Line packages: new line (app or MAG box) or a renewal.
	if u != nil && !off.RenewEnabled || u == nil && !off.ShopEnabled {
		return nil, nil, ErrNotOffered
	}
	if u == nil {
		switch req.Kind {
		case "", "line":
			o.LineKind = "line"
		case "mag":
			if req.MAC == "" {
				return nil, nil, &InputError{"MAC address required"}
			}
			if _, err := s.st.DeviceByMAC(ctx, req.MAC); err == nil {
				return nil, nil, store.ErrConflict
			}
			o.LineKind, o.MAC = "mag", req.MAC
		default:
			return nil, nil, &InputError{"kind must be line, mag or restream"}
		}
	}
	pkg, err := s.shopPackageIn(ctx, f, req.PackageID)
	if err != nil {
		return nil, nil, err
	}
	// A package for the other kind of line only: not for a new line of this
	// kind, and not for a line that has another package (its own renews it).
	if u == nil && !pkg.AllowsKind(o.LineKind) {
		return nil, nil, ErrLineKind
	}
	if u != nil && (u.PackageID == nil || *u.PackageID != pkg.ID) && !pkg.AllowsKind(u.Kind) {
		return nil, nil, ErrLineKind
	}
	// The period: one the storefront sells the package for (none asked: its first).
	per := pkg.Periods[0]
	if req.Months != 0 || len(pkg.Periods) > 1 {
		found := false
		for _, x := range pkg.Periods {
			if x.Months == req.Months {
				per, found = x, true
			}
		}
		if !found && req.Months != 0 {
			return nil, nil, &InputError{"months: not a period of this package here"}
		}
	}
	own := store.PackageMonths(pkg.DurationDays)
	if o.SellerID != nil {
		// A reseller's storefront: the line costs the reseller its price of
		// the package for the period – it must have the credits, or an
		// unlimited plan (nothing) –; no extra connections there.
		adding := u == nil || u.ExpDate != nil && !u.ExpDate.After(time.Now())
		credits, ok := s.sellerPrice(ctx, *o.SellerID, pkg, adding)
		credits = store.ScaleUpCredits(credits, own, per.Months)
		if req.Extra != 0 || !ok {
			return nil, nil, ErrNotOffered
		}
		if a, err := s.st.AdminByID(ctx, *o.SellerID); err != nil || a.Credits < credits {
			return nil, nil, ErrNotOffered
		}
		o.Credits = credits
	}
	if (pkg.RenewOnly && u == nil) || (pkg.FirstOnly && u != nil) {
		return nil, nil, ErrNotOffered
	}
	if pkg.FirstOnly && c != nil {
		if n, err := s.st.PaidOrders(ctx, c.ID); err != nil || n > 0 {
			return nil, nil, ErrFirstOnly
		}
	}
	extra := store.Scale(pkg.ExtraConnCents, own, per.Months) // each extra connection for the period
	if pkg.MaxConnections == 0 || o.LineKind == "mag" || u != nil && u.Kind == "mag" {
		pkg.ExtraConnMax = 0 // unlimited already; a MAG line is one box with one connection
	}
	if req.Extra < 0 || req.Extra > pkg.ExtraConnMax || (req.Extra > 0 && extra == 0) {
		return nil, nil, &InputError{"extra_connections: 0-" + strconv.Itoa(pkg.ExtraConnMax)}
	}
	o.PackageID, o.Days, o.ExtraConnections = &pkg.ID, per.Days, req.Extra
	if per.Months > 0 {
		o.Months, p.Months = per.Months, per.Months // the expiry counts calendar months
	}
	p.Days = per.Days
	p.Items = append(p.Items, PriceItem{Type: "plan", Name: pkg.Name, N: per.Months, Cents: per.PriceCents})
	p.Total = per.PriceCents
	o.Description = pkg.Name
	if per.Months > 0 && per.Months != own {
		o.Description += " · " + periodName(per.Months)
	}
	if req.Extra > 0 {
		p.Items = append(p.Items, PriceItem{Type: "extra", N: req.Extra, Cents: req.Extra * extra})
		p.Total += req.Extra * extra
		o.Description += " + " + strconv.Itoa(req.Extra) + " extra connections"
	}
	if u != nil {
		if err := s.addUpgrade(ctx, o, p, u, f, cur); err != nil {
			return nil, nil, err
		}
		if o.UpgradeCredits > 0 {
			if a, err := s.st.AdminByID(ctx, *o.SellerID); err != nil || a.Credits < o.Credits {
				return nil, nil, ErrNotOffered
			}
		}
		// last: what the seller's credits leave beside the line decides which it can renew
		if err := s.renewLineAddons(ctx, o, p, u, f, pkg.ID, store.AddonTermDays(per.Days, per.Months), req.LineAddons, !req.quote); err != nil {
			return nil, nil, err
		}
		o.Description += " – " + u.Username
	}
	o.AmountCents = p.Total
	return o, p, nil
}

// ErrLineOff: the line is switched off or banned; a renewal would sell time
// it cannot play.
var ErrLineOff = errors.New("the line is switched off")

// renewable: a line can be sold a renewal (nil), or why not.
func renewable(u *store.User) error {
	switch {
	case u.Status != "active":
		return ErrLineOff
	case u.ExpDate == nil:
		return store.ErrNeverExpires
	}
	return nil
}

// daysLeft is the time a line still has, in days (rounded up).
func daysLeft(u *store.User) int {
	return int((time.Until(*u.PlayableUntil()) + 24*time.Hour - 1) / (24 * time.Hour))
}

// addUpgrade adds the difference a renewal of u pays for the time the line
// still has (store.RenewalDue) to the order and its price.
func (s *Service) addUpgrade(ctx context.Context, o *store.Order, p *CheckoutPrice, u *store.User, f *store.Storefront, cur store.Currencies) error {
	at := time.Now().Truncate(time.Microsecond) // as the database keeps it
	due, err := s.st.RenewalDue(ctx, u.ID, store.RenewalWith{PackageID: o.PackageID, RestreamPackageID: o.RestreamPackageID, Extra: o.ExtraConnections},
		store.RenewalPricing{Front: f, Cur: cur, Seller: o.SellerID}, at)
	if err != nil {
		return err
	}
	if o.SellerID != nil && o.Credits == 0 {
		due.Credits = 0 // an unlimited plan (sellerPrice): the bigger package costs nothing either
	}
	if due.Cents > 0 {
		p.Items = append(p.Items, PriceItem{Type: "upgrade", N: daysLeft(u), Cents: due.Cents})
		p.Total += due.Cents
		o.Description += " + difference for the time left"
	}
	o.UpgradeCents, o.UpgradeCredits, o.PricedAt, o.PricedLine, o.PricedTerms = due.Cents, due.Credits, &at, due.State, due.Terms
	o.Credits += due.Credits
	return nil
}

// pricingOf is where an order was sold, for what its renewal owes when it is
// delivered: its storefront, in the order's currency.
func (s *Service) pricingOf(ctx context.Context, o *store.Order) store.RenewalPricing {
	in := store.RenewalPricing{Cur: s.Currencies(ctx), Seller: o.SellerID}
	if o.StorefrontID != nil && s.fronts != nil {
		in.Front = s.fronts.ByID(ctx, *o.StorefrontID)
	}
	if in.Front == nil {
		// the storefront is gone; the operator's shop has the base currency
		in.CreditsOnly = o.StorefrontID != nil || o.SellerID != nil || o.Currency != in.Cur.Base
	} else if in.Cur.Of(in.Front) != o.Currency {
		f := *in.Front
		f.Currency = o.Currency
		in.Front = &f
	}
	return in
}

// periodName is a period in the order's description (English, like the rest of it).
func periodName(months int) string {
	switch {
	case months == 1:
		return "1 month"
	case months == 24:
		return "2 years"
	}
	return strconv.Itoa(months) + " months"
}

// Quote prices a checkout (with the coupon, for line packages).
func (s *Service) Quote(ctx context.Context, c *store.Customer, u *store.User, req CheckoutRequest) (*CheckoutPrice, error) {
	req.quote = true
	o, p, err := s.draft(ctx, c, u, req)
	if err != nil {
		return nil, err
	}
	if o.LineKind != "restream" && req.Coupon != "" {
		scope := "shop"
		if u != nil {
			scope = "renew"
		}
		if _, d, err := s.couponFor(ctx, req.Coupon, scope, p.Total, o); err == nil && d > 0 {
			p.Items = append(p.Items, PriceItem{Type: "coupon", Name: NormCode(req.Coupon), Cents: -d})
			p.Total -= d
			p.CouponValid = true
		}
	}
	if req.UseRewards && o.SellerID == nil && o.Currency == s.Currencies(ctx).Base {
		if spend := s.rewardSpend(ctx, o.CustomerID, p.Total); spend > 0 {
			p.Items = append(p.Items, PriceItem{Type: "rewards", Cents: -spend})
			p.Total -= spend
		}
	}
	return p, nil
}

// ShopOrder opens the order of a checkout for a customer: a line (app or
// MAG box, extra connections) or a restream line (with a VOD add-on).
func (s *Service) ShopOrder(ctx context.Context, c *store.Customer, req CheckoutRequest, pay Pay, base, ip string) (*store.Order, error) {
	o, _, err := s.draft(ctx, c, nil, req)
	if err != nil {
		return nil, err
	}
	if err := s.limit(ctx, "c"+strconv.FormatInt(c.ID, 10), 10); err != nil {
		return nil, err
	}
	if o.LineKind == "restream" {
		pay.Coupon = "" // coupons are for line packages
	}
	o.IP = ip
	return s.open(ctx, o, "shop", pay, func(ref string) string { return base + "/shop/order/" + ref })
}

// Renew opens the order that extends a line: its package (line packages:
// with extra connections) or months of a restream package.
func (s *Service) Renew(ctx context.Context, u *store.User, req CheckoutRequest, pay Pay, base, ip string) (*store.Order, error) {
	if s.LineBilledExternally(ctx, u) {
		return nil, ErrBilledExternally
	}
	if err := renewable(u); err != nil {
		return nil, err
	}
	if !s.CanRenewLine(ctx, u) {
		return nil, ErrNotOffered
	}
	o, _, err := s.draft(ctx, nil, u, req)
	if err != nil {
		return nil, err
	}
	if err := s.limit(ctx, "u"+strconv.FormatInt(u.ID, 10), 10); err != nil {
		return nil, err
	}
	if o.LineKind == "restream" {
		pay.Coupon = ""
	}
	o.IP = ip
	return s.open(ctx, o, "renew", pay, func(ref string) string { return base + "/account?order=" + ref })
}

// restreamLine builds a restream line of a paid order with the given package.
func (s *Service) restreamLine(ctx context.Context, o *store.Order, pkgID int) (*store.NewUser, error) {
	pkg, err := s.st.RestreamPackageByID(ctx, pkgID)
	if err != nil {
		return nil, errors.New("the restream package of the order was deleted")
	}
	pw := randomString(12, passChars)
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return nil, err
	}
	exp := time.Now().AddDate(0, o.Months, 0)
	if o.Months == 0 {
		exp = time.Now().Add(time.Duration(o.Days) * 24 * time.Hour)
	}
	return &store.NewUser{
		Username: randomString(10, userChars), PasswordHash: hash, PasswordEnc: s.box.Seal(pw), Status: "active",
		ExpDate: &exp, MaxConnections: pkg.MaxConnections, LangPreference: s.lineLang(ctx, o), RestreamPackageID: &pkg.ID,
		Notes: "Restream " + o.Ref[:8] + " · " + o.Email, AdultMode: s.set.Get().DefaultAdultMode, BouquetIDs: pkg.BouquetIDs,
		Kind: "restream", CustomerID: o.CustomerID, IsTrial: pkg.TrialDays > 0,
	}, nil
}
