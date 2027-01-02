// Package store is the PostgreSQL repository layer.
package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound   = errors.New("not found")
	ErrConflict   = errors.New("conflict")
	ErrInvalidRef = errors.New("invalid reference") // foreign key points nowhere
	ErrInvalid    = errors.New("invalid value")     // CHECK constraint violated
	// A line's username or billing id (external_ref) is used by another
	// line. Both are ErrConflict too.
	ErrUsernameTaken    = fmt.Errorf("%w: username taken", ErrConflict)
	ErrExternalRefTaken = fmt.Errorf("%w: external_ref taken", ErrConflict)
	// ErrChangedMeanwhile: what the caller read was changed by another before it wrote.
	ErrChangedMeanwhile = fmt.Errorf("%w: changed meanwhile", ErrConflict)
)

type User struct {
	ID                int64      `json:"id"`
	Username          string     `json:"username"`
	PasswordHash      string     `json:"password_hash"`
	Status            string     `json:"status"`
	ExpDate           *time.Time `json:"exp_date"`
	MaxConnections    int        `json:"max_connections"`
	ActiveConnections int        `json:"active_connections"`
	LangPreference    string     `json:"lang_preference"`
	IsTrial           bool       `json:"is_trial"`
	CreatedAt         time.Time  `json:"created_at"`
	OwnerID           *int64     `json:"owner_id"`     // panel account that owns the line (nil = operator)
	PasswordEnc       *string    `json:"password_enc"` // AES-GCM sealed plaintext, for showing M3U links
	PackageID         *int       `json:"package_id"`
	RestreamPackageID *int       `json:"restream_package_id"` // restream lines (kind restream) instead of a package
	ExtraConnections  int        `json:"extra_connections"`   // bought on top of the package (shop)
	Notes             string     `json:"notes"`
	AdultMode         string     `json:"adult_mode"`        // allow | pin | hide
	AdultPinHash      string     `json:"adult_pin_hash"`    // cached with the profile, like the password hash
	AllowedIPs        []string   `json:"allowed_ips"`       // IPs / CIDRs (empty = any)
	AllowedCountries  []string   `json:"allowed_countries"` // ISO codes (empty = any)
	AllowedUAs        []string   `json:"allowed_uas"`       // user agent substrings (empty = any)
	Kind              string     `json:"kind"`              // line | mag (only its set-top boxes)
	CustomerID        *int64     `json:"customer_id"`       // customer account the line belongs to
	PortalToken       string     `json:"portal_token"`      // MAG lines: secret of the line's own portal URL /s/<token>/c/
	// Network rules: ISP lock (the provider of the first use, 0 = not yet
	// known) and the exemption from the VPN / data centre block.
	ISPLock  bool   `json:"isp_lock"`
	ISPASN   int64  `json:"isp_asn"`
	ISPName  string `json:"isp_name"`
	AllowVPN bool   `json:"allow_vpn"`
	// ExternalRef: the billing system's id of the line (a WHMCS service id),
	// unique per owning account ("" = none).
	ExternalRef string `json:"external_ref"`
	// UpdatedAt: the last change of what a billing system compares (status,
	// expiry, package, connections, password, set-top boxes …; kept by a
	// trigger, migration 0140).
	UpdatedAt time.Time `json:"updated_at"`
	// PlayScheme (#192): the playback address its players get – auto (by
	// the player), https or http (package playscheme).
	PlayScheme string `json:"play_scheme"`
	// ParentPin: the parental PIN a MAG line's box gets ("" = 0000).
	ParentPin string `json:"parent_pin"`
	// StartHours: a line made with an activation code that nobody has played
	// yet: the hours it gets when that happens; ExpDate is the day by which it
	// has to (linecodes.go). nil: an ordinary line.
	StartHours *int `json:"start_hours"`
	// StartedAt is when the time of such a line began (nil: an ordinary line).
	StartedAt *time.Time `json:"started_at"`
	// VODLanguage: the content language of the line ("" = its bouquets',
	// then the player's). VODListing: how its players list films and series
	// ("" = the panel's setting, VODListings).
	VODLanguage string `json:"vod_language"`
	VODListing  string `json:"vod_listing"`
	// The age lock (0340): players that can ask for the line's PIN hide
	// the titles rated AgePin or above until then (0 = off), with AgeUnrated also
	// those without a rating; with AgeLeaveOut the players that cannot ask do
	// not list those titles.
	AgePin      int  `json:"age_pin"`
	AgeUnrated  bool `json:"age_unrated"`
	AgeLeaveOut bool `json:"age_leave_out"`
	// PackageRules: the access rules the line has no value of its own for
	// (RuleKeys); they follow its package (linerules.go).
	PackageRules []string `json:"package_rules"`
	// How the line is served (linedelivery.go): the stream server its viewers
	// go to first (0 = none), the output formats its players may ask for
	// (empty = all) and the rule when all its connections are in use.
	PreferServer int      `json:"prefer_server"`
	OutFormats   []string `json:"out_formats"`
	ConnRule     string   `json:"conn_rule"`
}

type Stream struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Slug         string    `json:"stream_slug"`
	SourceURL    string    `json:"source_url"`
	StreamType   string    `json:"stream_type"`
	CategoryID   *int      `json:"category_id"`
	CategoryName string    `json:"category_name"` // primary (first) category
	CategoryIDs  []int     `json:"category_ids"`  // every category, primary first
	LogoURL      string    `json:"logo_url"`
	EPGChannelID string    `json:"epg_channel_id"`
	SortOrder    int       `json:"sort_order"`
	Enabled      bool      `json:"enabled"`
	CreatedAt    time.Time `json:"created_at"`
	IsAdult      bool      `json:"is_adult"` // any of its categories is marked adult
	ProviderID   *int64    `json:"provider_id"`
	Notes        string    `json:"notes"`
	ArchiveDays  int       `json:"archive_days"` // catch-up days (0 = off)
	// EPGOffset shifts this channel's guide (minutes), e.g. for a +1 channel.
	EPGOffset int `json:"epg_offset"`
	// Delivery overrides the settings' defaults for this channel.
	Delivery StreamDelivery `json:"delivery"`
	// NameSync: the name follows the provider's playlist (title sync).
	NameSync bool `json:"name_sync"`
	// RestartSchedule: automatic restarts of the ingest; RestartLastAt is the last one.
	RestartSchedule RestartSchedule `json:"restart_schedule"`
	RestartLastAt   *time.Time      `json:"restart_last_at"`
	// Request headers for the main source (from the playlist; "" = the provider's user agent / none).
	SourceUserAgent string `json:"source_user_agent"`
	SourceReferer   string `json:"source_referer"`
	// SourceHeaders: more request headers (Cookie, X-…), sent by the 2.0 stream servers to the sources on the main source's host.
	SourceHeaders map[string]string `json:"source_headers"`
	// SourceHLSMaxBandwidth: the main source's highest HLS variant bandwidth for the 2.0 stream servers (bits/s; nil: the highest).
	SourceHLSMaxBandwidth *int64 `json:"source_hls_max_bandwidth"`
	// StoppedAt: stopped from the panel and not started since (nil: not stopped). A stopped channel
	// does not start: no always-on path, the source lookup refuses it (Store.SetStreamStopped).
	StoppedAt *time.Time `json:"stopped_at"`
	// EngineOptions: the channel's settings of plan §8 (channel_options.go).
	EngineOptions ChannelOptions `json:"engine_options"`
	// Episode: a VOD stream that is a series episode by its name (set by the admin list).
	Episode bool `json:"episode,omitempty"`
	// EPGLanguage: the language its guide is shown in, of those the panel
	// keeps ("" = its category's; guide.go).
	EPGLanguage string `json:"epg_language"`
	// GuideFill: its category fills the guide of channels without one with a
	// placeholder programme (hours a block; 0 = no).
	GuideFill int `json:"-"`
	// Radio: a live channel that is a radio station (sound, no picture).
	Radio bool `json:"radio"`
	// RunMode: a live channel's mode, live | on_demand | stopped (runmode.go);
	// RunHeld: why it runs all the time and cannot be on demand, catchup | push ("" = it can).
	RunMode string `json:"run_mode,omitempty"`
	RunHeld string `json:"run_held,omitempty"`
	// RunState, RunReason: what it does now on the stream servers
	// (streamlink.RunStates; set by the admin API).
	RunState  string `json:"run_state,omitempty"`
	RunReason string `json:"run_reason,omitempty"`
}

