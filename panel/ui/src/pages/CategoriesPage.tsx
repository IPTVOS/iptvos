import { useEffect, useMemo, useState } from 'react';
import { FolderTree, ListPlus, Pencil, Plus, Trash2, X } from 'lucide-react';
import { useAuth } from '../lib/auth';
import { useSelection, useTextFilter } from '../lib/listState';
import { useI18n } from '../lib/i18n';
import { CatalogTerms } from './CatalogTerms';
import { TemplatesButton } from './CatalogTemplates';
import { useCategories, useCategoryTitles, useDeleteCategories, useDeleteCategory, useReorderCategories, useSaveCategory, useSearchTitles, useSetCategoryTitles, useSettings } from '../lib/queries';
import type { Category, LibraryTitle } from '../lib/types';
import { Poster } from './vod/Poster';
import { BulkDeleteBar } from './BulkDeleteBar';
import { LANGUAGES, guideLanguageName, keptGuideLanguages } from '../lib/languages';
import {
  Alert, Badge, Button, Card, DataTable, actionsColumn, FormModal, Modal, EmptyState, Field, Input, Menu, PageHeader, RefreshButton, SearchInput, Segmented, Switch, Toolbar, useDeleteAction, useToast, type Column, Select,
} from '../components/ui';
import { useNewParam } from '../lib/useNewParam';

type Kind = 'live' | 'vod' | 'series';

const categoryText = (c: Category) => c.name;

