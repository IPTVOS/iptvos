import { useEffect, useState, type ReactNode } from 'react';
import { Pause, Play, TriangleAlert } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { fmtBytes, fmtUptime, formatLocale } from '../lib/format';
import { fmtBps } from '../lib/engineStatus';
import { PING, STALE_MS, compactBps, fmtPing, lastMinutes, level, linkSpeed, pct } from '../lib/viz';
import { attentionOf, cardBusyBps, mainIP, markIssues, nicSpeed, preferList, resourceBars, sendingBps, serverHost, serverState, type LoadPoint, type ServerState } from '../lib/serverPage';
import type { EngineServer } from './EngineSettings';
import { Badge, CapacityBar, MetricCell, RingGauge, Sparkline, StatusDot, UpDownChip, cn, type StatusTone } from '../components/ui';

// The Servers list's cells and the server page's vitals in the IPTV OS 2.0 design language (#156, docs/design.md):
// one component per figure, the same on the list, its phone cards and the server page's header.

export const stateTone: Record<ServerState, StatusTone> = { up: 'ok', draining: 'warn', old: 'warn', away: 'crit', waiting: 'info', cancelled: 'off' };
const stateKey: Record<ServerState, string> = {
  up: 'admin.es_state_connected', draining: 'admin.es_state_draining', old: 'admin.es_state_old', away: 'admin.es_state_away',
  waiting: 'admin.es_state_pending', cancelled: 'admin.es_state_cancelled',
};

/** The state's word ("Connected", "Away", …). */
export function useStateWord() {
  const { t } = useI18n();
  return (s: EngineServer) => {
    const st = serverState(s);
    return st === 'waiting' && s.role === 'main' ? t('admin.srv_state_main_waiting') : t(stateKey[st]);
  };
}

/** The live load of a server: only a connected one has figures. */
export const live = (s: EngineServer) => (s.connected ? s.host : null);

/** The status dot (bare) of a row; its word is the hover text and the accessible name. */
export function ServerDot({ s }: { s: EngineServer }) {
  const word = useStateWord();
  const st = serverState(s);
  return <StatusDot bare tone={stateTone[st]} pulse={st === 'up'} label={word(s)} />;
}

/**
 * Name, then the second line (XUI's "name with its host below"): the role – or, when the server is not connected, the
 * state's word (its figures are "–", so the row says why) – and the host when it is not the address the IP column shows.
 * `attention`: an amber mark after the name when the server needs a look, its reasons on hover and for screen readers.
 */
export function ServerName({ s, dot = true, attention }: { s: EngineServer; dot?: boolean; attention?: boolean }) {
  const { t } = useI18n();
  const word = useStateWord();
  const host = serverHost(s);
  const shownIP = mainIP(s.ips).ip?.ip;
  // the load and version reasons, then the server's errors (#183); an update issue says more than "older agent"
  const errs = attention ? markIssues(s) : [];
  const why = (attention ? attentionOf(s) : []).filter((a) => a !== 'behind' || !errs.some((i) => i.kind.startsWith('update_')));
  const words = [...why.map((a) => t(`admin.srv2_why_${a}`)), ...errs.map((i) => t(`admin.srv_iss_${i.kind}`, i.args))];
  const whyText = words.length ? t('admin.srv2_attention', { list: words.join(', ') }) : '';
  const crit = errs.some((i) => i.level === 'critical');
  const st = serverState(s);
  const prefers = preferList(s);
  const prefersText = (list: string) => t(s.prefer_mode === 'only' ? 'admin.srv_pref_list_only' : 'admin.srv_pref_list_prefer', { list });
  return (
    <div className="flex min-w-0 items-center gap-3">
      {dot && <ServerDot s={s} />}
      <div className="min-w-0">
        <p className="flex min-w-0 items-center gap-1.5"><span className="truncate font-medium text-text">{s.name}</span>
          {words.length > 0 && <span role="img" aria-label={whyText} title={whyText} className="shrink-0"><TriangleAlert aria-hidden className={cn('size-3.5', crit ? 'text-danger' : 'text-warning')} /></span>}</p>
        <p className="truncate text-xs text-muted">{s.connected ? (s.role === 'main' ? t('admin.srv_main_sub') : s.role === 'proxy' ? t('admin.srv_role_proxy') : t('admin.srv_role_lb'))
          : <span className={st === 'away' ? 'font-medium text-danger' : 'text-text-2'}>{word(s)}</span>}
          {prefers && <> · <span title={prefersText(prefers.all)}>{prefersText(prefers.short)}</span></>}
          {host && host !== shownIP ? <> · <span className="tabular">{host}</span></> : null}</p>
      </div>
    </div>
  );
}