// StreamDelivery: a channel's own output formats ("" = the default of
// Settings › Streaming, settings.DeliveryFor).
type StreamDelivery struct {
	// Direct (VOD streams): moved into the library, the title keeps playing
	// from its source directly (vodmovies.go); a VOD stream itself always
	// sends the player to its source.
	Direct   bool   `json:"direct,omitempty"`
	TSOutput string `json:"ts_output,omitempty"` // ts | hls
	HLSMode  string `json:"hls_mode,omitempty"`  // hls | llhls
	// ServerIDs (VOD streams): the stream servers the film or episode plays
	// through, given by its import (none: the main server); its title in the
	// library keeps them (vod_files.server_ids).
	ServerIDs []int `json:"server_ids,omitempty"`
}

// GuideKey is EPGKey for those who are not a viewer's player (a module's
// app, the API of the panel's owner): "" for a channel without a guide, also
// where players get a placeholder programme under an id made for it.
func (st *Stream) GuideKey() string {
	if st.EPGChannelID == "" {
		return ""
	}
	return st.EPGKey()
}

// EPGKey is the guide id players see: the EPG id, plus the offset when the
// channel shifts its guide ("das.erste.de@+60"), so channels that share a
// guide can still differ in time.
func (st *Stream) EPGKey() string {
	if st.EPGChannelID == "" && st.GuideFill > 0 && st.StreamType == "live" {
		return NoGuidePrefix + strconv.FormatInt(st.ID, 10) // a placeholder programme stands in (GuideView)
	}
	if st.EPGChannelID == "" || st.EPGOffset == 0 {
		return st.EPGChannelID
	}
	return st.EPGChannelID + fmt.Sprintf("@%+d", st.EPGOffset)
}

type Store struct {
	placedTitles atomic.Int64 // titles with a manual category at the last read (ItemCategoryAssignments)
	pool         *pgxpool.Pool
	lists        *listCache
	cats         *categoryCache
	order        *orderCache
	views        *guideViews
}

// Pool: the connection pool (for services that keep their own tables).
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool, lists: newListCache(30 * time.Second), cats: &categoryCache{}, order: &orderCache{}, views: &guideViews{}}
}

func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func mapErr(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			switch pgErr.ConstraintName {
			case "users_username_key":
				return ErrUsernameTaken
			case "users_external_ref":
				return ErrExternalRefTaken
			}
			return ErrConflict
		case "23503", "23001": // foreign key, ON DELETE RESTRICT
			return ErrInvalidRef
		case "23514":
			return ErrInvalid
		}
	}
	return err
}

// ---- users ---------------------------------------------------------------

// updated_at: created_at stands in for a NULL (IPT-535).
const userCols = `id, username, password, status, exp_date, max_connections,
	active_connections, lang_preference, is_trial, created_at, owner_id, password_enc, package_id, notes,
	adult_mode, adult_pin_hash, allowed_ips, allowed_countries, allowed_uas, kind, customer_id,
	isp_lock, isp_asn, isp_name, allow_vpn, restream_package_id, extra_connections, COALESCE(portal_token, ''), external_ref, COALESCE(updated_at, created_at),
	play_scheme, parent_pin, start_hours, started_at, vod_language, vod_listing, package_rules || package_delivery,
	COALESCE(prefer_server, 0), out_formats, conn_rule, age_pin, age_unrated, age_leave_out`

func scanUser(row pgx.Row) (*User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Status, &u.ExpDate,
		&u.MaxConnections, &u.ActiveConnections, &u.LangPreference, &u.IsTrial, &u.CreatedAt,
		&u.OwnerID, &u.PasswordEnc, &u.PackageID, &u.Notes, &u.AdultMode, &u.AdultPinHash, &u.AllowedIPs, &u.AllowedCountries, &u.AllowedUAs, &u.Kind, &u.CustomerID,
		&u.ISPLock, &u.ISPASN, &u.ISPName, &u.AllowVPN, &u.RestreamPackageID, &u.ExtraConnections, &u.PortalToken, &u.ExternalRef, &u.UpdatedAt,
		&u.PlayScheme, &u.ParentPin, &u.StartHours, &u.StartedAt, &u.VODLanguage, &u.VODListing, &u.PackageRules,
		&u.PreferServer, &u.OutFormats, &u.ConnRule, &u.AgePin, &u.AgeUnrated, &u.AgeLeaveOut)
	if err != nil {
		return nil, mapErr(err)
	}
	return &u, nil
}

// UserByPortalToken finds the MAG line whose portal URL carries token.
func (s *Store) UserByPortalToken(ctx context.Context, token string) (*User, error) {
	if token == "" {
		return nil, ErrNotFound
	}
	return scanUser(s.pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE portal_token = $1 AND kind = 'mag'`, token))
}

// EnsurePortalToken returns the line's portal token, making one for a MAG
// line created before tokens existed (the first read fixes it for good).
func (s *Store) EnsurePortalToken(ctx context.Context, u *User) (string, error) {
	if u.PortalToken != "" || u.Kind != "mag" {
		return u.PortalToken, nil
	}
	var tok string
	err := s.pool.QueryRow(ctx, `UPDATE users SET portal_token = COALESCE(portal_token, $2) WHERE id = $1 RETURNING portal_token`,
		u.ID, NewPortalToken()).Scan(&tok)
	if err != nil {
		return "", mapErr(err)
	}
	u.PortalToken = tok
	return tok, nil
}

// RotatePortalToken gives a MAG line a new portal token: the old portal URL
// stops working for every box that still uses it.
func (s *Store) RotatePortalToken(ctx context.Context, id int64) (string, error) {
	tok := NewPortalToken()
	tag, err := s.pool.Exec(ctx, `UPDATE users SET portal_token = $2, updated_at = now() WHERE id = $1 AND kind = 'mag'`, id, tok)
	if err != nil {
		return "", mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return "", ErrNotFound
	}
	s.lists.invalidate()
	return tok, nil
}

func (s *Store) UserByUsername(ctx context.Context, username string) (*User, error) {
	return scanUser(s.pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE username = $1`, username))
}

