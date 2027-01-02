// Shapes returned by the iptv-core admin API.

export type UserStatus = 'active' | 'disabled' | 'banned';

export interface User {
  id: number;
  username: string;
  status: UserStatus;
  exp_date: string | null;
  /** An activation code nobody has played yet: the time it gets then (exp_date: the last day for that). */
  start_hours?: number;
  max_connections: number;
  active_connections: number;
  lang_preference: string;
  is_trial: boolean;
  created_at: string;
  bouquet_ids: number[];
  /** the add-ons the line has now (Packages → Add-ons) */
  addon_ids?: number[];
  owner_id: number | null;
  package_id: number | null;
  notes: string;
  /** The team's notes: only in staff responses, never for a reseller. */
  admin_notes?: string;
  /** Movies and series on the stream servers: how the line's devices get them (staff only). */
  vod_mode?: 'auto' | 'direct' | 'variant';
  /** The language of films and series the line prefers ('' = its bouquets'), and how its players list a title that is there in several ('' = the panel's setting). */
  vod_language?: string;
  vod_listing?: '' | 'each' | 'work';
  /** The age lock: the PIN is asked from this age (0 = off), also for titles without a rating, and players that cannot ask do not list them. */
  age_pin?: number;
  age_unrated?: boolean;
  age_leave_out?: boolean;
  has_password: boolean;
  adult_mode: AdultMode;
  adult_pin_set: boolean;
  allowed_ips: string[];
  allowed_countries: string[];
  allowed_uas: string[];
  isp_lock: boolean;
  isp_asn: number; // provider of the first use (0 = not yet)
  isp_name: string;
  allow_vpn: boolean;
  /** #192: the stream server address its players get: by the player, always HTTPS (where the server has a certificate) or always HTTP. */
  play_scheme?: PlayScheme;
  /** MAG lines: the parental PIN the box checks ('' = 0000). */
  parent_pin?: string | null; // null: hidden from who may not change it
  parent_pin_set?: boolean;
  sharing?: [number, number]; // IPs, countries in 24 h (over the limits)
  paused?: boolean; // an account above paused its lines, or its unlimited plan is suspended
  kind: 'line' | 'mag' | 'restream';
  macs: string[]; // set-top boxes of a MAG line
  customer_id: number | null; // customer account (customer area)
  customer_email: string;
  /** the rules the line has from its package, not set on the line itself: countries | apps | isp_lock | vpn | server | formats | conn_rule */
  package_rules?: string[];
  /** How the line is served (pages/LineDelivery.tsx): the stream server its viewers go to first (0 = none), the output
   *  formats its players may ask for (ts | hls | player; empty = all) and the rule when all connections are in use. */
  prefer_server?: number;
  out_formats?: string[];
  conn_rule?: string;
}

export interface LineIP { ip: string; country: string; user_agent: string; first_seen: string; last_seen: string; hits: number }

export type AdultMode = 'allow' | 'pin' | 'hide';

/** Automatic restarts of a channel's ingest: off, every N hours, daily or on weekdays at HH:MM (panel timezone; days ISO 1 = Monday). */
export interface RestartSchedule { mode: '' | 'off' | 'interval' | 'daily' | 'weekly'; every_hours?: number; time?: string; days?: number[] }

/** A channel's own delivery ('' = the default from Settings › Streaming). */
export interface StreamDelivery {
  /** VOD streams: the player is sent to the source file itself (no server in between) */
  direct?: boolean;
  ts_output?: 'ts' | 'hls';
}

export interface Stream {
  id: number;
  name: string;
  stream_slug: string;
  source_url: string;
  stream_type: 'live' | 'vod';
  category_id: number | null;
  category_name: string;
  category_ids: number[];
  logo_url: string;
  epg_channel_id: string;
  sort_order: number;
  enabled: boolean;
  created_at: string;
  is_adult: boolean;
  provider_id: number | null;
  notes: string;
  archive_days: number;
  epg_offset: number; // minutes
  epg_language: string; // the language its guide is shown in ('' = its category's)
  radio?: boolean; // a live channel that is a radio station
  delivery: StreamDelivery; // own output formats ({} = settings)
  name_sync: boolean; // the name follows the provider (title sync)
  restart_schedule: RestartSchedule; // automatic restarts ({mode: 'off'} = none)
  restart_last_at: string | null; // the last automatic restart
  stopped_at: string | null; // stopped from the panel: does not start until Start / Restart
  run_mode?: import('./runMode').RunMode; // a live channel's mode
  run_held?: 'catchup' | 'push'; // why it is Live whatever its options say
  source_user_agent: string; // request headers of the main source ("" = the provider's / none)
  source_referer: string;
  source_headers?: Record<string, string>; // more request headers for every source (Cookie, X-…), sent by the 2.0 stream servers
  source_hls_max_bandwidth?: number | null; // the main source's highest HLS variant (bits/s; null = the highest)
  engine_options?: ChannelOptions; // the channel's settings of plan §8 (#102); missing: the defaults
  episode?: boolean; // a VOD stream that is a series episode by its name
}

export interface ChannelState {
  id: number;
  name: string;
  stream_slug: string;
  online: boolean;
  since: string | null;
  tracks: string[];
  viewers: number;
  source: number; // 0 = main source, n = backup source n
  backups: number;
  bytes_in: number;
  bytes_out: number;
  in_kbps: number;
  video?: string;
  width?: number;
  height?: number;
  // quality problems the delivery hubs see (server side, no probing)
  frozen?: boolean;
  no_audio?: boolean;
  loops?: number; // timestamp resets in the last 10 min
  low_bitrate?: boolean;
  transcode_slow?: boolean; // its server converts it more slowly than it plays
  transcode?: ChannelTranscode; // how its server converts it now
  qualities?: ChannelQuality[]; // its lower qualities, on each server that runs it
  input?: DamagedInput; // the source's packets were damaged in the last minute
}

/** What a stream server counted wrong in the packets of a channel's source in the last 60 seconds. */
export interface DamagedInput {
  seconds: number; // seconds of them in which a packet was missing or broken
  lost: number;
  dropped: number;
  flagged: number;
  realigned: number;
}

/** A running channel's quality problem (stream_quality; only channels with a problem have one). */
export interface StreamQuality {
  stream_id: number;
  frozen: boolean;
  no_audio: boolean;
  loops: number;
  low_bitrate: boolean;
  problem_since: string;
  updated_at: string;
}

export interface Stats {
  users: { total: number; active: number; expired: number; disabled: number; trial: number };
  streams: { total: number; live: number; vod: number; disabled: number };
  connections: number;
  channels_online: number;
  /** false: no stream server is connected, no channel plays. */
  stream_server_up: boolean;
  channels: ChannelState[];
  server_time: string;
}

export interface Connection {
  id: string;
  user_id: number;
  username: string;
  stream: string;
  /** A channel's name (stream is its slug); absent for library titles. */
  stream_name?: string;
  ip: string;
  user_agent: string;
  created: string;
  bytes: number;
  picture?: string; // the lower quality the viewer's player gets ("480p"); absent: the channel as it comes
  skips?: number; // pieces the viewer's connection was too slow for (MPEG-TS)
  country?: string;
  fingerprint?: boolean; // watching the marked copy
  isp?: string; // network of the IP
  server?: string; // load balancer the viewer is on (empty = main)
  not_preferred?: 'away' | 'channel' | 'room' | 'other'; // the line prefers another stream server: why the viewer is not on it
  preview?: boolean; // admin preview, not a line connection
  /** live: a channel (stream = its slug); movie | episode: a library title (stream = its name, server = the load balancer). */
  kind?: 'live' | 'movie' | 'episode';
  item_id?: number; // the movie, or the series of an episode
  episode_id?: number;
  /** how well the viewer's connection keeps up (absent: not judged) */
  quality?: ViewQuality;
}

