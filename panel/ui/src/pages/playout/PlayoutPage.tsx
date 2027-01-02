import { useEffect, useMemo, useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { Fingerprint, LayoutGrid, List, MonitorPlay, Pencil, Play, Plus, Settings2 } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { usePlayoutList, useStats } from '../../lib/queries';
import type { PlayoutChannel, PlayoutSlot } from '../../lib/types';
import { Alert, Badge, Button, Card, DataTable, EmptyState, PageHeader, RefreshButton, SearchInput, Segmented, Skeleton, Toolbar, cn, type Column } from '../../components/ui';
import { Logo } from '../ChannelsPage';
import { useEngineStates } from '../EngineDashboard';
import { useRunStates } from '../ChannelMode';
import { ChannelStatusBadge } from '../ChannelStatusBadge';
import { channelStatus, downReason } from '../../lib/channelStatus';
import { reasonKey, type EngineReason } from '../../lib/engineStatus';
import { RUN_MODES, type RunMode } from '../../lib/runMode';
import { PreviewDrawer } from '../StreamPreview';
import { FingerprintModal } from '../Fingerprint';

export const fmtDur = (ms: number) => {
  const m = Math.round(ms / 60000);
  if (m < 1) return `${Math.max(1, Math.round(ms / 1000))} s`;
  const h = Math.floor(m / 60);
  return h ? `${h} h ${String(m % 60).padStart(2, '0')} min` : `${m} min`;
};

export function slotTitle(s: PlayoutSlot) {
  const e = s.entry;
  return e.episode_id ? `${e.title} · S${String(e.season).padStart(2, '0')}E${String(e.episode).padStart(2, '0')}${e.episode_title ? ` ${e.episode_title}` : ''}` : `${e.title}${e.year ? ` (${e.year})` : ''}`;
}

/** Ticks every second so progress bars move. */
export function useNow(ms = 1000) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => { const id = setInterval(() => setNow(Date.now()), ms); return () => clearInterval(id); }, [ms]);
  return now;
}

export function CheckBadge({ c }: { c: PlayoutChannel }) {
  const { t } = useI18n();
  if (c.check.skip) return <Badge tone="danger">{t('admin.playout_skipped_n', { n: c.check.skip })}</Badge>;
  if (c.check.warn) return <Badge tone="warning">{t('admin.playout_warnings_n', { n: c.check.warn })}</Badge>;
  return <Badge tone="success">{t('admin.playout_check_ok')}</Badge>;
}

export function NowPlaying({ c }: { c: PlayoutChannel }) {
  const { t, lang } = useI18n();
  const now = useNow();
  if (!c.now) return <p className="text-[13px] text-muted">{t('admin.playout_empty_short')}</p>;
  const start = Date.parse(c.now.start), stop = Date.parse(c.now.stop);
  const p = Math.min(100, Math.max(0, ((now - start) / (stop - start)) * 100));
  const short = stop - start < 5 * 60_000;
  const time = (v: string) => new Date(v).toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit', ...(short ? { second: '2-digit' } : {}) });
  return (
    <div className="space-y-1.5">
      <div className="flex items-baseline gap-2 text-[13px]"><span className="text-xs font-semibold text-primary uppercase">{t('ui.now')}</span><span className="min-w-0 truncate font-medium text-text">{slotTitle(c.now)}</span></div>
      <div className="h-1 overflow-hidden rounded-full bg-surface-3"><div className="h-full bg-primary transition-[width] duration-1000" style={{ width: `${p}%` }} /></div>
      <div className="flex justify-between text-[11px] text-muted tabular"><span>{time(c.now.start)}</span><span>{time(c.now.stop)}</span></div>
      {c.next && <div className="truncate text-xs text-muted">{t('admin.playout_next')}: <span className="text-text-2">{time(c.next.start)} {slotTitle(c.next)}</span></div>}
    </div>
  );
}

/** The programme now as one line: title and a thin progress bar (list view). */
function NowLine({ c }: { c: PlayoutChannel }) {
  const { t } = useI18n();
  const now = useNow(5000);
  if (!c.now) return <span className="text-xs text-muted">{t('admin.playout_empty_short')}</span>;
  const start = Date.parse(c.now.start), stop = Date.parse(c.now.stop);
  const p = Math.min(100, Math.max(0, ((now - start) / (stop - start)) * 100));
  return (
    <div className="min-w-0 max-w-80">
      <div className="truncate text-[13px] text-text" title={slotTitle(c.now)}>{slotTitle(c.now)}</div>
      <div className="mt-1 h-1 overflow-hidden rounded-full bg-surface-3"><div className="h-full bg-primary" style={{ width: `${p}%` }} /></div>
      {c.next && <div className="mt-0.5 truncate text-[11px] text-muted">{t('admin.playout_next')}: {slotTitle(c.next)}</div>}
    </div>
  );
}

