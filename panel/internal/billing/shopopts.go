package billing

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The shop options (store.ShopOptions): read by the shop page, set under
// Shop & Payment → Shop.

func (s *Service) ShopOptions(ctx context.Context) store.ShopOptions {
	o, _ := s.st.ShopOptions(ctx)
	if o.Announcement.Until != nil && time.Now().After(*o.Announcement.Until) {
		o.Announcement.Enabled = false
	}
	return o
}

// ShopOptionsPublic: what the shop page gets, in the visitor's language.
func (s *Service) ShopOptionsPublic(ctx context.Context, lang string) map[string]any {
	o := s.ShopOptions(ctx)
	pick := func(m map[string]string) string {
		if v := m[lang]; v != "" {
			return v
		}
		return m["en"]
	}
	out := map[string]any{"hide_stats": o.HideStats, "hide_logos": o.HideLogos, "hide_how": o.HideHow, "hide_devices": o.HideDevices,
		"hide_payment": o.HidePayment, "hide_faq": o.HideFAQ, "hide_upsell": o.HideUpsell, "hide_coupon": o.HideCoupon,
		"no_mag": o.NoMAG, "no_app": o.NoApp && !o.NoMAG,
		"legal":        map[string]string{"terms_url": o.Legal.TermsURL, "privacy_url": o.Legal.PrivacyURL, "refund": pick(o.Legal.Refund)},
		"success_note": pick(o.SuccessNote)}
	if o.Announcement.Enabled && pick(o.Announcement.Text) != "" {
		out["announcement"] = map[string]string{"text": pick(o.Announcement.Text), "link": o.Announcement.Link, "tone": o.Announcement.Tone}
	}
	return out
}

func (s *Service) registerShopOptions(mux *http.ServeMux, guard *adminauth.Service) {
	staff := func(h http.HandlerFunc) http.HandlerFunc { return guard.Protect("viewer", h) }
	admin := func(h http.HandlerFunc) http.HandlerFunc { return guard.Protect("admin", h) }
	mux.HandleFunc("GET /api/admin/billing/shop-options", staff(func(w http.ResponseWriter, r *http.Request) {
		o, err := s.st.ShopOptions(r.Context())
		if err != nil {
			s.Fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, o)
	}))
	mux.HandleFunc("PUT /api/admin/billing/shop-options", admin(func(w http.ResponseWriter, r *http.Request) {
		var in store.ShopOptions
		if err := decode(w, r, &in); err != nil {
			s.bad(w, r, err.Error())
			return
		}
		in.Announcement.Link, in.Legal.TermsURL, in.Legal.PrivacyURL = strings.TrimSpace(in.Announcement.Link), strings.TrimSpace(in.Legal.TermsURL), strings.TrimSpace(in.Legal.PrivacyURL)
		for _, u := range []string{in.Announcement.Link, in.Legal.TermsURL, in.Legal.PrivacyURL} {
			if u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "/") {
				s.bad(w, r, "links start with https:// (or /)")
				return
			}
		}
		if in.Announcement.Tone == "" {
			in.Announcement.Tone = "primary"
		}
		if in.Recovery.Hours < 1 {
			in.Recovery.Hours = 6
		}
		if in.Recovery.Hours > 48 {
			in.Recovery.Hours = 48
		}
		in.Recovery.Coupon = NormCode(in.Recovery.Coupon)
		if in.NoApp && in.NoMAG {
			s.bad(w, r, "at least one device kind stays")
			return
		}
		if err := s.st.SaveShopOptions(r.Context(), in); err != nil {
			s.Fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, in)
	}))
}