/** The verdict on a viewer's connection, and what it was made of (the last minute). */
export interface ViewQuality {
  verdict: 'good' | 'fair' | 'poor';
  reason?: 'skips' | 'behind' | 'rate' | 'segments';
  n?: number;
  lag_s?: number; skips?: number; rate_pct?: number; sent_kbps?: number; need_kbps?: number; late?: number; missed?: number;
}

export interface ServiceStats {
  service: string;
  cpu_pct: number;
  mem_bytes: number;
  net_rx_rate: number;
  net_tx_rate: number;
  pids: number;
}

/** A machine as sysmon's host sampler reports it (main server, load balancer agent, streaming server heartbeat). */
export interface HostStats {
  cores: number;
  cpu_pct: number;
  mem_total: number;
  mem_used: number;
  load1?: number;
  load5?: number;
  load15?: number;
  uptime_sec: number;
  net_rx_rate?: number;
  net_tx_rate?: number;
  iowait_pct?: number; // older agents do not report it
  disk_pct?: number; // the data disk (0 / missing = unknown)
  disk_used?: number;
  disk_total?: number;
}

export interface SystemSnapshot {
  time: string;
  host: HostStats & { load1: number; load5: number; load15: number };
  docker_available: boolean; // per-service figures exist (Docker, systemd units or the panel process itself)
  source?: 'docker' | 'systemd' | 'self';
  services: ServiceStats[];
  ingest: { channel: string; cpu_pct: number; rss_bytes: number }[];
  total_cpu_pct: number;
  total_mem_bytes: number;
  history: { t: number; cpu: Record<string, number>; mem: Record<string, number> }[];
  // the panel itself (Servers › Panel card)
  version?: string;
  started_at?: string; // last (re)start of the panel process
  db_bytes?: number; // size of the database (0 / missing = unknown)
}

export type Role = 'owner' | 'admin' | 'viewer' | 'staff' | 'reseller';
export const STAFF_ROLES: Role[] = ['owner', 'admin', 'staff', 'viewer'];
/** Every reseller account has the role "reseller", at any depth of the tree; its group carries its permissions. */
export const isResellerRole = (r: Role | undefined | null): boolean => r === 'reseller';

/** A reseller group (Settings › Reseller groups; the presets Master Reseller, Reseller, Subreseller). */
export interface ResellerGroup {
  id: number;
  name: string;
  sort: number;
  color: string;
  permissions?: Record<string, unknown>;
  accounts?: number;
  /** The notice its accounts read in their panel ('' = none), until a time (null: until it is taken away). */
  notice?: string;
  notice_until?: string | null;
  notice_dismissable?: boolean;
}

/** The notice of the signed-in reseller's group (GET /api/auth/notice). */
export interface GroupNotice { text: string; until: string | null; dismissable: boolean }

/** What a reseller account may do: its override, else its group, never more than the account above. */
export interface ResellerPermissions {
  create_subs: boolean;
  sub_groups: number[];
  all_packages: boolean;
  packages: number[];
  trials_per_day: number;
  trials_max_active: number; // 0 = no cap
  brand: boolean;
  api: boolean;
  delete_lines: boolean;
  /** A second factor is required (it or an account above). */
  require_2fa: boolean;
  see_passwords: boolean;
  edit_restrictions: boolean;
  /** Its own text and address in the renewal reminder on the screen. */
  cards: boolean;
  /** The balance a test line needs (0 = none). */
  trial_min_credits: number;
  /** What creating a sub-reseller costs the account (0 = nothing). */
  sub_fee: number;
}

export interface Admin {
  id: number;
  username: string;
  email: string;
  role: Role;
  disabled: boolean;
  totp_enabled: boolean;
  recovery_codes_left: number;
  passkeys?: number; // the signed-in account's (me)
  lang_preference: string;
  last_login_at: string | null;
  created_at: string;
  parent_id: number | null;
  credits: number;
  dns: string;
  company: string;
  notes: string; // the team's ('' for a reseller)
  parent_notes?: string; // a reseller's own about an account below it
  email_verified: boolean;
  line_count?: number;
  permissions?: Record<string, string>; // role "staff": area -> read | write
  brand_name?: string;
  brand_logo?: string;
  brand_color?: string;
  brand_support?: string;
  /** May set its own brand and domain: the permission "brand" (its group or override, and every account above). */
  brand_allowed?: boolean;
  /** Resellers: credits.low (e-mail and webhook) when a line charge takes the balance below this (0 = off). */
  credits_low_at?: number;
  /** Resellers: its own "Pause all lines" (no line of it or of any account below it plays). */
  lines_paused?: boolean;
  /** The team paused them: only the team resumes them. */
  lines_paused_by_team?: boolean;
  /** Reseller accounts: the group. */
  group_id?: number | null;
  group_name?: string;
  /** The signed-in reseller's own permissions (me). */
  reseller_permissions?: ResellerPermissions;
  /** Its group requires a second factor it has not set up yet (me): the panel shows only the setup. */
  two_factor_setup?: boolean;
  /** The session was opened by a billing system's sign-in link: it cannot change the account's own sign-in. */
  sso_session?: boolean;
}

export interface AuthStatus {
  setup_required: boolean;
  email_enabled: boolean;
  registration_enabled: boolean;
  server_name?: string;
  version?: string; // signed-in staff only
  status_page?: boolean; // the public /status page is on (setting status_page); signed-in staff only
}

export interface Category {
  id: number;
  name: string;
  category_type: 'live' | 'vod' | 'series';
  sort_order: number;
  stream_count: number;
  item_count: number; // library movies / series in it (by hand and, for automatic ones, by their rule)
  bouquet_count: number; // bouquets that contain it (deleting the category takes it out of them)
  playout_count: number; // 24/7 channels that follow it
  is_adult: boolean;
  number_start: number | null; // first channel number in the apps (null: count on)
  /** movies / series: the TMDB language of its titles' metadata ('' = the library's) */
  content_language: string;
  /** live: the language its channels' guide is shown in ('' = the guide's first title) */
  epg_language: string;
  /** live: a placeholder programme for its channels without a guide, in blocks of this many hours (0 = none) */
  epg_fill: number;
  /** its title ('' = the channel's name; {channel} stands for it) */
  epg_fill_text: string;
  /** an automatic category of a library: the rule that fills it */
  auto?: { library: number; type: 'genre' | 'years' | 'smart'; genre?: number; from?: number; to?: number; smart?: string };
}

/** A library movie / series in the category pickers (manual categories). */
export interface LibraryTitle {
  id: number;
  kind: 'movie' | 'series';
  title: string;
  year: number | null;
  poster: string;
  library_id: number;
  library_name: string;
  genres: string[];
  /** Its primary manual category. */
  category_id: number | null;
  category_name: string;
  /** Every manual category, the primary one first. */
  category_ids: number[];
  added_at: string;
}

/** What a template of categories and bouquets makes; a bouquet names its categories by their position. */
export interface TemplateCategory { name: string; type: 'live' | 'vod' | 'series'; adult?: boolean; language?: string }
export interface CatalogContent { categories: TemplateCategory[]; bouquets: { name: string; categories: number[] | null }[] }
export interface OwnTemplate extends CatalogContent { id: number; name: string; created_at: string }

