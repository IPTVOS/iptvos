import { useEffect, useMemo, useRef, useState, type DragEvent, type RefObject } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowDown, ArrowUp, ArrowUpToLine, ChevronDown, ChevronRight, CornerDownRight, GripVertical, IndentDecrease, IndentIncrease, Network } from 'lucide-react';
import { api, ApiError } from '../lib/api';
import { useI18n } from '../lib/i18n';
import {
  addServer, canNest, flattenTree, indentServer, lineMoves, moveServer, normaliseTree, outdentServer, planRows, removeServer, stepServer,
  type DropPlace, type SourceMode, type TreeNode, type TreeRow,
} from '../lib/serverTree';
import { Alert, Badge, Card, CardBody, CardHeader, Checkbox, Field, Menu, Segmented, Select, cn, type MenuItem } from '../components/ui';

// A channel's servers (#52, K-219/K-220; simple list #143, K-227; tree #146,
// K-228): the servers that carry the channel as a tree, as an IPTV operator
// knows it: the source server pulls from the provider, every server below
// pulls from the one it hangs under (src/lib/serverTree.ts maps the tree onto
// the engine's ordered list with parent pins). One source server or several.
// None ticked: the default servers of Settings › Streaming, else every load
// balancer (#188). Under it the plan in force: who reads the source and who
// pulls from whom now. Viewer distribution and the timeshift and thumbnail
// servers sit in a folded "Advanced" part.

export interface EngineServer { id: number; name: string; status: 'pending' | 'active' | 'cancelled'; connected: boolean; enrolled?: boolean; role?: 'main' | 'lb' | 'proxy' }
interface Overview { servers: EngineServer[] }
interface Row { id: number; is_source: boolean; parent: number }
interface Config {
  source_mode: 'single' | 'multi'; distribution: '' | 'weighted' | 'strict_rr';
  servers: Row[]; timeshift_server: number; thumbnail_server: number;
}
export interface ChannelPlan {
  channel: number; source_mode: 'single' | 'multi'; source: number; source_by: string; token: number;
  parents: Record<string, number>; levels: Record<string, number>; detached: number[];
  roles: { timeshift: number; thumbnail: number }; provider_conns: number; source_nic_high: boolean;
  fallback?: number[] | null; // #188: servers cut off from the tree that read the source themselves
}

/** The plan in force (#188): each server of the channel now, under the one it pulls from. */
function PlanChart({ plan, name, encoder }: { plan: ChannelPlan; name: (id: number) => string; encoder?: boolean }) {
  const { t } = useI18n();
  const rows = planRows(plan);
  if (rows.length === 0) return null;
  return (
    <div className="rounded-lg border border-border p-4">
      <p className="text-[13px] font-semibold text-text">{t('admin.cs_now')}</p>
      <p className="mt-1 text-xs text-muted">{t('admin.cs_now_desc')}</p>
      <ul className="mt-3 space-y-1.5 text-[13px]" aria-label={t('admin.cs_now')}>
        {rows.map((r) => (
          <li key={r.id} className="flex min-w-0 items-center gap-2" style={{ paddingLeft: `${(r.depth - 1) * 1.25}rem` }}>
            {r.depth > 1 && <CornerDownRight aria-hidden className="size-3.5 shrink-0 text-muted" />}
            <span className="truncate font-medium text-text">{name(r.id)}</span>
            {r.role === 'source' && <Badge tone="neutral">{encoder ? t('admin.srv_ch_role_encoder') : t('admin.srv_ch_role_source')}</Badge>}
            {r.role === 'relay' && <span className="truncate text-text-2">{t('admin.srv_ch_role_relay', { name: name(r.parent) })}</span>}
            {r.role === 'fallback' && <Badge tone="warning">{t('admin.srv_ch_role_fallback')}</Badge>}
            {plan.roles.timeshift === r.id && <Badge tone="info">{t('admin.srv_ch_records')}</Badge>}
          </li>
        ))}
      </ul>
    </div>
  );
}

