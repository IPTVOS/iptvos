import { useQuery } from '@tanstack/react-query';
import { Link, useNavigate } from 'react-router';
import { Activity, ArrowDownUp, ChevronRight, CircleAlert, HardDrive, ShieldCheck, TriangleAlert, Tv } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useHealth, useStats } from '../lib/queries';
import { currentProblems, dashTableServers, fmtBps, serversTile, type DashServer, type EngineDashboard, type EngineProblem, type EngineStates } from '../lib/engineStatus';
import { useRunStates } from './ChannelMode';
import { Badge, Card, CardHeader, DataTable, StatCard, cn, type Column, type Tone } from '../components/ui';

// The stream servers' dashboard (#73, K-223): a few numbers from the servers'
// reports and the problems with a link to the page that fixes each.

/** The stream servers' dashboard; undefined while the engine is off on this panel (404) or not loaded. */
export function useEngineDashboard(enabled = true) {
  return useQuery({ queryKey: ['engine-dashboard'], queryFn: () => api<EngineDashboard>('GET', '/api/admin/engine/dashboard'),
    refetchInterval: 5_000, retry: false, enabled });
}

/** The channels' 2.0 states by stream id (only those that are not idle). */
export function useEngineStates(enabled = true) {
  return useQuery({ queryKey: ['engine-states'], queryFn: () => api<EngineStates>('GET', '/api/admin/engine/states'),
    refetchInterval: 5_000, retry: false, enabled });
}

const stateTone: Record<DashServer['state'], Tone> = { up: 'success', away: 'danger', draining: 'warning', pending: 'info', cancelled: 'neutral' };
const stateKey: Record<DashServer['state'], string> = {
  up: 'admin.es_state_connected', away: 'admin.es_state_away', draining: 'admin.es_state_draining',
  pending: 'admin.es_state_pending', cancelled: 'admin.es_state_cancelled',
};

export function ServerStateBadge({ s }: { s: DashServer }) {
  const { t } = useI18n();
  return <Badge tone={stateTone[s.state]} dot={s.state === 'up' || s.state === 'away'}>{t(stateKey[s.state])}</Badge>;
}

export function DiskCell({ s }: { s: DashServer }) {
  if (!s.disk || s.disk_pct == null) return <span className="text-muted">–</span>;
  const pct = `${Math.round(s.disk_pct)} %`;
  return s.disk === 'ok' ? <span className="tabular-nums text-text-2">{pct}</span>
    : <Badge tone={s.disk === 'full' ? 'danger' : 'warning'}>{pct}</Badge>;
}

/** What is wrong now (lib/engineStatus currentProblems); known: every part answered, so an empty list means all is fine. */
export function useProblems(enabled = true): { problems: EngineProblem[]; known: boolean } {
  const dash = useEngineDashboard(enabled);
  const health = useHealth(enabled).data;
  const stats = useStats(enabled).data;
  const runs = Object.values(useRunStates(enabled).data?.states ?? {});
  const problems = currentProblems(dash.data, health, stats?.channels);
  // the servers' dashboard does not know the Live channels a server cannot run: its agent is too old, or it has no room
  for (const [reason, key] of [['server_full', 'admin.rm_dash_server_full'], ['update_agent', 'admin.rm_dash_agent_old']] as const) {
    const n = runs.filter((r) => r.reason === reason).length;
    if (n > 0 && !problems.some((p) => p.key === `admin.dash_p_down_${reason}`)) problems.push({ level: 'warning', key, args: { n: String(n) }, link: '/channels?state=down' });
  }
  return { problems, known: !!health && !!stats && !dash.isLoading };
}

export function ProblemList({ problems }: { problems: EngineProblem[] }) {
  const { t } = useI18n();
  const critical = problems.some((p) => p.level === 'critical');
  return (
    <div className={cn('rounded-lg border px-4 py-3', critical ? 'border-danger/30 bg-danger-soft' : 'border-warning/30 bg-warning-soft')}>
      <p className="mb-2 flex items-center gap-2 font-medium">
        {critical ? <CircleAlert className="size-5 text-danger" /> : <TriangleAlert className="size-5 text-warning" />}
        {t(problems.length === 1 ? 'admin.health_problems_one' : 'admin.health_problems', { n: problems.length })}
      </p>
      <ul className="space-y-1 text-[13px]">
        {problems.map((p, i) => (
          <li key={i} className="flex items-center gap-2">
            {p.level === 'critical' ? <CircleAlert className="size-3.5 shrink-0 text-danger" /> : <TriangleAlert className="size-3.5 shrink-0 text-warning" />}
            <span className="min-w-0 flex-1">{t(p.key, p.args)}</span>
            <Link to={p.link} className="shrink-0 text-xs font-medium text-primary hover:underline">{t('admin.health_open')}</Link>
          </li>
        ))}
      </ul>
    </div>
  );
}

