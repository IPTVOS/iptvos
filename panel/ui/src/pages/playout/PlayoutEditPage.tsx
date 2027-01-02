import { useEffect, useMemo, useRef, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { ArrowDown, ArrowLeft, ArrowUp, ChevronRight, CircleCheck, CircleSlash, Clock, FileVideo, Film, FolderOpen, Images, ListVideo, Loader2, Play, Plus, ScanSearch, Settings2, Shuffle, SlidersHorizontal, Trash2, Tv, TriangleAlert } from 'lucide-react';
import { ServerPicker } from '../ServerPicker';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { api } from '../../lib/api';
import { useBouquets, useCategories, useLibraries, usePlayout, usePlayoutSources, useSavePlayout, useVODItemPages } from '../../lib/queries';
import { fmtBytes } from '../../lib/format';
import type { MediaInfo, PlayoutCheck, PlayoutDetail, PlayoutEntry, PlayoutFolder, PlayoutItemInput, PlayoutMix, PlayoutOptions, PlayoutPreview, PlayoutSetInput, VODEpisode, VODItem } from '../../lib/types';
import {
  Alert, Button, Card, CardBody, CardHeader, Modal, EmptyState, Field, Input, MultiSelect, PageHeader, SearchInput, Segmented, Select, Skeleton, Switch, cn, errorMessage, useToast, FormBar, useLeaveGuard } from '../../components/ui';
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
  kind: 'movie' | 'series' | 'file' | 'folder' | 'set'; // folder: a folder just added (its files show after saving); set: a set without its titles (just added, or empty)
  file_id: number | null;
  folder: PlayoutFolder | null; // the row is (a file of) this folder
  files?: number; // folder just added: how many files
  set: RowSet | null; // the row is (a title of) this set
  titles?: number;    // set just added: how many titles it has now
  percent: number;    // how far its prepared copy is (reason preparing)
  audio: number;      // the audio track that plays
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

/** A Watch Folder, a series or a category as a whole; id: it is saved. */
type RowSet = PlayoutSetInput & { id?: number; label: string; left_out?: number; adult_out?: number };
const setInput = (s: RowSet): PlayoutSetInput => ({
  kind: s.kind, sort: s.sort,
  ...(s.kind === 'folder' ? { watch_folder: s.watch_folder, dir: s.dir ?? '', recursive: s.recursive ?? true } : {}),
  ...(s.kind === 'series' ? { item_id: s.item_id, season: s.season ?? 0 } : {}),
  ...(s.kind === 'category' ? { category_id: s.category_id } : {}),
});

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
  set: e.set ?? null, percent: e.check.percent ?? 0, audio: e.check.audio_index ?? 0,
});
const fresh = { status: 'pending' as Status, reasons: [] as string[], media: null, file_id: null as number | null, folder: null as PlayoutFolder | null, at: '', days: 0,
  set: null as RowSet | null, percent: 0, audio: 0 };
const setRow = (set: RowSet, titles: number, at = '', days = 0): Row => ({
  key: key(), item_id: 0, episode_id: null, kind: 'set', title: set.label, year: null, season: 0, episode: 0, episode_title: '', poster: '', ms: 0, probed: true,
  ...fresh, set, titles, at, days });

/** The saved list as rows; a set without a title now stays in the list as itself. */
function rowsOf(d: PlayoutDetail): Row[] {
  const rows = d.items.map(fromEntry);
  for (const s of (d.sets ?? []).filter((x) => x.titles === 0).reverse().sort((a, b) => b.position - a.position)) { // from the last one, also of several at one place
    rows.splice(Math.min(s.position, rows.length), 0, { ...setRow(s, 0, s.at, s.days), key: `set${s.id}`, status: 'skip', reasons: ['no_titles'] });
  }
  return rows;
}

