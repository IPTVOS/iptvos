package main

import (
	"math/big"
	"strconv"
	"time"
)

// Only aggregate rows already scoped to the user. Bound the data sent to
// browsers independently of order volume. Minute buckets let the browser
// group by calendar day in its own time zone without sending that zone.
type invoiceActivity struct {
	Paid        int           `json:"paid"`
	Waiting     int           `json:"waiting"`
	MissingDate int           `json:"missingDate"`
	Minutes     map[int64]int `json:"minutes"`
	// Paid orders of one store in the last 30 days, by coin and by the minute
	// in which they were created: the time of the payment is not on record for
	// every network.
	Received map[string]map[int64]coinTotal `json:"received,omitempty"`
}

type coinTotal struct {
	Count int   `json:"count"`
	Cents int64 `json:"cents"`
}

func cents(amount string) int64 {
	v, ok := new(big.Rat).SetString(amount)
	if !ok || v.Sign() <= 0 {
		return 0
	}
	n, err := strconv.ParseInt(v.Mul(v, big.NewRat(100, 1)).FloatString(0), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func summarizeInvoices(rows []consoleRow, now time.Time, currency string) invoiceActivity {
	a := invoiceActivity{Minutes: map[int64]int{}, Received: map[string]map[int64]coinTotal{}}
	cutoff := now.Add(-8 * 24 * time.Hour).Unix()
	// One more day than the month, for every time zone.
	month := now.Add(-31 * 24 * time.Hour).Unix()
	for _, row := range rows {
		switch row.Status {
		case "pending", "confirming":
			a.Waiting++
		case "paid":
			a.Paid++
		}
		if row.Created <= 0 {
			a.MissingDate++
			continue
		}
		if row.Created >= cutoff && row.Created <= now.Unix() {
			a.Minutes[row.Created/60]++
		}
		if currency == "" || row.Status != "paid" || row.Currency != currency || row.Created < month || row.Created > now.Unix() {
			continue
		}
		coin := row.Coin
		if coin == "" {
			coin = "Other"
		}
		if a.Received[coin] == nil {
			a.Received[coin] = map[int64]coinTotal{}
		}
		t := a.Received[coin][row.Created/60]
		a.Received[coin][row.Created/60] = coinTotal{t.Count + 1, t.Cents + cents(row.Amount)}
	}
	return a
}