/** Problems (or "everything is working"), five numbers and the servers. */
export function EngineHealth({ d }: { d: EngineDashboard }) {
  const { t } = useI18n();
  const nav = useNavigate();
  const { problems, known } = useProblems();
  const tile = serversTile(d);
  const rows = dashTableServers(d.servers);
  const c = d.channels;
  const cols: Column<DashServer>[] = [
    { key: 'name', header: t('admin.name'), cell: (s) => <span className="font-medium text-text">{s.name}</span> },
    { key: 'state', header: t('admin.es_state'), cell: (s) => <span className="flex items-center gap-1.5"><ServerStateBadge s={s} />
      {s.behind && <Badge tone="warning">{t('admin.dash_behind')}</Badge>}</span> },
    { key: 'viewers', header: t('admin.es_viewers'), align: 'right', cell: (s) => <span className="tabular-nums">{s.state === 'up' || s.state === 'draining' ? s.viewers : '–'}</span> },
    { key: 'in', header: t('admin.dash_in'), align: 'right', hideBelow: 'md', cell: (s) => <span className="tabular-nums text-text-2">{fmtBps(s.in_bps)}</span> },
    { key: 'out', header: t('admin.dash_out'), align: 'right', hideBelow: 'sm', cell: (s) => <span className="tabular-nums text-text-2">{fmtBps(s.out_bps)}</span> },
    { key: 'disk', header: t('admin.dash_disk'), align: 'right', hideBelow: 'md', cell: (s) => <DiskCell s={s} /> },
    { key: 'agent', header: t('admin.es_version'), hideBelow: 'lg', cell: (s) => <span className="tabular-nums text-text-2">{s.agent_version || '–'}</span> },
  ];
  return (
    <div className="mb-5 space-y-5">
      {problems.length > 0 ? <ProblemList problems={problems} /> : known && (
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-border bg-surface px-4 py-2.5 text-[13px]">
          <span className="relative flex size-2"><span className="absolute inline-flex size-full rounded-full bg-success opacity-60 motion-safe:animate-ping" /><span className="relative inline-flex size-2 rounded-full bg-success" /></span>
          <span className="font-medium text-text">{t('admin.dash_all_ok')}</span>
          <span className="text-muted">{t('admin.dash_all_ok_sub', { n: d.servers_up, c: c.running })}</span>
        </div>
      )}
      <div className="grid grid-cols-2 gap-5 sm:grid-cols-3 lg:grid-cols-5">
        <StatCard label={t('admin.nav_servers')} icon={<HardDrive />} accent={tile.away > 0 ? 'red' : 'blue'} to="/servers"
          value={tile.value} sub={tile.sub.map(([k, a]) => t(k, a)).join(' · ')} />
        <StatCard label={t('admin.dash_channels')} icon={<Tv />} accent={c.down > 0 ? 'red' : 'teal'} to="/channels"
          value={c.running} sub={t('admin.dash_channels_sub', { starting: c.starting, down: c.down })} />
        <StatCard label={t('admin.dash_viewers')} icon={<Activity />} accent="blue" value={d.viewers} sub={t('admin.dash_viewers_sub')} />
        <StatCard label={t('admin.dash_traffic')} icon={<ArrowDownUp />} accent="violet"
          value={d.rates_known ? fmtBps(d.out_bps) : '–'} sub={d.rates_known ? t('admin.dash_traffic_in', { v: fmtBps(d.in_bps) }) : t('admin.dash_traffic_old')} />
        <StatCard label={t('admin.dash_cert')} icon={<ShieldCheck />} to="/settings#streaming"
          accent={d.cert_days_left == null ? 'blue' : d.cert_days_left < 21 ? 'red' : d.cert_days_left < 30 ? 'orange' : 'green'}
          value={d.cert_days_left == null ? '–' : t('admin.dash_days', { n: d.cert_days_left })}
          sub={d.cert_days_left == null ? t('admin.dash_cert_off') : t('admin.dash_cert_sub')} />
      </div>
      {(rows.length > 0 || tile.waiting > 0) && <Card>
        <CardHeader icon={<HardDrive />} title={t('admin.nav_servers')} description={t('admin.dash_servers_desc')} />
        {rows.length > 0 && <DataTable rows={rows} columns={cols} rowKey={(s) => s.id} pageSize={0}
          onRowClick={(s) => nav(`/servers/${s.id}`)} rowHref={(s) => `/servers/${s.id}`} />}
        {tile.waiting > 0 && (
          <Link to="/servers" className={cn('flex items-center gap-2 px-5 py-3 text-[13px] text-text-2 hover:text-primary', rows.length > 0 && 'border-t border-border')}>
            <span className="min-w-0 flex-1">{t(tile.waiting === 1 ? 'admin.dash_waiting_one' : 'admin.dash_waiting', { n: tile.waiting })}</span>
            <ChevronRight className="size-4 shrink-0" />
          </Link>
        )}
      </Card>}
    </div>
  );
}
