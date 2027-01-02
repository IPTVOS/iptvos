// The Servers list's resource bars and addresses and the server page (#145, K-228):
// the API's shapes and the pure helpers the pages share (tested in scripts/servers.test.mjs).
// Imports name their .ts file: node's tests load this module as it is.
import { PING, level, pct } from './viz.ts';
import { fixed } from './format.ts';
import type { AddrDistribution, FrontView, PlayAddress, ProxyTraffic, ProxyView } from './playAddresses.ts';

export interface ServerIP { ip: string; country?: string; private?: boolean }
export interface HostDisk { mount: string; total: number; used: number }
export interface HostLoad {
  cpu_pct: number; cores: number; mem_used: number; mem_total: number; uptime_s: number; net_in_bps: number; net_out_bps: number;
  disks?: HostDisk[]; addrs?: string[]; // protocol 18
  nic_mbps?: number; // protocol 22 (#189): the card's link speed the agent detected (0 or absent: unknown)
  // #189: the interface the card's bytes are counted on (a bond, a bridge's port, a VLAN's parent) and its rates;
  // net_in/out_bps sum every interface and count a bond and its members twice. nic_virtual: a VM's or virtual card.
  nic_if?: string; nic_in_bps?: number; nic_out_bps?: number; nic_virtual?: boolean;
}
export interface ServerStorage {
  vod_library: boolean; vod_cache: boolean; vod_total: number; vod_free: number;
  record_disk?: '' | 'ok' | 'warn' | 'prune' | 'stop'; record_pct: number; record_free: number; recording: number;
}
export interface ServerDetail {
  control_addr?: string; host_key_fp?: string; storage: ServerStorage | null;
  // #188: its link to the panel and the channels it carries with its part in each
  link?: LinkHealth; channels?: CarriedChannel[];
  // #190: its play addresses (load balancers, proxy servers) and where their DNS must point; #191: a stream
  // server's proxy servers, a proxy server's stream servers and what it forwarded
  addresses?: PlayAddress[]; address_distribution?: AddrDistribution; point_to?: string[];
  // Main only: its viewers' address while its list is empty, the panel's own address, Caddy's certificates seen
  default?: string; panel_url?: string; certs_known?: boolean;
  proxies?: ProxyView[]; fronts?: FrontView[]; proxy_traffic?: ProxyTraffic | null;
  // the GeoIP databases that are loaded: without one a rule by country or provider cannot be checked
  geo_country?: boolean; geo_asn?: boolean;
}
/** Which viewers a server takes (panel/internal/streamlink/prefer.go): everybody, some first, only some. */
export type PreferMode = '' | 'prefer' | 'only';
export interface PreferOf { prefer_mode?: PreferMode; prefer_countries?: string[] | null; prefer_asns?: number[] | null }
/** The most countries, and the most providers, one rule names. */
export const PREFER_MAX = 50;

/** Who a server prefers, as codes ("DE", "AS64500"), and the first of them in short ("DE, AT, FR +2"); null: everybody. */
export function preferList(s: PreferOf): { short: string; all: string } | null {
  if (!s.prefer_mode) return null;
  const list = [...(s.prefer_countries ?? []), ...(s.prefer_asns ?? []).map((n) => `AS${n}`)];
  return { short: list.slice(0, 3).join(', ') + (list.length > 3 ? ` +${list.length - 3}` : ''), all: list.join(', ') };
}

/** AS numbers as typed ("AS64500, 64501"), each once; null: one is not an AS number. */
export function parseASNs(raw: string): number[] | null {
  const out: number[] = [];
  for (const p of raw.split(/[\s,;]+/).filter(Boolean)) {
    const n = /^(as)?\d{1,10}$/i.test(p) ? Number(p.replace(/^as/i, '')) : 0;
    if (n < 1 || n > 4294967295) return null;
    if (!out.includes(n)) out.push(n);
  }
  return out;
}
/** A server's link to the panel (panel/internal/streamlink/linkhealth.go). */
export interface LinkHealth {
  flaps: number; up_since?: string; last_contact?: string; last_drop?: string; relay_rtt_ms?: number;
  /** The ports its agent takes own encoders on, why one does not listen, how many encoders send now. */
  ingest?: { srt_port: number; rtmp_port: number; errors?: Record<string, string>; receiving: number };
}
/** A channel a server carries in the plans in force: it reads the source, pulls from a parent, or reads the source
 *  because its parent cannot be reached (#188). */
