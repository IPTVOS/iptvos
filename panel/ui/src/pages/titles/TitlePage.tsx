import { useCallback, useEffect, useState } from 'react';
import { Link, Navigate, useNavigate, useParams } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowLeftRight, Captions, Check, ChevronDown, CircleAlert, Clock, ExternalLink, FileVideo, HardDrive, Languages as LanguagesIcon, Layers, Link2, ListVideo, Pencil, Play, RefreshCw, Replace, Server, Star, Trash2, Undo2 } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { fmtBytes, fmtDate, fixed } from '../../lib/format';
import { useCategories, useLibraries, useRefreshItem, useSetItemCategories, useTMDBSearch, useTMDBStatus, useVODItem } from '../../lib/queries';
import type { TitleDetail, VODEpisode, VODFile, VODItem, VODSeason } from '../../lib/types';
import {
  Alert, BackLink, Badge, Button, Card, CardBody, CardHeader, DangerModal, EmptyState, Menu, Modal, MultiSelect, SearchInput, Skeleton, Tabs, cn, useConfirmAction, useToast,
  type MenuItem } from '../../components/ui';
import { listAddress } from '../../lib/backToList';
import { faultText, faultWatch, unanswered, type FaultWatch } from '../../lib/fileFault';
import { ReplaceFileModal } from '../EngineVODCard';
import { useTitleServerNames } from '../ServerPicker';
import { Poster, resLabel } from '../vod/Poster';
import { EditLinkModal, LibraryModal, ServersModal, SplitModal } from './TitleDialogs';
import { EditDetailsModal, EditEpisodeModal, EditSeasonModal } from './TitleEdit';
import { EpisodeSubtitlesModal, SubtitlesCard } from './Subtitles';
import { Languages, PlayModal, streamLine } from './TitlePlaces';
import { TitleVersions } from './TitleVersions';

