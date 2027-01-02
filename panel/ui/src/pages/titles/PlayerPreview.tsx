import { Link, useSearchParams } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { Clapperboard, Eye, Tv } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import type { User } from '../../lib/types';
import { searchLines, useBouquets, useLibraries, useLine } from '../../lib/queries';
import { Alert, Badge, Card, CardBody, ComboBox, EmptyState, Field, MultiSelect, PageHeader, Segmented, Skeleton } from '../../components/ui';
import { Poster } from '../vod/Poster';

type PreviewCategory = {
  id: number; name: string; auto: boolean; adult: boolean; titles: number; library_id: number;
  /** languages: of a title that is there in several the line may see – what its page offers, this entry's own first */
  samples: { item_id: number; title: string; year: number | null; poster: string; languages?: string[] }[];
};

/** What a line's player shows under Movies or Series: the categories in their order, with their titles – the same code as the player API. */
export function PlayerPreview() {
  const { t } = useI18n();
  const [sp, setSp] = useSearchParams();
  const kind = sp.get('kind') === 'series' ? 'series' : 'movie';
  const as = (sp.get('as') as 'line' | 'bouquets' | 'all') || 'line';
  const userId = Number(sp.get('user') || 0);
  const bouquetIds = (sp.get('bouquets') ?? '').split(',').map(Number).filter((n) => n > 0);
  const set = (k: string, v: string) => { const n = new URLSearchParams(sp); if (v) n.set(k, v); else n.delete(k); setSp(n, { replace: true }); };
  const line = useLine(as === 'line' && userId > 0 ? String(userId) : undefined);
  const bouquets = useBouquets();
  const libs = useLibraries();
  const ready = as === 'all' || (as === 'line' ? userId > 0 : bouquetIds.length > 0);
  const params = new URLSearchParams({ kind });
  if (as === 'line') params.set('user_id', String(userId));
  if (as === 'bouquets') params.set('bouquet_ids', bouquetIds.join(','));
  const q = useQuery({
    queryKey: ['vod-preview', params.toString()],
    queryFn: () => api<{ categories: PreviewCategory[]; listing?: 'work' | 'each' }>('GET', `/api/admin/vod/preview?${params}`),
    enabled: ready,
  });
  const user = line.data;
  const seen = as === 'line' ? (user?.bouquet_ids ?? []) : as === 'bouquets' ? bouquetIds : [];
  // libraries of this kind the selection does not reach (the usual reason for an empty list)
  const missing = (libs.data ?? []).filter((l) => l.kind === kind && l.enabled && seen.length > 0 && !l.bouquet_ids.some((b) => seen.includes(b)));
  const cats = q.data?.categories ?? [];
  const total = cats.reduce((a, c) => Math.max(a, c.titles), 0);
  // titles in several languages: every tile gets the line for them, so the rows stay even
  const several = cats.some((c) => c.samples.some((s) => s.languages?.length));
  return (
    <>
      <PageHeader title={t('admin.pp_title')} description={t('admin.pp_sub')} />
      <Card className="mb-5">
        <CardBody className="grid gap-4 md:grid-cols-[auto_auto_1fr] md:items-end">
          <Field label={t('admin.pp_show')}>
            {() => <Segmented<'movie' | 'series'> value={kind} onChange={(v) => set('kind', v)} options={[
              { value: 'movie', label: <><Clapperboard className="size-3.5" />{t('admin.nav_movies')}</> }, { value: 'series', label: <><Tv className="size-3.5" />{t('admin.nav_series')}</> },
            ]} />}
          </Field>
          <Field label={t('admin.pp_as')}>
            {() => <Segmented<'line' | 'bouquets' | 'all'> value={as} onChange={(v) => set('as', v)} options={[
              { value: 'line', label: t('admin.pp_as_line') }, { value: 'bouquets', label: t('admin.nav_bouquets') }, { value: 'all', label: t('admin.pp_as_all') },
            ]} />}
          </Field>
          {as === 'line' && <Field label={t('admin.pp_line')}>
            {(id) => <ComboBox<User> id={id} value={user ?? null} onChange={(u) => set('user', u ? String(u.id) : '')} search={(q) => searchLines(q, 25)}
              getKey={(u) => u.id} getLabel={(u) => u.username} placeholder={t('admin.pp_pick_line')} minCharsLabel={t('admin.tk_channel_min', { n: 2 })} emptyLabel={t('admin.no_results')}
              loadingLabel={t('admin.tk_channel_searching')} errorLabel={t('admin.tk_channel_failed')} clearLabel={t('admin.remove')} />}
          </Field>}
          {as === 'bouquets' && <Field label={t('admin.nav_bouquets')}>
            {() => <MultiSelect value={bouquetIds} onChange={(ids) => set('bouquets', ids.join(','))} placeholder={t('admin.add_bouquet')} emptyLabel={t('admin.no_results')} removeLabel={t('admin.remove')}
              options={(bouquets.data ?? []).map((b) => ({ id: b.id, label: b.name }))} />}
          </Field>}
        </CardBody>
      </Card>
      {as === 'line' && user && seen.length === 0 && <Alert tone="info" className="mb-4">{t('admin.pp_no_bouquets')}</Alert>}
      {missing.length > 0 && (
        <Alert tone="warning" className="mb-4">
          {t('admin.pp_missing', { libs: missing.map((l) => l.name).join(', ') })}{' '}
          <Link to="/libraries" className="font-medium underline">{t('admin.nav_libraries')}</Link>
        </Alert>
      )}
      {!ready && <EmptyState icon={<Eye />} title={t('admin.pp_pick')} />}
      {ready && q.isLoading && <Skeleton className="h-64" />}
      {q.isError && <Alert tone="danger">{(q.error as Error).message}</Alert>}
      {ready && q.data && cats.length === 0 && <EmptyState icon={<Eye />} title={t('admin.pp_empty')} description={t('admin.pp_empty_desc')} />}
      {cats.length > 0 && <p className="mb-3 max-w-3xl text-sm text-text-2">{t('admin.pp_summary', { n: cats.length, max: total })}{several && ` ${t(q.data?.listing === 'work' ? 'admin.pp_versions_work' : 'admin.pp_versions_each')}`}</p>}
      <div className="space-y-5">
        {cats.map((c, i) => (
          <section key={`${c.id}-${c.library_id}`}>
            <div className="mb-2 flex flex-wrap items-center gap-2">
              <span className="w-6 text-right text-xs text-muted tabular">{i + 1}</span>
              <h2 className="text-sm font-semibold">{c.name}</h2>
              <span className="text-xs text-muted tabular">{t('admin.pp_titles', { n: c.titles })}</span>
              {c.id === 0 ? <Badge>{t('admin.tp_catch_all')}</Badge> : c.auto ? <Badge tone="info">{t('admin.pp_auto_cat')}</Badge> : <Badge>{t('admin.pp_manual_cat')}</Badge>}
              {c.adult && <Badge tone="danger">18+</Badge>}
            </div>
            <div className="flex gap-2.5 overflow-x-auto pb-1 pl-8">
              {c.samples.map((s) => (
                <Link key={s.item_id} to={`/vod/${s.item_id}`} className="w-24 shrink-0" title={s.year ? `${s.title} (${s.year})` : s.title}>
                  <Poster item={s} />
                  <span className="mt-1 block truncate text-xs text-text-2">{s.title}</span>
                  {several && <span className="block truncate text-[11px] text-muted uppercase">{s.languages?.length ? <><span className="sr-only">{t('admin.pp_languages')}: </span>{s.languages.join(' · ')}</> : '\u00a0'}</span>}
                </Link>
              ))}
              {c.titles > c.samples.length && <div className="flex w-24 shrink-0 items-center justify-center rounded-md border border-dashed border-border text-xs text-muted">+{c.titles - c.samples.length}</div>}
            </div>
          </section>
        ))}
      </div>
    </>
  );
}
