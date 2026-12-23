import { useEffect, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { ChevronLeft, ChevronRight, CircleAlert, Clapperboard, Film, Library, LoaderCircle, Star } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { useLibraries, useTMDBStatus, useVODItems } from '../../lib/queries';
import type { VODItem } from '../../lib/types';
import { Alert, Button, buttonClass, Card, EmptyState, PageHeader, SearchInput, Segmented, Select, Skeleton, Toolbar, cn } from '../../components/ui';

export const resLabel = (r: number) => (r >= 2160 ? '4K' : r >= 1080 ? '1080p' : r >= 720 ? '720p' : r > 0 ? 'SD' : '');

export function Poster({ item, className }: { item: Pick<VODItem, 'poster' | 'title'>; className?: string }) {
  const [broken, setBroken] = useState(false);
  return (
    <div className={cn('relative aspect-[2/3] overflow-hidden rounded-md bg-surface-3', className)}>
      {item.poster && !broken
        ? <img src={item.poster} alt="" loading="lazy" onError={() => setBroken(true)} className="size-full object-cover" />
        : <div className="flex size-full flex-col items-center justify-center gap-2 p-3 text-center text-muted"><Film className="size-6" /><span className="line-clamp-3 text-xs">{item.title}</span></div>}
    </div>
  );
}

/** `pending` false: no TMDB key, so missing metadata is not "loading". */
function Tile({ it, pending = true }: { it: VODItem; pending?: boolean }) {
  const { t } = useI18n();
  return (
    <Link to={`/vod/${it.id}`} className="group block space-y-1.5">
      <div className="relative">
        <Poster item={it} className="transition-transform group-hover:scale-[1.02] group-hover:shadow-pop" />
        <div className="absolute top-1.5 left-1.5 flex gap-1">
          {resLabel(it.max_resolution) && <span className="rounded bg-black/70 px-1.5 py-0.5 text-[10px] font-semibold text-white">{resLabel(it.max_resolution)}</span>}
        </div>
        {!it.metadata_at && pending && <span className="absolute top-1.5 right-1.5 rounded-full bg-black/70 p-1 text-white" title={t('admin.metadata_loading')}><LoaderCircle className="size-3 animate-spin" /></span>}
        {it.metadata_error && <span className="absolute top-1.5 right-1.5 rounded-full bg-danger p-1 text-white" title={it.metadata_error}><CircleAlert className="size-3" /></span>}
      </div>
      <div className="min-w-0">
        <div className="truncate text-[13px] font-medium text-text group-hover:text-primary" title={it.title}>{it.title}</div>
        <div className="flex items-center gap-1.5 text-xs text-muted">
          {it.year && <span>{it.year}</span>}
          {it.rating > 0 && <span className="flex items-center gap-0.5"><Star className="size-3 fill-current text-warning" />{it.rating.toFixed(1)}</span>}
          {it.kind === 'series' && <span>{t('admin.n_episodes', { n: it.episodes })}</span>}
        </div>
      </div>
    </Link>
  );
}

export function VODPage() {
  const { t } = useI18n();
  const libs = useLibraries();
  const tmdb = useTMDBStatus();
  const tmdbConfigured = tmdb.data?.configured !== false;
  // search, filter, sort and page live in the URL so "back" returns to the same view
  const [params, setParams] = useSearchParams();
  const libraryId = Number(params.get('library')) || libs.data?.[0]?.id || 0;
  const debounced = params.get('q') ?? '';
  const filter = params.get('filter') || 'all';
  const sort = params.get('sort') || 'added';
  const page = Math.max(1, Number(params.get('page')) || 1);
  const [q, setQ] = useState(debounced);
  const update = (patch: Record<string, string>) => setParams((prev) => {
    const next = new URLSearchParams(prev);
    for (const [k, v] of Object.entries(patch)) { if (v) next.set(k, v); else next.delete(k); }
    return next;
  }, { replace: true });
  useEffect(() => {
    const h = setTimeout(() => { if (q !== debounced) update({ q, page: '' }); }, 250);
    return () => clearTimeout(h);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q]);
  const setFilter = (v: string) => update({ filter: v === 'all' ? '' : v, page: '' });
  const setSort = (v: string) => update({ sort: v === 'added' ? '' : v, page: '' });
  const setPage = (p: number) => update({ page: p > 1 ? String(p) : '' });
  const items = useVODItems({ library_id: libraryId, q: debounced, filter, sort, page });
  const data = items.data;
  const pages = data ? Math.max(1, Math.ceil(data.total / data.per_page)) : 1;
  const lib = libs.data?.find((l) => l.id === libraryId);

  if (libs.data && libs.data.length === 0) {
    return <><PageHeader title={t('admin.nav_vod')} /><Card><EmptyState icon={<Library />} title={t('admin.empty_libraries')} description={t('admin.vod_setup_hint')}
      action={<Link to="/libraries" className={buttonClass({ variant: 'primary' })}>{t('admin.nav_libraries')}</Link>} /></Card></>;
  }
  return (
    <>
      <PageHeader title={t('admin.nav_vod')} description={lib ? `${lib.items.toLocaleString()} ${lib.kind === 'movie' ? t('admin.movies') : t('admin.series')} · ${lib.files.toLocaleString()} ${t('admin.files')}` : undefined} />
      <div className="mb-4 flex flex-wrap gap-2">
        {(libs.data ?? []).map((l) => (
          <button key={l.id} type="button" aria-pressed={l.id === libraryId} onClick={() => { setQ(''); setParams({ library: String(l.id) }); }}
            className={cn('flex items-center gap-2 rounded-full border px-3 py-1.5 text-sm font-medium transition-colors',
              l.id === libraryId ? 'border-primary bg-primary-soft text-primary' : 'border-border text-text-2 hover:bg-surface-2')}>
            <Clapperboard className="size-3.5" />{l.name}<span className="tabular text-xs opacity-70">{l.items.toLocaleString()}</span>
          </button>
        ))}
      </div>
      <Card>
        <div className="border-b border-border p-3">
          <Toolbar>
            <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} className="w-full sm:w-72" />
            <Segmented value={filter} onChange={setFilter} size="sm" options={[
              { value: 'all', label: t('admin.filter_all') }, { value: 'missing', label: t('admin.filter_no_metadata') }, { value: 'failed', label: t('admin.filter_failed') },
            ]} />
            <div className="w-full sm:w-48 sm:ml-auto">
              <Select value={sort} onChange={(e) => setSort(e.target.value)} aria-label={t('admin.sort')}>
                <option value="added">{t('admin.sort_added')}</option><option value="title">{t('admin.sort_title')}</option>
                <option value="year">{t('admin.sort_year')}</option><option value="rating">{t('admin.sort_rating')}</option>
              </Select>
            </div>
          </Toolbar>
        </div>
        <div className="p-4">
          {!tmdbConfigured && (
            <Alert tone="warning" className="mb-4">{t('admin.tmdb_needed')} <Link to="/settings#integrations" className="font-medium text-primary hover:underline">{t('admin.tmdb_configure_link')}</Link></Alert>
          )}
          {items.isLoading && (
            <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-6 xl:grid-cols-8">
              {Array.from({ length: 8 }, (_, i) => <div key={i} className="space-y-1.5"><Skeleton className="aspect-[2/3]" /><Skeleton className="h-3.5 w-3/4" /></div>)}
            </div>
          )}
          {items.isError && <Alert tone="danger">{(items.error as Error).message}</Alert>}
          {data && data.items.length === 0 && <EmptyState title={t('admin.no_results')} />}
          <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-6 xl:grid-cols-8">
            {(data?.items ?? []).map((it) => <Tile key={it.id} it={it} pending={tmdbConfigured} />)}
          </div>
        </div>
        {pages > 1 && (
          <div className="flex items-center justify-end gap-2 border-t border-border px-4 py-2.5 text-[13px] text-muted">
            <span className="tabular">{page} / {pages}</span>
            <Button size="icon-sm" icon={<ChevronLeft />} aria-label={t('ui.prev_page')} disabled={page <= 1} onClick={() => setPage(page - 1)} />
            <Button size="icon-sm" icon={<ChevronRight />} aria-label={t('ui.next_page')} disabled={page >= pages} onClick={() => setPage(page + 1)} />
          </div>
        )}
      </Card>
    </>
  );
}
