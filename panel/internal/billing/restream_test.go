package billing

import "testing"

func TestRestreamPrice(t *testing.T) {
	tiers := map[string]int{"2": 5, "3": 10, "6": 15}
	for _, c := range []struct{ months, discount, price int }{
		{1, 0, 2000}, {2, 5, 3800}, {3, 10, 5400}, {4, 10, 7200}, {5, 10, 9000}, {6, 15, 10200},
	} {
		if d := RestreamDiscount(tiers, c.months); d != c.discount {
			t.Errorf("%d months: discount %d, want %d", c.months, d, c.discount)
		}
		if p := RestreamPrice(2000, c.months, tiers); p != c.price {
			t.Errorf("%d months: price %d, want %d", c.months, p, c.price)
		}
	}
	if p := RestreamPrice(999, 3, nil); p != 2997 {
		t.Errorf("no tiers: %d", p)
	}
}
