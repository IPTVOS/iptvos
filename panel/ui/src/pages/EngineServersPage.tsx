import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArrowDownToLine, ArrowUpToLine, ChevronDown, ChevronUp, Download, KeyRound, MoreHorizontal, Pencil, Plus, RotateCw, Rows3, Rows4, SearchX, ServerCog, Settings2, Trash2,
} from 'lucide-react';
import { Link, useNavigate } from 'react-router';
import { api, ApiError } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { fmtRelative, formatLocale } from '../lib/format';
import { fmtBps } from '../lib/engineStatus';
import { useListParams } from '../lib/listState';
import { USAGE, linkSpeed } from '../lib/viz';
import {
  moveId, resourceBars, serverFilter, serverMatches, serverTotals, type LoadPoint, type ServerFilter,
} from '../lib/serverPage';
import { useProblems } from './EngineDashboard';
import { ENGINE_KEY, useEngineOverview, type EngineServer } from './EngineSettings';
import { LbInstallModal } from './LbInstallModal';
import { IPCell, RESTART_PROTOCOL } from './ServerParts';
import {
  AgentCell, CpuRing, HourSpark, LiveControl, NetworkCell, PingCell, RamRing, ServerName, UptimeCell, ViewersCell, live as liveLoad, type SparkKind,
} from './ServerVitals';
import {
  Alert, Button, Card, CopyField, DataTable, EmptyState, Menu, Modal, PageHeader, SearchInput, Segmented, Select, StatCard, Toolbar,
  actionsColumn, useConfirmAction, useNarrow, useToast, useToastError, type Column, type MenuItem,
} from '../components/ui';

// Servers (#65, K-223; simple list #143, K-227; addresses and resources #145, K-228; the 2.0 design language's pilot
// #156, docs/design.md): the panel's own server ("Main", its agent enrolls by itself) and the load balancers in the
// operator's order (drag a row, or its menu's Move). A summary of four tiles, then the table: status and name with its
// host and role, address with its country, viewers of their maximum, network up/down against the card's speed, CPU and
// RAM rings, ping (the control stream's round trip), the agent's version, channels, uptime and the last hour as a
// sparkline. Live every 5 s without moving the rows (fixed column widths, tabular figures, no re-sort), with a pause;
// comfortable or compact rows; search, status filter and pages of 10, 25 or 50. On a phone every server is a card.
// A row opens the server's page. The stream servers' shared settings are in Settings › Streaming.

interface Enrollment { code: string; command: string; expires_at: string }

export function EnrollModal({ e, onClose }: { e: Enrollment; onClose: () => void }) {
  const { t, lang } = useI18n();
  return (
    <Modal open onClose={onClose} title={t('admin.es_enroll_title')} description={t('admin.es_enroll_desc')}
      footer={<Button variant="primary" onClick={onClose}>{t('admin.close')}</Button>}>
      <div className="space-y-4">
        <CopyField label={t('admin.es_enroll_command')} value={e.command} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />
        <Alert tone="info">{t('admin.es_enroll_once', { when: fmtRelative(e.expires_at, lang) })}</Alert>
      </div>
    </Modal>
  );
}

