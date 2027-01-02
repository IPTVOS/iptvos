package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
)

// A package carries defaults for the access rules of its lines: the
// countries and apps (user agents) a line may be used from, the ISP lock and
// the exemption from the VPN block; and for how a line is served: the stream
// server its viewers go to first, the output formats its players may ask for
// and what happens when all its connections are in use (linedelivery.go).
//
//	a line is made      it takes its package's defaults for every rule its
//	                    maker did not give (createUserTx: every way a line is
//	                    made ends there)
//	a rule is edited    given another value on the line, it is the line's own
//	                    from then on (updateUser)
//	another package     the line takes the new package's defaults for the
//	                    rules it has none of its own for; a renewal with the
//	                    package it has changes nothing (followPackageRules)
//	defaults change     the package's lines keep what they have until the
//	                    operator applies them (ApplyPackageRules), and then
//	                    only the rules a line has none of its own for change
//
// users.package_rules holds the rules a line has no value of its own for.
// (How a line is served, linedelivery.go, is kept the same way in
// users.package_delivery; User.PackageRules names both.)
//
// A MAG line never takes a package's apps: its box signs in with the user
// agent of the box, which no list of apps names. For a MAG line the
// package's default is "any app" (pkgApps), on every one of the ways above.

// LineRules are the access rules a package gives its lines.
type LineRules struct {
	AllowedCountries []string `json:"allowed_countries"` // ISO codes (empty = any)
	AllowedUAs       []string `json:"allowed_uas"`       // user agent substrings (empty = any)
	ISPLock          bool     `json:"isp_lock"`
	AllowVPN         bool     `json:"allow_vpn"`
	// How the line is served (linedelivery.go).
	PreferServer int      `json:"prefer_server"` // a stream server (0 = none)
	OutFormats   []string `json:"out_formats"`   // OutFormats (empty = all)
	ConnRule     string   `json:"conn_rule"`     // ConnRules
}

// The rules by their names in users.package_rules.
const (
	RuleCountries = "countries"
	RuleApps      = "apps"
	RuleISPLock   = "isp_lock"
	RuleVPN       = "vpn"
	RuleServer    = "server"
	RuleFormats   = "formats"
	RuleConn      = "conn_rule"
)

// RuleKeys are the rules a line can have from its package.
var RuleKeys = []string{RuleCountries, RuleApps, RuleISPLock, RuleVPN, RuleServer, RuleFormats, RuleConn}

// PackageLineKinds are the values of a package's line_kinds.
var PackageLineKinds = []string{"all", "line", "mag"}

// AllowsKind reports whether the package is for lines of kind (line or mag).
func (p *Package) AllowsKind(kind string) bool {
	return p.LineKinds == "" || p.LineKinds == "all" || p.LineKinds == kind
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for _, v := range a {
		if !slices.Contains(b, v) {
			return false
		}
	}
	return true
}

// startLineRules gives a new line its package's defaults for the rules its
// maker did not give and notes which rules it has from the package. A line
// without a package follows for what it has no value for.
func startLineRules(ctx context.Context, tx pgx.Tx, u *User, in NewUser) (*User, error) {
	var def LineRules
	if in.PackageID != nil {
		err := tx.QueryRow(ctx, `SELECT allowed_countries, allowed_uas, isp_lock, allow_vpn, COALESCE(prefer_server, 0), out_formats, conn_rule
			FROM packages WHERE id = $1`, *in.PackageID).
			Scan(&def.AllowedCountries, &def.AllowedUAs, &def.ISPLock, &def.AllowVPN, &def.PreferServer, &def.OutFormats, &def.ConnRule)
		if err != nil {
			return nil, mapErr(err)
		}
	}
	if def.ConnRule == "" {
		def.ConnRule = ConnRefuse // no package
	}
	if u.Kind == "mag" {
		def.AllowedUAs = nil // a box is no app (see above)
	}
	take := in.PackageID != nil && !in.OwnRules
	now := LineRules{AllowedCountries: u.AllowedCountries, AllowedUAs: u.AllowedUAs, ISPLock: u.ISPLock, AllowVPN: u.AllowVPN,
		PreferServer: u.PreferServer, OutFormats: u.OutFormats, ConnRule: u.ConnRule}
	if take && in.AllowedCountries == nil {
		now.AllowedCountries = def.AllowedCountries
	}
	if take && in.AllowedUAs == nil {
		now.AllowedUAs = def.AllowedUAs
	}
	if take && (in.Also == nil || in.Also.ISPLock == nil) {
		now.ISPLock = def.ISPLock
	}
	if take && (in.Also == nil || in.Also.AllowVPN == nil) {
		now.AllowVPN = def.AllowVPN
	}
	if take && (in.Also == nil || in.Also.PreferServer == nil) {
		now.PreferServer = def.PreferServer
	}
	if take && (in.Also == nil || in.Also.OutFormats == nil) {
		now.OutFormats = def.OutFormats
	}
	if take && (in.Also == nil || in.Also.ConnRule == nil) {
		now.ConnRule = def.ConnRule
	}
	follows := []string{}
	if sameSet(now.AllowedCountries, def.AllowedCountries) {
		follows = append(follows, RuleCountries)
	}
	if sameSet(now.AllowedUAs, def.AllowedUAs) {
		follows = append(follows, RuleApps)
	}
	if now.ISPLock == def.ISPLock {
		follows = append(follows, RuleISPLock)
	}
	if now.AllowVPN == def.AllowVPN {
		follows = append(follows, RuleVPN)
	}
	if now.PreferServer == def.PreferServer {
		follows = append(follows, RuleServer)
	}
	if sameSet(now.OutFormats, def.OutFormats) {
		follows = append(follows, RuleFormats)
	}
	if now.ConnRule == def.ConnRule {
		follows = append(follows, RuleConn)
	}
	if sameSet(now.AllowedCountries, u.AllowedCountries) && sameSet(now.AllowedUAs, u.AllowedUAs) && now.ISPLock == u.ISPLock &&
		now.AllowVPN == u.AllowVPN && now.PreferServer == u.PreferServer && sameSet(now.OutFormats, u.OutFormats) && now.ConnRule == u.ConnRule &&
		sameSet(follows, u.PackageRules) {
		return u, nil
	}
	return scanUser(tx.QueryRow(ctx, `UPDATE users SET allowed_countries = COALESCE($2::text[], '{}'), allowed_uas = COALESCE($3::text[], '{}'),
		isp_lock = $4, allow_vpn = $5, package_rules = ARRAY(SELECT x FROM unnest($6::text[]) x WHERE x <> ALL('{server,formats,conn_rule}')),
		package_delivery = ARRAY(SELECT x FROM unnest($6::text[]) x WHERE x = ANY('{server,formats,conn_rule}')), prefer_server = NULLIF($7::int, 0), out_formats = COALESCE($8::text[], '{}'),
		conn_rule = $9 WHERE id = $1 RETURNING `+userCols,
		u.ID, now.AllowedCountries, now.AllowedUAs, now.ISPLock, now.AllowVPN, follows, now.PreferServer, now.OutFormats, now.ConnRule))
}