// UsernameTaken: a line of any kind (MAG and restream included) already has
// this username.
func (s *Store) UsernameTaken(ctx context.Context, username string) (bool, error) {
	var taken bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE username = $1)`, username).Scan(&taken)
	return taken, err
}

// UserByExternalRef finds the line with the billing system's id ref among
// the lines of the owners (nil = every line; the operator's lines have no owner).
func (s *Store) UserByExternalRef(ctx context.Context, owners []int64, ref string) (*User, error) {
	if ref == "" {
		return nil, ErrNotFound
	}
	return scanUser(s.pool.QueryRow(ctx, `SELECT `+userCols+` FROM users
		WHERE external_ref = $2 AND ($1::bigint[] IS NULL OR owner_id = ANY($1)) ORDER BY id LIMIT 1`, owners, ref))
}

func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	return scanUser(s.pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, id))
}

// LineFilter picks lines for PageLines; zero fields do not filter.
type LineFilter struct {
	ExternalRef  string
	Username     string
	Status       string     // active | disabled | banned
	UpdatedSince *time.Time // changed at or after (User.UpdatedAt)
	AfterID      int64      // the page after this line id
	Limit        int        // 1-500 (default 100)
}

// PageLines lists lines by id, a page at a time; owners != nil limits them
// to lines owned by those accounts. more: there are lines after the page.
func (s *Store) PageLines(ctx context.Context, owners []int64, f LineFilter) (list []User, more bool, err error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	rows, err := s.pool.Query(ctx, `SELECT `+userCols+` FROM users
		WHERE ($1::bigint[] IS NULL OR owner_id = ANY($1)) AND ($2 = '' OR external_ref = $2) AND ($3 = '' OR username = $3)
		  AND ($4 = '' OR status = $4) AND ($5::timestamptz IS NULL OR updated_at >= $5) AND id > $6
		ORDER BY id LIMIT $7`, owners, f.ExternalRef, f.Username, f.Status, f.UpdatedSince, f.AfterID, f.Limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	list = []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, false, err
		}
		list = append(list, *u)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(list) > f.Limit {
		return list[:f.Limit], true, nil
	}
	return list, false, nil
}

// ListUsers lists lines; owners != nil limits them to lines owned by those
// accounts (reseller scope).
func (s *Store) ListUsers(ctx context.Context, owners []int64) ([]User, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+userCols+` FROM users
		WHERE $1::bigint[] IS NULL OR owner_id = ANY($1) ORDER BY id`, owners)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

type NewUser struct {
	Username         string
	PasswordHash     string
	Status           string
	ExpDate          *time.Time
	MaxConnections   int
	LangPreference   string
	IsTrial          bool
	OwnerID          *int64
	PasswordEnc      string
	PackageID        *int
	Notes            string
	AdminNotes       string // the team's notes (users.admin_notes), not the reseller's
	AdultMode        string // "" = allow
	AllowedIPs       []string
	AllowedCountries []string
	AllowedUAs       []string
	BouquetIDs       []int    // nil = none (every channel)
	Kind             string   // "" = line
	MACs             []string // set-top boxes of a MAG line (normalised)
	CustomerID       *int64   // customer account (shop)
	// RestreamPackageID: the restream package of a line of kind restream.
	RestreamPackageID *int
	// ExtraConnections bought on top of the package (included in MaxConnections).
	ExtraConnections int
	// ExternalRef: the billing system's id of the line ("" = none).
	ExternalRef string
	// StartHours: its time starts when it is first played (0: at once).
	StartHours int
	// Also: what else the line is made with (network rules, PINs, VOD mode …),
	// written in the same transaction (nil = nothing).
	Also *UserPatch
	// OwnRules: the line keeps the access rules it comes with and takes none
	// of its package's defaults (an import).
	OwnRules bool
}

// LineCharge bills a line action to a reseller (nil = free, staff action).
type LineCharge struct {
	AccountID int64
	Credits   credit.Amount
	Reason    string // line_create | line_extend | line_package
	ActorID   *int64
	// Upgrade is the part of Credits that pays a bigger package for the time
	// the line still has (set by ExtendUser); the ledger shows it on its own.
	Upgrade credit.Amount
	// Free: nothing is charged (unlimited plan, package at 0 credits), not for
	// a bigger package either; the action counts in the reseller reports.
	Free bool
	// Balance is set by the store: the account's balance after the charge
	// (only when Credits > 0 were booked).
	Balance credit.Amount
}

// CreateUser inserts a line, its bouquets and (optionally) charges credits,
// all in one transaction: if the balance is too low nothing is created.
func (s *Store) CreateUser(ctx context.Context, in NewUser, charge *LineCharge) (*User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	u, err := createUserTx(ctx, tx, in, charge)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.lists.invalidate()
	return u, nil
}

func createUserTx(ctx context.Context, tx pgx.Tx, in NewUser, charge *LineCharge) (*User, error) {
	var penc *string
	if in.PasswordEnc != "" {
		penc = &in.PasswordEnc
	}
	u, err := scanUser(tx.QueryRow(ctx, `
		INSERT INTO users (username, password, status, exp_date, max_connections, lang_preference, is_trial, owner_id, password_enc, package_id, notes, adult_mode, allowed_ips, allowed_countries, allowed_uas, kind, customer_id, restream_package_id, extra_connections, portal_token, external_ref, admin_notes, start_hours, trial_until)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, COALESCE(NULLIF($12, ''), 'allow'),
		        COALESCE($13::text[], '{}'), COALESCE($14::text[], '{}'), COALESCE($15::text[], '{}'), COALESCE(NULLIF($16, ''), 'line'), $17, $18, $19,
		        CASE WHEN $16 = 'mag' THEN $20 END, $21, $22, NULLIF($23::int, 0),
		        -- a test line's end as its trial package sets it: what "Delete test lines" goes by (linetools.go)
		        CASE WHEN $7 THEN (SELECT LEAST($4::timestamptz, now() + make_interval(hours => COALESCE(p.trial_hours, p.duration_days * 24)) + interval '1 minute')
		                             FROM packages p WHERE p.id = $10 AND p.is_trial) END)
		RETURNING `+userCols,
		in.Username, in.PasswordHash, in.Status, in.ExpDate, in.MaxConnections, in.LangPreference, in.IsTrial,
		in.OwnerID, penc, in.PackageID, in.Notes, in.AdultMode, in.AllowedIPs, in.AllowedCountries, in.AllowedUAs, in.Kind, in.CustomerID, in.RestreamPackageID, in.ExtraConnections, NewPortalToken(), in.ExternalRef, in.AdminNotes, in.StartHours))
	if err != nil {
		return nil, err
	}
	if in.IsTrial && in.OwnerID != nil {
		if err := countTrial(ctx, tx, *in.OwnerID); err != nil {
			return nil, err
		}
	}
	if in.Also != nil {
		if u, err = updateUser(ctx, tx, u.ID, *in.Also); err != nil {
			return nil, err
		}
	}
	if u, err = startLineRules(ctx, tx, u, in); err != nil { // its package's defaults
		return nil, err
	}
	if err := insertDevices(ctx, tx, u.ID, in.MACs); err != nil {
		return nil, err
	}
	if len(in.BouquetIDs) > 0 {
		if err := setUserBouquets(ctx, tx, u.ID, in.BouquetIDs); err != nil {
			return nil, err
		}
	}
	if err := charge.book(ctx, tx, u.ID); err != nil {
		return nil, err
	}
	return u, nil
}

// ExtendUser adds days to a line (from its expiry, or from now if already
// expired), optionally applies a package and charges credits: charge.Credits
// is the package's price; what a bigger package costs for the time the line
// still has (Renewal.Upgrade) is added to it here, in the same transaction.
// A line that never expires is refused (ErrNeverExpires).
func (s *Store) ExtendUser(ctx context.Context, id int64, days int, pkg *Package, charge *LineCharge) (*User, error) {
	return s.ExtendUserWith(ctx, id, days, pkg, charge, nil)
}

// ExtendUserWith is ExtendUser with the line's add-ons: those addons names
// are renewed for the same time and charged in the same transaction, the
// others run to the line's old end (nil: none is renewed; addons.go).
func (s *Store) ExtendUserWith(ctx context.Context, id int64, days int, pkg *Package, charge *LineCharge, addons *AddonRenewal) (*User, error) {
	var u *User
	var period credit.Amount
	if charge != nil {
		period = charge.Credits
	}
	// A deletion of the line, or another charge of the account, at the same
	// moment can make Postgres stop one of the two: it is tried again, from
	// what the caller passed in.
	err := retryDeadlock(func() error {
		if charge != nil {
			charge.Credits, charge.Upgrade = period, 0
		}
		if addons != nil {
			addons.Renewed, addons.Ended, addons.Charged = nil, nil, 0
		}
		return s.inTx(ctx, func(tx pgx.Tx) error {
			if charge != nil && !charge.Free && pkg != nil {
				t, err := oneTerm(ctx, tx, id, pkg, charge.AccountID)
				if err != nil {
					return err
				}
				charge.Upgrade = t.renewUpgrade(pkg, charge.Credits)
				charge.Credits += charge.Upgrade
			}
			var err error
			u, err = extendUserTx(ctx, tx, id, days, pkg, charge, addons)
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	s.lists.invalidate()
	return u, nil
}

func extendUserTx(ctx context.Context, tx pgx.Tx, id int64, days int, pkg *Package, charge *LineCharge, addons *AddonRenewal) (*User, error) {
	var oldExp *time.Time // locks the line
	if err := tx.QueryRow(ctx, `SELECT exp_date FROM users WHERE id = $1 FOR UPDATE`, id).Scan(&oldExp); err != nil {
		return nil, mapErr(err)
	}
	var pkgID *int
	var maxConn *int
	if pkg != nil {
		pkgID, maxConn = &pkg.ID, &pkg.MaxConnections
	}
	// Renewed with its own package, a line that has a part of the package's
	// bouquets (chosen by its reseller) keeps that choice; otherwise it takes
	// the package's bouquets.
	keepBouquets := false
	if pkg != nil && len(pkg.BouquetIDs) > 0 {
		pkgBouquets := make([]int32, len(pkg.BouquetIDs))
		for i, b := range pkg.BouquetIDs {
			pkgBouquets[i] = int32(b)
		}
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(u.package_id = $2, false)
			   AND EXISTS (SELECT 1 FROM user_bouquets x WHERE x.user_id = u.id)
			   AND NOT EXISTS (SELECT 1 FROM user_bouquets x WHERE x.user_id = u.id AND x.bouquet_id <> ALL($3::int[]))
			  FROM users u WHERE u.id = $1`, id, pkg.ID, pkgBouquets).Scan(&keepBouquets); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	if pkg != nil { // another package: its defaults for the rules the line has none of its own for
		if err := followPackageRules(ctx, tx, id, pkg.ID); err != nil {
			return nil, err
		}
	}
	u, err := scanUser(tx.QueryRow(ctx, `
		UPDATE users SET
			-- a code nobody has played yet gets more time, its last day to start stays
			exp_date = CASE WHEN start_hours IS NULL THEN GREATEST(exp_date, now()) + make_interval(days => $2)
			                ELSE GREATEST(exp_date, now() + make_interval(days => $2)) END,
			start_hours = start_hours + $2 * 24,
			package_id = COALESCE($3, package_id),
			max_connections = CASE WHEN $4::int IS NULL THEN max_connections WHEN $4 = 0 THEN 0 ELSE $4 + extra_connections END,
			trial_converted_at = CASE WHEN is_trial AND $3::int IS NOT NULL THEN now() ELSE trial_converted_at END,
			-- without a package too, a test line whose end moves beyond its trial becomes a normal one (trigger users_trial_outgrown)
			is_trial = CASE WHEN $3::int IS NULL THEN is_trial ELSE false END,
			updated_at = now()
		WHERE id = $1 AND exp_date IS NOT NULL RETURNING `+userCols, id, days, pkgID, maxConn))
	if errors.Is(err, ErrNotFound) { // the line is there (locked above)
		return nil, ErrNeverExpires
	}
	if err != nil {
		return nil, err
	}
	if pkg != nil && len(pkg.BouquetIDs) > 0 && !keepBouquets {
		if err := setUserBouquets(ctx, tx, id, pkg.BouquetIDs); err != nil {
			return nil, err
		}
	}
	if err := charge.book(ctx, tx, u.ID); err != nil {
		return nil, err
	}
	if err := renewAddons(ctx, tx, u, oldExp, days, addons); err != nil {
		return nil, err
	}
	return u, nil
}