export interface Bouquet {
  id: number;
  name: string;
  sort_order: number;
  stream_count: number;
  category_count: number;
  channel_count: number;
  user_count: number;
  library_count: number; // whole libraries in it
  title_count: number; // their movies / series
  movie_count: number; // library movies a line with it sees (its libraries and categories)
  series_count: number;
  created_at: string;
  stream_ids?: number[];
  category_ids?: number[];
  library_ids?: number[];
  /** The content language of its films and series ('' = none). */
  vod_language?: string;
}

/** One version of a film or series: a title of its own (GET /api/admin/titles/{id}/work). */
export interface TitleVersion {
  id: number; title: string; year: number | null; library_id: number; library: string;
  language: string; audio_langs: string[]; sub_langs: string[]; resolution: number; hdr: boolean;
  sources: number; episodes: number; primary: boolean; hand: '' | 'joined';
}
export interface TitleWork { id: number; tmdb_id: number | null; hand: '' | 'joined' | 'separate' | 'undone'; versions: TitleVersion[] }

export interface ImportGroup {
  name: string;
  prefix: string;
  type: 'live' | 'vod';
  count: number;
  existing: number; // same source URL already imported
  matched: number; // an existing channel with the same name
  catchup?: number; // entries with catch-up days in the playlist
  episodes?: number; // series episodes (S01 E02 / "Sezon 1 Bölüm 2" in the name, tvg-type="series")
  shows?: number; // the series they belong to
  as_series?: boolean; // mostly episodes: the review imports the group as series by default
  suggest?: { bouquet_ids?: number[]; new_bouquet?: string; ambiguous?: boolean }; // bouquets by the group's name (country, Movies / Series, Adult); ambiguous: several fit, the admin picks
  entries?: ImportEntry[];
}

/** What happens with a playlist entry: create, leave out or refresh the existing channel. */
export type ImportAction = 'add' | 'skip' | 'update' | 'backup'; // backup: the source goes to the matching live channel

/** One channel of a group in the import review; `i` (position in the group) and `url` identify it. */
export interface ImportEntry {
  i: number;
  name: string;
  url: string;
  logo?: string;
  tvg_id?: string;
  catchup_days?: number; // the provider's archive (catchup-days, timeshift)
  epg_shift?: number; // guide offset in minutes (tvg-shift)
  chno?: number; // channel number (tvg-chno)
  series?: string; // an episode: its series
  exists?: boolean;
  match?: ImportMatch;
  action: ImportAction; // default
}

/** Existing channel a playlist entry duplicates (taken: an earlier entry matches it already; other_country: the
 *  channel is one of another country, the group action "backup" leaves the entry out). */
export interface ImportMatch { id: number; name: string; by: 'url' | 'stream' | 'tvg' | 'name'; category?: string; taken?: boolean; other_country?: boolean }

export interface ImportResult {
  created: number;
  skipped: number;
  updated: number;
  backups?: number; // backup sources added to existing channels
  rejected: number;
  categories_created: number;
  bouquets: string[];
  series?: number; // series added to the series library
  series_failed?: boolean; // the channels are in, the series could not be stored
  episodes?: number;
  moved?: number; // VOD streams of earlier imports replaced by their episode
  movies?: number; // films put into the library (#516)
  movies_failed?: boolean; // the films are in as VOD streams; moving them failed
}

export interface Package {
  id: number;
  name: string;
  duration_days: number;
  max_connections: number;
  credits: number;
  is_trial: boolean;
  enabled: boolean;
  sort_order: number;
  bouquet_ids: number[];
  /** an add-on (extra bouquets on a line that has a package): credits are its price a month */
  is_addon?: boolean;
  /** add-ons: the packages it can be added to (empty = every package) */
  fits_package_ids?: number[];
  /** names of the package's bouquets (a reseller chooses among them on a line) */
  bouquets?: { id: number; name: string }[];
  line_count: number;
  price_cents: number; // customers (shop, renewal); 0 = not for sale
  in_shop: boolean;
  shop_category_id?: number | null;
  featured?: boolean;
  badge?: string; tagline?: string; compare_cents?: number; first_only?: boolean; renew_only?: boolean;
  features?: string;
  extra_conn_cents?: number; // checkout: price of an extra connection (0 = none)
  extra_conn_max?: number;
  translations?: Translations;
  trial_hours?: number | null; // trial packages: runtime in hours
  prices?: Record<string, number>; // exact price per further currency (cents); missing = converted from price_cents
  min_prices?: Record<string, number>; // lowest price a reseller may ask in its storefronts, per currency (incl. the base)
  /** what a line made with the package starts with (its access rules) */
  allowed_countries?: string[]; allowed_uas?: string[]; isp_lock?: boolean; allow_vpn?: boolean;
  /** the kinds of line the package is for */
  line_kinds?: 'all' | 'line' | 'mag';
  /** … and how they are served (pages/LineDelivery.tsx) */
  prefer_server?: number; out_formats?: string[]; conn_rule?: string;
}

/** Texts in the additional languages: lang -> field -> text (English is the main text). */
export type Translations = Record<string, Record<string, string>>;

export interface CreditPack { id: number; name: string; credits: number; price_cents: number; enabled: boolean; sort_order: number }

export interface BillingOffer {
  currency: string; credits_enabled: boolean; renew_enabled: boolean; shop_enabled: boolean; shop_info: string;
  pay11: boolean; manual: boolean; manual_info?: string; coupons_active: boolean;
}

export interface Coupon {
  id: number; code: string; kind: 'percent' | 'fixed'; value: number; scope: 'all' | 'credits' | 'renew' | 'shop';
  max_uses: number; used: number; once_per_buyer: boolean; valid_until: string | null; enabled: boolean; note: string; created_at: string;
  currency?: string; // of a fixed amount ("" = the seller's base currency)
}

/** GET /api/admin/billing/currencies: base currency, rates (units per unit of the base), rounding of converted prices. */
export interface Currencies {
  base: string; fx: Record<string, number>; price_round: string; currencies: string[]; rounds: string[];
  /** live rates: per currency live or manual, its markup and the last rate fetched */
  live: FXLive; max_move_default: number;
  /** how often automatic rates are read, and the choices (hours) */
  every_hours: number; hours: number[];
}
export interface FXLive { max_move_pct: number; currencies: Record<string, FXLiveCur>; checked_at?: string; error?: string }
export interface FXLiveCur {
  live: boolean; markup_pct: number; rate?: number; date?: string; source?: string; failed?: boolean;
  /** a newer rate that moved more than the limit: waits for the operator */
  held?: { rate: number; date: string; source: string; move_pct: number };
}

export interface CouponQuote { valid: boolean; price_cents: number; discount_cents: number; total_cents: number }

export interface BillingSetup {
  pay11: boolean;
  currency: string;
  credits_enabled: boolean;
  renew_enabled: boolean;
  shop_enabled: boolean;
  shop_info: string;
  signup_enabled: boolean;
  manual_enabled: boolean;
  manual_info: string;
  reminder_days: number;
  reminder_again?: number[];
  reminder_trial_hours: number;
  restream_enabled?: boolean;
  shop_headline?: string;
  shop_subline?: string;
  shop_trust?: string;
  shop_faq?: { q: string; a: string }[];
  shop_translations?: Record<string, ShopText>;
  shop_color?: string; // brand colour of the shop ("" = default)
  seller_shop?: boolean; // a reseller account: its storefronts sell lines through this setup
  updated_at: string;
}

export interface ShopText { headline?: string; subline?: string; trust?: string; faq?: { q: string; a: string }[] }

