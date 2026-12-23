package site

import (
	"context"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// externalSource is a storefront that sells through another shop: two plans
// are ordered there, the trial too.
type externalSource struct{ fakeSource }

const (
	extCart  = "https://billing.example.com/cart.php?a=add&pid=12"
	extTrial = "https://billing.example.com/cart.php?a=add&pid=30"
)

func (e *externalSource) offer(ctx context.Context, f *store.Storefront) offer {
	o := e.fakeSource.offer(ctx, f)
	o.Trial, o.TrialURL = false, extTrial
	return o
}

func (e *externalSource) plans(ctx context.Context, f *store.Storefront, lang string) []planGroup {
	gs := e.fakeSource.plans(ctx, f, lang)
	for gi := range gs {
		for i := range gs[gi].Plans {
			if p := &gs[gi].Plans[i]; p.ID <= 2 {
				p.OrderURL = extCart
			}
		}
	}
	return gs
}

// Plans ordered in another shop link to its cart and take the visit's tags
// along (data-pass, the script adds them); the others keep the checkout. The
// trial is asked for there as well.
func TestExternalShop(t *testing.T) {
	pricing := pricingPage(t, storefront.Pricing{})
	cart := `href="https://billing.example.com/cart.php?a=add&amp;pid=12"`
	for _, theme := range storefront.Themes() {
		f := testFront(theme.ID)
		s := testService(t, &externalSource{fakeSource{pg: []store.StorefrontPage{pricing}}})
		out, err := s.Render(context.Background(), f, &pricing, "en", Options{Pages: []store.StorefrontPage{pricing}})
		if err != nil {
			t.Fatal(err)
		}
		html := string(out)
		checkHTML(t, theme.ID, html)
		for _, want := range []string{cart, `data-item="One month" data-pass`, `data-item="Half a year" data-pass`,
			`href="/shop/checkout?plan=line:3"`, `href="https://billing.example.com/cart.php?a=add&amp;pid=30" data-track="trial"`} {
			if !strings.Contains(html, want) {
				t.Errorf("%s: %q is missing", theme.ID, want)
			}
		}
		for _, bad := range []string{`plan=line:1"`, `plan=line:2"`, `data-item="A year" data-pass`, trialPath} {
			if strings.Contains(html, bad) {
				t.Errorf("%s: %q should not be there", theme.ID, bad)
			}
		}
	}
}
