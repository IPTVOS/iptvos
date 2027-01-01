package billing

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// TestTrialsAtOnce: of several customers asking at the same moment from one
// address, one gets the free trial; a request that fails leaves the address free.
func TestTrialsAtOnce(t *testing.T) {
	e := newSales(t)
	trial := e.pkg("Test", 1, 1, 0, 0)
	e.exec(`UPDATE packages SET is_trial = true WHERE id = $1`, trial)
	f := externalFront()
	f.TrialPackageIDs = []int{trial}
	ctx := storefront.With(e.ctx, f)
	var cs []*store.Customer
	for i := range 6 {
		c, err := e.s.st.CreateCustomer(e.ctx, fmt.Sprintf("atonce%d@example.test", i), "", "x", "en", true, "")
		if err != nil {
			t.Fatal(err)
		}
		cs = append(cs, c)
	}
	e.exec(`UPDATE customers SET trial_at = now() WHERE id = $1`, cs[5].ID) // had one: refused, the address stays free
	if _, err := e.s.Trial(ctx, cs[5], "line", "", "198.51.100.77", 0); !errors.Is(err, ErrTrialUsed) {
		t.Fatalf("a second trial: %v", err)
	}
	var wg sync.WaitGroup
	for _, c := range cs[:5] {
		wg.Go(func() {
			if _, err := e.s.Trial(ctx, c, "line", "", "198.51.100.77", 0); err != nil && !errors.Is(err, ErrTrialUsed) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := e.num(`SELECT count(*) FROM users WHERE is_trial`); n != 1 {
		t.Errorf("%d trials from one address", n)
	}
	if n := e.num(`SELECT count(*) FROM customers WHERE email LIKE 'atonce%' AND trial_at IS NOT NULL`); n != 2 {
		t.Errorf("%d customers used their trial up", n)
	}
}
