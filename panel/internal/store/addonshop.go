package store

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
)

// The shop's side of add-ons (addons.go). To keep it apart from the restream
// add-on of a checkout (Order.AddonPackageID: a VOD restream line bought with
// a live one), everything here is called a line add-on: the order kind
// line_addons, Order.LineAddons, the checkout's line_addon_ids.
//
//   - An add-on has a price for a month in money as a package has one (the
//     base currency, a price per currency, a minimum for resellers'
//     storefronts); a storefront may set its own (SFOfferPeriods.LineAddons).
//     Without a price it is not sold in a shop.
//   - Bought for a line, it costs AddonPrice for the days the line still
//     runs. Renewed with the line, it costs the price of the term
//     (AddonTermDays).
//   - The order keeps what was agreed (OrderLineAddon). A paid order is
//     delivered exactly so, or not at all: an add-on that cannot be delivered
//     as it was paid – the line ended meanwhile, has it already, lost it or
//     takes none – is left alone and the seller is told how much was paid for
//     it (the Note… codes below). Never a day that was not paid, and no money
//     kept without a word.

// OrderLineAddon is an add-on of an order as it was agreed.
type OrderLineAddon struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Days int    `json:"days"`
	// Cents: its part of the order's price, before a coupon.
	Cents int `json:"cents"`
	// Credits: what it costs the selling reseller (0: the operator's shop, or
	// an unlimited plan).
	Credits credit.Amount `json:"credits"`
	// From (kind line_addons): the line had it to that day already and it
	// was bought from there on (nil: from the moment it is paid).
	From *time.Time `json:"from,omitempty"`
	// Until (kind line_addons): the day it was priced to – the line's end
	// when the order was made, and the last day the payment buys.
	Until *time.Time `json:"until,omitempty"`
	// Delivered: set when the paid order put it on the line or renewed it.
	Delivered bool `json:"delivered,omitempty"`
}

// More of what a delivered order can leave the seller to look at
// (Order.DeliveryNote), each with the money paid for what was not delivered:
// "<code>:<cents>".
const (
	NoteAddonLate  = "line_addon_late"  // paid after the day the add-on was bought to: nothing to put on the line
	NoteAddonTwice = "line_addon_twice" // the line has it already to that day: paid twice
	NoteAddonGone  = "line_addon_gone"  // the line takes it no more, or no longer has it to renew
	// NoteAddonOverlap: delivered, but the line had it already for some of the
	// days bought (another order for it was paid meanwhile): those were paid twice.
	NoteAddonOverlap = "line_addon_overlap"
)

// StorefrontAddonPrice is what a month of add-on p costs in storefront f (nil:
// the operator's shop), in its currency: the storefront's own price, else
// the panel's as a package's is worked out (StorefrontPrice); a reseller's
// never under the operator's minimum. ok is false when it has no price
// there: it is not sold.
func StorefrontAddonPrice(f *Storefront, p *Package, c Currencies) (cents int, ok bool) {
	if !p.IsAddon || !p.Enabled {
		return 0, false
	}
	cents, _ = StorefrontPrice(f, p, c)
	if f != nil {
		cur := c.Of(f)
		if own := f.Periods.LineAddons[itoa(p.ID)][cur]; own > 0 {
			cents = own
		}
		if f.OwnerID != nil {
			if min := MinPrice(p, c, cur); cents > 0 && cents < min {
				cents = min
			}
		}
	}
	return cents, cents > 0
}

// lineAddonCredits is what the selling reseller pays for the add-ons of an order.
func (o *Order) lineAddonCredits() (sum credit.Amount) {
	for _, a := range o.LineAddons {
		sum += a.Credits
	}
	return sum
}

// paidPart is what the buyer paid of cents of an order's price: a percentage
// coupon lowered that part too, and it is never more than was paid at all.
func (o *Order) paidPart(cents int) int {
	if full := o.AmountCents + o.RewardCents + o.DiscountCents; o.CouponPercent && full > 0 {
		cents -= (cents*o.DiscountCents + full/2) / full
	}
	return max(min(cents, o.AmountCents+o.RewardCents), 0)
}

// addonRenewal is how a paid renewal renews the add-ons agreed in it (nil:
// none – the line's add-ons end with the old term).
func (o *Order) addonRenewal() *AddonRenewal {
	if len(o.LineAddons) == 0 {
		return nil
	}
	ids := make([]int, 0, len(o.LineAddons))
	r := &AddonRenewal{Months: o.Months, Agreed: map[int]credit.Amount{}}
	r.Prices = map[int]credit.Amount{}
	for _, a := range o.LineAddons {
		ids = append(ids, a.ID)
		r.Prices[a.ID], r.Agreed[a.ID] = 0, a.Credits
	}
	r.Only = &ids
	if o.BySeller {
		r.Account = o.SellerID
	}
	return r
}

