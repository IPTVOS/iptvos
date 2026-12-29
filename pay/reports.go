package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"sort"
	"strings"
	"time"
)

const reportPage = 100

type reportFilter struct {
	Export                                    bool
	From, To, Store, Status, Search, Snapshot string
	Offset                                    int
}
type reportRow struct {
	consoleRow
	ManualRefund, ManualAmount, RefundTransaction string
}
type reportTotal struct {
	Currency, Value            string
	Count, Open, Paid, Unknown int
	amount                     big.Rat
}

func invoiceRow(k string, rec payRecord) consoleRow {
	status, paid, _ := strings.Cut(rec.Seen, " ")
	coin := rec.Coin
	if rec.Receipt != nil && rec.Receipt.Coin != "" {
		coin = rec.Receipt.Coin
	}
	if rec.Tron != nil && rec.Tron.Quote != nil {
		coin = rec.Tron.Quote.Asset
	}
	return consoleRow{rec.Receipt, rec.Exception, rec.Refunded, rec.Sale, strings.TrimPrefix(k, "pay/"), rec.Store, rec.Order, rec.Amount, rec.Currency, status, paid, rec.Created, strings.ToUpper(coin)}
}
func newest(a, b consoleRow) bool {
	if a.Created == b.Created {
		return a.ID > b.ID
	}
	return a.Created > b.Created
}

// Read journal data only. Every page is independently authorized. Reject a
// changed result set instead of silently exporting duplicate or skipped rows.
func (s *server) report(a operator, r *http.Request) (any, error) {
	var f reportFilter
	if err := decodeConsole(r, &f); err != nil {
		return nil, err
	}
	invalid := bad("filters", "Check the dates and search filters.")
	if f.Offset < 0 || f.Offset%reportPage != 0 || f.Offset > 0 && f.Snapshot == "" || len(f.Search) > 150 {
		return nil, invalid
	}
	switch f.Status {
	case "", "paid", "failed", "pending", "expired", "confirming", "refunded", "manual":
	default:
		return nil, invalid
	}
	var from, to int64
	if f.From != "" {
		d, err := time.Parse(time.DateOnly, f.From)
		if err != nil {
			return nil, invalid
		}
		from = d.Unix()
	}
	if f.To != "" {
		d, err := time.Parse(time.DateOnly, f.To)
		if err != nil {
			return nil, invalid
		}
		to = d.AddDate(0, 0, 1).Unix()
	}
	if f.From != "" && f.To != "" && to <= from {
		return nil, invalid
	}
	allowed := map[string]map[string]refundRecord{}
	for _, k := range s.j.list("store/") {
		var st payStore
		if !s.j.get(k, &st) || a.Role != "admin" && a.Store != st.ID || f.Store != "" && f.Store != st.ID {
			continue
		}
		allowed[st.ID] = map[string]refundRecord{}
		for _, x := range st.Refunds {
			allowed[st.ID][x.Invoice] = x
		}
	}
	if f.Store != "" && allowed[f.Store] == nil {
		return nil, errNotFound
	}
	rows := []reportRow{}
	q := strings.ToLower(strings.TrimSpace(f.Search))
	totals := map[string]*reportTotal{}
	for _, k := range s.j.list("pay/") {
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		var rec payRecord
		if !s.j.get(k, &rec) || allowed[rec.Store] == nil {
			continue
		}
		if f.From != "" && (rec.Created == 0 || rec.Created < from) || f.To != "" && (rec.Created == 0 || rec.Created >= to) {
			continue
		}
		row := reportRow{consoleRow: invoiceRow(k, rec)}
		if ref, ok := allowed[rec.Store][row.ID]; ok {
			row.ManualRefund = "requested"
			row.ManualAmount = ref.Amount
			if ref.Transaction != "" {
				row.ManualRefund = "recorded"
				row.RefundTransaction = ref.Transaction
			}
		}
		state := row.Status
		if row.Refunded {
			state = "refunded"
		}
		if f.Status == "manual" && row.ManualRefund == "" || f.Status != "" && f.Status != "manual" && f.Status != state {
			continue
		}
		if q != "" {
			text := row.ID + " " + row.Order + " " + row.RefundTransaction
			if row.Sale != nil {
				text += " " + row.Sale.Name + " " + row.Sale.Category + " " + row.Sale.Code
				for _, i := range row.Sale.Items {
					text += " " + i.Name + " " + i.Category + " " + i.Discount
				}
			}
			if row.Receipt != nil {
				text += " " + row.Receipt.Hashes
			}
			if !strings.Contains(strings.ToLower(text), q) {
				continue
			}
		}
		rows = append(rows, row)
		g := totals[row.Currency]
		if g == nil {
			g = &reportTotal{Currency: row.Currency}
			totals[row.Currency] = g
		}
		g.Count++
		switch state {
		case "pending", "confirming":
			g.Open++
		case "paid":
			g.Paid++
			if amountRe.MatchString(row.Amount) {
				n, _ := new(big.Rat).SetString(row.Amount)
				g.amount.Add(&g.amount, n)
			} else {
				g.Unknown++
			}
		}
	}
	sort.Slice(rows, func(i, j int) bool { return newest(rows[i].consoleRow, rows[j].consoleRow) })
	sums := []reportTotal{}
	for _, g := range totals {
		g.Value = g.amount.FloatString(2)
		sums = append(sums, *g)
	}
	sort.Slice(sums, func(i, j int) bool { return sums[i].Currency < sums[j].Currency })
	digest := sha256.New()
	encoder := json.NewEncoder(digest)
	for i := range rows {
		if err := encoder.Encode(&rows[i]); err != nil {
			return nil, err
		}
	}
	snapshot := hex.EncodeToString(digest.Sum(nil))
	if f.Offset > len(rows) || f.Snapshot != "" && f.Snapshot != snapshot {
		return nil, bad("changed", "Invoices changed. Apply filters again for a consistent report.")
	}
	if f.Export {
		if f.Snapshot == "" || f.Offset != 0 || len(rows) > 50000 {
			return nil, bad("export", "Apply filters to export at most 50,000 rows.")
		}
		return map[string]any{"rows": rows}, nil
	}
	return map[string]any{"rows": rows[f.Offset:min(f.Offset+reportPage, len(rows))], "snapshot": snapshot, "total": len(rows), "totals": sums, "limit": reportPage}, nil
}