export function CategoriesPage() {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const cats = useCategories();
  const reorder = useReorderCategories();
  const del = useDeleteCategory();
  const deleteWith = useDeleteAction();
  const toast = useToast();
  const [kind, setKind] = useState<Kind>('live');
  const [drawer, setDrawer] = useState<Category | 'new' | null>(null);
  useNewParam(() => setDrawer('new'));
  const [titles, setTitles] = useState<Category | null>(null);
  const [q, setQ] = useState('');

  const ordered = useMemo(() => (cats.data ?? [])
    .filter((c) => c.category_type === kind)
    .sort((a, b) => a.sort_order - b.sort_order || a.name.localeCompare(b.name)), [cats.data, kind]);
  const rows = useTextFilter(ordered, q, categoryText);
  // the action takes the selected rows the tab and search show, never hidden ones
  const { selected, setSelected, selection, clear } = useSelection();
  const delMany = useDeleteCategories();
  const picked = rows.filter((c) => selected.has(c.id));
  const pickedStreams = picked.reduce((n, c) => n + c.stream_count, 0);
  const pickedTitles = picked.reduce((n, c) => n + (c.item_count ?? 0), 0);
  const pickedBouquets = picked.reduce((n, c) => n + (c.bouquet_count ?? 0), 0);


  const remove = (c: Category) => deleteWith({
    title: t('admin.delete_category_title', { name: c.name }),
    description: [
      c.stream_count ? t('admin.delete_category_desc', { n: c.stream_count }) : '',
      c.item_count ? t('admin.delete_category_titles_desc', { n: c.item_count }) : '',
      c.bouquet_count ? t('admin.delete_category_bouquets_desc', { n: c.bouquet_count }) : '',
      c.playout_count ? t('admin.delete_category_playout_desc', { n: c.playout_count }) : '',
    ].filter(Boolean).join(' ') || undefined,
    action: () => del.mutateAsync(c.id),
  });

  const columns: Column<Category>[] = [
    { key: 'order', header: '#', className: 'w-10', cell: (c) => <span className="tabular text-muted">{ordered.indexOf(c) + 1}</span> },
    { key: 'name', header: t('admin.col_name'), cell: (c) => <span className="flex items-center gap-2"><span className="font-medium">{c.name}</span>{c.is_adult && <Badge tone="danger">18+</Badge>}{c.auto && <span title={t('admin.cat_auto_hint')}><Badge tone="info">{t(`admin.cat_auto_${c.auto.type}`)}</Badge></span>}</span> },
    ...(kind !== 'series' ? [{ key: 'streams', header: t('admin.nav_streams'), align: 'right', cell: (c) => c.stream_count } as Column<Category>] : []),
    ...(kind !== 'live' ? [{ key: 'titles', header: t('admin.cat_col_titles'), align: 'right', cell: (c) => c.item_count } as Column<Category>] : []),
    // an automatic category gathers titles by its rule: their language is the library's
    ...(kind !== 'live' ? [{ key: 'lang', header: t('admin.cat_col_language'), cell: (c) => c.auto ? <span className="text-muted">–</span> : c.content_language
      ? <span>{languageName(c.content_language)}</span> : <span className="text-muted">{t('admin.cat_lang_library')}</span> } as Column<Category>] : []),
    actionsColumn(t('admin.actions'), (c) => canWrite && (
        <Menu label={t('admin.actions')} items={[
          { label: t('admin.rename'), icon: <Pencil />, onSelect: () => setDrawer(c) },
          ...(c.category_type !== 'live' ? [{ label: t('admin.cat_manage_titles'), icon: <ListPlus />, onSelect: () => setTitles(c) }] : []),
          'separator',
          { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => remove(c) },
        ]} />
      ),
    ),
  ];

  const count = (k: Kind) => (cats.data ?? []).filter((c) => c.category_type === k).length;
  return (
    <>
      <PageHeader title={t('admin.nav_categories')} description={t('admin.categories_sub')}
        actions={<>
          <RefreshButton keys={['categories']} />
          {canWrite && <TemplatesButton />}
          {canWrite && <Button variant="primary" icon={<Plus />} onClick={() => setDrawer('new')}>{t('admin.new_category')}</Button>}
        </>} />
      <CatalogTerms here="categories" />
      <Card>
        <Toolbar>
          <Segmented<Kind> value={kind} onChange={setKind} size="sm" options={[
            { value: 'live', label: t('admin.type_live'), count: count('live') },
            { value: 'vod', label: t('admin.type_vod'), count: count('vod') },
            { value: 'series', label: t('admin.type_series'), count: count('series') },
          ]} />
          <span className="hidden text-[13px] text-muted lg:inline">{t('admin.categories_order_hint')}</span>
          <div className="flex-1" />
          <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} />
        </Toolbar>
        {kind === 'series' && <div className="px-4 pb-3"><Alert tone="info">{t('admin.cat_series_hint')}</Alert></div>}
        <DataTable
          rows={cats.data ? rows : undefined}
          columns={columns}
          rowKey={(c) => c.id}
          loading={cats.isLoading}
          onRowClick={canWrite ? (c) => setDrawer(c) : undefined}
          selection={canWrite ? selection : undefined}
          // drag a row: the new order of this type's categories (not while a search hides some)
          reorder={canWrite && !q ? (keys) => reorder.mutate(keys as number[], { onError: (e) => toast((e as Error).message, 'error') }) : undefined}
          empty={q ? <EmptyState icon={<FolderTree />} title={t('admin.no_results')} /> : <EmptyState icon={<FolderTree />} title={t('admin.empty_categories')}
            action={canWrite && <Button variant="primary" icon={<Plus />} onClick={() => setDrawer('new')}>{t('admin.new_category')}</Button>} />}
        />
      </Card>
      {canWrite && (
        <BulkDeleteBar rows={picked} busy={delMany.isPending} onClear={clear}
          title={t('admin.delete_categories_title', { n: picked.length })}
          description={[
            pickedStreams ? t('admin.delete_categories_desc', { n: pickedStreams }) : '',
            pickedTitles ? t('admin.delete_categories_titles_desc', { n: pickedTitles }) : '',
            pickedBouquets ? t('admin.delete_categories_bouquets_desc', { n: pickedBouquets }) : '',
            picked.some((c) => c.playout_count) ? t('admin.delete_categories_playout_desc') : '',
          ].filter(Boolean).join(' ') || undefined}
          remove={delMany.mutateAsync} onDone={(failed) => setSelected(new Set(failed))} />
      )}
      {titles && <CategoryTitlesModal category={titles} onClose={() => setTitles(null)} />}
      {drawer && <CategoryDrawer key={drawer === 'new' ? 'new' : drawer.id} category={drawer === 'new' ? undefined : drawer} defaultType={kind} onClose={() => setDrawer(null)} />}
    </>
  );
}

