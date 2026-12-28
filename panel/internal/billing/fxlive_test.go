package billing

import (
	"errors"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/fxrates"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestRatesDue(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) *time.Time { x := now.Add(-d); return &x }
	manual := store.FXLive{Currencies: map[string]store.FXLiveCur{"USD": {Rate: 1.1}}}
	if ratesDue(manual, now) {
		t.Error("no live currency: never fetched")
	}
	live := store.FXLive{Currencies: map[string]store.FXLiveCur{"USD": {Live: true}}}
	if !ratesDue(live, now) {
		t.Error("never fetched: due")
	}
	live.CheckedAt = ago(5 * time.Hour)
	if ratesDue(live, now) {
		t.Error("fetched 5 h ago: not due")
	}
	live.Error = "down"
	live.CheckedAt = ago(7 * time.Hour)
	if !ratesDue(live, now) {
		t.Error("failed 7 h ago: due again")
	}
	live.Error = ""
	if ratesDue(live, now) {
		t.Error("fine 7 h ago: not due")
	}
	live.CheckedAt = ago(25 * time.Hour)
	if !ratesDue(live, now) {
		t.Error("a day old: due")
	}
	live.EveryHours, live.CheckedAt = 12, ago(13*time.Hour)
	if !ratesDue(live, now) {
		t.Error("every 12 h, read 13 h ago: due")
	}
	live.EveryHours = 24
	if ratesDue(live, now) {
		t.Error("every 24 h, read 13 h ago: not due")
	}
}

func TestApplyRates(t *testing.T) {
	now := time.Now()
	live := store.FXLive{MaxMovePct: 5, Currencies: map[string]store.FXLiveCur{
		"USD": {Live: true, MarkupPct: 2, Rate: 1.08, Date: "2026-12-17", Source: fxrates.Frankfurter},
		"TRY": {Live: true, Rate: 30},   // moves 20 %: held
		"GBP": {Live: true},             // first rate: taken whatever it is
		"CHF": {Live: true, Rate: 0.95}, // no rate today: kept, marked
		"CAD": {Rate: 1.5},              // manual: untouched
	}}
	cur := map[string]float64{"USD": 1.1, "TRY": 30, "CHF": 0.95, "CAD": 1.47}
	got := map[string]fxrates.Rate{
		"USD": {Value: 1.09, Date: "2026-12-18", Source: fxrates.Frankfurter},
		"TRY": {Value: 36, Date: "2026-12-18", Source: fxrates.Frankfurter},
		"GBP": {Value: 0.85, Date: "2026-12-18", Source: fxrates.Frankfurter},
		"CAD": {Value: 9, Date: "2026-12-18", Source: fxrates.Frankfurter},
	}
	fx, held := applyRates(&live, cur, got, &fxrates.MissingError{Currencies: []string{"CHF"}}, now)
	if fx["USD"] != fxrates.WithMarkup(1.09, 2) || live.Currencies["USD"].Rate != 1.09 || live.Currencies["USD"].Date != "2026-12-18" {
		t.Errorf("USD: %v %+v", fx["USD"], live.Currencies["USD"])
	}
	if fx["TRY"] != 30 || live.Currencies["TRY"].Held == nil || live.Currencies["TRY"].Held.Rate != 36 || live.Currencies["TRY"].Held.MovePct != 20 {
		t.Errorf("TRY should be held at 36 (+20 %%), 30 stays: %v %+v", fx["TRY"], live.Currencies["TRY"].Held)
	}
	if len(held) != 1 || held[0] != "TRY" {
		t.Errorf("held %v", held)
	}
	if fx["GBP"] != 0.85 {
		t.Errorf("GBP first rate: %v", fx["GBP"])
	}
	if fx["CHF"] != 0.95 || !live.Currencies["CHF"].Failed {
		t.Errorf("CHF keeps its rate and is marked: %v %+v", fx["CHF"], live.Currencies["CHF"])
	}
	if fx["CAD"] != 1.47 || live.Currencies["CAD"].Rate != 1.5 {
		t.Errorf("manual CAD changed: %v %+v", fx["CAD"], live.Currencies["CAD"])
	}
	if live.Error == "" || live.CheckedAt == nil {
		t.Errorf("state: %+v", live)
	}
	// the next day the move is smaller: taken, the hold is gone
	fx, held = applyRates(&live, fx, map[string]fxrates.Rate{"TRY": {Value: 31, Date: "2026-12-19", Source: fxrates.Frankfurter}}, nil, now)
	if fx["TRY"] != 31 || live.Currencies["TRY"].Held != nil || len(held) != 0 || live.Error != "" {
		t.Errorf("TRY next day: %v %+v %v %q", fx["TRY"], live.Currencies["TRY"], held, live.Error)
	}
	// every source down: everything kept
	before := fx["USD"]
	fx, _ = applyRates(&live, fx, nil, errors.New("HTTP 500"), now)
	if fx["USD"] != before || !live.Currencies["USD"].Failed || live.Error != "HTTP 500" {
		t.Errorf("all down: %v %+v %q", fx["USD"], live.Currencies["USD"], live.Error)
	}
}

