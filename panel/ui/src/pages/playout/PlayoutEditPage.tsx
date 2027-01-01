import { useEffect, useMemo, useRef, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { ArrowDown, ArrowLeft, ArrowUp, ChevronRight, CircleCheck, CircleSlash, Clock, FileVideo, Film, FolderOpen, Images, ListVideo, Loader2, Play, Plus, ScanSearch, Settings2, Shuffle, Trash2, Tv, TriangleAlert } from 'lucide-react';
import { ServerPicker } from '../ServerPicker';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { api } from '../../lib/api';
import { useBouquets, useCategories, useLibraries, usePlayout, useSavePlayout, useVODItemPages } from '../../lib/queries';
import type { MediaInfo, PlayoutCheck, PlayoutEntry, PlayoutFolder, PlayoutItemInput, PlayoutPreview, VODEpisode, VODItem } from '../../lib/types';
import {
  Alert, Button, Card, CardBody, CardHeader, Modal, EmptyState, Field, Input, MultiSelect, PageHeader, SearchInput, Select, Skeleton, Switch, cn, errorMessage, useToast, FormBar, useLeaveGuard } from '../../components/ui';
import { Logo } from '../ChannelsPage';
import { LogoPicker } from '../LogoPicker';
import { PreviewDrawer } from '../StreamPreview';
import { Poster } from '../vod/Poster';
import { FixedTimeModal, timeLabel, type FixedTime } from './FixedTime';
import { fmtDur, slotTitle } from './PlayoutPage';

/** One programme of the loop as edited in the browser. */
interface Row {
  key: string;
  item_id: number;
  episode_id: number | null;
  kind: 'movie' | 'series' | 'file' | 'folder'; // folder: a folder just added (its files show after saving)
  file_id: number | null;
  folder: PlayoutFolder | null; // the row is (a file of) this folder
  files?: number; // folder just added: how many files
  title: string;
  year: number | null;
  season: number;
  episode: number;
  episode_title: string;
  poster: string;
  ms: number;      // duration used for the schedule
  probed: boolean;
  status: Status;  // whether it plays (pending: being checked)
  reasons: string[];
  media: MediaInfo | null;
  at: string;      // fixed time of day ('': none)
  days: number;    // its days of the week (FixedTime)
}

type Status = 'ok' | 'warn' | 'skip' | 'pending';
const statusRank: Record<Status, number> = { ok: 0, warn: 1, pending: 2, skip: 3 };

const FALLBACK = 45 * 60_000;
let seq = 0;
const key = () => `r${++seq}`;

// the key stays the same from one answer of the panel to the next: an open series stays open
const fromEntry = (e: PlayoutEntry, i: number): Row => ({
  key: `s${i}-${e.item_id}-${e.episode_id ?? 0}`, item_id: e.item_id, episode_id: e.episode_id, kind: e.kind, title: e.title,
  file_id: e.kind === 'file' || e.folder ? e.file_id : null, folder: e.folder ?? null, year: e.year, season: e.season ?? 0, episode: e.episode ?? 0,
  episode_title: e.episode_title ?? '', poster: e.poster, ms: e.duration_ms > 0 ? e.duration_ms : e.runtime_min > 0 ? e.runtime_min * 60_000 : FALLBACK, probed: e.duration_ms > 0,
  status: e.check.status, reasons: e.check.reasons, media: e.media, at: e.at ?? '', days: e.days ?? 0,
});
const fresh = { status: 'pending' as Status, reasons: [] as string[], media: null, file_id: null as number | null, folder: null as PlayoutFolder | null, at: '', days: 0 };

/** The titles to check, one item per row so that the answers match the rows. */
const toCheck = (rows: Row[]): PlayoutItemInput[] => rows.map((r) => (
  r.folder ? { folder: r.folder } : r.kind === 'file' && r.file_id ? { file_id: r.file_id } : { item_id: r.item_id, episode_id: r.episode_id }));

/** Status icon with the reasons as tooltip. */
function StatusIcon({ status, reasons, className }: { status: Status; reasons: string[]; className?: string }) {
  const { t } = useI18n();
  const title = reasons.length ? reasons.map((r) => t(`admin.check_${r}`)).join(' · ') : t(`admin.check_status_${status}`);
  const cls = cn('size-4 shrink-0', className);
  if (status === 'ok') return <span title={title}><CircleCheck className={cn(cls, 'text-success')} /></span>;
  if (status === 'warn') return <span title={title}><TriangleAlert className={cn(cls, 'text-warning')} /></span>;
  if (status === 'skip') return <span title={title}><CircleSlash className={cn(cls, 'text-danger')} /></span>;
  return <span title={title}><Loader2 className={cn(cls, 'animate-spin text-muted')} /></span>;
}

function mediaLine(m: MediaInfo | null, t: (k: string) => string) {
  if (!m?.video) return '';
  const v = m.video;
  const a = m.audio[0]; // the servers play the first track
  const codec = ({ h264: 'H.264', hevc: 'HEVC' } as Record<string, string>)[v.codec] ?? v.codec.toUpperCase();
  return [`${codec}${v.profile ? ` ${v.profile}` : ''} ${v.width}×${v.height}`, a ? `${t('admin.live_audio')}: ${a.lang || '?'} ${a.codec.toUpperCase()}` : ''].filter(Boolean).join(' · ');
}

/** Consecutive episodes of one series form a group in the list. */
interface Group { key: string; rows: Row[] }
const sameFolder = (a: PlayoutFolder | null, b: PlayoutFolder | null) =>
  !!a && !!b && a.root_id === b.root_id && a.prefix === b.prefix && a.recursive === b.recursive;
function groupRows(rows: Row[]): Group[] {
  const out: Group[] = [];
  for (const r of rows) {
    const last = out[out.length - 1];
    const l0 = last?.rows[0];
    if (l0 && r.folder && r.kind !== 'folder' && l0.kind !== 'folder' && sameFolder(l0.folder, r.folder)) last.rows.push(r); // the files of one folder
    else if (l0 && !r.folder && r.kind === 'series' && l0.kind === 'series' && !l0.folder && l0.item_id === r.item_id && l0.at === r.at && l0.days === r.days) last.rows.push(r);
    else out.push({ key: r.key, rows: [r] });
  }
  return out;
}

/** The items to save: a folder stays one item (its files are found again on every load). */
function toItems(groups: Group[]): PlayoutItemInput[] {
  return groups.flatMap((g): PlayoutItemInput[] => {
    const r0 = g.rows[0];
    if (r0.folder) return [{ folder: r0.folder }];
    return g.rows.map((r) => ({ ...(r.kind === 'file' && r.file_id ? { file_id: r.file_id } : { item_id: r.item_id, episode_id: r.episode_id }), ...(r.at ? { at: r.at, days: r.days } : {}) }));
  });
}

const folderName = (f: PlayoutFolder, rootLabel: string) => (f.prefix ? f.prefix.replace(/\/$/, '') : rootLabel);

function AddDrawer({ onAdd, onClose }: { onAdd: (rows: Row[]) => void; onClose: () => void }) {
  const { t } = useI18n();
  const libs = useLibraries();
  const toast = useToast();
  const [libraryId, setLibraryId] = useState(0);
  const lib = libraryId || libs.data?.[0]?.id || 0;
  const [q, setQ] = useState('');
  const [debounced, setDebounced] = useState('');
  useEffect(() => { const h = setTimeout(() => setDebounced(q), 250); return () => clearTimeout(h); }, [q]);
  const items = useVODItemPages(lib, debounced);
  const found = items.data?.pages.flatMap((p) => p.items);
  const [open, setOpen] = useState<{ item: VODItem; episodes: VODEpisode[] } | null>(null);
  const [busy, setBusy] = useState(0);

  const movie = (it: VODItem) => {
    onAdd([{ key: key(), item_id: it.id, episode_id: null, kind: 'movie', title: it.title, year: it.year, season: 0, episode: 0, episode_title: '', poster: it.poster, ms: it.runtime ? it.runtime * 60_000 : FALLBACK, probed: false, ...fresh }]);
    toast(t('admin.playout_added', { title: it.title }));
  };
  const episodesOf = async (it: VODItem) => {
    setBusy(it.id);
    try {
      const d = await api<{ episodes: VODEpisode[] }>('GET', `/api/admin/vod/items/${it.id}`);
      return d.episodes.filter((e) => e.files > 0 && e.season > 0).sort((a, b) => a.season - b.season || a.episode - b.episode);
    } finally { setBusy(0); }
  };
  const addEpisodes = (it: VODItem, eps: VODEpisode[]) => {
    if (!eps.length) { toast(t('admin.playout_no_episodes'), 'error'); return; }
    onAdd(eps.map((e) => ({ key: key(), item_id: it.id, episode_id: e.id, kind: 'series' as const, title: it.title, year: it.year, season: e.season, episode: e.episode, episode_title: e.title, poster: it.poster, ms: (e.runtime || it.runtime) ? (e.runtime || it.runtime) * 60_000 : FALLBACK, probed: false, ...fresh })));
    toast(t('admin.playout_added_n', { title: it.title, n: eps.length }));
  };
  const seasons = open ? [...new Set(open.episodes.map((e) => e.season))] : [];

  return (
    <Modal open onClose={onClose} width={680} title={t('admin.playout_add_titles')} description={t('admin.playout_add_sub')} footer={<Button variant="primary" onClick={onClose}>{t('admin.done')}</Button>}>
      <div className="flex gap-2">
        <Select value={lib} onChange={(e) => { setLibraryId(Number(e.target.value)); setOpen(null); }} aria-label={t('admin.library')} className="w-44">
          {(libs.data ?? []).map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}
        </Select>
        <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} className="flex-1" />
      </div>
      {open ? (
        <div className="space-y-3">
          <button type="button" onClick={() => setOpen(null)} className="flex items-center gap-1 text-sm text-muted hover:text-text"><ArrowLeft className="size-3.5" />{t('admin.back')}</button>
          <div className="flex gap-3">
            <Poster item={open.item} className="w-16 shrink-0" />
            <div className="min-w-0 flex-1">
              <div className="font-semibold text-text">{open.item.title}</div>
              <div className="text-xs text-muted">{t('admin.playout_episodes_available', { n: open.episodes.length })}</div>
              <Button size="sm" variant="primary" className="mt-2" icon={<Plus />} onClick={() => addEpisodes(open.item, open.episodes)}>{t('admin.playout_all_episodes')}</Button>
            </div>
          </div>
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
            {seasons.map((s) => {
              const eps = open.episodes.filter((e) => e.season === s);
              return <Button key={s} size="sm" icon={<Plus />} onClick={() => addEpisodes(open.item, eps)}>{t('admin.season_n', { n: s })} ({eps.length})</Button>;
            })}
          </div>
        </div>
      ) : (
        <div className="divide-y divide-border">
          {found?.length === 0 && <p className="py-4 text-sm text-muted">{t('admin.no_results')}</p>}
          {(found ?? []).map((it) => (
            <div key={it.id} className="flex items-center gap-3 py-2">
              <Poster item={it} className="w-9 shrink-0" />
              <div className="min-w-0 flex-1">
                <div className="truncate text-sm font-medium text-text">{it.title} {it.year && <span className="text-muted">({it.year})</span>}</div>
                <div className="text-xs text-muted">{it.kind === 'movie' ? (it.runtime ? `${it.runtime} min` : t('admin.movie')) : t('admin.playout_series_meta', { s: it.seasons, e: it.episodes })}{it.files === 0 && ` · ${t('admin.playout_no_file')}`}</div>
              </div>
              {it.kind === 'movie'
                ? <Button size="sm" icon={<Plus />} disabled={it.files === 0} onClick={() => movie(it)}>{t('admin.add')}</Button>
                : <Button size="sm" icon={<ChevronRight />} loading={busy === it.id} disabled={it.files === 0}
                  onClick={async () => setOpen({ item: it, episodes: await episodesOf(it) })}>{t('admin.playout_episodes')}</Button>}
            </div>
          ))}
          {items.hasNextPage && (
            <div className="flex justify-center pt-4"><Button loading={items.isFetchingNextPage} onClick={() => void items.fetchNextPage()}>{t('ui.show_more')}</Button></div>
          )}
        </div>
      )}
    </Modal>
  );
}

