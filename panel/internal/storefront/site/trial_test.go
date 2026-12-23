package site

import (
	"context"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// The trial card is a storefront option: on every page while a trial is
// offered, hidden until the script opens it, never a modal; not on the
// pricing page nor without a trial.
func TestTrialPopup(t *testing.T) {
	home := allSections(t)
	pricing := pricingPage(t, storefront.Pricing{})
	pages := []store.StorefrontPage{home, pricing}
	render := func(f *store.Storefront, src source, pg store.StorefrontPage) string {
		t.Helper()
		s := testService(t, src)
		out, err := s.Render(context.Background(), f, &pg, "en", Options{Pages: pages})
		if err != nil {
			t.Fatal(err)
		}
		checkHTML(t, f.ThemeID, string(out))
		return string(out)
	}
	on := func(theme string) *store.Storefront {
		f := testFront(theme)
		f.Options.TrialPopup.On, f.Options.TrialPopup.Delay = true, 40
		return f
	}
	for _, theme := range storefront.Themes() {
		html := render(on(theme.ID), &fakeSource{pg: pages}, home)
		for _, want := range []string{
			`<aside class="sf-pop" id="sf-pop" role="dialog" aria-modal="false" aria-labelledby="sf-pop-t" data-delay="40" hidden>`,
			`<h2 id="sf-pop-t">Try it before you choose</h2>`, "Runs for 24 hours", "No payment details needed", "One trial per customer account",
			`href="/shop?trial=1#trial" data-track="trial" rel="nofollow">Start the free trial</a>`,
			`<button type="button" class="sf-btn sf-btn--ghost sf-btn--sm" data-pop-close>Not now</button>`,
		} {
			if !strings.Contains(html, want) {
				t.Errorf("%s: %q is missing", theme.ID, want)
			}
		}
		if strings.Contains(render(on(theme.ID), &fakeSource{pg: pages}, pricing), `id="sf-pop"`) {
			t.Errorf("%s: the card is on the pricing page", theme.ID)
		}
	}

	if strings.Contains(render(testFront("clean"), &fakeSource{pg: pages}, home), `id="sf-pop"`) {
		t.Error("the card is shown while switched off")
	}
	if strings.Contains(render(on("clean"), &fakeSource{pg: pages, empty: true}, home), `id="sf-pop"`) {
		t.Error("the card is shown without a trial")
	}

	// the owner's own words; the trials differ in length: no hours
	f := on("clean")
	f.Options.TrialPopup.Title = map[string]string{"en": "A day on the house"}
	f.Options.TrialPopup.Delay = 0
	html := render(f, &hoursSource{fakeSource{}, 0}, home)
	if !strings.Contains(html, `<h2 id="sf-pop-t">A day on the house</h2>`) || strings.Contains(html, "Runs for") || !strings.Contains(html, `data-delay="25"`) {
		t.Error("the owner's title, no hours line or the default delay is not kept")
	}
	if html = render(on("clean"), &hoursSource{fakeSource{}, 72}, home); !strings.Contains(html, "Runs for 3 days") {
		t.Error("a trial of whole days is not said in days")
	}
}

// hoursSource offers trials of the given length (0 = trials of different lengths).
type hoursSource struct {
	fakeSource
	hours int
}

func (h *hoursSource) offer(ctx context.Context, f *store.Storefront) offer {
	o := h.fakeSource.offer(ctx, f)
	o.TrialHours = h.hours
	return o
}