export interface CarriedChannel {
  id: number; name: string; role: 'source' | 'relay' | 'fallback'; parent?: number; parent_name?: string; timeshift?: boolean;
  encoder?: boolean; // the channel's main source is an own encoder
}
export interface LoadPoint { t: string; cpu: number | null; mem: number | null; disk: number | null; net_in: number | null; net_out: number | null; viewers: number }

/** The part of a server the helpers read. */
export interface LoadOf {
  connected: boolean; host: HostLoad | null; disk_pct: number | null; nic_mbps: number; out_bps?: number; ips?: ServerIP[] | null;
}

/** The address a list row shows: its first public one, else its first private one; the rest are counted. */
export function mainIP(ips: ServerIP[] | null | undefined): { ip: ServerIP | null; more: number } {
  const list = ips ?? [];
  const ip = list.find((x) => !x.private) ?? list[0] ?? null;
  return { ip, more: Math.max(0, list.length - 1) };
}

/** The countries of a server's public addresses, each once, in order. */
export const countriesOf = (ips: ServerIP[] | null | undefined) =>
  [...new Set((ips ?? []).filter((x) => !x.private && x.country).map((x) => x.country as string))];

/** What a server sends: its network's outgoing rate, else its viewers' data (bit/s). */
export const sendingBps = (s: Pick<LoadOf, 'host' | 'out_bps'>) => Math.max(s.host?.net_out_bps ?? 0, s.out_bps ?? 0);

/**
 * Where a server's card speed comes from (#189): typed by the operator, detected on its physical card, detected on a
 * virtual card (not used: unknown), ignored by the operator (nic_mbps -1: unknown), or nothing detected.
 */
export type NicSource = 'manual' | 'detected' | 'virtual' | 'ignored' | null;

/** nic_mbps -1: the operator said the card speed is unknown; the detected one limits nothing (streamlink.NICIgnore). */
export const NIC_IGNORE = -1;

/** The network card speed in use (Mbit/s, 0: unknown): the operator's value, else the one detected on a physical card. */
export function nicSpeed(s: Pick<LoadOf, 'host' | 'nic_mbps'>): { mbps: number; source: NicSource } {
  if (s.nic_mbps > 0) return { mbps: s.nic_mbps, source: 'manual' };
  const d = s.host?.nic_mbps ?? 0;
  if (!(d > 0)) return { mbps: 0, source: null };
  if (s.nic_mbps === NIC_IGNORE) return { mbps: 0, source: 'ignored' };
  if (s.host?.nic_virtual) return { mbps: 0, source: 'virtual' };
  return { mbps: d, source: 'detected' };
}

/** How busy the card is (bit/s, the larger direction): its own interface's rates, else the sum of every interface. */
export function cardBusyBps(s: Pick<LoadOf, 'host' | 'out_bps'>): number {
  const h = s.host;
  if (h?.nic_if) return Math.max(h.nic_out_bps ?? 0, h.nic_in_bps ?? 0);
  return Math.max(sendingBps(s), h?.net_in_bps ?? 0);
}

/** Share of the network card in use (0–100), null without a card speed or a report. */
export function nicPct(s: Pick<LoadOf, 'host' | 'out_bps' | 'nic_mbps'>): number | null {
  const { mbps } = nicSpeed(s);
  if (!s.host || !(mbps > 0)) return null;
  return Math.min(100, (100 * cardBusyBps(s)) / (mbps * 1_000_000));
}

/** Plan 21 §3.4: a faint hint when a server uses more than 90 % of its network card. */
export const nicBusy = (s: Pick<LoadOf, 'host' | 'out_bps' | 'nic_mbps'>) => (nicPct(s) ?? 0) > 90;

export interface Bars { cpu: number | null; ram: number | null; disk: number | null; net: number | null }

/** The list's four bars (0–100; null: not reported, shown as "–"). Only a connected server has them. */
export function resourceBars(s: LoadOf): Bars | null {
  if (!s.connected || !s.host) return null;
  const h = s.host;
  return {
    cpu: Math.min(100, Math.max(0, h.cpu_pct)),
    ram: h.mem_total > 0 ? (100 * h.mem_used) / h.mem_total : null,
    disk: s.disk_pct ?? null,
    net: nicPct(s),
  };
}