// pkgApps: the apps package p gives line u – none for a MAG line.
const pkgApps = `(CASE WHEN u.kind = 'mag' THEN '{}'::text[] ELSE p.allowed_uas END)`

// rulesFromPackage is the SET list that gives lines u the defaults of
// package p for the rules they have none of their own for. An ISP lock that
// goes off forgets its provider, like on a single line. Readers of
// updated_since see the line.
const rulesFromPackage = `
	allowed_countries = CASE WHEN 'countries' = ANY(u.package_rules) THEN p.allowed_countries ELSE u.allowed_countries END,
	allowed_uas       = CASE WHEN 'apps' = ANY(u.package_rules) THEN ` + pkgApps + ` ELSE u.allowed_uas END,
	isp_lock          = CASE WHEN 'isp_lock' = ANY(u.package_rules) THEN p.isp_lock ELSE u.isp_lock END,
	isp_asn           = CASE WHEN 'isp_lock' = ANY(u.package_rules) AND NOT p.isp_lock THEN 0 ELSE u.isp_asn END,
	isp_name          = CASE WHEN 'isp_lock' = ANY(u.package_rules) AND NOT p.isp_lock THEN '' ELSE u.isp_name END,
	allow_vpn         = CASE WHEN 'vpn' = ANY(u.package_rules) THEN p.allow_vpn ELSE u.allow_vpn END,
	prefer_server     = CASE WHEN 'server' = ANY(u.package_delivery) THEN p.prefer_server ELSE u.prefer_server END,
	out_formats       = CASE WHEN 'formats' = ANY(u.package_delivery) THEN p.out_formats ELSE u.out_formats END,
	conn_rule         = CASE WHEN 'conn_rule' = ANY(u.package_delivery) THEN p.conn_rule ELSE u.conn_rule END,
	updated_at        = now()`

// rulesDiffer: a line u has a rule from its package p that is not the
// package's default (any more).
const rulesDiffer = `(
	('countries' = ANY(u.package_rules) AND NOT (u.allowed_countries <@ p.allowed_countries AND u.allowed_countries @> p.allowed_countries))
	OR ('apps' = ANY(u.package_rules) AND NOT (u.allowed_uas <@ ` + pkgApps + ` AND u.allowed_uas @> ` + pkgApps + `))
	OR ('isp_lock' = ANY(u.package_rules) AND u.isp_lock <> p.isp_lock)
	OR ('vpn' = ANY(u.package_rules) AND u.allow_vpn <> p.allow_vpn)
	OR ('server' = ANY(u.package_delivery) AND u.prefer_server IS DISTINCT FROM p.prefer_server)
	OR ('formats' = ANY(u.package_delivery) AND NOT (u.out_formats <@ p.out_formats AND u.out_formats @> p.out_formats))
	OR ('conn_rule' = ANY(u.package_delivery) AND u.conn_rule <> p.conn_rule))`