export type OrderStatus = 'pending' | 'paid' | 'expired' | 'invalid' | 'failed';
export interface Order {
  id: number;
  ref: string;
  kind: 'credits' | 'renew' | 'line' | 'line_addons'; // line_addons: add-ons for a line (not the restream add-on of a checkout)
  status: OrderStatus;
  account_id: number | null;
  user_id: number | null;
  description: string;
  credits: number;
  days: number;
  amount_cents: number;
  currency: string;
  email: string;
  line_kind: string;
  mac: string;
  ip: string;
  invoice_id: string;
  invoice_status: string;
  checkout_url: string;
  error: string;
  created_at: string;
  paid_at: string | null;
  paid_cents: number | null;
  seller_id: number | null;
  by_seller: boolean;
  seller_name: string;
  account_name: string;
  username: string;
  customer_email: string;
  method: '11pay' | 'manual' | 'free' | 'btcpay'; // btcpay: orders from before 2.0.2
  discount_cents: number;
  coupon_code: string;
  /** the part of the price for the time the line had left (a bigger package) */
  upgrade_cents: number;
  /** what the seller should know about a delivered order: codes, comma separated (notify.order_note_*, lib/orders.ts) */
  delivery_note: string;
}

export type CreditReason = 'topup' | 'adjust' | 'transfer_in' | 'transfer_out' | 'line_create' | 'line_extend' | 'line_package' | 'line_addon' | 'line_refund'
  | 'purchase' | 'sale' | 'plan_fee' | 'sub_fee' | 'account_closed' | 'opening';

export interface CreditEntry {
  id: number;
  tx_id: number;
  delta: number;
  balance: number;
  reason: CreditReason;
  note: string;
  actor_id: number | null;
  actor_name: string;
  line_id: number | null;
  line_name: string;
  counterparty_id: number | null;
  counterparty_name: string;
  order_id: number | null;
  value_cents: number | null;
  currency: string;
  refund_of: number | null;
  refunded: boolean;
  created_at: string;
}

/** A row of the whole ledger (owner view). */
export interface LedgerRow extends CreditEntry { account_id: number; account_name: string }

export interface LedgerCheck { ok: boolean; rows: number; broken_at: number | null; unbalanced: number[]; mismatch: number[]; checked_at: string }

export interface LedgerSummary {
  totals: { issued: number; consumed: number; refunded: number; opening: number; closed: number; outstanding: number; values: { currency: string; cents: number }[] };
  check: LedgerCheck | null;
  refund_minutes: number;
}

export interface Dashboard {
  credits: number;
  total: number;
  active: number;
  expired: number;
  disabled: number;
  trial: number;
  online: number;
  sub_accounts: number;
  expiring: { id: number; username: string; exp_date: string }[];
}

export interface LineAccess {
  server: string;
  kind: 'line' | 'mag';
  portal?: string | null; // MAG line: the line's own portal URL for its boxes (null for the viewer role)
  token?: string; // MAG line: the secret of that URL
  portal_shared?: string; // MAG line: the shared /c/ portal while it still signs boxes in
  username?: string;
  password?: string | null;
  /** The reseller's permissions hide line passwords and the links that carry them. */
  password_hidden?: boolean;
  m3u_plus?: string;
  m3u?: string;
  player_api?: string;
  enigma2?: string;
  enigma2_script?: string;
  playlist_enabled?: boolean; // false: M3U download is off, no list is answered
  links_plain?: boolean; // the addresses inside a list carry the login (playlist links "legacy")
  devices?: DeviceLink[]; // "More devices": the lists of receivers
  text?: string; // the access text to pass on (Settings › Playlist); absent for who may not read the password
}

/** A receiver's list format with a line's address of it (hint: how it gets onto the device). */
export interface DeviceLink { key: string; name: string; hint: 'file' | 'bouquet' | 'script'; file: string; url: string }

export interface Provider {
  id: number;
  name: string;
  host: string;
  max_connections: number;
  enforce_limit: boolean;
  user_agent: string;
  has_proxy: boolean;
  proxy_id: number | null; // the proxy its sources go out through, or
  proxy_group_id: number | null; // the group of proxies
  enabled: boolean;
  notes: string;
  entry_count: number;
  entry_live: number; // by kind, as of the last download (all 0 before the first one that counted)
  entry_movies: number;
  entry_series: number;
  last_fetched_at: string | null;
  last_error: string;
  created_at: string;
  stream_count: number;
  missing_count: number; // channels whose entry left the playlist
  account: ProviderAccount; // as the provider's own panel reports it (stored on the row)
  last_diff: ProviderDiff | null; // what the last reload changed
  last_diff_at: string | null;
  import_mapping: ImportSavedMapping[] | null; // review choices of the last import
  in_use: string[];
  missing_sources: MissingSource[];
  new_unimported: number; // entries new at the last reload, not imported yet
  auto_add: boolean; // new entries of the imported groups are added once a day
  auto_add_limit: number; // more than this at once wait for an answer
  auto_add_mode: import('./runMode').RunMode; // the mode of the channels it adds
  auto_add_result: ProviderAutoResult | null; // the last run
}
/** One of the operator's source proxies (Streams › Providers › Proxies); its password is never sent. */
export interface SourceProxy {
  id: number;
  name: string;
  kind: 'http' | 'https' | 'socks5';
  host: string;
  port: number;
  username: string;
  has_password: boolean;
  country: string; // the operator's note
  enabled: boolean;
  max_connections: number; // 0: no limit
  checked_at: string | null; // the panel's own last check
  check_ok: boolean | null;
  check_ms: number;
  check_error: string;
  exit_ip: string;
  exit_country: string;
  on: SourceProxyOn[]; // what the panel (server_id 0) and each server see of it
  open: number; // connections through it on all of them
  used_by: { id: number; name: string }[]; // providers that use it alone
  groups: number[];
}
export interface SourceProxyOn { server_id: number; server_name: string; open: number; aside: boolean; since?: string; why?: string; last_ok?: string; refused?: number }
/** The answer of a proxy's check. */
export interface ProxyCheck { ok: boolean; ms: number; why?: string; exit_ip?: string; exit_country?: string }
export interface ProxyGroup { id: number; name: string; mode: 'ordered' | 'shared'; direct: boolean; proxies: number[]; used_by: { id: number; name: string }[] }
export interface SourceProxyList { proxies: SourceProxy[]; groups: ProxyGroup[] }
export interface ProviderAutoResult {
  at: string; channels: number; movies: number; episodes: number; waiting: number; similar?: number; names: string[];
  new_groups: { name: string; type: 'live' | 'vod'; count: number }[]; error: string;
}

/** Account of a provider line as stored at the last check (Xtream Codes user_info). */
export interface ProviderAccount {
  supported: boolean; auth: boolean; status: string; max_connections: number; active_cons: number;
  exp_date: string | null; unlimited: boolean; is_trial: boolean; checked_at: string | null; error: string;
}

/** Changes between two playlist reloads; names are kept for up to 50 entries of each kind. */
export interface ProviderDiff {
  added_count: number; removed_count: number; renamed_count: number; url_changed_count: number;
  added: ProviderDiffEntry[]; removed: ProviderDiffEntry[]; renamed: { from: string; to: string; key: string }[]; url_changed: ProviderDiffEntry[];
  previous: string;
}
export interface ProviderDiffEntry { name: string; group: string; key: string }

/** A channel whose provider entry disappeared from the playlist. */
export interface MissingSource { id: number; name: string; stream_slug: string; enabled: boolean; since: string }

/** Group choices remembered from the last import of a provider. */
export interface ImportSavedMapping {
  name: string; type: 'live' | 'vod'; target_category_id?: number; target_name?: string; target_type?: 'live' | 'vod';
  adult: boolean; bouquet_ids: number[]; new_bouquet?: string; duplicates?: ImportAction; as_series?: boolean;
}

