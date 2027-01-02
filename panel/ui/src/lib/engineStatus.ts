import { fixed } from './format.ts';
// The 2.0 engine's dashboard, channel states and process view (#73): the API's
// shapes and the pure helpers the pages share (tested in scripts/engine.test.mjs).

export type EngineChannelState = 'running' | 'starting' | 'down' | 'idle' | 'unknown';
export type EngineReason = 'source_failed' | 'breaker_open' | 'no_server' | 'update_agent' | 'server_full' | 'provider_disabled' | 'not_running' | '';

export interface EngineProblem { level: 'critical' | 'warning'; key: string; args?: Record<string, string>; link: string }

export interface DashServer {
  id: number; name: string; role: 'main' | 'lb' | 'proxy'; state: 'up' | 'away' | 'draining' | 'pending' | 'cancelled';
  viewers: number; channels_running: number; in_bps: number | null; out_bps: number | null;
  disk: '' | 'ok' | 'warn' | 'full'; disk_pct: number | null; agent_version: string; protocol: number; behind: boolean;
  last_report_at?: string | null;
}

export interface EngineDashboard {
  servers_up: number; servers_total: number; servers_waiting: number; servers: DashServer[];
  channels: { running: number; starting: number; down: number; idle: number; unknown: number };
  viewers: number; in_bps: number; out_bps: number; rates_known: boolean; cert_days_left: number | null;
  agents_behind: number; problems: EngineProblem[];
}

/** The Servers tile (#78): up of every server not cancelled, and why the rest are not up (i18n keys and arguments). */
export function serversTile(d: Pick<EngineDashboard, 'servers_up' | 'servers_total' | 'servers_waiting'>) {
  const waiting = d.servers_waiting ?? 0;
  const away = d.servers_total - d.servers_up;
  const sub: [string, Record<string, number>][] = [];
  if (away > 0) sub.push(['admin.dash_servers_away', { n: away }]);
  if (waiting > 0) sub.push(['admin.dash_servers_waiting', { n: waiting }]);
  if (sub.length === 0) sub.push(['admin.dash_servers_ok', {}]);
  return { value: `${d.servers_up} / ${d.servers_total + waiting}`, away, waiting, sub };
}

/** The dashboard's server table: the enrolled servers (waiting ones get one line linking to Servers, cancelled ones none). */
export const dashTableServers = (servers: DashServer[]) => servers.filter((s) => s.state !== 'pending' && s.state !== 'cancelled');

export interface EngineChannelView { id: number; name: string; state: EngineChannelState; reason?: EngineReason; viewers: number }
export interface EngineStates { channels: Record<string, EngineChannelView> }

export interface ProcChannel {
  id: string; stream_id: number; name: string; state: Exclude<EngineChannelState, 'idle' | 'unknown'>; reason?: EngineReason;
  viewers: number; source: number; sources: number; uptime_s: number; restarts_24h: number; in_bps: number; out_bps: number;
  worker_pid?: number; last_failure?: string; first_picture_ms?: number;
}
export interface ProcProcess { pid: number; kind: 'agent' | 'worker'; rss_bytes?: number; channels: number; sessions?: number }
export interface ProcJob { id: string; name: string; kind?: string; stage: string; running?: boolean; error?: string; duplicate_of?: string }
export interface ProcessView { server: DashServer; detail: boolean; channels: ProcChannel[]; processes: ProcProcess[]; jobs: ProcJob[] }

export type ProcFilter = 'all' | 'running' | 'starting' | 'down';
export const PROC_FILTERS: readonly ProcFilter[] = ['all', 'running', 'starting', 'down'];

/** The channels of the process view that match the state filter and the search (name or id). */
export function filterProcChannels(rows: ProcChannel[], f: ProcFilter, q: string): ProcChannel[] {
  const needle = q.trim().toLowerCase();
  return rows.filter((c) => (f === 'all' || c.state === f) &&
    (!needle || c.name.toLowerCase().includes(needle) || String(c.stream_id) === needle || c.id.toLowerCase() === needle));
}