// book takes the charge from its account (nil or 0 credits: nothing) and
// keeps the new balance. A free one is noted for the reports.
func (c *LineCharge) book(ctx context.Context, tx pgx.Tx, lineID int64) error {
	if c != nil && c.Free {
		_, err := tx.Exec(ctx, `INSERT INTO free_line_actions (account_id, action) VALUES ($1, $2)`, c.AccountID, c.Reason)
		return err
	}
	if c == nil || c.Credits <= 0 {
		return nil
	}
	bal, err := changeCredits(ctx, tx, c.AccountID, -(c.Credits - c.Upgrade), c.Reason, "", c.ActorID, &lineID)
	if err == nil && c.Upgrade > 0 {
		bal, err = changeCredits(ctx, tx, c.AccountID, -c.Upgrade, "line_package", "", c.ActorID, &lineID)
	}
	c.Balance = bal
	return err
}

// ChangeUserPackage moves a line to pkg and keeps its expiry: the line gets
// the package's connections (plus the extra connections bought) and its
// bouquets. bill (nil = free) pays UpgradeCredits, worked out here from the
// line's old package and the time it has left, at the prices of the paying
// account (reseller_prices, else the packages' credits), in the same transaction;
// bill.Credits is set to the credits charged. Too few credits: nothing changes
// (ErrInsufficientCredits). A line that never expires counts as having one
// full period of pkg left. Add-ons of the line that do not fit pkg end at
// once (refundMinutes: the refund window for their charges, booked by
// actorID) and are returned.
func (s *Store) ChangeUserPackage(ctx context.Context, id int64, pkg *Package, bill *LineCharge, refundMinutes int, actorID *int64) (*User, []EndedAddon, error) {
	var u *User
	var ended []EndedAddon
	err := retryDeadlock(func() error { // with a deletion of the line at the same moment
		return s.changeUserPackage(ctx, id, pkg, bill, refundMinutes, actorID, &u, &ended)
	})
	if err != nil {
		return nil, nil, err
	}
	s.lists.invalidate()
	return u, ended, nil
}

// changeUserPackage is one try of ChangeUserPackage, in a transaction.
func (s *Store) changeUserPackage(ctx context.Context, id int64, pkg *Package, bill *LineCharge, refundMinutes int, actorID *int64, out **User, gone *[]EndedAddon) error {
	var u *User
	var ended []EndedAddon
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		ended = nil
		if bill != nil {
			t, err := oneTerm(ctx, tx, id, pkg, bill.AccountID)
			if err != nil {
				return err
			}
			price := pkg.Credits
			if err := tx.QueryRow(ctx, `SELECT credits FROM reseller_prices WHERE account_id = $1 AND package_id = $2`, bill.AccountID, pkg.ID).
				Scan(&price); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			bill.Credits = t.change(pkg, price)
		}
		if err := followPackageRules(ctx, tx, id, pkg.ID); err != nil {
			return err
		}
		var err error
		if u, err = scanUser(tx.QueryRow(ctx, `
			UPDATE users SET package_id = $2, max_connections = CASE WHEN $3 = 0 THEN 0 ELSE $3 + extra_connections END, updated_at = now()
			WHERE id = $1 RETURNING `+userCols, id, pkg.ID, pkg.MaxConnections)); err != nil {
			return err
		}
		if err := setUserBouquets(ctx, tx, id, pkg.BouquetIDs); err != nil {
			return err
		}
		if err := bill.book(ctx, tx, id); err != nil {
			return err
		}
		ended, err = dropUnfitAddons(ctx, tx, id, pkg.ID, refundMinutes, actorID)
		return err
	})
	*out, *gone = u, ended
	return err
}

func (s *Store) DeleteUser(ctx context.Context, id int64) (*User, error) {
	var u *User
	err := retryDeadlock(func() (err error) {
		u, err = scanUser(s.pool.QueryRow(ctx, `DELETE FROM users WHERE id = $1 RETURNING `+userCols, id))
		return err
	})
	return u, err
}

// SyncActiveConnections writes the live connection counters (tracked in Redis)
// back to users.active_connections. Users missing from counts are reset to 0.
func (s *Store) SyncActiveConnections(ctx context.Context, counts map[int64]int) error {
	ids := make([]int64, 0, len(counts))
	vals := make([]int32, 0, len(counts))
	for id, n := range counts {
		ids = append(ids, id)
		vals = append(vals, int32(n))
	}
	_, err := s.pool.Exec(ctx, `
		WITH live AS (SELECT * FROM unnest($1::bigint[], $2::int[]) AS t(id, n))
		UPDATE users u
		   SET active_connections = COALESCE(live.n, 0)
		  FROM users x LEFT JOIN live ON live.id = x.id
		 WHERE u.id = x.id AND u.active_connections IS DISTINCT FROM COALESCE(live.n, 0)`,
		ids, vals)
	return err
}

// ---- streams -------------------------------------------------------------