type View = 'list' | 'cards';
type Filter = 'all' | RunMode | 'problems' | 'disabled';
const FILTERS: Filter[] = ['all', ...RUN_MODES, 'problems', 'disabled'];

export function PlayoutPage() {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const nav = useNavigate();
  const list = usePlayoutList();
  const stats = useStats();
  const [preview, setPreview] = useState<PlayoutChannel | null>(null);
  const [fpOf, setFpOf] = useState<PlayoutChannel | null>(null);
  const [q, setQ] = useState('');
  const [filter, setFilter] = useState<Filter>('all');
  const [view, setViewState] = useState<View>(() => { try { return (localStorage.getItem('playout.view') as View) || 'list'; } catch { return 'list'; } });
  const setView = (v: View) => { setViewState(v); try { localStorage.setItem('playout.view', v); } catch { /* private mode */ } };
  const live = useMemo(() => new Map((stats.data?.channels ?? []).map((c) => [c.id, c])), [stats.data]);
  const states = useEngineStates().data?.channels;
  const runs = useRunStates().data?.states;
  const all = list.data ?? [];
  const groupOf = (c: PlayoutChannel): Exclude<Filter, 'all' | 'problems'> => (c.enabled ? c.run_mode : 'disabled');
  const badge = (c: PlayoutChannel) => { // as in the channel list
    const facts = { engine: states?.[c.stream_id], known: !!states && !!runs, run: runs?.[c.stream_id], live: live.get(c.stream_id) };
    const s = { ...c, id: c.stream_id, stream_type: 'live' as const, stopped_at: c.run_mode === 'stopped' ? c.updated_at : null, engine_options: c.engine_options };
    const status = channelStatus(s, facts);
    const why = status === 'down' ? reasonKey(downReason(facts) as EngineReason) : '';
    return <span className="flex flex-col items-start gap-0.5"><span className="flex items-center gap-1.5 whitespace-nowrap"><ChannelStatusBadge s={s} status={status} /></span>
      {why && <span className="block max-w-44 truncate text-[11px] leading-3.5 text-danger" title={t(why)}>{t(why)}</span>}</span>;
  };
  const problem = (c: PlayoutChannel) => c.check.skip > 0 || !c.now;
  const counts = useMemo(() => {
    const n = { all: all.length, live: 0, on_demand: 0, stopped: 0, problems: 0, disabled: 0 };
    for (const c of all) { n[groupOf(c)]++; if (problem(c)) n.problems++; }
    return n;
  }, [all]); // eslint-disable-line react-hooks/exhaustive-deps
  const rows = useMemo(() => {
    const s = q.trim().toLowerCase();
    return all.filter((c) => (!s || c.name.toLowerCase().includes(s) || c.stream_slug.includes(s) || (c.now && slotTitle(c.now).toLowerCase().includes(s)))
      && (filter === 'all' || (filter === 'problems' ? problem(c) : groupOf(c) === filter)));
  }, [all, q, filter]); // eslint-disable-line react-hooks/exhaustive-deps
  const columns: Column<PlayoutChannel>[] = [
    { key: 'name', header: t('admin.col_name'), sortValue: (c) => c.name.toLowerCase(),
      cell: (c) => <span className="flex items-center gap-2.5"><Logo url={c.logo_url} size={28} /><span className="min-w-0"><Link to={`/playout/${c.stream_id}`} className="block truncate font-medium text-text hover:text-primary">{c.name}</Link><span className="block text-[11px] text-muted">{t('admin.playout_titles_n', { n: c.items })} · {fmtDur(c.duration_ms)}</span></span></span> },
    { key: 'status', header: t('admin.status'), sortValue: (c) => FILTERS.indexOf(groupOf(c)), cell: badge },
    { key: 'now', header: t('ui.now'), cell: (c) => <NowLine c={c} /> },
    { key: 'check', header: t('admin.pl_files'), hideBelow: 'md', sortValue: (c) => c.check.skip * 1000 + c.check.warn, cell: (c) => <CheckBadge c={c} /> },
    { key: 'actions', header: '', align: 'right', cell: (c) => (
      <span className="flex justify-end gap-0.5" onClick={(e) => e.stopPropagation()}>
        {c.now && <Button size="icon-sm" variant="ghost" icon={<Play />} aria-label={t('admin.preview')} title={t('admin.preview')} onClick={() => setPreview(c)} />}
        {c.now && c.enabled && <Button size="icon-sm" variant="ghost" icon={<Fingerprint />} aria-label={t('admin.fp_short')} title={t('admin.fp_short')} onClick={() => setFpOf(c)} />}
        <Button size="icon-sm" variant="ghost" icon={<Settings2 />} aria-label={t('admin.playout_channel_settings')} title={t('admin.playout_channel_settings')} onClick={() => nav(`/channels/${c.stream_id}`)} />
        {canWrite && <Button size="icon-sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.playout_programme')} title={t('admin.playout_programme')} onClick={() => nav(`/playout/${c.stream_id}`)} />}
      </span>
    ) },
  ];
  return (
    <>
      <PageHeader title={t('admin.nav_playout')} description={t('admin.playout_sub')}
        actions={<><RefreshButton keys={['playout', 'stats']} />{canWrite && <Button variant="primary" icon={<Plus />} onClick={() => nav('/playout/new')}>{t('admin.playout_new')}</Button>}</>} />
      {list.isError && <Alert tone="danger">{(list.error as Error).message}</Alert>}
      {list.isLoading && <Skeleton className="h-40" />}
      {list.data?.length === 0 && (
        <Card><EmptyState icon={<MonitorPlay />} title={t('admin.playout_none')} description={t('admin.playout_none_desc')}
          action={canWrite && <Button variant="primary" icon={<Plus />} onClick={() => nav('/playout/new')}>{t('admin.playout_new')}</Button>} /></Card>
      )}
      {all.length > 0 && (
        <Card className="mb-4">
        <Toolbar>
          <SearchInput value={q} onChange={setQ} placeholder={t('admin.pl_search')} className="w-full sm:w-72" />
          <Segmented<Filter> size="sm" value={filter} onChange={setFilter} options={FILTERS
            .filter((f) => f === 'all' || counts[f] > 0 || f === filter).map((f) => ({ value: f, label: t(f === 'live' || f === 'on_demand' || f === 'stopped' ? `admin.rm_${f}` : `admin.pl_filter_${f}`), count: counts[f] }))} />
          <span className="flex-1" />
          <Segmented<View> size="sm" value={view} onChange={setView} options={[
            { value: 'list', label: <List className="size-4" aria-label={t('admin.t_view_table')} /> }, { value: 'cards', label: <LayoutGrid className="size-4" aria-label={t('admin.t_view_grid')} /> },
          ]} />
        </Toolbar>
        {view === 'list' && <DataTable rows={rows} columns={columns} rowKey={(c) => c.stream_id} pageSize={100} dense defaultSort={{ key: 'name', dir: 'asc' }}
          onRowClick={(c) => nav(`/playout/${c.stream_id}`)} empty={<EmptyState title={t('admin.no_results')} />} />}
        </Card>
      )}
      {view === 'cards' && <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {rows.slice(0, 300).map((c) => (
          <Card key={c.stream_id} className={cn('flex flex-col', !c.enabled && 'opacity-60')}>
            <div className="flex items-start gap-3 border-b border-border px-4 py-3">
              <Logo url={c.logo_url} size={36} />
              <div className="min-w-0 flex-1">
                <Link to={`/playout/${c.stream_id}`} className="block truncate font-semibold text-text hover:underline">{c.name}</Link>
                <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted">
                  <span>{t('admin.playout_titles_n', { n: c.items })}</span><span>·</span><span>{t('admin.playout_loop')} {fmtDur(c.duration_ms)}</span>
                </div>
              </div>
              <span className="flex flex-col items-end gap-1">{badge(c)}<CheckBadge c={c} /></span>
            </div>
            <div className="flex-1 px-4 py-3"><NowPlaying c={c} /></div>
            <div className="flex flex-wrap gap-1 border-t border-border px-3 py-2">
              {c.now && <Button size="sm" variant="ghost" icon={<Play />} onClick={() => setPreview(c)}>{t('admin.preview')}</Button>}
              {c.now && c.enabled && <Button size="sm" variant="ghost" icon={<Fingerprint />} onClick={() => setFpOf(c)}>{t('admin.fp_short')}</Button>}
              <span className="flex-1" />
              <Button size="sm" variant="ghost" icon={<Settings2 />} onClick={() => nav(`/channels/${c.stream_id}`)}>{t('admin.playout_channel_settings')}</Button>
              {canWrite && <Button size="sm" icon={<Pencil />} onClick={() => nav(`/playout/${c.stream_id}`)}>{t('admin.playout_programme')}</Button>}
            </div>
          </Card>
        ))}
      </div>}
      {fpOf && <FingerprintModal stream={{ id: fpOf.stream_id, name: fpOf.name }} onClose={() => setFpOf(null)} />}
      {preview && <PreviewDrawer stream={{ id: preview.stream_id, name: preview.name, stream_slug: preview.stream_slug }} onClose={() => setPreview(null)} />}
    </>
  );
}