const OVERVIEW = ['engine-servers'];

/** The engine's servers (not cancelled); null when the 2.0 engine is off on this panel. */
export function useEngineServers() {
  const q = useQuery({ queryKey: OVERVIEW, queryFn: () => api<Overview>('GET', '/api/admin/engine'), refetchInterval: 10_000, retry: false });
  const off = q.error instanceof ApiError && q.error.status === 404;
  const data = q.data;
  // a proxy server carries no channels (#191)
  return useMemo(() => (off ? null : data?.servers.filter((s) => s.status !== 'cancelled' && s.role !== 'proxy') ?? []), [off, data]);
}

/** Per channel the servers its list names, in its order (Mass edit's Server filter); null without the 2.0 engine or before it is read. */
export function useEngineLists(): Map<number, number[]> | null {
  const servers = useEngineServers();
  const on = !!servers && servers.length > 0;
  const q = useQuery({
    queryKey: ['engine-plans'], enabled: on, refetchInterval: 10_000, retry: false,
    queryFn: () => api<{ plans: Record<string, ChannelPlan>; lists?: Record<string, number[]> }>('GET', '/api/admin/engine/channels'),
  });
  return useMemo(() => (on && q.data ? new Map(Object.entries(q.data.lists ?? {}).map(([id, list]) => [Number(id), list])) : null), [on, q.data]);
}

/** Per channel the name of the server that holds its source; null without the 2.0 engine. */
export function useEngineSources(): Map<number, string> | null {
  const servers = useEngineServers();
  const on = !!servers && servers.length > 0;
  const q = useQuery({
    queryKey: ['engine-plans'], enabled: on, refetchInterval: 10_000, retry: false,
    queryFn: () => api<{ plans: Record<string, ChannelPlan>; lists?: Record<string, number[]> }>('GET', '/api/admin/engine/channels'),
  });
  return useMemo(() => {
    if (!on || !q.data) return null;
    const names = new Map(servers!.map((s) => [s.id, s.name]));
    const out = new Map<number, string>();
    for (const p of Object.values(q.data.plans)) if (p.source) out.set(p.channel, names.get(p.source) ?? `#${p.source}`);
    return out;
  }, [on, q.data, servers]);
}

const away = (s: EngineServer) => s.enrolled === false || !s.connected;

/** The servers of one channel (or of the channels Mass Edit changes) as a tree (#146, K-228): the ticked
 *  servers in their tree (src/lib/serverTree.ts), then the other servers, the ones offline or still waiting
 *  greyed in their own group. A server is dragged onto another to hang under it, or between two to move;
 *  every move is in the server's menu too (keyboard). kind "list": a flat order without a source (Mass Edit ›
 *  Add); "pick": a plain choice (Mass Edit › Remove). */
