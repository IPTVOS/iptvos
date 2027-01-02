package store

import (
	"math"
	"sort"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
)

// The offer of a storefront by period (#178). A storefront sells each of its
// packages for the periods it picks – 1 to 12 months and 2 years
// (ShopPeriods) –, each at its own price or at the automatic one: the
// package's price for its own term (in the storefront's currency, with the
// storefront's percentage, a reseller's floor) scaled to the period and
// rounded like a converted price; a restream package's monthly price times
// the months, less the package's discount for the period. A line's expiry
// follows the period it was bought for (calendar months).

// SFPeriods: package id -> months ("0" = a line package's own term when it
// is not whole months) -> price by currency (none = automatic).
type SFPeriods map[string]map[string]map[string]int

// SFOfferPeriods are a storefront's periods of line and restream packages.
type SFOfferPeriods struct {
	Line     SFPeriods `json:"line,omitempty"`
	Restream SFPeriods `json:"restream,omitempty"`
	// LineAddons: add-on id -> the storefront's own price for a month by
	// currency (none = the panel's; addonshop.go).
	LineAddons map[string]map[string]int `json:"line_addons,omitempty"`
}

// DefaultRestreamPeriods are the periods of a restream package a storefront
// has not set (as sold before periods were picked per storefront).
var DefaultRestreamPeriods = []int{1, 2, 3, 4, 5, 6}

// PackageMonths is the number of months a term of days stands for (0 = not
// a whole number of months).
func PackageMonths(days int) int {
	switch {
	case days >= 28 && days <= 31:
		return 1
	case days >= 360 && days <= 366:
		return 12
	case days >= 720 && days <= 732:
		return 24
	case days > 31 && days%30 == 0 && days/30 <= 36:
		return days / 30
	}
	return 0
}

// PeriodDays is about how many days a period of months is (lists, the
// pages' "per month" figures); the expiry itself counts calendar months.
func PeriodDays(months int) int {
	switch months {
	case 12:
		return 365
	case 24:
		return 730
	}
	return 30 * months
}

// LinePeriodOK reports whether a line package of own months (its own term,
// 0 = not whole months) can be sold for months: its own term always; whole
// months only when its term is whole months.
func LinePeriodOK(own, months int) bool {
	if own == 0 {
		return months == 0
	}
	return months == own || ValidPeriod(months)
}

func sortedMonths(m map[string]map[string]int, ok func(int) bool) []int {
	var out []int
	for k := range m {
		if n, err := strconv.Atoi(k); err == nil && ok(n) {
			out = append(out, n)
		}
	}
	sort.Ints(out)
	return out
}

// LinePeriods are the periods a storefront sells a line package for, the
// shortest first: those picked for it, else its own term.
func (f *Storefront) LinePeriods(p *Package) []int {
	own := PackageMonths(p.DurationDays)
	if f != nil {
		if list := sortedMonths(f.Periods.Line[itoa(p.ID)], func(m int) bool { return LinePeriodOK(own, m) }); len(list) > 0 {
			return list
		}
	}
	return []int{own}
}

// RestreamPeriods are the periods a storefront sells a restream package for
// (none for a paid trial: it is sold once for its days).
func (f *Storefront) RestreamPeriods(p *RestreamPackage) []int {
	if p.TrialDays > 0 {
		return nil
	}
	if f != nil {
		if list := sortedMonths(f.Periods.Restream[itoa(p.ID)], ValidPeriod); len(list) > 0 {
			return list
		}
	}
	return append([]int(nil), DefaultRestreamPeriods...)
}

// SellsPeriod reports whether a storefront sells a line package for months.
func (f *Storefront) SellsPeriod(p *Package, months int) bool {
	return hasInt(f.LinePeriods(p), months)
}

// ownPrice is the price a storefront set for a package and period in cur (0 = none).
func ownPrice(m SFPeriods, id, months int, cur string) int {
	return m[itoa(id)][itoa(months)][cur]
}

// Scale is an amount for its own term taken to months (own: the term in
// months; 0 = the term is not whole months, the amount stays).
func Scale(cents, own, months int) int {
	if own <= 0 || months == own || cents == 0 {
		return cents
	}
	return int(math.Round(float64(cents) * float64(months) / float64(own)))
}

// ScaleUp is Scale rounded up (credits: a longer period never costs less than its share).
func ScaleUp(n, own, months int) int {
	if own <= 0 || months == own || n == 0 {
		return n
	}
	return int(math.Ceil(float64(n) * float64(months) / float64(own)))
}

