package store

import (
	"context"
	"errors"
	"math/big"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
)

// What a bigger package costs for the time a line still has (owner decision,
// IPT-359 §6.2, extended to renewals on 31 Dec 2026). One formula – proRated –
// prices a package change and the part of a renewal that is more than the
// line had, in credits (panel, API) and in cents (shop).

// ErrNeverExpires: a line without an end date is not extended (it would end).
var ErrNeverExpires = errors.New("the line never expires")

// UpgradeCredits is what moving a line to another package costs (owner
// decision, IPT-359 §6.2): the difference of the packages' credits per day
// over the time the line has left, rounded up to the next 0.1 credit (all
// amounts in tenths, internal/credit). For two
// packages of the same length that is (new − old credits) × remaining days
// / package days. A package that costs less per day (a downgrade) costs
// nothing and gives nothing back; a line with no time left pays nothing.
// oldDays 0: the line had no package (its old credits count as 0).
func UpgradeCredits(oldCredits credit.Amount, oldDays int, newCredits credit.Amount, newDays int, left time.Duration) credit.Amount {
	return credit.Amount(proRated(TermPrice{int64(oldCredits), oldDays}, TermPrice{int64(newCredits), newDays}, left, int64(credit.Max)))
}

// TermPrice is an amount (tenths of a credit, or cents) for a term of days.
type TermPrice struct {
	Amount int64
	Days   int
}

// UpgradeCents is Renewal.Upgrade for a price in cents.
func (r Renewal) UpgradeCents() int { return int(r.Upgrade()) }

// proRated is the difference of two prices per day over left, rounded up;
// never negative, at most limit.
func proRated(old, new TermPrice, left time.Duration, limit int64) int64 {
	if left <= 0 || new.Days <= 0 || new.Amount <= 0 {
		return 0
	}
	// new/new.Days − old/old.Days = num/den per day
	num, den := big.NewInt(new.Amount), big.NewInt(int64(new.Days))
	if old.Days > 0 {
		num.Sub(num.Mul(num, big.NewInt(int64(old.Days))), newInt().Mul(big.NewInt(old.Amount), den))
		den.Mul(den, big.NewInt(int64(old.Days)))
	}
	if num.Sign() <= 0 {
		return 0
	}
	// × left / one day, rounded up
	num.Mul(num, big.NewInt(int64(left)))
	den.Mul(den, big.NewInt(int64(24*time.Hour)))
	q, m := newInt().QuoRem(num, den, newInt())
	if m.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() || q.Int64() > limit {
		return limit
	}
	return q.Int64()
}

func newInt() *big.Int { return new(big.Int) }

// Renewal is a line renewed with a package, for Upgrade.
type Renewal struct {
	Old TermPrice // the line's package (Days 0: it has none with a price)
	New TermPrice // the package it is renewed with
	// Connections the line has and would have (0 = unlimited).
	Connections, NewConnections int
	MoreChannels                bool // the package has bouquets the line does not have
	Left                        time.Duration
	Trial                       bool
}

// Upgrade is what a renewal costs besides the period itself: the package
// applies at once, so a bigger one pays its difference for the time the line
// still has. Nothing for a trial or an expired line, and nothing when the
// package is only a shorter term of what the line has (a yearly line renewed
// by a month gets nothing more until then). A line without a priced package
// counts as having the part of the new price its connections are.
func (r Renewal) Upgrade() int64 {
	if r.Trial {
		return 0
	}
	moreConnections := r.Connections != 0 && (r.NewConnections == 0 || r.NewConnections > r.Connections)
	old := r.Old
	if old.Days <= 0 {
		switch {
		case !moreConnections:
			return 0
		case r.NewConnections > 0:
			old = TermPrice{r.New.Amount * int64(r.Connections), r.New.Days * r.NewConnections}
		}
	} else if !moreConnections && !r.MoreChannels && r.New.Days < old.Days {
		return 0
	}
	return proRated(old, r.New, r.Left, int64(credit.Max))
}

// LineQuote is what an action would cost for a line, in credits.
type LineQuote struct {
	ID           int64
	Period       credit.Amount // the package's price
	Upgrade      credit.Amount // the difference for the time left
	NeverExpires bool          // cannot be extended
}

func (q LineQuote) Total() credit.Amount { return q.Period + q.Upgrade }