const streamSelect = `SELECT s.id, s.name, s.stream_slug, s.source_url, s.stream_type,
	s.category_id, COALESCE(c.name, ''), s.logo_url, s.epg_channel_id, s.sort_order, s.enabled, s.created_at,
	COALESCE((SELECT array_agg(sc.category_id ORDER BY sc.category_id = s.category_id DESC, sc.category_id)
	          FROM stream_categories sc WHERE sc.stream_id = s.id), '{}'),
	EXISTS (SELECT 1 FROM stream_categories sa JOIN categories ca ON ca.id = sa.category_id
	        WHERE sa.stream_id = s.id AND ca.is_adult),
	s.provider_id, s.notes, s.archive_days,
	s.epg_offset,
	s.delivery, s.name_sync, s.restart_schedule, s.restart_last_at,
	s.source_user_agent, s.source_referer, s.stopped_at, s.source_headers, s.source_hls_max_bandwidth, s.engine_options,
	s.epg_language, COALESCE(c.epg_fill, 0), s.radio, ` + channelPushed + `
	FROM streams s LEFT JOIN categories c ON c.id = s.category_id`

// visibleTo restricts streams to the ones user $1 may watch (bouquet rules;
// adult channels are dropped for lines in adult_mode 'hide').
const visibleTo = ` s.enabled AND (
	NOT EXISTS (SELECT 1 FROM user_bouquets ub WHERE ub.user_id = $1)
	OR EXISTS (SELECT 1 FROM line_bouquets ub
	           JOIN bouquet_streams bs ON bs.bouquet_id = ub.bouquet_id
	           WHERE ub.user_id = $1 AND bs.stream_id = s.id)
	OR EXISTS (SELECT 1 FROM line_bouquets ub
	           JOIN bouquet_categories bc ON bc.bouquet_id = ub.bouquet_id
	           JOIN stream_categories sc ON sc.category_id = bc.category_id
	           WHERE ub.user_id = $1 AND sc.stream_id = s.id))
	AND NOT (EXISTS (SELECT 1 FROM users ua WHERE ua.id = $1 AND ua.adult_mode = 'hide')
	         AND EXISTS (SELECT 1 FROM stream_categories sx JOIN categories cx ON cx.id = sx.category_id
	                     WHERE sx.stream_id = s.id AND cx.is_adult))`

// visibleWith is visibleTo by the line's rights (lineRights): its bouquets $1
// and whether adult channels are dropped, $2.
const visibleWith = ` s.enabled AND (
	cardinality($1::int[]) = 0
	OR EXISTS (SELECT 1 FROM bouquet_streams bs WHERE bs.bouquet_id = ANY($1::int[]) AND bs.stream_id = s.id)
	OR EXISTS (SELECT 1 FROM bouquet_categories bc
	           JOIN stream_categories sc ON sc.category_id = bc.category_id
	           WHERE bc.bouquet_id = ANY($1::int[]) AND sc.stream_id = s.id))
	AND NOT ($2::bool
	         AND EXISTS (SELECT 1 FROM stream_categories sx JOIN categories cx ON cx.id = sx.category_id
	                     WHERE sx.stream_id = s.id AND cx.is_adult))`

func scanStream(row pgx.Row) (*Stream, error) {
	var st Stream
	var cats []int32
	var pushed bool
	err := row.Scan(&st.ID, &st.Name, &st.Slug, &st.SourceURL, &st.StreamType,
		&st.CategoryID, &st.CategoryName, &st.LogoURL, &st.EPGChannelID, &st.SortOrder, &st.Enabled, &st.CreatedAt, &cats, &st.IsAdult, &st.ProviderID, &st.Notes, &st.ArchiveDays,
		&st.EPGOffset, &st.Delivery, &st.NameSync, &st.RestartSchedule, &st.RestartLastAt,
		&st.SourceUserAgent, &st.SourceReferer, &st.StoppedAt, &st.SourceHeaders, &st.SourceHLSMaxBandwidth, &st.EngineOptions,
		&st.EPGLanguage, &st.GuideFill, &st.Radio, &pushed)
	if err != nil {
		return nil, mapErr(err)
	}
	st.CategoryIDs = make([]int, len(cats))
	for i, c := range cats {
		st.CategoryIDs[i] = int(c)
	}
	if st.StreamType == "live" {
		st.RunHeld = runHeld(st.EngineOptions, st.ArchiveDays, pushed)
		st.RunMode = runModeOf(st.EngineOptions, st.RunHeld, st.StoppedAt != nil)
	}
	return &st, nil
}

func (s *Store) queryStreams(ctx context.Context, sql string, args ...any) ([]Stream, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Stream
	for rows.Next() {
		st, err := scanStream(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *st)
	}
	return out, rows.Err()
}

// StreamsForUser lists streams visible to the user; streamType "" means all.
// Results are served from the in-process list cache when fresh. The returned
// slice is shared and must not be modified.
func (s *Store) StreamsForUser(ctx context.Context, userID int64, streamType string) ([]Stream, error) {
	gen := s.lists.gen.Load()
	rights, ok := s.lists.rights.get(userID, gen)
	if !ok {
		var err error
		if rights, err = s.lineRights(ctx, userID); err != nil {
			return nil, err
		}
		s.lists.rights.put(userID, gen, s.lists.ttl, rights)
	}
	return s.streamsWith(ctx, rights, streamType)
}

// streamsWith are the streams a line with rights sees (shared, not to be
// changed).
func (s *Store) streamsWith(ctx context.Context, rights lineRights, streamType string) ([]Stream, error) {
	gen := s.lists.gen.Load()
	key := listKey(rights, streamType)
	if list, ok := s.lists.lists.get(key, gen); ok {
		return list, nil
	}
	list, err := s.queryStreams(ctx, streamSelect+` WHERE `+visibleWith+`
		AND ($3 = '' OR s.stream_type = $3) ORDER BY s.sort_order, s.id`, rights.bouquets, rights.hideAdult, streamType)
	if err != nil {
		return nil, err
	}
	s.lists.lists.put(key, gen, s.lists.ttl, list)
	return list, nil
}

func (s *Store) StreamForUser(ctx context.Context, userID, streamID int64) (*Stream, error) {
	list, err := s.StreamsForUser(ctx, userID, "")
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == streamID {
			st := list[i]
			return &st, nil
		}
	}
	return nil, ErrNotFound
}

func (s *Store) SlugVisibleTo(ctx context.Context, userID int64, slug string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM streams s WHERE `+visibleTo+` AND s.stream_slug = $2)`,
		userID, slug).Scan(&ok)
	return ok, err
}

func (s *Store) StreamBySlug(ctx context.Context, slug string) (*Stream, error) {
	return scanStream(s.pool.QueryRow(ctx, streamSelect+` WHERE s.enabled AND s.stream_slug = $1`, slug))
}

func (s *Store) ListStreams(ctx context.Context) ([]Stream, error) {
	return s.queryStreams(ctx, streamSelect+` ORDER BY s.sort_order, s.id`)
}

// SetStreamStopped marks live channels as stopped from the panel (stop) by admin by (0: an API
// token), or clears the mark (Start, Restart). VOD titles are never marked: Stop only ends their
// current playback, as before. It returns the ids it changed.
func (s *Store) SetStreamStopped(ctx context.Context, ids []int64, by int64, stop bool) ([]int64, error) {
	var sql string
	var args []any
	if stop {
		sql = `UPDATE streams SET stopped_at = now(), stopped_by = NULLIF($2, 0) WHERE id = ANY($1) AND stopped_at IS NULL AND stream_type = 'live' RETURNING id`
		args = []any{ids, by}
	} else {
		sql = `UPDATE streams SET stopped_at = NULL, stopped_by = NULL WHERE id = ANY($1) AND stopped_at IS NOT NULL RETURNING id`
		args = []any{ids}
	}
	defer s.lists.invalidate() // a viewer is told at once
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

type NewStream struct {
	Name         string
	Slug         string
	SourceURL    string
	StreamType   string
	Category     string // created on the fly if it does not exist
	CategoryID   *int   // takes precedence over Category when set
	CategoryIDs  []int  // several categories (first = primary); takes precedence over both
	LogoURL      string
	EPGChannelID string
	EPGByHand    bool // chosen by a person: the automatic matching leaves it
	SortOrder    int
	ProviderID   *int64
	Notes        string
	// RestartSchedule: nil = none (validated by the caller).
	RestartSchedule *RestartSchedule
	// NameSync: the name follows the provider's playlist (needs ProviderID).
	NameSync bool
	// The request headers its main source needs ("" = the provider's user
	// agent / none).
	SourceUserAgent, SourceReferer string
	Radio                          bool // a radio station (live channels)
}

func (s *Store) CreateStream(ctx context.Context, in NewStream) (*Stream, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	categoryID := in.CategoryID
	if categoryID == nil && in.Category != "" {
		var id int
		if err := tx.QueryRow(ctx, `
			INSERT INTO categories (name, category_type, content_language) VALUES ($1, $2, $3)
			ON CONFLICT (name, category_type) DO UPDATE SET name = EXCLUDED.name
			RETURNING id`, in.Category, in.StreamType, nameLanguage(in.Category, in.StreamType)).Scan(&id); err != nil {
			return nil, err
		}
		categoryID = &id
	}
	var id int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO streams (name, stream_slug, source_url, stream_type, category_id, logo_url, epg_channel_id, sort_order, provider_id, notes, restart_schedule, name_sync, source_user_agent, source_referer)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, COALESCE($11, '{}'::jsonb), $12::bool AND $9::bigint IS NOT NULL, $13, $14) RETURNING id`,
		in.Name, in.Slug, in.SourceURL, in.StreamType, categoryID, in.LogoURL, in.EPGChannelID, in.SortOrder, in.ProviderID, in.Notes, in.RestartSchedule, in.NameSync,
		in.SourceUserAgent, in.SourceReferer,
	).Scan(&id); err != nil {
		return nil, mapErr(err)
	}
	if in.EPGByHand {
		if _, err := tx.Exec(ctx, `UPDATE streams SET epg_by_hand = true WHERE id = $1`, id); err != nil {
			return nil, err
		}
	}
	if in.Radio && in.StreamType == "live" {
		if _, err := tx.Exec(ctx, `UPDATE streams SET radio = true WHERE id = $1`, id); err != nil {
			return nil, err
		}
	}
	ids := in.CategoryIDs
	if len(ids) == 0 && categoryID != nil {
		ids = []int{*categoryID}
	}
	if err := setStreamCategories(ctx, tx, id, ids); err != nil {
		return nil, err
	}
	st, err := scanStream(tx.QueryRow(ctx, streamSelect+` WHERE s.id = $1`, id))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.lists.invalidate()
	return st, nil
}