function FixMatchDrawer({ item, language, onClose }: { item: VODItem; language: string; onClose: () => void }) {
  const { t } = useI18n();
  const [q, setQ] = useState(item.title);
  const [debounced, setDebounced] = useState(item.title);
  useEffect(() => { const h = setTimeout(() => setDebounced(q), 300); return () => clearTimeout(h); }, [q]);
  const search = useTMDBSearch(debounced, item.kind, language);
  const refresh = useRefreshItem();
  const toast = useToast();
  const choose = async (id: number) => {
    try { await refresh.mutateAsync({ id: item.id, tmdb_id: id }); toast(t('admin.match_updated')); onClose(); } catch (e) { toast((e as Error).message, 'error'); }
  };
  return (
    <Modal open onClose={onClose} width={620} title={t('admin.fix_match')} description={item.title} footer={<Button onClick={onClose}>{t('admin.cancel')}</Button>}>
      <SearchInput value={q} onChange={setQ} placeholder={t('admin.tmdb_search_id')} className="w-full" />
      {search.isError && <Alert tone="danger">{(search.error as Error).message}</Alert>}
      {search.isLoading && <div className="space-y-2">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-20" />)}</div>}
      {search.data?.length === 0 && <EmptyState title={t('admin.no_results')} />}
      <div className="space-y-2">
        {(search.data ?? []).map((h) => (
          <button key={h.id} type="button" onClick={() => choose(h.id)} disabled={refresh.isPending}
            className={`flex w-full gap-3 rounded-lg border p-2 text-left hover:bg-surface-2 disabled:opacity-60 ${h.id === item.tmdb_id ? 'border-primary bg-primary-soft' : 'border-border'}`}>
            <Poster item={{ poster: h.poster, title: h.title }} className="w-14 shrink-0" />
            <div className="min-w-0">
              <div className="font-medium">{h.title} {h.year > 0 && <span className="text-muted">({h.year})</span>}</div>
              <div className="text-xs text-muted">TMDB {h.id}</div>
              <p className="mt-1 line-clamp-2 text-xs text-text-2">{h.overview}</p>
            </div>
          </button>
        ))}
      </div>
    </Modal>
  );
}

/** The manual categories the apps list the title in, the primary one first (none: only its automatic ones). */
function ItemCategory({ item, categoryIds }: { item: VODItem; categoryIds: number[] }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const cats = useCategories();
  const set = useSetItemCategories();
  const toast = useToast();
  const type = item.kind === 'series' ? 'series' : 'vod';
  const options = (cats.data ?? []).filter((c) => c.category_type === type).sort((a, b) => a.sort_order - b.sort_order || a.name.localeCompare(b.name));
  const change = (ids: number[]) => set.mutateAsync({ id: item.id, category_ids: ids, from_ids: categoryIds })
    .then(() => toast(t('admin.saved')), (e) => toast((e as Error).message, 'error'));
  return (
    <>
      <dt className="text-xs font-medium text-text-2">{t('admin.item_category')}</dt>
      <dd className="space-y-1.5">
        {cats.data && options.length === 0
          ? <Link to="/categories" className="text-xs text-muted hover:text-text">{t('admin.item_category_hint', { type: t(type === 'series' ? 'admin.type_series' : 'admin.type_vod') })}</Link>
          : <>
            <MultiSelect primary value={categoryIds} onChange={change} disabled={!canWrite || set.isPending || !cats.data}
              placeholder={t('admin.add_category')} emptyLabel={t('admin.no_results')} removeLabel={t('admin.remove')}
              primaryLabel={t('admin.primary_category')} makePrimaryLabel={t('admin.make_primary')}
              options={options.map((c) => ({ id: c.id, label: c.name + (c.is_adult ? ' (18+)' : '') }))} />
            <p className="text-xs text-muted">{t('admin.item_category_multi_hint')}</p>
          </>}
      </dd>
    </>
  );
}

/** Where the players find the title: its categories (by the library's rule, or placed by hand), bouquets, the manual category and its best file. */
function InApps({ item, categoryIds, place }: { item: VODItem; categoryIds: number[]; place: TitleDetail['place'] }) {
  const { t } = useI18n();
  const st = streamLine(place.stream);
  const manual = (place.categories ?? []).filter((c) => !c.auto).length;
  return (
    <Card>
      <CardHeader icon={<Layers />} title={t('admin.tp_in_apps')} description={t('admin.tp_in_apps_sub')} />
      <CardBody className="space-y-4 text-[13px]">
        <div>
          <p className="mb-1 text-xs font-medium text-text-2">{t('admin.tp_categories')}</p>
          <div className="flex flex-wrap gap-1.5">
            {(place.categories ?? []).map((c, i) => <span key={i} title={c.auto ? t('admin.tp_auto_hint') : t('admin.tp_manual_hint')}><Badge tone={c.auto ? 'neutral' : 'info'}>{c.name || t('admin.tp_catch_all')}{!c.auto && ` · ${t(c.main && manual > 1 ? 'admin.tp_main' : 'admin.tp_manual')}`}</Badge></span>)}
          </div>
        </div>
        <div>
          <p className="mb-1 text-xs font-medium text-text-2">{t('admin.nav_bouquets')}</p>
          {(place.bouquets ?? []).length ? <div className="flex flex-wrap gap-1.5">{(place.bouquets ?? []).map((b) => <Link key={b.id} to="/bouquets"><Badge>{b.name}</Badge></Link>)}</div>
            : <Alert tone="warning">{t('admin.tp_no_bouquet_long')}</Alert>}
        </div>
        <dl className="grid grid-cols-1 gap-1.5"><ItemCategory item={item} categoryIds={categoryIds} /></dl>
        {place.stream && (st.video || st.langs || st.subs) && <div>
          <p className="mb-1 text-xs font-medium text-text-2">{t('admin.tp_stream')}</p>
          <div>{st.video}</div>
          <Languages s={place.stream} />
        </div>}
      </CardBody>
    </Card>
  );
}

const isOwn = (f: VODFile) => !!f.engine_id;

/** One link or file of a title: what it is, where it plays from, and what can be done with it. */
const REPLACING: Record<string, string> = { checking: 'admin.vf_replacing_check', faulty: 'admin.vf_replacing_faulty', failed: 'admin.vf_replacing_failed' };

function SourceRow({ f, last, onPlay, onEdit, onSame, onPlaylistLink, onRemove, onReplace, onCheck, onDelete, onUseNew, onDeleteNew }: { f: VODFile; last: boolean; onPlay: () => void; onEdit: () => void; onSame: () => void; onPlaylistLink: () => void; onRemove: () => void; /** none: importing takes the right for the servers */ onReplace?: () => void; onCheck: () => void; onDelete: () => void; onUseNew: () => void; onDeleteNew: () => void }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const names = useTitleServerNames();
  const own = isOwn(f);
  const res = resLabel(f.resolution);
  const where = own ? f.rel_path : f.source_url; // no link for a role that sees no sources
  return (
    <div className="min-w-0 rounded-md bg-surface-2 px-3 py-2 text-[13px]">
      <div className="flex items-center gap-2">
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
          <Badge tone={own ? 'success' : 'neutral'}>{own && <HardDrive className="size-3" aria-hidden />}{t(own ? 'admin.t_src_files' : 'admin.t_src_external')}</Badge>
          {res && <Badge tone="info">{res}</Badge>}
          {f.quality && <Badge>{f.quality}</Badge>}
          {f.codec && <Badge>{f.codec}</Badge>}
          {f.hdr && <Badge>HDR</Badge>}
          {f.container && <Badge>{f.container.toUpperCase()}</Badge>}
          {f.fault && <Badge tone="danger">{t('admin.t_state_faulty')}</Badge>}
          {f.provider_off && <Badge tone="danger">{t('admin.tt_provider_off_badge')}</Badge>}
          {f.by_hand && <span title={t('admin.tt_by_hand_hint')}><Badge>{t('admin.tt_by_hand')}</Badge></span>}
          {f.reused && <span title={t('admin.tt_reused_movie')}><Badge tone="danger">{t('admin.tt_reused')}</Badge></span>}
          {f.missing_since && !f.reused && <span title={fmtDate(f.missing_since, lang)}><Badge tone="warning">{t('admin.t_state_missing')}</Badge></span>}
        </div>
        {!f.reused && <Button size="icon-sm" variant="ghost" icon={<Play />} aria-label={t('admin.tp_play')} title={t('admin.tp_play')} onClick={onPlay} />}
        {canWrite && !own && <Menu label={t('admin.actions')} items={[
          { label: t('admin.tt_edit_link'), icon: <Pencil />, onSelect: onEdit },
          ...(f.reused || f.missing_since ? [{ label: t('admin.tt_same_title'), icon: <Check />, onSelect: onSame }] : []),
          ...(f.by_hand ? [{ label: t('admin.tt_playlist_link'), icon: <Undo2 />, onSelect: onPlaylistLink }] : []),
          ...(last ? [] : ['separator' as const, { label: t('admin.tt_remove_link'), icon: <Trash2 />, danger: true, onSelect: onRemove }]),
        ]} />}
        {canWrite && own && <Menu label={t('admin.actions')} items={[
          ...(onReplace ? [{ label: t('admin.vf_replace'), icon: <Replace />, onSelect: onReplace }] : []),
          { label: t('admin.vf_check'), icon: <RefreshCw />, onSelect: onCheck },
          'separator',
          { label: t('admin.vf_delete'), icon: <Trash2 />, danger: true, onSelect: onDelete },
        ]} />}
      </div>
      {f.fault && (
        <div className="mt-2 mb-2 space-y-2">
          <p className="text-danger" title={f.fault_detail}>{faultText(f.fault, f.fault_detail, t)} {f.fault_at && <span className="text-xs text-muted">{t('admin.vf_since', { date: fmtDate(f.fault_at, lang) })}</span>}</p>
          {canWrite && (!f.replacing || f.replacing === 'failed') && <div className="flex flex-wrap gap-2">
            {onReplace && <Button size="sm" icon={<Replace />} onClick={onReplace}>{t('admin.vf_replace')}</Button>}
            <Button size="sm" icon={<Trash2 />} onClick={onDelete}>{t('admin.vf_delete')}</Button>
          </div>}
        </div>
      )}
      {f.replacing && <p className={cn('mt-1 text-xs', f.replacing === 'failed' || f.replacing === 'faulty' ? 'text-danger' : 'text-text-2')}>{t(REPLACING[f.replacing] ?? 'admin.vf_replacing')}</p>}
      {canWrite && f.replacing === 'faulty' && <div className="mt-2 mb-2 flex flex-wrap gap-2">
        <Button size="sm" icon={<Check />} onClick={onUseNew}>{t('admin.vf_use_new')}</Button>
        <Button size="sm" icon={<Trash2 />} onClick={onDeleteNew}>{t('admin.vf_delete_new')}</Button>
      </div>}
      {where && <code className="mt-1 block truncate text-xs text-text-2 select-all" title={where}>{where}</code>}
      <div className="mt-0.5 flex flex-wrap gap-x-3 text-xs text-muted">
        <span>{t('admin.tt_plays_from')}: {own ? f.node_name || '–' : names(f.server_ids).join(', ')}</span>
        {f.provider && <span>{t('admin.t_src_provider')}: {f.provider}</span>}
        {f.source_name && <span className="min-w-0 truncate" title={f.source_name}>{t('admin.tt_playlist_name', { name: f.source_name })}</span>}
        {f.size > 0 && <span className="tabular">{fmtBytes(f.size)}</span>}
      </div>
    </div>
  );
}

/** The episodes of a season, each with its links and files. */
function Episodes({ episodes, sources, details, onEdit, onEditSeason, onSubtitles }: { episodes: VODEpisode[]; sources: (episode: number) => React.ReactNode;
  /** the seasons' own names */ details: VODSeason[]; /** none: the role may not edit */ onEdit?: (e: VODEpisode) => void; onEditSeason?: (season: number) => void; onSubtitles: (e: VODEpisode) => void }) {
  const { t, lang } = useI18n();
  const seasons = [...new Set(episodes.map((e) => e.season))];
  const nameOf = (s: number) => details.find((d) => d.season === s)?.name || (s === 0 ? t('admin.specials') : t('admin.season_n', { n: s }));
  const [season, setSeason] = useState('');
  const current = seasons.includes(Number(season)) && season !== '' ? season : String(seasons[0] ?? 1);
  if (episodes.length === 0) return <EmptyState title={t('admin.no_episodes')} />;
  return (
    <>
      <Tabs value={current} onChange={setSeason} className="mb-3 px-1"
        items={seasons.map((s) => ({ value: String(s), label: nameOf(s), count: episodes.filter((e) => e.season === s).length }))} />
      {onEditSeason && (
        <div className="mb-3 flex items-start justify-between gap-3 px-1">
          <p className="line-clamp-2 min-w-0 text-xs text-text-2">{details.find((d) => d.season === Number(current))?.overview}</p>
          <Button size="sm" className="shrink-0" icon={<Pencil />} onClick={() => onEditSeason(Number(current))}>{t('admin.te_season')}</Button>
        </div>
      )}
      <div className="divide-y divide-border">
        {episodes.filter((e) => String(e.season) === current).map((e) => (
          <div key={e.id} className="space-y-2 py-3">
            <div className="flex gap-3">
              {e.still && <div className="h-14 w-24 shrink-0 overflow-hidden rounded bg-surface-3"><img src={e.still} alt="" loading="lazy" className="size-full object-cover" /></div>}
              <div className="min-w-0 flex-1">
                <div className="flex items-baseline gap-2">
                  <span className="tabular text-xs text-muted">E{String(e.episode).padStart(2, '0')}</span>
                  <span className="truncate text-sm font-medium">{e.title || t('admin.episode_n', { n: e.episode })}</span>
                  {e.files > 1 && <Badge>{t('admin.n_versions', { n: e.files })}</Badge>}
                  {e.files === 0 && <Badge>{t('admin.t_state_empty')}</Badge>}
                  {e.reused && <Badge tone="danger">{t('admin.tt_reused')}</Badge>}
                  {e.missing && !e.reused && <Badge tone="warning">{t('admin.t_state_missing')}</Badge>}
                  {(e.own_fields ?? []).length > 0 && <span title={t('admin.te_own_hint')}><Badge tone="info">{t('admin.te_own')}</Badge></span>}
                </div>
                <p className="line-clamp-2 text-xs text-text-2">{e.overview}</p>
                <div className="text-xs text-muted">{e.air_date && fmtDate(e.air_date, lang)}{e.runtime > 0 && `${e.air_date ? ' · ' : ''}${t('admin.runtime_min', { n: e.runtime })}`}</div>
              </div>
              {e.files > 0 && <Button size="icon-sm" variant="ghost" icon={<Captions />} aria-label={t('admin.subs_title')} title={t('admin.subs_title')} onClick={() => onSubtitles(e)} />}
              {onEdit && <Button size="icon-sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.te_edit')} title={t('admin.te_edit')} onClick={() => onEdit(e)} />}
            </div>
            <div className="space-y-2">{sources(e.id)}</div>
          </div>
        ))}
      </div>
    </>
  );
}

/** The servers the title plays from; its links' can be changed. */
function PlaysFrom({ files, onChange }: { files: VODFile[]; onChange?: () => void }) {
  const { t } = useI18n();
  const names = useTitleServerNames();
  const links = files.filter((f) => !isOwn(f));
  const own = [...new Set(files.filter(isOwn).map((f) => f.node_name || '–'))];
  const of = [...new Set(links.flatMap((f) => names(f.server_ids)))];
  return (
    <Card>
      <CardHeader icon={<Server />} title={t('admin.tt_plays_from')} />
      <CardBody className="space-y-3 text-[13px]">
        <div className="flex flex-wrap gap-1.5">{[...new Set([...of, ...own])].map((n) => <Badge key={n}><Server className="size-3" aria-hidden />{n}</Badge>)}</div>
        {onChange && links.length > 0 && <Button onClick={onChange}>{t('admin.t_bulk_servers')}</Button>}
        {links.length > 0 && <p className="text-xs text-muted">{t('admin.sp_titles_hint')}</p>}
        {own.length > 0 && <p className="text-xs text-muted">{t('admin.tt_plays_from_file')}</p>}
      </CardBody>
    </Card>
  );
}

export const titlePath = (kind: 'movie' | 'series', id: number) => `/${kind === 'movie' ? 'movies' : 'series'}/${id}`;

type Dialog = 'match' | 'servers' | 'library' | 'split' | 'delete' | 'details';

/** A movie or series by its own id: what it is, its links and files, its episodes, where it plays from and where the players find it. */
export function TitlePage({ kind }: { kind?: 'movie' | 'series' }) {
  const id = Number(useParams().id);
  const { t, lang } = useI18n();
  const { canWrite, can } = useAuth();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const confirm = useConfirmAction();
  const toast = useToast();
  const tmdb = useTMDBStatus();
  const tmdbConfigured = tmdb.data?.configured !== false;
  const q = useVODItem(id, tmdbConfigured);
  const detail = useQuery({ queryKey: ['title-detail', id], queryFn: () => api<TitleDetail>('GET', `/api/admin/titles/detail?item_id=${id}`), enabled: id > 0, retry: false });
  const libs = useLibraries();
  const refresh = useRefreshItem();
  const [play, setPlay] = useState<{ episodeId?: number; fileId?: number; label: string } | null>(null);
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const [replace, setReplace] = useState<{ id: number; name: string } | null>(null);
  const [edit, setEdit] = useState<VODFile | null>(null);
  const [editEpisode, setEditEpisode] = useState<VODEpisode | null>(null);
  const [editSeason, setEditSeason] = useState<number | null>(null);
  const [subsEpisode, setSubsEpisode] = useState<VODEpisode | null>(null);
  // files being checked: looked at until the server's answer differs, or for two minutes
  const [watch, setWatch] = useState<FaultWatch[]>([]);
  const changed = useCallback(() => ['vod-item', 'title-detail', 'titles', 'titles-stats', 'vod-libraries', 'vod-overview'].forEach((k) => qc.invalidateQueries({ queryKey: [k] })), [qc]);
  const watching = watch.length > 0;
  useEffect(() => {
    if (!watching) return;
    const h = setInterval(() => { setWatch((w) => w.filter((x) => x.until > Date.now())); void qc.invalidateQueries({ queryKey: ['vod-item', id] }); }, 5_000);
    return () => clearInterval(h);
  }, [watching, id, qc]);
  useEffect(() => {
    if (!q.data || !watching) return;
    const open = unanswered(watch, q.data.files);
    if (open.length < watch.length) { setWatch(open); changed(); }
  }, [q.data, watch, watching, changed]);
  if (q.isLoading) return <Skeleton className="h-96" />;
  if (q.isLoadingError) return <><BackLink to="/movies" /><Alert tone="danger" className="mt-3">{(q.error as Error).message}</Alert></>;
  if (!q.data) return <EmptyState title={t('admin.not_found')} />;
  const { item, files, episodes, category_ids: categoryIds } = q.data;
  const series = item.kind === 'series';
  const path = series ? '/series' : '/movies';
  if (kind !== item.kind) return <Navigate to={titlePath(item.kind, id)} replace />; // /vod/<id>, or the other kind's address
  const lib = libs.data?.find((l) => l.id === item.library_id);
  const list = listAddress(path, lib ? `${path}?library=${lib.id}` : path); // as it was left
  const saved = async (work: Promise<unknown>) => { await work; toast(t('admin.saved')); changed(); };
  const links = files.filter((f) => !isOwn(f));
  const offProviders = [...new Set(files.filter((f) => f.provider_off).map((f) => f.provider ?? ''))];
  const missing = series ? episodes.filter((e) => e.missing && !e.reused).length : files.length > 0 && files.every((f) => f.missing_since) && !files.every((f) => f.reused) ? 1 : 0;
  const faulty = files.filter((f) => f.fault).length;
  const reused = series ? episodes.filter((e) => e.reused).length : files.length > 0 && files.every((f) => f.reused) ? 1 : 0;
  const sourceRow = (f: VODFile) => (
    <SourceRow key={f.id} f={f} last={files.length < 2}
      onPlay={() => setPlay({ episodeId: f.episode_id ?? undefined, fileId: f.id, label: item.title })}
      onEdit={() => setEdit(f)}
      onSame={() => void api('PATCH', `/api/admin/vod/files/${f.id}`, { same_title: true }).then(() => { toast(t('admin.saved')); changed(); }, (e) => toast((e as Error).message, 'error'))}
      onPlaylistLink={() => void api('PATCH', `/api/admin/vod/files/${f.id}`, { playlist_link: true }).then(() => { toast(t('admin.saved')); changed(); }, (e) => toast((e as Error).message, 'error'))}
      onRemove={() => void confirm({ title: t('admin.tt_remove_link_title'), description: t('admin.tt_remove_link_desc'), confirmLabel: t('admin.tt_remove'), danger: true, success: t('admin.deleted'),
        action: async () => { await api('DELETE', `/api/admin/vod/files/${f.id}`); changed(); } })}
      onReplace={can('servers', 'write') ? () => setReplace({ id: f.engine_id ?? 0, name: f.rel_path }) : undefined}
      onCheck={() => void api('POST', `/api/admin/engine/vod/${f.engine_id}/check`).then(() => { toast(t('admin.vf_checking')); setWatch((w) => [...w.filter((x) => x.id !== f.engine_id), faultWatch(f)]); }, (e) => toast((e as Error).message, 'error'))}
      onDelete={() => void confirm({ title: t('admin.evod_delete_title', { name: f.rel_path }), description: t('admin.vf_delete_desc'), confirmLabel: t('admin.vf_delete'), danger: true, success: t('admin.deleted'),
        action: async () => {
          await api('DELETE', `/api/admin/engine/vod/${f.engine_id}`);
          if (files.length < 2) navigate(list, { replace: true }); // the title went with its only file
          changed();
        } })}
      onUseNew={() => void confirm({ title: t('admin.vf_use_new'), description: t('admin.vf_use_new_desc'), confirmLabel: t('admin.vf_use_new'), success: t('admin.saved'),
        action: async () => { await api('POST', `/api/admin/engine/vod/${f.replacing_id}/use`); setTimeout(changed, 5_000); } })}
      onDeleteNew={() => void confirm({ title: t('admin.vf_delete_new'), description: t('admin.vf_delete_new_desc'), confirmLabel: t('admin.vf_delete_new'), danger: true, success: t('admin.deleted'),
        action: async () => { await api('DELETE', `/api/admin/engine/vod/${f.replacing_id}`); changed(); } })} />
  );
  const loose = series ? files.filter((f) => !f.episode_id) : files;
  const language = q.data.language ?? lib?.language ?? '';
  const menu: (MenuItem | 'separator')[] = [
    { label: t('admin.te_edit'), icon: <Pencil />, onSelect: () => setDialog('details') },
    { label: t('admin.tt_fix_match'), icon: <Link2 />, onSelect: () => setDialog('match') },
    { label: t('admin.refresh_metadata'), icon: <RefreshCw />, onSelect: () => void refresh.mutateAsync({ id: item.id }).then(() => toast(t('admin.metadata_queued')), (e) => toast((e as Error).message, 'error')) },
    ...((libs.data ?? []).some((l) => l.kind === item.kind && l.id !== item.library_id) ? [{ label: t('admin.tt_move'), icon: <ArrowLeftRight />, onSelect: () => setDialog('library') }] : []),
    ...(links.length > 1 ? [{ label: t('admin.tt_split'), icon: <LanguagesIcon />, onSelect: () => setDialog('split') }] : []),
    'separator',
    { label: t('admin.tt_delete'), icon: <Trash2 />, danger: true, onSelect: () => setDialog('delete') },
  ];

  return (
    <>
      <BackLink to={list} className="mb-3">{t(series ? 'admin.nav_series' : 'admin.nav_movies')}{lib && ` · ${lib.name}`}</BackLink>
      <div className="relative mb-5 overflow-hidden rounded-xl border border-border bg-surface">
        {item.backdrop && <img src={item.backdrop} alt="" className="absolute inset-0 size-full object-cover opacity-20" />}
        <div className="relative flex flex-col gap-5 p-5 sm:flex-row">
          <Poster item={item} className="w-40 shrink-0 shadow-pop" />
          <div className="min-w-0 flex-1 space-y-3">
            <div>
              <h1 className="text-2xl font-semibold tracking-tight break-words">{item.title} {item.year && <span className="font-normal text-text-2">({item.year})</span>}</h1>
              {item.original_title && item.original_title !== item.title && <div className="text-sm text-muted">{item.original_title}</div>}
            </div>
            <div className="flex flex-wrap items-center gap-2 text-[13px]">
              {files.some(isOwn) && <Badge tone="success"><HardDrive className="size-3" aria-hidden />{t('admin.t_src_files')}</Badge>}
              {links.length > 0 && <Badge>{t('admin.t_src_external')}</Badge>}
              {faulty > 0 && <Badge tone="danger">{t('admin.t_state_faulty')}{series && ` · ${faulty}`}</Badge>}
              {missing > 0 && <Badge tone="warning">{t('admin.t_state_missing')}{series && ` · ${t('admin.n_episodes', { n: missing })}`}</Badge>}
              {item.rating > 0 && <Badge><Star className="size-3 fill-current text-warning" />{fixed(item.rating, 1)}</Badge>}
              {item.runtime > 0 && <Badge><Clock className="size-3" />{t('admin.runtime_min', { n: item.runtime })}</Badge>}
              {item.age != null && <span title={item.age_text || t('admin.te_own')}><Badge>{t('admin.age_badge', { n: item.age })}</Badge></span>}
              {series && <Badge tone="info">{t('admin.n_seasons', { n: item.seasons })} · {t('admin.n_episodes', { n: item.episodes })}</Badge>}
              {item.genres.map((g) => <Badge key={g}>{g}</Badge>)}
              {item.own_fields.length > 0 && <span title={t('admin.te_own_hint')}><Badge tone="info">{t('admin.te_own_n', { n: item.own_fields.length })}</Badge></span>}
            </div>
            <p className="max-w-3xl text-sm leading-relaxed text-text-2">{item.overview || <span className="text-muted">{item.metadata_at || !tmdbConfigured ? t('admin.no_overview') : t('admin.metadata_loading')}</span>}</p>
            {!item.metadata_at && !tmdbConfigured && (
              <Alert tone="warning">{t('admin.tmdb_needed')} <Link to="/settings#integrations" className="font-medium text-primary hover:underline">{t('admin.tmdb_configure_link')}</Link></Alert>
            )}
            <dl className="grid max-w-3xl grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-[13px]">
              {item.director && <><dt className="text-muted">{series ? t('admin.created_by') : t('admin.director')}</dt><dd>{item.director}</dd></>}
              {item.actors && <><dt className="text-muted">{t('admin.cast')}</dt><dd>{item.actors.split(', ').slice(0, 8).join(', ')}</dd></>}
              {item.release_date && <><dt className="text-muted">{t('admin.release')}</dt><dd>{fmtDate(item.release_date, lang)}</dd></>}
              {item.country && <><dt className="text-muted">{t('admin.country')}</dt><dd>{item.country}</dd></>}
              {item.age != null && <><dt className="text-muted">{t('admin.te_age')}</dt><dd>{t('admin.age_badge', { n: item.age })}{item.age_text && ` · ${item.age_text}`}</dd></>}
              {(!!item.tmdb_id || !!item.imdb_id || !!item.tvdb_id || !!item.trailer) && <>
                <dt className="text-muted">{t('admin.external_ids')}</dt>
                <dd className="flex flex-wrap gap-3">
                  {!!item.tmdb_id && <a className="inline-flex items-center gap-1 text-primary hover:underline" target="_blank" rel="noreferrer" href={`https://www.themoviedb.org/${series ? 'tv' : 'movie'}/${item.tmdb_id}`}>TMDB {item.tmdb_id}<ExternalLink className="size-3" /></a>}
                  {item.imdb_id && <a className="inline-flex items-center gap-1 text-primary hover:underline" target="_blank" rel="noreferrer" href={`https://www.imdb.com/title/${item.imdb_id}/`}>{item.imdb_id}<ExternalLink className="size-3" /></a>}
                  {!!item.tvdb_id && <span>TVDB {item.tvdb_id}</span>}
                  {item.trailer && <a className="inline-flex items-center gap-1 text-primary hover:underline" target="_blank" rel="noreferrer" href={`https://www.youtube.com/watch?v=${item.trailer}`}>{t('admin.trailer')}<ExternalLink className="size-3" /></a>}
                </dd>
              </>}
            </dl>
            {item.metadata_error && <Alert tone="warning">{item.metadata_error}</Alert>}
            <div className="flex flex-wrap items-center gap-2">
              {!series && files.some((f) => !f.reused) && <Button variant="primary" icon={<Play />} onClick={() => setPlay({ label: item.title })}>{t('admin.tp_play')}</Button>}
              {canWrite && <Menu label={t('admin.actions')} align="start" items={menu} trigger={(p) => <Button {...p} icon={<ChevronDown />}>{t('admin.actions')}</Button>} />}
            </div>
          </div>
        </div>
      </div>

      <div className="space-y-5">
        {offProviders.map((name) => <Alert key={name} tone="danger">{t('admin.tt_provider_off', { name })} <Link to="/providers" className="font-medium text-primary hover:underline">{t('admin.nav_providers')}</Link></Alert>)}
        {faulty > 0 && <Alert tone="danger">{series ? t('admin.vf_title_series', { n: faulty }) : t('admin.vf_title_movie')}</Alert>}
        {reused > 0 && <Alert tone="danger">{series ? t('admin.tt_reused_series', { n: reused }) : t('admin.tt_reused_movie')}</Alert>}
        {missing > 0 && <Alert tone="warning">{series ? t('admin.tt_missing_series', { n: missing }) : t('admin.tt_missing_movie')}</Alert>}
        <div className="grid items-start gap-5 lg:grid-cols-3">
          <div className="min-w-0 space-y-5 lg:col-span-2">
            {series && (
              <Card>
                <CardHeader icon={<ListVideo />} title={t('admin.episodes')} />
                <CardBody><Episodes episodes={episodes} sources={(e) => files.filter((f) => f.episode_id === e).map(sourceRow)} details={q.data.seasons ?? []}
                  onEdit={canWrite ? setEditEpisode : undefined} onEditSeason={canWrite ? setEditSeason : undefined} onSubtitles={setSubsEpisode} /></CardBody>
              </Card>
            )}
            {(!series || loose.length > 0) && (
              <Card>
                <CardHeader icon={<FileVideo />} title={series ? t('admin.tt_unassigned') : t('admin.tt_links', { n: files.length })} />
                <CardBody className="space-y-2">
                  {files.length === 0 && <p className="flex items-center gap-1.5 text-[13px] text-danger"><CircleAlert className="size-3.5" />{t('admin.no_files')}</p>}
                  {loose.map(sourceRow)}
                </CardBody>
              </Card>
            )}
          </div>
          <div className="min-w-0 space-y-5">
            {files.length > 0 && <PlaysFrom files={files} onChange={canWrite ? () => setDialog('servers') : undefined} />}
            {files.length > 0 && <SubtitlesCard itemId={id} series={series} episodes={episodes} />}
            {!lib?.adult && <TitleVersions item={item} canWrite={canWrite} onChanged={changed} />}
            {detail.data && <InApps item={item} categoryIds={categoryIds ?? []} place={detail.data.place ?? {}} />}
          </div>
        </div>
      </div>

      {dialog === 'match' && <FixMatchDrawer item={item} language={lib?.language ?? lang} onClose={() => setDialog(null)} />}
      {dialog === 'servers' && <ServersModal title={item.title} value={[...new Set(links.flatMap((f) => f.server_ids))]} onClose={() => setDialog(null)}
        onSave={(ids) => saved(api('PUT', `/api/admin/vod/items/${id}/servers`, { server_ids: ids }))} />}
      {dialog === 'library' && <LibraryModal kind={item.kind} title={item.title} from={item.library_id} onClose={() => setDialog(null)}
        onSave={async (to) => {
          const r = await api<{ failed: number; errors: string[] }>('POST', '/api/admin/titles/bulk', { kind: item.kind, keys: [`item:${id}`], action: 'library', library_id: to });
          if (r.failed) throw new Error(r.errors[0]);
          toast(t('admin.saved')); changed();
        }} />}
      {dialog === 'split' && <SplitModal itemId={id} title={item.title} onDone={changed} onClose={() => setDialog(null)} />}
      {dialog === 'delete' && <DangerModal title={t('admin.tt_delete_title', { name: item.title })} confirmLabel={t('admin.delete')} success={t('admin.deleted')}
        onClose={() => setDialog(null)} onConfirm={async () => { await api('DELETE', `/api/admin/vod/items/${id}`); navigate(list, { replace: true }); ['titles', 'titles-stats', 'vod-libraries'].forEach((k) => qc.invalidateQueries({ queryKey: [k] })); }}>
        <p className="text-sm text-text-2">{t('admin.tt_delete_desc')}</p>
      </DangerModal>}
      {dialog === 'details' && <EditDetailsModal item={item} found={q.data.found ?? {}} language={language} onDone={changed} onClose={() => setDialog(null)} />}
      {editEpisode && <EditEpisodeModal itemId={id} episode={editEpisode} language={language} onDone={changed} onClose={() => setEditEpisode(null)} />}
      {editSeason !== null && <EditSeasonModal itemId={id} season={editSeason} details={(q.data.seasons ?? []).find((s) => s.season === editSeason)} onDone={changed} onClose={() => setEditSeason(null)} />}
      {subsEpisode && <EpisodeSubtitlesModal itemId={id} episode={subsEpisode} onClose={() => setSubsEpisode(null)} />}
      {replace && <ReplaceFileModal file={replace} onDone={changed} onClose={() => setReplace(null)} />}
      {edit && <EditLinkModal file={edit} onDone={changed} onClose={() => setEdit(null)} />}
      {play && <PlayModal itemId={id} episodeId={play.episodeId} fileId={play.fileId} title={play.label} onClose={() => setPlay(null)} />}
    </>
  );
}

/** Links from before 2.0.4 (/movies/<library>/<TMDB id>): on to the title's own page. */
export function TitleByTMDB({ kind }: { kind: 'movie' | 'series' }) {
  const { lib, tmdb } = useParams();
  const { t } = useI18n();
  const q = useQuery({ queryKey: ['title-by-tmdb', lib, tmdb], retry: false,
    queryFn: () => api<TitleDetail>('GET', `/api/admin/titles/detail?library_id=${Number(lib)}&tmdb_id=${Number(tmdb)}`) });
  if (q.isLoading) return <Skeleton className="h-96" />;
  if (q.data?.item_id) return <Navigate to={titlePath(kind, q.data.item_id)} replace />;
  return <><BackLink to={kind === 'movie' ? '/movies' : '/series'} className="mb-3">{t(kind === 'movie' ? 'admin.nav_movies' : 'admin.nav_series')}</BackLink>
    <Card><EmptyState title={q.data?.details.title ?? t('admin.not_found')} description={t('admin.tt_not_here')} /></Card></>;
}
