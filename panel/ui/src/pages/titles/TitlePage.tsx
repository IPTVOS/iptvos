import { useState } from 'react';
import { Link, useParams } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { ArrowLeft, Clock, Layers, Play, FolderOpen, ExternalLink, FileVideo, ListVideo, Settings2, Star } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { fmtDate } from '../../lib/format';
import { useVODItem } from '../../lib/queries';
import type { TitleDetail } from '../../lib/types';
import { Alert, Badge, Button, Card, CardBody, CardHeader, CopyField, Skeleton } from '../../components/ui';
import { Poster } from '../vod/VODPage';
import { Episodes, FileList, ItemCategory, useRootPaths } from '../vod/VODItemPage';
import { Languages, PlayModal, streamLine } from './TitlePlaces';

/** Where the title is on the servers (its folders) – or, before it is there, where its files go. */
function Location({ d, files }: { d: TitleDetail; files: { node_id: number; node_name: string; root: string; rel_path: string }[] }) {
  const { t } = useI18n();
  const rootPath = useRootPaths();
  const dirs = new Map<string, string>();
  for (const f of files) {
    const top = f.rel_path.split('/')[0];
    const inDir = f.rel_path.includes('/');
    const p = `${rootPath(f.node_id, f.root) || f.root}${inDir ? `/${top}` : ''}`;
    dirs.set(`${f.node_name}:${p}`, p);
  }
  const target = d.targets.map((r) => ({ name: r.node_name, path: `${rootPath(r.node_id, r.root) || r.root}/${d.folder}${d.library.kind === 'series' ? '/Season NN' : ''}` }));
  return (
    <Card>
      <CardHeader icon={<FolderOpen />} title={t('admin.t_location')} />
      <CardBody className="space-y-3">
        {dirs.size > 0 ? <>
          {[...dirs.entries()].map(([k, p]) => (
            <CopyField key={k} label={k.split(':')[0]} value={p} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />
          ))}
        </> : <>
          <p className="text-xs text-text-2">{t('admin.t_location_target')}</p>
          {target.length === 0 && <p className="text-[13px] text-warning">{t('admin.library_no_roots')}</p>}
          {target.map((x) => <CopyField key={x.name + x.path} label={x.name} value={x.path} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />)}
        </>}
      </CardBody>
    </Card>
  );
}

/** Where the players find the title: its categories (by the library's rule, or placed by hand), bouquets, the manual category and its best file. */
function InApps({ d }: { d: TitleDetail }) {
  const { t } = useI18n();
  const item = useVODItem(d.item_id, false);
  const p = d.place ?? {};
  const st = streamLine(p.stream);
  return (
    <Card>
      <CardHeader icon={<Layers />} title={t('admin.tp_in_apps')} description={t('admin.tp_in_apps_sub')} />
      <CardBody className="space-y-3 text-[13px]">
        <div>
          <p className="mb-1 text-xs font-medium text-text-2">{t('admin.tp_categories')}</p>
          <div className="flex flex-wrap gap-1.5">
            {(p.categories ?? []).map((c, i) => <span key={i} title={c.auto ? t('admin.tp_auto_hint') : t('admin.tp_manual_hint')}><Badge tone={c.auto ? 'neutral' : 'info'}>{c.name || t('admin.tp_catch_all')}{!c.auto && ` · ${t('admin.tp_manual')}`}</Badge></span>)}
          </div>
        </div>
        <div>
          <p className="mb-1 text-xs font-medium text-text-2">{t('admin.nav_bouquets')}</p>
          {(p.bouquets ?? []).length ? <div className="flex flex-wrap gap-1.5">{(p.bouquets ?? []).map((b) => <Link key={b.id} to="/bouquets"><Badge>{b.name}</Badge></Link>)}</div>
            : <Alert tone="warning">{t('admin.tp_no_bouquet_long')}</Alert>}
        </div>
        {item.data && <dl className="grid grid-cols-1 gap-1.5"><ItemCategory item={item.data.item} categoryId={item.data.category_id} /></dl>}
        {p.stream && <div>
          <p className="mb-1 text-xs font-medium text-text-2">{t('admin.tp_stream')}</p>
          <div>{st.video}</div>
          {st.audio && <div className="text-xs text-muted">{st.audio}</div>}
          <Languages s={p.stream} />
        </div>}
      </CardBody>
    </Card>
  );
}

