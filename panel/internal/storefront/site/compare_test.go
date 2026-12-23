package site

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// termSource sells three plans per term in two terms.
type termSource struct{ fakeSource }

func (termSource) plans(context.Context, *store.Storefront, string) []planGroup {
	return []planGroup{{Slug: "plans", Plans: []plan{
		{ID: 1, Name: "Solo month", Days: 30, Connections: 1, Cents: 1000, Features: []string{"Web player"}},
		{ID: 2, Name: "Duo month", Days: 30, Connections: 2, Cents: 1500, Features: []string{"Web player", "Recordings"}},
		{ID: 3, Name: "Solo year", Days: 365, Connections: 1, Cents: 9000, Featured: true, Features: []string{"Web player"}},
		{ID: 4, Name: "Duo year", Days: 365, Connections: 2, Cents: 13200, FirstOnly: true, Features: []string{"Recordings"}},
	}}}
}

func comparePage(t *testing.T, c storefront.Compare) store.StorefrontPage {
	t.Helper()
	raw, _ := json.Marshal(c)
	secs, err := storefront.Clean([]store.SFSection{{Type: "compare", ID: "compare-1", Data: raw}})
	if err != nil {
		t.Fatal(err)
	}
	return store.StorefrontPage{Path: "pricing", Kind: "pricing", Enabled: true, Sections: secs, UpdatedAt: testDay}
}

// The comparison sets the plans of one term side by side, every cell from
// the packages, the featured plan's term first.
func TestCompareSection(t *testing.T) {
	pg := comparePage(t, storefront.Compare{Title: storefront.L{"en": "Side by side"}})
	s := testService(t, &termSource{fakeSource{pg: []store.StorefrontPage{pg}}})
	for _, theme := range storefront.Themes() {
		out, err := s.Render(context.Background(), testFront(theme.ID), &pg, "en", Options{Pages: []store.StorefrontPage{pg}})
		if err != nil {
			t.Fatal(err)
		}
		html := string(out)
		checkHTML(t, theme.ID, html)
		for _, want := range []string{
			`<table class="sf-cmp-table">`, `<th scope="col"><span class="sf-cmp-plan">Solo month</span>`,
			`<th scope="row">Devices at the same time</th>`, `<th scope="row">Recordings</th>`, `<th scope="row">For a first order only</th>`,
			`<label for="compare-1-plans-m1">1 month</label>`, `<label for="compare-1-plans-m12">12 months</label>`,
			`id="compare-1-plans-m12" checked>`, // the featured plan's term is open
			"<td>€132</td>", "<td>€11</td>",     // a price, its monthly figure
			`<span class="sf-vh">Included</span>`, `<span class="sf-vh">Not included</span>`,
			`href="/shop/checkout?plan=line:4"`,
		} {
			if !strings.Contains(html, want) {
				t.Errorf("%s: %q is missing", theme.ID, want)
			}
		}
		if strings.Contains(html, `id="compare-1-plans-m1" checked`) {
			t.Errorf("%s: two tabs open", theme.ID)
		}
		// a comparison adds no second set of product data
		if n := strings.Count(html, `"@type":"Product"`); n != 0 {
			t.Errorf("%s: %d products from a comparison", theme.ID, n)
		}
	}

	// rows picked: only those, in that order; the monthly figure of a
	// one-month plan is not a row of its own
	pg = comparePage(t, storefront.Compare{Rows: []string{"connections", "price"}})
	out, err := s.Render(context.Background(), testFront("clean"), &pg, "en", Options{Pages: []store.StorefrontPage{pg}})
	if err != nil {
		t.Fatal(err)
	}
	html := string(out)
	i, j := strings.Index(html, ">Devices at the same time<"), strings.Index(html, ">Price<")
	if i < 0 || j < 0 || i > j || strings.Contains(html, ">Recordings<") || strings.Contains(html, ">Per month<") {
		t.Errorf("rows picked are not kept: devices at %d, price at %d", i, j)
	}
}

// A shop without plans has no comparison on its live pages.
func TestCompareEmpty(t *testing.T) {
	pg := comparePage(t, storefront.Compare{})
	s := testService(t, &fakeSource{pg: []store.StorefrontPage{pg}, empty: true})
	out, err := s.Render(context.Background(), testFront("clean"), &pg, "en", Options{Pages: []store.StorefrontPage{pg}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), `id="compare-1"`) {
		t.Error("an empty comparison is drawn")
	}
}

func pricingPage(t *testing.T, p storefront.Pricing) store.StorefrontPage {
	t.Helper()
	raw, _ := json.Marshal(p)
	secs, err := storefront.Clean([]store.SFSection{{Type: "pricing", ID: "pricing-1", Data: raw}})
	if err != nil {
		t.Fatal(err)
	}
	return store.StorefrontPage{Path: "pricing", Kind: "pricing", Enabled: true, Sections: secs, UpdatedAt: testDay}
}

// With by_term the clarity theme shows a tab per term, the featured plan's
// term open; every plan is still on the page once. The other themes keep
// their list.
func TestPricingByTerm(t *testing.T) {
	render := func(theme string, p storefront.Pricing) string {
		t.Helper()
		pg := pricingPage(t, p)
		s := testService(t, &termSource{fakeSource{pg: []store.StorefrontPage{pg}}})
		out, err := s.Render(context.Background(), testFront(theme), &pg, "en", Options{Pages: []store.StorefrontPage{pg}})
		if err != nil {
			t.Fatal(err)
		}
		checkHTML(t, theme, string(out))
		return string(out)
	}
	html := render("clarity", storefront.Pricing{ByTerm: true})
	for _, want := range []string{
		`<div class="sf-tabs cy-terms">`,
		`<label for="pricing-1-plans-m1">1 month</label>`, `<label for="pricing-1-plans-m12">12 months</label>`,
		`id="pricing-1-plans-m12" checked>`,
		`<div class="sf-tab-panel" data-term="m1">`, `<div class="sf-tab-panel" data-term="m12">`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("%q is missing", want)
		}
	}
	if strings.Contains(html, `id="pricing-1-plans-m1" checked`) {
		t.Error("two tabs open")
	}
	if n := strings.Count(html, `data-track="package"`); n != 4 {
		t.Errorf("%d plan buttons, want 4", n)
	}
	// the plan the section puts forward opens its term
	html = render("clarity", storefront.Pricing{ByTerm: true, HighlightPackageID: 2})
	if !strings.Contains(html, `id="pricing-1-plans-m1" checked>`) || strings.Contains(html, `id="pricing-1-plans-m12" checked`) {
		t.Error("the highlighted plan's term is not the open tab")
	}
	// one term only: no tabs
	html = render("clarity", storefront.Pricing{ByTerm: true, Max: 2})
	if strings.Contains(html, "sf-tabs") {
		t.Error("tabs for a single term")
	}
	if html = render("clarity", storefront.Pricing{}); strings.Contains(html, "sf-tabs") {
		t.Error("tabs without by_term")
	}
	for _, theme := range storefront.Themes() {
		if theme.ID == "clarity" {
			continue
		}
		html := render(theme.ID, storefront.Pricing{ByTerm: true})
		if strings.Contains(html, "sf-tabs") || strings.Count(html, `data-track="package"`) != 4 {
			t.Errorf("%s: the plans are not listed as before", theme.ID)
		}
	}
}
