// API types of the customer area (/api/account, /api/shop).
import type { DeviceLink } from '../lib/types';

export interface IPCheck { ip: string; banned: boolean; blocked: boolean; ban_expires_in?: number }

/** The portal key as typed (or pasted, maybe as the whole portal URL): the 12 base62 characters of the token. */
export const portalKeyOf = (s: string): string => {
  const m = /\/s\/([0-9A-Za-z]{12})(?:\/|$)/.exec(s);
  return (m ? m[1] : s.replace(/[^0-9A-Za-z]/g, '')).slice(0, 12);
};

export interface Offer {
  currency: string; renew_enabled: boolean; shop_enabled: boolean; signup_enabled: boolean;
  pay11: boolean; manual: boolean; manual_info?: string; coupons_active: boolean;
  restream?: boolean;
}

/** currency: of the balance and every amount here (the operator's main currency, whatever the storefront sells in). */
export interface Rewards { enabled: boolean; balance_cents: number; currency: string; code: string; referrer_cents: number; referred_cents: number; loyalty_percent: number; max_spend_percent: number }

export interface Session {
  type: 'customer' | 'line';
  server_name: string;
  offer: Offer;
  mail: boolean;
  customer?: { id: number; email: string; name: string; lang: string; email_verified: boolean; created_at: string; trial_used?: boolean; news?: boolean };
  rewards?: Rewards;
  line_id?: number;
  /** Panel account looking at the customer area as this customer (view only). */
  viewed_by?: string;
  /** Sign-out after inactivity. */
  idle?: { timeout: number; remaining: number };
}

export type LineStatus = 'active' | 'disabled' | 'banned' | 'expired' | 'paused';

export interface LineSummary {
  id: number;
  username: string;
  kind: 'line' | 'mag' | 'restream';
  status: LineStatus;
  exp_date: string | null;
  max_connections: number;
  extra_connections?: number;
  is_trial: boolean;
  package: string | null;
  mac?: string;
}

/** The age lock of a line: its players ask for the PIN from this age (0 = off). */
export interface AgeLockInfo { age_pin: number; age_unrated: boolean; age_leave_out: boolean; pin_set: boolean; /** set-top box: its own PIN is still 0000 */ box_pin_default: boolean }

export interface LineDetail extends LineSummary {
  /** Not for restream lines. */
  age_lock?: AgeLockInfo;
  created_at: string;
  active_connections: number;
  can_renew: boolean;
  // billed_externally: another shop bills the line (its storefront sells through WHMCS, or WHMCS made it):
  // no payment here, renewed and managed at renew_url (can_renew is false then)
  billed_externally?: boolean;
  renew_url?: string;
  currency: string;
  /** How a renewal is paid: the methods and coupons of the line's seller, and whether the reward balance counts there. */
  pay?: { pay11: boolean; manual: boolean; coupons: boolean; rewards: boolean };
  /** The content language of the line ('' = from the provider). */
  vod_language?: string;
  /** How the line's players list a title that is there in several languages: once ('work') or every language ('each'). */
  vod_listing?: 'work' | 'each';
  allowed_countries: string[];
  ip_restricted: boolean;
  allowed_ips?: string[]; // restream lines: the customer's servers
  ip: IPCheck;
  server_name: string;
  devices?: { mac: string; model: string; bound: boolean; last_seen_at: string | null; last_ip: string }[];
}

export interface Access {
  kind: 'line' | 'mag';
  username?: string;
  password?: string;
  /** Opened from the panel by an account that may not read line passwords: no password, no link that carries it. */
  password_hidden?: boolean;
  server: string;
  m3u?: string;
  devices?: DeviceLink[]; // "More devices": the lists of receivers, while playlists are on
  links_plain?: boolean; // the addresses inside a list carry the login
  portal?: string;
  mac?: string;
  portal_key?: string; // MAG: the secret of the portal URL; with the MAC it signs in here
  account: string;
  exp_date?: string;
}

export interface ShopPackage {
  id: number; name: string; duration_days: number; max_connections: number; price_cents: number; extra_conn_cents?: number; extra_conn_max?: number;
  /** a line package: the period this entry is (one per period sold; 0/none = its own term) */
  months?: number;
  /** a restream package: the periods it is paid for ahead here, with their prices */
  periods?: { months: number; days: number; price_cents: number; full_cents?: number; discount?: number }[];
}

export interface CustomerOrder {
  ref: string;
  kind: string;
  status: 'pending' | 'paid' | 'expired' | 'invalid' | 'failed';
  invoice_status: string;
  description: string;
  amount_cents: number;
  currency: string;
  checkout_url: string;
  created_at: string;
  paid_at: string | null;
  days: number;
  user_id: number | null;
  username: string;
  method: '11pay' | 'manual' | 'free' | 'btcpay'; // btcpay: orders from before 2.0.2
  discount_cents: number;
  coupon_code: string;
  manual_info?: string;
  billed_externally?: boolean; // open, but its storefront now sells through another shop: not paid here (no checkout_url)
}

export interface LineIP { ip: string; country: string; user_agent: string; first_seen: string; last_seen: string; hits: number }
