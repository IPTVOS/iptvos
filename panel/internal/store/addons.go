package store

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
)

// Add-on packages: extra bouquets ("Sports", "Kids") on a line that has a
// package (migration 0330). The rules, in one place:
//
//   - An add-on has a price for a month. Put on a line, it costs that price
//     for the days the line still runs (AddonDays, AddonPrice) and ends on
//     the line's day. The credits are taken at once.
//   - A line's add-ons are renewed with the line for the same time
//     (AddonTermDays); one left out of a renewal runs to the old end.
//   - Taken off before the end, its charges of the refund window go back –
//     the rule a deleted line has (refundLineTx) –, else it simply ends.
//   - What it adds is kept apart from the line's own bouquets (line_addons;
//     the view line_bouquets is what the line may watch).
//
// An add-on is a row of packages (Package.IsAddon): bouquets, prices, a price
// per reseller account and the right "packages" are the packages' own.

// AddonMonthDays: a month of an add-on's price has 30 days, whatever the
// calendar says, as a month has everywhere else in the panel's prices.
const AddonMonthDays = 30

// AddonDays is the number of days an add-on is paid for on a line that runs
// for left: every day that has begun counts, so one hour is one day. Counted
// in spans of 24 hours, not in calendar days: no time zone changes it.
func AddonDays(left time.Duration) int {
	if left <= 0 {
		return 0
	}
	return int((left + 24*time.Hour - 1) / (24 * time.Hour))
}

// AddonPrice is what an add-on with the price monthly (tenths of a credit, or
// cents) costs for days: monthly × days / 30, rounded up to the next tenth of
// a credit or cent. The one place that rounds, for the panel, the API and
// the shop. Never negative; an add-on without a price costs nothing.
func AddonPrice(monthly int64, days int) int64 {
	if monthly <= 0 || days <= 0 {
		return 0
	}
	return (monthly*int64(days) + AddonMonthDays - 1) / AddonMonthDays
}

// AddonTermDays is the days a renewal counts for an add-on: a term of whole
// months (months, else what days stands for: PackageMonths) is 30 days a
// month, so that a month, a quarter and a year cost 1, 3 and 12 times the
// monthly price; any other term counts its days.
func AddonTermDays(days, months int) int {
	if months <= 0 {
		months = PackageMonths(days)
	}
	if months > 0 {
		return months * AddonMonthDays
	}
	return days
}

// Why a line cannot take an add-on (AddonBlock), and why one add-on cannot
// be put on it (AddonError).
const (
	AddonRestream    = "restream"     // restream lines have restream packages
	AddonNoPackage   = "no_package"   // an add-on comes on top of a package
	AddonTrial       = "trial"        // a test line is free and short: renew it first
	AddonOff         = "off"          // switched off or banned: its days would be paid and not played
	AddonNotStarted  = "not_started"  // its time starts with the first use: the end is not known yet
	AddonNoEnd       = "no_end"       // without an end there are no days to price, and it would stay for ever
	AddonExpired     = "expired"      // nothing left to pay for: renew it first
	AddonAllChannels = "all_channels" // without bouquets of its own it has every channel already
	AddonNotAllowed  = "not_allowed"  // not sold, or not the caller's to sell
	AddonNoFit       = "no_fit"       // not for the line's package
)

// AddonError is a refused add-on: Reason is one of the constants above, ID
// the add-on it is about (0: the line itself).
type AddonError struct {
	Reason string
	ID     int
}

func (e *AddonError) Error() string {
	return "add-on refused: " + e.Reason
}

// AddonBlock is why line u takes no add-on at now ("" = it does). ownBouquets:
// the line has bouquets of its own.
func AddonBlock(u *User, ownBouquets bool, now time.Time) string {
	switch {
	case u.Kind == "restream":
		return AddonRestream
	case u.PackageID == nil:
		return AddonNoPackage
	case u.IsTrial:
		return AddonTrial
	case u.Status != "active":
		return AddonOff
	case u.StartHours != nil:
		return AddonNotStarted
	case u.ExpDate == nil:
		return AddonNoEnd
	case !u.ExpDate.After(now):
		return AddonExpired
	case !ownBouquets:
		return AddonAllChannels
	}
	return ""
}

// Fits reports whether add-on p can be added to a line of package id.
func (p *Package) Fits(packageID int) bool {
	return len(p.FitsPackageIDs) == 0 || slices.Contains(p.FitsPackageIDs, packageID)
}

