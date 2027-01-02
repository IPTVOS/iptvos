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

// Admin is a panel account: the team (owner/admin/staff/viewer) or a
// reseller (any depth below another). (IPTV subscriptions are "lines", see User.)
type Admin struct {
	ID            int64             `json:"id"`
	Username      string            `json:"username"`
	Email         string            `json:"email"`
	PasswordHash  string            `json:"-"`
	Role          string            `json:"role"`
	Disabled      bool              `json:"disabled"`
	TOTPSecret    *string           `json:"-"` // encrypted
	TOTPEnabled   bool              `json:"totp_enabled"`
	TOTPLastStep  int64             `json:"-"`
	RecoveryCodes []string          `json:"-"` // hashes
	Lang          string            `json:"lang_preference"`
	LastLoginAt   *time.Time        `json:"last_login_at"`
	CreatedAt     time.Time         `json:"created_at"`
	ParentID      *int64            `json:"parent_id"`
	Credits       credit.Amount     `json:"credits"`
	DNS           string            `json:"dns"`
	Company       string            `json:"company"`
	Notes         string            `json:"-"` // the team's (NotesFor)
	EmailVerified bool              `json:"email_verified"`
	Permissions   map[string]string `json:"permissions"` // role "staff": area -> none | read | write
	// Branding under the reseller's own domain (DNS).
	BrandName    string `json:"brand_name"`
	BrandLogo    string `json:"brand_logo"`
	BrandColor   string `json:"brand_color"`
	BrandSupport string `json:"brand_support"`
	// CreditsLowAt: a line charge that takes the balance below it sends
	// credits.low (webhook and e-mail; 0 = off).
	CreditsLowAt credit.Amount `json:"credits_low_at"`
	// LinesPaused: no line of the account or of any account below it plays
	// (set by the account above or the team; see SuspendedAccounts).
	LinesPaused bool `json:"lines_paused"`
	// LinesPausedByStaff: the team paused them; only the team resumes them.
	LinesPausedByStaff bool `json:"lines_paused_by_staff"`
	// Reseller accounts: the group (rights) and the rights the account
	// overrides (only the keys set; see EffectiveRights).
	GroupID        *int                       `json:"group_id"`
	BrandRight     bool                       `json:"-"` // has the right "brand", it and every account above (MayBrand)
	GroupName      string                     `json:"group_name"`
	RightsOverride map[string]json.RawMessage `json:"permissions_override"`
	// The note of the reseller above about this account and who wrote it.
	ParentNotes   string `json:"-"`
	ParentNotesBy *int64 `json:"-"`
}

// NotesFor are the notes about the account that a viewer reads: the team its
// own, a reseller (viewer, its id) the one it wrote.
func (a *Admin) NotesFor(team bool, viewer int64) (notes, parentNotes string) {
	if team {
		return a.Notes, ""
	}
	if a.ParentNotesBy != nil && *a.ParentNotesBy == viewer {
		return "", a.ParentNotes
	}
	return "", ""
}

// IsStaff reports whether the account belongs to the panel operator.
func (a *Admin) IsStaff() bool {
	return a.Role == "owner" || a.Role == "admin" || a.Role == "viewer" || a.Role == "staff"
}

// adminColsNoBrand: the columns of scanAdmin but the last (BrandRight).
const adminColsNoBrand = `id, username, email, password, role, disabled, totp_secret, totp_enabled,
	totp_last_step, recovery_codes, lang_preference, last_login_at, created_at,
	parent_id, credits, dns, company, notes, email_verified, permissions,
	brand_name, brand_logo, brand_color, brand_support, credits_low_at, lines_paused, lines_paused_by_staff,
	group_id, COALESCE((SELECT g.name FROM reseller_groups g WHERE g.id = admins.group_id), ''), rights_override, parent_notes, parent_notes_by`

const adminCols = adminColsNoBrand + `, reseller_right(id, 'brand')`