/** The menu of a server (a list row, the server page's More): update, restart, the install command, remove. */
export function useServerActions(onRemoved?: () => void) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const confirmAction = useConfirmAction();
  const toast = useToast();
  const toastError = useToastError();
  const [install, setInstall] = useState<EngineServer | 'new' | null>(null);
  const [enroll, setEnroll] = useState<Enrollment | null>(null);
  const reload = () => qc.invalidateQueries({ queryKey: ENGINE_KEY });
  const newCode = async (s: EngineServer) => {
    try { setEnroll(await api<Enrollment>('POST', `/api/admin/engine/servers/${s.id}/code`)); }
    catch (e) { toastError(e); }
  };
  const restart = (s: EngineServer) => void confirmAction({
    title: t('admin.srv_restart_title', { name: s.name }), description: t('admin.srv_restart_desc'), confirmLabel: t('admin.srv_restart'),
    action: async () => { await api('POST', `/api/admin/engine/servers/${s.id}/restart`); toast(t('admin.srv_restart_sent', { name: s.name })); },
  });
  const items = (s: EngineServer): MenuItem[] => {
    const out: MenuItem[] = [];
    if (s.role !== 'main' && s.status !== 'cancelled') {
      out.push(s.ssh_host
        ? { label: t('admin.srv_update_dots'), icon: <Download />, onSelect: () => setInstall(s) }
        : { label: t('admin.srv_command_dots'), icon: <KeyRound />, onSelect: () => void newCode(s) });
    }
    if (s.connected && s.protocol >= RESTART_PROTOCOL) out.push({ label: t('admin.srv_restart_dots'), icon: <RotateCw />, onSelect: () => restart(s) });
    if (s.role !== 'main') {
      // #188: the channels whose only server it is are named first: they would be left with "No server"
      out.push({ label: t('admin.srv_remove_dots'), icon: <Trash2 />, danger: true, onSelect: async () => {
        let sole: { id: number; name: string }[] = [];
        try { sole = (await api<{ channels: { id: number; name: string }[] }>('GET', `/api/admin/engine/servers/${s.id}/sole-channels`)).channels; }
        catch (e) { toastError(e); return; }
        const shown = sole.slice(0, 12).map((c) => c.name).join(', ') + (sole.length > 12 ? ` +${sole.length - 12}` : '');
        void confirmAction({
          title: t('admin.srv_remove_title', { name: s.name }), danger: true, confirmLabel: t('admin.srv_remove'),
          description: sole.length === 0 ? t('admin.srv_remove_desc') : <>{t('admin.srv_remove_desc')}<span className="mt-2 block font-medium text-danger">
            {t('admin.srv_remove_sole', { n: sole.length })}</span><span className="mt-1 block text-text-2">{shown}</span></>,
          action: async () => { await api('DELETE', `/api/admin/engine/servers/${s.id}`); await reload(); onRemoved?.(); } });
      } });
    }
    return out;
  };
  const dialogs = <>
    {install && <LbInstallModal server={install === 'new' ? undefined : install} onClose={() => setInstall(null)} />}
    {enroll && <EnrollModal e={enroll} onClose={() => setEnroll(null)} />}
  </>;
  return { items, dialogs, add: () => setInstall('new'), update: (s: EngineServer) => setInstall(s) };
}

const FILTERS = ['online', 'attention', 'offline'] as const;
const PAGE_SIZES = [10, 25, 50] as const;
const DENSITY_KEY = 'iptvos.servers.density';
const SPARK_KEY = 'iptvos.servers.spark';
const LOAD_KEY = ['engine-load-60'];

/** A per-viewer choice kept in this browser (never needed: the page works without it). */
function useStored<T extends string>(key: string, initial: T, valid: readonly T[]): [T, (v: T) => void] {
  const [v, setV] = useState<T>(() => {
    try { const x = localStorage.getItem(key) as T | null; return x && valid.includes(x) ? x : initial; } catch { return initial; }
  });
  const set = (x: T) => { setV(x); try { localStorage.setItem(key, x); } catch { /* private window */ } };
  return [v, set];
}

/** Every server's last hour, one point per minute (#150's load store): the sparklines. */
function useLastHour(enabled: boolean) {
  return useQuery({ queryKey: LOAD_KEY, queryFn: () => api<{ minutes: number; servers: Record<string, LoadPoint[]> }>('GET', '/api/admin/engine/load?minutes=60'),
    refetchInterval: enabled ? 60_000 : false, retry: false, staleTime: 30_000 });
}

