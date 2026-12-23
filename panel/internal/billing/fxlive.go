package billing

import (
	"context"
	"errors"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/fxrates"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Live exchange rates (#177). A further currency is Manual (the rate the
// operator typed) or Live: once a day the panel reads the rate from a
// public source (fxrates: Frankfurter, else exchange-api) and uses it with
// the currency's markup. Nothing is fetched while no currency is live. A
// failed fetch keeps the last rate and warns; a rate that moved more than
// the set percentage since the last one is held until the operator
// confirms it. Converted prices are rounded as before.
//
//	POST /api/admin/billing/currencies/refresh   admin: fetch now
//	POST /api/admin/billing/currencies/confirm   admin: {currency} take its held rate

const (
	fxEvery = 24 * time.Hour // a fetch per day
	fxRetry = 6 * time.Hour  // after a failed one
	// a markup and the hold limit are percentages within these
	fxMarkupMin, fxMarkupMax = -50.0, 100.0
	fxMoveMin, fxMoveMax     = 0.5, 50.0
)

// RatesSource fetches rates; *fxrates.Client in production.
type RatesSource interface {
	Fetch(ctx context.Context, base string, want []string) (map[string]fxrates.Rate, error)
}

// SetRatesSource replaces the public sources (tests).
func (s *Service) SetRatesSource(r RatesSource) { s.rates = r }

func (s *Service) registerFXLive(mux *http.ServeMux, protect func(role string, h http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("POST /api/admin/billing/currencies/refresh", protect("admin", func(w http.ResponseWriter, r *http.Request) {
		if _, err := s.RefreshRates(r.Context(), true); err != nil && !errors.Is(err, errNoLive) {
			// the failure is in the setup's state (error), shown on the card
			s.log.Warn("log.fx_failed", "error", err.Error())
		}
		s.getCurrencies(w, r)
	}))
	mux.HandleFunc("POST /api/admin/billing/currencies/confirm", protect("admin", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Currency string `json:"currency"`
		}
		if err := decode(w, r, &in); err != nil {
			s.bad(w, r, err.Error())
			return
		}
		if err := s.ConfirmRate(r.Context(), strings.ToUpper(strings.TrimSpace(in.Currency))); err != nil {
			s.bad(w, r, err.Error())
			return
		}
		s.getCurrencies(w, r)
	}))
}

var errNoLive = errors.New("no currency takes live rates")

// ratesDue: a live currency exists and the last fetch is a day old (six
// hours after a failed one).
func ratesDue(l store.FXLive, now time.Time) bool {
	if !l.AnyLive() {
		return false
	}
	if l.CheckedAt == nil {
		return true
	}
	every := fxEvery
	if l.Error != "" {
		every = fxRetry
	}
	return now.Sub(*l.CheckedAt) >= every
}

// RefreshRates fetches the rates of the live currencies (force: even when
// the last fetch is recent) and stores them; see applyRates.
func (s *Service) RefreshRates(ctx context.Context, force bool) (store.FXLive, error) {
	cfg, err := s.st.BillingConfig(ctx)
	if err != nil {
		return store.FXLive{}, err
	}
	live := cfg.FXLive
	if !live.AnyLive() {
		return live, errNoLive
	}
	now := time.Now()
	if !force && !ratesDue(live, now) {
		return live, nil
	}
	var want []string
	for c, v := range live.Currencies {
		if v.Live && c != cfg.Currencies().Base {
			want = append(want, c)
		}
	}
	sort.Strings(want)
	src := s.rates
	if src == nil {
		src = fxrates.New()
	}
	fctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	got, ferr := src.Fetch(fctx, cfg.Currencies().Base, want)
	cancel()
	fx, held := applyRates(&live, cfg.FX, got, ferr, now)
	if err := s.st.SaveFXLive(ctx, live, fx); err != nil {
		return live, err
	}
	if s.fronts != nil {
		s.fronts.Invalidate()
	}
	if s.notify != nil {
		day := now.Format("2006-01-02")
		if live.Error != "" {
			s.notify.Notify(notify.Event{Type: notify.TypeBilling, Level: notify.LevelWarning, Key: "notify.fx_failed", Link: "/storefronts?tab=setup",
				Args: map[string]string{"error": live.Error}, Dedupe: "fx_failed:" + day, Window: 23 * time.Hour})
		}
		if len(held) > 0 {
			s.notify.Notify(notify.Event{Type: notify.TypeBilling, Level: notify.LevelWarning, Key: "notify.fx_held", Link: "/storefronts?tab=setup",
				Args: map[string]string{"currencies": strings.Join(held, ", "), "pct": trimPct(live.MaxMove())}, Dedupe: "fx_held:" + day, Window: 23 * time.Hour})
		}
	}
	if ferr != nil {
		return live, ferr
	}
	return live, nil
}