// ListAddons lists the add-ons.
func (s *Store) ListAddons(ctx context.Context, onlyEnabled bool) ([]Package, error) {
	return s.listPackages(ctx, onlyEnabled, true)
}

// AddonByID: an add-on (ErrNotFound for a package's id).
func (s *Store) AddonByID(ctx context.Context, id int) (*Package, error) {
	return scanPackage(s.pool.QueryRow(ctx, packageSelect+` WHERE p.id = $1 AND p.is_addon`, id))
}

// DeleteAddon deletes an add-on no line has any more (ErrInvalidRef
// otherwise: lines paid for it). Rows that ran out, by their own end or with
// their line, do not keep it.
func (s *Store) DeleteAddon(ctx context.Context, id int) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM line_addons la USING users u WHERE la.addon_id = $1 AND u.id = la.user_id AND NOT `+addonRuns, id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM packages WHERE id = $1 AND is_addon`, id)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		// the prices storefronts had for it
		_, err = tx.Exec(ctx, `UPDATE storefronts SET periods = periods #- ARRAY['line_addons', $1::int::text] WHERE periods -> 'line_addons' ? $1::int::text`, id)
		return err
	})
}

// addonRuns (SQL, over line_addons la and its line u): the add-on still runs –
// to its own end, or with a line that has not ended.
const addonRuns = `(CASE WHEN la.ends_at IS NOT NULL THEN la.ends_at > now() ELSE u.exp_date IS NULL OR u.exp_date > now() END)`

