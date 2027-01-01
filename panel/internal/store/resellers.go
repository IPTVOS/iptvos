package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/jackc/pgx/v5"
)

// Resellers (K-243): one role, any depth. Where an account stands is its
// group (reseller_groups, with the rights) and its place in the tree
// (parent_id). The database keeps the tree free of cycles and a reseller's
// parent a reseller (migration 0205).

// RoleReseller is the role of every reseller account.
const RoleReseller = "reseller"

// The groups a fresh panel starts with (all of them can be renamed or deleted).
const (
	GroupMasterReseller = "Master Reseller"
	GroupReseller       = "Reseller"
	GroupSubreseller    = "Subreseller"
)

// IsResellerRole: a reseller account (not the team).
func IsResellerRole(role string) bool { return role == RoleReseller }

// ResellerGroup is a group of reseller accounts and the rights they get.
type ResellerGroup struct {
	ID        int                        `json:"id"`
	Name      string                     `json:"name"`
	Sort      int                        `json:"sort"`
	Color     string                     `json:"color"`
	Rights    map[string]json.RawMessage `json:"permissions"`
	Accounts  int                        `json:"accounts"` // accounts in the group
	CreatedAt time.Time                  `json:"created_at"`
}

const groupSelect = `SELECT g.id, g.name, g.sort, g.color, g.rights,
	(SELECT count(*) FROM admins a WHERE a.group_id = g.id), g.created_at FROM reseller_groups g`

func scanGroup(row interface{ Scan(...any) error }) (*ResellerGroup, error) {
	var g ResellerGroup
	if err := row.Scan(&g.ID, &g.Name, &g.Sort, &g.Color, &g.Rights, &g.Accounts, &g.CreatedAt); err != nil {
		return nil, mapErr(err)
	}
	if g.Rights == nil {
		g.Rights = map[string]json.RawMessage{}
	}
	return &g, nil
}

// ResellerGroups lists the groups in their order.
func (s *Store) ResellerGroups(ctx context.Context) ([]ResellerGroup, error) {
	rows, err := s.pool.Query(ctx, groupSelect+` ORDER BY g.sort, g.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ResellerGroup{}
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *g)
	}
	return out, rows.Err()
}

func (s *Store) ResellerGroupByID(ctx context.Context, id int) (*ResellerGroup, error) {
	return scanGroup(s.pool.QueryRow(ctx, groupSelect+` WHERE g.id = $1`, id))
}

// ResellerGroupByName finds a group by its name (case-insensitive).
func (s *Store) ResellerGroupByName(ctx context.Context, name string) (*ResellerGroup, error) {
	return scanGroup(s.pool.QueryRow(ctx, groupSelect+` WHERE lower(g.name) = lower($1) ORDER BY g.id LIMIT 1`, strings.TrimSpace(name)))
}

// DefaultResellerGroup is the group self-registered accounts get: preferred
// when it exists (0 = none), else Master Reseller, else the first group.
func (s *Store) DefaultResellerGroup(ctx context.Context, preferred int) (*ResellerGroup, error) {
	if preferred > 0 {
		if g, err := s.ResellerGroupByID(ctx, preferred); err == nil || !errors.Is(err, ErrNotFound) {
			return g, err
		}
	}
	return scanGroup(s.pool.QueryRow(ctx, groupSelect+` ORDER BY g.name <> $1, g.sort, g.id LIMIT 1`, GroupMasterReseller))
}

// GroupInput is a group to create or change.
type GroupInput struct {
	Name   string
	Sort   int
	Color  string
	Rights map[string]json.RawMessage
}

func (s *Store) CreateResellerGroup(ctx context.Context, in GroupInput) (*ResellerGroup, error) {
	var id int
	err := s.pool.QueryRow(ctx, `INSERT INTO reseller_groups (name, sort, color, rights) VALUES ($1, $2, $3, $4) RETURNING id`,
		strings.TrimSpace(in.Name), in.Sort, in.Color, in.Rights).Scan(&id)
	if err != nil {
		return nil, mapErr(err)
	}
	return s.ResellerGroupByID(ctx, id)
}

func (s *Store) UpdateResellerGroup(ctx context.Context, id int, in GroupInput) (*ResellerGroup, error) {
	if err := s.exec1(ctx, `UPDATE reseller_groups SET name = $2, sort = $3, color = $4, rights = $5 WHERE id = $1`,
		id, strings.TrimSpace(in.Name), in.Sort, in.Color, in.Rights); err != nil {
		return nil, err
	}
	return s.ResellerGroupByID(ctx, id)
}

// DeleteResellerGroup removes a group without accounts (ErrInvalidRef while
// accounts are in it) and drops it from the other groups' sub_groups.
func (s *Store) DeleteResellerGroup(ctx context.Context, id int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `DELETE FROM reseller_groups WHERE id = $1`, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `
		UPDATE reseller_groups SET rights = jsonb_set(rights, '{sub_groups}',
			COALESCE((SELECT jsonb_agg(x) FROM jsonb_array_elements(rights->'sub_groups') x WHERE x <> to_jsonb($1::int)), '[]'))
		 WHERE jsonb_typeof(rights->'sub_groups') = 'array'`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE admins SET rights_override = jsonb_set(rights_override, '{sub_groups}',
			COALESCE((SELECT jsonb_agg(x) FROM jsonb_array_elements(rights_override->'sub_groups') x WHERE x <> to_jsonb($1::int)), '[]'))
		 WHERE jsonb_typeof(rights_override->'sub_groups') = 'array'`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// MissingGroups returns the ids in ids that are no group.
func (s *Store) MissingGroups(ctx context.Context, ids []int) ([]int, error) {
	var out []int
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(array_agg(x), '{}') FROM unnest($1::int[]) x
		WHERE NOT EXISTS (SELECT 1 FROM reseller_groups g WHERE g.id = x)`, ids).Scan(&out)
	return out, err
}

// SetAccountGroup moves a reseller account into another group.
func (s *Store) SetAccountGroup(ctx context.Context, id int64, group int) error {
	return s.exec1(ctx, `UPDATE admins SET group_id = $2, updated_at = now() WHERE id = $1 AND role = 'reseller'`, id, group)
}

// ErrHasPlan: an account with an unlimited plan of its own is at the top of
// its tree.
var ErrHasPlan = errors.New("the account has an unlimited plan of its own")

// MoveAccount puts a reseller account, with everything below it, under
// another one (nil: the top). The prices the account above had set for it
// go. ErrInvalid: under itself or an account below it, or under no reseller;
// ErrHasPlan: it has a plan and would no longer be at the top.
func (s *Store) MoveAccount(ctx context.Context, id int64, parent *int64) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		// no plan begins meanwhile (StartPlan books on this row)
		var plan, same bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM account_plans p WHERE p.account_id = a.id), a.parent_id IS NOT DISTINCT FROM $2::bigint
			FROM admins a WHERE a.id = $1 AND a.role = 'reseller' FOR UPDATE OF a`, id, parent).Scan(&plan, &same)
		if err != nil {
			return mapErr(err)
		}
		if same {
			return nil
		}
		if plan && parent != nil {
			return ErrHasPlan
		}
		if _, err := tx.Exec(ctx, `UPDATE admins SET parent_id = $2, updated_at = now() WHERE id = $1`, id, parent); err != nil {
			return mapErr(err)
		}
		_, err = tx.Exec(ctx, `DELETE FROM reseller_prices WHERE account_id = $1`, id)
		return err
	})
}

