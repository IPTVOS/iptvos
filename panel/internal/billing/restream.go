package billing

import (
	"context"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Restream packages: a customer who relays channels to its own servers buys
// a restream line – limited by connections, paid per month for the periods
// the storefront sells (store.ShopPeriods, up to MaxRestreamMonths); a
// period's automatic price takes the package's discount tier (e.g. 2 months
// 5 %, 3 months 10 %, 6 months 15 %), the storefront may set its own.

// MaxRestreamMonths is the longest period paid ahead.
const MaxRestreamMonths = 24

// RestreamDiscount is the discount (percent) for a period: the highest tier
// at or below it.
func RestreamDiscount(tiers map[string]int, months int) int {
	return store.PeriodDiscount(tiers, months)
}

// RestreamPrice is the price of months of a package (cents, rounded).
func RestreamPrice(monthly, months int, tiers map[string]int) int {
	return store.DiscountedMonths(monthly, months, tiers)
}

// restreamPackage returns a restream package on sale.
func (s *Service) restreamPackage(ctx context.Context, id int) (*store.RestreamPackage, error) {
	pkg, err := s.st.RestreamPackageByID(ctx, id)
	if err != nil || !pkg.Enabled || !pkg.InShop {
		return nil, ErrNotOffered
	}
	return pkg, nil
}
