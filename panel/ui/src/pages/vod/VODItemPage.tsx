import { useEffect, useState } from 'react';
import { Link, useParams } from 'react-router';
import { ArrowLeft, CircleAlert, Clock, ExternalLink, HardDrive, Link2, Play, RefreshCw, Star, ListVideo, FileVideo } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { fmtBytes, fmtDate } from '../../lib/format';
import { useCategories, useLibraries, useRefreshItem, useSetItemCategory, useTMDBSearch, useTMDBStatus, useVODItem } from '../../lib/queries';
import type { VODEpisode, VODFile, VODItem } from '../../lib/types';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Modal, EmptyState, SearchInput, Select, Skeleton, Tabs, useToast } from '../../components/ui';
import { Poster, resLabel } from './VODPage';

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
    <Modal open onClose={onClose} width={620} title={t('admin.fix_match')} description={item.folder} footer={<Button onClick={onClose}>{t('admin.cancel')}</Button>}>
      <SearchInput value={q} onChange={setQ} placeholder={t('admin.tmdb_search')} className="w-full" />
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

/** The host path of a 1.x library folder: its servers are gone, the folder is not known any more. */
export function useRootPaths() {
  return (_nodeId: number, _root: string) => '';
}

/** The files of a title with what they are: resolution, source, codec, HDR, group, size and the full path on the server;
 * episodes (series) labelled and in order. */