export function ServerTree({ servers, rows, mode, onChange, onMode, disabled, kind = 'tree' }: {
  servers: EngineServer[]; rows: TreeRow[]; mode: SourceMode; onChange: (rows: TreeRow[]) => void;
  /** the "One source server / Several source servers" switch; none: not shown */
  onMode?: (m: SourceMode) => void;
  disabled?: boolean; kind?: 'tree' | 'list' | 'pick';
}) {
  const { t } = useI18n();
  const [drag, setDrag] = useState<number | null>(null);
  const [over, setOver] = useState<{ id: number; place: DropPlace } | null>(null);
  const m: SourceMode = kind === 'tree' ? mode : 'multi'; // a flat list has no nesting
  const byId = new Map(servers.map((s) => [s.id, s]));
  const name = (id: number) => byId.get(id)?.name ?? `#${id}`;
  const nodes = flattenTree(rows, m).filter((n) => byId.has(n.id));
  const ticked = new Set(rows.map((r) => r.id));
  const others = servers.filter((s) => !ticked.has(s.id));
  const root = rows[0]?.id;
  const canDrag = !disabled && kind !== 'pick';
  const box = useRef<HTMLDivElement>(null);
  // the line moves between the tree and the groups below it: the focus goes with it
  const tick = (id: number, on: boolean) => {
    onChange(on ? addServer(rows, { id, parent: 0 }, m) : removeServer(rows, id, m));
    requestAnimationFrame(() => box.current?.querySelector<HTMLElement>(`[data-server="${id}"] [role=checkbox]`)?.focus());
  };

  const placeAt = (e: DragEvent<HTMLElement>, target: number): DropPlace | null => {
    if (drag === null || drag === target) return null;
    const r = e.currentTarget.getBoundingClientRect();
    const y = (e.clientY - r.top) / r.height;
    const nest = m === 'single' && canNest(rows, drag, target, m);
    const place: DropPlace = nest && y > 0.3 && y < 0.7 ? 'inside' : y < 0.5 ? 'before' : 'after';
    return moveServer(rows, drag, target, place, m) === rows ? null : place;
  };
  const endDrag = () => { setDrag(null); setOver(null); };

  const menu = (id: number) => {
    const mv = lineMoves(rows, id, m);
    const n = nodes.find((x) => x.id === id)!;
    const sibs = nodes.filter((x) => x.parent === n.parent && x.depth === n.depth);
    const items: MenuItem[] = [];
    if (m === 'single' && n.depth === 2 && n.index === 0) items.push({ label: t('admin.cs_make_source'), icon: <ArrowUpToLine />, onSelect: () => onChange(stepServer(rows, id, -1, m)) });
    else if (mv.up) items.push({ label: t('admin.cs_move_up'), icon: <ArrowUp />, onSelect: () => onChange(stepServer(rows, id, -1, m)) });
    if (mv.down) items.push({ label: t('admin.cs_move_down'), icon: <ArrowDown />, onSelect: () => onChange(stepServer(rows, id, 1, m)) });
    if (mv.indent) items.push({ label: t('admin.cs_indent', { name: name(sibs[n.index - 1].id) }), icon: <IndentIncrease />, onSelect: () => onChange(indentServer(rows, id, m)) });
    if (mv.outdent) items.push({ label: t('admin.cs_outdent', { name: name(n.parent) }), icon: <IndentDecrease />, onSelect: () => onChange(outdentServer(rows, id, m)) });
    return items;
  };

  const badges = (s: EngineServer, source: boolean) => (
    <>
      {source && <Badge tone="success">{t('admin.cs_source')}</Badge>}
      {s.role === 'main' && <Badge tone="info">{t('admin.srv_role_main')}</Badge>}
      {s.enrolled === false ? <Badge tone="info">{t('admin.cs_waiting')}</Badge> : !s.connected && <Badge tone="danger" dot>{t('admin.es_state_away')}</Badge>}
    </>
  );

  const line = (s: EngineServer, n?: TreeNode) => {
    const on = !!n;
    const items = on && kind !== 'pick' && !disabled ? menu(s.id) : [];
    const draggable = on && canDrag && !(m === 'single' && s.id === root);
    const source = kind === 'tree' && on && (m === 'multi' || n.depth === 1);
    const target = over?.id === s.id ? over.place : null;
    return (
      <li key={s.id} data-server={s.id} draggable={draggable}
        onDragStart={draggable ? (e) => { e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', String(s.id)); setDrag(s.id); } : undefined}
        onDragEnd={endDrag}
        onDragOver={on ? (e) => { const p = placeAt(e, s.id); if (!p) { if (over?.id === s.id) setOver(null); return; } e.preventDefault(); e.dataTransfer.dropEffect = 'move'; if (over?.id !== s.id || over.place !== p) setOver({ id: s.id, place: p }); } : undefined}
        onDragLeave={on ? () => over?.id === s.id && setOver(null) : undefined}
        onDrop={on ? (e) => { e.preventDefault(); const p = placeAt(e, s.id); if (p && drag !== null) onChange(moveServer(rows, drag, s.id, p, m)); endDrag(); } : undefined}
        className={cn('relative flex min-h-10 items-center gap-1.5 py-1 pr-1.5 pl-2', target === 'inside' && 'bg-primary-soft ring-2 ring-primary ring-inset', drag === s.id && 'opacity-50')}>
        {target === 'before' && <span aria-hidden className="absolute inset-x-0 top-0 h-0.5 bg-primary" />}
        {target === 'after' && <span aria-hidden className="absolute inset-x-0 bottom-0 h-0.5 bg-primary" />}
        {canDrag && <span aria-hidden className={cn('flex w-4 shrink-0 justify-center text-muted', draggable ? 'cursor-grab' : 'invisible')}><GripVertical className="size-3.5" /></span>}
        {n && n.depth > 1 && <span aria-hidden className="flex shrink-0 justify-end text-muted" style={{ width: (n.depth - 1) * 16 }}><CornerDownRight className="size-3.5" /></span>}
        <span className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
          <Checkbox checked={on} disabled={disabled} onChange={(v) => tick(s.id, v)}
            label={<span className={cn('font-medium break-all', away(s) ? 'text-muted' : 'text-text')}>{s.name}
              {n && n.depth > 1 && <span className="sr-only">, {t('admin.cs_pulls_from_name', { name: name(n.parent) })}</span>}</span>} />
          {badges(s, source)}
        </span>
        {items.length > 0 && <Menu items={items} label={t('admin.cs_move_name', { name: s.name })} />}
      </li>
    );
  };

  const group = (title: string, list: EngineServer[]) => list.length > 0 && (
    <div className="space-y-1">
      <h4 className="text-xs font-semibold tracking-wide text-muted uppercase">{title}</h4>
      <ul className="divide-y divide-border rounded-lg border border-border">{list.map((s) => line(s))}</ul>
    </div>
  );

  return (
    <div ref={box} className="space-y-3">
      {onMode && kind === 'tree' && (
        <div className="space-y-1">
          {disabled
            ? <p className="text-[13px] font-medium text-text">{t(mode === 'multi' ? 'admin.cs_mode_several' : 'admin.cs_mode_one')}</p>
            : <Segmented size="sm" value={mode} onChange={onMode}
                options={[{ value: 'single', label: t('admin.cs_mode_one') }, { value: 'multi', label: t('admin.cs_mode_several') }]} />}
          <p className="text-xs text-muted">{mode === 'multi' ? t('admin.cs_mode_multi_hint') : t('admin.cs_mode_single_hint')}</p>
        </div>
      )}
      {nodes.length === 0
        ? <p className="rounded-lg border border-dashed border-border-strong px-3 py-2.5 text-[13px] text-muted">{t(kind === 'tree' ? 'admin.cs_all_servers' : 'admin.bulk_servers_none')}</p>
        : <ul aria-label={t('admin.cs_tree_label')} className="divide-y divide-border rounded-lg border border-border" onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node)) setOver(null); }}>
            {nodes.map((n) => line(byId.get(n.id)!, n))}
          </ul>}
      {group(t('admin.cs_not_used'), others.filter((s) => !away(s)))}
      {group(t('admin.cs_offline_group'), others.filter(away))}
      {canDrag && nodes.length > 1 && <p className="text-xs text-muted">{t(m === 'single' ? 'admin.cs_drag_hint' : 'admin.cs_drag_hint_flat')}</p>}
    </div>
  );
}