// rulesOwn: a line u has a rule of its own that is not its package p's default.
const rulesOwn = `(
	(NOT 'countries' = ANY(u.package_rules) AND NOT (u.allowed_countries <@ p.allowed_countries AND u.allowed_countries @> p.allowed_countries))
	OR (NOT 'apps' = ANY(u.package_rules) AND NOT (u.allowed_uas <@ ` + pkgApps + ` AND u.allowed_uas @> ` + pkgApps + `))
	OR (NOT 'isp_lock' = ANY(u.package_rules) AND u.isp_lock <> p.isp_lock)
	OR (NOT 'vpn' = ANY(u.package_rules) AND u.allow_vpn <> p.allow_vpn)
	OR (NOT 'server' = ANY(u.package_delivery) AND u.prefer_server IS DISTINCT FROM p.prefer_server)
	OR (NOT 'formats' = ANY(u.package_delivery) AND NOT (u.out_formats <@ p.out_formats AND u.out_formats @> p.out_formats))
	OR (NOT 'conn_rule' = ANY(u.package_delivery) AND u.conn_rule <> p.conn_rule))`

// followPackageRules: a line that moves to another package takes that
// package's defaults for the rules it has none of its own for. With the
// package it has (a renewal) nothing changes. Called before package_id is
// written, in its transaction.
func followPackageRules(ctx context.Context, tx pgx.Tx, id int64, pkgID int) error {
	_, err := tx.Exec(ctx, `UPDATE users u SET`+rulesFromPackage+`
		FROM packages p WHERE u.id = $1 AND p.id = $2 AND u.package_id IS DISTINCT FROM $2 AND `+rulesDiffer, id, pkgID)
	return err
}

// RulesApplied is what applying a package's defaults to its lines does.
type RulesApplied struct {
	Lines     int `json:"lines"`     // the lines of the package
	Change    int `json:"change"`    // get a default they do not have yet
	ByHand    int `json:"by_hand"`   // keep a rule of their own that differs from the defaults
	Unchanged int `json:"unchanged"` // have all of it already
	// Changed are the lines that changed (not in the JSON): their cached
	// profiles are dropped.
	Changed []User `json:"-"`
}

// PackageRulesPreview counts what ApplyPackageRules would do.
func (s *Store) PackageRulesPreview(ctx context.Context, pkgID int) (*RulesApplied, error) {
	return packageRulesCount(ctx, s.pool, pkgID)
}

func packageRulesCount(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, pkgID int) (*RulesApplied, error) {
	var out RulesApplied
	var found bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM packages WHERE id = $1),
			count(u.id), count(u.id) FILTER (WHERE `+rulesDiffer+`), count(u.id) FILTER (WHERE `+rulesOwn+`),
			count(u.id) FILTER (WHERE NOT `+rulesDiffer+` AND NOT `+rulesOwn+`)
		FROM packages p JOIN users u ON u.package_id = p.id WHERE p.id = $1`, pkgID).Scan(&found, &out.Lines, &out.Change, &out.ByHand, &out.Unchanged)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	return &out, nil
}

// ApplyPackageRules gives the lines of a package its defaults of now for the
// rules they have none of their own for. A rule somebody set on a line stays.
func (s *Store) ApplyPackageRules(ctx context.Context, pkgID int) (*RulesApplied, error) {
	var out *RulesApplied
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		// the package's defaults stay as they are while its lines are counted
		// and changed; lines can be made with it meanwhile
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM packages WHERE id = $1 FOR NO KEY UPDATE`, pkgID).Scan(&one); err != nil {
			return mapErr(err)
		}
		var err error
		if out, err = packageRulesCount(ctx, tx, pkgID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE users u SET`+rulesFromPackage+`
			FROM packages p WHERE p.id = $1 AND u.package_id = p.id AND `+rulesDiffer+` RETURNING u.id, u.username`, pkgID)
		if err != nil {
			return err
		}
		defer rows.Close()
		out.Changed = out.Changed[:0]
		for rows.Next() {
			var u User
			if err := rows.Scan(&u.ID, &u.Username); err != nil {
				return err
			}
			out.Changed = append(out.Changed, u)
		}
		out.Change = len(out.Changed)
		return rows.Err()
	})
	return out, err
}

// LineRuleState is a line's access rules as a mass edit compares them.
type LineRuleState struct {
	ID               int64
	Kind             string
	AllowedIPs       []string
	AllowedCountries []string
	AllowedUAs       []string
	ISPLock          bool
	ISPASN           int64
	AllowVPN         bool
	PreferServer     int
	OutFormats       []string
	ConnRule         string
}

// LineRuleStates are the access rules of the lines ids of the owners (nil =
// any owner's).
func (s *Store) LineRuleStates(ctx context.Context, owners, ids []int64) ([]LineRuleState, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, kind, allowed_ips, allowed_countries, allowed_uas, isp_lock, isp_asn, allow_vpn,
		COALESCE(prefer_server, 0), out_formats, conn_rule FROM users
		WHERE id = ANY($2) AND ($1::bigint[] IS NULL OR owner_id = ANY($1))`, owners, ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[LineRuleState])
}

// SameRules reports whether two rule lists hold the same entries.
func SameRules(a, b []string) bool { return sameSet(a, b) }