/** The order, saved at once; the list moves first and goes back if the save fails. */
function useServerOrder() {
  const qc = useQueryClient();
  const toastError = useToastError();
  return async (ids: number[]) => {
    const prev = qc.getQueryData<{ servers: EngineServer[] }>(ENGINE_KEY);
    if (prev) {
      const by = new Map(prev.servers.map((s) => [s.id, s]));
      qc.setQueryData(ENGINE_KEY, { ...prev, servers: ids.map((id) => by.get(id)).filter(Boolean) });
    }
    try { await api('PUT', '/api/admin/engine/servers/order', { ids }); }
    catch (e) { if (prev) qc.setQueryData(ENGINE_KEY, prev); toastError(e); }
    await qc.invalidateQueries({ queryKey: ENGINE_KEY });
  };
}

/** The summary above the table: four tiles of one height (online, viewers, sending against capacity, attention). */
function Summary({ list }: { list: EngineServer[] | undefined }) {
  const { t } = useI18n();
  const x = serverTotals(list ?? []);
  // a server problem of the dashboard that no row of the list shows: never "all servers fine"
  const { problems, known } = useProblems();
  const other = problems.filter((p) => p.link.startsWith('/servers')).length;
  const loading = !list;
  return (
    <div className="grid grid-cols-2 items-stretch gap-4 lg:grid-cols-4">
      <StatCard wrap loading={loading} label={t('admin.srv2_sum_online')} value={<>{x.online}<span className="text-muted"> / {x.total}</span></>}
        sub={x.total > x.online ? t('admin.srv2_sum_offline', { n: x.total - x.online }) : t('admin.srv2_sum_all_online')} />
      <StatCard wrap loading={loading} label={t('admin.es_viewers')} value={x.viewers.toLocaleString(formatLocale())} sub={t('admin.srv2_sum_viewers_sub')} />
      <StatCard wrap loading={loading} label={t('admin.srv2_sum_sending')} value={fmtBps(x.sending)}
        sub={x.capacity > 0 ? t('admin.srv2_sum_capacity', { pct: Math.round((100 * x.sending) / x.capacity), cap: linkSpeed(x.capacity / 1e6) }) : t('admin.srv2_sum_no_capacity')} />
      <StatCard wrap loading={loading} label={t('admin.srv2_sum_attention')} value={x.attention}
        sub={x.attention ? t('admin.srv2_sum_attention_sub', { pct: USAGE.warn })
          : other ? <Link to="/" className="text-primary hover:underline">{t('admin.srv2_sum_attention_dash', { n: other })}</Link> : known ? t('admin.srv2_sum_attention_none') : undefined} />
    </div>
  );
}

/** A server as a card on a phone: name and state, then six labelled figures and the last hour; a server that is not connected says its state under its name. */
function ServerCard({ s, points, now, kind, menu, onOpen }: { s: EngineServer; points?: LoadPoint[]; now: number; kind: SparkKind; menu: ReactNode; onOpen?: () => void }) {
  const { t } = useI18n();
  const cell = (label: string, body: ReactNode) => <div className="min-w-0"><p className="mb-1 text-xs text-muted">{label}</p>{body}</div>;
  return (
    <li className="px-5 py-4" data-row="">
      <div className="flex items-start gap-3">
        {onOpen ? <button type="button" onClick={onOpen} className="min-w-0 flex-1 text-left"><ServerName s={s} /></button>
          : <div className="min-w-0 flex-1"><ServerName s={s} /></div>}
        <div className="shrink-0" onClick={(e) => e.stopPropagation()}>{menu}</div>
      </div>
      {s.connected && <>
        <div className="mt-3 grid grid-cols-2 gap-x-4 gap-y-3 text-sm">
          {cell(t('admin.es_viewers'), <ViewersCell s={s} />)}
          {cell(t('admin.srv2_col_network'), <NetworkCell s={s} />)}
          {cell(t('admin.srv_col_cpu'), <CpuRing s={s} />)}
          {cell(t('admin.srv_col_ram'), <RamRing s={s} />)}
          {cell(t('admin.srv2_col_ping'), <PingCell s={s} />)}
          {cell(t('admin.srv2_col_agent'), <AgentCell s={s} />)}
        </div>
        <div className="mt-3 flex items-center justify-between gap-3"><span className="text-xs text-muted">{t(kind === 'viewers' ? 'admin.srv2_hour_viewers' : 'admin.srv2_hour_sending')}</span>
          <HourSpark points={points} kind={kind} now={now} width={200} /></div>
      </>}
    </li>
  );
}