export interface ProbeResult {
  ok: boolean;
  error?: string;
  error_key?: string;
  http_status?: number;
  format?: string;
  latency_ms: number;
  bitrate_kbps?: number;
  video?: string;
  audio?: string[];
  width?: number;
  height?: number;
  variants?: number;
  checked_at: string;
}

export interface ProviderEntry {
  name: string;
  group: string;
  type: 'live' | 'vod';
  logo: string;
  tvg_id: string;
  url: string;
  used_by: { id: number; name: string }[];
  match: { id: number; name: string } | null;
  check: ProbeResult | null;
}

/** One entry of the search over all providers' cached playlists (channel editor picker). */
export interface CatalogEntry {
  provider_id: number;
  provider_name: string;
  name: string;
  group: string;
  type: 'live' | 'vod';
  logo: string;
  url: string;
  user_agent?: string; // the request headers its playlist names for it
  referer?: string;
  used_by: { id: number; name: string }[];
  check: ProbeResult | null;
}

export interface CatalogEntries {
  total: number;
  page: number;
  per_page: number;
  has_vod: boolean; // any cached playlist has VOD entries
  missing: string[]; // enabled providers whose playlist is not loaded yet
  entries: CatalogEntry[];
}

export interface ProviderEntries {
  fetched_at: string;
  total: number;
  page: number;
  per_page: number;
  groups: { name: string; count: number }[];
  entries: ProviderEntry[];
}

export interface SettingsValues {
  server_name: string; // Settings › General › Server
  server_logo: string; // uploaded logo (/brand/0-….png), "" = IPTVOS
  default_lang: string;
  timezone: string;
  update_channel: string; // release channel (owner)
  registration_enabled: boolean;
  /** the group self-registered resellers start in (0 = Master Reseller) */
  register_group_id: number;
  admin_path: string;
  restream_max_ips: number; // server IPs / networks per restream line
  reseller_path: string;
  playlist_enabled: boolean;
  playlist_library: boolean; // the M3U also lists the library's movies and episodes
  radio_type: boolean; // radio stations are told to apps as radio_streams
  playlist_links: 'play' | 'legacy' | 'token';
  playlist_url_style: 'xui' | 'legacy';
  token_ttl_hours: number;
  bind_token_ip: boolean;
  cf_mode: boolean;
  ua_blocklist: string;
  ip_blocklist: string;
  bruteforce_max: number;
  bruteforce_ban_minutes: number;
  idle_timeout_min: number;
  customer_idle_timeout_min: number;
  api_per_minute: number;
  playlist_per_hour: number;
  legacy_panel_api: boolean;
  legacy_enigma2: boolean;
  legacy_epg_path: boolean;
  legacy_player_path: boolean;
  requests_enabled: boolean;
  requests_per_day: number;
  auto_update_agents: boolean;
  epg_auto_map: boolean;
  default_adult_mode: 'allow' | 'pin' | 'hide';
  default_content_language: string; // '' = the library's language
  epg_languages: string; // the languages guides are kept in besides their first title ("de,en"; '' = none)
  vod_listing: 'each' | 'work'; // a film in several languages: every language its own entry, or one per title
  rating_country: string; // whose age ratings the titles get (ISO code); '' = by the panel's languages
  portal_name: string;
  portal_logo: string;
  portal_color: string;
  portal_css: string;
  stb_lock_serial: boolean;
  stb_boxes_only: boolean;
  trials_per_day: number;
  trials_max_active: number;
  altcha_enabled: boolean;
  status_page: boolean;
  status_check_minutes: number;
  status_outage_minutes: number;
  status_group_servers: boolean;
  tickets_autoclose_days: number;
  tickets_reopen_days: number;
  tickets_per_day: number;
  tickets_file_mb: number;
  stb_portal_per_line: boolean;
  vpn_block: boolean;
  vpn_detection: 'builtin' | 'proxycheck';
  vpn_block_asns: string;
  stream_check_seconds: number; // manual source check, 5–60 s
  title_sync_hours: number; // 0 = off
  health_window_hours: number;
  health_unstable_fails: number;
  health_check_hours: number; // 0 = off
  stream_ts_output: 'ts' | 'hls';
  retain_audit_days: number;
  credit_refund_minutes: number;
  plan_grace_days: number;
  tmdb_rate: number; // TMDB requests per second (1–40)
  metadata_refresh_days: number; // periodic metadata refresh (0 = off)
  retain_requests_days: number;
  retain_reports_days: number;
  retain_ip_history_days: number;
  watch_history: boolean;
  retain_watch_history_days: number;
  retain_refusals_days: number;
  retain_events_days: number;
  ua_refuse_empty: boolean;
  country_mode: 'off' | 'allow' | 'block';
  country_list: string; // ISO codes, "AT,DE"
  retain_stats_days: number;
  share_max_ips: number;
  share_max_countries: number;
  share_action: 'notify' | 'disable';
  broadcast_message: string;
  expiry_notice_days: number;
  reseller_expiry_mail: boolean;
  reseller_api: boolean;
  mag_portal_host: string; // host of MAG portal URLs instead of the panel address ('' = the panel address)
}

export interface SettingsResponse {
  values: SettingsValues;
  defaults: SettingsValues; // a fresh panel's values (Settings › Changed)
  keys: string[]; // the settings of this page (Changed, Export / Import)
  bans: { ip: string; reason: string; expires_in: number }[];
  info: {
    version?: string;
    public_url: string; // set on the server (installer --domain)
    stream_url: string;
    your_ip: string;
    mail_configured: boolean;
    update_server: boolean; // installed from a release server
    lb_main_url?: string; // where the load balancers ask ("" = this panel)
  };
}

export interface LibraryLogo { path: string; country: string; code: string; name: string; size: number }

export interface LogoStatus {
  indexed: number;
  cached: number;
  cached_bytes: number;
  job: { running: boolean; done: number; total: number; failed: number; started_at: string; error?: string };
}

export interface EPGSource {
  id: number;
  name: string;
  url: string;
  enabled: boolean;
  priority: number;
  refresh_hours: number;
  time_offset: number; // minutes
  last_fetched_at: string | null; // the last try
  last_ok_at: string | null; // when the guide in use was imported
  last_error: string;
  channel_count: number;
  programme_count: number;
  created_at: string;
  zone: string; // the time zone the guide names
  zone_notice: '' | 'offset' | 'channels' | 'unknown'; // what to look at because of it
}

export interface EPGChannel { source_id: number; channel_id: string; name: string; icon: string; source_name?: string }

export interface EPGProgramme { channel_id: string; start: string; stop: string; title: string; sub_title?: string; description?: string; category?: string }

export interface EPGMapResult {
  checked: number;
  mapped: number;
  already: number;
  corrected: number;
  no_match: number;
  applied: boolean;
  by_source: Record<string, number>;
  samples: { stream: string; old_id?: string; channel_id: string; epg_name: string; source: string }[];
  unmatched: string[];
  /** channels with a guide channel the matcher is not sure of: suggestions, nothing is linked */
  unsure: number;
}

/** A guide channel the matcher proposes for a channel without being sure; `why` names the rule. */
export interface EPGSuggestion {
  stream_id: number; stream: string; category: string; channel_id: string; epg_name: string; source: string;
  why: 'feed' | 'uhd' | 'sign' | 'country' | 'number'; score: number;
  /** what the proposed guide channel shows now ('' = nothing listed) */
  now: string;
}