/** The fullest disk first, then by mount. */
export const sortDisks = (d: HostDisk[] | null | undefined) =>
  [...(d ?? [])].sort((a, b) => b.used / Math.max(1, b.total) - a.used / Math.max(1, a.total) || a.mount.localeCompare(b.mount));

/** The VOD disk's use: library (home node) or cache (mirror, LB); null: no VOD here. */
export function vodUse(st: ServerStorage | null | undefined): { kind: 'library' | 'cache'; used: number; total: number } | null {
  if (!st || !(st.vod_total > 0) || (!st.vod_library && !st.vod_cache)) return null;
  return { kind: st.vod_library ? 'library' : 'cache', used: Math.max(0, st.vod_total - st.vod_free), total: st.vod_total };
}

/** The chart rows: one per minute, rates in Mbit/s; a missing minute breaks the line (null). */
export function chartRows(points: LoadPoint[]) {
  const out: { t: number; cpu: number | null; mem: number | null; disk: number | null; in: number | null; out: number | null; viewers: number | null }[] = [];
  let last = 0;
  for (const p of points) {
    const t = Date.parse(p.t);
    if (last && t - last > 3 * 60_000) out.push({ t: last + 60_000, cpu: null, mem: null, disk: null, in: null, out: null, viewers: null });
    out.push({
      t, cpu: p.cpu, mem: p.mem, disk: p.disk, viewers: p.viewers,
      in: p.net_in == null ? null : p.net_in / 1e6, out: p.net_out == null ? null : p.net_out / 1e6,
    });
    last = t;
  }
  return out;
}

/** A network chart's axis label of a rate in Mbit/s: "0", "250k", "12M", "1.2G". */
export function rateTick(mbps: number): string {
  if (!(mbps > 0)) return '0';
  if (mbps >= 1000) return `${fixed(mbps / 1000, 1).replace(/[.,]0$/, '')}G`;
  if (mbps >= 1) return `${Math.round(mbps * 10) / 10}M`;
  return `${Math.round(mbps * 1000)}k`;
}

/** The latest and the highest value of a series (null: none). */
export function seriesNow(rows: ReturnType<typeof chartRows>, key: 'cpu' | 'mem' | 'disk' | 'in' | 'out') {
  let now: number | null = null, peak: number | null = null;
  for (const r of rows) {
    const v = r[key];
    if (v == null) continue;
    now = v;
    peak = peak == null ? v : Math.max(peak, v);
  }
  return { now, peak };
}

/** Mbit/s as typed in a settings field: a whole number ≥ 0, empty is 0; null: not a number. */
export function parseMbps(s: string): number | null {
  const t = s.trim();
  if (t === '') return 0;
  if (!/^\d+$/.test(t)) return null;
  const n = Number(t);
  return n <= 10_000_000 ? n : null;
}

// ---- the Servers list of the 2.0 design language (#156, docs/design.md) ------------------------------------

/** A server's state as the list shows it: one word, one tone. */
export type ServerState = 'up' | 'draining' | 'away' | 'waiting' | 'cancelled' | 'old';

export interface ListServer extends LoadOf {
  id: number; name: string; status: 'pending' | 'active' | 'cancelled'; enrolled: boolean; agent_version: string; protocol: number;
  draining: boolean; drain: boolean; viewers: number; capacity: number; ping_ms?: number | null; behind?: boolean;
  role: 'main' | 'lb' | 'proxy'; ssh_host: string; play_url: string; play_at: string;
  issues?: ServerIssue[] | null;
}

// ---- a server's errors (#183) and its certificate (#182) -------------------------------------------------------

/** What the panel sees wrong with a server (panel/internal/streamlink/serverissues.go). */
export type IssueKind = 'away' | 'update_needed' | 'update_failed' | 'cert_failed' | 'cert_expiring' | 'disk_full' | 'sources_down'
  | 'relay_unreachable' | 'port_unreachable' | 'link_flaps' | 'address_failed' | 'proxy_unreachable' | 'nic_busy' | 'cpu_busy' | 'mem_busy' | 'clock_off';