// ---- editor -----------------------------------------------------------------------------

export function PlayoutEditPage() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const nav = useNavigate();
  const toast = useToast();
  const params = useParams();
  const isNew = params.id === 'new';
  const id = isNew ? null : Number(params.id);
  const detail = usePlayout(id);
  const cats = useCategories();
  const bouquets = useBouquets();
  const save = useSavePlayout();

  const [rows, setRows] = useState<Row[] | null>(isNew ? [] : null);
  const [dirtyItems, setDirtyItems] = useState(false);
  const [name, setName] = useState('');
  const [logo, setLogo] = useState('');
  const [catIds, setCatIds] = useState<number[]>([]);
  const [bqIds, setBqIds] = useState<number[]>([]);
  const [checked, setChecked] = useState<PlayoutCheck | null>(null); // of the programme as edited
  const [checkError, setCheckError] = useState('');
  const [serverIds, setServerIds] = useState<number[]>([]); // #188: a new channel names its stream servers
  const [restart, setRestart] = useState(true);
  const [adding, setAdding] = useState(false);
  const [logoPick, setLogoPick] = useState(false);
  const [timing, setTiming] = useState<Group | null>(null); // its fixed time is being set
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [preview, setPreview] = useState(false);
  const [error, setError] = useState('');

  // the saved programme, until it is edited
  useEffect(() => {
    if (!detail.data || dirtyItems) return;
    setRows(detail.data.items.map(fromEntry));
    setChecked(null);
    setCheckError('');
  }, [detail.data, dirtyItems]);

  // An edited programme is checked before it is saved: the first title sets the codecs, the servers the files.
  const edited = isNew || dirtyItems;
  const leave = useLeaveGuard(isNew ? !!name.trim() || !!logo || (rows ?? []).length > 0 || catIds.length > 0 || bqIds.length > 0 : dirtyItems);
  const listKey = JSON.stringify([toCheck(rows ?? []), serverIds]);
  useEffect(() => {
    const [items, servers] = JSON.parse(listKey) as [PlayoutItemInput[], number[]];
    if (!edited || !items.length) { setChecked(null); setCheckError(''); return; }
    let current = true;
    const h = setTimeout(async () => {
      try {
        const r = await api<PlayoutPreview>('POST', '/api/admin/playout/check', { items, ...(id ? { stream_id: id } : { server_ids: servers }) });
        if (!current) return;
        setChecked(r.check);
        setCheckError('');
        setRows((all) => all && all.map((row, i) => {
          const c = r.items[i];
          return c ? { ...row, status: c.check.status, reasons: c.check.reasons, ms: c.duration_ms || row.ms, probed: c.duration_ms > 0 || row.probed } : row;
        }));
      } catch (e) {
        if (!current) return;
        setChecked(null);
        setCheckError(errorMessage(e));
        setRows((all) => all && all.map((row) => (row.status === 'pending' ? { ...row, status: 'warn', reasons: ['not_checked'] } : row)));
      }
    }, 300);
    return () => { current = false; clearTimeout(h); };
  }, [listKey, edited, id]);

  const groups = useMemo(() => groupRows(rows ?? []), [rows]);
  const playing = (rows ?? []).filter((r) => r.status !== 'skip');
  const total = playing.reduce((a, r) => a + r.ms, 0);
  const unprobed = playing.filter((r) => !r.probed).length;
  const skipped = (rows ?? []).length - playing.length;
  const ch = detail.data?.channel;
  const check = edited ? checked : ch?.check;
  const why = (list: Row[]) => [...new Set(list.filter((r) => r.status === 'skip').flatMap((r) => r.reasons))].map((r) => t(`admin.check_${r}`)).join(' · ');

  const edits = useRef(0);
  const change = (next: Row[]) => { edits.current++; setRows(next); setDirtyItems(true); };
  const moveGroup = (i: number, d: number) => {
    const g = [...groups];
    const j = i + d;
    if (j < 0 || j >= g.length) return;
    [g[i], g[j]] = [g[j], g[i]];
    change(g.flatMap((x) => x.rows));
  };
  const removeGroup = (i: number) => change(groups.filter((_, k) => k !== i).flatMap((x) => x.rows));
  const removeRow = (k: string) => change((rows ?? []).filter((r) => r.key !== k));
  const setTime = (g: Group, v: FixedTime) => {
    const keys = new Set(g.rows.map((r) => r.key));
    change((rows ?? []).map((r) => (keys.has(r.key) ? { ...r, ...v } : r)));
  };
  const shuffle = () => {
    const g = [...groups];
    for (let i = g.length - 1; i > 0; i--) { const j = Math.floor(Math.random() * (i + 1)); [g[i], g[j]] = [g[j], g[i]]; }
    change(g.flatMap((x) => x.rows));
  };

  const submit = async () => {
    setError('');
    const items = toItems(groups);
    const sent = edits.current; // changed again while it is saved: that is still to be saved
    try {
      if (isNew) {
        if (!name.trim()) { setError(t('admin.playout_name_required')); return; }
        if (!items.length) { setError(t('admin.playout_items_required')); return; }
        const r = await save.mutateAsync({ create: { name: name.trim(), logo_url: logo, category_ids: catIds, bouquet_ids: bqIds, items, server_ids: serverIds } });
        setDirtyItems(edits.current !== sent); // the page stays, with the channel as saved
        toast(t('admin.playout_created'));
        leave(() => nav(`/playout/${r.stream_id}`, { replace: true }));
      } else {
        const r = await save.mutateAsync({ id: id!, update: { items, restart } });
        if (edits.current === sent) setDirtyItems(false); // the saved programme comes back from the panel (durations, positions)
        toast(r.restarted ? t('admin.playout_saved_restarted') : t('admin.saved'));
      }
    } catch (e) { setError((e as Error).message); }
  };

  if (!isNew && !detail.data) return <><PageHeader title={t('admin.nav_playout')} /><Skeleton className="h-96" /></>;
  const zone = ch?.zone || undefined; // of the fixed times: the schedule shows the same
  const time = (v: string) => new Date(v).toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit', timeZone: zone });

  return (
    <form onSubmit={(e) => { e.preventDefault(); submit(); }}>
      <Link to="/playout" className="mb-3 inline-flex items-center gap-1 text-sm text-muted hover:text-text"><ArrowLeft className="size-3.5" />{t('admin.nav_playout')}</Link>
      <PageHeader
        title={<span className="flex items-center gap-3">{ch && <Logo url={ch.logo_url} size={36} />}<span className="truncate">{isNew ? t('admin.playout_new') : ch!.name}</span></span>}
        description={ch && <code className="text-xs">{ch.stream_slug}</code>}
        actions={<div className="flex items-center gap-2">
          {ch && <Button icon={<Settings2 />} onClick={() => nav(`/channels/${ch.stream_id}`)}>{t('admin.playout_channel_settings')}</Button>}
          {ch?.now && <Button icon={<Play />} onClick={() => setPreview(true)}>{t('admin.preview')}</Button>}
        </div>} />
      {error && <Alert tone="danger" className="mb-4">{error}</Alert>}

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-3">
        <div className="space-y-5 lg:col-span-2">
          <Card>
            <CardHeader icon={<ListVideo />} title={t('admin.playout_programme')}
              description={rows?.length ? `${t('admin.playout_titles_n', { n: rows.length })} · ${t('admin.playout_loop')} ${unprobed ? '≈ ' : ''}${fmtDur(total)}` : t('admin.playout_programme_sub')}
              actions={canWrite && <>
                {groups.length > 1 && <Button size="sm" icon={<Shuffle />} onClick={shuffle}>{t('admin.playout_shuffle')}</Button>}
                <Button size="sm" icon={<Plus />} onClick={() => setAdding(true)}>{t('admin.playout_add_titles')}</Button>
              </>} />
            {rows?.length === 0 && <EmptyState icon={<Film />} title={t('admin.playout_empty')} description={t('admin.playout_empty_desc')}
              action={canWrite && <Button variant="primary" icon={<Plus />} onClick={() => setAdding(true)}>{t('admin.playout_add_titles')}</Button>} />}
            {(skipped > 0 || checkError) && (
              <CardBody className="space-y-4 border-b border-border">
                {checkError && <Alert tone="warning" title={t('admin.check_not_checked')}>{checkError}</Alert>}
                {skipped > 0 && (
                  <Alert tone={playing.length ? 'warning' : 'danger'}
                    title={playing.length ? t('admin.playout_skip_title', { n: skipped, total: rows!.length }) : t('admin.playout_skip_all_title')}>
                    {t(playing.length ? 'admin.playout_skip_info' : 'admin.playout_skip_all')}
                  </Alert>
                )}
              </CardBody>
            )}
            <ol className="divide-y divide-border">
              {groups.map((g, i) => {
                const r0 = g.rows[0];
                const folder = r0.folder;
                const series = r0.kind === 'series' && !folder;
                const isFile = r0.kind === 'file' && !folder;
                const expandable = series || (!!folder && r0.kind !== 'folder');
                const ms = g.rows.reduce((a, r) => a + r.ms, 0);
                const out = g.rows.filter((r) => r.status === 'skip').length;
                const seasonsInGroup = [...new Set(g.rows.map((r) => r.season))];
                const title = folder ? folderName(folder, t('admin.playout_root_folder')) : r0.title;
                const meta = folder
                  ? `${t('admin.playout_folder')}${folder.recursive ? '' : ` (${t('admin.playout_folder_flat')})`} · ${t('admin.playout_files_n', { n: r0.kind === 'folder' ? r0.files ?? 0 : g.rows.length })} · `
                  : series ? `${seasonsInGroup.length > 1 ? t('admin.playout_seasons_range', { a: seasonsInGroup[0], b: seasonsInGroup[seasonsInGroup.length - 1] }) : t('admin.season_n', { n: r0.season })} · ${t('admin.playout_episodes_n', { n: g.rows.length })} · `
                  : isFile ? `${t('admin.playout_file')} · ` : `${t('admin.movie')} · `;
                return (
                  <li key={g.key}>
                    <div className="flex items-center gap-3 px-4 py-2">
                      <span className="hidden w-6 shrink-0 text-right text-xs text-muted tabular sm:block">{i + 1}</span>
                      {(() => {
                        const worst = g.rows.reduce<Status>((a, r) => (statusRank[r.status] > statusRank[a] ? r.status : a), 'ok');
                        return <StatusIcon status={worst} reasons={[...new Set(g.rows.flatMap((r) => r.reasons))]} />;
                      })()}
                      {folder || isFile
                        ? <span className="grid size-8 w-8 shrink-0 place-items-center rounded bg-surface-2 text-muted">{folder ? <FolderOpen className="size-4" /> : <FileVideo className="size-4" />}</span>
                        : <Poster item={{ poster: r0.poster, title: r0.title }} className="w-8 shrink-0" />}
                      <button type="button" disabled={!expandable} onClick={() => setExpanded((x) => ({ ...x, [g.key]: !x[g.key] }))} className="min-w-0 flex-1 text-left">
                        <div className="flex items-center gap-1.5 truncate text-sm font-medium text-text">
                          {expandable && <ChevronRight className={cn('size-3.5 shrink-0 text-muted transition-transform', expanded[g.key] && 'rotate-90')} />}
                          {title}{!series && !folder && !isFile && r0.year && <span className="text-muted">({r0.year})</span>}
                        </div>
                        <div className="text-xs text-muted">
                          {meta}
                          {g.rows.some((r) => !r.probed) && '≈ '}{fmtDur(ms)}
                          {!series && r0.media && <span className="ml-1 hidden sm:inline">· {mediaLine(r0.media, t)}</span>}
                        </div>
                        {r0.at && <div className="text-xs text-primary">{timeLabel(r0, lang, t)}</div>}
                        {out > 0 && <div className="text-xs text-danger">{g.rows.length > 1 ? t('admin.playout_group_skipped', { n: out, why: why(g.rows) }) : t('admin.playout_title_skipped', { why: why(g.rows) })}</div>}
                      </button>
                      {canWrite && <div className="flex shrink-0 gap-0.5">
                        {!folder && <Button size="icon-sm" variant="ghost" icon={<Clock />} aria-label={t('admin.playout_time')} title={t('admin.playout_time')} onClick={() => setTiming(g)} />}
                        <Button size="icon-sm" variant="ghost" icon={<ArrowUp />} aria-label={t('admin.move_up')} disabled={i === 0} onClick={() => moveGroup(i, -1)} />
                        <Button size="icon-sm" variant="ghost" icon={<ArrowDown />} aria-label={t('admin.move_down')} disabled={i === groups.length - 1} onClick={() => moveGroup(i, 1)} />
                        <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.remove')} onClick={() => removeGroup(i)} />
                      </div>}
                    </div>
                    {expandable && expanded[g.key] && (
                      <ul className="mb-2 ml-[4.5rem] mr-4 max-h-96 divide-y divide-border overflow-y-auto rounded-md border border-border">
                        {g.rows.map((r) => (
                          <li key={r.key} className="flex items-center gap-2 px-3 py-1.5 text-[13px]">
                            <StatusIcon status={r.status} reasons={r.reasons} className="size-3.5" />
                            {folder
                              ? <span className="min-w-0 flex-1 truncate text-text-2">{r.title}</span>
                              : <><span className="w-14 shrink-0 font-mono text-xs text-muted">S{String(r.season).padStart(2, '0')}E{String(r.episode).padStart(2, '0')}</span>
                                <span className="min-w-0 flex-1 truncate text-text-2">{r.episode_title}</span></>}
                            <span className="shrink-0 text-xs text-muted">{r.probed ? '' : '≈ '}{fmtDur(r.ms)}</span>
                            {/* a folder plays all its files: they are not removed one by one */}
                            {canWrite && !folder && <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.remove')} onClick={() => removeRow(r.key)} />}
                          </li>
                        ))}
                      </ul>
                    )}
                  </li>
                );
              })}
            </ol>
            {!isNew && dirtyItems && (
              <CardBody className="border-t border-border">
                <Switch checked={restart} onChange={setRestart} label={t('admin.playout_restart')} description={t('admin.playout_restart_desc')} />
              </CardBody>
            )}
          </Card>
        </div>

        <div className="space-y-5">
          {isNew && (
            <Card>
              <CardHeader icon={<Tv />} title={t('admin.playout_channel')} />
              <CardBody className="space-y-4">
                <Field label={t('admin.name')} required>{(fid) => <Input id={fid} value={name} onChange={(e) => setName(e.target.value)} placeholder={t('admin.playout_name_placeholder')} required />}</Field>
                <Field label={t('admin.f_logo')}>
                  {() => <div className="flex items-center gap-2"><Logo url={logo} size={36} /><Button size="sm" icon={<Images />} onClick={() => setLogoPick(true)} disabled={!name.trim()}>{t('admin.choose_logo')}</Button></div>}
                </Field>
                <Field label={t('admin.sp_label')}>{() => <ServerPicker value={serverIds} onChange={setServerIds} />}</Field>
                <Field label={t('admin.f_categories')} hint={t('admin.playout_category_hint')}>
                  {() => <MultiSelect options={(cats.data ?? []).filter((c) => c.category_type === 'live').map((c) => ({ id: c.id, label: c.name }))} value={catIds} onChange={setCatIds} />}
                </Field>
                <Field label={t('admin.nav_bouquets')} hint={t('admin.playout_bouquet_hint')}>
                  {() => <MultiSelect options={(bouquets.data ?? []).map((b) => ({ id: b.id, label: b.name }))} value={bqIds} onChange={setBqIds} />}
                </Field>
              </CardBody>
            </Card>
          )}

          {check && !!rows?.length && (
            <Card>
              <CardHeader icon={<ScanSearch />} title={t('admin.playout_check')} description={t('admin.playout_check_sub')} />
              <CardBody className="space-y-3 text-[13px]">
                <div className="grid grid-cols-3 gap-2 text-center">
                  {([['ok', 'text-success'], ['warn', 'text-warning'], ['skip', 'text-danger']] as const).map(([k, cls]) => (
                    <div key={k} className="rounded-md bg-surface-2 py-2">
                      <div className={cn('text-lg font-semibold tabular', cls)}>{check[k]}</div>
                      <div className="text-[11px] text-muted">{t(`admin.check_status_${k}`)}</div>
                    </div>
                  ))}
                </div>
                {Object.keys(check.reasons).length > 0 && (
                  <ul className="space-y-1">
                    {Object.entries(check.reasons).map(([r, n]) => (
                      <li key={r} className="flex justify-between gap-2"><span className="text-text-2">{t(`admin.check_${r}`)}</span><span className="text-muted tabular">{n}×</span></li>
                    ))}
                  </ul>
                )}
                {check.formats.length > 0 && (
                  <div>
                    <div className="mb-1 text-xs font-medium text-muted">{t('admin.playout_formats')}</div>
                    {check.formats.map((f) => <div key={f.label} className="flex justify-between gap-2 text-xs"><span className="text-text-2">{f.label}</span><span className="text-muted tabular">{f.count}×</span></div>)}
                  </div>
                )}
              </CardBody>
            </Card>
          )}

          {detail.data && detail.data.schedule.length > 0 && (
            <Card>
              <CardHeader icon={<Clock />} title={t('admin.playout_schedule')} description={zone ? `${t('admin.playout_schedule_sub')} (${zone})` : t('admin.playout_schedule_sub')} />
              <ul className="divide-y divide-border">
                {detail.data.schedule.slice(0, 15).map((s, i) => (
                  <li key={s.start} className={cn('flex gap-3 px-4 py-1.5 text-[13px]', i === 0 && 'bg-primary-soft')}>
                    <span className={cn('min-w-11 shrink-0 whitespace-nowrap tabular', i === 0 ? 'font-semibold text-primary' : 'text-muted')}>{time(s.start)}</span>
                    <span className="min-w-0 flex-1 truncate text-text-2">{slotTitle(s)}</span>
                  </li>
                ))}
              </ul>
            </Card>
          )}
        </div>
      </div>

      {adding && <AddDrawer onClose={() => setAdding(false)} onAdd={(r) => change([...(rows ?? []), ...r])} />}
      {timing && <FixedTimeModal title={timing.rows[0].title} several={timing.rows.length > 1} value={timing.rows[0]} onSave={(v) => setTime(timing, v)} onClose={() => setTiming(null)} />}
      {logoPick && <LogoPicker channelName={name} current={logo} onPick={(u) => { setLogo(u); setLogoPick(false); }} onClose={() => setLogoPick(false)} />}
      {preview && ch && <PreviewDrawer stream={{ id: ch.stream_id, name: ch.name, stream_slug: ch.stream_slug }} onClose={() => setPreview(false)} />}
      {canWrite && <FormBar dirty={!isNew && dirtyItems} onCancel={() => nav('/playout')} saving={save.isPending}
        disabled={!isNew && !dirtyItems} saveLabel={isNew ? t('admin.create') : t('admin.save')} />}
    </form>
  );
}
