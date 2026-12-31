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
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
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

// RenewalPricing is where a renewal is sold: in a storefront (nil = the
// operator's shop) at its prices, by the operator or a reseller, who is
// charged credits.
type RenewalPricing struct {
	Front  *Storefront
	Cur    Currencies
	Seller *int64
	// CreditsOnly: the storefront's prices are not known (any more).
	CreditsOnly bool
}

// RenewalWith is what a line is renewed with: a line package with extra
// connections, or a restream package.
type RenewalWith struct {
	PackageID, RestreamPackageID *int
	Extra                        int
}

// RenewalDue is the difference a renewal pays for the time the line still has.
type RenewalDue struct {
	Cents int
	// Known: Cents was worked out (false: the package has no price there now).
	Known   bool
	Credits credit.Amount // what the selling reseller is charged of it
	State   string        // the line it was worked out for (lineState)
}

// RenewalDue works out what renewing a line costs besides the period, for the
// time it had left at at (Renewal.Upgrade, the formula of the panel's package
// change).
func (s *Store) RenewalDue(ctx context.Context, line int64, with RenewalWith, in RenewalPricing, at time.Time) (RenewalDue, error) {
	return renewalDue(ctx, s.pool, line, with, in, at)
}

// restreamMonth is the term of a restream package's monthly price, in days.
const restreamMonth = 30

func renewalDue(ctx context.Context, q querier, line int64, with RenewalWith, in RenewalPricing, at time.Time) (due RenewalDue, err error) {
	if due.State, err = lineState(ctx, q, line); err != nil {
		return due, err
	}
	if with.PackageID == nil && with.RestreamPackageID == nil {
		due.Known = true // the package was deleted: only time is added
		return due, nil
	}
	var seller int64
	if in.Seller != nil {
		seller = *in.Seller
	}
	var oldLine, oldRestream *int
	if err := q.QueryRow(ctx, `SELECT package_id, restream_package_id FROM users WHERE id = $1`, line).Scan(&oldLine, &oldRestream); err != nil {
		return due, mapErr(err)
	}
	var pkg Package // the new one, as far as lineTerms needs it
	var money, credits Renewal
	if with.RestreamPackageID != nil {
		term := func(id int) (TermPrice, *RestreamPackage, error) {
			p, err := scanRestreamPackage(q.QueryRow(ctx, restreamPackageSelect+` WHERE p.id = $1`, id))
			if err != nil {
				return TermPrice{}, nil, err
			}
			if p.TrialDays > 0 {
				cents, _ := StorefrontRestreamPrice(in.Front, p, in.Cur)
				return TermPrice{int64(cents), p.TrialDays}, p, nil
			}
			cents, _, _ := RestreamPeriodPrice(in.Front, p, 1, in.Cur)
			return TermPrice{int64(cents), restreamMonth}, p, nil
		}
		price, p, err := term(*with.RestreamPackageID)
		if err != nil {
			return due, err
		}
		pkg = Package{MaxConnections: p.MaxConnections, BouquetIDs: p.BouquetIDs}
		money.New = price
		if oldRestream != nil {
			if price, _, err = term(*oldRestream); err != nil && !errors.Is(err, ErrNotFound) {
				return due, err
			}
			money.Old = price
		}
	} else {
		p, err := scanPackage(q.QueryRow(ctx, packageSelect+` WHERE p.id = $1`, *with.PackageID))
		if err != nil {
			return due, err
		}
		pkg = *p
		cents, extraCents := termPrice(in.Front, p, in.Cur)
		money.New = TermPrice{int64(cents + with.Extra*extraCents), p.DurationDays}
		if err := q.QueryRow(ctx, `SELECT COALESCE((SELECT credits FROM reseller_prices WHERE account_id = $1 AND package_id = $2), $3)`,
			seller, p.ID, p.Credits).Scan(&credits.New.Amount); err != nil {
			return due, err
		}
		credits.New.Days = p.DurationDays
		if oldLine != nil {
			old, err := scanPackage(q.QueryRow(ctx, packageSelect+` WHERE p.id = $1`, *oldLine))
			if err != nil {
				return due, err
			}
			cents, extraCents := termPrice(in.Front, old, in.Cur)
			var extra int
			if err := q.QueryRow(ctx, `SELECT extra_connections FROM users WHERE id = $1`, line).Scan(&extra); err != nil {
				return due, err
			}
			money.Old = TermPrice{int64(cents + extra*extraCents), old.DurationDays}
			if cents <= 0 {
				money.Old = TermPrice{}
			}
		}
	}
	terms, err := lineTerms(ctx, q, nil, []int64{line}, &pkg, seller)
	if err != nil {
		return due, err
	}
	if len(terms) == 0 {
		return due, ErrNotFound
	}
	t := terms[0]
	if t.exp == nil {
		due.Known = true // it has no time left to pay for, and is not renewed
		return due, nil
	}
	if with.RestreamPackageID != nil && len(pkg.BouquetIDs) == 0 { // every channel (a line package leaves the line's bouquets)
		if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_bouquets WHERE user_id = $1)`, line).Scan(&t.moreChannels); err != nil {
			return due, err
		}
	}
	for _, r := range []*Renewal{&money, &credits} {
		r.Connections, r.NewConnections, r.MoreChannels = t.conns, withExtra(pkg.MaxConnections, with.Extra), t.moreChannels
		r.Left, r.Trial = t.exp.Sub(at), t.trial
	}
	if !in.CreditsOnly && money.New.Amount > 0 {
		due.Known, due.Cents = true, money.UpgradeCents()
	}
	if in.Seller != nil && with.PackageID != nil {
		// Whether the old package counts as priced is one decision for the
		// customer's money and the reseller's credits.
		priced := money.Old.Days > 0
		if in.CreditsOnly {
			priced = t.old.Amount > 0
		}
		if priced {
			credits.Old = t.old
		}
		due.Credits = credit.Amount(credits.Upgrade())
	}
	return due, nil
}

// termPrice is a package's price for its own term in a storefront, and that
// of an extra connection (0 = none), sold there or not.
func termPrice(f *Storefront, p *Package, cur Currencies) (cents, extra int) {
	if f == nil {
		return p.PriceCents, p.ExtraConnCents
	}
	cents, _, _ = PeriodPrice(f, p, PackageMonths(p.DurationDays), cur)
	if f.OwnerID != nil {
		return cents, 0
	}
	return cents, StorefrontAmount(f, p.ExtraConnCents, cur)
}

// lineState names what the price of a renewal depends on in a line: as long
// as it is the same, the difference that was worked out for it still holds.
func lineState(ctx context.Context, q querier, line int64) (state string, err error) {
	err = q.QueryRow(ctx, `SELECT md5(jsonb_build_array(extract(epoch FROM exp_date), is_trial, max_connections, extra_connections, package_id, restream_package_id,
		(SELECT jsonb_agg(bouquet_id ORDER BY bouquet_id) FROM user_bouquets b WHERE b.user_id = u.id))::text) FROM users u WHERE id = $1`, line).Scan(&state)
	return state, mapErr(err)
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
