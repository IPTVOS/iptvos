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
	waits        time.Duration // the time of a code nobody has played yet (0: an ordinary line)
	started      *time.Time    // when such a line's time began
	trial        bool
	conns, extra int
	old          TermPrice // at the paying account's price
	moreChannels bool      // the new package has bouquets the line lacks
}

// left is the time the line had at at: a code's does not run before it is played.
func (t *lineTerm) left(at time.Time) time.Duration {
	if t.waits > 0 {
		return t.waits
	}
	if t.started != nil && t.started.After(at) {
		at = *t.started
	}
	return t.exp.Sub(at)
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
		SELECT u.id, CASE WHEN u.start_hours IS NULL THEN u.exp_date ELSE now() + make_interval(hours => u.start_hours) END, COALESCE(u.start_hours, 0), u.started_at, u.is_trial, u.max_connections, u.extra_connections,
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
		var hours int
		if err := rows.Scan(&t.id, &t.exp, &hours, &t.started, &t.trial, &t.conns, &t.extra, &t.old.Amount, &t.old.Days, &t.moreChannels); err != nil {
			return nil, err
		}
		t.waits = time.Duration(hours) * time.Hour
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

// PackagePrice is what a package cost when a renewal was priced: for its own
// term of days in the shop (Cents, ExtraCents per extra connection) and for
// the selling reseller (Credits, in tenths).
type PackagePrice struct {
	ID         int   `json:"id"`
	Days       int   `json:"days"`
	Cents      int   `json:"cents"`
	ExtraCents int   `json:"extra_cents,omitempty"`
	Credits    int64 `json:"credits,omitempty"`
}

// PricedTerms are the prices an order's difference was worked out with (the
// package the line had and the one ordered), kept with the order: it is
// settled with them, whatever becomes of the packages until the money comes.
type PricedTerms struct {
	Old *PackagePrice `json:"old,omitempty"` // nil: the line had no package
	New *PackagePrice `json:"new,omitempty"`
}

// of is the kept price of a package (nil: not one of the two).
func (t PricedTerms) of(id int) *PackagePrice {
	for _, p := range []*PackagePrice{t.New, t.Old} {
		if p != nil && p.ID == id {
			return p
		}
	}
	return nil
}

// RenewalDue is the difference a renewal pays for the time the line still has.
type RenewalDue struct {
	Cents int
	Day   int // of Cents, one day
	// Known: Cents was worked out (false: the package has no price there now).
	Known   bool
	Credits credit.Amount // what the selling reseller is charged of it
	State   string        // the line it was worked out for (lineState)
	Terms   PricedTerms   // the prices it was worked out with
}

// RenewalDue works out what renewing a line costs besides the period, for the
// time it had left at at (Renewal.Upgrade, the formula of the panel's package
// change).
func (s *Store) RenewalDue(ctx context.Context, line int64, with RenewalWith, in RenewalPricing, at time.Time) (RenewalDue, error) {
	return renewalDue(ctx, s.pool, line, with, in, at, PricedTerms{})
}

// restreamMonth is the term of a restream package's monthly price, in days.
const restreamMonth = 30

// renewalDue: kept are the prices of an order made before (empty: as they are now).
func renewalDue(ctx context.Context, q querier, line int64, with RenewalWith, in RenewalPricing, at time.Time, kept PricedTerms) (due RenewalDue, err error) {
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
	restream := with.RestreamPackageID != nil
	var had *int // the package the line has, of the kind it is renewed with
	var extra int
	if err := q.QueryRow(ctx, `SELECT CASE WHEN $2 THEN restream_package_id ELSE package_id END, extra_connections FROM users WHERE id = $1`, line, restream).Scan(&had, &extra); err != nil {
		return due, mapErr(err)
	}
	var pkg Package // the new one, as far as lineTerms needs it
	known := true   // the shop's prices of both are known
	price := func(id int) (*PackagePrice, *Package, error) {
		p, at, err := packagePrice(ctx, q, id, restream, in, seller)
		if k := kept.of(id); k != nil {
			at = k
		} else if in.CreditsOnly {
			known = false
		}
		return at, p, err
	}
	id := with.PackageID
	if restream {
		id = with.RestreamPackageID
	}
	p, now, err := price(*id)
	if err != nil {
		return due, err
	}
	pkg, due.Terms.New = *now, p
	switch {
	case had != nil:
		if due.Terms.Old, _, err = price(*had); err != nil {
			return due, err
		}
	case kept.Old != nil:
		// The line's package is gone: deleted while the order waited (the line
		// is otherwise as it was), or the line was taken off it.
		if _, _, err := packagePrice(ctx, q, kept.Old.ID, restream, in, seller); errors.Is(err, ErrNotFound) {
			due.Terms.Old = kept.Old
		} else if err != nil {
			return due, err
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
	if restream && len(pkg.BouquetIDs) == 0 { // every channel (a line package leaves the line's bouquets)
		if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_bouquets WHERE user_id = $1)`, line).Scan(&t.moreChannels); err != nil {
			return due, err
		}
	}
	money := Renewal{New: TermPrice{int64(p.Cents + with.Extra*p.ExtraCents), p.Days}}
	credits := Renewal{New: TermPrice{p.Credits, p.Days}}
	if old := due.Terms.Old; old != nil {
		if old.Cents > 0 || restream {
			money.Old = TermPrice{int64(old.Cents + extra*old.ExtraCents), old.Days}
		}
		// in credits as in the panel (renewUpgrade): sold in the shop or not
		credits.Old = TermPrice{old.Credits, old.Days}
	}
	for _, r := range []*Renewal{&money, &credits} {
		r.Connections, r.NewConnections, r.MoreChannels = t.conns, withExtra(pkg.MaxConnections, with.Extra), t.moreChannels
		r.Left, r.Trial = t.left(at), t.trial
	}
	if known && money.New.Amount > 0 {
		due.Known, due.Cents = true, money.UpgradeCents()
		money.Left = min(money.Left, 24*time.Hour)
		due.Day = money.UpgradeCents()
	}
	if in.Seller != nil && !restream {
		due.Credits = credit.Amount(credits.Upgrade())
	}
	return due, nil
}

// packagePrice is the price of a (restream) package as it is now where in
// sells, and the package as far as lineTerms needs it.
func packagePrice(ctx context.Context, q querier, id int, restream bool, in RenewalPricing, seller int64) (*Package, *PackagePrice, error) {
	at := &PackagePrice{ID: id}
	if restream {
		p, err := scanRestreamPackage(q.QueryRow(ctx, restreamPackageSelect+` WHERE p.id = $1`, id))
		if err != nil {
			return nil, nil, err
		}
		if p.TrialDays > 0 {
			at.Cents, _ = StorefrontRestreamPrice(in.Front, p, in.Cur)
			at.Days = p.TrialDays
		} else {
			at.Cents, _, _ = RestreamPeriodPrice(in.Front, p, 1, in.Cur)
			at.Days = restreamMonth
		}
		return &Package{MaxConnections: p.MaxConnections, BouquetIDs: p.BouquetIDs}, at, nil
	}
	p, err := scanPackage(q.QueryRow(ctx, packageSelect+` WHERE p.id = $1`, id))
	if err != nil {
		return nil, nil, err
	}
	at.Days = p.DurationDays
	at.Cents, at.ExtraCents = termPrice(in.Front, p, in.Cur)
	err = q.QueryRow(ctx, `SELECT COALESCE((SELECT credits FROM reseller_prices WHERE account_id = $1 AND package_id = $2), $3)`,
		seller, p.ID, p.Credits).Scan(&at.Credits)
	return p, at, err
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
	err = q.QueryRow(ctx, `SELECT md5((jsonb_build_array(extract(epoch FROM exp_date), is_trial, max_connections, extra_connections, package_id, restream_package_id,
		(SELECT jsonb_agg(bouquet_id ORDER BY bouquet_id) FROM user_bouquets b WHERE b.user_id = u.id))
		|| CASE WHEN start_hours IS NULL THEN '[]'::jsonb ELSE jsonb_build_array(start_hours) END)::text) FROM users u WHERE id = $1`, line).Scan(&state)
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

// NotExtendable is which of the lines cannot be extended with a line package:
// restream lines, and with banned also the banned ones. owners nil = any owner's.
func (s *Store) NotExtendable(ctx context.Context, owners, ids []int64, banned bool) (map[int64]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM users WHERE id = ANY($1) AND ($2::bigint[] IS NULL OR owner_id = ANY($2))
		AND (kind = 'restream' OR ($3 AND status = 'banned'))`, ids, owners, banned)
	if err != nil {
		return nil, err
	}
	out := map[int64]bool{}
	var id int64
	_, err = pgx.ForEachRow(rows, []any{&id}, func() error { out[id] = true; return nil })
	return out, err
}

// LinePackages maps lines to their package (0: none); owners nil = any owner's.
func (s *Store) LinePackages(ctx context.Context, owners, ids []int64) (map[int64]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, COALESCE(package_id, 0) FROM users
		WHERE id = ANY($1) AND ($2::bigint[] IS NULL OR owner_id = ANY($2))`, ids, owners)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var pkg int
		if err := rows.Scan(&id, &pkg); err != nil {
			return nil, err
		}
		out[id] = pkg
	}
	return out, rows.Err()
}