/** A remembered decision for channels of one name: the guide chosen for them, or one refused. */
export interface EPGDecision { name_key: string; channel_id: string; refused: boolean; name: string; created_at: string }

export interface LogoAssignResult {
  checked: number;
  matched: number;
  skipped: number;
  rehosted: number;
  applied: boolean;
  samples: { stream: string; logo: string }[];
}

export interface VODLibrary {
  id: number;
  name: string;
  kind: 'movie' | 'series';
  source: 'files' | 'remote'; // folders on servers | URLs (taken over from another panel)
  remote_mode: 'direct' | 'relay' | 'servers'; // servers: through the load balancers (#516); URLs: the player fetches them itself | through the panel (sources locked to its address)
  language: string;
  prefix: string;
  enabled: boolean;
  sort_order: number;
  items: number;
  files: number;
  bytes: number;
  pending_metadata: number;
  unmatched_files: number;
  bouquet_ids: number[];
  convert: 'off' | 'keep' | 'replace'; // files to MP4 on the load balancer
  scan_every: number; // hours between folder scans; 0 = by hand only
  scan_hour: number; // with scan_every 24: the hour of the day (server time); -1 = any
  cat_mode: 'genre' | 'years' | 'genre_years' | 'off'; // automatic categories for the players
  cat_smart: string[];
  cat_years: YearRange[]; // [] = the default ranges
  cat_prefix: boolean;
  cat_genres: number; // genre categories per title (its first, primary ones); 0 = all
  cat_min: number; // titles a genre needs for a category
  adult?: boolean; // made by Adult Content (no longer part of the panel): kept off, out of Movies and Series
}

export interface YearRange { from: number; to: number; label: string }

export interface VODItem {
  id: number;
  library_id: number;
  kind: 'movie' | 'series';
  folder: string;
  title: string;
  original_title: string;
  year: number | null;
  tmdb_id: number | null;
  imdb_id: string;
  tvdb_id: number | null;
  overview: string;
  poster: string;
  backdrop: string;
  genres: string[];
  rating: number;
  runtime: number;
  release_date: string | null;
  actors: string;
  director: string;
  trailer: string;
  country: string;
  /** The age it is released from (null: not rated) and the rating that is from ("PG-13 (US)"; "": typed by hand). */
  age: number | null;
  age_text: string;
  /** typed by hand: a reload, refresh or fixed match keeps them */
  own_fields: string[];
  metadata_at: string | null;
  metadata_error: string;
  added_at: string;
  files: number;
  episodes: number;
  seasons: number;
  max_resolution: number;
  container: string;
}

/** What a home server found wrong with one of its files (streamlink/vodfault.go). */
export type FileFault = 'missing' | 'unreadable' | 'changed' | 'short' | 'no_video' | 'damaged';

export interface VODFile {
  id: number;
  root_id: number;
  root: string;
  node_id: number;
  node_name: string;
  rel_path: string;
  size: number;
  resolution: number;
  quality: string;
  codec: string;
  hdr: boolean;
  release_group: string;
  container: string;
  episode_id: number | null;
  added_at: string;
  source_url?: string; // a link, or engine://<id>: a file on a stream server
  engine_id?: number; // a file on a stream server: its id there (node_name: its home server, rel_path: its name)
  server_ids: number[]; // a link: the servers it plays through (0 or none: Main)
  provider_id?: number;
  provider?: string;
  provider_off?: boolean;
  missing_since?: string; // the provider no longer lists it
  reused?: boolean; // the playlist gives the link to another title: it does not play
  source_name?: string; // its name in the playlist
  fault?: FileFault; // a file on a stream server: what is wrong with it
  fault_detail?: string;
  fault_at?: string;
  replacing?: 'queued' | 'importing' | 'checking' | 'faulty' | 'failed'; // the file being imported in its place
  replacing_id?: number;
  by_hand?: boolean; // the link was edited: it no longer follows the playlist's
  playlist_url?: string; // that one
  user_agent?: string;
  referer?: string;
}

export interface VODEpisode { id: number; season: number; episode: number; title: string; overview: string; air_date: string | null; still: string; runtime: number; container: string; files: number; missing?: boolean; reused?: boolean; own_fields?: string[]; found?: Record<string, unknown> }

/** A season's own name, text and poster ('' = none). */
export interface VODSeason { season: number; name: string; overview: string; poster: string }

/** A matching rule: a new title called `title` is looked up as `search_title`, or is the TMDB title `tmdb_id`. */
export interface MatchRule { id: number; kind: 'movie' | 'series'; title: string; search_title: string; tmdb_id: number }

export interface TMDBHit { id: number; title: string; year: number; poster: string; overview: string }

// ---- health (dashboard) -----------------------------------------------------------

export interface HealthIssue { level: 'info' | 'warning' | 'critical'; key: string; args: Record<string, string>; link: string; server: string }

export interface ServerHealth {
  id: string;
  name: string;
  role: 'main' | 'lb' | 'proxy';
  version: string;
  status: 'ok' | 'warning' | 'critical' | 'offline';
  cpu_pct: number;
  cores: number;
  mem_used: number;
  mem_total: number;
  disk_pct: number;
  rx_rate: number;
  tx_rate: number;
  viewers: number;
  issues: HealthIssue[];
}

export interface Health { servers: ServerHealth[]; issues: HealthIssue[]; problem_count: number; time: string }

export interface LookupHit { id: number; title: string; year: number; poster: string; overview: string; in_library: boolean; item_id?: number; requested: boolean }

export interface MediaRequest {
  id: number;
  requester_kind: 'account' | 'line';
  requester_name: string;
  kind: 'movie' | 'series';
  tmdb_id: number;
  title: string;
  year: number | null;
  poster: string;
  language: string;
  note: string;
  status: 'pending' | 'approved' | 'declined' | 'available';
  reply: string;
  decided_by: string;
  created_at: string;
  decided_at: string | null;
  votes: number;
}

export interface ProblemReport {
  id: number;
  reporter_kind: 'account' | 'line';
  reporter_name: string;
  target_kind: 'channel' | 'movie' | 'series' | 'episode' | 'other';
  target_id: number | null;
  target_name: string;
  reason: string;
  message: string;
  status: 'open' | 'in_progress' | 'resolved' | 'rejected';
  reply: string;
  handled_by: string;
  created_at: string;
  updated_at: string;
  same: number;
}

// ---- live channel data ----------------------------------------------------------

export interface StreamLive {
  online: boolean;
  since: string | null;
  in_kbps: number;
  out_kbps: number;
  video?: string;
  width?: number;
  height?: number;
  fps?: number;
  profile?: string;
  audio: string[];
  tracks: string[];
  bytes_in: number;
  viewers: number;
  readers: number;
  /** Why the channel's ingest last failed (provider limit, source lookup, FFmpeg's last line). */
  last_error?: string;
  /** The source's tracks as the ingest's FFmpeg read them, per server, the newest first. */
  streams?: SourceTracks[];
}

/** A channel's source tracks on one server and what the ingest does with each (IPT-265). */
export interface SourceTracks {
  server: number;
  /** FFmpeg's codec names (mpeg2video, h264, hevc, av1 …). `encoded`: a transcoding profile or logo; `no_mpegts`: AV1 / VP9 without one. */
  video?: { codec: string; width?: number; height?: number; fps?: string; encoded?: boolean; no_mpegts?: boolean };
  /** `copied`: passed through, else re-encoded to AAC. */
  audio: { codec: string; language?: string; channels?: string; copied: boolean }[];
  /** Not carried (DVB subtitles, teletext). */
  subtitles: { codec: string; language?: string }[];
  at: string;
  /** A 2.0 stream server's name (the agent's probe of the channel's output). */
  server_name?: string;
  /** 2.0: the agent's probe of the output, which carries every stream it lists (subtitles too). */
  passthrough?: boolean;
}