// ScaleUpCredits is ScaleUp for credits: a package's credits taken from its
// own term to months, rounded up to the next 0.1 credit.
func ScaleUpCredits(c credit.Amount, own, months int) credit.Amount {
	return credit.Amount(ScaleUp(int(c), own, months))
}

// PeriodPrice is the price of a line package for months in a storefront, in
// its currency, and the automatic price it would have (auto: the term's
// price scaled, before a price of the storefront's own; 0 = none). ok is
// false when the package cannot be sold there for months.
func PeriodPrice(f *Storefront, p *Package, months int, c Currencies) (price, auto int, ok bool) {
	term, _ := StorefrontPrice(f, p, c)
	cur := c.Of(f)
	own := PackageMonths(p.DurationDays)
	var periods SFPeriods
	if f != nil {
		periods = f.Periods.Line
	}
	// a price set for the package's own term is the base of the other periods
	if v := ownPrice(periods, p.ID, own, cur); v > 0 {
		term = v
	}
	if term > 0 {
		auto = term
		if months != own {
			auto = RoundPrice(Scale(term, own, months), c.Round)
		}
	}
	price = auto
	if v := ownPrice(periods, p.ID, months, cur); v > 0 {
		price = v
	}
	if f != nil && f.OwnerID != nil {
		// a reseller's price: never below the operator's minimum for the period
		min := Scale(MinPrice(p, c, cur), own, months)
		if price > 0 && price < min {
			price = min
		}
		if auto > 0 && auto < min {
			auto = min
		}
	}
	return price, auto, price > 0
}

// PeriodDiscount is the discount (percent) of a restream period: the highest
// tier at or below it.
func PeriodDiscount(tiers map[string]int, months int) int {
	best, at := 0, 0
	for k, v := range tiers {
		m, err := strconv.Atoi(k)
		if err != nil || m > months || m < at {
			continue
		}
		best, at = v, m
	}
	return best
}

// DiscountedMonths is months of a monthly price less the tier's discount (cents, rounded).
func DiscountedMonths(monthly, months int, tiers map[string]int) int {
	full := monthly * months
	return full - (full*PeriodDiscount(tiers, months)+50)/100
}

// RestreamPeriodPrice is the price of a restream package for months in a
// storefront and its automatic price (the monthly price times the months,
// less the package's discount for the period).
func RestreamPeriodPrice(f *Storefront, p *RestreamPackage, months int, c Currencies) (price, auto int, ok bool) {
	monthly, ok := StorefrontRestreamPrice(f, p, c)
	if !ok {
		return 0, 0, false
	}
	auto = DiscountedMonths(monthly, months, p.PeriodDiscounts)
	price = auto
	if f != nil {
		if v := ownPrice(f.Periods.Restream, p.ID, months, c.Of(f)); v > 0 {
			price = v
		}
	}
	return price, auto, price > 0
}

// Period is a package as sold for one period in a storefront: what the
// shop, the checkout and renewals show.
type Period struct {
	Months     int `json:"months"` // 0 = a line package's own term (Days)
	Days       int `json:"days"`
	PriceCents int `json:"price_cents"`
	// FullCents: what the months cost at the monthly (or term) rate – more
	// than the price when the period is cheaper per month (restream: its
	// discount; lines: a price of its own).
	FullCents int `json:"full_cents,omitempty"`
	Discount  int `json:"discount,omitempty"` // restream: the package's percent for the period
}

// ExpandPeriods turns packages priced for their own term with their Periods
// into one plan per period: price, days, months, and the crossed-out price,
// extra connection price and credits taken to the period.
func ExpandPeriods(list []Package) []Package {
	out := make([]Package, 0, len(list))
	for _, p := range list {
		if len(p.Periods) == 0 {
			out = append(out, p)
			continue
		}
		own := PackageMonths(p.DurationDays)
		for _, per := range p.Periods {
			x := p
			x.Periods = nil
			x.Months, x.PriceCents = per.Months, per.PriceCents
			if per.Months > 0 && per.Months != own {
				x.DurationDays = PeriodDays(per.Months)
			}
			x.CompareCents = Scale(p.CompareCents, own, per.Months)
			if x.CompareCents <= x.PriceCents {
				x.CompareCents = 0
			}
			x.ExtraConnCents = Scale(p.ExtraConnCents, own, per.Months)
			x.Credits = ScaleUpCredits(p.Credits, own, per.Months)
			out = append(out, x)
		}
	}
	return out
}