// AddonsFor lists the enabled add-ons account a may sell (its right
// "packages"), each at what a month costs it in Credits (its price, else the
// add-on's own). A team account (nil too): every enabled one as it is.
func (s *Store) AddonsFor(ctx context.Context, a *Admin, d TrialDefaults) ([]Package, error) {
	list, err := s.ListAddons(ctx, true)
	if err != nil || a == nil || !IsResellerRole(a.Role) {
		return list, err
	}
	eff, err := s.EffectiveRights(ctx, a, d)
	if err != nil {
		return nil, err
	}
	prices, err := s.ResellerPrices(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	out := []Package{}
	for _, p := range list {
		if !eff.MayPackage(p.ID) {
			continue
		}
		if c, ok := prices[p.ID]; ok {
			p.Credits = c
		}
		p.LineCount = 0 // the lines of the whole panel are not the account's to know
		out = append(out, p)
	}
	return out, nil
}

// LineAddon is an add-on a line has.
type LineAddon struct {
	ID      int       `json:"id"`
	Name    string    `json:"name"`
	AddedAt time.Time `json:"added_at"`
	// EndsAt: nil = on the line's last day; a date = the line was renewed
	// without it and it runs out then.
	EndsAt *time.Time `json:"ends_at"`
	// Refund: what taking it off now gives back (its charges of the refund window).
	Refund credit.Amount `json:"refund"`
	// FitsPackageIDs: the packages it is for (empty: every one); a line that
	// is renewed with another loses it at once.
	FitsPackageIDs []int32 `json:"fits_package_ids"`
	enabled        bool
}

// Fits reports whether the add-on can be on a line of package id: one that
// cannot ends at once when the line moves to it.
func (a *LineAddon) Fits(packageID int) bool {
	return len(a.FitsPackageIDs) == 0 || slices.Contains(a.FitsPackageIDs, int32(packageID))
}

// lineAddons reads the add-ons of a line that still run.
func lineAddons(ctx context.Context, q querier, lineID int64, refundMinutes int) ([]LineAddon, error) {
	rows, err := q.Query(ctx, `
		SELECT la.addon_id, p.name, la.added_at, la.ends_at, p.fits_package_ids, p.enabled,
		       COALESCE((SELECT -sum(l.delta) FROM credit_log l
		                  WHERE l.id = ANY(la.charge_ids) AND l.line_id = la.user_id AND l.reason = 'line_addon' AND l.account_id IS NOT NULL AND l.delta < 0
		                    AND l.created_at > now() - make_interval(mins => $2)
		                    AND NOT EXISTS (SELECT 1 FROM credit_log r WHERE r.refund_of = l.id)), 0)
		  FROM line_addons la JOIN packages p ON p.id = la.addon_id
		 WHERE la.user_id = $1 AND (la.ends_at IS NULL OR la.ends_at > now())
		 ORDER BY p.sort_order, p.id`, lineID, refundMinutes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LineAddon{}
	for rows.Next() {
		var a LineAddon
		if err := rows.Scan(&a.ID, &a.Name, &a.AddedAt, &a.EndsAt, &a.FitsPackageIDs, &a.enabled, &a.Refund); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// LineAddons are the add-ons line lineID has now, each with what taking it
// off would give back (refundMinutes: the refund window).
func (s *Store) LineAddons(ctx context.Context, lineID int64, refundMinutes int) ([]LineAddon, error) {
	return lineAddons(ctx, s.pool, lineID, refundMinutes)
}

// AddonsToLineEnd lists the add-ons of a line that end with it: when its end
// is moved, they move along.
func (s *Store) AddonsToLineEnd(ctx context.Context, lineID int64) ([]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT addon_id FROM line_addons WHERE user_id = $1 AND ends_at IS NULL ORDER BY addon_id`, lineID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int])
}

// AddonIDs maps lines (nil: every line) to the add-ons they have now (lines without are absent).
func (s *Store) AddonIDs(ctx context.Context, ids []int64) (map[int64][]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT user_id, array_agg(addon_id ORDER BY addon_id) FROM line_addons
		WHERE ($1::bigint[] IS NULL OR user_id = ANY($1)) AND (ends_at IS NULL OR ends_at > now()) GROUP BY user_id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]int{}
	for rows.Next() {
		var id int64
		var list []int32
		if err := rows.Scan(&id, &list); err != nil {
			return nil, err
		}
		for _, a := range list {
			out[id] = append(out[id], int(a))
		}
	}
	return out, rows.Err()
}

// LineWatchBouquetIDs are the bouquets a line may watch: its own and its
// add-ons' (empty = every channel).
func (s *Store) LineWatchBouquetIDs(ctx context.Context, lineID int64) ([]int, error) {
	var ids []int32
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(array_agg(bouquet_id ORDER BY bouquet_id), '{}') FROM line_bouquets WHERE user_id = $1`, lineID).Scan(&ids); err != nil {
		return nil, err
	}
	out := make([]int, len(ids))
	for i, v := range ids {
		out[i] = int(v)
	}
	return out, nil
}

// AddonPayer is who pays for add-ons and what they may be: Prices maps the
// add-ons the caller may put on a line (or renew) to what a month costs it;
// Account is charged (nil: nothing is charged – the team, an unlimited plan).
type AddonPayer struct {
	Account *int64
	ActorID *int64
	Prices  map[int]credit.Amount
	// Balance: the account's balance after the last charge (set by the store
	// when something was charged).
	Balance credit.Amount
}

// monthly is what a month of add-on id costs the payer.
func (p *AddonPayer) monthly(id int) credit.Amount {
	if p.Account == nil {
		return 0
	}
	return p.Prices[id]
}

// PaidAddon is an add-on put on a line or renewed, and what it cost.
type PaidAddon struct {
	ID      int           `json:"id"`
	Name    string        `json:"name"`
	Days    int           `json:"days"`
	Credits credit.Amount `json:"credits"`
}

// EndedAddon is an add-on that is not renewed or was taken off: At is when
// it ends (nil: at once), Refunded what went back.
type EndedAddon struct {
	ID       int           `json:"id"`
	Name     string        `json:"name"`
	At       *time.Time    `json:"ends_at"`
	Refunded credit.Amount `json:"refunded"`
	// Reason "credits": it would have been renewed with the line, but the
	// account had the credits for the line only (AddonRenewal.IfPaid).
	Reason string `json:"reason,omitempty"`
}

// AddonOffer is an add-on as the dialog of a line shows it.
type AddonOffer struct {
	ID         int           `json:"id"`
	Name       string        `json:"name"`
	BouquetIDs []int         `json:"bouquet_ids"`
	Monthly    credit.Amount `json:"monthly"` // the caller's price for a month
	Days       int           `json:"days"`    // the days it would be paid for
	Credits    credit.Amount `json:"credits"` // and what they cost
}

// AddonQuote is what a line has and can get, priced before anything is done.
type AddonQuote struct {
	Block  string       `json:"block"` // why the line takes none ("" = it does)
	Has    []LineAddon  `json:"has"`
	Offers []AddonOffer `json:"offers"` // those that fit and it does not have
	Days   int          `json:"days"`   // the days the line still runs
}

// addonDays is the days add-on row (nil: not on the line) is paid for when it
// is put on a line that ends at exp: from now, or from where it is paid to.
func addonDays(row *LineAddon, exp, now time.Time) int {
	from := now
	if row != nil && row.EndsAt != nil && row.EndsAt.After(now) {
		from = *row.EndsAt
	}
	return AddonDays(exp.Sub(from))
}

// QuoteAddons prices the add-ons of list (those the caller may sell) for line u.
func (s *Store) QuoteAddons(ctx context.Context, u *User, list []Package, pay AddonPayer, refundMinutes int) (*AddonQuote, error) {
	has, err := s.LineAddons(ctx, u.ID, refundMinutes)
	if err != nil {
		return nil, err
	}
	var own bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_bouquets WHERE user_id = $1)`, u.ID).Scan(&own); err != nil {
		return nil, err
	}
	now := time.Now()
	q := &AddonQuote{Block: AddonBlock(u, own, now), Has: has, Offers: []AddonOffer{}}
	if q.Block != "" {
		return q, nil
	}
	q.Days = AddonDays(u.ExpDate.Sub(now))
	for _, p := range list {
		var row *LineAddon
		if i := slices.IndexFunc(has, func(a LineAddon) bool { return a.ID == p.ID }); i >= 0 {
			if row = &has[i]; row.EndsAt == nil {
				continue // it has it to its end
			}
		}
		if !p.Fits(*u.PackageID) {
			continue
		}
		o := AddonOffer{ID: p.ID, Name: p.Name, BouquetIDs: p.BouquetIDs, Days: addonDays(row, *u.ExpDate, now)}
		if pay.Account != nil {
			o.Monthly = pay.Prices[p.ID]
			o.Credits = credit.Amount(AddonPrice(int64(o.Monthly), o.Days))
		}
		q.Offers = append(q.Offers, o)
	}
	return q, nil
}

// chargeAddon books what add-on name costs for days on line lineID and
// returns the ledger row that refunds go by (0: nothing was charged).
func chargeAddon(ctx context.Context, tx pgx.Tx, pay *AddonPayer, lineID int64, name string, credits credit.Amount, days int) (int64, error) {
	if pay.Account == nil || credits <= 0 {
		return 0, nil
	}
	bal, err := book(ctx, tx, Booking{Account: *pay.Account, Delta: -credits, Reason: "line_addon",
		Note: name + " · " + strconv.Itoa(days) + " d", ActorID: pay.ActorID, LineID: &lineID})
	if err != nil {
		return 0, err
	}
	pay.Balance = bal
	var id int64
	// the row just written: the ledger's chain is locked until the commit
	err = tx.QueryRow(ctx, `SELECT max(id) FROM credit_log WHERE account_id = $1 AND line_id = $2 AND reason = 'line_addon'`, *pay.Account, lineID).Scan(&id)
	return id, err
}

// refundCharges gives back the charges ids that were booked within the last
// minutes and not given back yet: the refund rule of a deleted line.
func refundCharges(ctx context.Context, tx pgx.Tx, lineID int64, ids []int64, minutes int, actorID *int64) (credit.Amount, error) {
	if minutes <= 0 || len(ids) == 0 {
		return 0, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT l.id, l.account_id, -l.delta FROM credit_log l
		 WHERE l.id = ANY($1) AND l.line_id = $3 AND l.reason = 'line_addon' AND l.account_id IS NOT NULL AND l.delta < 0
		   AND l.created_at > now() - make_interval(mins => $2)
		   AND NOT EXISTS (SELECT 1 FROM credit_log r WHERE r.refund_of = l.id)
		 ORDER BY l.id`, ids, minutes, lineID)
	if err != nil {
		return 0, err
	}
	type charge struct {
		id, account int64
		credits     credit.Amount
	}
	charges, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (c charge, err error) {
		return c, row.Scan(&c.id, &c.account, &c.credits)
	})
	if err != nil {
		return 0, err
	}
	var total credit.Amount
	for _, c := range charges {
		id := c.id
		_, err := book(ctx, tx, Booking{Account: c.account, Delta: c.credits, Reason: "line_refund", System: SysRefund,
			ActorID: actorID, LineID: &lineID, RefundOf: &id})
		if errors.Is(err, ErrNotFound) {
			continue // the account was deleted since
		}
		if err != nil {
			return 0, err
		}
		total += c.credits
	}
	return total, nil
}