function CategoryDrawer({ category, defaultType, onClose }: { category?: Category; defaultType: Kind; onClose: () => void }) {
  const { t } = useI18n();
  const save = useSaveCategory();
  const [name, setName] = useState(category?.name ?? '');
  const [type, setType] = useState<Kind>((category?.category_type as Kind) ?? defaultType);
  const [adult, setAdult] = useState(category?.is_adult ?? false);
  const [lang, setLang] = useState(category?.content_language ?? '');
  // a live category: how its channels' guide is shown
  const kept = keptGuideLanguages(useSettings().data?.values.epg_languages);
  const [guideLang, setGuideLang] = useState(category?.epg_language ?? '');
  const [fill, setFill] = useState(category?.epg_fill ?? 0);
  const [fillText, setFillText] = useState(category?.epg_fill_text ?? '');

  const submit = async () => {
    if (!name.trim()) throw new Error(t('admin.required'));
    const language = type === 'live' || category?.auto ? {} : { content_language: lang };
    const saved = await save.mutateAsync({ id: category?.id, body: category ? { name: name.trim(), is_adult: adult, ...language } : { name: name.trim(), category_type: type, is_adult: adult, ...language } });
    const guide = { epg_language: kept.includes(guideLang) ? guideLang : '', epg_fill: fill, epg_fill_text: fillText.trim() };
    const was = { epg_language: category?.epg_language ?? '', epg_fill: category?.epg_fill ?? 0, epg_fill_text: category?.epg_fill_text ?? '' };
    if (type === 'live' && JSON.stringify(guide) !== JSON.stringify(was)) await save.mutateAsync({ id: saved.id, body: guide });
  };
  return (
    <FormModal onClose={onClose} onSubmit={submit} width={420} saving={save.isPending}
      title={category ? category.name : t('admin.new_category')} description={t('admin.categories_sub')}>
      <Field label={t('admin.col_name')} required>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} maxLength={100} />}</Field>
      <Field label={t('admin.f_type')} hint={category ? t('admin.category_type_fixed') : undefined}>
        {() => category ? <div><Badge>{t(`admin.type_${type}`)}</Badge></div> : (
          <Segmented<Kind> value={type} onChange={setType} options={[
            { value: 'live', label: t('admin.type_live') }, { value: 'vod', label: t('admin.type_vod') }, { value: 'series', label: t('admin.type_series') },
          ]} />
        )}
      </Field>
      {type !== 'live' && !category?.auto && (
        <Field label={t('admin.cat_language')} hint={t(category ? 'admin.cat_language_hint' : 'admin.cat_language_new_hint')}>
          {(id) => (
            <Select id={id} value={lang} onChange={(e) => setLang(e.target.value)}>
              <option value="">{t(category ? 'admin.cat_lang_library' : 'admin.cat_lang_auto')}</option>
              {LANGUAGES.map(([code, label]) => <option key={code} value={code}>{label}</option>)}
            </Select>
          )}
        </Field>
      )}
      {type === 'live' && kept.length > 0 && (
        <Field label={t('admin.epg_language')} hint={t('admin.cat_epg_language_hint')}>
          {(id) => (
            <Select id={id} value={kept.includes(guideLang) ? guideLang : ''} onChange={(e) => setGuideLang(e.target.value)}>
              <option value="">{t('admin.epg_language_first')}</option>
              {kept.map((code) => <option key={code} value={code}>{guideLanguageName(code)}</option>)}
            </Select>
          )}
        </Field>
      )}
      {type === 'live' && (
        <Field label={t('admin.cat_epg_fill')} hint={t('admin.cat_epg_fill_hint')}>
          {(id) => (
            <Select id={id} value={String(fill)} onChange={(e) => setFill(Number(e.target.value))}>
              <option value="0">{t('admin.off')}</option>
              {[1, 2, 3, 4, 5, 6].map((h) => <option key={h} value={h}>{t(h === 1 ? 'admin.cat_epg_fill_hours_one' : 'admin.cat_epg_fill_hours', { n: h })}</option>)}
            </Select>
          )}
        </Field>
      )}
      {type === 'live' && fill > 0 && (
        <Field label={t('admin.cat_epg_fill_text')} hint={t('admin.cat_epg_fill_text_hint')}>
          {(id) => <Input id={id} value={fillText} onChange={(e) => setFillText(e.target.value)} maxLength={100} placeholder="{channel}" />}
        </Field>
      )}
      <Switch checked={adult} onChange={setAdult} label={t('admin.adult_flag')} description={t('admin.adult_flag_desc')} />
    </FormModal>
  );
}