/** How many channels are in each state (the filter's counts). */
export function countProcStates(rows: ProcChannel[]): Record<ProcFilter, number> {
  const c: Record<ProcFilter, number> = { all: rows.length, running: 0, starting: 0, down: 0 };
  for (const r of rows) c[r.state]++;
  return c;
}

/** The middle of the channels' times to the first picture, in ms; null when fewer than three are known. */
export function medianFirstPicture(rows: ProcChannel[]): number | null {
  const ms = rows.map((c) => c.first_picture_ms ?? 0).filter((n) => n > 0).sort((a, b) => a - b);
  return ms.length < 3 ? null : ms[Math.floor((ms.length - 1) / 2)];
}

/** The i18n key and arguments of the source in use: primary, a backup, none. */
export function sourceText(source: number, sources: number): [string, Record<string, string | number>?] {
  if (source < 0 || sources === 0) return ['admin.proc_src_none'];
  return source === 0 ? ['admin.proc_src_primary'] : ['admin.proc_src_backup', { n: source }];
}

/** Why a source check failed: the text in the reader's language where the check names one (error_key), else what it said. */
export const probeError = (r: { error?: string; error_key?: string }, t: (key: string, vars?: Record<string, string | number>) => string) =>
  (r.error_key ? t(r.error_key, { error: r.error ?? '' }) : r.error ?? '');

/** The i18n key that says why a channel is down ('' when it is not). */
export const reasonKey = (r?: EngineReason) => (r ? `admin.ch2_reason_${r}` : '');

/** A rate in bits per second as the panel writes bitrates; "–" for an unknown one. */
export function fmtBps(bps: number | null | undefined): string {
  if (bps == null) return '–';
  if (bps <= 0) return '0 kbit/s';
  const k = bps / 1000;
  if (k >= 1_000_000) return `${fixed(k / 1_000_000, 1)} Gbit/s`;
  if (k >= 1000) return `${fixed(k / 1000, k >= 100_000 ? 0 : 1)} Mbit/s`;
  return `${Math.max(1, Math.round(k))} kbit/s`;
}

/** Running channels with a quality problem (frozen picture, looping, no audio or silence), as the stream servers report them (#131). */
export function channelProblems(channels?: { online: boolean; frozen?: boolean; loops?: number; no_audio?: boolean }[]) {
  const c = { frozen: 0, looping: 0, silent: 0, total: 0 };
  for (const ch of channels ?? []) {
    if (!ch.online) continue;
    if (ch.frozen) c.frozen++;
    if ((ch.loops ?? 0) > 0) c.looping++;
    if (ch.no_audio) c.silent++;
    if (ch.frozen || (ch.loops ?? 0) > 0 || ch.no_audio) c.total++;
  }
  return c;
}

interface Issue { level: string; key: string; args?: Record<string, string>; link: string }

/** The health report's lines the stream servers' dashboard names itself. */
const onDashboard = (key: string) => key.startsWith('admin.issue_srv_') || key === 'admin.issue_no_server';

/**
 * What is wrong now, the one rule of the dashboard, Servers and Incidents: the stream servers' problems, then the
 * panel's own checks (its host, backups, EPG, providers), then the running channels' quality (#131). A page that
 * says all is fine asks this list first (useProblems).
 */
export function currentProblems(dash: Pick<EngineDashboard, 'problems'> | undefined, health: { servers: { issues: Issue[] }[]; issues: Issue[] } | undefined,
  channels?: Parameters<typeof channelProblems>[0]): EngineProblem[] {
  const own = health ? [...health.servers.flatMap((x) => x.issues), ...health.issues] : [];
  const out: EngineProblem[] = [...(dash?.problems ?? []), ...own.filter((i) => i.level !== 'info' && !(dash && onDashboard(i.key)))
    .map((i) => ({ level: i.level === 'critical' ? 'critical' as const : 'warning' as const, key: i.key, args: i.args, link: i.link }))];
  const q = channelProblems(channels);
  if (q.total > 0) {
    out.push({ level: 'warning', key: 'admin.issue_channel_quality', link: '/channels?state=problems',
      args: { n: String(q.total), frozen: String(q.frozen), looping: String(q.looping), silent: String(q.silent) } });
  }
  return out;
}