func TestMergeLive(t *testing.T) {
	old := store.FXLive{Currencies: map[string]store.FXLiveCur{
		"USD": {Live: true, Rate: 1.1},
		"TRY": {Live: true, Rate: 35, Held: &store.FXHeld{Rate: 40}},
	}}
	fx := map[string]float64{"USD": 1.2, "TRY": 35, "GBP": 0.86}
	move := 3.0
	live, need, msg := mergeLive(old, map[string]fxLiveInput{"USD": {Live: true, MarkupPct: 5}, "TRY": {Live: false}, "GBP": {Live: true}}, &move, nil, fx, "EUR")
	if msg != "" {
		t.Fatal(msg)
	}
	if fx["USD"] != fxrates.WithMarkup(1.1, 5) {
		t.Errorf("a live currency uses its rate with the markup, not the typed one: %v", fx["USD"])
	}
	if fx["TRY"] != 35 || live.Currencies["TRY"].Held != nil {
		t.Errorf("TRY back to manual: typed rate, no hold: %v %+v", fx["TRY"], live.Currencies["TRY"])
	}
	if !need || fx["GBP"] != 0.86 {
		t.Errorf("GBP live without a rate: fetch, the typed rate until then (need %v, %v)", need, fx["GBP"])
	}
	if live.MaxMovePct != 3 {
		t.Errorf("max move %v", live.MaxMovePct)
	}
	for _, bad := range []map[string]fxLiveInput{{"XXX": {Live: true}}, {"USD": {MarkupPct: 300}}} {
		if _, _, msg := mergeLive(old, bad, nil, nil, map[string]float64{}, "EUR"); msg == "" {
			t.Errorf("%v accepted", bad)
		}
	}
	tooBig := 80.0
	if _, _, msg := mergeLive(old, nil, &tooBig, nil, map[string]float64{}, "EUR"); msg == "" {
		t.Error("max move 80 % accepted")
	}
	for h, ok := range map[int]bool{12: true, 24: true, 0: false, 1: false} {
		live, _, msg := mergeLive(old, nil, nil, &h, map[string]float64{}, "EUR")
		if (msg == "") != ok || ok && live.EveryHours != h {
			t.Errorf("every %d hours: %q %d", h, msg, live.EveryHours)
		}
	}
	// nil = the stored settings stay
	fx2 := map[string]float64{}
	live, _, _ = mergeLive(old, nil, nil, nil, fx2, "EUR")
	if !live.Currencies["USD"].Live || fx2["USD"] != 1.1 {
		t.Errorf("unchanged: %+v %v", live.Currencies["USD"], fx2)
	}
}

func TestRebase(t *testing.T) {
	old := store.FXLive{EveryHours: 12, MaxMovePct: 3, Error: "x", Currencies: map[string]store.FXLiveCur{
		"USD": {Live: true, Rate: 1.25, MarkupPct: 10},
		"TRY": {Live: true, Rate: 50, MarkupPct: 2, Held: &store.FXHeld{Rate: 60}},
	}}
	live, fx := rebase(old, map[string]float64{"USD": 1.375, "TRY": 51, "GBP": 0.85}, "EUR", "USD")
	if fx["EUR"] != 0.8 || fx["TRY"] != 40.8 || fx["GBP"] != 0.68 || len(fx) != 3 {
		t.Errorf("counted from USD at the market rate: %v", fx)
	}
	if !live.Currencies["EUR"].Live || live.Currencies["TRY"] != (store.FXLiveCur{Live: true, MarkupPct: 2}) || len(live.Currencies) != 2 {
		t.Errorf("the old main currency is live, held and old rates are gone: %+v", live.Currencies)
	}
	if live.EveryHours != 12 || live.MaxMovePct != 3 || live.CheckedAt != nil || live.Error != "" {
		t.Errorf("settings stay, the state is cleared: %+v", live)
	}
	if old.Currencies["TRY"].Held == nil {
		t.Error("the stored setup was changed")
	}
	live, fx = rebase(store.FXLive{}, map[string]float64{"GBP": 0.85}, "EUR", "TRY")
	if len(fx) != 0 || live.Currencies["EUR"].Live {
		t.Errorf("no rate between the two, and nothing automatic is switched on: %v %+v", fx, live)
	}
	live, fx = rebase(store.FXLive{}, map[string]float64{"EUR": 0.9}, "USDT", "EUR")
	if len(fx) != 0 || len(live.Currencies) != 0 {
		t.Errorf("an unknown old currency is not kept: %v %+v", fx, live)
	}
}
