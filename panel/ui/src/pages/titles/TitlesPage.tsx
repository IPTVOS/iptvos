import { useEffect, useRef, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { FileWarning,
  ArrowLeftRight, Check, ChevronLeft, ChevronRight, CircleAlert, Clapperboard, Eye, FolderTree, HardDrive, Inbox, LayoutGrid, Library, List, RefreshCw,
  ListPlus, Rows3, Server, Star, Trash2, Tv, Unlink, Unplug } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { fmtBytes, fmtDate, fmtRelative, formatLocale, fixed } from '../../lib/format';
import { useLibraries, useTMDBStatus, useInbox } from '../../lib/queries';
import type { Title, TitleSource, TitleState } from '../../lib/types';
import {
  Alert, Badge, BulkBar, Button, buttonClass, Card, DangerModal, EmptyState, FormModal, PageHeader, RefreshButton, SearchInput, Segmented, Select, Skeleton, StatCard, Toolbar, cn,
  useToast } from '../../components/ui';
import { useTitleServerNames } from '../ServerPicker';
import { Poster, resLabel } from '../vod/Poster';
import { CategoryModal, LibraryModal, ServersModal } from './TitleDialogs';
import { rememberList } from '../../lib/backToList';
import { runTitleBulk, type TitleBulkResult } from '../../lib/titleBulk';
import { titlePath } from './TitlePage';
import { VodGaps } from './VodOsPage';
import { CategoryLine, Languages, PlayButton, PlayModal, streamLine } from './TitlePlaces';
import { MetadataMenu, MetadataProgress } from './MetadataScan';
import { PickFromProviderModal } from './PickFromProvider';

/** A title's own page; a VOD stream's is the stream. */
const linkOf = (it: Title) => (it.stream_id ? `/channels/${it.stream_id}` : titlePath(it.kind, it.item_id!));

type Stats = {
  titles: number; in_library: number; files: number; bytes: number; episodes: number;
  res: Record<string, number>; servers: { node_id: number; name: string; files: number; bytes: number }[];
};

// The source filter (#516): on the servers, or played from a URL elsewhere (remote, XUI, provider, M3U).
const SOURCES = ['files', 'external'] as const;

/** Where a title comes from: one list for every movie and series, two badges (#516). A title on the
 *  servers stands out (green, a disk); every other plays from a URL elsewhere ("M3U"). The tooltip
 *  names the exact source (remote library, XUI import, the provider, a playlist). */
export function SourceBadge({ source, provider, overlay }: { source: TitleSource; provider?: string; overlay?: boolean }) {
  const { t } = useI18n();
  const local = source === 'files';
  const label = t(local ? 'admin.t_src_files' : 'admin.t_src_external');
  const hint = (local ? '' : `${provider || t(`admin.t_src_${source}`)}: `) + t(`admin.t_src_${source}_hint`);
  if (overlay) {
    return (
      <span className={cn('inline-flex items-center gap-1 rounded bg-black/70 px-1.5 py-0.5 text-[10px] font-semibold text-white', local && 'ring-1 ring-success')} title={hint}>
        {local && <HardDrive className="size-3 text-success" aria-hidden />}{label}
      </span>
    );
  }
  return <span title={hint}><Badge tone={local ? 'success' : 'neutral'}>{local && <HardDrive className="size-3" aria-hidden />}{label}</Badge></span>;
}

/** Lines watching a title right now (an episode counts for its series). */
function Watching({ n, overlay }: { n?: number; overlay?: boolean }) {
  const { t } = useI18n();
  if (!n) return overlay ? null : <span className="text-muted">–</span>;
  return (
    <span title={t('admin.t_watching_now', { n })} aria-label={t('admin.t_watching_now', { n })}
      className={cn('inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-[11px] font-semibold tabular',
        overlay ? 'bg-success text-white' : 'bg-success-soft text-success')}>
      <Eye className="size-3" />{n}
    </span>
  );
}

/** The episodes of a series with a file. */
function EpisodeBar({ it }: { it: Title }) {
  const { t } = useI18n();
  if (it.kind !== 'series') return null;
  return <span className="text-xs text-muted">{it.episodes > 0 ? t('admin.n_episodes', { n: it.episodes }) : '–'}</span>;
}

export function Tile({ it, selected, onToggle, selecting }: { it: Title; selected: boolean; /** none: an account that may not change titles */ onToggle?: () => void; selecting: boolean }) {
  const { t } = useI18n();
  const inLib = it.files > 0;
  return (
    <div className="group relative space-y-1.5">
      <Link to={linkOf(it)} className="block" onClick={(e) => { if (selecting && onToggle) { e.preventDefault(); onToggle(); } }}>
        <div className={cn('relative rounded-md', selected && 'ring-2 ring-primary ring-offset-2 ring-offset-surface')}>
          <Poster item={it} className={cn('transition-transform group-hover:scale-[1.02] group-hover:shadow-pop', !inLib && 'opacity-70 saturate-50')} />
          <div className="absolute top-1.5 left-9 flex flex-wrap gap-1">
            {inLib && resLabel(it.max_resolution) && <span className="rounded bg-black/70 px-1.5 py-0.5 text-[10px] font-semibold text-white">{resLabel(it.max_resolution)}</span>}
            {!inLib && <span className="rounded bg-black/70 px-1.5 py-0.5 text-[10px] font-semibold text-white">{t('admin.t_state_empty')}</span>}
            {(it.stream?.languages.length ?? 0) > 1 && <span className="rounded bg-black/70 px-1.5 py-0.5 text-[10px] font-semibold text-white" title={it.stream?.languages.join(', ').toUpperCase()}>{t('admin.tp_multi', { n: it.stream?.languages.length ?? 0 })}</span>}
          </div>
          <div className="absolute top-1.5 right-1.5 flex flex-col items-end gap-1">
            <Watching n={it.viewers} overlay />
            {it.provider_off && <span className="rounded-full bg-danger p-1 text-white" title={t('admin.tt_provider_off_badge')}><Unplug className="size-3" /></span>}
            {it.faulty > 0 && <span className="rounded-full bg-danger p-1 text-white" title={t('admin.t_state_faulty')}><FileWarning className="size-3" /></span>}
            {it.missing > 0 && <span className="rounded-full bg-warning p-1 text-white" title={t('admin.t_state_missing')}><Unlink className="size-3" /></span>}
            {it.no_match && <span className="rounded-full bg-danger p-1 text-white" title={t('admin.unmatched_titles_tab')}><CircleAlert className="size-3" /></span>}
            {it.requests > 0 && <span className="rounded-full bg-warning px-1.5 py-0.5 text-[10px] font-semibold text-white" title={t('admin.t_requests', { n: it.requests })}><Inbox className="inline size-3" /> {it.requests}</span>}
          </div>
          <div className="absolute right-1.5 bottom-1.5"><SourceBadge source={it.source} provider={it.provider} overlay /></div>
        </div>
      </Link>
      {!it.stream_id && onToggle && <button type="button" onClick={onToggle} aria-label={t('admin.select')} aria-pressed={selected}
        className={cn('absolute top-1.5 left-1.5 flex size-6 items-center justify-center rounded-md border transition-opacity',
          selected ? 'border-primary bg-primary text-white opacity-100' : 'border-white/70 bg-black/40 text-white opacity-0 group-hover:opacity-100 focus-visible:opacity-100 pointer-coarse:opacity-100',
          selecting && 'opacity-100')}>
        {selected && <Check className="size-3.5" strokeWidth={3} />}
      </button>}
      <div className="min-w-0">
        <Link to={linkOf(it)} className="block truncate text-[13px] font-medium text-text hover:text-primary" title={it.title}>{it.title}</Link>
        <div className="flex items-center gap-1.5 text-xs text-muted">
          {it.year && <span>{it.year}</span>}
          {it.rating > 0 && <span className="flex items-center gap-0.5"><Star className="size-3 fill-current text-warning" />{fixed(it.rating, 1)}</span>}
          {it.kind === 'series' && it.episodes > 0 && <span>{t('admin.n_episodes', { n: it.episodes })}</span>}
        </div>
      </div>
    </div>
  );
}

function TableView({ rows, sel, toggle, toggleAll }: { rows: Title[]; sel: Set<string>; toggle?: (k: string) => void; toggleAll: () => void }) {
  const { t, lang } = useI18n();
  const names = useTitleServerNames();
  const [play, setPlay] = useState<Title | null>(null);
  const all = rows.some((r) => !r.stream_id) && rows.every((r) => r.stream_id || sel.has(r.key));
  const series = rows[0]?.kind === 'series';
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-[1140px] text-[13px]">
        <thead><tr className="border-b border-border text-left text-xs text-muted">
          <th className="w-10 px-3 py-2">{toggle && <input type="checkbox" checked={all} onChange={toggleAll} aria-label={t('admin.select_page')} className="accent-[var(--color-primary)]" />}</th>
          <th className="py-2 pr-3 font-medium">{t('admin.col_title')}</th>
          <th className="py-2 pr-3 font-medium">{t('admin.tp_categories')}</th>
          <th className="py-2 pr-3 font-medium">{t('admin.nav_bouquets')}</th>
          {series && <th className="w-32 py-2 pr-3 font-medium">{t('admin.episodes')}</th>}
          <th className="py-2 pr-3 font-medium">{t('admin.tp_stream')}</th>
          <th className="py-2 pr-3 font-medium">{t('admin.tp_servers')}</th>
          <th className="py-2 pr-3 text-right font-medium">{t('admin.size')}</th>
          <th className="py-2 pr-3 text-right font-medium">{t('admin.col_viewers')}</th>
          <th className="py-2 pr-3 font-medium">{t('admin.status')}</th>
          <th className="py-2 pr-3 font-medium">{t('admin.t_added')}</th>
          <th className="w-10 py-2 pr-3" />
        </tr></thead>
        <tbody>
          {rows.map((it) => {
            const st = streamLine(it.stream);
            return (
              <tr key={it.key} className={cn('border-b border-border align-top last:border-0 hover:bg-surface-2', sel.has(it.key) && 'bg-primary-soft/40')}>
                <td className="px-3 py-2">{!it.stream_id && toggle && <input type="checkbox" checked={sel.has(it.key)} onChange={() => toggle(it.key)} aria-label={it.title} className="accent-[var(--color-primary)]" />}</td>
                <td className="max-w-64 py-2 pr-3">
                  <Link to={linkOf(it)} className="font-medium text-text hover:text-primary">{it.title}</Link>{it.year && <span className="ml-1.5 text-muted">{it.year}</span>}
                  <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted"><SourceBadge source={it.source} provider={it.provider} />
                    {/* where it plays from (#523): the main server or its load balancers */}
                    {it.library_name || it.provider}{it.rating > 0 && <> · <Star className="inline size-3 fill-current text-warning" /> {fixed(it.rating, 1)}</>}</div>
                </td>
                <td className="max-w-56 py-2 pr-3"><CategoryLine cats={it.categories} /></td>
                <td className="max-w-40 py-2 pr-3">
                  {it.bouquets?.length ? <span className="block truncate text-text-2" title={it.bouquets.map((b) => b.name).join('\n')}>
                    {it.bouquets[0].name}{it.bouquets.length > 1 && <span className="text-muted"> {t('admin.tp_more', { n: it.bouquets.length - 1 })}</span>}
                  </span> : it.item_id ? <span className="text-xs text-warning">{t('admin.tp_no_bouquet')}</span> : <span className="text-muted">–</span>}
                </td>
                {series && <td className="py-2 pr-3"><EpisodeBar it={it} /></td>}
                <td className="py-2 pr-3">
                  {it.files > 0 && it.item_id ? <>
                    <span className="flex items-center gap-1.5">{(resLabel(it.max_resolution) || it.source === 'files') && <Badge tone="info">{resLabel(it.max_resolution) || 'SD'}</Badge>}<span className="text-xs text-text-2">{st.video || (it.source !== 'files' && !resLabel(it.max_resolution) ? '–' : '')}</span></span>
                    <Languages s={it.stream} />
                  </> : <span className="text-muted">–</span>}
                </td>
                <td className="py-2 pr-3 text-xs text-text-2">{it.files > 0 && it.item_id ? names(it.servers).join(', ') : '–'}</td>
                <td className="py-2 pr-3 text-right tabular text-text-2">{it.bytes > 0 ? fmtBytes(it.bytes) : '–'}</td>
                <td className="py-2 pr-3 text-right"><Watching n={it.viewers} /></td>
                <td className="py-2 pr-3">
                  <span className="flex flex-wrap items-center gap-1">
                    {it.provider_off && <Badge tone="danger">{t('admin.tt_provider_off_badge')}</Badge>}
                    {it.faulty > 0 && <Badge tone="danger">{t('admin.t_state_faulty')}{series && ` · ${it.faulty}`}</Badge>}
                    {it.missing > 0 && <Badge tone="warning">{t('admin.t_state_missing')}{series && ` · ${it.missing}`}</Badge>}
                    {it.files === 0 && <Badge>{t('admin.t_state_empty')}</Badge>}
                    {!it.provider_off && !it.missing && !it.faulty && !it.no_match && it.files > 0 && <Badge tone="success" dot>{t('admin.in_library')}</Badge>}
                    {it.no_match && <Badge tone="danger">{t('admin.t_state_nomatch')}</Badge>}
                  </span>
                </td>
                <td className="py-2 pr-3 text-text-2" title={it.added_at ? `${t('admin.t_added')}: ${fmtDate(it.added_at, lang)}` : undefined}>{(it.updated_at || it.added_at) ? fmtRelative(it.updated_at || it.added_at, lang) : '–'}</td>
                <td className="py-1 pr-3">{it.item_id && it.files > 0 && it.kind === 'movie' && <PlayButton label={t('admin.tp_play')} onClick={() => setPlay(it)} />}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
      {play?.item_id && <PlayModal itemId={play.item_id} title={play.title} onClose={() => setPlay(null)} />}
    </div>
  );
}

type BulkAction = 'refresh' | 'category' | 'library' | 'servers' | 'delete';

/** One action on the selected titles. */
function BulkDialog({ kind, titles, action, onClose, onDone }: { kind: 'movie' | 'series'; titles: Title[]; action: BulkAction; onClose: () => void; /** left: the keys it was not done for */ onDone: (left: string[]) => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const n = titles.length;
  const label = t('admin.t_bulk_selected', { n });
  const run = async (args: Record<string, unknown> = {}) => {
    const sum = await runTitleBulk((keys) => api<TitleBulkResult>('POST', '/api/admin/titles/bulk', { kind, keys, action, ...args }), titles.map((x) => x.key));
    toast(sum.failed ? t('admin.t_bulk_partial', { done: sum.done, failed: sum.failed, error: sum.errors[0] ?? '' })
      : sum.skipped ? t(action === 'category' ? 'admin.t_bulk_category_skipped' : 'admin.t_bulk_skipped', { done: sum.done, skipped: sum.skipped }) : t('admin.t_bulk_done', { n: sum.done }), sum.failed ? 'error' : 'success');
    onDone(sum.left);
  };
  switch (action) {
    case 'category': return <CategoryModal kind={kind} title={label} onClose={onClose} onSave={(id, mode) => run({ category_id: id, mode })} />;
    case 'library': return <LibraryModal kind={kind} title={label} onClose={onClose} onSave={(id) => run({ library_id: id })} />;
    case 'servers': return <ServersModal title={label} value={[...new Set(titles.filter((x) => x.source !== 'files').flatMap((x) => x.servers))]} onClose={onClose} onSave={(ids) => run({ server_ids: ids })} />;
    case 'delete': return <DangerModal title={t('admin.t_bulk_delete_title', { n })} confirmLabel={t('admin.delete')} success={false} onClose={onClose} onConfirm={() => run()}>
      <p className="text-sm text-text-2">{t('admin.tt_delete_desc')}</p>
    </DangerModal>;
    default: return <FormModal onClose={onClose} title={t('admin.t_bulk_refresh')} submitLabel={t('admin.t_bulk_refresh')} success={false} onSubmit={() => run()}>
      <p className="text-sm text-text-2">{label}</p>
    </FormModal>;
  }
}

const postFiles = (kind: string, action: 'check_files' | 'delete_files', path = '') => (keys: string[]) =>
  api<TitleBulkResult>('POST', `/api/admin/titles/bulk${path}`, { kind, keys, action });

/** Deletes the faulty files of the selected titles, after saying how many and what leaves the library with them. */
function DeleteFilesDialog({ kind, titles, onClose, onDone }: { kind: 'movie' | 'series'; titles: Title[]; onClose: () => void; onDone: (left: string[]) => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const keys = titles.map((x) => x.key);
  const q = useQuery({ queryKey: ['titles-files-preview', kind, keys], queryFn: () => runTitleBulk(postFiles(kind, 'delete_files', '/preview'), keys), gcTime: 0, retry: false });
  const p = q.data;
  const line = (label: string, n: number) => <div className="flex justify-between gap-4"><dt className="text-text-2">{label}</dt><dd className="tabular font-semibold">{n.toLocaleString(formatLocale())}</dd></div>;
  return (
    <DangerModal title={t('admin.t_bulk_files_title')} description={t('admin.t_bulk_files_desc')} confirmLabel={t('admin.delete')} success={false} onClose={onClose} submitDisabled={!p?.files}
      onConfirm={async () => {
        const r = await runTitleBulk(postFiles(kind, 'delete_files'), keys);
        toast(r.failed ? t('admin.t_bulk_partial', { done: r.done, failed: r.failed, error: r.errors.join(' ') }) : t('admin.t_bulk_files_deleted', { n: r.files }), r.failed ? 'error' : 'success');
        onDone(r.left);
      }}>
      {q.isLoading && <Skeleton className="h-16" />}
      {q.isError && <Alert tone="danger">{(q.error as Error).message}</Alert>}
      {p && <dl className="space-y-1.5 text-sm">
        {line(t('admin.t_bulk_files_n'), p.files)}
        {p.titles_removed > 0 && line(t('admin.t_bulk_files_removed'), p.titles_removed)}
        {p.skipped > 0 && line(t('admin.t_bulk_files_kept'), p.skipped)}
      </dl>}
      {p && p.errors.length > 0 && <Alert tone="warning">{p.errors.join(' ')}</Alert>}
    </DangerModal>
  );
}

const PER_PAGE = [24, 48, 96, 200];

/** Movies or Series: the libraries and VOD streams of one kind together – numbers, filters, grid or table, and actions on many at once. */
export function TitlesPage({ kind }: { kind: 'movie' | 'series' }) {
  const { t } = useI18n();
  const { canWrite, canSee, isStaff } = useAuth();
  const [pick, setPick] = useState(false);
  const qc = useQueryClient();
  const libs = useLibraries();
  const tmdb = useTMDBStatus();
  const inbox = useInbox();
  const own = (libs.data ?? []).filter((l) => l.kind === kind);
  const [params, setParams] = useSearchParams();
  const libraryId = Number(params.get('library')) || 0;
  const nodeId = Number(params.get('server')) || 0;
  const debounced = params.get('q') ?? '';
  const states: TitleState[] = kind === 'series' ? ['all', 'empty', 'faulty', 'missing', 'nomatch'] : ['all', 'faulty', 'missing', 'nomatch'];
  const state = states.find((s) => s === params.get('state')) ?? 'all'; // an old link (?state=library) shows them all
  const res = params.get('res') ?? '';
  const source = (SOURCES as readonly string[]).includes(params.get('source') ?? '') ? params.get('source')! : ''; // an old link (?source=stream, =m3u) shows every source
  const sort = params.get('sort') || 'added';
  const page = Math.max(1, Number(params.get('page')) || 1);
  const [perPage, setPerPage] = useState(() => { try { return Number(localStorage.getItem('titles.per_page')) || 48; } catch { return 48; } });
  const [view, setView] = useState<'grid' | 'table'>(() => { try { return (localStorage.getItem('titles.view') as 'grid' | 'table') || 'grid'; } catch { return 'grid'; } });
  const [q, setQ] = useState(debounced);
  const written = useRef(debounced); // the search this page put in the address
  const [sel, setSel] = useState<Map<string, Title>>(new Map());
  const [bulk, setBulk] = useState<BulkAction | null>(null);
  const [deleteFiles, setDeleteFiles] = useState(false);
  const nomatch = (kind === 'movie' ? inbox.data?.nomatch_movies : inbox.data?.nomatch_series) ?? 0;
  useEffect(() => rememberList(kind === 'movie' ? '/movies' : '/series', params.toString()), [kind, params]); // a title's "back"
  const update = (patch: Record<string, string>) => setParams((prev) => {
    const next = new URLSearchParams(prev);
    for (const [k, v] of Object.entries(patch)) { if (v) next.set(k, v); else next.delete(k); }
    return next;
  }, { replace: true });
  useEffect(() => {
    const h = setTimeout(() => { if (q !== debounced) { written.current = q; update({ q, page: '' }); } }, 250);
    return () => clearTimeout(h);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q]);
  // another search from outside (the menu, "back"): the box follows
  useEffect(() => { if (debounced !== written.current) { written.current = debounced; setQ(debounced); } }, [debounced]);
  useEffect(() => { setSel(new Map()); }, [kind]);
  const scope = { kind, library_id: String(libraryId), node_id: String(nodeId) };
  const list = useQuery({
    queryKey: ['titles', kind, libraryId, nodeId, debounced, state, source, res, sort, page, perPage],
    queryFn: () => api<{ titles: Title[]; total: number; per_page: number; counts: Record<string, number> }>('GET',
      `/api/admin/titles?${new URLSearchParams({ ...scope, q: debounced, state, source, res, sort, page: String(page), per_page: String(perPage) })}`),
    placeholderData: (prev) => prev,
    refetchInterval: 15_000,
  });
  const stats = useQuery({ queryKey: ['titles-stats', kind, libraryId, nodeId], queryFn: () => api<Stats>('GET', `/api/admin/titles/stats?${new URLSearchParams(scope)}`), refetchInterval: 60_000 });
  const data = list.data;
  const pages = data ? Math.max(1, Math.ceil(data.total / data.per_page)) : 1;
  // the last page's titles are gone (deleted, or a filter's): the last page there is
  useEffect(() => { if (data && !list.isPlaceholderData && page > pages) update({ page: pages > 1 ? String(pages) : '' }); }); // eslint-disable-line react-hooks/exhaustive-deps
  const c = data?.counts;
  const st = stats.data;
  const title = t(kind === 'movie' ? 'admin.nav_movies' : 'admin.nav_series');
  // VOD streams are not picked for the bulk actions
  const toggle = (it: Title) => { if (!it.stream_id) setSel((m) => { const n = new Map(m); if (n.has(it.key)) n.delete(it.key); else n.set(it.key, it); return n; }); };
  const rows = data?.titles ?? [];
  const pickable = rows.filter((r) => !r.stream_id); // VOD streams are managed under Streams › VOD streams
  const toggleAll = () => setSel((m) => {
    const n = new Map(m);
    const all = pickable.every((r) => n.has(r.key));
    for (const r of pickable) { if (all) n.delete(r.key); else n.set(r.key, r); }
    return n;
  });
  // what an action was not done for stays selected
  const done = (left: string[]) => { setSel((m) => new Map([...m].filter(([k]) => left.includes(k)))); ['titles', 'titles-stats', 'vod-libraries'].forEach((k) => qc.invalidateQueries({ queryKey: [k] })); };
  const toast = useToast();
  // the selected titles as they are now, those with a faulty file, and how many files that is
  const picked = [...sel.values()].map((x) => rows.find((r) => r.key === x.key) ?? x);
  const faulty = picked.filter((x) => x.faulty > 0);
  const faultyFiles = faulty.reduce((n, x) => n + x.faulty, 0);
  const [checking, setChecking] = useState(false);
  const checkFiles = async () => {
    setChecking(true);
    try {
      const r = await runTitleBulk(postFiles(kind, 'check_files'), faulty.map((x) => x.key));
      toast(r.failed ? t('admin.t_bulk_partial', { done: r.done, failed: r.failed, error: r.errors.join(' ') }) : t('admin.t_bulk_checking', { n: r.files }), r.failed ? 'error' : 'success');
      done(r.left);
    } catch (e) { toast((e as Error).message, 'error'); } finally { setChecking(false); }
  };
  const noTitles = <EmptyState icon={<Library />} title={t(own.length > 0 ? 'admin.t_empty_title' : kind === 'movie' ? 'admin.t_no_movie_library' : 'admin.t_no_series_library')} description={t('admin.t_empty_import')}
    action={<div className="flex flex-wrap justify-center gap-2"><Link to="/import" className={buttonClass({ variant: 'primary' })}>{t('admin.import_m3u')}</Link>
      <Link to="/libraries" className={buttonClass({ variant: 'secondary' })}>{t('admin.nav_libraries')}</Link></div>} />;
  // no library of the kind: the ways to one, unless VOD streams fill the movies
  const plain = !debounced && !res && !source && state === 'all' && !nodeId && !libraryId; // the counts follow the filters
  if (libs.data && own.length === 0 && (kind === 'series' || (plain && c !== undefined && !c['source:stream']))) {
    return <><PageHeader title={title} /><Card>{noTitles}</Card></>;
  }
  return (
    <>
      <PageHeader title={title} description={t(kind === 'movie' ? 'admin.t_movies_sub' : 'admin.t_series_sub')}
        actions={<><RefreshButton keys={['titles', 'titles-stats', 'libraries']} />
          {/* the VOD streams' own page (no menu entry since #450): what stays a stream, and its bulk actions – provider, servers */}
          {kind === 'movie' && isStaff && canSee('/vod-streams') && <Link to="/vod-streams" className={buttonClass({ variant: 'secondary' })}>{t('admin.nav_vod_streams')}</Link>}
          {canWrite && isStaff && canSee('/providers') && <Button variant="secondary" icon={<ListPlus />} onClick={() => setPick(true)}>{t('admin.pick_titles')}</Button>}
          {canWrite && <MetadataMenu kind={kind} disabled={tmdb.data !== undefined && !tmdb.data.configured} />}</>} />
      {pick && <PickFromProviderModal kind={kind} onClose={() => setPick(false)} />}
      <VodGaps />
      <MetadataProgress kind={kind} canStop={canWrite} configured={tmdb.data?.configured === true} />
      {/* only what TMDB found nothing for needs a hand: open it and pick the right title */}
      {nomatch > 0 && state !== 'nomatch' && (
        <Alert tone="warning" className="mb-4">
          <div className="flex flex-wrap items-center gap-2">
            <span className="flex-1">{t('admin.t_nomatch_notice', { n: nomatch.toLocaleString(formatLocale()) })}</span>
            <Button size="sm" onClick={() => update({ state: 'nomatch', page: '' })}>{t('admin.t_nomatch_show')}</Button>
          </div>
        </Alert>
      )}
      <div className="mb-4 grid grid-cols-2 gap-5 md:grid-cols-4">
        <StatCard icon={kind === 'movie' ? <Clapperboard /> : <Tv />} accent="orange" loading={!st} label={t(kind === 'movie' ? 'admin.nav_movies' : 'admin.nav_series')}
          value={(st?.in_library ?? 0).toLocaleString(formatLocale())} />
        {kind === 'series'
          ? <StatCard icon={<Rows3 />} accent="blue" loading={!st} label={t('admin.episodes')} value={(st?.episodes ?? 0).toLocaleString(formatLocale())} />
          : <StatCard icon={<Rows3 />} accent="blue" loading={!st} label={t('admin.t_quality')} value={`${(st?.res['2160'] ?? 0).toLocaleString(formatLocale())} 4K`}
            sub={st && `${(st.res['1080'] ?? 0).toLocaleString(formatLocale())} 1080p · ${(st.res['720'] ?? 0).toLocaleString(formatLocale())} 720p · ${(st.res['sd'] ?? 0).toLocaleString(formatLocale())} SD`} />}
        <StatCard icon={<HardDrive />} accent="teal" loading={!st} label={t('admin.size')} value={fmtBytes(st?.bytes ?? 0)} sub={st && t('admin.t_stat_files', { n: st.files.toLocaleString(formatLocale()) })} />
        <StatCard icon={<HardDrive />} accent="violet" loading={!st} label={t('admin.t_stat_servers')} value={st?.servers.length ?? 0}
          sub={st && (st.servers.map((x) => `${x.name} ${fmtBytes(x.bytes)}`).join(' · ') || '–')} />
      </div>
      {own.length > 1 && (
        <div className="mb-4 flex flex-wrap gap-2">
          {[{ id: 0, name: t('admin.filter_all') }, ...own].map((l) => (
            <button key={l.id} type="button" aria-pressed={l.id === libraryId} onClick={() => update({ library: l.id ? String(l.id) : '', page: '' })}
              className={cn('flex items-center gap-2 rounded-full border px-3 py-1.5 text-sm font-medium transition-colors',
                l.id === libraryId ? 'border-primary bg-primary-soft text-primary' : 'border-border text-text-2 hover:bg-surface-2')}>
              {kind === 'movie' ? <Clapperboard className="size-3.5" /> : <Tv className="size-3.5" />}{l.name}
            </button>
          ))}
        </div>
      )}
      <Card>
        <div className="space-y-3 border-b border-border p-3">
          <Toolbar>
            <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} className="w-full sm:w-64" />
            <Select value={res} onChange={(e) => update({ res: e.target.value, page: '' })} aria-label={t('admin.t_quality')} className="w-full sm:w-36">
              <option value="">{t('admin.t_any_quality')}</option><option value="2160">4K</option><option value="1080">1080p</option><option value="720">720p</option><option value="sd">SD</option>
              <option value="unknown">{t('admin.t_res_unknown')}</option>
            </Select>
            <Select value={source} onChange={(e) => update({ source: e.target.value, page: '' })} aria-label={t('admin.t_source')} className="w-full sm:w-44">
              <option value="">{t('admin.t_any_source')}</option>
              {SOURCES.map((s) => (
                <option key={s} value={s}>{t(`admin.t_src_${s}`)}{c?.[`source:${s}`] !== undefined ? ` (${c[`source:${s}`].toLocaleString(formatLocale())})` : ''}</option>
              ))}
            </Select>
            <div className="flex w-full items-center gap-2 sm:ml-auto sm:w-auto">
              <Select value={sort} onChange={(e) => update({ sort: e.target.value === 'added' ? '' : e.target.value, page: '' })} aria-label={t('admin.sort')} className="min-w-0 flex-1 sm:w-44">
                <option value="added">{t('admin.sort_added')}</option><option value="title">{t('admin.sort_title')}</option>
                <option value="year">{t('admin.sort_year')}</option><option value="rating">{t('admin.sort_rating')}</option>
                <option value="size">{t('admin.t_sort_size')}</option>
              </Select>
              <Segmented size="sm" value={view} onChange={(v) => { setView(v); try { localStorage.setItem('titles.view', v); } catch { /* private mode */ } }}
                options={[{ value: 'grid', label: <LayoutGrid className="size-4" aria-label={t('admin.t_view_grid')} /> }, { value: 'table', label: <List className="size-4" aria-label={t('admin.t_view_table')} /> }]} />
            </div>
          </Toolbar>
          <div className="overflow-x-auto">
            <Segmented size="sm" value={state} onChange={(v) => update({ state: v === 'all' ? '' : v, page: '' })}
              options={states.map((s) => ({ value: s, label: t(`admin.t_state_${s}`), count: c?.[s] }))} />
          </div>
        </div>
        {canWrite && rows.length > 0 && (
          <div className="flex flex-wrap items-center gap-3 border-b border-border px-4 py-2 text-xs text-text-2">
            <button type="button" className="font-medium text-primary hover:underline" onClick={toggleAll}>{pickable.length > 0 && pickable.every((r) => sel.has(r.key)) ? t('admin.t_unselect_page') : t('admin.select_page')}</button>
            {sel.size > 0 && <span>{t('admin.t_bulk_selected', { n: sel.size })}</span>}
          </div>
        )}
        <div className={view === 'grid' ? 'p-4' : ''}>
          {list.isLoading && (
            <div className="grid grid-cols-2 gap-4 p-4 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-6 xl:grid-cols-8">
              {Array.from({ length: 8 }, (_, i) => <div key={i} className="space-y-1.5"><Skeleton className="aspect-[2/3]" /><Skeleton className="h-3.5 w-3/4" /></div>)}
            </div>
          )}
          {list.isError && <Alert tone="danger" className="m-4">{(list.error as Error).message}</Alert>}
          {data && rows.length === 0 && (
            c?.all === 0 && !debounced && !res && !source ? noTitles : <EmptyState icon={<Library />} title={t('admin.no_results')} />
          )}
          {view === 'grid'
            ? <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-6 xl:grid-cols-8">
              {rows.map((it) => <Tile key={it.key} it={it} selected={sel.has(it.key)} onToggle={canWrite ? () => toggle(it) : undefined} selecting={sel.size > 0} />)}
            </div>
            : rows.length > 0 && <TableView rows={rows} sel={new Set(sel.keys())} toggle={canWrite ? (k) => { const it = rows.find((r) => r.key === k); if (it) toggle(it); } : undefined} toggleAll={toggleAll} />}
        </div>
        {data && (
          <div className="flex flex-wrap items-center justify-end gap-2 border-t border-border px-4 py-2.5 text-[13px] text-muted">
            <span>{t('admin.t_total', { n: data.total.toLocaleString(formatLocale()) })}</span>
            <Select value={perPage} onChange={(e) => { const v = Number(e.target.value); setPerPage(v); try { localStorage.setItem('titles.per_page', String(v)); } catch { /* private mode */ } update({ page: '' }); }}
              aria-label={t('admin.t_per_page')} className="w-24">
              {PER_PAGE.map((n) => <option key={n} value={n}>{n}</option>)}
            </Select>
            <span className="tabular">{page} / {pages}</span>
            <Button size="icon-sm" icon={<ChevronLeft />} aria-label={t('ui.prev_page')} disabled={page <= 1} onClick={() => update({ page: page - 1 > 1 ? String(page - 1) : '' })} />
            <Button size="icon-sm" icon={<ChevronRight />} aria-label={t('ui.next_page')} disabled={page >= pages} onClick={() => update({ page: String(page + 1) })} />
          </div>
        )}
      </Card>
      {canWrite && (
        <BulkBar count={sel.size} label={t('admin.t_bulk_selected', { n: sel.size })} clearLabel={t('admin.cancel')} onClear={() => setSel(new Map())}>
          {faulty.length > 0 && <>
            <Button size="sm" variant="ghost" icon={<FileWarning />} loading={checking} onClick={() => void checkFiles()}>{t('admin.t_bulk_check', { n: faultyFiles })}</Button>
            <Button size="sm" variant="danger" icon={<Trash2 />} onClick={() => setDeleteFiles(true)}>{t('admin.t_bulk_files', { n: faultyFiles })}</Button>
          </>}
          <Button size="sm" variant="ghost" icon={<RefreshCw />} onClick={() => setBulk('refresh')}>{t('admin.t_bulk_refresh')}</Button>
          <Button size="sm" variant="ghost" icon={<FolderTree />} onClick={() => setBulk('category')}>{t('admin.t_bulk_category')}</Button>
          <Button size="sm" variant="ghost" icon={<Server />} onClick={() => setBulk('servers')}>{t('admin.t_bulk_servers')}</Button>
          {own.length > 1 && <Button size="sm" variant="ghost" icon={<ArrowLeftRight />} onClick={() => setBulk('library')}>{t('admin.t_bulk_library')}</Button>}
          <Button size="sm" variant="danger" icon={<Trash2 />} onClick={() => setBulk('delete')}>{t('admin.t_bulk_delete')}</Button>
        </BulkBar>
      )}
      {deleteFiles && <DeleteFilesDialog kind={kind} titles={faulty} onClose={() => setDeleteFiles(false)} onDone={done} />}
      {bulk && <BulkDialog kind={kind} titles={[...sel.values()]} action={bulk} onClose={() => setBulk(null)} onDone={done} />}
    </>
  );
}