// settleLineAddons writes down which add-ons of order o were delivered and
// returns the notes for those that were not: the money paid for them, by
// reason. twice: cents of delivered ones that bought days the line had
// already. credits: what the seller pays for the order now.
func settleLineAddons(ctx context.Context, tx pgx.Tx, o *Order, delivered map[int]bool, why map[int]string, twice int, credits credit.Amount) ([]string, error) {
	open := map[string]int{}
	if twice > 0 {
		open[NoteAddonOverlap] = twice
	}
	for i := range o.LineAddons {
		a := &o.LineAddons[i]
		if a.Delivered = delivered[a.ID]; !a.Delivered {
			reason := why[a.ID]
			if reason == "" {
				reason = NoteAddonGone
			}
			open[reason] += a.Cents
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET line_addons = $2, credits = $3 WHERE id = $1`, o.ID, o.LineAddons, credits); err != nil {
		return nil, err
	}
	var notes []string
	for _, code := range []string{NoteAddonLate, NoteAddonTwice, NoteAddonOverlap, NoteAddonGone} {
		if cents, ok := open[code]; ok {
			notes = append(notes, code+":"+strconv.Itoa(o.paidPart(cents)))
		}
	}
	return notes, nil
}

// deliverLineAddons puts the add-ons of a paid order (kind line_addons) on
// its line, each to the day it was paid to: the line's end, or – the line
// was renewed since – the end it had when the order was made. The line is
// locked: of two payments for the same add-on at the same moment the second
// finds it there.
func deliverLineAddons(ctx context.Context, tx pgx.Tx, o *Order) (*User, []string, error) {
	if o.UserID == nil {
		return nil, nil, ErrNotFound
	}
	u, own, err := lockedLine(ctx, tx, *o.UserID)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	block := AddonBlock(u, own, now)
	if _, err := tx.Exec(ctx, `DELETE FROM line_addons WHERE user_id = $1 AND ends_at <= now()`, u.ID); err != nil {
		return nil, nil, err
	}
	has, err := lineAddons(ctx, tx, u.ID, 0)
	if err != nil {
		return nil, nil, err
	}
	pay := &AddonPayer{}
	if o.BySeller {
		if o.SellerID == nil {
			return nil, nil, ErrNotFound // the selling account was deleted
		}
		pay.Account = o.SellerID
	}
	delivered, why := map[int]bool{}, map[int]string{}
	var charged credit.Amount
	overlap := 0
	for _, a := range o.LineAddons {
		var row *LineAddon
		if i := slices.IndexFunc(has, func(x LineAddon) bool { return x.ID == a.ID }); i >= 0 {
			row = &has[i]
		}
		switch {
		case block == AddonExpired, a.Until == nil, !a.Until.After(now):
			why[a.ID] = NoteAddonLate
			continue
		case block != "":
			continue // gone: the line takes no add-on
		case row != nil && (row.EndsAt == nil || !row.EndsAt.Before(*a.Until)):
			why[a.ID] = NoteAddonTwice
			continue
		case a.From != nil && a.From.After(now) && (row == nil || row.EndsAt.Before(a.From.Add(-time.Minute))):
			continue // gone: it was bought from the day it ran to, and was taken off before
		}
		p, err := scanPackage(tx.QueryRow(ctx, packageSelect+` WHERE p.id = $1 AND p.is_addon`, a.ID))
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		if !p.Fits(*u.PackageID) {
			continue
		}
		// to the line's end; a line that runs longer now than it was paid for
		// gets the add-on to the day it was paid to
		var ends *time.Time
		if u.ExpDate.After(a.Until.Add(time.Minute)) {
			ends = a.Until
		}
		// The days it runs to already were bought by another order paid in
		// between: the seller pays and is told of those that are new.
		credits, days := a.Credits, a.Days
		if n := a.newDays(row, now); n < a.Days {
			days = n
			credits = credit.Amount(partOf(int64(a.Credits), n, a.Days))
			overlap += a.Cents - int(partOf(int64(a.Cents), n, a.Days))
		}
		charge, err := chargeAddon(ctx, tx, pay, u.ID, a.Name, credits, days)
		if err != nil {
			return nil, nil, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO line_addons (user_id, addon_id, ends_at, charge_ids) VALUES ($1, $2, $3, array_remove(ARRAY[$4::bigint], 0))
			ON CONFLICT (user_id, addon_id) DO UPDATE SET ends_at = EXCLUDED.ends_at, charge_ids = line_addons.charge_ids || EXCLUDED.charge_ids`,
			u.ID, a.ID, ends, charge); err != nil {
			return nil, nil, mapErr(err)
		}
		delivered[a.ID] = true
		if pay.Account != nil {
			charged += credits
		}
	}
	notes, err := settleLineAddons(ctx, tx, o, delivered, why, overlap, charged)
	return u, notes, err
}

// newDays is how many of the days add-on a was bought for the line (row: its
// add-on now, nil = none) does not have yet: all of them, unless it runs
// longer than it did when the order was made.
func (a *OrderLineAddon) newDays(row *LineAddon, now time.Time) int {
	if row == nil || row.EndsAt == nil || a.Until == nil || !row.EndsAt.After(now) || a.From != nil && !row.EndsAt.After(a.From.Add(time.Minute)) {
		return a.Days
	}
	return min(AddonDays(a.Until.Sub(*row.EndsAt)), a.Days)
}

// partOf is the part of an agreed amount that days of all its days cost,
// rounded up as the whole was.
func partOf(amount int64, days, all int) int64 {
	if all <= 0 {
		return amount
	}
	return (amount*int64(days) + int64(all) - 1) / int64(all)
}

// ShopLineAddons are the add-ons a line has now with when each ends (nil:
// with the line), for its customer.
func (s *Store) ShopLineAddons(ctx context.Context, lineID int64) ([]LineAddon, error) {
	return lineAddons(ctx, s.pool, lineID, 0)
}

// LineHasOwnBouquets: the line has bouquets of its own (one without has every channel).
func (s *Store) LineHasOwnBouquets(ctx context.Context, lineID int64) (own bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_bouquets WHERE user_id = $1)`, lineID).Scan(&own)
	return own, err
}