export function EngineServersPage() {
  const { t } = useI18n();
  const { canWrite, admin } = useAuth();
  // the Viewer role sees how the servers do, without their addresses and pages
  const opens = admin?.role !== 'viewer';
  const nav = useNavigate();
  const narrow = useNarrow();
  const [live, setLive] = useState(true);
  const q = useEngineOverview(live ? 5_000 : false);
  const hour = useLastHour(live);
  const actions = useServerActions();
  const saveOrder = useServerOrder();
  const l = useListParams(FILTERS, { perPage: 10 });
  const [density, setDensity] = useStored<'comfortable' | 'compact'>(DENSITY_KEY, 'comfortable', ['comfortable', 'compact']);
  const [spark, setSpark] = useStored<SparkKind>(SPARK_KEY, 'viewers', ['viewers', 'sending']);
  const [shown, setShown] = useState(10); // phone: cards shown before "Show more"
  const compact = density === 'compact';
  const all = q.data?.servers;
  const now = hour.dataUpdatedAt || Date.now();
  const f = l.f as ServerFilter;
  const rows = useMemo(() => all?.filter((s) => serverFilter(s, f) && serverMatches(s, l.q)), [all, f, l.q]);
  const counts = useMemo(() => Object.fromEntries((['all', ...FILTERS] as ServerFilter[]).map((k) => [k, (all ?? []).filter((s) => serverFilter(s, k)).length])), [all]);
  const filterOptions: { value: ServerFilter; label: string; count: number }[] = [
    { value: 'all', label: t('admin.srv2_f_all'), count: counts.all },
    { value: 'online', label: t('admin.srv2_f_online'), count: counts.online },
    { value: 'attention', label: t('admin.srv2_f_attention'), count: counts.attention },
    { value: 'offline', label: t('admin.srv2_f_offline'), count: counts.offline },
  ];
  const order = (all ?? []).map((s) => s.id);
  const move = (s: EngineServer, where: 'top' | 'up' | 'down' | 'bottom') => void saveOrder(moveId(order, s.id, where));
  const reorderable = canWrite && !l.q && f === 'all' && !l.sort;
  useEffect(() => setShown(10), [f, l.q]);

  const menu = (s: EngineServer): MenuItem[] => {
    const i = order.indexOf(s.id);
    const moves: MenuItem[] = reorderable ? [
      ...(i > 0 ? [{ label: t('admin.srv2_move_top'), icon: <ArrowUpToLine />, onSelect: () => move(s, 'top') }, { label: t('admin.srv2_move_up'), icon: <ChevronUp />, onSelect: () => move(s, 'up') }] : []),
      ...(i < order.length - 1 ? [{ label: t('admin.srv2_move_down'), icon: <ChevronDown />, onSelect: () => move(s, 'down') }, { label: t('admin.srv2_move_bottom'), icon: <ArrowDownToLine />, onSelect: () => move(s, 'bottom') }] : []),
    ] : [];
    return [{ label: t('admin.srv_open_dots'), icon: <Pencil />, onSelect: () => nav(`/servers/${s.id}?tab=settings`) }, ...moves, ...actions.items(s)];
  };
  const rowMenu = (s: EngineServer) => canWrite ? (
    <Menu label={t('admin.es_actions')} trigger={(p) => <Button size="icon-sm" variant="ghost" icon={<MoreHorizontal />} aria-label={t('admin.es_actions')} {...p} />} items={menu(s)} />) : null;
  const points = (s: EngineServer) => hour.data?.servers?.[String(s.id)];

  const cols = useMemo<Column<EngineServer>[]>(() => [
    { key: 'name', header: t('admin.srv2_col_server'), width: 'w-48', sortValue: (s) => s.name.toLowerCase(), cell: (s) => <ServerName s={s} attention /> },
    ...(!opens ? [] : [{ key: 'address', header: t('admin.srv_col_ip'), width: 'w-40', hideBelow: 'md', sortValue: (s) => s.ips?.[0]?.ip ?? '', cell: (s) => <IPCell s={s} /> } satisfies Column<EngineServer>]),
    { key: 'viewers', header: t('admin.es_viewers'), width: 'w-24', sortValue: (s) => (s.connected ? s.viewers : -1), cell: (s) => <ViewersCell s={s} compact={compact} /> },
    { key: 'network', header: t('admin.srv2_col_network'), width: 'w-40', hideBelow: 'sm', sortValue: (s) => (liveLoad(s)?.net_out_bps ?? s.out_bps ?? -1), cell: (s) => <NetworkCell s={s} compact={compact} /> },
    { key: 'cpu', header: t('admin.srv_col_cpu'), width: 'w-24', hideBelow: 'md', sortValue: (s) => resourceBars(s)?.cpu ?? -1, cell: (s) => <CpuRing s={s} /> },
    { key: 'ram', header: t('admin.srv_col_ram'), width: 'w-24', hideBelow: 'md', sortValue: (s) => resourceBars(s)?.ram ?? -1, cell: (s) => <RamRing s={s} /> },
    { key: 'ping', header: t('admin.srv2_col_ping'), width: 'w-20', hideBelow: 'lg', align: 'right', sortValue: (s) => (s.connected ? s.ping_ms ?? 1e9 : 2e9), cell: (s) => <PingCell s={s} /> },
    { key: 'agent', header: t('admin.srv2_col_agent'), width: 'w-36', hideBelow: '2xl', sortValue: (s) => s.agent_version, cell: (s) => <AgentCell s={s} /> },
    { key: 'channels', header: t('admin.srv_col_channels'), width: 'w-24', hideBelow: '2xl', align: 'right', sortValue: (s) => (s.connected ? s.channels_running : -1),
      cell: (s) => <span className="tabular text-text-2">{s.connected ? s.channels_running : '–'}</span> },
    { key: 'uptime', header: t('admin.srv_col_uptime'), width: 'w-24', hideBelow: '2xl', align: 'right', sortValue: (s) => liveLoad(s)?.uptime_s ?? -1, cell: (s) => <UptimeCell s={s} /> },
    { key: 'hour', width: 'w-32', hideBelow: 'xl', title: t('admin.srv2_col_hour'),
      header: <select aria-label={t('admin.srv2_col_hour')} value={spark} onChange={(e) => setSpark(e.target.value as SparkKind)}
        className="-ml-1 rounded bg-transparent py-0.5 pr-1 text-xs font-medium text-muted hover:text-text">
        <option value="viewers">{t('admin.srv2_hour_viewers')}</option><option value="sending">{t('admin.srv2_hour_sending')}</option></select>,
      cell: (s) => (s.connected ? <HourSpark points={points(s)} kind={spark} now={now} /> : <span className="text-muted">–</span>) },
    ...(!opens ? [] : [actionsColumn<EngineServer>(t('admin.es_actions'), (s) => (
      <div className="flex items-center justify-end gap-1">
        <Button size="icon-sm" variant="ghost" icon={<Settings2 />} aria-label={t('admin.srv_open_dots')} title={t('admin.srv_open_dots')}
          className="opacity-0 group-hover:opacity-100 focus-visible:opacity-100 max-lg:hidden" onClick={() => nav(`/servers/${s.id}?tab=settings`)} />
        {rowMenu(s)}
      </div>), 'w-20')]),
  ], [opens, t, compact, spark, now, hour.data, canWrite, reorderable, order.join(',')]);

  const add = canWrite ? <Button variant="primary" icon={<Plus />} onClick={actions.add}>{t('admin.srv_add_lb')}</Button> : undefined;
  const empty = all && all.length > 0
    ? <EmptyState icon={<SearchX />} title={t('admin.srv2_no_match')} description={t('admin.srv2_no_match_desc')}
        action={<Button onClick={l.clear}>{t('admin.srv2_clear')}</Button>} />
    : <EmptyState icon={<ServerCog />} title={t('admin.es_empty')} description={t('admin.srv_empty_desc')}
        action={canWrite ? <Button icon={<Plus />} onClick={actions.add}>{t('admin.srv_add_lb')}</Button> : undefined} />;
  return (
    <div className="space-y-5">
      <PageHeader title={t('admin.nav_servers')} description={t('admin.srv_desc')} beta actions={add} />
      {q.error && (!q.off || (q.error instanceof ApiError && q.error.code === 'error.engine_no_link_host')) && <Alert tone="danger">{(q.error as Error).message}</Alert>}
      <Summary list={all} />
      <Card>
        <Toolbar>
          <SearchInput value={l.q} onChange={l.setQ} placeholder={t('admin.srv2_search')} className="sm:w-72" />
          {narrow ? (
            <Select aria-label={t('admin.col_status')} value={f} onChange={(e) => l.setF(e.target.value as ServerFilter)} className="min-w-0 flex-1">
              {filterOptions.map((o) => <option key={o.value} value={o.value}>{o.label} ({o.count})</option>)}
            </Select>
          ) : <Segmented<ServerFilter> value={f} onChange={(v) => l.setF(v)} options={filterOptions} />}
          <div className="flex-1" />
          {!narrow && <Segmented<'comfortable' | 'compact'> value={density} onChange={setDensity} options={[
            { value: 'comfortable', label: <span title={t('admin.srv2_comfortable')} className="flex items-center"><Rows3 aria-hidden className="size-4" /><span className="sr-only">{t('admin.srv2_comfortable')}</span></span> },
            { value: 'compact', label: <span title={t('admin.srv2_compact')} className="flex items-center"><Rows4 aria-hidden className="size-4" /><span className="sr-only">{t('admin.srv2_compact')}</span></span> }]} />}
          <LiveControl live={live} onToggle={() => setLive((v) => !v)} at={q.dataUpdatedAt} />
        </Toolbar>
        {narrow ? (
          <>
            {rows && rows.length > 0 ? (
              <ul className="divide-y divide-border">
                {rows.slice(0, shown).map((s) => <ServerCard key={s.id} s={s} points={points(s)} now={now} kind={spark} menu={rowMenu(s)} onOpen={opens ? () => nav(`/servers/${s.id}`) : undefined} />)}
              </ul>
            ) : !q.isLoading && empty}
            {rows && rows.length > shown && (
              <div className="border-t border-border px-5 py-3 text-center">
                <Button onClick={() => setShown((n) => n + 10)}>{t('admin.srv2_show_more', { n: Math.min(10, rows.length - shown) })}</Button>
              </div>
            )}
          </>
        ) : (
          <DataTable rows={rows} loading={q.isLoading} columns={cols} rowKey={(s) => s.id} dense={compact} stickyHeader
            onRowClick={opens ? (s) => nav(`/servers/${s.id}`) : undefined} rowHref={opens ? (s) => `/servers/${s.id}` : undefined}
            sort={l.sort} onSortChange={l.setSort}
            reorder={canWrite ? (keys) => void saveOrder(keys.map(Number)) : undefined}
            reorderPaused={canWrite && (l.q || f !== 'all') ? t('admin.srv2_order_paused') : undefined} fixed
            pageSize={l.perPage} pageSizes={PAGE_SIZES} onPageSize={l.setPerPage} cellPadding="tight"
            empty={empty} />
        )}
      </Card>
      {actions.dialogs}
    </div>
  );
}