// SetRightsOverride replaces the rights an account overrides (only the keys in o).
func (s *Store) SetRightsOverride(ctx context.Context, id int64, o map[string]json.RawMessage) error {
	if o == nil {
		o = map[string]json.RawMessage{}
	}
	return s.exec1(ctx, `UPDATE admins SET rights_override = $2, updated_at = now() WHERE id = $1 AND role = 'reseller'`, id, o)
}

// RightsChain returns the levels from the top of id's tree down to id
// (ResolveRights). Empty for a team account.
func (s *Store) RightsChain(ctx context.Context, id int64) ([]RightsLevel, error) {
	rows, err := s.pool.Query(ctx, `
		WITH RECURSIVE up AS (
			SELECT id, parent_id, group_id, rights_override, 0 AS depth FROM admins WHERE id = $1 AND role = 'reseller'
			UNION ALL
			SELECT a.id, a.parent_id, a.group_id, a.rights_override, up.depth + 1
			  FROM admins a JOIN up ON a.id = up.parent_id WHERE up.depth < 10000
		)
		SELECT COALESCE(g.rights, '{}'), up.rights_override FROM up
		  LEFT JOIN reseller_groups g ON g.id = up.group_id ORDER BY up.depth DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RightsLevel{}
	for rows.Next() {
		var l RightsLevel
		if err := rows.Scan(&l.Group, &l.Override); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// EffectiveRights are the rights account a has (a team account: all).
func (s *Store) EffectiveRights(ctx context.Context, a *Admin, d TrialDefaults) (Effective, error) {
	if a == nil || !IsResellerRole(a.Role) {
		return AllRights(d), nil
	}
	chain, err := s.RightsChain(ctx, a.ID)
	if err != nil {
		return Effective{}, err
	}
	return ResolveRights(chain, d), nil
}

// ---- prices (K-245) ------------------------------------------------------

// ResellerPrices returns the credit prices set for an account (package id → credits).
func (s *Store) ResellerPrices(ctx context.Context, accountID int64) (map[int]credit.Amount, error) {
	rows, err := s.pool.Query(ctx, `SELECT package_id, credits FROM reseller_prices WHERE account_id = $1`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]credit.Amount{}
	for rows.Next() {
		var p int
		var c credit.Amount
		if err := rows.Scan(&p, &c); err != nil {
			return nil, err
		}
		out[p] = c
	}
	return out, rows.Err()
}

// SetResellerPrices replaces the prices of an account (a package not in
// prices costs its own credits again).
func (s *Store) SetResellerPrices(ctx context.Context, accountID int64, prices map[int]credit.Amount) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM reseller_prices WHERE account_id = $1`, accountID); err != nil {
		return err
	}
	for pkg, credits := range prices {
		if _, err := tx.Exec(ctx, `INSERT INTO reseller_prices (account_id, package_id, credits) VALUES ($1, $2, $3)`,
			accountID, pkg, credits); err != nil {
			return mapErr(err)
		}
	}
	return tx.Commit(ctx)
}

