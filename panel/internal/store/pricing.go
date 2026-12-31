package store

import "math"

// Prices in several currencies. A package has a price in the panel's base
// currency (price_cents) and may have one per further currency (prices). A
// currency without its own price is converted with the operator's exchange
// table and rounded to a shop price.

// ShopPeriods are the periods (months) a storefront can sell a package
// for: 1 to 12 months and 2 years.
var ShopPeriods = []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 24}

// ValidPeriod reports whether months is one of ShopPeriods.
func ValidPeriod(months int) bool {
	return hasInt(ShopPeriods, months)
}

// PriceRounds are the ways a converted price is rounded.
var PriceRounds = []string{"none", "00", "49_99", "90", "99"}

// RoundPrice rounds a converted amount (cents) to a shop price:
//
//	none   as converted
//	00     to the full unit (12.37 -> 12.00)
//	49_99  to the nearest .49 or .99
//	90     to .90
//	99     to .99
//
// Amounts under one unit stay as they are.
func RoundPrice(cents int, mode string) int {
	if cents < 100 {
		return cents
	}
	unit, rest := cents/100, cents%100
	switch mode {
	case "00":
		if rest >= 50 {
			unit++
		}
		return unit * 100
	case "49_99":
		switch {
		case rest < 25:
			return unit*100 - 1
		case rest < 75:
			return unit*100 + 49
		}
		return unit*100 + 99
	case "90":
		if rest < 40 {
			return unit*100 - 10
		}
		return unit*100 + 90
	case "99":
		if rest < 50 {
			return unit*100 - 1
		}
		return unit*100 + 99
	}
	return cents
}

// Currencies is the operator's price setup: the base currency, the exchange
// table (units of a currency per unit of the base) and the rounding.
type Currencies struct {
	Base  string
	FX    map[string]float64
	Round string
}

// Currencies returns the price setup of the panel.
func (c *BillingConfig) Currencies() Currencies {
	base := c.Currency
	if base == "" {
		base = "EUR"
	}
	return Currencies{Base: base, FX: c.FX, Round: c.PriceRound}
}

// Has reports whether prices can be shown in cur: the base currency, or one
// with an exchange rate.
func (c Currencies) Has(cur string) bool {
	return cur == c.Base || c.FX[cur] > 0
}

// Of is the currency a storefront sells in: its own – the operator's only
// when it has a rate –, else the base currency.
func (c Currencies) Of(f *Storefront) string {
	if f == nil || f.Currency == "" || (f.OwnerID == nil && !c.Has(f.Currency)) {
		return c.Base
	}
	return f.Currency
}

// Convert turns an amount of the base currency into cur (rounded as a shop
// price); ok is false when the currency has no rate.
func (c Currencies) Convert(cents int, cur string) (int, bool) {
	if cur == c.Base || cents == 0 {
		return cents, true
	}
	r := c.FX[cur]
	if r <= 0 {
		return 0, false
	}
	return RoundPrice(int(math.Round(float64(cents)*r)), c.Round), true
}

// ConvertExact converts without rounding to a shop price (extras, minimums).
func (c Currencies) ConvertExact(cents int, cur string) (int, bool) {
	if cur == c.Base || cents == 0 {
		return cents, true
	}
	r := c.FX[cur]
	if r <= 0 {
		return 0, false
	}
	return int(math.Round(float64(cents) * r)), true
}

// ToBase turns an amount of cur into the base currency; ok is false when
// the currency has no rate.
func (c Currencies) ToBase(cents int, cur string) (int, bool) {
	if cur == c.Base || cents == 0 {
		return cents, true
	}
	r := c.FX[cur]
	if r <= 0 {
		return 0, false
	}
	return int(math.Round(float64(cents) / r)), true
}

// Price is what base (the price in the base currency) costs in cur: the
// price set for that currency, else the converted one. ok is false when the
// plan cannot be sold in cur.
func (c Currencies) Price(base int, prices map[string]int, cur string) (int, bool) {
	if cur == c.Base {
		return base, true
	}
	if p := prices[cur]; p > 0 {
		return p, true
	}
	return c.Convert(base, cur)
}

// StorefrontPrice is the price of a line package for its own term in a
// storefront, in the storefront's currency:
//
//   - the operator's storefronts: the panel's price in that currency, changed
//     by the storefront's percentage (and rounded again);
//   - a reseller's: the panel's price, never below the operator's minimum.
//
// A price the storefront sets itself for a period: PeriodPrice. ok is false
// when the panel has no price for the package (no price, no rate).
func StorefrontPrice(f *Storefront, p *Package, c Currencies) (cents int, ok bool) {
	cur := c.Of(f)
	price, ok := c.Price(p.PriceCents, p.Prices, cur)
	if !ok || price < 0 {
		price = 0
	}
	if f == nil || f.OwnerID == nil {
		if price > 0 && f != nil && f.PriceAdjustPct != 0 {
			price = RoundPrice(int(math.Round(float64(price)*(100+float64(f.PriceAdjustPct))/100)), c.Round)
		}
		return price, price > 0
	}
	if price <= 0 {
		return 0, false
	}
	if min := MinPrice(p, c, cur); price < min {
		price = min
	}
	return price, true
}

// StorefrontRestreamPrice is the monthly price of a restream package in an
// operator storefront (resellers do not sell restream lines).
func StorefrontRestreamPrice(f *Storefront, p *RestreamPackage, c Currencies) (int, bool) {
	cur := c.Of(f)
	price, ok := c.Price(p.PriceCents, p.Prices, cur)
	if !ok || price <= 0 {
		return 0, false
	}
	if f != nil && f.PriceAdjustPct != 0 {
		price = RoundPrice(int(math.Round(float64(price)*(100+float64(f.PriceAdjustPct))/100)), c.Round)
	}
	return price, price > 0
}

// MinPrice is the lowest price a reseller may ask for a package in cur
// (0 = no minimum): the one set for that currency, else the base currency's
// converted.
func MinPrice(p *Package, c Currencies, cur string) int {
	if m := p.MinPrices[cur]; m > 0 {
		return m
	}
	if m := p.MinPrices[c.Base]; m > 0 && cur != c.Base {
		if v, ok := c.ConvertExact(m, cur); ok {
			return v
		}
	}
	return 0
}

// StorefrontAmount converts another amount of the base currency (extra
// connections, a crossed-out price) for a storefront, with its percentage
// on the operator's storefronts.
func StorefrontAmount(f *Storefront, cents int, c Currencies) int {
	if cents == 0 {
		return 0
	}
	cur := c.Of(f)
	v, ok := c.Convert(cents, cur)
	if !ok {
		return 0
	}
	if f != nil && f.OwnerID == nil && f.PriceAdjustPct != 0 {
		v = RoundPrice(int(math.Round(float64(v)*(100+float64(f.PriceAdjustPct))/100)), c.Round)
	}
	return v
}

// Sells reports whether the storefront offers the line package (an empty
// list = every package of the shop).
func (f *Storefront) Sells(packageID int) bool {
	return len(f.PackageIDs) == 0 || hasInt(f.PackageIDs, packageID)
}

// SellsRestream is Sells for restream packages (the operator's storefronts only).
func (f *Storefront) SellsRestream(packageID int) bool {
	return f.OwnerID == nil && (len(f.RestreamPackageIDs) == 0 || hasInt(f.RestreamPackageIDs, packageID))
}

// ShowsCategory reports whether a shop category is shown in the storefront.
func (f *Storefront) ShowsCategory(id int) bool {
	return len(f.CategoryIDs) == 0 || hasInt(f.CategoryIDs, id)
}

func hasInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