// ownRightSQL is a yes/no permission of the account a as it sets it, its
// override, else its group's value (one level of reseller_right).
func ownRightSQL(a, k string) string {
	return `COALESCE(CASE WHEN jsonb_typeof(` + a + `.rights_override -> '` + k + `') = 'boolean' THEN (` + a + `.rights_override ->> '` + k + `')::boolean END,
		(SELECT CASE WHEN jsonb_typeof(g.rights -> '` + k + `') = 'boolean' THEN (g.rights ->> '` + k + `')::boolean END FROM reseller_groups g WHERE g.id = ` + a + `.group_id),
		false)`
}

func scanAdmin(row interface{ Scan(...any) error }) (*Admin, error) {
	var a Admin
	err := row.Scan(&a.ID, &a.Username, &a.Email, &a.PasswordHash, &a.Role, &a.Disabled, &a.TOTPSecret,
		&a.TOTPEnabled, &a.TOTPLastStep, &a.RecoveryCodes, &a.Lang, &a.LastLoginAt, &a.CreatedAt,
		&a.ParentID, &a.Credits, &a.DNS, &a.Company, &a.Notes, &a.EmailVerified, &a.Permissions,
		&a.BrandName, &a.BrandLogo, &a.BrandColor, &a.BrandSupport, &a.CreditsLowAt, &a.LinesPaused, &a.LinesPausedByStaff,
		&a.GroupID, &a.GroupName, &a.RightsOverride, &a.ParentNotes, &a.ParentNotesBy, &a.BrandRight)
	if err != nil {
		return nil, mapErr(err)
	}
	if a.Permissions == nil {
		a.Permissions = map[string]string{}
	}
	if a.RightsOverride == nil {
		a.RightsOverride = map[string]json.RawMessage{}
	}
	return &a, nil
}

// LastTeamLogin is the last sign-in of a team account (nil = none yet).
func (s *Store) LastTeamLogin(ctx context.Context) (*time.Time, error) {
	var at *time.Time
	err := s.pool.QueryRow(ctx, `SELECT max(last_login_at) FROM admins WHERE role IN ('owner', 'admin', 'viewer', 'staff')`).Scan(&at)
	return at, err
}

func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM admins WHERE role IN ('owner', 'admin', 'viewer', 'staff')`).Scan(&n)
	return n, err
}

func (s *Store) CountActiveOwners(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM admins WHERE role = 'owner' AND NOT disabled`).Scan(&n)
	return n, err
}

func (s *Store) AdminByID(ctx context.Context, id int64) (*Admin, error) {
	return scanAdmin(s.pool.QueryRow(ctx, `SELECT `+adminCols+` FROM admins WHERE id = $1`, id))
}

// AdminByLogin finds an account by username or e-mail (case-insensitive).
func (s *Store) AdminByLogin(ctx context.Context, login string) (*Admin, error) {
	login = strings.TrimSpace(login)
	return scanAdmin(s.pool.QueryRow(ctx, `SELECT `+adminCols+` FROM admins
		WHERE lower(username) = lower($1) OR email = lower($1) LIMIT 1`, login))
}

func (s *Store) AdminByEmail(ctx context.Context, email string) (*Admin, error) {
	return scanAdmin(s.pool.QueryRow(ctx, `SELECT `+adminCols+` FROM admins WHERE email = lower($1)`, strings.TrimSpace(email)))
}

