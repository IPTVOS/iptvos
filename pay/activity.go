package main

import "time"

// Only aggregate rows already scoped to the user. Bound the data sent to
// browsers independently of order volume. Minute buckets let the browser
// group by calendar day in its own time zone without sending that zone.
type invoiceActivity struct {
	Paid        int           `json:"paid"`
	Waiting     int           `json:"waiting"`
	MissingDate int           `json:"missingDate"`
	Minutes     map[int64]int `json:"minutes"`
}

func summarizeInvoices(rows []consoleRow, now time.Time) invoiceActivity {
	a := invoiceActivity{Minutes: map[int64]int{}}
	cutoff := now.Add(-8 * 24 * time.Hour).Unix()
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
	}
	return a
}