export const ISSUE_KINDS: IssueKind[] = ['away', 'update_needed', 'update_failed', 'cert_failed', 'cert_expiring', 'disk_full', 'sources_down',
  'relay_unreachable', 'port_unreachable', 'link_flaps', 'address_failed', 'proxy_unreachable', 'nic_busy', 'cpu_busy', 'mem_busy', 'clock_off'];
/** Why a load balancer keeps its version (agentupdate.go); "main": the panel's own server. */
export type UpdateReason = 'auto_off' | 'away' | 'no_updater' | 'would_interrupt' | 'failed' | 'timeout' | 'busy' | 'main' | 'not_kept' | 'held';
export const UPDATE_REASONS: UpdateReason[] = ['auto_off', 'away', 'no_updater', 'would_interrupt', 'failed', 'timeout', 'busy', 'main', 'not_kept', 'held'];

export interface ServerIssue {
  kind: IssueKind; level: 'warning' | 'critical'; since?: string; reason?: UpdateReason; detail?: string; args?: Record<string, string>;
}
export interface CertView {
  kind: 'play' | 'ip' | 'none'; names: string[]; issuer?: string; issued_at?: string; not_after?: string;
  state?: 'off' | 'waiting' | 'ok' | 'failed'; last_attempt?: string; last_error?: string;
  served?: { names?: string[]; issuer?: string; not_before: string; not_after: string } | null;
}

/** The server's errors, critical first (the order of the API otherwise). */
export function serverIssues(s: Pick<ListServer, 'issues'>): ServerIssue[] {
  const list = (s.issues ?? []).filter((i) => ISSUE_KINDS.includes(i.kind));
  return [...list.filter((i) => i.level === 'critical'), ...list.filter((i) => i.level !== 'critical')];
}

/** The text key of an error's next step: Main's certificates come from Caddy, which retries by itself. */
export const issueFixKey = (i: Pick<ServerIssue, 'kind'>, role: string): string =>
  i.kind === 'cert_failed' && role === 'main' ? 'admin.srv_iss_cert_failed_main_fix' : `admin.srv_iss_${i.kind}_fix`;

/** The errors a row's attention mark names: all but "away" (the state's dot and word say it). */
export const markIssues = (s: Pick<ListServer, 'issues'>) => serverIssues(s).filter((i) => i.kind !== 'away');

/**
 * Whether a server needs a look, as the dashboard's problem list sees it: a load or version reason (attentionOf), an
 * error of its own, not connected, or the panel's own server without its agent (a server just added only waits).
 */
export const needsLook = (s: ListServer) => {
  const st = serverState(s);
  return attentionOf(s).length > 0 || markIssues(s).length > 0 || st === 'away' || (st === 'waiting' && s.role === 'main');
};

/** Days until a certificate ends (null: none). */
export function certDaysLeft(c: Pick<CertView, 'not_after'> | null | undefined, now = Date.now()): number | null {
  if (!c?.not_after) return null;
  return Math.max(0, Math.floor((Date.parse(c.not_after) - now) / 86_400_000));
}

export function serverState(s: Pick<ListServer, 'status' | 'enrolled' | 'connected' | 'agent_version' | 'protocol' | 'draining' | 'drain'>): ServerState {
  if (s.status === 'cancelled') return 'cancelled';
  if (!s.enrolled) return 'waiting';
  if (!s.connected) return 'away';
  if (s.agent_version && s.protocol < 3) return 'old';
  if (s.draining || s.drain) return 'draining';
  return 'up';
}

/** Why a connected server needs a look (empty: it is fine): a resource from its warn threshold, a slow ping, an old agent, a drain. */
export type Attention = 'cpu' | 'ram' | 'disk' | 'net' | 'viewers' | 'ping' | 'behind' | 'draining';

export function attentionOf(s: ListServer): Attention[] {
  const st = serverState(s);
  if (st !== 'up' && st !== 'draining') return [];
  const out: Attention[] = [];
  const b = resourceBars(s);
  // the one list of thresholds (lib/viz.ts, docs/design.md § 5)
  if (b) for (const k of ['cpu', 'ram', 'disk', 'net'] as const) if (level(b[k]) !== 'ok' && level(b[k]) !== 'none') out.push(k);
  const v = pct(s.viewers, s.capacity);
  if (v != null && level(v) !== 'ok') out.push('viewers');
  if (s.ping_ms != null && level(s.ping_ms, PING) !== 'ok') out.push('ping');
  if (s.behind) out.push('behind');
  if (st === 'draining') out.push('draining');
  return out;
}

