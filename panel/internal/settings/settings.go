// Package settings holds panel settings that can be changed at runtime
// (Settings page). Values live in the settings table and are kept in memory;
// hot paths (player API, stream hook) read them without touching the database.
package settings

import (
	"context"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/linkbase"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// Values is an immutable snapshot of all settings.
type Values struct {
	RegistrationEnabled bool `json:"registration_enabled"`

	// The server (Settings › General): name in apps and e-mails, default
	// language, timezone of days and reports, release channel of updates.
	ServerName    string `json:"server_name"`
	ServerLogo    string `json:"server_logo"` // /brand/0-….png: the panel's logo (web player, panel), "" = IPTVOS
	DefaultLang   string `json:"default_lang"`
	Timezone      string `json:"timezone"`
	UpdateChannel string `json:"update_channel"`

	// Access codes: the first path segment of the panels, like XUI. Team
	// accounts sign in only under AdminPath, resellers only under ResellerPath.
	AdminPath    string `json:"admin_path"`
	ResellerPath string `json:"reseller_path"`
	// PanelURL is the panel address for links in e-mails while PUBLIC_URL is not
	// set, learned from the owner's own sign-ins (never from other requests).
	PanelURL string `json:"panel_url"`

	PlaylistEnabled bool `json:"playlist_enabled"` // get.php M3U download
	// PlaylistLibrary: the M3U playlist also lists the library's movies and
	// the episodes of its series (VOD OS, remote and XUI titles), like XUI's
	// m3u_plus. Off: only channels and VOD streams (a short list for players
	// that load everything at once).
	PlaylistLibrary bool `json:"playlist_library"`
	// RadioType: the player API tells radio stations to apps as
	// stream_type "radio_streams". Off: as "live", like every channel (apps
	// without a radio section list only those).
	RadioType     bool   `json:"radio_type"`
	PlaylistLinks string `json:"playlist_links"` // stream links in playlists: play (encrypted) | legacy | token
	// PlaylistURLStyle is the form of the playlist links the panel hands out
	// (PlaylistURL): xui /playlist/u/p/type (default) | legacy get.php?….
	PlaylistURLStyle string `json:"playlist_url_style"`
	TokenTTLHours    int    `json:"token_ttl_hours"` // how long a playlist's stream links open (playlist_links token, or bind_token_ip)
	BindTokenIP      bool   `json:"bind_token_ip"`   // a playlist's stream links open only from the address that loaded it (xtream/linkguard.go)

	// Origin protection: Cloudflare in front (the visitor's address from
	// CF-Connecting-IP, believed only from Cloudflare's networks).
	CFMode bool `json:"cf_mode"`
	// Security rules (Security page, table net_rules): one entry per line.
	UABlocklist          string `json:"-"`                      // blocked user agents, substring match
	UAExactList          string `json:"-"`                      // blocked user agents, the whole text
	IPBlocklist          string `json:"-"`                      // blocked IPs / CIDRs
	AllowIPs             string `json:"-"`                      // never blocked: IPs / CIDRs
	BlockASNs            string `json:"-"`                      // blocked networks (every request refused)
	AllowASNs            string `json:"-"`                      // never blocked networks
	BruteforceMax        int    `json:"bruteforce_max"`         // failed logins per IP / 15 min (0 = off)
	BruteforceBanMinutes int    `json:"bruteforce_ban_minutes"` // temporary IP ban
	APIPerMinute         int    `json:"api_per_minute"`         // player API + playlist requests per IP (0 = off)
	PlaylistPerHour      int    `json:"playlist_per_hour"`      // M3U downloads per line (0 = off)
	// UARefuseEmpty refuses clients that send no user agent (off: they pass,
	// unless the rule "<empty>" is on the list).
	UARefuseEmpty bool `json:"ua_refuse_empty"`
	// The panel's country rule (Security › Countries): off | allow (only the
	// listed countries) | block (the listed countries). CountryList: ISO codes,
	// "DE,AT". A line's own countries and the never-block list win; an
	// unknown country passes.
	CountryMode string `json:"country_mode"`
	CountryList string `json:"country_list"`

	// Addresses of older panels that receivers, plugins and old apps saved
	// (xtream/legacy.go), each with its own switch. Off unless the operator
	// needs one: every one of them is one more address that takes a line's
	// user name and password.
	LegacyPanelAPI   bool `json:"legacy_panel_api"`   // /panel_api.php
	LegacyEnigma2    bool `json:"legacy_enigma2"`     // /enigma2.php
	LegacyEPGPath    bool `json:"legacy_epg_path"`    // /epg/<user>/<password>[/gz]
	LegacyPlayerPath bool `json:"legacy_player_path"` // /player_api/<user>/<password>[/<action>]

	RequestsEnabled bool `json:"requests_enabled"` // resellers / lines may request titles
	RequestsPerDay  int  `json:"requests_per_day"` // per requester (0 = unlimited); requests always wait for the owner or an admin

	AutoUpdateAgents bool `json:"auto_update_agents"` // managed load balancers follow the panel version (on unless the owner switched it off: then they are updated on Servers)
	AutoUpdateMain   bool `json:"auto_update_main"`   // kept for API clients, without effect: Main is updated with the panel
	EPGAutoMap       bool `json:"epg_auto_map"`       // link channels without EPG id after every guide and channel import

	DefaultAdultMode string `json:"default_adult_mode"` // allow | pin | hide for new lines
	// DefaultContentLanguage: the TMDB language of a new movie / series category
	// whose name has no language tag ("DE | …"); "" = the library's language (#516).
	DefaultContentLanguage string `json:"default_content_language"`
	// VODListing: how players list a film or series that is there in several
	// languages – each (every language its own entry, as before) or work (one
	// per title, under the line's default version); a line can say otherwise.
	VODListing string `json:"vod_listing"`
	// RatingCountry: the country whose age rating a title gets from TMDB (ISO
	// code, "DE"); "" = by the panel's languages (vod.RatingCountryOf). A title
	// the country has not rated gets the next best country's.
	RatingCountry string `json:"rating_country"`
	// EPGLanguages: the languages a guide's titles and descriptions are kept
	// in besides its first ones, two letters each, separated by commas
	// ("de,en"; "" = only the first title, as before). See GuideLanguages.
	EPGLanguages string `json:"epg_languages"`
	// TMDB (#516): requests per second of the metadata fetches (and the
	// panel's searches), and the optional periodic refresh of every title's
	// metadata (days; 0 = off: a title is fetched once, scans by hand).
	TMDBRate            int `json:"tmdb_rate"`
	MetadataRefreshDays int `json:"metadata_refresh_days"`

	// Own set-top box portal (/c/).
	PortalName    string `json:"portal_name"`     // shown on the boxes (empty = server name)
	PortalLogo    string `json:"portal_logo"`     // image URL
	PortalColor   string `json:"portal_color"`    // accent colour #rrggbb
	PortalCSS     string `json:"portal_css"`      // custom stylesheet for an own design
	StbLockSerial bool   `json:"stb_lock_serial"` // a MAC only works on the box it was first used on
	StbBoxesOnly  bool   `json:"stb_boxes_only"`  // only real boxes: serial + device id required, browsers refused
	// Every MAG line has its own secret portal URL (/s/<token>/c/). On: the
	// shared /c/ portal refuses MAG sign-ins; off: both addresses work.
	StbPortalPerLine bool `json:"stb_portal_per_line"`

	// Test lines of reseller accounts (defaults; a reseller group or an account can have its own).
	TrialsPerDay    int `json:"trials_per_day"`    // test lines a reseller may create per day (0 = none)
	TrialsMaxActive int `json:"trials_max_active"` // test lines running at the same time (0 = no cap)

	// The reseller group of self-registered accounts (0 = Master Reseller,
	// or the first group when that is gone).
	RegisterGroupID int `json:"register_group_id"`

	// Sign-out after inactivity in minutes (0 = only the long session limit):
	// the panels (team and resellers) and the customer area.
	IdleTimeoutMin         int `json:"idle_timeout_min"`
	CustomerIdleTimeoutMin int `json:"customer_idle_timeout_min"`

	// ALTCHA (proof of work) on sign-in, registration and password reset.
	AltchaEnabled bool `json:"altcha_enabled"`

	// Support tickets.
	TicketsAutoCloseDays int `json:"tickets_autoclose_days"` // resolved tickets close after (0 = never)
	TicketsReopenDays    int `json:"tickets_reopen_days"`    // a reply reopens a closed ticket within (0 = never)
	TicketsPerDay        int `json:"tickets_per_day"`        // new customer tickets per line and day
	TicketsFileMB        int `json:"tickets_file_mb"`        // largest attachment
	// Public status page (/status, #187): the components' state, incidents
	// and maintenance without signing in. The checks run every
	// StatusCheckMinutes; a problem is public after StatusOutageMinutes (and
	// three failed checks). StatusGroupServers shows the stream servers as
	// one "Playback" row instead of one row per server.
	StatusPage          bool `json:"status_page"`
	StatusCheckMinutes  int  `json:"status_check_minutes"`
	StatusOutageMinutes int  `json:"status_outage_minutes"`
	StatusGroupServers  bool `json:"status_group_servers"`

	// Retention in days (0 = keep forever): old rows are deleted automatically.
	RetainAuditDays     int `json:"retain_audit_days"`
	RetainRequestsDays  int `json:"retain_requests_days"`
	RetainReportsDays   int `json:"retain_reports_days"`
	RetainIPHistoryDays int `json:"retain_ip_history_days"`
	RetainStatsDays     int `json:"retain_stats_days"`
	RetainRefusalsDays  int `json:"retain_refusals_days"`
	RetainEventsDays    int `json:"retain_events_days"` // Streams › Events

	// WatchHistory keeps what each line watched (store.AddLineHistory), for
	// so many days; off unless the operator wants it.
	WatchHistory           bool `json:"watch_history"`
	RetainWatchHistoryDays int  `json:"retain_watch_history_days"`

	// Account sharing: more distinct IPs / countries per line within 24 h
	// than allowed raises an alert (0 = rule off).
	ShareMaxIPs       int    `json:"share_max_ips"`
	RestreamMaxIPs    int    `json:"restream_max_ips"` // server IPs / networks a restream line may whitelist
	ShareMaxCountries int    `json:"share_max_countries"`
	ShareAction       string `json:"share_action"` // notify | disable

	// Messages to customers (shown by IPTV apps and the web player).
	BroadcastMessage   string `json:"broadcast_message"`    // to every line (empty = none)
	ExpiryNoticeDays   int    `json:"expiry_notice_days"`   // warn lines this many days before expiry (0 = off)
	ResellerExpiryMail bool   `json:"reseller_expiry_mail"` // daily e-mail to resellers about their expiring lines

	// ResellerAPI: resellers may use the API with their own keys (each
	// account also needs the permission "api", its group's or its override).
	ResellerAPI bool `json:"reseller_api"`

	// VPN / proxy / data centre block for lines (exempt: lines with allow_vpn).
	VPNBlock     bool   `json:"vpn_block"`
	VPNDetection string `json:"vpn_detection"`  // builtin (ASN list) | proxycheck (proxycheck.io, more exact)
	VPNBlockASNs string `json:"vpn_block_asns"` // extra networks to treat as VPN, one ASN per line

	// A line charge can be given back this many minutes after it was booked (0 = never).
	CreditRefundMinutes int `json:"credit_refund_minutes"`
	// Unlimited plans: days an unpaid plan stays usable before its lines stop.
	PlanGraceDays int `json:"plan_grace_days"`

	// Manual source check of a channel: at most this many seconds (5–60).
	StreamCheckSeconds int `json:"stream_check_seconds"`
	// Title sync: channels with it on take their provider's name every N hours (0 = off).
	TitleSyncHours int `json:"title_sync_hours"`
	// A channel with this many failures within the window counts as unstable.
	HealthWindowHours   int `json:"health_window_hours"`
	HealthUnstableFails int `json:"health_unstable_fails"`
	// HealthCheckHours: a channel that neither played nor was checked for so
	// many hours is started briefly to see whether it works (0: never).
	HealthCheckHours int `json:"health_check_hours"`

	// Live delivery defaults (each channel can override them):
	// StreamTSOutput: what an app asking for .ts gets – "ts" (one MPEG-TS
	// stream) or "hls"; StreamHLSMode: what .m3u8 gets ("hls"). The 1.x
	// delivery settings (segments, buffer, idle close, source timeout, TS
	// passthrough, the frozen-picture restart) are gone with it (#61); their
	// rows stay in the table, unread.
	StreamTSOutput string `json:"stream_ts_output"`
	StreamHLSMode  string `json:"stream_hls_mode"` // "llhls" is still accepted from API clients and plays as "hls"

	// MagPortalHost: host of MAG portal URLs instead of the line base (e.g. mag.example.com).
	MagPortalHost string `json:"mag_portal_host"`
	// The rows of the removed apps module and VPN (#39: playlist_logins,
	// hide_server_address…, app_*, vpn_enabled, vpn_mode, vpn_dns,
	// vpn_show_region) stay in the table, unread.

	vpnBlock map[int64]bool
	loc      *time.Location

	uaList    []string
	uaExact   map[string]bool
	countries map[string]bool
	ipList    []netip.Prefix
	allowList []netip.Prefix
	asnBlock  map[int64]bool
	asnAllow  map[int64]bool
}

// defaultAdminPath is the admin access code when none is stored (ADMIN_PATH).
var defaultAdminPath = "admin"

// SetDefaultAdminPath sets the access code used while none is stored in the
// settings (install.sh writes a random one to .env as ADMIN_PATH).
func SetDefaultAdminPath(p string) {
	if savedAccessCode(p) && p != "reseller" { // the installation's code: it exists
		defaultAdminPath = p
	}
}

// languages are the codes default_lang may take (the bundle's locales).
var languages []string

// SetLanguages sets the languages the panel can be shown in.
func SetLanguages(codes []string) { languages = codes }

func defaults() Values {
	return Values{
		ServerName: "IPTVOS", DefaultLang: "en", Timezone: "UTC", UpdateChannel: "stable",
		RegistrationEnabled: true, PlaylistEnabled: true, PlaylistLibrary: true, TokenTTLHours: 24, AdminPath: defaultAdminPath, ResellerPath: "reseller", PlaylistLinks: "play", PlaylistURLStyle: "xui",
		BruteforceMax: 10, BruteforceBanMinutes: 60, APIPerMinute: 300, PlaylistPerHour: 30,
		RequestsEnabled: true, RequestsPerDay: 10,
		AutoUpdateAgents: true, AutoUpdateMain: true, EPGAutoMap: true, DefaultAdultMode: "allow", VODListing: "each",
		PortalColor: "#3b82f6", StbLockSerial: true, StbBoxesOnly: false, StbPortalPerLine: true, TrialsPerDay: 5, TrialsMaxActive: 20, IdleTimeoutMin: 20, CustomerIdleTimeoutMin: 20, AltchaEnabled: true, StatusPage: true, StatusCheckMinutes: 5, StatusOutageMinutes: 10, TicketsAutoCloseDays: 3, TicketsReopenDays: 14, TicketsPerDay: 5, TicketsFileMB: 5,
		RetainAuditDays: 90, RetainRequestsDays: 180, RetainReportsDays: 90, RetainIPHistoryDays: 30, RetainStatsDays: 400, RetainWatchHistoryDays: 7, RetainRefusalsDays: 30, RetainEventsDays: 14, CountryMode: "off",
		ShareMaxIPs: 10, ShareMaxCountries: 2, ShareAction: "notify", RestreamMaxIPs: 100,
		ExpiryNoticeDays: 7, ResellerExpiryMail: true, ResellerAPI: true, VPNDetection: "builtin", HealthWindowHours: 6, HealthUnstableFails: 10, StreamCheckSeconds: 15, TitleSyncHours: 1, CreditRefundMinutes: 30, PlanGraceDays: 3, TMDBRate: 10,
		StreamTSOutput: "ts", StreamHLSMode: "hls",
	}
}

// hostRe: a bare host name (no scheme, path or port).
var hostRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}$`)

// MagPortalBase is the base of MAG portal URLs: the configured portal host
// with the scheme of base, else base itself.
func (v *Values) MagPortalBase(base string) string {
	if v.MagPortalHost == "" {
		return base
	}
	scheme := "https"
	if strings.HasPrefix(base, "http://") {
		scheme = "http"
	}
	return scheme + "://" + v.MagPortalHost
}

// ErrInvalid is returned for a value that fails validation; Field names it.
type ErrInvalid struct{ Field string }

func (e ErrInvalid) Error() string { return "invalid setting: " + e.Field }

type Service struct {
	st       *store.Store
	banned   func(ctx context.Context, ip string) bool // temporary bans (Redis)
	asnOf    func(ip string) int64                     // network of an IP (blocked / never-block networks)
	cur      atomic.Pointer[Values]
	onChange []func(*Values)
}

func New(st *store.Store) *Service {
	s := &Service{st: st}
	d := defaults()
	d.compile()
	s.cur.Store(&d)
	return s
}

// SetBanCheck plugs in the lookup of temporary IP bans.
func (s *Service) SetBanCheck(f func(ctx context.Context, ip string) bool) { s.banned = f }

// SetASNLookup plugs in the network (ASN) of an IP, for blocked networks.
func (s *Service) SetASNLookup(f func(ip string) int64) { s.asnOf = f }

// Allowed reports whether ip is never blocked (its IP or its network is on the never-block list).
func (s *Service) Allowed(ip string) bool {
	v := s.Get()
	if v.IPAllowed(ip) {
		return true
	}
	return len(v.asnAllow) > 0 && s.asnOf != nil && v.ASNAllowed(s.asnOf(ip))
}

// Blocked reports whether ip is on the blocklist, in a blocked network or
// temporarily banned – unless it is never blocked.
func (s *Service) Blocked(ctx context.Context, ip string) bool {
	return s.BlockReason(ctx, ip) != ""
}

// ruleStrings turns the rules into the lists the snapshot compiles.
func ruleStrings(rules []store.NetRule) map[string]string {
	out := map[string]string{}
	for _, r := range rules {
		out[r.Kind] += r.Value + "\n"
	}
	return out
}

// OnChange registers a callback run after every (re)load.
func (s *Service) OnChange(f func(*Values)) { s.onChange = append(s.onChange, f) }

// Get returns the current snapshot (never nil).
func (s *Service) Get() *Values { return s.cur.Load() }

// Load reads all settings from the database.
func (s *Service) Load(ctx context.Context) error {
	m, err := s.st.AllSettings(ctx)
	if err != nil {
		return err
	}
	v := defaults()
	v.apply(m, true)
	rules, err := s.st.ActiveNetRules(ctx)
	if err != nil {
		return err
	}
	rs := ruleStrings(rules)
	v.IPBlocklist, v.UABlocklist, v.AllowIPs, v.BlockASNs, v.AllowASNs = rs["block_ip"], rs["block_ua"], rs["allow_ip"], rs["block_asn"], rs["allow_asn"]
	v.UAExactList = rs["block_ua_exact"]
	// Never lock the operator out with a broken access code.
	if !savedAccessCode(v.AdminPath) {
		v.AdminPath = defaultAdminPath
	}
	if !savedAccessCode(v.ResellerPath) || v.ResellerPath == v.AdminPath {
		v.ResellerPath = "reseller"
		if v.AdminPath == "reseller" {
			v.ResellerPath = "resellers"
		}
	}
	v.compile()
	s.cur.Store(&v)
	for _, f := range s.onChange {
		f(&v)
	}
	return nil
}

// Defaults are the values of a panel nothing was changed on (Settings ›
// Changed lists what differs, and resets it).
func Defaults() Values { return defaults() }

// Keys are the settings a PATCH takes (Settings › Export / Import), sorted.
func Keys() []string {
	out := make([]string, 0, len(fields))
	for k := range fields {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Run reloads periodically so several core instances converge.
func (s *Service) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = s.Load(ctx)
		}
	}
}

// Update validates and stores a partial change (JSON field name -> value).
func (s *Service) Update(ctx context.Context, patch map[string]any) (*Values, error) {
	next := *s.Get()
	str := map[string]string{}
	for k, raw := range patch {
		val, err := normalize(k, raw)
		if t, ok := raw.(string); ok && err != nil && sameAccessCode(k, t, &next) {
			val, err = strings.ToLower(strings.TrimSpace(t)), nil // the code in use is sent back unchanged
		}
		if err != nil {
			return nil, err
		}
		str[k] = val
	}
	next.apply(str, false)
	if err := next.compile(); err != nil {
		return nil, err
	}
	for k, v := range str {
		if err := s.st.SetSetting(ctx, k, v); err != nil {
			return nil, err
		}
	}
	if err := s.Load(ctx); err != nil {
		return nil, err
	}
	return s.Get(), nil
}

// envImportedKey marks that SERVER_NAME, DEFAULT_LANG, TIMEZONE and
// UPDATE_CHANNEL of the server configuration were taken over once.
const envImportedKey = "general_env_imported"

// ImportEnv takes the server settings of the server configuration (.env)
// into the database once, on the first start: keys already stored are kept,
// invalid values skipped. Afterwards only the panel's values count.
func (s *Service) ImportEnv(ctx context.Context, env map[string]string) error {
	m, err := s.st.AllSettings(ctx)
	if err != nil || m[envImportedKey] != "" {
		return err
	}
	for k, raw := range env {
		if _, stored := m[k]; stored || raw == "" {
			continue
		}
		if val, err := normalize(k, raw); err == nil {
			if err := s.st.SetSetting(ctx, k, val); err != nil {
				return err
			}
		}
	}
	if err := s.st.SetSetting(ctx, envImportedKey, "1"); err != nil {
		return err
	}
	return s.Load(ctx)
}

// maxGuideLanguages: every language kept is a copy of the texts of the
// programmes that have it.
const maxGuideLanguages = 8

// GuideLanguages are the languages guides are kept in besides their first
// titles (EPGLanguages), none = only those.
func (v *Values) GuideLanguages() []string {
	if v.EPGLanguages == "" {
		return nil
	}
	return strings.Split(v.EPGLanguages, ",")
}

type kind int

const (
	kBool kind = iota
	kInt
	kText
)

var fields = map[string]struct {
	k        kind
	min, max int
}{
	"registration_enabled":      {k: kBool},
	"server_name":               {k: kText},
	"server_logo":               {k: kText},
	"default_lang":              {k: kText},
	"timezone":                  {k: kText},
	"update_channel":            {k: kText},
	"admin_path":                {k: kText},
	"restream_max_ips":          {kInt, 1, 1000},
	"reseller_path":             {k: kText},
	"panel_url":                 {k: kText},
	"playlist_enabled":          {k: kBool},
	"playlist_library":          {k: kBool},
	"radio_type":                {k: kBool},
	"playlist_links":            {k: kText},
	"playlist_url_style":        {k: kText},
	"bind_token_ip":             {k: kBool},
	"cf_mode":                   {k: kBool},
	"token_ttl_hours":           {kInt, 1, 24 * 30},
	"bruteforce_max":            {kInt, 0, 1000},
	"bruteforce_ban_minutes":    {kInt, 1, 7 * 24 * 60},
	"api_per_minute":            {kInt, 0, 100000},
	"playlist_per_hour":         {kInt, 0, 10000},
	"legacy_panel_api":          {k: kBool},
	"legacy_enigma2":            {k: kBool},
	"legacy_epg_path":           {k: kBool},
	"legacy_player_path":        {k: kBool},
	"requests_enabled":          {k: kBool},
	"requests_per_day":          {kInt, 0, 1000},
	"auto_update_agents":        {k: kBool},
	"auto_update_main":          {k: kBool},
	"epg_auto_map":              {k: kBool},
	"retain_audit_days":         {kInt, 0, 3650},
	"retain_requests_days":      {kInt, 0, 3650},
	"retain_reports_days":       {kInt, 0, 3650},
	"retain_ip_history_days":    {kInt, 0, 3650},
	"retain_stats_days":         {kInt, 0, 3650},
	"retain_refusals_days":      {kInt, 1, 365},
	"retain_events_days":        {kInt, 1, 90},
	"ua_refuse_empty":           {k: kBool},
	"country_mode":              {k: kText},
	"country_list":              {k: kText},
	"watch_history":             {k: kBool},
	"retain_watch_history_days": {kInt, 1, 365},
	"share_max_ips":             {kInt, 0, 1000},
	"share_max_countries":       {kInt, 0, 250},
	"share_action":              {k: kText},
	"broadcast_message":         {k: kText},
	"expiry_notice_days":        {kInt, 0, 60},
	"reseller_expiry_mail":      {k: kBool},
	"reseller_api":              {k: kBool},
	"default_adult_mode":        {k: kText},
	"default_content_language":  {k: kText},
	"vod_listing":               {k: kText},
	"rating_country":            {k: kText},
	"epg_languages":             {k: kText},
	"portal_name":               {k: kText},
	"portal_logo":               {k: kText},
	"portal_color":              {k: kText},
	"portal_css":                {k: kText},
	"stb_lock_serial":           {k: kBool},
	"stb_boxes_only":            {k: kBool},
	"stb_portal_per_line":       {k: kBool},
	"trials_per_day":            {kInt, 0, 1000},
	"trials_max_active":         {kInt, 0, 10000},
	"register_group_id":         {kInt, 0, 1000000000},
	"idle_timeout_min":          {kInt, 0, 1440},
	"customer_idle_timeout_min": {kInt, 0, 1440},
	"altcha_enabled":            {k: kBool},
	"tickets_autoclose_days":    {kInt, 0, 60},
	"tickets_reopen_days":       {kInt, 0, 365},
	"tickets_per_day":           {kInt, 1, 100},
	"tickets_file_mb":           {kInt, 1, 20},
	"status_page":               {k: kBool},
	"status_check_minutes":      {kInt, 1, 15},
	"status_outage_minutes":     {kInt, 5, 60},
	"status_group_servers":      {k: kBool},
	"vpn_block":                 {k: kBool},
	"vpn_detection":             {k: kText},
	"vpn_block_asns":            {k: kText},
	"stream_check_seconds":      {kInt, 5, 60},
	"health_check_hours":        {kInt, 0, 168},
	"credit_refund_minutes":     {kInt, 0, 1440},
	"plan_grace_days":           {kInt, 0, 30},
	"tmdb_rate":                 {kInt, 1, 40},
	"metadata_refresh_days":     {kInt, 0, 365},
	"title_sync_hours":          {kInt, 0, 24},
	"health_window_hours":       {kInt, 1, 168},
	"health_unstable_fails":     {kInt, 1, 1000},
	"stream_ts_output":          {k: kText},
	"stream_hls_mode":           {k: kText},
	"mag_portal_host":           {k: kText},
}

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// channelRe: a release channel name (beta, stable …).
var channelRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,19}$`)