func (s *Store) DeleteStream(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM streams WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	s.lists.invalidate()
	return nil
}

// DeleteStreams deletes the streams of ids in one statement, like
// DeleteStream for each (references cascade); the ids that were deleted
// (missing ones are not).
func (s *Store) DeleteStreams(ctx context.Context, ids []int64) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `DELETE FROM streams WHERE id = ANY($1) RETURNING id`, ids)
	if err != nil {
		return nil, err
	}
	gone, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	if len(gone) > 0 {
		s.lists.invalidate()
	}
	return gone, nil
}

// DeleteVODStreams deletes VOD streams (other ids are left alone); the number deleted.
func (s *Store) DeleteVODStreams(ctx context.Context, ids []int64) (int, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM streams WHERE id = ANY($1) AND stream_type = 'vod'`, ids)
	if err != nil {
		return 0, err
	}
	s.lists.invalidate()
	return int(tag.RowsAffected()), nil
}

// CopyCategoryBouquets puts category to into every bouquet category from is in.
func (s *Store) CopyCategoryBouquets(ctx context.Context, from, to int) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO bouquet_categories (bouquet_id, category_id)
		SELECT bouquet_id, $2 FROM bouquet_categories WHERE category_id = $1 ON CONFLICT DO NOTHING`, from, to)
	if err == nil {
		s.lists.invalidate()
	}
	return err
}

// UserPatch holds optional changes; nil fields are left untouched.
type UserPatch struct {
	Username         *string // rename the line (its old playlists stop working)
	PasswordHash     *string
	Status           *string
	SetExpDate       bool // when true, ExpDate is written (nil = never expires)
	ExpDate          *time.Time
	MaxConnections   *int
	LangPreference   *string
	IsTrial          *bool
	PasswordEnc      *string
	Notes            *string
	OwnerID          *int64 // re-assign the line (staff only); SetOwner with nil = the operator
	SetOwner         bool
	CustomerID       *int64 // the customer account; SetCustomer with nil = none
	SetCustomer      bool
	AdultMode        *string
	AdultPinHash     *string // "" clears the PIN
	AllowedIPs       *[]string
	AllowedCountries *[]string
	AllowedUAs       *[]string
	ISPLock          *bool
	ResetISP         bool // forget the locked provider (the next use locks again)
	AllowVPN         *bool
	ExternalRef      *string // the billing system's id ("" clears it)
	AdminNotes       *string // the team's notes (staff only)
	VODMode          *string // auto | direct | variant (staff only; LineVODMode)
	PlayScheme       *string // auto | https | http (#192)
	ParentPin        *string // MAG lines: the box's parental PIN ("" = 0000)
	VODLanguage      *string // the content language ("" = its bouquets', then the player's)
	VODListing       *string // "" | each | work (VODListings)
	AgePin           *int    // the age lock: 0 = off
	AgeUnrated       *bool
	AgeLeaveOut      *bool
	BouquetIDs       *[]int // the line's bouquets, saved together with the rest
	// How the line is served (linedelivery.go).
	PreferServer *int      // a stream server (0 = none)
	OutFormats   *[]string // empty = all
	ConnRule     *string
}

func (s *Store) UpdateUser(ctx context.Context, id int64, p UserPatch) (*User, error) {
	if p.AdultMode != nil || p.BouquetIDs != nil {
		defer s.lists.invalidate() // hide mode and the bouquets change the visible channels
	}
	if p.BouquetIDs == nil {
		return updateUser(ctx, s.pool, id, p)
	}
	var u *User
	err := s.inTx(ctx, func(tx pgx.Tx) (err error) {
		if u, err = updateUser(ctx, tx, id, p); err != nil {
			return err
		}
		return setUserBouquets(ctx, tx, id, *p.BouquetIDs)
	})
	if err != nil {
		return nil, err
	}
	return u, nil
}