// ---- 24/7 channels (playout) ----------------------------------------------------------

export interface PlayoutFolder { root_id: number; prefix: string; recursive: boolean }
export interface PlayoutItemInput { item_id?: number; episode_id?: number | null; file_id?: number; folder?: PlayoutFolder; set?: PlayoutSetInput; at?: string; days?: number }
/** A part of a 24/7 channel's list that fills itself: a Watch Folder (or a directory in it), a whole series, a whole category. */
export interface PlayoutSetInput {
  kind: 'folder' | 'series' | 'category';
  watch_folder?: number;
  dir?: string;
  recursive?: boolean;
  item_id?: number;
  season?: number;
  category_id?: number;
  sort: 'name' | 'random' | 'newest';
}
export interface PlayoutSet extends PlayoutSetInput { id: number; label: string; titles: number; left_out: number; adult_out: number; position: number; at: string; days: number }
/** What a 24/7 channel's titles play as. format: '' titles in another format than the first are left out, 'auto' the format most have, or 'h264/aac'. */
export interface PlayoutOptions { format: string; audio_lang: string; audio_lang2: string; shuffle: boolean }
export interface PlayoutFormatChoice { format: string; titles: number; copies: number; copy_bytes: number; left_out: number }
/** The formats and sound languages of a channel's titles and the prepared copies it needs. */
export interface PlayoutMix {
  format: string;
  common: string;
  choices: PlayoutFormatChoice[];
  copies: number;
  preparing: number;
  failed: number;
  no_room: number;
  copy_bytes: number;
  room: number; // what the server gives all prepared copies, and what they take there (0: not reported)
  used: number;
  now?: string; // the format it plays in while it waits for the copies
  second: boolean;
  second_missing: number;
  languages: { lang: string; titles: number }[];
  server: number;
  can_copy: boolean;
}
export interface PlayoutSources {
  folders: { id: number; label: string; kind: 'movie' | 'series'; titles: number; dirs: string[] }[];
  categories: { id: number; name: string; type: 'vod' | 'series'; titles: number; is_adult: boolean }[];
}

export interface PlayoutEntry {
  position: number;
  item_id: number;
  episode_id: number | null;
  kind: 'movie' | 'series' | 'file';
  folder?: PlayoutFolder | null; // a file of this folder (one programme in the editor)
  set?: PlayoutSet | null; // a title of this set (one programme in the editor)
  at: string;   // fixed time of day, "20:15" ('': none)
  days: number; // its days of the week, bit 0 is Monday (0: every day)
  title: string;
  year: number | null;
  season?: number;
  episode?: number;
  episode_title?: string;
  overview: string;
  genres: string[];
  poster: string;
  runtime_min: number;
  file_id: number | null;
  duration_ms: number;
  resolution: number;
  codec: string;
  container: string;
  size: number;
  node_name: string;
  media: MediaInfo | null;
  check: { status: 'ok' | 'warn' | 'skip'; reasons: string[]; audio_index?: number; percent?: number; copy?: boolean };
}

export interface MediaInfo {
  duration_ms: number;
  container: string;
  video?: { codec: string; profile?: string; bit_depth?: number; chroma?: string; width: number; height: number };
  audio: { codec: string; lang: string; channels?: number; default?: boolean }[];
}

export interface PlayoutCheck { ok: number; warn: number; skip: number; reasons: Record<string, number>; formats: { label: string; count: number }[] }

export interface PlayoutSlot { entry: PlayoutEntry; start: string; stop: string }

export interface PlayoutChannel {
  stream_id: number;
  name: string;
  stream_slug: string;
  logo_url: string;
  enabled: boolean;
  epoch: string;
  zone: string; // the time zone of its fixed times ('': none)
  updated_at: string;
  items: number;
  duration_ms: number;
  now: PlayoutSlot | null;
  next: PlayoutSlot | null;
  check: PlayoutCheck;
  format: string;
  audio_lang: string;
  audio_lang2: string;
  shuffle: boolean;
  run_mode: 'live' | 'on_demand' | 'stopped';
  run_held?: 'catchup' | 'push';
  engine_options?: ChannelOptions;
  edits: number; // counts the saves: sent back, so that nobody saves over somebody else
  mix?: PlayoutMix; // with one channel, not in the list
}

/** Which titles of a programme that is not saved yet would play: one entry per item. */
export interface PlayoutPreview { items: { duration_ms: number; check: PlayoutEntry['check']; titles?: number; playing?: number; adult_out?: number }[]; check: PlayoutCheck; mix?: PlayoutMix }
export interface PlayoutDetail { channel: PlayoutChannel; items: PlayoutEntry[]; schedule: PlayoutSlot[]; sets?: PlayoutSet[] }

// ---- import lists ------------------------------------------------------------------------

// ---- server setup over SSH ---------------------------------------------------------------

// ---- audit log & retention ----------------------------------------------------------------

export interface AuditEntry {
  id: number; at: string; actor_id: number | null; actor: string; role: string; ip: string;
  action: string; target_type: string; target_id: string; target_name: string; status: number; details: Record<string, unknown> | unknown[];
  method?: string; path?: string; user_agent?: string; name_now?: boolean;
}
/** The audit log's numbers: entries the filter finds, every entry, size, oldest, page. */
export interface AuditSummary { matching: number; total: number; bytes: number; oldest: string | null; newer: number; retain_days: number }
export interface LogTableStat { key: string; rows: number; bytes: number; oldest: string | null; retain_days: number; last_pruned: number }
export interface DBOverview { version: string; connections: number; max_connections: number; started_at: string; tables: { name: string; rows: number; bytes: number }[] }
export interface LogStats { tables: LogTableStat[]; database_bytes: number; last_run?: string; database?: DBOverview }

/** Unlimited reseller plan: monthly fee in credits instead of credits per line. */
export interface UnlimitedPlan {
  id: number; name: string; max_lines: number; included_subs: number; extra_sub_credits: number; monthly_credits: number;
  description: string; enabled: boolean; sort_order: number; created_at: string; in_use: number;
}

/** The plan covering an account (it may belong to the account above). */
export interface AccountPlan {
  account_id: number; account_name: string; plan: UnlimitedPlan; status: 'active' | 'overdue' | 'suspended';
  paid_until: string; overdue_since: string | null; started_at: string;
  lines_active: number; sub_accounts: number; fee: number; credits: number;
}

/** Restream package: connections (relayed channels) for a price per month, sold for 1-6 months. */
export interface RestreamPackage {
  id: number; name: string; max_connections: number; price_cents: number; enabled: boolean; in_shop: boolean;
  sort_order: number; created_at: string; bouquet_ids: number[]; line_count: number;
  shop_category_id?: number | null; featured?: boolean; features?: string;
  kind?: 'live' | 'vod'; trial_days?: number; translations?: Translations;
  vod_discount?: number; // live: % off the VOD add-on in the checkout
  prices?: Record<string, number>; // exact price per further currency (cents)
  period_discounts?: Record<string, number>; // % off a period paid ahead (months -> percent)
}

/** A category of the shop's top navigation. */
export interface ShopCategory {
  id: number; name: string; slug: string; icon: string; headline: string; description: string; enabled: boolean; sort_order: number; packages: number;
  translations?: Translations;
}

// ---- movies and series (the libraries and VOD streams in one list) -------------------------------