// applyRates takes a fetch into the live setup: a rate within the hold
// limit (or a currency's first rate) is used with its markup, one that
// moved further is held, a currency without a rate keeps its last one and
// is marked failed. It returns the rates in use and the held currencies.
func applyRates(live *store.FXLive, current map[string]float64, got map[string]fxrates.Rate, ferr error, now time.Time) (map[string]float64, []string) {
	fx := map[string]float64{}
	for k, v := range current {
		fx[k] = v
	}
	live.CheckedAt = &now
	live.Error = ""
	if ferr != nil {
		live.Error = clipErr(ferr.Error())
	}
	var held []string
	for c, v := range live.Currencies {
		if !v.Live {
			continue
		}
		r, ok := got[c]
		if !ok {
			v.Failed = true
			live.Currencies[c] = v
			continue
		}
		v.Failed = false
		if move := fxrates.Move(v.Rate, r.Value); v.Rate > 0 && move > live.MaxMove() {
			v.Held = &store.FXHeld{Rate: r.Value, Date: r.Date, Source: r.Source, MovePct: math.Round(move*10) / 10}
			held = append(held, c)
		} else {
			v.Rate, v.Date, v.Source, v.Held = r.Value, r.Date, r.Source, nil
			fx[c] = fxrates.WithMarkup(r.Value, v.MarkupPct)
		}
		live.Currencies[c] = v
	}
	sort.Strings(held)
	return fx, held
}

// ConfirmRate takes a currency's held rate into use.
func (s *Service) ConfirmRate(ctx context.Context, cur string) error {
	cfg, err := s.st.BillingConfig(ctx)
	if err != nil {
		return err
	}
	live := cfg.FXLive
	v, ok := live.Currencies[cur]
	if !ok || v.Held == nil {
		return errors.New("no held rate for " + cur)
	}
	v.Rate, v.Date, v.Source, v.Held = v.Held.Rate, v.Held.Date, v.Held.Source, nil
	live.Currencies[cur] = v
	fx := map[string]float64{}
	for k, x := range cfg.FX {
		fx[k] = x
	}
	if v.Live {
		fx[cur] = fxrates.WithMarkup(v.Rate, v.MarkupPct)
	}
	if err := s.st.SaveFXLive(ctx, live, fx); err != nil {
		return err
	}
	if s.fronts != nil {
		s.fronts.Invalidate()
	}
	return nil
}

// fxLiveInput is a currency's live setting as the form sends it.
type fxLiveInput struct {
	Live      bool    `json:"live"`
	MarkupPct float64 `json:"markup_pct"`
}

// mergeLive takes the form's live settings into the stored setup. A live
// currency with a rate uses that rate with its markup (the typed one is
// ignored); without one yet it keeps the typed rate until the first fetch.
// needFetch: a live currency has no rate yet.
func mergeLive(old store.FXLive, in map[string]fxLiveInput, maxMove *float64, fx map[string]float64, base string) (live store.FXLive, needFetch bool, msg string) {
	live = store.FXLive{MaxMovePct: old.MaxMovePct, Currencies: map[string]store.FXLiveCur{}, CheckedAt: old.CheckedAt, Error: old.Error}
	if maxMove != nil {
		if *maxMove != 0 && (*maxMove < fxMoveMin || *maxMove > fxMoveMax) {
			return live, false, "max_move_pct must be 0.5-50"
		}
		live.MaxMovePct = *maxMove
	}
	for c, v := range old.Currencies {
		live.Currencies[c] = v
	}
	if in == nil {
		in = map[string]fxLiveInput{}
		for c, v := range old.Currencies {
			in[c] = fxLiveInput{Live: v.Live, MarkupPct: v.MarkupPct}
		}
	}
	for c, x := range in {
		c = strings.ToUpper(strings.TrimSpace(c))
		if c == base {
			continue
		}
		if !knownCurrency(c) {
			return live, false, "unknown currency " + c
		}
		if math.IsNaN(x.MarkupPct) || x.MarkupPct < fxMarkupMin || x.MarkupPct > fxMarkupMax {
			return live, false, "the markup of " + c + " must be -50 to 100 %"
		}
		v := live.Currencies[c]
		v.Live, v.MarkupPct = x.Live, math.Round(x.MarkupPct*100)/100
		if !v.Live {
			v.Held, v.Failed = nil, false
		}
		live.Currencies[c] = v
		if v.Live {
			if v.Rate > 0 {
				fx[c] = fxrates.WithMarkup(v.Rate, v.MarkupPct)
			} else {
				needFetch = true
			}
		}
	}
	for c, v := range live.Currencies {
		if !v.Live && v.MarkupPct == 0 && v.Rate == 0 {
			delete(live.Currencies, c) // nothing worth keeping
		}
	}
	return live, needFetch, ""
}

func clipErr(s string) string {
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

func trimPct(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