// ListAdmins lists every account (root nil) or the accounts below root
// (its whole subtree). The permission "brand" of every account (MayBrand) is
// worked out in the same walk down the tree, not account by account
// (reseller_right walks up from each).
func (s *Store) ListAdmins(ctx context.Context, root *int64) ([]Admin, error) {
	rows, err := s.pool.Query(ctx, `
		WITH RECURSIVE down AS (
			-- the top-level resellers, or the accounts directly below root
			-- (with root's own permission, and that of the accounts above it)
			SELECT a.id AS eid, `+ownRightSQL("a", "brand")+` AND ($1::bigint IS NULL OR reseller_right($1, 'brand')) AS ebrand, 0 AS edepth
			  FROM admins a
			 WHERE CASE WHEN $1::bigint IS NULL THEN a.parent_id IS NULL AND a.role = 'reseller' ELSE a.parent_id = $1 END
			UNION ALL
			SELECT a.id, down.ebrand AND `+ownRightSQL("a", "brand")+`, down.edepth + 1
			  FROM admins a JOIN down ON a.parent_id = down.eid WHERE down.edepth < 10000
		)
		SELECT `+adminColsNoBrand+`, COALESCE(down.ebrand, false) FROM admins LEFT JOIN down ON down.eid = admins.id
		WHERE $1::bigint IS NULL OR down.eid IS NOT NULL ORDER BY id`, root)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Admin{}
	for rows.Next() {
		a, err := scanAdmin(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// ChildIDs returns the ids of an account's direct sub-accounts.
func (s *Store) ChildIDs(ctx context.Context, parentID int64) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM admins WHERE parent_id = $1`, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

type NewAdmin struct {
	Username, Email, PasswordHash, Role, Lang string
	ParentID                                  *int64
	Company, DNS                              string
	EmailVerified                             bool
	// GroupID: the group of a reseller account (nil: the default group,
	// DefaultResellerGroup); none for a team account.
	GroupID *int
}

func (s *Store) CreateAdmin(ctx context.Context, in NewAdmin) (*Admin, error) {
	return s.CreateAdminFor(ctx, in, 0)
}

// CreateAdminFor creates an account and books fee (0: none) from the
// credits of the account above it, the fee for a sub-reseller: both or
// neither (ErrInsufficientCredits when the balance is short).
func (s *Store) CreateAdminFor(ctx context.Context, in NewAdmin, fee credit.Amount) (*Admin, error) {
	group := in.GroupID
	if IsResellerRole(in.Role) && group == nil {
		g, err := s.DefaultResellerGroup(ctx, 0)
		if err != nil {
			return nil, err
		}
		group = &g.ID
	} else if !IsResellerRole(in.Role) {
		group = nil
	}
	var a *Admin
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var err error
		a, err = scanAdmin(tx.QueryRow(ctx, `
			INSERT INTO admins (username, email, password, role, lang_preference, parent_id, company, dns, email_verified, group_id)
			VALUES ($1, lower($2), $3, $4, $5, $6, $7, $8, $9, $10) RETURNING `+adminCols,
			in.Username, strings.TrimSpace(in.Email), in.PasswordHash, in.Role, in.Lang, in.ParentID, in.Company, in.DNS, in.EmailVerified, group))
		if err != nil || fee <= 0 || in.ParentID == nil {
			return err
		}
		_, err = book(ctx, tx, Booking{Account: *in.ParentID, Delta: -fee, Reason: "sub_fee", Note: a.Username,
			System: SysConsumption, ActorID: in.ParentID})
		return err
	})
	if err != nil {
		return nil, err
	}
	return a, nil
}

type AdminPatch struct {
	Username      *string
	Email         *string
	Role          *string
	Disabled      *bool
	Lang          *string
	DNS           *string
	Company       *string
	Notes         *string
	EmailVerified *bool
	BrandName     *string
	BrandLogo     *string
	BrandColor    *string
	BrandSupport  *string
	CreditsLowAt  *credit.Amount
	LinesPaused   *bool
	// LinesPausedByStaff is set together with LinesPaused (who set it).
	LinesPausedByStaff *bool
	// ParentNotes is set together with ParentNotesBy (the reseller above).
	ParentNotes   *string
	ParentNotesBy *int64
}

// SetNotes sets the note of the writer: the team's from notes, a reseller's
// own (by, its id) from parentNotes. The team has no parentNotes; notes sent
// by a reseller, which kept them there before 2.0.5, are its own as well.
func (p *AdminPatch) SetNotes(team bool, by int64, notes, parentNotes *string) {
	if team {
		p.Notes = notes
		return
	}
	if parentNotes == nil || (*parentNotes == "" && notes != nil) {
		parentNotes = notes
	}
	if parentNotes != nil {
		p.ParentNotes, p.ParentNotesBy = parentNotes, &by
	}
}

func (s *Store) UpdateAdmin(ctx context.Context, id int64, p AdminPatch) (*Admin, error) {
	return scanAdmin(s.pool.QueryRow(ctx, `
		UPDATE admins SET
			email = COALESCE(lower($2), email),
			role = COALESCE($3, role),
			disabled = COALESCE($4, disabled),
			lang_preference = COALESCE($5, lang_preference),
			dns = COALESCE($6, dns),
			company = COALESCE($7, company),
			notes = COALESCE($8, notes),
			email_verified = COALESCE($9, email_verified),
			brand_name = COALESCE($10, brand_name),
			brand_logo = COALESCE($11, brand_logo),
			brand_color = COALESCE($12, brand_color),
			brand_support = COALESCE($13, brand_support),
			username = COALESCE($14, username),
			credits_low_at = COALESCE($15, credits_low_at),
			lines_paused = COALESCE($16, lines_paused),
			lines_paused_by_staff = COALESCE($17, lines_paused_by_staff),
			parent_notes = COALESCE($18, parent_notes),
			parent_notes_by = COALESCE($19, parent_notes_by),
			updated_at = now()
		WHERE id = $1 RETURNING `+adminCols, id, p.Email, p.Role, p.Disabled, p.Lang, p.DNS, p.Company, p.Notes, p.EmailVerified,
		p.BrandName, p.BrandLogo, p.BrandColor, p.BrandSupport, p.Username, p.CreditsLowAt, p.LinesPaused, p.LinesPausedByStaff, p.ParentNotes, p.ParentNotesBy))
}

func (s *Store) SetAdminPassword(ctx context.Context, id int64, hash string) error {
	return s.exec1(ctx, `UPDATE admins SET password = $2, password_set_at = now(), updated_at = now() WHERE id = $1`, id, hash)
}

// ReplaceAdminPassword sets the password only while it is still old; ErrNotFound otherwise.
func (s *Store) ReplaceAdminPassword(ctx context.Context, id int64, old, hash string) error {
	return s.exec1(ctx, `UPDATE admins SET password = $3, password_set_at = now(), updated_at = now() WHERE id = $1 AND password = $2`, id, old, hash)
}

// AdminPasswordSet: the password was set since 2.0.4.
func (s *Store) AdminPasswordSet(ctx context.Context, id int64) (set bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT password_set_at IS NOT NULL FROM admins WHERE id = $1`, id).Scan(&set)
	return set, err
}

// SetAdminTOTP stores (or clears, when secret is nil) the 2FA configuration.
func (s *Store) SetAdminTOTP(ctx context.Context, id int64, secret *string, enabled bool, codeHashes []string) error {
	if codeHashes == nil {
		codeHashes = []string{}
	}
	return s.exec1(ctx, `UPDATE admins SET totp_secret = $2, totp_enabled = $3, recovery_codes = $4,
		totp_last_step = 0, updated_at = now() WHERE id = $1`, id, secret, enabled, codeHashes)
}

// ClaimTOTPStep records a used TOTP time step; false means it (or a later one)
// was already used, i.e. a replayed code.
func (s *Store) ClaimTOTPStep(ctx context.Context, id, step int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE admins SET totp_last_step = $2 WHERE id = $1 AND totp_last_step < $2`, id, step)
	return err == nil && tag.RowsAffected() == 1, err
}

// UseRecoveryCode consumes a recovery code hash; false if it is not valid.
func (s *Store) UseRecoveryCode(ctx context.Context, id int64, hash string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE admins SET recovery_codes = array_remove(recovery_codes, $2)
		WHERE id = $1 AND $2 = ANY(recovery_codes)`, id, hash)
	return err == nil && tag.RowsAffected() == 1, err
}