/** It joins by itself: its copy is being made, or its file is still being looked at. */
const waits = (r: Row) => r.kind !== 'set' && (r.reasons.includes('preparing') || r.reasons.includes('checking'));
/** A set without a title says so itself: it is no title that does not play. */
const emptySet = (r: Row) => r.kind === 'set' && r.reasons.includes('no_titles');

/** The titles to check, one item per row so that the answers match the rows. */
const toCheck = (rows: Row[]): PlayoutItemInput[] => rows.map((r) => (
  r.kind === 'set' && r.set ? { set: setInput(r.set) } : r.folder ? { folder: r.folder } : r.kind === 'file' && r.file_id ? { file_id: r.file_id } : { item_id: r.item_id, episode_id: r.episode_id }));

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

function mediaLine(m: MediaInfo | null, t: (k: string) => string, track = 0) {
  if (!m?.video) return '';
  const v = m.video;
  const a = m.audio[track] ?? m.audio[0]; // the track that plays: the first, or the one in the channel's language
  const codec = ({ h264: 'H.264', hevc: 'HEVC' } as Record<string, string>)[v.codec] ?? v.codec.toUpperCase();
  return [`${codec}${v.profile ? ` ${v.profile}` : ''} ${v.width}×${v.height}`, a ? `${t('admin.live_audio')}: ${a.lang || '?'} ${a.codec.toUpperCase()}` : ''].filter(Boolean).join(' · ');
}

/** Consecutive episodes of one series form a group in the list. */
interface Group { key: string; rows: Row[] }
const sameFolder = (a: PlayoutFolder | null, b: PlayoutFolder | null) =>
  !!a && !!b && a.root_id === b.root_id && a.prefix === b.prefix && a.recursive === b.recursive;
const sameSet = (a: RowSet | null, b: RowSet | null) => !!a && !!b && a.id !== undefined && a.id === b.id;
function groupRows(rows: Row[]): Group[] {
  const out: Group[] = [];
  for (const r of rows) {
    const last = out[out.length - 1];
    const l0 = last?.rows[0];
    if (l0 && r.kind !== 'set' && l0.kind !== 'set' && sameSet(l0.set, r.set)) last.rows.push(r); // the titles of one set
    else if (r.set || l0?.set) out.push({ key: r.key, rows: [r] });
    else if (l0 && r.folder && r.kind !== 'folder' && l0.kind !== 'folder' && sameFolder(l0.folder, r.folder)) last.rows.push(r); // the files of one folder
    else if (l0 && !r.folder && r.kind === 'series' && l0.kind === 'series' && !l0.folder && l0.item_id === r.item_id && l0.at === r.at && l0.days === r.days) last.rows.push(r);
    else out.push({ key: r.key, rows: [r] });
  }
  return out;
}