// lockedLine locks a line and reads it, with whether it has bouquets of its own.
func lockedLine(ctx context.Context, tx pgx.Tx, id int64) (*User, bool, error) {
	u, err := scanUser(tx.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1 FOR UPDATE`, id))
	if err != nil {
		return nil, false, err
	}
	var own bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_bouquets WHERE user_id = $1)`, id).Scan(&own)
	return u, own, err
}

// AddLineAddons puts add-ons on a line and charges pay for the days the line
// still runs, all in one transaction: too few credits (ErrInsufficientCredits)
// or one that cannot be added (*AddonError) and nothing happens. An add-on
// the line has already is passed over and not charged – the line is locked,
// so two requests at the same moment charge once.
func (s *Store) AddLineAddons(ctx context.Context, lineID int64, addonIDs []int, pay *AddonPayer) (added []PaidAddon, err error) {
	ids := slices.Compact(slices.Sorted(slices.Values(addonIDs)))
	err = retryDeadlock(func() error { // with a deletion of the line (DeleteUserRefund)
		added = nil
		return s.inTx(ctx, func(tx pgx.Tx) error {
			u, own, err := lockedLine(ctx, tx, lineID)
			if err != nil {
				return err
			}
			now := time.Now()
			if r := AddonBlock(u, own, now); r != "" {
				return &AddonError{Reason: r}
			}
			has, err := lineAddons(ctx, tx, lineID, 0)
			if err != nil {
				return err
			}
			for _, id := range ids {
				var row *LineAddon
				if i := slices.IndexFunc(has, func(a LineAddon) bool { return a.ID == id }); i >= 0 {
					if row = &has[i]; row.EndsAt == nil {
						continue
					}
				}
				p, err := scanPackage(tx.QueryRow(ctx, packageSelect+` WHERE p.id = $1 AND p.is_addon`, id))
				if errors.Is(err, ErrNotFound) {
					return &AddonError{Reason: AddonNotAllowed, ID: id}
				}
				if err != nil {
					return err
				}
				if _, ok := pay.Prices[id]; !ok {
					return &AddonError{Reason: AddonNotAllowed, ID: id}
				}
				if !p.Fits(*u.PackageID) {
					return &AddonError{Reason: AddonNoFit, ID: id}
				}
				a := PaidAddon{ID: id, Name: p.Name, Days: addonDays(row, *u.ExpDate, now)}
				a.Credits = credit.Amount(AddonPrice(int64(pay.monthly(id)), a.Days))
				charge, err := chargeAddon(ctx, tx, pay, lineID, p.Name, a.Credits, a.Days)
				if err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `
					INSERT INTO line_addons (user_id, addon_id, charge_ids) VALUES ($1, $2, array_remove(ARRAY[$3::bigint], 0))
					ON CONFLICT (user_id, addon_id) DO UPDATE SET ends_at = NULL, charge_ids = line_addons.charge_ids || EXCLUDED.charge_ids`,
					lineID, id, charge); err != nil {
					return mapErr(err)
				}
				added = append(added, a)
			}
			// those that ran out: nothing of them is left on the line
			_, err = tx.Exec(ctx, `DELETE FROM line_addons WHERE user_id = $1 AND ends_at <= now()`, lineID)
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	s.lists.invalidate()
	return added, nil
}

// RemoveLineAddon takes an add-on off a line at once and gives back its
// charges of the refund window (refundMinutes); older ones stay spent.
func (s *Store) RemoveLineAddon(ctx context.Context, lineID int64, addonID int, refundMinutes int, actorID *int64) (ended EndedAddon, err error) {
	err = retryDeadlock(func() error {
		return s.inTx(ctx, func(tx pgx.Tx) error {
			if err := lockLine(ctx, tx, lineID); err != nil {
				return err
			}
			var charges []int64
			err := tx.QueryRow(ctx, `DELETE FROM line_addons la USING packages p
				WHERE la.user_id = $1 AND la.addon_id = $2 AND p.id = la.addon_id RETURNING p.name, la.charge_ids`, lineID, addonID).
				Scan(&ended.Name, &charges)
			if err != nil {
				return mapErr(err)
			}
			ended.ID = addonID
			ended.Refunded, err = refundCharges(ctx, tx, lineID, charges, refundMinutes, actorID)
			return err
		})
	})
	if err == nil {
		s.lists.invalidate()
	}
	return ended, err
}

// dropUnfitAddons takes the add-ons off a line that do not fit package pkgID
// (the line has just been moved to it): they end at once, with the refund of
// one taken off by hand.
func dropUnfitAddons(ctx context.Context, tx pgx.Tx, lineID int64, pkgID int, refundMinutes int, actorID *int64) ([]EndedAddon, error) {
	rows, err := tx.Query(ctx, `DELETE FROM line_addons la USING packages p
		WHERE la.user_id = $1 AND p.id = la.addon_id AND cardinality(p.fits_package_ids) > 0 AND NOT ($2 = ANY(p.fits_package_ids))
		RETURNING la.addon_id, p.name, la.charge_ids, la.ends_at IS NULL OR la.ends_at > now()`, lineID, pkgID)
	if err != nil {
		return nil, err
	}
	type gone struct {
		EndedAddon
		charges []int64
		ran     bool
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (g gone, err error) {
		return g, row.Scan(&g.ID, &g.Name, &g.charges, &g.ran)
	})
	if err != nil {
		return nil, err
	}
	var out []EndedAddon
	for _, g := range list {
		if g.Refunded, err = refundCharges(ctx, tx, lineID, g.charges, refundMinutes, actorID); err != nil {
			return nil, err
		}
		if g.ran { // one that had run out already ended before
			out = append(out, g.EndedAddon)
		}
	}
	return out, nil
}

// AddonRenewal is what becomes of a line's add-ons when the line is renewed.
// nil for a renewal: none is renewed, they run to the old end.
type AddonRenewal struct {
	AddonPayer
	// Only: the add-ons to renew (nil: all the line has to its end – one
	// that was left out of a renewal before comes back only when it is
	// named). One that is left out, or that Prices does not know, runs to the
	// line's old end.
	Only *[]int
	// IfPaid (with Only nil: a client that does not know add-ons): when the
	// account has the credits for the line but not for its add-ons too, the
	// line is renewed alone and the add-ons end with the old term
	// (EndedAddon.Reason "credits"), instead of nothing happening.
	IfPaid bool
	// Months: the term in whole months when the caller sells months (0: taken
	// from the days, AddonTermDays).
	Months int
	// RefundMinutes: the refund window, for add-ons that do not fit another
	// package and go at once.
	RefundMinutes int
	// Agreed (a paid order of the shop, addonshop.go): the credits each
	// add-on costs the payer were fixed when the order was made and are not
	// worked out again; and only an add-on that runs to the line's end is
	// renewed – one that ends sooner would get days nobody paid for.
	Agreed map[int]credit.Amount

	// Set by the store: what was renewed, what ends, the credits charged.
	Renewed []PaidAddon
	Ended   []EndedAddon
	Charged credit.Amount
}

func (r *AddonRenewal) wants(id int) bool {
	if _, ok := r.Prices[id]; !ok {
		return false
	}
	return r.Only == nil || slices.Contains(*r.Only, id)
}

// renewAddons renews the add-ons of line u, which was just extended by days
// from oldExp (nil r: none). Those not renewed keep running to oldExp; one
// that does not fit the line's package goes at once.
func renewAddons(ctx context.Context, tx pgx.Tx, u *User, oldExp *time.Time, days int, r *AddonRenewal) error {
	now := time.Now()
	if r == nil {
		r = &AddonRenewal{}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM line_addons WHERE user_id = $1 AND ends_at <= now()`, u.ID); err != nil {
		return err
	}
	if u.PackageID != nil {
		gone, err := dropUnfitAddons(ctx, tx, u.ID, *u.PackageID, r.RefundMinutes, r.ActorID)
		if err != nil {
			return err
		}
		r.Ended = append(r.Ended, gone...)
	}
	has, err := lineAddons(ctx, tx, u.ID, 0)
	if err != nil || len(has) == 0 {
		return err
	}
	var own bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_bouquets WHERE user_id = $1)`, u.ID).Scan(&own); err != nil {
		return err
	}
	termDays := func(a *LineAddon) int {
		if a.EndsAt != nil { // left out of a renewal before: from where it is paid to
			return addonDays(a, *u.ExpDate, now)
		}
		return AddonTermDays(days, r.Months)
	}
	// a line that has every channel now, or no package, has nothing to renew
	// an add-on for; one that was left out before is renewed only by name
	renews := func(a *LineAddon) bool {
		return r.wants(a.ID) && own && u.PackageID != nil && u.ExpDate != nil && (a.EndsAt == nil || r.Only != nil && r.Agreed == nil)
	}
	short := false
	if r.IfPaid && r.Only == nil && r.Agreed == nil && r.Account != nil {
		var need, balance credit.Amount
		for i := range has {
			if renews(&has[i]) {
				need += credit.Amount(AddonPrice(int64(r.monthly(has[i].ID)), termDays(&has[i])))
			}
		}
		if need > 0 {
			if err := tx.QueryRow(ctx, `SELECT credits FROM admins WHERE id = $1 FOR UPDATE`, *r.Account).Scan(&balance); err != nil {
				return mapErr(err)
			}
			short = balance < need
		}
	}
	for i := range has {
		a := &has[i]
		if !renews(a) || short {
			end := EndedAddon{ID: a.ID, Name: a.Name}
			if renews(a) {
				end.Reason = "credits"
			}
			if oldExp != nil && oldExp.After(now) {
				at := *oldExp
				if a.EndsAt != nil && a.EndsAt.Before(at) {
					at = *a.EndsAt
				}
				end.At = &at
				if _, err := tx.Exec(ctx, `UPDATE line_addons SET ends_at = $3 WHERE user_id = $1 AND addon_id = $2`, u.ID, a.ID, at); err != nil {
					return err
				}
			} else if _, err := tx.Exec(ctx, `DELETE FROM line_addons WHERE user_id = $1 AND addon_id = $2`, u.ID, a.ID); err != nil {
				return err
			}
			r.Ended = append(r.Ended, end)
			continue
		}
		p := PaidAddon{ID: a.ID, Name: a.Name, Days: termDays(a)}
		p.Credits = credit.Amount(AddonPrice(int64(r.monthly(a.ID)), p.Days))
		if r.Agreed != nil {
			if p.Credits = 0; r.Account != nil {
				p.Credits = r.Agreed[a.ID]
			}
		}
		charge, err := chargeAddon(ctx, tx, &r.AddonPayer, u.ID, a.Name, p.Credits, p.Days)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE line_addons SET ends_at = NULL, charge_ids = charge_ids || array_remove(ARRAY[$3::bigint], 0)
			WHERE user_id = $1 AND addon_id = $2`, u.ID, a.ID, charge); err != nil {
			return err
		}
		r.Renewed = append(r.Renewed, p)
		r.Charged += p.Credits
	}
	return nil
}

// RenewalAddons is what renewing lines costs for their add-ons: the sum for
// the add-ons Prices knows (at those prices a month) over a term of days,
// and how many lines pay it. A line's own add-ons only; those that do not
// fit pkgID (0: each line's own package) are left out, as the renewal does.
func (s *Store) RenewalAddons(ctx context.Context, owners, ids []int64, pkgID, days int, prices map[int]credit.Amount, named bool) (total credit.Amount, lines int, err error) {
	rows, err := s.pool.Query(ctx, `
		SELECT u.id, la.addon_id, la.ends_at, u.exp_date
		  FROM users u JOIN line_addons la ON la.user_id = u.id JOIN packages p ON p.id = la.addon_id
		 WHERE u.id = ANY($1) AND ($2::bigint[] IS NULL OR u.owner_id = ANY($2)) AND u.exp_date IS NOT NULL
		   AND (la.ends_at IS NULL OR $4 AND la.ends_at > now())
		   AND EXISTS (SELECT 1 FROM user_bouquets o WHERE o.user_id = u.id)
		   AND (cardinality(p.fits_package_ids) = 0 OR COALESCE(NULLIF($3, 0), u.package_id) = ANY(p.fits_package_ids))
		 ORDER BY u.id`, ids, owners, pkgID, named)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	now := time.Now()
	var last int64
	for rows.Next() {
		var line int64
		var addon int
		var ends *time.Time
		var exp time.Time
		if err := rows.Scan(&line, &addon, &ends, &exp); err != nil {
			return 0, 0, err
		}
		monthly, ok := prices[addon]
		if !ok {
			continue
		}
		n := AddonTermDays(days, 0)
		if ends != nil {
			if exp.Before(now) {
				exp = now
			}
			n = addonDays(&LineAddon{EndsAt: ends}, exp.Add(time.Duration(days)*24*time.Hour), now)
		}
		if c := credit.Amount(AddonPrice(int64(monthly), n)); c > 0 {
			total += c
			if line != last {
				lines, last = lines+1, line
			}
		}
	}
	return total, lines, rows.Err()
}