func (s *Store) TouchAdminLogin(ctx context.Context, id int64) {
	_, _ = s.pool.Exec(ctx, `UPDATE admins SET last_login_at = now() WHERE id = $1`, id)
}

// DeleteAdmin removes an account. Accounts that still have sub-accounts
// cannot be deleted (ErrInvalidRef); their lines become unowned.
// DeleteAdmin deletes an account; a remaining balance is booked out first
// (the ledger keeps the account's history).
func (s *Store) DeleteAdmin(ctx context.Context, id int64, actorID *int64) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		if err := closeAccountTx(ctx, tx, id, actorID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM admins WHERE id = $1`, id)
		if err != nil {
			return mapErr(err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) exec1(ctx context.Context, sql string, args ...any) error {
	tag, err := s.pool.Exec(ctx, sql, args...)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// EffectiveDNS is the base URL used for an account's lines: its own DNS (if
// it may brand itself), or the nearest such DNS above it. "" means the panel default.
func (s *Store) EffectiveDNS(ctx context.Context, accountID int64) (string, error) {
	var dns string
	err := s.pool.QueryRow(ctx, `
		WITH RECURSIVE up AS (
			SELECT id, parent_id, dns, `+mayBrandSQL("")+` AS may, 0 AS depth FROM admins WHERE id = $1
			UNION ALL
			SELECT a.id, a.parent_id, a.dns, `+mayBrandSQL("a.")+`, up.depth + 1 FROM admins a JOIN up ON a.id = up.parent_id
		) SELECT dns FROM up WHERE may AND dns <> '' ORDER BY depth LIMIT 1`, accountID).Scan(&dns)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return dns, err
}

// SetAdminPermissions replaces the area rights of a staff account.
func (s *Store) SetAdminPermissions(ctx context.Context, id int64, perms map[string]string) error {
	if perms == nil {
		perms = map[string]string{}
	}
	tag, err := s.pool.Exec(ctx, `UPDATE admins SET permissions = $2 WHERE id = $1`, id, perms)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Branded is a reseller with its own domain and branding.
type Branded struct {
	AccountID int64
	DNS       string
	Name      string
	Logo      string
	Color     string
	Support   string
}

// BrandedResellers lists the enabled reseller accounts with their own domain
// and the brand shown under it: their own, or the nearest one above (an
// account below without its own domain runs under the domain above it).
// InChain reports whether ancestor is id itself or one of its parents.
func (s *Store) InChain(ctx context.Context, ancestor, id int64) bool {
	var ok bool
	err := s.pool.QueryRow(ctx, `WITH RECURSIVE up AS (SELECT id, parent_id FROM admins WHERE id = $2
		UNION ALL SELECT a.id, a.parent_id FROM admins a JOIN up ON a.id = up.parent_id) SELECT EXISTS (SELECT 1 FROM up WHERE id = $1)`, ancestor, id).Scan(&ok)
	return err == nil && ok
}

// APIAllowedChain reports whether the account and every account above it
// have the permission "api" (their group's value or their override): taking
// it from an account also stops the keys of the accounts below it.
func (s *Store) APIAllowedChain(ctx context.Context, id int64) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT reseller_right($1, 'api')`, id).Scan(&ok)
	return ok, err
}