/** The items to save: a set or a folder stays one item (its titles are found again by the panel). */
function toItems(groups: Group[]): PlayoutItemInput[] {
  return groups.flatMap((g): PlayoutItemInput[] => {
    const r0 = g.rows[0];
    if (r0.set) return [{ set: setInput(r0.set), ...(r0.at ? { at: r0.at, days: r0.days } : {}) }];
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
  const [tab, setTab] = useState<'titles' | 'folder' | 'category'>('titles');
  const sources = usePlayoutSources(tab !== 'titles');
  const [folderId, setFolderId] = useState(0);
  const [dir, setDir] = useState('');
  const [deep, setDeep] = useState(true);
  const [catId, setCatId] = useState(0);
  const [sort, setSort] = useState<PlayoutSetInput['sort']>('name');
  const folder = sources.data?.folders.find((f) => f.id === folderId) ?? sources.data?.folders[0];
  const cat = sources.data?.categories.find((c) => c.id === catId) ?? sources.data?.categories[0];
  const addSet = (set: RowSet, titles: number) => {
    onAdd([setRow(set, titles)]);
    toast(t('admin.playout_added', { title: set.label }));
  };
  const order = (
    <Field label={t('admin.playout_sort')}>
      {(fid) => <Select id={fid} value={sort} onChange={(e) => setSort(e.target.value as PlayoutSetInput['sort'])}>
        {(['name', 'random', 'newest'] as const).map((o) => <option key={o} value={o}>{t(`admin.playout_sort_${o}`)}</option>)}
      </Select>}
    </Field>
  );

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
      <Segmented value={tab} onChange={setTab} options={[
        { value: 'titles', label: t('admin.playout_tab_titles') }, { value: 'folder', label: t('admin.playout_tab_folder') }, { value: 'category', label: t('admin.playout_tab_category') }]} />
      {tab === 'titles' && <div className="flex gap-2">
        <Select value={lib} onChange={(e) => { setLibraryId(Number(e.target.value)); setOpen(null); }} aria-label={t('admin.library')} className="w-44">
          {(libs.data ?? []).map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}
        </Select>
        <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} className="flex-1" />
      </div>}
      {tab === 'folder' ? (
        <div className="space-y-4">
          <p className="text-sm text-muted">{t('admin.playout_folder_sub')}</p>
          {sources.data && !folder ? <p className="text-sm text-muted">{t('admin.playout_folder_none')}</p> : folder && <>
            <Field label={t('admin.playout_watch_folder')}>
              {(fid) => <Select id={fid} value={folder.id} onChange={(e) => { setFolderId(Number(e.target.value)); setDir(''); }}>
                {sources.data!.folders.map((f) => <option key={f.id} value={f.id}>{f.label} ({t('admin.playout_titles_n', { n: f.titles })})</option>)}
              </Select>}
            </Field>
            {folder.dirs.length > 0 && <>
              <Field label={t('admin.playout_dir')}>
                {(fid) => <Select id={fid} value={dir} onChange={(e) => setDir(e.target.value)}>
                  <option value="">{t('admin.playout_dir_all')}</option>
                  {folder.dirs.map((d) => <option key={d} value={d}>{d}</option>)}
                </Select>}
              </Field>
              <Switch checked={deep} onChange={setDeep} label={t('admin.playout_dir_deep')} />
            </>}
            {order}
            <Button variant="primary" icon={<Plus />} onClick={() => addSet({ kind: 'folder', watch_folder: folder.id, dir, recursive: deep, sort,
              label: dir ? `${folder.label}/${dir.replace(/\/$/, '')}` : folder.label }, dir ? 0 : folder.titles)}>{t('admin.playout_add_folder')}</Button>
          </>}
        </div>
      ) : tab === 'category' ? (
        <div className="space-y-4">
          <p className="text-sm text-muted">{t('admin.playout_category_sub')}</p>
          {sources.data && !cat ? <p className="text-sm text-muted">{t('admin.playout_category_none')}</p> : cat && <>
            <Field label={t('admin.playout_tab_category')} hint={cat.is_adult ? t('admin.playout_category_adult') : undefined}>
              {(fid) => <Select id={fid} value={cat.id} onChange={(e) => setCatId(Number(e.target.value))}>
                {sources.data!.categories.map((c) => <option key={c.id} value={c.id}>{c.name}{c.is_adult ? ' 18+' : ''} ({t('admin.playout_titles_n', { n: c.titles })})</option>)}
              </Select>}
            </Field>
            {order}
            <Button variant="primary" icon={<Plus />} onClick={() => addSet({ kind: 'category', category_id: cat.id, sort, label: cat.name }, cat.titles)}>{t('admin.playout_add_category')}</Button>
          </>}
        </div>
      ) : open ? (
        <div className="space-y-3">
          <button type="button" onClick={() => setOpen(null)} className="flex items-center gap-1 text-sm text-muted hover:text-text"><ArrowLeft className="size-3.5" />{t('admin.back')}</button>
          <div className="flex gap-3">
            <Poster item={open.item} className="w-16 shrink-0" />
            <div className="min-w-0 flex-1">
              <div className="font-semibold text-text">{open.item.title}</div>
              <div className="text-xs text-muted">{t('admin.playout_episodes_available', { n: open.episodes.length })}</div>
              <div className="mt-2 flex flex-wrap gap-2">
                <Button size="sm" variant="primary" icon={<Plus />} onClick={() => addSet({ kind: 'series', item_id: open.item.id, sort: 'name', label: open.item.title }, open.episodes.length)}>{t('admin.playout_whole_series')}</Button>
                <Button size="sm" icon={<Plus />} onClick={() => addEpisodes(open.item, open.episodes)}>{t('admin.playout_all_episodes')}</Button>
              </div>
              <div className="mt-1 text-xs text-muted">{t('admin.playout_whole_series_hint')}</div>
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
  const [opts, setOpts] = useState<PlayoutOptions>({ format: isNew ? 'auto' : '', audio_lang: '', audio_lang2: '', shuffle: false });
  const [dirtyOpts, setDirtyOpts] = useState(false);
  const [checkedMix, setCheckedMix] = useState<PlayoutMix | null>(null); // of the programme and settings as edited
  const [adding, setAdding] = useState(false);
  const [logoPick, setLogoPick] = useState(false);
  const [timing, setTiming] = useState<Group | null>(null); // its fixed time is being set
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [preview, setPreview] = useState(false);
  const [error, setError] = useState('');
  const [seen, setSeen] = useState<number | undefined>(); // the saves the programme shown here has: somebody else's refuses ours

  // the saved programme, until it is edited
  useEffect(() => {
    if (!detail.data || dirtyItems || dirtyOpts) return;
    setRows(rowsOf(detail.data));
    setSeen(detail.data.channel.edits);
    const c = detail.data.channel;
    setOpts({ format: c.format ?? '', audio_lang: c.audio_lang ?? '', audio_lang2: c.audio_lang2 ?? '', shuffle: !!c.shuffle });
    setChecked(null);
    setCheckedMix(null);
    setCheckError('');
  }, [detail.data, dirtyItems, dirtyOpts]);

  // An edited programme is checked before it is saved: the first title sets the codecs, the servers the files.
  const edited = isNew || dirtyItems || dirtyOpts;
  const leave = useLeaveGuard(isNew ? !!name.trim() || !!logo || (rows ?? []).length > 0 || catIds.length > 0 || bqIds.length > 0 : dirtyItems || dirtyOpts);
  const listKey = JSON.stringify([toCheck(rows ?? []), serverIds, opts, catIds]);
  useEffect(() => {
    const [items, servers, settings, categories] = JSON.parse(listKey) as [PlayoutItemInput[], number[], PlayoutOptions, number[]];
    if (!edited || !items.length) { setChecked(null); setCheckedMix(null); setCheckError(''); return; }
    let current = true;
    const h = setTimeout(async () => {
      try {
        const r = await api<PlayoutPreview>('POST', '/api/admin/playout/check', { items, ...settings, ...(id ? { stream_id: id } : { server_ids: servers, category_ids: categories }) });
        if (!current) return;
        setChecked(r.check);
        setCheckedMix(r.mix ?? null);
        setCheckError('');
        setRows((all) => all && all.map((row, i) => {
          const c = r.items[i];
          if (!c) return row;
          const next = { ...row, status: c.check.status, reasons: c.check.reasons, percent: c.check.percent ?? 0, audio: c.check.audio_index ?? 0 };
          return row.kind === 'set' && row.set ? { ...next, titles: c.titles ?? 0, ms: c.duration_ms, set: { ...row.set, adult_out: c.adult_out ?? 0 } } : { ...next, ms: c.duration_ms || row.ms, probed: c.duration_ms > 0 || row.probed };
        }));
      } catch (e) {
        if (!current) return;
        setChecked(null);
        setCheckedMix(null);
        setCheckError(errorMessage(e));
        setRows((all) => all && all.map((row) => (row.status === 'pending' ? { ...row, status: 'warn', reasons: ['not_checked'] } : row)));
      }
    }, 300);
    return () => { current = false; clearTimeout(h); };
  }, [listKey, edited, id]);

  const edits = useRef(0);
  const groups = useMemo(() => groupRows(rows ?? []), [rows]);
  const playing = (rows ?? []).filter((r) => r.status !== 'skip');
  const total = playing.reduce((a, r) => a + r.ms, 0);
  const unprobed = playing.filter((r) => !r.probed).length;
  const preparing = (rows ?? []).filter((r) => r.kind !== 'set' && r.reasons.includes('preparing')).length; // they play once their copy is ready
  const waiting = (rows ?? []).filter(waits).length;
  const skipped = (rows ?? []).filter((r) => r.status === 'skip' && !waits(r) && (!emptySet(r) || rows!.every((x) => x.status === 'skip'))).length;
  const titles = (rows ?? []).reduce((a, r) => a + (r.kind === 'set' ? r.titles ?? 0 : 1), 0);
  const ch = detail.data?.channel;
  const check = edited ? checked : ch?.check;
  const mix = edited ? checkedMix : ch?.mix ?? null;
  const setOpt = (v: Partial<PlayoutOptions>) => { edits.current++; setOpts((o) => ({ ...o, ...v })); setDirtyOpts(true); };
  const langName = (code: string) => { try { return new Intl.DisplayNames([lang], { type: 'language' }).of(code) ?? code; } catch { return code; } };
  const formatName = (f: string) => f.split('/').filter(Boolean).map((c) => ({ h264: 'H.264', hevc: 'HEVC', eac3: 'E-AC-3', ac3: 'AC-3' } as Record<string, string>)[c] ?? c.toUpperCase()).join(' / ');
  const why = (list: Row[]) => [...new Set(list.filter((r) => r.status === 'skip').flatMap((r) => r.reasons))].map((r) => t(`admin.check_${r}`)).join(' · ');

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
        const r = await save.mutateAsync({ create: { name: name.trim(), logo_url: logo, category_ids: catIds, bouquet_ids: bqIds, items, server_ids: serverIds, ...opts } });
        setDirtyItems(edits.current !== sent); // the page stays, with the channel as saved
        setDirtyOpts(edits.current !== sent);
        toast(t('admin.playout_created'));
        leave(() => nav(`/playout/${r.stream_id}`, { replace: true }));
      } else {
        const r = await save.mutateAsync({ id: id!, update: { ...(dirtyItems ? { items } : {}), edits: seen, restart: dirtyItems && restart, ...opts } });
        setSeen((n) => (n === undefined ? n : n + 1)); // ours: what was changed meanwhile is saved on top of it
        if (edits.current === sent) { setDirtyItems(false); setDirtyOpts(false); } // the saved programme comes back from the panel (durations, positions)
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
              description={rows?.length ? `${t('admin.playout_titles_n', { n: titles })} · ${t('admin.playout_loop')} ${unprobed ? '≈ ' : ''}${fmtDur(total)}` : t('admin.playout_programme_sub')}
              actions={canWrite && <>
                {groups.length > 1 && <Button size="sm" icon={<Shuffle />} onClick={shuffle}>{t('admin.playout_shuffle')}</Button>}
                <Button size="sm" icon={<Plus />} onClick={() => setAdding(true)}>{t('admin.playout_add_titles')}</Button>
              </>} />
            {rows?.length === 0 && <EmptyState icon={<Film />} title={t('admin.playout_empty')} description={t('admin.playout_empty_desc')}
              action={canWrite && <Button variant="primary" icon={<Plus />} onClick={() => setAdding(true)}>{t('admin.playout_add_titles')}</Button>} />}
            {(skipped > 0 || preparing > 0 || checkError) && (
              <CardBody className="space-y-4 border-b border-border">
                {checkError && <Alert tone="warning" title={t('admin.check_not_checked')}>{checkError}</Alert>}
                {preparing > 0 && <Alert tone="info" title={t('admin.playout_preparing_title', { n: preparing })}>{t('admin.playout_preparing_info')}</Alert>}
                {skipped > 0 && (
                  <Alert tone={playing.length || waiting ? 'warning' : 'danger'}
                    title={playing.length || waiting ? t('admin.playout_skip_title', { n: skipped, total: rows!.length }) : t('admin.playout_skip_all_title')}>
                    {t(playing.length || waiting ? 'admin.playout_skip_info_mix' : 'admin.playout_skip_all')}
                  </Alert>
                )}
              </CardBody>
            )}
            <ol className="divide-y divide-border">
              {groups.map((g, i) => {
                const r0 = g.rows[0];
                const folder = r0.folder;
                const set = r0.set;
                const series = r0.kind === 'series' && !folder && !set;
                const isFile = r0.kind === 'file' && !folder;
                const expandable = series || (!!folder && r0.kind !== 'folder') || (!!set && r0.kind !== 'set');
                const ms = g.rows.reduce((a, r) => a + r.ms, 0);
                const prep = g.rows.filter((r) => r.kind !== 'set' && r.reasons.includes('preparing'));
                const look = g.rows.filter((r) => r.kind !== 'set' && r.reasons.includes('checking')).length;
                const out = g.rows.filter((r) => r.status === 'skip' && !waits(r)).length;
                const seasonsInGroup = [...new Set(g.rows.map((r) => r.season))];
                const title = set ? set.label : folder ? folderName(folder, t('admin.playout_root_folder')) : r0.title;
                const meta = set
                  ? `${t(`admin.playout_set_${set.kind}`)} · ${t(`admin.playout_sort_${set.sort}`)} · ${t('admin.playout_titles_n', { n: r0.kind === 'set' ? r0.titles ?? 0 : g.rows.length })} · `
                  : folder
                  ? `${t('admin.playout_folder')}${folder.recursive ? '' : ` (${t('admin.playout_folder_flat')})`} · ${t('admin.playout_files_n', { n: r0.kind === 'folder' ? r0.files ?? 0 : g.rows.length })} · `
                  : series ? `${seasonsInGroup.length > 1 ? t('admin.playout_seasons_range', { a: seasonsInGroup[0], b: seasonsInGroup[seasonsInGroup.length - 1] }) : t('admin.season_n', { n: r0.season })} · ${t('admin.playout_episodes_n', { n: g.rows.length })} · `
                  : isFile ? `${t('admin.playout_file')} · ` : `${t('admin.movie')} · `;
                return (
                  <li key={g.key}>
                    <div className="flex items-center gap-3 px-4 py-2">
                      <span className="hidden w-6 shrink-0 text-right text-xs text-muted tabular sm:block">{i + 1}</span>
                      {(() => {
                        const worst = g.rows.reduce<Status>((a, r) => (statusRank[r.status] > statusRank[a] ? r.status : a), 'ok');
                        return <StatusIcon status={worst === 'skip' && out === 0 ? 'pending' : worst} reasons={[...new Set(g.rows.flatMap((r) => r.reasons))]} />;
                      })()}
                      {set || folder || isFile
                        ? <span className="grid size-8 w-8 shrink-0 place-items-center rounded bg-surface-2 text-muted">{set || folder ? <FolderOpen className="size-4" /> : <FileVideo className="size-4" />}</span>
                        : <Poster item={{ poster: r0.poster, title: r0.title }} className="w-8 shrink-0" />}
                      <button type="button" disabled={!expandable} onClick={() => setExpanded((x) => ({ ...x, [g.key]: !x[g.key] }))} className="min-w-0 flex-1 text-left">
                        <div className="flex items-center gap-1.5 truncate text-sm font-medium text-text">
                          {expandable && <ChevronRight className={cn('size-3.5 shrink-0 text-muted transition-transform', expanded[g.key] && 'rotate-90')} />}
                          <span className="truncate">{title}</span>{!series && !folder && !isFile && !set && r0.year && <span className="text-muted">({r0.year})</span>}
                        </div>
                        <div className="text-xs text-muted">
                          {r0.kind === 'set' && !ms ? meta.replace(/ · $/, '') : meta}
                          {(r0.kind !== 'set' || ms > 0) && <>{g.rows.some((r) => !r.probed) && '≈ '}{fmtDur(ms)}</>}
                          {!series && !set && r0.media && <span className="ml-1 hidden sm:inline">· {mediaLine(r0.media, t, r0.audio)}</span>}
                        </div>
                        {r0.at && <div className="text-xs text-primary">{timeLabel(r0, lang, t)}</div>}
                        {!!set?.left_out && <div className="text-xs text-warning">{t('admin.playout_set_left_out', { n: set.left_out })}</div>}
                        {!!set?.adult_out && <div className="text-xs text-warning">{t('admin.playout_set_adult_out', { n: set.adult_out })}</div>}
                        {look > 0 && <div className="text-xs text-muted">{t('admin.check_checking')}{g.rows.length > 1 && ` · ${look}×`}</div>}
                        {prep.length > 0 && <div className="text-xs text-muted">{g.rows.length > 1 ? t('admin.playout_preparing_n', { n: prep.length }) : t('admin.playout_preparing', { n: prep[0].percent })}</div>}
                        {out > 0 && <div className="text-xs text-danger">{g.rows.length > 1 ? t('admin.playout_group_skipped', { n: out, why: why(g.rows.filter((r) => !waits(r))) }) : t('admin.playout_title_skipped', { why: why(g.rows) })}</div>}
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
                            <StatusIcon status={waits(r) ? 'pending' : r.status} reasons={r.reasons} className="size-3.5" />
                            {folder || (set && !r.episode_id)
                              ? <span className="min-w-0 flex-1 truncate text-text-2">{r.title}</span>
                              : set && set.kind !== 'series'
                              ? <span className="min-w-0 flex-1 truncate text-text-2">{r.title} · S{String(r.season).padStart(2, '0')}E{String(r.episode).padStart(2, '0')}</span>
                              : <><span className="w-14 shrink-0 font-mono text-xs text-muted">S{String(r.season).padStart(2, '0')}E{String(r.episode).padStart(2, '0')}</span>
                                <span className="min-w-0 flex-1 truncate text-text-2">{r.episode_title}</span></>}
                            <span className="shrink-0 text-xs text-muted">{r.reasons.includes('preparing') ? `${r.percent} % · ` : ''}{r.probed ? '' : '≈ '}{fmtDur(r.ms)}</span>
                            {/* a folder or a set plays all its titles: they are not removed one by one */}
                            {canWrite && !folder && !set && <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.remove')} onClick={() => removeRow(r.key)} />}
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
                <Switch checked={restart} onChange={setRestart} label={t('admin.playout_restart')} description={t('admin.playout_restart_keeps')} />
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

          <Card>
            <CardHeader icon={<SlidersHorizontal />} title={t('admin.playout_playback')} description={t('admin.playout_playback_sub')} />
            <CardBody className="space-y-4">
              {(() => {
                const choices = mix?.choices ?? [];
                const picked = choices.find((c) => c.format === (opts.format === 'auto' ? mix?.common : opts.format));
                const hint = opts.format === ''
                  ? <>{t('admin.playout_format_first_hint')}{choices.length > 1 && choices[0].copies > 0 && mix?.can_copy && ` ${t('admin.playout_format_would', { format: formatName(choices[0].format), n: choices[0].copies, size: fmtBytes(choices[0].copy_bytes) })}`}</>
                  : !mix ? t('admin.playout_format_hint')
                  : !mix.can_copy ? <span className="text-warning">{t('admin.playout_format_old_server')}</span>
                  : <>
                    {picked && picked.copies > 0 ? t('admin.playout_format_copies', { n: picked.copies, size: fmtBytes(picked.copy_bytes) }) : t('admin.playout_format_no_copies')}
                    {!!picked?.left_out && ` ${t('admin.playout_format_left_out', { n: picked.left_out })}`}
                    {!!ch?.now && (edited ? !!picked?.copies : !!mix.now) && ` ${t('admin.playout_format_goes_on')}`}
                    {mix.room > 0 && !!picked?.copies && ` ${t('admin.playout_format_room', { room: fmtBytes(mix.room), used: fmtBytes(mix.used) })}`}
                    {mix.room > 0 && !!picked && picked.copy_bytes > mix.room && <span className="text-warning">{` ${t('admin.playout_format_too_big')}`}</span>}
                    {!edited && mix.no_room > 0 && <span className="text-warning">{` ${t('admin.playout_format_no_room', { n: mix.no_room })}`}</span>}
                    {!edited && mix.failed > 0 && <span className="text-warning">{` ${t('admin.playout_format_failed', { n: mix.failed })}`}</span>}
                  </>;
                return (
                  <Field label={t('admin.playout_format')} hint={hint}>
                    {(fid) => <Select id={fid} value={opts.format} disabled={!canWrite} onChange={(e) => setOpt({ format: e.target.value })}>
                      <option value="">{t('admin.playout_format_first')}</option>
                      <option value="auto">{t('admin.playout_format_auto')}{mix?.common ? ` (${formatName(mix.common)})` : ''}</option>
                      {choices.map((c) => <option key={c.format} value={c.format}>{formatName(c.format)} · {t('admin.playout_titles_n', { n: c.titles })}</option>)}
                      {opts.format !== '' && opts.format !== 'auto' && !choices.some((c) => c.format === opts.format) && <option value={opts.format}>{formatName(opts.format)}</option>}
                    </Select>}
                  </Field>
                );
              })()}
              {(() => {
                const langs = [...new Set([...(mix?.languages ?? []).map((l) => l.lang), opts.audio_lang, opts.audio_lang2].filter(Boolean))];
                const count = (l: string) => mix?.languages.find((x) => x.lang === l)?.titles ?? 0;
                const option = (l: string) => <option key={l} value={l}>{langName(l)} · {t('admin.playout_titles_n', { n: count(l) })}</option>;
                return <>
                  <Field label={t('admin.playout_lang')} hint={t('admin.playout_lang_hint')}>
                    {(fid) => <Select id={fid} value={opts.audio_lang} disabled={!canWrite} onChange={(e) => setOpt({ audio_lang: e.target.value, ...(e.target.value ? {} : { audio_lang2: '' }) })}>
                      <option value="">{t('admin.playout_lang_first')}</option>
                      {langs.map(option)}
                    </Select>}
                  </Field>
                  {opts.audio_lang && (
                    <Field label={t('admin.playout_lang2')}
                      hint={!opts.audio_lang2 || !mix || !mix.second ? t('admin.playout_lang2_hint') : !mix.second_missing ? t('admin.playout_lang2_on')
                        : <span className="text-warning">{t('admin.playout_lang2_off', { n: mix.second_missing })}</span>}>
                      {(fid) => <Select id={fid} value={opts.audio_lang2} disabled={!canWrite} onChange={(e) => setOpt({ audio_lang2: e.target.value })}>
                        <option value="">{t('admin.playout_lang2_none')}</option>
                        {langs.filter((l) => l !== opts.audio_lang).map(option)}
                      </Select>}
                    </Field>
                  )}
                </>;
              })()}
              <Switch checked={opts.shuffle} onChange={(v) => setOpt({ shuffle: v })} disabled={!canWrite} label={t('admin.playout_shuffle_rounds')} description={t('admin.playout_shuffle_rounds_desc')} />
            </CardBody>
          </Card>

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
      {canWrite && <FormBar dirty={!isNew && (dirtyItems || dirtyOpts)} onCancel={() => nav('/playout')} saving={save.isPending}
        disabled={!isNew && !dirtyItems && !dirtyOpts} saveLabel={isNew ? t('admin.create') : t('admin.save')} />}
    </form>
  );
}