func updateUser(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id int64, p UserPatch) (*User, error) {
	return scanUser(q.QueryRow(ctx, `
		UPDATE users SET
			username        = COALESCE($23, username),
			password        = COALESCE($2, password),
			status          = COALESCE($3, status),
			exp_date        = CASE WHEN $4 THEN $5 ELSE exp_date END,
			start_hours     = CASE WHEN $4 THEN NULL ELSE start_hours END, -- a date set by hand counts from now
			max_connections = COALESCE($6, max_connections),
			lang_preference = COALESCE($7, lang_preference),
			is_trial        = COALESCE($8, is_trial),
			password_enc    = COALESCE($9, password_enc),
			notes           = COALESCE($10, notes),
			owner_id        = CASE WHEN $20 THEN $11 ELSE COALESCE($11, owner_id) END,
			customer_id     = CASE WHEN $21 THEN $22 ELSE customer_id END,
			adult_mode      = COALESCE($12, adult_mode),
			adult_pin_hash  = COALESCE($13, adult_pin_hash),
			allowed_ips       = COALESCE($14::text[], allowed_ips),
			allowed_countries = COALESCE($15::text[], allowed_countries),
			allowed_uas       = COALESCE($16::text[], allowed_uas),
			isp_lock        = COALESCE($17, isp_lock),
			isp_asn         = CASE WHEN $18 OR $17 = false THEN 0 ELSE isp_asn END,
			isp_name        = CASE WHEN $18 OR $17 = false THEN '' ELSE isp_name END,
			allow_vpn       = COALESCE($19, allow_vpn),
			external_ref    = COALESCE($24, external_ref),
			admin_notes     = COALESCE($25, admin_notes),
			vod_mode        = COALESCE($26, vod_mode),
			play_scheme     = COALESCE($27, play_scheme),
			parent_pin      = COALESCE($28, parent_pin),
			vod_language    = COALESCE($29, vod_language),
			vod_listing     = COALESCE($30, vod_listing),
			prefer_server   = CASE WHEN $31::int IS NULL THEN prefer_server ELSE NULLIF($31, 0) END,
			out_formats     = COALESCE($32::text[], out_formats),
			conn_rule       = COALESCE($33, conn_rule),
			age_pin         = COALESCE($34, age_pin),
			age_unrated     = COALESCE($35, age_unrated),
			age_leave_out   = COALESCE($36, age_leave_out),
			-- a rule given another value is the line's own from now on (linerules.go)
			package_rules   = ARRAY(SELECT x FROM unnest(package_rules) x WHERE NOT (
				(x = 'countries' AND $15::text[] IS NOT NULL AND NOT ($15::text[] <@ allowed_countries AND $15::text[] @> allowed_countries))
				OR (x = 'apps' AND $16::text[] IS NOT NULL AND NOT ($16::text[] <@ allowed_uas AND $16::text[] @> allowed_uas))
				OR (x = 'isp_lock' AND $17::boolean IS NOT NULL AND $17 <> isp_lock)
				OR (x = 'vpn' AND $19::boolean IS NOT NULL AND $19 <> allow_vpn))),
			package_delivery = ARRAY(SELECT x FROM unnest(package_delivery) x WHERE NOT (
				(x = 'server' AND $31::int IS NOT NULL AND $31 <> COALESCE(prefer_server, 0))
				OR (x = 'formats' AND $32::text[] IS NOT NULL AND NOT ($32::text[] <@ out_formats AND $32::text[] @> out_formats))
				OR (x = 'conn_rule' AND $33::text IS NOT NULL AND $33 <> conn_rule))),
			updated_at      = now()
		WHERE id = $1
		RETURNING `+userCols,
		id, p.PasswordHash, p.Status, p.SetExpDate, p.ExpDate, p.MaxConnections, p.LangPreference, p.IsTrial,
		p.PasswordEnc, p.Notes, p.OwnerID, p.AdultMode, p.AdultPinHash, p.AllowedIPs, p.AllowedCountries, p.AllowedUAs,
		p.ISPLock, p.ResetISP, p.AllowVPN, p.SetOwner, p.SetCustomer, p.CustomerID, p.Username, p.ExternalRef, p.AdminNotes, p.VODMode,
		p.PlayScheme, p.ParentPin, p.VODLanguage, p.VODListing, p.PreferServer, p.OutFormats, p.ConnRule,
		p.AgePin, p.AgeUnrated, p.AgeLeaveOut))
}

// VODModes: how a line's devices get movies and series on the 2.0 stream
// servers (migration 0191): "auto" (variant for MAG lines, else direct),
// "direct" (the file as it is), "variant" (a compatible copy when the file
// needs one: old set-top boxes, HEVC).
var VODModes = []string{"auto", "direct", "variant"}

// LineVODMode is a line's VOD mode.
func (s *Store) LineVODMode(ctx context.Context, id int64) (string, error) {
	var m string
	err := s.pool.QueryRow(ctx, `SELECT vod_mode FROM users WHERE id = $1`, id).Scan(&m)
	return m, mapErr(err)
}

// LineVODModes: the lines whose VOD mode is not "auto" (the list's view).
func (s *Store) LineVODModes(ctx context.Context) (map[int64]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, vod_mode FROM users WHERE vod_mode <> 'auto'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var m string
		if err := rows.Scan(&id, &m); err != nil {
			return nil, err
		}
		out[id] = m
	}
	return out, rows.Err()
}

// LineAdminNotes: the team's notes of lines (ids; all lines when nil), only
// those that have some.
func (s *Store) LineAdminNotes(ctx context.Context, ids []int64) (map[int64]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, admin_notes FROM users WHERE admin_notes <> '' AND ($1::bigint[] IS NULL OR id = ANY($1))`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var n string
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// StreamPatch holds optional stream changes; nil fields are left untouched.
// The slug is immutable because it is part of every issued stream URL.
type StreamPatch struct {
	Name                  *string
	SourceURL             *string
	StreamType            *string
	Enabled               *bool
	Category              *string // "" removes the category
	CategoryID            *int    // takes precedence; 0 removes the category
	CategoryIDs           *[]int  // replaces all categories (first = primary)
	LogoURL               *string
	EPGChannelID          *string
	SortOrder             *int
	ProviderID            *int64 // 0 detaches the stream from its provider
	Notes                 *string
	ArchiveDays           *int
	EPGOffset             *int
	Delivery              *StreamDelivery
	NameSync              *bool
	RestartSchedule       *RestartSchedule // validated by the caller
	SourceUserAgent       *string          // "" = the provider's
	SourceReferer         *string
	SourceHeaders         *map[string]string // validated by the caller (CleanSourceHeaders)
	SourceHLSMaxBandwidth *int64             // bits/s; 0 = the highest variant
	EngineOptions         *ChannelOptions    // replaces them; checked by the caller (Clean)
	Backups               *[]StreamSource    // replaces the backup sources, in one step with the main one; checked by the caller

	// EngineOptionsWas: the options the caller read before it worked out
	// EngineOptions. Another change in between: nothing is saved (ErrChangedMeanwhile).
	EngineOptionsWas *ChannelOptions

	EPGLanguage *string // the guide language ("" = the category's)
	Radio       *bool   // a radio station (live channels)

	// RunMode: the mode of a live channel (runmode.go), set after the rest of
	// the change; one the channel cannot have is an ErrRunMode… and nothing is
	// saved. RunModeBy: the admin who stops it (0: an API token).
	RunMode   *string
	RunModeBy int64
}

func (s *Store) UpdateStream(ctx context.Context, id int64, p StreamPatch) (*Stream, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if err := holdTranscodeProfile(ctx, tx, p.EngineOptions); err != nil {
		return nil, err
	}
	var curType string
	if err := tx.QueryRow(ctx, `SELECT stream_type FROM streams WHERE id = $1 FOR UPDATE`, id).Scan(&curType); err != nil {
		return nil, mapErr(err)
	}
	if p.EngineOptionsWas != nil { // the row is locked: what is compared here is what is replaced below
		var cur ChannelOptions
		if err := tx.QueryRow(ctx, `SELECT engine_options FROM streams WHERE id = $1`, id).Scan(&cur); err != nil {
			return nil, mapErr(err)
		}
		if !cur.Equal(*p.EngineOptionsWas) {
			return nil, ErrChangedMeanwhile
		}
	}
	if p.StreamType != nil {
		curType = *p.StreamType
	}
	setCategory := p.Category != nil || p.CategoryID != nil
	var categoryID *int
	if p.CategoryID != nil {
		if *p.CategoryID != 0 {
			categoryID = p.CategoryID
		}
	} else if setCategory && *p.Category != "" {
		var cid int
		if err := tx.QueryRow(ctx, `
			INSERT INTO categories (name, category_type, content_language) VALUES ($1, $2, $3)
			ON CONFLICT (name, category_type) DO UPDATE SET name = EXCLUDED.name
			RETURNING id`, *p.Category, curType, nameLanguage(*p.Category, curType)).Scan(&cid); err != nil {
			return nil, err
		}
		categoryID = &cid
	}
	if _, err := tx.Exec(ctx, `
		UPDATE streams SET
			name           = COALESCE($2, name),
			source_url     = COALESCE($3, source_url),
			stream_type    = COALESCE($4, stream_type),
			enabled        = COALESCE($5, enabled),
			category_id    = CASE WHEN $6 THEN $7 ELSE category_id END,
			logo_url       = COALESCE($8, logo_url),
			epg_channel_id = COALESCE($9, epg_channel_id),
			epg_by_hand    = CASE WHEN $9::text IS NULL OR $9 = epg_channel_id THEN epg_by_hand ELSE $9 <> '' END,
			sort_order     = COALESCE($10, sort_order),
			provider_id    = CASE WHEN $11::bigint IS NULL THEN provider_id ELSE NULLIF($11, 0) END,
			notes          = COALESCE($12, notes),
			-- a channel that may not be recorded has no catch-up (#102)
			archive_days   = CASE WHEN (COALESCE(COALESCE($22::jsonb, engine_options)->>'allow_recording', 'true') = 'false'
			                        OR COALESCE(COALESCE($22::jsonb, engine_options)->>'direct_source', 'false') = 'true'
			                        OR COALESCE(COALESCE($22::jsonb, engine_options)->>'direct_stream', 'false') = 'true') THEN 0
			                      ELSE COALESCE($13, archive_days) END,
			epg_offset       = COALESCE($14, epg_offset),
			delivery         = COALESCE($15, delivery),
			-- title sync follows a provider: without one the name has nothing to follow
			name_sync        = CASE WHEN (CASE WHEN $11::bigint IS NULL THEN provider_id ELSE NULLIF($11, 0) END) IS NULL THEN false
			                        ELSE COALESCE($16, name_sync) END,
			restart_schedule = COALESCE($17, restart_schedule),
			source_user_agent = COALESCE($18, source_user_agent),
			source_referer    = COALESCE($19, source_referer),
			source_headers    = COALESCE($20, source_headers),
			source_hls_max_bandwidth = CASE WHEN $21::bigint IS NULL THEN source_hls_max_bandwidth ELSE NULLIF($21, 0) END,
			engine_options   = COALESCE($22, engine_options),
			updated_at     = now()
		WHERE id = $1`,
		id, p.Name, p.SourceURL, p.StreamType, p.Enabled, setCategory, categoryID,
		p.LogoURL, p.EPGChannelID, p.SortOrder, p.ProviderID, p.Notes, p.ArchiveDays,
		p.EPGOffset, p.Delivery, p.NameSync, p.RestartSchedule,
		p.SourceUserAgent, p.SourceReferer, p.SourceHeaders, p.SourceHLSMaxBandwidth, p.EngineOptions); err != nil {
		return nil, mapErr(err)
	}
	if p.EPGLanguage != nil {
		if _, err := tx.Exec(ctx, `UPDATE streams SET epg_language = $2 WHERE id = $1`, id, *p.EPGLanguage); err != nil {
			return nil, mapErr(err)
		}
	}
	if p.Radio != nil {
		if _, err := tx.Exec(ctx, `UPDATE streams SET radio = $2 AND stream_type = 'live' WHERE id = $1`, id, *p.Radio); err != nil {
			return nil, mapErr(err)
		}
	}
	switch {
	case p.CategoryIDs != nil:
		err = setStreamCategories(ctx, tx, id, *p.CategoryIDs)
	case setCategory && categoryID != nil:
		err = setStreamCategories(ctx, tx, id, []int{*categoryID})
	case setCategory:
		err = setStreamCategories(ctx, tx, id, nil)
	}
	if err != nil {
		return nil, err
	}
	if p.RunMode != nil {
		r, err := setRunMode(ctx, tx, []int64{id}, *p.RunMode, nil, p.RunModeBy)
		if err == nil {
			err = r.Refused[id]
		}
		if err != nil {
			return nil, err
		}
	}
	if p.Backups != nil {
		err = setSources(ctx, tx, id, *p.Backups)
	} else if p.SourceURL != nil {
		err = dropMainBackups(ctx, tx, []int64{id})
	}
	if err != nil {
		return nil, err
	}
	st, err := scanStream(tx.QueryRow(ctx, streamSelect+` WHERE s.id = $1`, id))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.lists.invalidate()
	return st, nil
}

// setStreamCategories replaces a stream's categories; the first id becomes the
// primary category (streams.category_id), an empty list clears it.
func setStreamCategories(ctx context.Context, tx pgx.Tx, streamID int64, ids []int) error {
	seen := map[int]bool{}
	clean := make([]int32, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			clean = append(clean, int32(id))
		}
	}
	// kept categories keep the channel's position in them; new ones add it at the end
	if _, err := tx.Exec(ctx, `DELETE FROM stream_categories WHERE stream_id = $1 AND NOT (category_id = ANY($2::int[]))`, streamID, clean); err != nil {
		return err
	}
	if len(clean) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO stream_categories (stream_id, category_id)
			SELECT $1, unnest($2::int[]) ON CONFLICT DO NOTHING`, streamID, clean); err != nil {
			return mapErr(err)
		}
	}
	var primary *int32
	if len(clean) > 0 {
		primary = &clean[0]
	}
	_, err := tx.Exec(ctx, `UPDATE streams SET category_id = $2 WHERE id = $1`, streamID, primary)
	return err
}