export interface Title {
  key: string; // "item:<id>" or "stream:<id>"
  library_id: number; // 0: a VOD stream
  library_name: string;
  kind: 'movie' | 'series';
  tmdb_id: number;
  title: string;
  year: number | null;
  poster: string;
  rating: number;
  item_id: number | null;
  stream_id: number | null; // a VOD stream (Streams › VOD streams)
  source: TitleSource;
  provider?: string; // a provider's VOD stream: the provider's name
  servers: number[]; // where it plays from (#523): 0 = the main server
  missing: number; // the provider no longer lists it (a series: so many episodes)
  faulty: number; // own files with something wrong
  provider_off: boolean; // its provider is switched off: it does not play
  updated_at: string; // when it last got something to watch
  no_match: boolean;
  files: number;
  bytes: number;
  max_resolution: number;
  episodes: number;
  requests: number;
  viewers?: number; // lines watching it right now
  added_at: string;
  stream?: TitleStream; // library titles: the best file
  categories?: TitlePlace[]; // where the players find it (manual first, then automatic; id 0 = the library's catch-all)
  bouquets?: TitlePlace[];
}

export interface TitleStream {
  resolution: number; codec: string; hdr: boolean; container: string; bitrate: number; duration_ms: number; audio: string[]; languages: string[]; subs: string[]; servers: string[] | null;
}
export interface TitlePlace { id: number; name: string; auto?: boolean; /** The primary one of the categories placed by hand. */ main?: boolean }

/** Where a title comes from: files on the servers (VOD OS), a remote library's URL, the XUI importer, or a provider's or a playlist's (M3U) VOD stream. */
export type TitleSource = 'files' | 'remote' | 'xui' | 'provider' | 'm3u';

export type TitleState = 'all' | 'faulty' | 'missing' | 'nomatch' | 'empty';

export interface TitleDetail {
  details: {
    id: number; imdb_id: string; tvdb_id: number; title: string; original_title: string; overview: string; poster: string; backdrop: string;
    genres: string[] | null; rating: number; runtime: number; release_date: string; actors: string[] | null; director: string; trailer: string; seasons: number[] | null;
  };
  library: { id: number; name: string; kind: 'movie' | 'series'; language: string };
  item_id: number;
  place: { categories?: TitlePlace[]; bouquets?: TitlePlace[]; category_id?: number | null; stream?: TitleStream };
}

// ---- moved out of page files (one home for the shapes the shared query hooks return) ----

export interface StreamHealthInfo {
  stream_id: number; status: 'ok' | 'backup' | 'failing' | 'dead'; fails: number;
  checked_at: string | null; ok_at: string | null; fail_at: string | null; last_error: string; auto_disabled: boolean;
}

/** A start of a channel on one server (server 0: the main server, -1: unknown); reason: see admin.sr_<reason>.
 *  since..at: the same outcome `repeats` times in a row; cleared: the server is reachable again, no longer why it is down. */
export interface StartAttempt {
  stream_id: number; server: number; at: string; since: string; repeats?: number; ok: boolean; reason?: string; detail?: string; cleared?: boolean;
  /** The stream server's name. */
  server_name?: string;
}

export interface HealthData {
  records: Map<number, StreamHealthInfo>;
  recent: Map<number, number>; // failures within the window
  quality: Map<number, StreamQuality>; // running channels with a quality problem
  starts: Map<number, StartAttempt[]>; // failed starts of the last 24 h, newest first
  hours: number;
  threshold: number;
}

export interface ProviderAccountInfo {
  supported: boolean; auth: boolean; status: string; exp_date: string | null; is_trial: boolean;
  active: number; max: number; running: number; checked_at: string; error?: string; warnings: string[];
}

/** A live channel's settings of plan §8 (#102, streams.engine_options). */
export interface ChannelOptions {
  gen_pts: boolean;
  native_frames: boolean;
  all_streams: boolean;
  allow_recording: boolean;
  direct_source: boolean;
  direct_stream: boolean;
  fps_restart: boolean;
  fps_threshold: number; // percent, 50–100
  custom_sid: string;
  probesize: number; // bytes
  auto_restart: boolean;
  auto_restart_time: string; // HH:MM, the stream server's local time
  llod: '' | 'v2' | 'v3';
  restart_on_edit: boolean;
  transcode: string; // '': off; '1080p', '720p', '480p' (H.264 and AAC, at most this high) or an own profile's key (TranscodeProfile.key)
  keep_running: boolean; // runs without viewers
  keep_from: string; // HH:MM, the panel's time zone; both empty: all day
  keep_to: string;
  qualities: string[]; // lower qualities beside the channel as it comes: keys of transcoding profiles, at most 3
  qualities_ready: boolean; // they run as long as the channel does, not only while somebody watches over HLS
  start_buffer: '' | StartBuffer; // what a new viewer gets at once; '': as in Settings › Streaming
}

/** What a transcoding profile converts to (store.TranscodeSpec): numbers and words of short lists only. */
export interface TranscodeSpec {
  codec: 'h264' | 'hevc';
  height: number; // at most; 0: the source's
  fps: number; // 0: the source's
  quality: number; // 16 (best) to 35
  max_kbps: number;
  keyframe: number; // seconds
  deinterlace: boolean;
  audio_codec: 'aac' | 'mp2' | 'ac3';
  audio_kbps: number;
  audio_channels: 1 | 2 | 6;
  normalize: boolean;
  hardware: 'auto' | 'card' | 'cpu';
  logo_corner: 'tl' | 'tr' | 'bl' | 'br';
  logo_size: number; // percent of the picture's width
  logo_margin: number;
  logo_opacity: number;
}

/** An own transcoding profile. */
export interface TranscodeProfile {
  id: number;
  key: string; // what ChannelOptions.transcode names
  name: string;
  spec: TranscodeSpec;
  has_logo: boolean;
  channels: number; // that use it
  updated_at: string;
}

/** A lower quality of a running channel on one server (uplink.ChannelRendition). key '': the server's agent makes none (note old_agent). */
export interface ChannelQuality {
  key: string;
  on?: boolean; // players are offered it
  width?: number;
  height?: number;
  kbps?: number;
  encoder?: 'cpu' | 'nvenc' | 'qsv' | 'vaapi';
  note?: string;
  detail?: string;
  cpu_pct?: number;
  server: string;
}

/** How a stream server converts a running channel (ChannelLive.transcode). */
export interface ChannelTranscode {
  encoder: '' | 'cpu' | 'nvenc' | 'qsv' | 'vaapi'; // '': passed on as it is
  note?: 'no_card' | 'card_full' | 'card_failed' | 'limit' | 'failed';
  detail?: string;
  cpu_pct: number; // of all the server's cores
  server: string;
}

/** The start buffers to choose from (store.StartBuffers): automatic, off or seconds. */
export const START_BUFFERS = ['auto', 'off', '2', '3', '5', '8'] as const;
export type StartBuffer = typeof START_BUFFERS[number];

/** The plan's defaults (store.DefaultChannelOptions). */
export const DEFAULT_CHANNEL_OPTIONS: ChannelOptions = {
  gen_pts: true, native_frames: false, all_streams: false, allow_recording: true, direct_source: false, direct_stream: false,
  fps_restart: true, fps_threshold: 85, custom_sid: '', probesize: 512000, auto_restart: false, auto_restart_time: '06:00', llod: '', restart_on_edit: false, transcode: '',
  keep_running: false, keep_from: '', keep_to: '', start_buffer: '', qualities: [], qualities_ready: false,
};

/** A line's playback address (#192). */
export type PlayScheme = 'auto' | 'https' | 'http';
export const PLAY_SCHEMES: PlayScheme[] = ['auto', 'https', 'http'];