// PriceFor is what a line of pkg costs account accountID in credits: the
// price its parent set, else the package's own credits.
func (s *Store) PriceFor(ctx context.Context, accountID int64, pkg *Package) (credit.Amount, error) {
	var c credit.Amount
	err := s.pool.QueryRow(ctx, `SELECT credits FROM reseller_prices WHERE account_id = $1 AND package_id = $2`, accountID, pkg.ID).Scan(&c)
	if errors.Is(err, pgx.ErrNoRows) {
		return pkg.Credits, nil
	}
	return c, err
}

// ---- the tree ------------------------------------------------------------

// SubtreeIDs returns the ids of every account below id (children and their
// children), not id itself.
func (s *Store) SubtreeIDs(ctx context.Context, id int64) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `
		WITH RECURSIVE t AS (
			SELECT id FROM admins WHERE parent_id = $1
			UNION ALL
			SELECT a.id FROM admins a JOIN t ON a.parent_id = t.id
		) SELECT id FROM t`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// IsAncestor reports whether ancestor is above id in the tree.
func (s *Store) IsAncestor(ctx context.Context, ancestor, id int64) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		WITH RECURSIVE up AS (
			SELECT parent_id FROM admins WHERE id = $2
			UNION ALL
			SELECT a.parent_id FROM admins a JOIN up ON a.id = up.parent_id
		) SELECT EXISTS (SELECT 1 FROM up WHERE parent_id = $1)`, ancestor, id).Scan(&ok)
	return ok, err
}

// AncestorIDs returns the accounts above id, nearest first.
func (s *Store) AncestorIDs(ctx context.Context, id int64) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `
		WITH RECURSIVE up AS (
			SELECT parent_id, 1 AS depth FROM admins WHERE id = $1
			UNION ALL
			SELECT a.parent_id, up.depth + 1 FROM admins a JOIN up ON a.id = up.parent_id
		) SELECT parent_id FROM up WHERE parent_id IS NOT NULL ORDER BY depth`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// MissingPackages returns the ids in ids that are no package.
func (s *Store) MissingPackages(ctx context.Context, ids []int) ([]int, error) {
	var out []int
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(array_agg(x), '{}') FROM unnest($1::int[]) x
		WHERE NOT EXISTS (SELECT 1 FROM packages p WHERE p.id = x)`, ids).Scan(&out)
	return out, err
}

// SellerPrices maps the enabled packages reseller account id may sell (its
// permission "packages") to what a line of each costs it (its price, else
// the package's credits; nothing on an unlimited plan). A missing account:
// none. For a reseller's storefront (what it lists and at which base).
func (s *Store) SellerPrices(ctx context.Context, id int64) (map[int]credit.Amount, error) {
	a, err := s.AdminByID(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return map[int]credit.Amount{}, nil
	}
	if err != nil {
		return nil, err
	}
	list, err := s.PackagesFor(ctx, a, TrialDefaults{})
	if err != nil {
		return nil, err
	}
	plan, err := s.PlanFor(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make(map[int]credit.Amount, len(list))
	for _, p := range list {
		if out[p.ID] = p.Credits; plan != nil {
			out[p.ID] = 0
		}
	}
	return out, nil
}

// PackagesFor lists the enabled packages account a may sell (its right
// "packages"), each with what a line costs it in Credits (its price, else the
// package's own), and its own tree's lines counted. A team account (nil too): every enabled package as it is.
func (s *Store) PackagesFor(ctx context.Context, a *Admin, d TrialDefaults) ([]Package, error) {
	list, err := s.ListPackages(ctx, true)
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
	lines, err := s.linesPerPackage(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	out := []Package{}
	for _, p := range list {
		if !eff.MayPackage(p.ID) {
			continue
		}
		p.LineCount = lines[p.ID]
		if c, ok := prices[p.ID]; ok {
			p.Credits = c
		}
		out = append(out, p)
	}
	return out, nil
}

// linesPerPackage counts the lines of an account and the accounts below it.
func (s *Store) linesPerPackage(ctx context.Context, account int64) (map[int]int, error) {
	sub, err := s.SubtreeIDs(ctx, account)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT package_id, count(*) FROM users WHERE owner_id = ANY($1) AND package_id IS NOT NULL GROUP BY 1`, append(sub, account))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]int{}
	for rows.Next() {
		var id, n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}
