import { useEffect, useMemo, useState } from 'react';
import { Clapperboard, Film, Package, Pencil, Plus, Radio, Trash2 } from 'lucide-react';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { CatalogTerms } from './CatalogTerms';
import { TemplatesButton } from './CatalogTemplates';
import { useBouquet, useBouquets, useCategories, useAllLibraries, useDeleteBouquet, useDeleteBouquets, useReorderBouquets, useSaveBouquet, useStreams } from '../lib/queries';
import { fmtDate, formatLocale } from '../lib/format';
import { useSelection } from '../lib/listState';
import { BulkDeleteBar } from './BulkDeleteBar';
import type { Bouquet } from '../lib/types';
import {
  Alert, Button, Card, Checkbox, CheckList, DataTable, actionsColumn, FormModal, EmptyState, Field, Input, Menu, PageHeader, Select, Skeleton, useDeleteAction, useToastError, type Column,
} from '../components/ui';
import { LANGUAGES } from '../lib/languages';
import { useNewParam } from '../lib/useNewParam';

export function BouquetsPage() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const bouquets = useBouquets();
  const del = useDeleteBouquet();
  const deleteWith = useDeleteAction();
  const reorderBq = useReorderBouquets();
  const toastError = useToastError();
  const [drawer, setDrawer] = useState<Bouquet | 'new' | null>(null);
  useNewParam(() => setDrawer('new'));
  const { selected, setSelected, selection, clear } = useSelection();
  const delMany = useDeleteBouquets();
  const picked = (bouquets.data ?? []).filter((b) => selected.has(b.id));
  const pickedLines = picked.reduce((n, b) => n + b.user_count, 0);

  const remove = (b: Bouquet) => deleteWith({
    title: t('admin.delete_bouquet_title', { name: b.name }),
    description: b.user_count ? t('admin.delete_bouquet_desc', { n: b.user_count }) : undefined,
    action: () => del.mutateAsync(b.id),
  });

  const columns: Column<Bouquet>[] = [
    {
      key: 'name', header: t('admin.col_name'), sortValue: (b) => b.name,
      cell: (b) => (
        <div className="flex items-center gap-3">
          <div className="flex size-8 items-center justify-center rounded-md bg-primary-soft text-primary"><Package className="size-4" /></div>
          <span className="font-medium">{b.name}</span>
        </div>
      ),
    },
    {
      key: 'categories', header: t('admin.nav_categories'), align: 'right', hideBelow: 'sm', sortValue: (b) => b.category_count,
      cell: (b) => b.category_count,
    },
    {
      key: 'channels', header: t('admin.nav_streams'), align: 'right', sortValue: (b) => b.channel_count,
      cell: (b) => <span title={t('admin.bouquet_count_hint', { cats: b.category_count, single: b.stream_count })}>{b.channel_count.toLocaleString(formatLocale())}</span>,
    },
    {
      key: 'libraries', header: t('admin.nav_libraries'), align: 'right', hideBelow: 'sm', sortValue: (b) => b.library_count,
      cell: (b) => <span title={t('admin.bq_titles_hint', { n: b.title_count })}>{b.library_count}{b.title_count > 0 && <span className="ml-1 text-xs text-muted">· {b.title_count.toLocaleString(formatLocale())}</span>}</span>,
    },
    { key: 'users', header: t('admin.nav_lines'), align: 'right', sortValue: (b) => b.user_count, cell: (b) => b.user_count },
    { key: 'created', header: t('admin.col_created'), hideBelow: 'md', cell: (b) => <span className="text-text-2">{fmtDate(b.created_at, lang)}</span> },
    actionsColumn(t('admin.actions'), (b) => canWrite && (
        <Menu label={t('admin.actions')} items={[
          { label: t('admin.edit'), icon: <Pencil />, onSelect: () => setDrawer(b) },
          'separator',
          { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => remove(b) },
        ]} />
      ),
    ),
  ];

  return (
    <>
      <PageHeader title={t('admin.nav_bouquets')} description={t('admin.bouquets_sub')}
        actions={canWrite && <><TemplatesButton /><Button variant="primary" icon={<Plus />} onClick={() => setDrawer('new')}>{t('admin.new_bouquet')}</Button></>} />
      <CatalogTerms here="bouquets" />
      <Card>
        <DataTable
          rows={bouquets.data}
          columns={columns}
          rowKey={(b) => b.id}
          loading={bouquets.isLoading}
          onRowClick={canWrite ? (b) => setDrawer(b) : undefined}
          selection={canWrite ? selection : undefined}
          // drag a row: the order the apps list the bouquets in (lines with an order of their own keep it)
          reorder={canWrite ? (keys) => reorderBq.mutate(keys as number[], { onError: (e) => toastError(e) }) : undefined}
          empty={<EmptyState icon={<Package />} title={t('admin.empty_bouquets')} description={t('admin.bouquets_sub')}
            action={canWrite && <Button variant="primary" icon={<Plus />} onClick={() => setDrawer('new')}>{t('admin.new_bouquet')}</Button>} />}
        />
      </Card>
      {canWrite && (
        <BulkDeleteBar rows={picked} busy={delMany.isPending} onClear={clear}
          title={t(picked.length === 1 ? 'admin.delete_bouquets_title_one' : 'admin.delete_bouquets_title', { n: picked.length })}
          description={pickedLines ? t('admin.delete_bouquets_desc', { n: pickedLines }) : undefined}
          remove={delMany.mutateAsync} onDone={(failed) => setSelected(new Set(failed))} />
      )}
      {drawer && <BouquetDrawer key={drawer === 'new' ? 'new' : drawer.id} bouquet={drawer === 'new' ? undefined : drawer} onClose={() => setDrawer(null)} />}
    </>
  );
}