func (s *Store) BrandedResellers(ctx context.Context) ([]Branded, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT a.id, a.dns, COALESCE(b.brand_name, ''), COALESCE(b.brand_logo, ''), COALESCE(b.brand_color, ''), COALESCE(b.brand_support, '')
		  FROM admins a
		  LEFT JOIN LATERAL (
			WITH RECURSIVE up AS (
				SELECT x.id, x.parent_id, x.brand_name, x.brand_logo, x.brand_color, x.brand_support,
				       `+mayBrandSQL("x.")+` AS may, 0 AS depth FROM admins x WHERE x.id = a.id
				UNION ALL
				SELECT y.id, y.parent_id, y.brand_name, y.brand_logo, y.brand_color, y.brand_support,
				       `+mayBrandSQL("y.")+`, up.depth + 1 FROM admins y JOIN up ON y.id = up.parent_id
			) SELECT brand_name, brand_logo, brand_color, brand_support FROM up WHERE may AND brand_name <> '' ORDER BY depth LIMIT 1
		  ) b ON true
		 WHERE a.role = 'reseller' AND NOT a.disabled AND a.dns <> ''
		   AND `+mayBrandSQL("a."))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Branded
	for rows.Next() {
		var b Branded
		if err := rows.Scan(&b.AccountID, &b.DNS, &b.Name, &b.Logo, &b.Color, &b.Support); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