// lineTerm is what a line has now, as the price of its next package needs it.
type lineTerm struct {
	id           int64
	exp          *time.Time
	trial        bool
	conns, extra int
	old          TermPrice // at the paying account's price
	moreChannels bool      // the new package has bouquets the line lacks
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// lineTerms reads lines (of owners; nil = of anyone) for the price of moving
// them to pkg, paid by account.
func lineTerms(ctx context.Context, q querier, owners, ids []int64, pkg *Package, account int64) ([]lineTerm, error) {
	bouquets := make([]int32, len(pkg.BouquetIDs))
	for i, b := range pkg.BouquetIDs {
		bouquets[i] = int32(b)
	}
	rows, err := q.Query(ctx, `
		SELECT u.id, u.exp_date, u.is_trial, u.max_connections, u.extra_connections,
		       COALESCE(r.credits, p.credits, 0), COALESCE(p.duration_days, 0),
		       EXISTS (SELECT 1 FROM user_bouquets x WHERE x.user_id = u.id)
		       AND EXISTS (SELECT 1 FROM unnest($3::int[]) n(id)
		                   WHERE NOT EXISTS (SELECT 1 FROM user_bouquets x WHERE x.user_id = u.id AND x.bouquet_id = n.id))
		  FROM users u
		  LEFT JOIN packages p ON p.id = u.package_id
		  LEFT JOIN reseller_prices r ON r.account_id = $2 AND r.package_id = p.id
		 WHERE u.id = ANY($1) AND ($4::bigint[] IS NULL OR u.owner_id = ANY($4)) ORDER BY u.id`, ids, account, bouquets, owners)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []lineTerm
	for rows.Next() {
		var t lineTerm
		if err := rows.Scan(&t.id, &t.exp, &t.trial, &t.conns, &t.extra, &t.old.Amount, &t.old.Days, &t.moreChannels); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// LacksBouquets tells whether pkg would give a line bouquets it does not have
// (a line without bouquets has every channel).
func (s *Store) LacksBouquets(ctx context.Context, line int64, pkg *Package) (bool, error) {
	list, err := lineTerms(ctx, s.pool, nil, []int64{line}, pkg, 0)
	return len(list) == 1 && list[0].moreChannels, err
}

// withExtra is a package's connections with the extra ones of a line
// (0 = unlimited, whatever is added).
func withExtra(connections, extra int) int {
	if connections == 0 {
		return 0
	}
	return connections + extra
}

// renewUpgrade is what renewing with pkg at price costs besides the period.
func (t lineTerm) renewUpgrade(pkg *Package, price credit.Amount) credit.Amount {
	if t.exp == nil {
		return 0
	}
	return credit.Amount(Renewal{Old: t.old, New: TermPrice{int64(price), pkg.DurationDays}, Connections: t.conns,
		NewConnections: withExtra(pkg.MaxConnections, t.extra), MoreChannels: t.moreChannels, Left: time.Until(*t.exp), Trial: t.trial}.Upgrade())
}

// change is what moving to pkg costs now. A line that never expires counts
// as having one full period of pkg left.
func (t lineTerm) change(pkg *Package, price credit.Amount) credit.Amount {
	left := time.Duration(pkg.DurationDays) * 24 * time.Hour
	if t.exp != nil {
		left = time.Until(*t.exp)
	}
	return UpgradeCredits(credit.Amount(t.old.Amount), t.old.Days, price, pkg.DurationDays, left)
}

// QuoteLines is what extending lines with pkg (action "extend") or moving
// them to it ("package") costs account at price, before it is done. Lines of
// others than owners (nil = anyone) are left out.
func (s *Store) QuoteLines(ctx context.Context, owners, ids []int64, action string, pkg *Package, account int64, price credit.Amount) ([]LineQuote, error) {
	terms, err := lineTerms(ctx, s.pool, owners, ids, pkg, account)
	if err != nil {
		return nil, err
	}
	out := make([]LineQuote, 0, len(terms))
	for _, t := range terms {
		q := LineQuote{ID: t.id, NeverExpires: t.exp == nil}
		switch {
		case action == "package":
			q.Upgrade = t.change(pkg, price)
		case !q.NeverExpires:
			q.Period, q.Upgrade = price, t.renewUpgrade(pkg, price)
		}
		out = append(out, q)
	}
	return out, nil
}

// oneTerm locks a line and reads its lineTerm.
func oneTerm(ctx context.Context, tx pgx.Tx, id int64, pkg *Package, account int64) (lineTerm, error) {
	if err := lockLine(ctx, tx, id); err != nil {
		return lineTerm{}, err
	}
	list, err := lineTerms(ctx, tx, nil, []int64{id}, pkg, account)
	if err != nil {
		return lineTerm{}, err
	}
	if len(list) == 0 {
		return lineTerm{}, ErrNotFound
	}
	return list[0], nil
}

func lockLine(ctx context.Context, tx pgx.Tx, id int64) error {
	var one int
	return mapErr(tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, id).Scan(&one))
}
