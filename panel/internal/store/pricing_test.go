package store

import "testing"

func TestRoundPrice(t *testing.T) {
	for _, c := range []struct {
		cents int
		mode  string
		want  int
	}{
		{1237, "none", 1237},
		{1237, "00", 1200}, {1250, "00", 1300},
		{1237, "99", 1199}, {1250, "99", 1299}, {1299, "99", 1299}, {1200, "99", 1199},
		{1237, "90", 1190}, {1240, "90", 1290},
		{1210, "49_99", 1199}, {1237, "49_99", 1249}, {1280, "49_99", 1299},
		{89, "99", 89}, // under one unit: as converted
		{100, "99", 99},
		{1237, "", 1237}, {1237, "bogus", 1237},
	} {
		if got := RoundPrice(c.cents, c.mode); got != c.want {
			t.Errorf("RoundPrice(%d, %q) = %d, want %d", c.cents, c.mode, got, c.want)
		}
	}
}

func TestCurrencies(t *testing.T) {
	c := Currencies{Base: "EUR", FX: map[string]float64{"USD": 1.08, "TRY": 38.5}, Round: "99"}
	if !c.Has("EUR") || !c.Has("USD") || c.Has("GBP") {
		t.Fatal("Has")
	}
	if v, ok := c.Convert(1000, "EUR"); !ok || v != 1000 {
		t.Errorf("base stays: %d %v", v, ok)
	}
	if v, ok := c.Convert(1000, "USD"); !ok || v != 1099 { // 10.80 -> 10.99
		t.Errorf("USD: %d %v", v, ok)
	}
	if _, ok := c.Convert(1000, "GBP"); ok {
		t.Error("no rate: not sold")
	}
	if v, ok := c.Price(1000, map[string]int{"USD": 1200}, "USD"); !ok || v != 1200 {
		t.Errorf("the set price wins: %d", v)
	}
	if v, ok := c.ConvertExact(1000, "USD"); !ok || v != 1080 {
		t.Errorf("exact: %d", v)
	}
	op := &Storefront{Currency: "GBP"}
	if c.Of(op) != "EUR" {
		t.Error("an operator storefront without a rate sells in the base currency")
	}
	owner := int64(7)
	if c.Of(&Storefront{Currency: "GBP", OwnerID: &owner}) != "GBP" {
		t.Error("a reseller sets its own prices in any currency")
	}
}

func TestStorefrontPrice(t *testing.T) {
	c := Currencies{Base: "EUR", FX: map[string]float64{"USD": 1.1}, Round: "99"}
	pkg := &Package{ID: 3, PriceCents: 1000, Credits: 2, MinPrices: map[string]int{"EUR": 800}, Prices: map[string]int{}}

	if v, ok := StorefrontPrice(nil, pkg, c); !ok || v != 1000 {
		t.Errorf("no storefront: %d %v", v, ok)
	}
	// the operator's: currency and percentage
	if v, ok := StorefrontPrice(&Storefront{Currency: "USD"}, pkg, c); !ok || v != 1099 {
		t.Errorf("USD: %d %v", v, ok)
	}
	if v, ok := StorefrontPrice(&Storefront{Currency: "EUR", PriceAdjustPct: 20}, pkg, c); !ok || v != 1199 {
		t.Errorf("+20%%: %d %v", v, ok)
	}
	if _, ok := StorefrontPrice(&Storefront{Currency: "EUR"}, &Package{ID: 4}, c); ok {
		t.Error("a package without a price is not sold by the operator")
	}
	// a reseller's: the panel's price, never below the minimum; its own
	// prices are per period (PeriodPrice)
	owner := int64(7)
	res := &Storefront{Currency: "EUR", OwnerID: &owner}
	if v, ok := StorefrontPrice(res, pkg, c); !ok || v != 1000 {
		t.Errorf("reseller: the panel's price: %d %v", v, ok)
	}
	if _, ok := StorefrontPrice(res, &Package{ID: 9, Credits: 1}, c); ok {
		t.Error("no price at all: not sold")
	}
}