// LockLineISP stores the provider a line with ISP lock was first used from;
// a provider stored before is kept (two first uses at the same time).
func (s *Store) LockLineISP(ctx context.Context, id int64, asn int64, name string) error {
	_, err := s.pool.Exec(ctx, `UPDATE users SET isp_asn = $2, isp_name = $3 WHERE id = $1 AND isp_lock AND isp_asn = 0`, id, asn, name)
	return err
}

// SetupCounts: what a new panel has so far (the dashboard's setup checklist).
type SetupCounts struct {
	Channels int `json:"channels"`
	Packages int `json:"packages"`
	Lines    int `json:"lines"`
	Nodes    int `json:"load_balancers"`
	VOD      int `json:"vod"` // movies and series of the libraries
	// what comes before the streams: where they go (categories), what is sold (bouquets), where they come from (providers)
	Categories int `json:"categories"`
	Bouquets   int `json:"bouquets"`
	Providers  int `json:"providers"`
	// a line watched something once (the statistics have a sample with a viewer): the test play
	Played bool `json:"played"`
}

// LinkUsage: the counts a panel linked to an IPTV OS account reports
// (internal/hqlink, K-179): lines, active lines, resellers of every level,
// active stream servers and the viewers they reported in the last five
// minutes. Counts only.
func (s *Store) LinkUsage(ctx context.Context) (lines, active, resellers, servers, viewers int64, err error) {
	err = s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM users),
		(SELECT count(*) FROM users WHERE status = 'active' AND (exp_date IS NULL OR exp_date > now())),
		(SELECT count(*) FROM admins WHERE role = 'reseller'),
		(SELECT count(*) FROM engine_servers WHERE status = 'active'),
		(SELECT COALESCE(sum(viewers), 0) FROM engine_servers WHERE status = 'active' AND last_report_at > now() - interval '5 minutes')`).
		Scan(&lines, &active, &resellers, &servers, &viewers)
	return
}

func (s *Store) SetupCounts(ctx context.Context) (SetupCounts, error) {
	var c SetupCounts
	err := s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM streams), (SELECT count(*) FROM packages WHERE NOT is_addon),
		(SELECT count(*) FROM users), (SELECT count(*) FROM nodes), (SELECT count(*) FROM vod_items),
		(SELECT count(*) FROM categories), (SELECT count(*) FROM bouquets), (SELECT count(*) FROM providers),
		EXISTS (SELECT 1 FROM stat_samples WHERE viewers > 0 OR lines > 0 OR vod > 0) OR EXISTS (SELECT 1 FROM stat_channels WHERE viewer_minutes > 0 OR peak > 0)`).
		Scan(&c.Channels, &c.Packages, &c.Lines, &c.Nodes, &c.VOD, &c.Categories, &c.Bouquets, &c.Providers, &c.Played)
	return c, err
}

// LinesDue counts the lines to be renewed, as the list's filter does: no
// trial, neither disabled nor banned, ending within d or ended in the last d;
// a running line whose owner's lines are paused is left out.
func (s *Store) LinesDue(ctx context.Context, d time.Duration, paused func(owner int64) bool) (int, error) {
	rows, err := s.pool.Query(ctx, `SELECT COALESCE(owner_id, 0), count(*) FILTER (WHERE exp_date > now()), count(*) FILTER (WHERE exp_date <= now())
		FROM users WHERE NOT is_trial AND status NOT IN ('disabled', 'banned') AND exp_date > now() - $1::interval AND exp_date < now() + $1::interval AND start_hours IS NULL
		GROUP BY 1`, d)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var owner int64
		var running, ended int
		if err := rows.Scan(&owner, &running, &ended); err != nil {
			return 0, err
		}
		n += ended
		if owner == 0 || paused == nil || !paused(owner) {
			n += running
		}
	}
	return n, rows.Err()
}

// Clock is the database's time, by which rows are dated. A list "as of now"
// takes it, so that no row is newer than the list only because the clocks of
// the panel and the database differ.
func (s *Store) Clock(ctx context.Context) (t time.Time, err error) {
	err = s.pool.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&t)
	return t, err
}