/** A movie or series – in the library or not yet: TMDB details, files and their quality, episodes and where the players find it. */
export function TitlePage({ kind }: { kind: 'movie' | 'series' }) {
  const { lib, tmdb } = useParams();
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const libraryId = Number(lib), tmdbId = Number(tmdb);
  const q = useQuery({
    queryKey: ['title-detail', libraryId, tmdbId],
    queryFn: () => api<TitleDetail>('GET', `/api/admin/titles/detail?library_id=${libraryId}&tmdb_id=${tmdbId}`),
    refetchInterval: 15_000,
  });
  const itemId = q.data?.item_id ?? 0;
  const item = useVODItem(itemId, false);
  const [play, setPlay] = useState<{ episodeId?: number; label: string } | null>(null);
  const back = `/${kind === 'movie' ? 'movies' : 'series'}`;
  if (q.isLoading) return <Skeleton className="h-96" />;
  if (q.isError) return <><Link to={back} className="mb-3 inline-flex items-center gap-1 text-sm text-muted hover:text-text"><ArrowLeft className="size-3.5" />{t(kind === 'movie' ? 'admin.nav_movies' : 'admin.nav_series')}</Link><Alert tone="danger">{(q.error as Error).message}</Alert></>;
  if (!q.data) return null;
  const d = q.data.details;
  const files = item.data?.files ?? [];
  const year = d.release_date ? d.release_date.slice(0, 4) : '';
  return (
    <>
      <Link to={back} className="mb-3 inline-flex items-center gap-1 text-sm text-muted hover:text-text"><ArrowLeft className="size-3.5" />{t(kind === 'movie' ? 'admin.nav_movies' : 'admin.nav_series')} · {q.data.library.name}</Link>
      <div className="relative mb-5 overflow-hidden rounded-xl border border-border bg-surface">
        {d.backdrop && <img src={d.backdrop} alt="" className="absolute inset-0 size-full object-cover opacity-20" />}
        <div className="relative flex flex-col gap-5 p-5 sm:flex-row">
          <Poster item={{ poster: d.poster, title: d.title }} className="w-40 shrink-0 shadow-pop" />
          <div className="min-w-0 flex-1 space-y-3">
            <div>
              <h1 className="text-2xl font-semibold tracking-tight">{d.title} {year && <span className="font-normal text-text-2">({year})</span>}</h1>
              {d.original_title && d.original_title !== d.title && <div className="text-sm text-muted">{d.original_title}</div>}
            </div>
            <div className="flex flex-wrap items-center gap-2 text-[13px]">
              {files.length > 0 ? <Badge tone="success" dot>{t('admin.in_library')}</Badge> : <Badge>{t('admin.t_not_in_library')}</Badge>}
              {d.rating > 0 && <Badge tone="warning"><Star className="size-3 fill-current" />{d.rating.toFixed(1)}</Badge>}
              {d.runtime > 0 && <Badge><Clock className="size-3" />{t('admin.runtime_min', { n: d.runtime })}</Badge>}
              {(d.genres ?? []).map((g) => <Badge key={g}>{g}</Badge>)}
            </div>
            <p className="max-w-3xl text-sm leading-relaxed text-text-2">{d.overview || t('admin.no_overview')}</p>
            <dl className="grid max-w-3xl grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-[13px]">
              {d.director && <><dt className="text-muted">{kind === 'series' ? t('admin.created_by') : t('admin.director')}</dt><dd>{d.director}</dd></>}
              {(d.actors ?? []).length > 0 && <><dt className="text-muted">{t('admin.cast')}</dt><dd>{(d.actors ?? []).slice(0, 8).join(', ')}</dd></>}
              {d.release_date && <><dt className="text-muted">{t('admin.release')}</dt><dd>{fmtDate(d.release_date, lang)}</dd></>}
              <dt className="text-muted">{t('admin.external_ids')}</dt>
              <dd className="flex flex-wrap gap-3">
                <a className="inline-flex items-center gap-1 text-primary hover:underline" target="_blank" rel="noreferrer" href={`https://www.themoviedb.org/${kind === 'series' ? 'tv' : 'movie'}/${d.id}`}>TMDB {d.id}<ExternalLink className="size-3" /></a>
                {d.imdb_id && <a className="inline-flex items-center gap-1 text-primary hover:underline" target="_blank" rel="noreferrer" href={`https://www.imdb.com/title/${d.imdb_id}/`}>{d.imdb_id}<ExternalLink className="size-3" /></a>}
                {d.trailer && <a className="inline-flex items-center gap-1 text-primary hover:underline" target="_blank" rel="noreferrer" href={`https://www.youtube.com/watch?v=${d.trailer}`}>{t('admin.trailer')}<ExternalLink className="size-3" /></a>}
              </dd>
            </dl>
            {canWrite && (
              <div className="flex flex-wrap gap-2">
                {itemId > 0 && files.length > 0 && <Button size="sm" variant="primary" icon={<Play />} onClick={() => setPlay({ label: d.title })}>{t('admin.tp_play')}</Button>}
                {itemId > 0 && <Link to={`/vod/${itemId}`} className="inline-flex items-center gap-1.5 rounded-md border border-border px-3 py-1.5 text-[13px] font-medium hover:bg-surface-2"><Settings2 className="size-3.5" />{t('admin.t_library_details')}</Link>}
              </div>
            )}
          </div>
        </div>
      </div>

      <div className="grid gap-5 lg:grid-cols-3">
        <div className="space-y-5 lg:col-span-2">
          {kind === 'series' && item.data && (
            <Card>
              <CardHeader icon={<ListVideo />} title={t('admin.episodes')} />
              <CardBody><Episodes episodes={item.data.episodes} /></CardBody>
            </Card>
          )}
          <Card>
            <CardHeader icon={<FileVideo />} title={t('admin.files_n', { n: files.length })} description={item.data?.item.folder} />
            <CardBody className="space-y-2">
              {files.length === 0 && <p className="text-[13px] text-muted">{t('admin.t_no_files')}</p>}
              <FileList files={files} episodes={kind === 'series' ? item.data?.episodes : undefined}
                onPlay={(f) => setPlay({ episodeId: f.episode_id ?? undefined, label: f.rel_path.split('/').pop() ?? d.title })} />
            </CardBody>
          </Card>
        </div>
        <div className="space-y-5">
          {itemId > 0 && <InApps d={q.data} />}
          <Location d={q.data} files={files} />
        </div>
      </div>
      {play && itemId > 0 && <PlayModal itemId={itemId} episodeId={play.episodeId} title={play.label} onClose={() => setPlay(null)} />}
    </>
  );
}