/** The list's filter: all, online (connected), attention (needsLook), offline (away, waiting, cancelled). */
export type ServerFilter = 'all' | 'online' | 'attention' | 'offline';

export function serverFilter(s: ListServer, f: ServerFilter): boolean {
  const st = serverState(s);
  const online = st === 'up' || st === 'draining' || st === 'old';
  switch (f) {
    case 'online': return online;
    case 'attention': return needsLook(s);
    case 'offline': return !online;
    default: return true;
  }
}

/** The server's host as the list's second line shows it: its SSH host, else the host of its play address. */
export function serverHost(s: Pick<ListServer, 'ssh_host' | 'play_url' | 'play_at'>): string {
  if (s.ssh_host) return s.ssh_host;
  const url = s.play_url || s.play_at;
  if (!url) return '';
  try { return new URL(url).hostname; } catch { return url; }
}

/** The search: name, host, any address or its country code (case-insensitive; every word must match). */
export function serverMatches(s: ListServer, q: string): boolean {
  const words = q.trim().toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return true;
  const hay = [s.name, serverHost(s), ...(s.ips ?? []).flatMap((x) => [x.ip, x.country ?? ''])].join(' ').toLowerCase();
  return words.every((w) => hay.includes(w));
}

/** The order after a row's menu moved `id`: to the top, one up, one down, to the bottom. */
export function moveId(order: number[], id: number, where: 'top' | 'up' | 'down' | 'bottom'): number[] {
  const i = order.indexOf(id);
  if (i < 0) return order;
  const rest = order.filter((x) => x !== id);
  const at = where === 'top' ? 0 : where === 'bottom' ? rest.length : where === 'up' ? Math.max(0, i - 1) : Math.min(rest.length, i + 1);
  rest.splice(at, 0, id);
  return rest;
}

/** The totals of the list's summary: servers online (the rest are not connected), viewers, what they send and the cards' capacity (bit/s), how many need a look. */
export function serverTotals(list: ListServer[]) {
  let online = 0, viewers = 0, sending = 0, capacity = 0, attention = 0;
  for (const s of list) {
    const st = serverState(s);
    if (st === 'up' || st === 'draining' || st === 'old') {
      online++;
      viewers += s.viewers;
      sending += sendingBps(s);
      capacity += nicSpeed(s).mbps * 1e6;
    }
    if (needsLook(s)) attention++;
  }
  return { total: list.length, online, viewers, sending, capacity, attention };
}

// ---- advice from the last day's load ---------------------------------------------------------------------------

/** What the last day says about a server: how full its tightest resource was in the busiest 5 % of the minutes. */
export interface LoadAdvice { tight: boolean; what: 'cpu' | 'mem'; pct: number; at: string; viewers: number }

/** From this share in the busiest 5 % of the minutes a server is tight. */
const TIGHT = 85;
/** Fewer minutes than 20 hours say nothing about a day: its evening may be missing. */
const ENOUGH = 20 * 60;

/**
 * at: the minute with the most viewers. The network is left out: the charts'
 * figures are the sum of all interfaces and count a bond, a bridge or a VLAN
 * twice; its own line says when the card is full.
 */
export function loadAdvice(points: LoadPoint[]): LoadAdvice | null {
  if (points.length < ENOUGH) return null;
  const p95 = (v: (number | null | undefined)[]) => {
    const s = v.filter((x): x is number => x != null).sort((a, b) => a - b);
    return s.length < ENOUGH ? null : s[Math.floor(0.95 * (s.length - 1))];
  };
  const all: { what: LoadAdvice['what']; pct: number | null }[] = [
    { what: 'cpu', pct: p95(points.map((p) => p.cpu)) }, { what: 'mem', pct: p95(points.map((p) => p.mem)) }];
  const worst = all.filter((x): x is { what: LoadAdvice['what']; pct: number } => x.pct != null).sort((a, b) => b.pct - a.pct)[0];
  if (!worst) return null;
  const top = points.reduce((a, b) => (b.viewers > a.viewers ? b : a));
  return { tight: worst.pct >= TIGHT, what: worst.what, pct: Math.min(100, Math.round(worst.pct)), at: top.t, viewers: top.viewers };
}