/** Viewers: the figure, a capacity bar against the server's maximum, "of 200" (or "no limit"). */
export function ViewersCell({ s, compact }: { s: EngineServer; compact?: boolean }) {
  const { t } = useI18n();
  if (!s.connected) return <MetricCell value="–" level="none" />;
  const p = pct(s.viewers, s.capacity);
  const lv = level(p);
  if (compact) return <MetricCell value={<>{s.viewers}{s.capacity > 0 && <span className="font-normal text-muted"> / {s.capacity}</span>}</>} level={lv} animateKey={s.viewers} />;
  return <MetricCell value={s.viewers.toLocaleString(formatLocale())} level={lv} animateKey={s.viewers}
    mark={s.capacity > 0 ? <CapacityBar value={s.viewers} max={s.capacity} label={t('admin.srv2_viewers_of', { n: s.capacity })} /> : undefined}
    sub={s.capacity > 0 ? t('admin.srv2_of', { n: s.capacity.toLocaleString(formatLocale()) }) : t('admin.srv2_no_limit')} />;
}

/** Network: ↑ sending / ↓ receiving, a capacity bar against the network card, the card's speed. */
export function NetworkCell({ s, compact, withSource }: { s: EngineServer; compact?: boolean; withSource?: boolean }) {
  const { t } = useI18n();
  const h = live(s);
  if (!s.connected || (!h && !s.out_bps)) return <MetricCell value="–" level="none" />;
  const up = sendingBps(s), down = h?.net_in_bps ?? null;
  const nic = nicSpeed(s); // #189: typed, else detected on a physical card
  const busy = nic.mbps > 0 ? cardBusyBps(s) : null; // the card's own interface, not every interface summed
  const p = busy == null ? null : pct(busy, nic.mbps * 1e6);
  const chip = <UpDownChip up={up} down={down} upLabel={t('admin.srv2_sending', { rate: fmtBps(up) })} downLabel={t('admin.srv2_receiving', { rate: down == null ? '–' : fmtBps(down) })} />;
  if (compact) return chip;
  const speed = linkSpeed(nic.mbps);
  const src = nic.mbps > 0 && nic.source ? t(nic.source === 'detected' ? 'admin.srv_nic_src_detected' : 'admin.srv_nic_src_manual') : '';
  const title = src ? `${p != null ? `${Math.round(p)}% · ` : ''}${t('admin.srv2_nic_use', { speed })} · ${src}` : '';
  return <MetricCell value={chip} level={level(p)}
    mark={nic.mbps > 0 ? <CapacityBar value={busy} max={nic.mbps * 1e6} label={t('admin.srv2_nic_use', { speed })} /> : undefined}
    sub={nic.mbps > 0 ? <span title={title}>{withSource && src ? t('admin.srv_nic_speed_src', { speed, src }) : <>{p != null && <>{Math.round(p)}% · </>}{speed}</>}</span> : t('admin.srv2_nic_unset')} />;
}

export function CpuRing({ s, size }: { s: EngineServer; size?: 'sm' | 'md' | 'lg' }) {
  const { t } = useI18n();
  const b = resourceBars(s);
  if (!b) return <span className="text-muted">–</span>; // not connected or no report: no empty ring
  return <RingGauge value={b?.cpu ?? null} size={size} label={t('admin.srv_col_cpu')} detail={s.host?.cores ? t('admin.srv_cores', { n: s.host.cores }) : undefined} />;
}

export function RamRing({ s, size }: { s: EngineServer; size?: 'sm' | 'md' | 'lg' }) {
  const { t } = useI18n();
  const b = resourceBars(s);
  const h = s.host;
  if (!b) return <span className="text-muted">–</span>;
  return <RingGauge value={b?.ram ?? null} size={size} label={t('admin.srv_col_ram')} detail={h && h.mem_total > 0 ? `${fmtBytes(h.mem_used)} / ${fmtBytes(h.mem_total)}` : undefined} />;
}

/** Ping: the control stream's round trip; "–" with the reason (offline, an older agent, none yet). */
export function PingCell({ s }: { s: EngineServer }) {
  const { t } = useI18n();
  if (!s.connected) return <MetricCell value="–" level="none" />;
  if (s.ping_ms == null) return <span title={t('admin.srv2_ping_none')} className="text-muted">–</span>;
  const lv = level(s.ping_ms, PING);
  return <span title={t('admin.srv2_ping_title')} className={cn('tabular inline-flex items-center gap-1.5', lv === 'ok' ? 'text-text-2' : 'font-semibold text-text')}>
    {lv !== 'ok' && <span aria-hidden className={cn('size-1.5 rounded-full', lv === 'crit' ? 'bg-viz-crit' : 'bg-viz-warn')} />}{fmtPing(s.ping_ms)}</span>;
}

/** The agent's version; an agent older than the panel gets a "Behind" badge. */
export function AgentCell({ s }: { s: EngineServer }) {
  const { t } = useI18n();
  if (!s.agent_version) return <span className="text-muted">–</span>;
  return (
    <span className="inline-flex min-w-0 items-center gap-1.5" title={`${t('admin.es_version')} ${s.agent_version}`}>
      <span className="truncate font-mono text-xs text-text-2">{s.agent_version}</span>
      {s.behind && s.connected && <span title={t('admin.srv2_behind_title')}><Badge tone="warning">{t('admin.srv2_behind')}</Badge></span>}
    </span>
  );
}

export function UptimeCell({ s }: { s: EngineServer }) {
  const h = live(s);
  return h && h.uptime_s > 0 ? <span className="tabular text-text-2">{fmtUptime(h.uptime_s)}</span> : <span className="text-muted">–</span>;
}