/** The list's order decides the source: a server flagged "source" (an older setting) comes first, the flag goes
 *  (the engine puts a flagged server before the order, so this changes nothing). Servers cancelled since leave.
 *  Then the list in tree order with only the pins the engine can use (normaliseTree); without tree the list as
 *  stored, so that Save lights up when the tree the card shows is not what is stored. */
function normalise(c: Config, ok: Set<number>, tree = true): Config {
  let rows = c.servers.filter((r) => ok.has(r.id));
  const flagged = rows.find((r) => r.is_source);
  if (flagged) rows = [flagged, ...rows.filter((r) => r !== flagged)];
  const listed = new Set(rows.map((r) => r.id));
  const list = rows.map((r, i) => ({ id: r.id, is_source: false, parent: i > 0 && listed.has(r.parent) ? r.parent : 0 }));
  return {
    ...c, servers: tree ? normaliseTree(list, c.source_mode) : list,
    timeshift_server: listed.has(c.timeshift_server) ? c.timeshift_server : 0,
    thumbnail_server: listed.has(c.thumbnail_server) ? c.thumbnail_server : 0,
  };
}

/** The channel's source server, as the panel takes it: the one marked as source, else the first of the list. */
const homeOf = (c: Config) => (c.servers.find((r) => r.is_source) ?? c.servers[0])?.id;