/** Library titles of a movie / series category: the assigned ones and a search to add more. */
function CategoryTitlesModal({ category, onClose }: { category: Category; onClose: () => void }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const toast = useToast();
  const kind = category.category_type === 'series' ? 'series' : 'movie';
  const assigned = useCategoryTitles(category.id);
  const set = useSetCategoryTitles();
  const [q, setQ] = useState('');
  const [debounced, setDebounced] = useState('');
  useEffect(() => { const h = setTimeout(() => setDebounced(q.trim()), 250); return () => clearTimeout(h); }, [q]);
  const found = useSearchTitles(kind, debounced);
  const candidates = (found.data ?? []).filter((x) => !x.category_ids.includes(category.id));

  const run = async (body: { add?: number[]; remove?: number[] }) => {
    try {
      const r = await set.mutateAsync({ id: category.id, ...body });
      if (r.added > 1) toast(t('admin.cat_titles_added', { n: r.added }));
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  const row = (x: LibraryTitle, action: React.ReactNode, note?: React.ReactNode) => (
    <div key={x.id} className="flex items-center gap-3 py-2">
      <Poster item={x} className="w-9 shrink-0" />
      <div className="min-w-0 flex-1">
        <div className="truncate text-sm font-medium">{x.title}{x.year ? <span className="font-normal text-muted"> ({x.year})</span> : null}</div>
        <div className="truncate text-xs text-muted">{x.library_name}{x.genres[0] ? ` · ${x.genres[0]}` : ''}{note}</div>
      </div>
      {canWrite && action}
    </div>
  );
  return (
    <Modal open onClose={onClose} width={620} title={t('admin.cat_titles_title', { name: category.name })} description={t('admin.cat_titles_desc')}
      footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
      <div>
        <div className="mb-1 text-[13px] font-medium">{t('admin.cat_titles_assigned', { n: assigned.data?.length ?? 0 })}</div>
        {assigned.data && assigned.data.length === 0 && <p className="py-2 text-[13px] text-muted">{t('admin.cat_titles_empty')}</p>}
        <div className="max-h-64 divide-y divide-border overflow-y-auto">
          {(assigned.data ?? []).map((x) => row(x,
            <Button variant="ghost" size="icon-sm" icon={<X />} aria-label={t('admin.remove')} disabled={set.isPending} onClick={() => run({ remove: [x.id] })} />))}
        </div>
      </div>
      {canWrite && (
        <div>
          <div className="mb-2 flex flex-wrap items-center gap-2">
            <span className="text-[13px] font-medium">{t('admin.cat_titles_add')}</span>
            <span className="flex-1" />
            {candidates.length > 1 && (
              <Button size="sm" icon={<ListPlus />} loading={set.isPending} onClick={() => run({ add: candidates.map((x) => x.id) })}>
                {t('admin.cat_titles_add_all', { n: candidates.length })}
              </Button>
            )}
          </div>
          <SearchInput value={q} onChange={setQ} placeholder={t('admin.cat_titles_search')} className="w-full sm:w-full" />
          {found.data && candidates.length === 0 && <p className="py-2 text-[13px] text-muted">{t('admin.no_results')}</p>}
          <div className="mt-1 max-h-72 divide-y divide-border overflow-y-auto">
            {candidates.map((x) => row(x,
              <Button size="sm" icon={<Plus />} disabled={set.isPending} onClick={() => run({ add: [x.id] })}>{t('admin.add')}</Button>,
              x.category_id ? <> · {t('admin.cat_titles_in', { name: x.category_name })}</> : null))}
          </div>
        </div>
      )}
    </Modal>
  );
}

/** A content language's name ("tr-TR" → "Türkçe"). */
function languageName(code: string) {
  return LANGUAGES.find(([c]) => c === code)?.[1] ?? code;
}