export type SparkKind = 'viewers' | 'sending';

/** The last hour (one point per minute from the server's load, #150): viewers or what it sent. */
export function HourSpark({ points, kind, now, width = 96 }: { points: LoadPoint[] | undefined; kind: SparkKind; now: number; width?: number }) {
  const { t } = useI18n();
  const values = lastMinutes(points, now, 60, (p) => (kind === 'viewers' ? p.viewers : p.net_out));
  const known = values.filter((v): v is number => v != null);
  if (!known.length) return <span title={t('admin.srv2_spark_none')} className="text-muted">–</span>;
  const fmt = (v: number) => (kind === 'viewers' ? Math.round(v).toLocaleString(formatLocale()) : `${compactBps(v)}bit/s`);
  const nowV = [...values].reverse().find((v) => v != null) as number;
  const summary = t(kind === 'viewers' ? 'admin.srv2_spark_viewers' : 'admin.srv2_spark_sending', { now: fmt(nowV), peak: fmt(Math.max(...known)) });
  return <Sparkline values={values} summary={summary} format={fmt} width={width} tone={kind === 'viewers' ? 'viz-fill' : 'viz-up'}
    minutesAgo={(n) => (n === 0 ? t('admin.srv2_spark_now') : t('admin.srv2_spark_ago', { n }))} />;
}

/** "Live · updated 3 s ago" with a pause (WCAG 2.2.2: figures that move by themselves can be paused). */
export function LiveControl({ live: on, onToggle, at }: { live: boolean; onToggle: () => void; at: number }) {
  const { t } = useI18n();
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => { const i = setInterval(() => setNow(Date.now()), 1000); return () => clearInterval(i); }, []);
  const age = at ? Math.max(0, Math.round((now - at) / 1000)) : null;
  const stale = on && at > 0 && now - at > STALE_MS;
  return (
    <div className="flex items-center gap-2 text-ui">
      <span className={cn('inline-flex items-center gap-1.5 whitespace-nowrap', stale ? 'font-medium text-warning' : 'text-muted')} aria-live="polite">
        <StatusDot bare tone={!on ? 'off' : stale ? 'warn' : 'ok'} pulse={on && !stale} label={on ? t('admin.srv2_live') : t('admin.srv2_paused')} />
        <span>{on ? t('admin.srv2_live') : t('admin.srv2_paused')}</span>
        {age != null && <span className="tabular hidden sm:inline">· {stale ? t('admin.srv2_stale', { n: age }) : t('admin.srv2_updated', { n: age })}</span>}
      </span>
      <button type="button" onClick={onToggle} aria-pressed={!on} aria-label={on ? t('admin.srv2_pause') : t('admin.srv2_resume')} title={on ? t('admin.srv2_pause') : t('admin.srv2_resume')}
        className="flex size-9 items-center justify-center rounded-md border border-border-strong text-text-2 hover:bg-surface-2 hover:text-text">
        {on ? <Pause className="size-4" /> : <Play className="size-4" />}
      </button>
    </div>
  );
}

function Tile({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex h-full min-w-0 flex-col gap-2 rounded-md border border-border bg-surface-2 px-4 py-3">
      <p className="text-xs font-medium text-muted">{label}</p>
      <div className="min-w-0 [&>*]:w-full">{children}</div>
    </div>
  );
}

/**
 * The server page's vitals (#156): six tiles of one height in the list's language – viewers of their maximum, network
 * up/down against the card, CPU and RAM rings, ping, agent – so the page and the list read the same.
 */
export function ServerVitalsRow({ s }: { s: EngineServer }) {
  const { t } = useI18n();
  const b = resourceBars(s);
  const h = s.host;
  return (
    <div className="grid grid-cols-2 items-stretch gap-4 sm:grid-cols-3 xl:grid-cols-6">
      <Tile label={t('admin.es_viewers')}><ViewersCell s={s} /></Tile>
      <Tile label={t('admin.srv2_col_network')}><NetworkCell s={s} withSource /></Tile>
      <Tile label={t('admin.srv_col_cpu')}>
        <MetricCell value={<CpuRing s={s} />} sub={b && h?.cores ? t('admin.srv_cores', { n: h.cores }) : undefined} />
      </Tile>
      <Tile label={t('admin.srv_col_ram')}>
        <MetricCell value={<RamRing s={s} />} sub={b && h && h.mem_total > 0 ? `${fmtBytes(h.mem_used)} / ${fmtBytes(h.mem_total)}` : undefined} />
      </Tile>
      <Tile label={t('admin.srv2_col_ping')}><MetricCell value={<PingCell s={s} />} sub={!s.connected ? undefined : s.ping_ms != null ? t('admin.srv2_ping_sub') : t('admin.srv2_ping_needs')} /></Tile>
      <Tile label={t('admin.srv2_col_agent')}><MetricCell value={<AgentCell s={s} />} sub={live(s)?.uptime_s ? t('admin.srv2_up_for', { d: fmtUptime(live(s)!.uptime_s) }) : undefined} /></Tile>
    </div>
  );
}