function BouquetDrawer({ bouquet, onClose }: { bouquet?: Bouquet; onClose: () => void }) {
  const { t } = useI18n();
  const streams = useStreams();
  const detail = useBouquet(bouquet?.id ?? null);
  const save = useSaveBouquet();
  const [name, setName] = useState(bouquet?.name ?? '');
  const cats = useCategories();
  const [ids, setIds] = useState<number[] | null>(bouquet ? null : []);
  const [catIds, setCatIds] = useState<number[] | null>(bouquet ? null : []);
  const [libIds, setLibIds] = useState<number[] | null>(bouquet ? null : []);
  const [vodLang, setVodLang] = useState(bouquet?.vod_language ?? '');
  const libs = useAllLibraries();
  // a new bouquet: into every package at once (a package is made of bouquets; the lines that exist keep theirs)
  const [allPackages, setAllPackages] = useState(false);

  useEffect(() => {
    if (!detail.data) return;
    if (ids === null) setIds(detail.data.stream_ids ?? []);
    if (catIds === null) setCatIds(detail.data.category_ids ?? []);
    if (libIds === null) setLibIds(detail.data.library_ids ?? []);
  }, [detail.data, ids, catIds, libIds]);

  const catOptions = useMemo(() => (cats.data ?? []).map((c) => ({
    id: c.id,
    label: c.name,
    // series categories hold library series (titles), movie categories streams and titles
    hint: c.category_type === 'series' ? t('admin.n_titles', { n: c.item_count ?? 0 })
      : c.category_type === 'vod' && c.item_count ? t('admin.n_channels_titles', { n: c.stream_count, m: c.item_count })
      : t(c.stream_count === 1 ? 'admin.n_channels_one' : 'admin.n_channels', { n: c.stream_count }),
    group: c.name.includes('|') ? c.name.split('|')[0].trim() : t('admin.other'),
    icon: c.category_type === 'series' ? <Clapperboard className="size-3.5 text-muted" />
      : c.category_type === 'vod' ? <Film className="size-3.5 text-muted" /> : <Radio className="size-3.5 text-muted" />,
  })).sort((a, b) => a.group.localeCompare(b.group)), [cats.data, t]);

  const options = useMemo(() => (streams.data ?? []).map((s) => ({
    id: s.id,
    label: s.name,
    hint: s.stream_slug,
    group: `${s.category_name || t('admin.uncategorized')} · ${t(s.stream_type === 'vod' ? 'admin.type_vod' : 'admin.type_live')}`,
    icon: s.stream_type === 'vod' ? <Film className="size-3.5 text-muted" /> : <Radio className="size-3.5 text-muted" />,
  })).sort((a, b) => a.group.localeCompare(b.group)), [streams.data, t]);

  const submit = async () => {
    if (!name.trim()) throw new Error(t('admin.required'));
    if (ids === null || catIds === null || libIds === null) return false; // the bouquet is still loading
    await save.mutateAsync({ id: bouquet?.id, body: { name: name.trim(), stream_ids: ids, category_ids: catIds, library_ids: libIds, vod_language: vodLang, ...(!bouquet && allPackages ? { all_packages: true } : {}) } });
  };

  return (
    <FormModal onClose={onClose} onSubmit={submit} width={560} saving={save.isPending}
      title={bouquet ? bouquet.name : t('admin.new_bouquet')} description={t('admin.bouquets_sub')}
      extraFooter={<span className="mr-auto self-center text-[13px] text-muted">{t('admin.bouquet_selection', { cats: catIds?.length ?? 0, single: ids?.length ?? 0 })}</span>}>
      {detail.isError && <Alert tone="danger">{detail.error.message}</Alert>}
      <Field label={t('admin.col_name')} required>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} maxLength={100} />}</Field>
      {!bouquet && <Checkbox checked={allPackages} onChange={setAllPackages} label={t('admin.bq_all_packages')} description={t('admin.bq_all_packages_hint')} />}
      <Field label={t('admin.nav_libraries')} hint={t('admin.bq_libraries_hint')}>
        {() => libIds === null || libs.isLoading ? <Skeleton className="h-20 w-full" /> : (
          <CheckList options={(libs.data ?? []).map((l) => ({ id: l.id, label: l.adult ? `${l.name} (+18)` : l.name, hint: t('admin.n_titles', { n: l.items }),
            icon: l.kind === 'series' ? <Clapperboard className="size-3.5 text-muted" /> : <Film className="size-3.5 text-muted" /> }))}
            value={libIds} onChange={setLibIds} allLabel={t('admin.select_all')} searchPlaceholder={t('admin.search')} emptyLabel={t('admin.no_results')} maxHeight={200} />
        )}
      </Field>
      <Field label={t('admin.vod_language')} hint={t('admin.bq_vod_language_hint')}>
        {(id) => <Select id={id} value={vodLang} onChange={(e) => setVodLang(e.target.value)}>
          <option value="">{t('admin.vod_language_none')}</option>
          {LANGUAGES.map(([code, label]) => <option key={code} value={code}>{label}</option>)}
        </Select>}
      </Field>
      <Field label={t('admin.bouquet_categories')} hint={t('admin.bouquet_categories_hint')}>
        {() => catIds === null || cats.isLoading ? <Skeleton className="h-40 w-full" /> : (
          <CheckList options={catOptions} value={catIds} onChange={setCatIds} allLabel={t('admin.select_all')}
            searchPlaceholder={t('admin.search')} emptyLabel={t('admin.no_results')} maxHeight={300} collapseAbove={40} />
        )}
      </Field>
      <Field label={t('admin.bouquet_single_channels')} hint={t('admin.bouquet_single_hint')}>
        {() => ids === null || streams.isLoading ? <Skeleton className="h-64 w-full" /> : (
          <CheckList options={options} value={ids} onChange={setIds} allLabel={t('admin.select_all')}
            searchPlaceholder={t('admin.search')} emptyLabel={t('admin.no_results')} maxHeight={440} />
        )}
      </Field>
    </FormModal>
  );
}
