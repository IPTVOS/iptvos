package main

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

// marketPrices are today's prices of the sources, to compare them. They never
// price an invoice: Bitcart does that with the rules of the store.
type marketPrices struct {
	mu   sync.Mutex
	at   time.Time
	rows map[string]map[string]string // source: pair: price
}

// Kraken answers with its own names.
var krakenPairs = map[string]string{"BTC_EUR": "XXBTZEUR", "BTC_USD": "XXBTZUSD", "LTC_EUR": "XLTCZEUR", "LTC_USD": "XLTCZUSD"}

func (s *server) marketRates(ctx context.Context) map[string]map[string]string {
	m := &s.market
	m.mu.Lock()
	defer m.mu.Unlock()
	// Also after a failure: checkout asks the same sources for its own prices.
	if m.rows != nil && s.now().Sub(m.at) < time.Minute {
		return m.rows
	}
	// The answer serves the other stores too, also when this owner leaves.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2500*time.Millisecond)
	defer cancel()
	rows := map[string]map[string]string{"coingecko": {}, "kraken": {}, "coinbase": {}}
	var mu sync.Mutex
	set := func(source, pair, raw string) {
		if positive(raw) != nil {
			mu.Lock()
			rows[source][pair] = raw
			mu.Unlock()
		}
	}
	var wg sync.WaitGroup
	wg.Add(2 + len(krakenPairs))
	go func() {
		defer wg.Done()
		var v map[string]map[string]json.Number
		if s.price(ctx, s.priceHosts[0]+"/api/v3/simple/price?ids=bitcoin,litecoin&vs_currencies=eur,usd", &v) {
			for pair, at := range map[string][2]string{"BTC_EUR": {"bitcoin", "eur"}, "BTC_USD": {"bitcoin", "usd"}, "LTC_EUR": {"litecoin", "eur"}, "LTC_USD": {"litecoin", "usd"}} {
				set("coingecko", pair, v[at[0]][at[1]].String())
			}
		}
	}()
	go func() {
		defer wg.Done()
		var v struct {
			Result map[string]struct {
				C []string `json:"c"` // price and size of the last trade
			}
		}
		if s.price(ctx, s.priceHosts[2]+"/0/public/Ticker?pair=XBTEUR,XBTUSD,LTCEUR,LTCUSD", &v) {
			for pair, name := range krakenPairs {
				if c := v.Result[name].C; len(c) > 0 {
					set("kraken", pair, c[0])
				}
			}
		}
	}()
	for pair := range krakenPairs {
		go func() {
			defer wg.Done()
			var v struct {
				Data struct{ Amount, Base, Currency string }
			}
			if s.price(ctx, s.priceHosts[1]+"/v2/prices/"+pair[:3]+"-"+pair[4:]+"/spot", &v) && v.Data.Base == pair[:3] && v.Data.Currency == pair[4:] {
				set("coinbase", pair, v.Data.Amount)
			}
		}()
	}
	wg.Wait()
	m.rows, m.at = rows, s.now()
	return rows
}