const advancedSet = (c: Config) => c.distribution !== '' || c.timeshift_server !== 0 || c.thumbnail_server !== 0;

/** What the channel editor's one Save needs from the Servers card (#149): it saves the servers with the channel. */
export interface ServersHandle {
  /** stores the changed servers; throws when that fails */
  save: () => Promise<void>;
  /** back to the stored servers (Discard) */
  reset: () => void;
  /** the channel's source server (the one marked so, else the first of the list) is another one than stored (and there was one) */
  homeChanged: () => boolean;
}

/** The channel editor's "Servers" card; nothing without the 2.0 engine. It has no Save of its own: a change
 *  marks the editor unsaved (`onDirty`) and the editor's Save stores it through `handle` (#149). */
export function ChannelEngineServers({ streamId, canWrite, handle, onDirty, encoder }: {
  /** the channel's main source is an own encoder: its source server takes that, it reads no provider */
  encoder?: boolean;
  streamId: number; canWrite: boolean; handle: RefObject<ServersHandle | null>; onDirty: (dirty: boolean) => void;
}) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const servers = useEngineServers();
  const key = ['engine-channel', streamId];
  const q = useQuery({
    queryKey: key, enabled: !!servers && servers.length > 0, refetchInterval: 10_000, retry: false,
    queryFn: () => api<{ config: Config; plan: ChannelPlan | null }>('GET', `/api/admin/engine/channels/${streamId}`),
  });
  const [cfg, setCfg] = useState<Config | null>(null);
  const [fresh, setFresh] = useState<Config | null>(null);
  const [base, setBase] = useState<Config | null>(null);
  const [advanced, setAdvanced] = useState<boolean | null>(null);
  const loaded = q.data?.config;
  // keyed by the server ids, so a status change does not undo the editing
  const ids = servers?.map((s) => s.id).join(',');
  useEffect(() => {
    if (!loaded || ids === undefined) return;
    const ok = new Set(ids.split(',').filter(Boolean).map(Number));
    setCfg(normalise(loaded, ok));
    setFresh(normalise(loaded, ok));
    setBase(normalise(loaded, ok, false));
  }, [loaded, ids]);
  // stored differs from what is shown (a stored order normaliseTree tidies): Save writes it
  const changed = !!cfg && !!base && JSON.stringify(cfg) !== JSON.stringify(base);
  // the editor is unsaved only by an edit here: an untidy stored order does not mark it, and Discard clears it
  const edited = !!cfg && !!fresh && JSON.stringify(cfg) !== JSON.stringify(fresh);
  useEffect(() => { onDirty(edited); }, [edited, onDirty]);
  useEffect(() => () => { onDirty(false); handle.current = null; }, [onDirty, handle]);
  handle.current = {
    save: async () => {
      if (!cfg || !changed) return;
      await api('PUT', `/api/admin/engine/channels/${streamId}`, cfg);
      await qc.invalidateQueries({ queryKey: key });
      await qc.invalidateQueries({ queryKey: ['engine-plans'] });
    },
    reset: () => { if (fresh) setCfg(fresh); },
    homeChanged: () => !!cfg && !!fresh && fresh.servers.length > 0 && homeOf(cfg) !== homeOf(fresh),
  };

  if (!servers || servers.length === 0 || !cfg || !base) return null;
  const name = (id: number) => servers.find((s) => s.id === id)?.name ?? `#${id}`;
  const plan = q.data?.plan;
  const rows = cfg.servers;
  const open = advanced ?? advancedSet(base);
  const set = (patch: Partial<Config>) => setCfg({ ...cfg, ...patch });
  const ok = new Set(servers.map((s) => s.id));
  const setRows = (next: TreeRow[]) => setCfg(normalise({ ...cfg, servers: next.map((r) => ({ id: r.id, parent: r.parent, is_source: false })) }, ok));
  const serverSelect = (label: string, value: number, onChange: (v: number) => void, auto: string, hint?: string) => (
    <Field label={label} hint={hint}>
      {(id) => <Select id={id} value={String(value)} disabled={!canWrite || rows.length === 0} onChange={(e) => onChange(Number(e.target.value))}>
        <option value="0">{auto}</option>
        {rows.map((r) => <option key={r.id} value={r.id}>{name(r.id)}</option>)}
      </Select>}
    </Field>
  );

  return (
    <Card>
      <CardHeader icon={<Network />} title={t('admin.cs_title')} description={t('admin.cs_sub')} />
      <CardBody className="space-y-4">
        {rows.length === 0 && <Alert tone="danger" title={t('admin.cs_no_server')}>{t('admin.cs_no_server_desc')}</Alert>}
        <ServerTree servers={servers} rows={rows} mode={cfg.source_mode} disabled={!canWrite} onChange={setRows}
          onMode={(m) => setCfg(normalise({ ...cfg, source_mode: m }, ok))} />
        <p className="text-xs text-muted">
          {rows.length === 0 ? null : plan?.source
            ? t('admin.cs_plan_source', { name: name(plan.source) }) : t('admin.cs_plan_none')}
          {plan && rows.length > 0 && <span className="tabular"> · {t('admin.cs_plan_conns', { n: plan.provider_conns })}</span>}
          {plan?.source_nic_high && <span> · {t('admin.cs_nic_high')}</span>}
          {cfg.source_mode === 'single' && rows.length > 1 && <span className="block">{t('admin.cs_takeover')}</span>}
        </p>
        {plan && <PlanChart plan={plan} name={name} encoder={encoder} />}

        <div className="border-t border-border pt-4">
          <button type="button" className="inline-flex items-center gap-1.5 text-[13px] font-medium text-text-2 hover:text-text" aria-expanded={open}
            aria-controls={open ? `cs-advanced-${streamId}` : undefined} onClick={() => setAdvanced(!open)}>
            {open ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}{t('admin.cs_advanced')}
          </button>
          {open && (
            <div id={`cs-advanced-${streamId}`} className="mt-4 grid gap-4">
              <Field label={t('admin.es_distribution')}>
                {(id) => <Select id={id} value={cfg.distribution} disabled={!canWrite} onChange={(e) => set({ distribution: e.target.value as Config['distribution'] })}>
                  <option value="">{t('admin.cs_dist_default')}</option>
                  <option value="weighted">{t('admin.es_dist_weighted')}</option>
                  <option value="strict_rr">{t('admin.es_dist_strict')}</option>
                </Select>}
              </Field>
              {serverSelect(t('admin.cs_timeshift'), cfg.timeshift_server, (v) => set({ timeshift_server: v }), t('admin.cs_role_auto'))}
              {serverSelect(t('admin.cs_thumbnail'), cfg.thumbnail_server, (v) => set({ thumbnail_server: v }), t('admin.cs_role_auto'), t('admin.cs_thumbnail_hint'))}
            </div>
          )}
        </div>
      </CardBody>
    </Card>
  );
}