export function FileList({ files, episodes, onPlay }: { files: VODFile[]; episodes?: VODEpisode[]; onPlay?: (f: VODFile) => void }) {
  const { t } = useI18n();
  const rootPath = useRootPaths();
  const ep = new Map((episodes ?? []).map((e) => [e.id, e]));
  const label = (f: VODFile) => { const e = f.episode_id ? ep.get(f.episode_id) : undefined; return e ? `S${String(e.season).padStart(2, '0')}E${String(e.episode).padStart(2, '0')}` : ''; };
  const sorted = episodes ? [...files].sort((a, b) => label(a).localeCompare(label(b)) || a.rel_path.localeCompare(b.rel_path)) : files;
  return (
    <>
      {sorted.slice(0, 500).map((f) => {
        const base = rootPath(f.node_id, f.root);
        const full = `${base || f.root}/${f.rel_path}`;
        return (
          <div key={f.id} className="rounded-md border border-border px-3 py-2 text-[13px]">
            <div className="flex flex-wrap items-center gap-1.5">
              {episodes && <Badge tone={label(f) ? 'neutral' : 'warning'}>{label(f) || '?'}</Badge>}
              {resLabel(f.resolution) && <Badge tone="info">{resLabel(f.resolution)}</Badge>}
              {f.quality && <Badge>{f.quality}</Badge>}
              {f.codec && <Badge>{f.codec}</Badge>}
              {f.hdr && <Badge tone="warning">HDR</Badge>}
              {f.container && <Badge>{f.container.toUpperCase()}</Badge>}
              {f.release_group && <Badge>{f.release_group}</Badge>}
              {!f.source_url && <span className="ml-auto tabular text-xs text-muted">{fmtBytes(f.size)}</span>}
              {onPlay && <button type="button" onClick={() => onPlay(f)} className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-xs font-medium text-primary hover:bg-primary-soft"><Play className="size-3" />{t('admin.tp_play')}</button>}
            </div>
            {f.source_url ? (
              <div className="mt-1 flex items-center gap-1.5 text-xs text-muted">
                <Link2 className="size-3 shrink-0" /><span className="shrink-0">{t('admin.file_remote')}</span>
                <code className="min-w-0 flex-1 truncate select-all" title={f.source_url}>{f.source_url}</code>
              </div>
            ) : (
              <div className="mt-1 flex items-center gap-1.5 text-xs text-muted">
                <HardDrive className="size-3 shrink-0" /><span className="shrink-0">{f.node_name}</span>
                <code className="min-w-0 flex-1 truncate select-all" title={full}>{full}</code>
              </div>
            )}
          </div>
        );
      })}
    </>
  );
}

/** The manual category the apps list the title in (empty: its automatic genre category). */
export function ItemCategory({ item, categoryId }: { item: VODItem; categoryId: number | null }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const cats = useCategories();
  const set = useSetItemCategory();
  const toast = useToast();
  const type = item.kind === 'series' ? 'series' : 'vod';
  const options = (cats.data ?? []).filter((c) => c.category_type === type).sort((a, b) => a.sort_order - b.sort_order || a.name.localeCompare(b.name));
  const change = (v: number) => set.mutateAsync({ id: item.id, category_id: v || null })
    .then(() => toast(t('admin.saved')), (e) => toast((e as Error).message, 'error'));
  return (
    <>
      <dt className="self-center text-muted">{t('admin.item_category')}</dt>
      <dd className="flex flex-wrap items-center gap-2">
        <Select className="w-full sm:w-64" value={categoryId ?? 0} disabled={!canWrite || set.isPending || !cats.data}
          onChange={(e) => change(Number(e.target.value))} aria-label={t('admin.item_category')}>
          <option value={0}>{t('admin.item_category_auto')}</option>
          {options.map((c) => <option key={c.id} value={c.id}>{c.name}{c.is_adult ? ' (18+)' : ''}</option>)}
        </Select>
        {cats.data && options.length === 0 && (
          <Link to="/categories" className="text-xs text-muted hover:text-text">{t('admin.item_category_hint', { type: t(type === 'series' ? 'admin.type_series' : 'admin.type_vod') })}</Link>
        )}
      </dd>
    </>
  );
}

export function Episodes({ episodes }: { episodes: VODEpisode[] }) {
  const { t, lang } = useI18n();
  const seasons = [...new Set(episodes.map((e) => e.season))];
  const [season, setSeason] = useState(String(seasons[0] ?? 1));
  if (episodes.length === 0) return <EmptyState title={t('admin.no_episodes')} />;
  return (
    <>
      <Tabs value={season} onChange={setSeason} className="mb-3 px-1"
        items={seasons.map((s) => ({ value: String(s), label: s === 0 ? t('admin.specials') : t('admin.season_n', { n: s }), count: episodes.filter((e) => e.season === s).length }))} />
      <div className="divide-y divide-border">
        {episodes.filter((e) => String(e.season) === season).map((e) => (
          <div key={e.id} className="flex gap-3 py-2.5">
            <div className="h-14 w-24 shrink-0 overflow-hidden rounded bg-surface-3">{e.still && <img src={e.still} alt="" loading="lazy" className="size-full object-cover" />}</div>
            <div className="min-w-0 flex-1">
              <div className="flex items-baseline gap-2">
                <span className="tabular text-xs text-muted">E{String(e.episode).padStart(2, '0')}</span>
                <span className="truncate text-sm font-medium">{e.title || t('admin.episode_n', { n: e.episode })}</span>
                {e.files > 1 && <Badge>{t('admin.n_versions', { n: e.files })}</Badge>}
              </div>
              <p className="line-clamp-2 text-xs text-text-2">{e.overview}</p>
              <div className="text-[11px] text-muted">{e.air_date && fmtDate(e.air_date, lang)}{e.runtime > 0 && ` · ${t('admin.runtime_min', { n: e.runtime })}`}</div>
            </div>
          </div>
        ))}
      </div>
    </>
  );
}

export function VODItemPage() {
  const { id } = useParams();
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const tmdb = useTMDBStatus();
  const tmdbConfigured = tmdb.data?.configured !== false;
  const q = useVODItem(Number(id), tmdbConfigured);
  const libs = useLibraries();
  const refresh = useRefreshItem();
  const toast = useToast();
  const [fixing, setFixing] = useState(false);
  if (q.isLoading) return <Skeleton className="h-96" />;
  if (q.isError) return <Alert tone="danger">{(q.error as Error).message}</Alert>;
  if (!q.data) return <EmptyState title={t('admin.not_found')} />;
  const { item, files, episodes, category_id: categoryId } = q.data;
  const lib = libs.data?.find((l) => l.id === item.library_id);

  return (
    <>
      <Link to={item.tmdb_id ? `/${item.kind === 'movie' ? 'movies' : 'series'}/${item.library_id}/${item.tmdb_id}` : `/${item.kind === 'movie' ? 'movies' : 'series'}?library=${item.library_id}`} className="mb-3 inline-flex items-center gap-1 text-sm text-muted hover:text-text"><ArrowLeft className="size-3.5" />{lib?.name ?? t('admin.nav_vod')}</Link>
      <div className="relative mb-5 overflow-hidden rounded-xl border border-border bg-surface">
        {item.backdrop && <img src={item.backdrop} alt="" className="absolute inset-0 size-full object-cover opacity-25" />}
        <div className="relative flex flex-col gap-5 p-5 sm:flex-row">
          <Poster item={item} className="w-40 shrink-0 shadow-pop" />
          <div className="min-w-0 flex-1 space-y-3">
            <div>
              <h1 className="text-2xl font-semibold tracking-tight">{item.title} {item.year && <span className="font-normal text-text-2">({item.year})</span>}</h1>
              {item.original_title && item.original_title !== item.title && <div className="text-sm text-muted">{item.original_title}</div>}
            </div>
            <div className="flex flex-wrap items-center gap-2 text-[13px]">
              {item.rating > 0 && <Badge tone="warning"><Star className="size-3 fill-current" />{item.rating.toFixed(1)}</Badge>}
              {item.runtime > 0 && <Badge><Clock className="size-3" />{t('admin.runtime_min', { n: item.runtime })}</Badge>}
              {item.genres.map((g) => <Badge key={g}>{g}</Badge>)}
              {item.kind === 'series' && <Badge tone="info">{t('admin.n_seasons', { n: item.seasons })} · {t('admin.n_episodes', { n: item.episodes })}</Badge>}
            </div>
            <p className="max-w-3xl text-sm leading-relaxed text-text-2">{item.overview || <span className="text-muted">{item.metadata_at ? t('admin.no_overview') : tmdbConfigured ? t('admin.metadata_loading') : t('admin.no_overview')}</span>}</p>
            {!item.metadata_at && !tmdbConfigured && (
              <Alert tone="warning">{t('admin.tmdb_needed')} <Link to="/settings#integrations" className="font-medium text-primary hover:underline">{t('admin.tmdb_configure_link')}</Link></Alert>
            )}
            <dl className="grid max-w-3xl grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-[13px]">
              {item.director && <><dt className="text-muted">{item.kind === 'series' ? t('admin.created_by') : t('admin.director')}</dt><dd>{item.director}</dd></>}
              {item.actors && <><dt className="text-muted">{t('admin.cast')}</dt><dd>{item.actors}</dd></>}
              {item.release_date && <><dt className="text-muted">{t('admin.release')}</dt><dd>{fmtDate(item.release_date, lang)}</dd></>}
              <ItemCategory item={item} categoryId={categoryId ?? null} />
              <dt className="text-muted">{t('admin.external_ids')}</dt>
              <dd className="flex flex-wrap gap-3">
                {item.tmdb_id && <a className="inline-flex items-center gap-1 text-primary hover:underline" target="_blank" rel="noreferrer" href={`https://www.themoviedb.org/${item.kind === 'series' ? 'tv' : 'movie'}/${item.tmdb_id}`}>TMDB {item.tmdb_id}<ExternalLink className="size-3" /></a>}
                {item.imdb_id && <span>{item.imdb_id}</span>}
                {item.tvdb_id && <span>TVDB {item.tvdb_id}</span>}
                {item.trailer && <a className="inline-flex items-center gap-1 text-primary hover:underline" target="_blank" rel="noreferrer" href={`https://www.youtube.com/watch?v=${item.trailer}`}>{t('admin.trailer')}<ExternalLink className="size-3" /></a>}
              </dd>
            </dl>
            {item.metadata_error && <Alert tone="warning">{item.metadata_error}</Alert>}
            {canWrite && (
              <div className="flex flex-wrap gap-2">
                <Button size="sm" icon={<Link2 />} onClick={() => setFixing(true)}>{t('admin.fix_match')}</Button>
                <Button size="sm" icon={<RefreshCw />} loading={refresh.isPending}
                  onClick={() => refresh.mutateAsync({ id: item.id }).then(() => toast(t('admin.metadata_queued')), (e) => toast((e as Error).message, 'error'))}>{t('admin.refresh_metadata')}</Button>
              </div>
            )}
          </div>
        </div>
      </div>

      <div className="grid gap-5 lg:grid-cols-3">
        {item.kind === 'series' && (
          <Card className="lg:col-span-2"><CardHeader icon={<ListVideo />} title={t('admin.episodes')} /><CardBody><Episodes episodes={episodes} /></CardBody></Card>
        )}
        <Card className={item.kind === 'series' ? '' : 'lg:col-span-3'}>
          <CardHeader icon={<FileVideo />} title={t('admin.files_n', { n: files.length })} description={item.folder} />
          <CardBody className="space-y-2">
            {files.length === 0 && <p className="flex items-center gap-1.5 text-[13px] text-danger"><CircleAlert className="size-3.5" />{t('admin.no_files')}</p>}
            <FileList files={files} episodes={item.kind === 'series' ? episodes : undefined} />
          </CardBody>
        </Card>
      </div>
      {fixing && <FixMatchDrawer item={item} language={lib?.language ?? lang} onClose={() => setFixing(false)} />}
    </>
  );
}