// accessRe: an access code is one lowercase path segment.
var accessRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{2,39}$`)

// reservedPaths are first path segments the panel already uses.
var reservedPaths = map[string]bool{
	"api": true, "c": true, "stalker_portal": true, "live": true, "movie": true, "series": true, "timeshift": true,
	"streaming": true, "account": true, "shop": true, "player": true, "static": true, "logos": true, "stb": true,
	"healthz": true, "brand": true, "stream": true, "t": true, "v": true, "play": true, "playlist": true, "xmltv": true, "get.php": true, "player_api.php": true, "xmltv.php": true, "favicon.ico": true, "robots.txt": true,
}

// reservedLater are first path segments the panel took into use when access
// codes already existed (the addresses of older panels, xtream/legacy.go).
// No new access code may be one of them, but a code that is saved goes on
// working: the panels answer their code before any other route (web.Panels).
var reservedLater = map[string]bool{"epg": true, "player_api": true}

// ValidAccessCode reports whether s can be chosen as a panel's first path
// segment.
func ValidAccessCode(s string) bool { return savedAccessCode(s) && !reservedLater[s] }

// sameAccessCode: a change names the access code that is in use.
func sameAccessCode(key, val string, cur *Values) bool {
	val = strings.ToLower(strings.TrimSpace(val))
	return savedAccessCode(val) && (key == "admin_path" && val == cur.AdminPath || key == "reseller_path" && val == cur.ResellerPath)
}

// savedAccessCode reports whether s, an access code that is already in use,
// can stay one.
func savedAccessCode(s string) bool { return accessRe.MatchString(s) && !reservedPaths[s] }

func normalize(key string, raw any) (string, error) {
	f, ok := fields[key]
	if !ok {
		return "", ErrInvalid{key}
	}
	switch f.k {
	case kBool:
		b, ok := raw.(bool)
		if !ok {
			return "", ErrInvalid{key}
		}
		return strconv.FormatBool(b), nil
	case kInt:
		n, ok := raw.(float64) // JSON numbers
		if !ok || n != float64(int(n)) || int(n) < f.min || int(n) > f.max {
			return "", ErrInvalid{key}
		}
		return strconv.Itoa(int(n)), nil
	default:
		t, ok := raw.(string)
		if !ok || utf8.RuneCountInString(t) > 20000 { // letters, as the form and the manual count, not bytes
			return "", ErrInvalid{key}
		}
		if (key == "admin_path" || key == "reseller_path") && !ValidAccessCode(strings.ToLower(strings.TrimSpace(t))) {
			return "", ErrInvalid{key}
		}
		if key == "admin_path" || key == "reseller_path" {
			t = strings.ToLower(t)
		}
		if key == "panel_url" && t != "" && !linkbase.Valid(t) {
			return "", ErrInvalid{key}
		}
		if key == "server_logo" && t != "" && (len(t) > 200 || !strings.HasPrefix(t, "/brand/0-")) {
			return "", ErrInvalid{key}
		}
		if key == "server_name" {
			if t = strings.TrimSpace(t); t == "" || utf8.RuneCountInString(t) > 60 || strings.ContainsAny(t, "\r\n") {
				return "", ErrInvalid{key}
			}
		}
		if key == "default_lang" && !slices.Contains(languages, t) {
			return "", ErrInvalid{key}
		}
		if key == "timezone" {
			if _, err := time.LoadLocation(t); err != nil || t == "" || t == "Local" {
				return "", ErrInvalid{key}
			}
		}
		if key == "update_channel" && !channelRe.MatchString(t) {
			return "", ErrInvalid{key}
		}
		if key == "playlist_links" && t != "play" && t != "legacy" && t != "token" {
			return "", ErrInvalid{key}
		}
		if key == "playlist_url_style" && t != "xui" && t != "legacy" {
			return "", ErrInvalid{key}
		}
		if key == "stream_ts_output" && t != "ts" && t != "hls" {
			return "", ErrInvalid{key}
		}
		if key == "stream_hls_mode" && t != "hls" && t != "llhls" {
			return "", ErrInvalid{key}
		}
		if key == "default_adult_mode" && t != "allow" && t != "pin" && t != "hide" {
			return "", ErrInvalid{key}
		}
		if key == "default_content_language" && !vodparse.ValidLanguage(t) {
			return "", ErrInvalid{key}
		}
		if key == "epg_languages" {
			kept := vodparse.ShortLanguages(strings.Split(t, ","))
			if len(kept) > maxGuideLanguages || len(kept) != len(strings.FieldsFunc(t, func(r rune) bool { return r == ',' })) {
				return "", ErrInvalid{key}
			}
			t = strings.Join(kept, ",")
		}
		if key == "vod_listing" && t != "each" && t != "work" {
			return "", ErrInvalid{key}
		}
		if key == "rating_country" && t != "" && (len(t) != 2 || t != strings.ToUpper(t) || strings.Trim(t, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "") {
			return "", ErrInvalid{key}
		}
		if key == "vpn_detection" && t != "builtin" && t != "proxycheck" {
			return "", ErrInvalid{key}
		}
		if key == "country_mode" && t != "off" && t != "allow" && t != "block" {
			return "", ErrInvalid{key}
		}
		if key == "country_list" {
			if t, ok = NormCountries(t); !ok {
				return "", ErrInvalid{key}
			}
		}
		if key == "share_action" && t != "notify" && t != "disable" {
			return "", ErrInvalid{key}
		}
		if key == "broadcast_message" && utf8.RuneCountInString(t) > 500 {
			return "", ErrInvalid{key}
		}
		if key == "portal_color" && t != "" && !colorRe.MatchString(t) {
			return "", ErrInvalid{key}
		}
		if (key == "portal_name" && utf8.RuneCountInString(t) > 60) || (key == "portal_logo" && utf8.RuneCountInString(t) > 500) {
			return "", ErrInvalid{key}
		}
		if key == "portal_logo" && t != "" && !strings.HasPrefix(t, "https://") && !strings.HasPrefix(t, "http://") && !strings.HasPrefix(t, "/") {
			return "", ErrInvalid{key}
		}
		if key == "mag_portal_host" {
			t = strings.ToLower(strings.TrimSpace(t))
			if t != "" && !hostRe.MatchString(t) {
				return "", ErrInvalid{key}
			}
		}
		return strings.TrimSpace(strings.ReplaceAll(t, "\r", "")), nil
	}
}

func (v *Values) apply(m map[string]string, lenient bool) {
	b := func(k string, dst *bool) {
		if s, ok := m[k]; ok {
			*dst = s == "true"
		}
	}
	i := func(k string, dst *int) {
		if s, ok := m[k]; ok {
			if n, err := strconv.Atoi(s); err == nil {
				*dst = n
			}
		}
	}
	t := func(k string, dst *string) {
		if s, ok := m[k]; ok {
			*dst = s
		}
	}
	b("registration_enabled", &v.RegistrationEnabled)
	t("server_name", &v.ServerName)
	t("server_logo", &v.ServerLogo)
	t("default_lang", &v.DefaultLang)
	t("timezone", &v.Timezone)
	t("update_channel", &v.UpdateChannel)
	t("admin_path", &v.AdminPath)
	t("panel_url", &v.PanelURL)
	t("reseller_path", &v.ResellerPath)
	b("playlist_enabled", &v.PlaylistEnabled)
	b("playlist_library", &v.PlaylistLibrary)
	b("radio_type", &v.RadioType)
	t("playlist_links", &v.PlaylistLinks)
	t("playlist_url_style", &v.PlaylistURLStyle)
	b("bind_token_ip", &v.BindTokenIP)
	b("cf_mode", &v.CFMode)
	i("token_ttl_hours", &v.TokenTTLHours)
	i("bruteforce_max", &v.BruteforceMax)
	i("bruteforce_ban_minutes", &v.BruteforceBanMinutes)
	i("api_per_minute", &v.APIPerMinute)
	i("playlist_per_hour", &v.PlaylistPerHour)
	b("legacy_panel_api", &v.LegacyPanelAPI)
	b("legacy_enigma2", &v.LegacyEnigma2)
	b("legacy_epg_path", &v.LegacyEPGPath)
	b("legacy_player_path", &v.LegacyPlayerPath)
	b("requests_enabled", &v.RequestsEnabled)
	i("requests_per_day", &v.RequestsPerDay)
	b("auto_update_agents", &v.AutoUpdateAgents)
	b("auto_update_main", &v.AutoUpdateMain)
	b("epg_auto_map", &v.EPGAutoMap)
	i("retain_audit_days", &v.RetainAuditDays)
	i("retain_requests_days", &v.RetainRequestsDays)
	i("retain_reports_days", &v.RetainReportsDays)
	i("retain_ip_history_days", &v.RetainIPHistoryDays)
	i("retain_watch_history_days", &v.RetainWatchHistoryDays)
	i("retain_stats_days", &v.RetainStatsDays)
	i("retain_refusals_days", &v.RetainRefusalsDays)
	i("retain_events_days", &v.RetainEventsDays)
	b("ua_refuse_empty", &v.UARefuseEmpty)
	t("country_mode", &v.CountryMode)
	t("country_list", &v.CountryList)
	i("share_max_ips", &v.ShareMaxIPs)
	i("restream_max_ips", &v.RestreamMaxIPs)
	i("share_max_countries", &v.ShareMaxCountries)
	t("share_action", &v.ShareAction)
	t("broadcast_message", &v.BroadcastMessage)
	i("expiry_notice_days", &v.ExpiryNoticeDays)
	b("reseller_expiry_mail", &v.ResellerExpiryMail)
	b("reseller_api", &v.ResellerAPI)
	t("default_adult_mode", &v.DefaultAdultMode)
	t("default_content_language", &v.DefaultContentLanguage)
	t("vod_listing", &v.VODListing)
	t("rating_country", &v.RatingCountry)
	t("epg_languages", &v.EPGLanguages)
	t("portal_name", &v.PortalName)
	t("portal_logo", &v.PortalLogo)
	t("portal_color", &v.PortalColor)
	t("portal_css", &v.PortalCSS)
	b("stb_lock_serial", &v.StbLockSerial)
	b("stb_boxes_only", &v.StbBoxesOnly)
	b("stb_portal_per_line", &v.StbPortalPerLine)
	i("trials_per_day", &v.TrialsPerDay)
	i("trials_max_active", &v.TrialsMaxActive)
	i("register_group_id", &v.RegisterGroupID)
	i("idle_timeout_min", &v.IdleTimeoutMin)
	i("customer_idle_timeout_min", &v.CustomerIdleTimeoutMin)
	b("altcha_enabled", &v.AltchaEnabled)
	i("tickets_autoclose_days", &v.TicketsAutoCloseDays)
	i("tickets_reopen_days", &v.TicketsReopenDays)
	i("tickets_per_day", &v.TicketsPerDay)
	i("tickets_file_mb", &v.TicketsFileMB)
	b("status_page", &v.StatusPage)
	i("status_check_minutes", &v.StatusCheckMinutes)
	i("status_outage_minutes", &v.StatusOutageMinutes)
	b("status_group_servers", &v.StatusGroupServers)
	b("watch_history", &v.WatchHistory)
	b("vpn_block", &v.VPNBlock)
	t("vpn_detection", &v.VPNDetection)
	t("vpn_block_asns", &v.VPNBlockASNs)
	i("stream_check_seconds", &v.StreamCheckSeconds)
	i("credit_refund_minutes", &v.CreditRefundMinutes)
	i("plan_grace_days", &v.PlanGraceDays)
	i("tmdb_rate", &v.TMDBRate)
	i("metadata_refresh_days", &v.MetadataRefreshDays)
	i("title_sync_hours", &v.TitleSyncHours)
	i("health_window_hours", &v.HealthWindowHours)
	i("health_unstable_fails", &v.HealthUnstableFails)
	i("health_check_hours", &v.HealthCheckHours)
	t("stream_ts_output", &v.StreamTSOutput)
	t("stream_hls_mode", &v.StreamHLSMode)
	t("mag_portal_host", &v.MagPortalHost)
	if lenient && v.TokenTTLHours < 1 {
		v.TokenTTLHours = 24
	}
	if lenient && v.ServerName == "" {
		v.ServerName = "IPTVOS"
	}
}

// compile parses the block lists; invalid IP lines are reported.
func (v *Values) compile() error {
	v.uaList = nil // never reuse the previous snapshot's array
	for _, l := range lines(v.UABlocklist) {
		v.uaList = append(v.uaList, strings.ToLower(l))
	}
	v.uaExact = map[string]bool{}
	for _, l := range lines(v.UAExactList) {
		v.uaExact[strings.ToLower(l)] = true
	}
	v.countries = map[string]bool{}
	for _, c := range strings.Split(v.CountryList, ",") {
		if c != "" {
			v.countries[c] = true
		}
	}
	v.ipList = nil
	var bad error
	var ok bool
	if v.vpnBlock, ok = asnSet(v.VPNBlockASNs); !ok {
		bad = ErrInvalid{"vpn_block_asns"}
	}
	if v.AdminPath == v.ResellerPath {
		bad = ErrInvalid{"reseller_path"}
	}
	for _, l := range lines(v.IPBlocklist) {
		p, err := parsePrefix(l)
		if err != nil {
			bad = ErrInvalid{"ip_blocklist"}
			continue
		}
		v.ipList = append(v.ipList, p)
	}
	v.allowList = nil
	for _, l := range lines(v.AllowIPs) {
		if p, err := parsePrefix(l); err == nil {
			v.allowList = append(v.allowList, p)
		}
	}
	v.asnBlock, _ = asnSet(v.BlockASNs)
	v.asnAllow, _ = asnSet(v.AllowASNs)
	if v.loc, _ = time.LoadLocation(v.Timezone); v.loc == nil {
		v.loc = time.UTC
	}
	return bad
}

// Location is the panel's timezone (days of statistics, reports, support hours).
func (v *Values) Location() *time.Location {
	if v.loc == nil {
		return time.UTC
	}
	return v.loc
}

func lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		return p.Masked(), err
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// IPBlocked reports whether ip matches the IP blocklist (never-block IPs win).
func (v *Values) IPBlocked(ip string) bool {
	return inList(v.ipList, ip) && !v.IPAllowed(ip)
}

// IPAllowed reports whether ip is on the never-block list.
func (v *Values) IPAllowed(ip string) bool { return inList(v.allowList, ip) }

// ASNBlocked reports whether a network is blocked (never-block networks win).
func (v *Values) ASNBlocked(asn int64) bool { return asn != 0 && v.asnBlock[asn] && !v.asnAllow[asn] }

// ASNAllowed reports whether a network is on the never-block list.
func (v *Values) ASNAllowed(asn int64) bool { return asn != 0 && v.asnAllow[asn] }

func inList(list []netip.Prefix, ip string) bool {
	if len(list) == 0 {
		return false
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, p := range list {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// ParsePrefix reads an IP or a CIDR network as a prefix (an IP is a /32 or /128).
func ParsePrefix(s string) (netip.Prefix, error) { return parsePrefix(strings.TrimSpace(s)) }

// NormCountries reads a list of ISO country codes ("de, at") as "AT,DE":
// upper case, sorted, each once; false when an entry is not two letters.
func NormCountries(s string) (string, bool) {
	var out []string
	for _, c := range strings.FieldsFunc(strings.ToUpper(s), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		if len(c) != 2 || c[0] < 'A' || c[0] > 'Z' || c[1] < 'A' || c[1] > 'Z' {
			return "", false
		}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	slices.Sort(out)
	return strings.Join(out, ","), true
}

// CountryRule reports whether the panel's country rule is on.
func (v *Values) CountryRule() bool {
	return (v.CountryMode == "allow" || v.CountryMode == "block") && len(v.countries) > 0
}

// CountryRefused reports whether the panel's country rule refuses viewers
// from country (an ISO code; "" = unknown, which passes).
func (v *Values) CountryRefused(country string) bool {
	return CountryRuleRefuses(v.CountryMode, v.countries, country)
}

// CountryRuleRefuses is the country rule itself: allow refuses every country
// that is not listed, block the listed ones.
func CountryRuleRefuses(mode string, list map[string]bool, country string) bool {
	if country == "" || len(list) == 0 {
		return false
	}
	switch mode {
	case "allow":
		return !list[strings.ToUpper(country)]
	case "block":
		return list[strings.ToUpper(country)]
	}
	return false
}

// CountryRule and CountryRefused of the current settings (auth.PanelRule).
func (s *Service) CountryRule() bool                  { return s.Get().CountryRule() }
func (s *Service) CountryRefused(country string) bool { return s.Get().CountryRefused(country) }

// BlockReason names why ip is refused before any sign-in: "ip_blocked" (the
// blocklist), "network_blocked" (its network) or "ip_banned" (a temporary
// ban); "" when it is not. Never-block addresses are never refused.
func (s *Service) BlockReason(ctx context.Context, ip string) string {
	if s.Allowed(ip) {
		return ""
	}
	v := s.Get()
	switch {
	case v.IPBlocked(ip):
		return "ip_blocked"
	case s.banned != nil && s.banned(ctx, ip):
		return "ip_banned"
	case len(v.asnBlock) > 0 && s.asnOf != nil && v.ASNBlocked(s.asnOf(ip)):
		return "network_blocked"
	}
	return ""
}

// UABlocked reports whether the user agent is refused: it contains a blocked
// part, is a blocked user agent as a whole (both without regard to case), or
// is empty while clients without one are refused.
func (v *Values) UABlocked(ua string) bool {
	if v.UARefuseEmpty && strings.TrimSpace(ua) == "" {
		return true
	}
	if len(v.uaList) == 0 && len(v.uaExact) == 0 {
		return false
	}
	ua = strings.ToLower(ua)
	if v.uaExact[strings.TrimSpace(ua)] {
		return true
	}
	for _, b := range v.uaList {
		if b == "<empty>" {
			if strings.TrimSpace(ua) == "" {
				return true
			}
			continue
		}
		if strings.Contains(ua, b) {
			return true
		}
	}
	return false
}

func (v *Values) TokenTTL() time.Duration { return time.Duration(v.TokenTTLHours) * time.Hour }

// What the settings ask of a playlist's stream links (xtream/linkguard.go):
// bound to the address the playlist was handed to, and expiring. Links with
// the user name in them can be neither.
func (v *Values) LinksBound() bool  { return v.BindTokenIP && v.PlaylistLinks != "legacy" }
func (v *Values) LinksExpire() bool { return v.PlaylistLinks == "token" || v.LinksBound() }

// LinkExpired tells whether the lifetime of a link handed out at issued (Unix
// time; 0 = a link without one) is over.
func (v *Values) LinkExpired(issued int64, now time.Time) bool {
	return issued > 0 && v.LinksExpire() && !now.Before(time.Unix(issued, 0).Add(v.TokenTTL()))
}

// RetainDays returns the retention of a log table (store.LogTables keys); 0 = forever.
func (v Values) RetainDays(key string) int {
	switch key {
	case "audit":
		return v.RetainAuditDays
	case "requests":
		return v.RetainRequestsDays
	case "reports":
		return v.RetainReportsDays
	case "ip_history":
		return v.RetainIPHistoryDays
	case "watch_history":
		return v.RetainWatchHistoryDays
	case "stats", "stats_channels", "stats_vod":
		return v.RetainStatsDays
	case "refusals":
		return v.RetainRefusalsDays
	case "events":
		return v.RetainEventsDays
	}
	return 0
}

// asnSet parses one ASN per line ("13335" or "AS13335"; text after the
// number is a comment). ok is false when a line is not an ASN.
func asnSet(s string) (map[int64]bool, bool) {
	out := map[int64]bool{}
	ok := true
	for _, l := range lines(s) {
		f := strings.Fields(l)[0]
		n, err := strconv.ParseInt(strings.TrimPrefix(strings.ToUpper(f), "AS"), 10, 64)
		if err != nil || n <= 0 {
			ok = false
			continue
		}
		out[n] = true
	}
	return out, ok
}

// VPNListed reports the panel's own decision for a network: listed as VPN,
// or explicitly allowed (allowed wins; never-block networks are allowed too).
func (v *Values) VPNListed(asn int64) (blocked, allowed bool) {
	return v.vpnBlock[asn], v.asnAllow[asn]
}