func TestPeriodPrice(t *testing.T) {
	c := Currencies{Base: "EUR", FX: map[string]float64{"USD": 1.1}, Round: "99"}
	month := &Package{ID: 3, DurationDays: 30, PriceCents: 1000, Credits: 2, MinPrices: map[string]int{"EUR": 800}, Prices: map[string]int{}}
	op := &Storefront{Currency: "EUR"}
	if got := op.LinePeriods(month); len(got) != 1 || got[0] != 1 {
		t.Errorf("default periods: %v (the package's own term)", got)
	}
	// automatic: the term's price scaled, rounded as a shop price
	if v, auto, ok := PeriodPrice(op, month, 3, c); !ok || v != 2999 || auto != 2999 {
		t.Errorf("3 months: %d %d %v", v, auto, ok)
	}
	if v, _, _ := PeriodPrice(op, month, 1, c); v != 1000 {
		t.Errorf("own term: %d", v)
	}
	// the storefront's own price for a period, and for the term (the base of the others)
	op.Periods.Line = SFPeriods{"3": {"12": {"EUR": 9900}, "1": {"EUR": 1200}}}
	if v, auto, _ := PeriodPrice(op, month, 12, c); v != 9900 || auto != 14399 {
		t.Errorf("12 months own price: %d (auto %d)", v, auto)
	}
	if v, _, _ := PeriodPrice(op, month, 2, c); v != 2399 {
		t.Errorf("2 months from the own term price 12.00: %d", v)
	}
	if got := op.LinePeriods(month); len(got) != 2 || got[0] != 1 || got[1] != 12 {
		t.Errorf("picked periods: %v", got)
	}
	// a year package sold per month: scaled down
	year := &Package{ID: 5, DurationDays: 365, PriceCents: 12000, Prices: map[string]int{}}
	if v, _, _ := PeriodPrice(&Storefront{Currency: "EUR"}, year, 1, c); v != 999 {
		t.Errorf("1 month of a year package: %d", v)
	}
	// a term that is not whole months is sold for itself only
	week := &Package{ID: 6, DurationDays: 7, PriceCents: 300}
	if !LinePeriodOK(0, 0) || LinePeriodOK(0, 1) || !LinePeriodOK(1, 24) || LinePeriodOK(1, 13) || !LinePeriodOK(18, 18) {
		t.Error("LinePeriodOK")
	}
	if got := (&Storefront{Periods: SFOfferPeriods{Line: SFPeriods{"6": {"3": {}}}}}).LinePeriods(week); len(got) != 1 || got[0] != 0 {
		t.Errorf("a week package in months: %v", got)
	}
	// a reseller: never below the operator's minimum for the period
	owner := int64(7)
	res := &Storefront{Currency: "EUR", OwnerID: &owner, Periods: SFOfferPeriods{Line: SFPeriods{"3": {"1": {"EUR": 500}, "3": {"EUR": 2000}}}}}
	if v, _, _ := PeriodPrice(res, month, 1, c); v != 800 {
		t.Errorf("reseller under the minimum: %d", v)
	}
	if v, _, _ := PeriodPrice(res, month, 3, c); v != 2400 {
		t.Errorf("reseller 3 months under 3 × minimum: %d", v)
	}
	// a package the operator does not sell: the reseller's own price only
	unsold := &Package{ID: 9, DurationDays: 30, Credits: 1}
	if _, _, ok := PeriodPrice(res, unsold, 1, c); ok {
		t.Error("no price at all: not sold")
	}
	res.Periods.Line["9"] = map[string]map[string]int{"1": {"EUR": 700}}
	if v, _, ok := PeriodPrice(res, unsold, 1, c); !ok || v != 700 {
		t.Errorf("own price only: %d %v", v, ok)
	}
	// the minimum of the base currency holds in the others, converted
	res.Currency = "USD"
	res.Periods.Line["3"] = map[string]map[string]int{"1": {"USD": 100}}
	if v, _, _ := PeriodPrice(res, month, 1, c); v != 880 {
		t.Errorf("converted minimum: %d", v)
	}
}

func TestRestreamPeriods(t *testing.T) {
	c := Currencies{Base: "EUR", Round: "99"}
	p := &RestreamPackage{ID: 2, PriceCents: 1000, PeriodDiscounts: map[string]int{"3": 10, "12": 20}}
	f := &Storefront{Currency: "EUR"}
	if got := f.RestreamPeriods(p); len(got) != 6 {
		t.Errorf("default restream periods: %v", got)
	}
	if v, auto, _ := RestreamPeriodPrice(f, p, 6, c); v != 5400 || auto != 5400 {
		t.Errorf("6 months at the 3-month tier: %d %d", v, auto)
	}
	f.Periods.Restream = SFPeriods{"2": {"12": {"EUR": 9000}, "24": {}}}
	if got := f.RestreamPeriods(p); len(got) != 2 || got[1] != 24 {
		t.Errorf("picked: %v", got)
	}
	if v, auto, _ := RestreamPeriodPrice(f, p, 12, c); v != 9000 || auto != 9600 {
		t.Errorf("12 months own price: %d %d", v, auto)
	}
	if (&Storefront{}).RestreamPeriods(&RestreamPackage{TrialDays: 3}) != nil {
		t.Error("a paid trial has no periods")
	}
}

func TestExpandPeriods(t *testing.T) {
	list := ExpandPeriods([]Package{{ID: 1, DurationDays: 30, PriceCents: 1000, CompareCents: 1500, ExtraConnCents: 200, Credits: 1,
		Periods: []Period{{Months: 1, Days: 30, PriceCents: 1000}, {Months: 12, Days: 365, PriceCents: 9900}}}})
	if len(list) != 2 {
		t.Fatalf("%d plans", len(list))
	}
	y := list[1]
	if y.Months != 12 || y.PriceCents != 9900 || y.DurationDays != 365 || y.CompareCents != 18000 || y.ExtraConnCents != 2400 || y.Credits != 12 || y.Periods != nil {
		t.Errorf("12 months: %+v", y)
	}
	if list[0].DurationDays != 30 || list[0].CompareCents != 1500 {
		t.Errorf("1 month: %+v", list[0])
	}
}

func TestSells(t *testing.T) {
	f := &Storefront{}
	if !f.Sells(1) || !f.ShowsCategory(2) || !f.SellsRestream(3) {
		t.Error("an empty list sells everything")
	}
	f.PackageIDs, f.RestreamPackageIDs = []int{1}, []int{5}
	if !f.Sells(1) || f.Sells(2) || f.SellsRestream(3) || !f.SellsRestream(5) {
		t.Error("lists")
	}
	owner := int64(1)
	f.OwnerID = &owner
	if f.SellsRestream(5) {
		t.Error("resellers do not sell restream lines")
	}
}
