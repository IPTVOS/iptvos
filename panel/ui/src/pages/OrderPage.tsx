import { useEffect, useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { FolderTree, Package, Save, Tv, Undo2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { useBouquets, useCategories } from '../lib/queries';
import { SortableList, type SortItem } from '../components/SortableList';
import { Alert, Badge, Button, Card, CardBody, Checkbox, Field, Input, PageHeader, Segmented, Select, Skeleton, Tabs, useToast } from '../components/ui';
import { bouquetHint } from '../lib/bouquets';

type Tab = 'bouquets' | 'categories' | 'channels';
type CatType = 'live' | 'vod' | 'series';
const same = (a: number[], b: number[]) => a.length === b.length && a.every((x, i) => x === b[i]);

/** Bar at the bottom while there are unsaved changes. */
function SaveBar({ dirty, busy, onUndo, onSave, extra }: { dirty: boolean; busy: boolean; onUndo: () => void; onSave: () => void; extra?: React.ReactNode }) {
  const { t } = useI18n();
  if (!dirty) return null;
  return (
    <div className="fixed right-0 bottom-[var(--bb-h,0px)] left-[var(--sb-w,0px)] z-20 border-t border-border bg-surface/95 backdrop-blur">
      <div className="flex flex-wrap items-center gap-3 px-6 py-3 text-[13px]">
        <Badge tone="warning" dot>{t('admin.ord_unsaved')}</Badge>
        {extra}
        <span className="flex-1" />
        <Button icon={<Undo2 />} onClick={onUndo}>{t('admin.discard')}</Button>
        <Button variant="primary" icon={<Save />} loading={busy} onClick={onSave}>{t('admin.save')}</Button>
      </div>
    </div>
  );
}

/** Settings › Order: bouquets, categories and the channels of a category – the order (and numbers) the apps show. */
export function OrderPage() {
  const { t } = useI18n();
  const [tab, setTabState] = useState<Tab>(() => (['bouquets', 'categories', 'channels'].includes(location.hash.slice(1)) ? location.hash.slice(1) as Tab : 'bouquets'));
  const setTab = (v: Tab) => { setTabState(v); history.replaceState(history.state, '', `#${v}`); };
  return (
    <div className="pb-24">
      <PageHeader title={t('admin.nav_order')} description={t('admin.ord_sub')} />
      <Tabs value={tab} onChange={setTab} className="mb-5" items={[
        { value: 'bouquets', label: t('admin.nav_bouquets'), icon: <Package /> },
        { value: 'categories', label: t('admin.nav_categories'), icon: <FolderTree /> },
        { value: 'channels', label: t('admin.ord_channels'), icon: <Tv /> },
      ]} />
      {tab === 'bouquets' && <BouquetOrder />}
      {tab === 'categories' && <CategoryOrder />}
      {tab === 'channels' && <ChannelOrder />}
    </div>
  );
}

function BouquetOrder() {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const bq = useBouquets();
  const saved = useMemo(() => [...(bq.data ?? [])].sort((a, b) => a.sort_order - b.sort_order || a.name.localeCompare(b.name)).map((b) => b.id), [bq.data]);
  const [order, setOrder] = useState<number[]>([]);
  const [reset, setReset] = useState(false);
  useEffect(() => setOrder(saved), [saved]);
  const save = useMutation({
    mutationFn: () => api('POST', '/api/admin/bouquets/reorder', { ids: order, reset_lines: reset }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['bouquets'] }); setReset(false); toast(t('admin.saved')); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  if (bq.isLoadingError) return <Alert tone="danger">{(bq.error as Error).message}</Alert>;
  if (!bq.data) return <Skeleton className="h-96" />;
  const items: SortItem[] = bq.data.map((b) => ({ id: b.id, label: b.name, sub: `${bouquetHint(t, b)} · ${t('admin.bq_n_lines', { n: b.user_count })}` }));
  return (
    <Card><CardBody className="space-y-3">
      <Alert tone="info">{t('admin.ord_bouquets_hint')}</Alert>
      <SortableList items={items} order={order} onChange={setOrder} disabled={!canWrite} />
      <SaveBar dirty={!same(order, saved)} busy={save.isPending} onUndo={() => setOrder(saved)} onSave={() => save.mutate()}
        extra={<Checkbox checked={reset} onChange={setReset} label={t('admin.ord_reset_lines')} />} />
    </CardBody></Card>
  );
}

function CategoryOrder() {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const cats = useCategories();
  const [type, setType] = useState<CatType>('live');
  const list = useMemo(() => (cats.data ?? []).filter((c) => c.category_type === type), [cats.data, type]);
  const saved = useMemo(() => [...list].sort((a, b) => a.sort_order - b.sort_order || a.name.localeCompare(b.name)).map((c) => c.id), [list]);
  const [order, setOrder] = useState<number[]>([]);
  useEffect(() => setOrder(saved), [saved]);
  const save = useMutation({
    mutationFn: () => api('POST', '/api/admin/categories/reorder', { ids: order }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['categories'] }); toast(t('admin.saved')); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  if (cats.isLoadingError) return <Alert tone="danger">{(cats.error as Error).message}</Alert>;
  if (!cats.data) return <Skeleton className="h-96" />;
  const items: SortItem[] = list.map((c) => ({ id: c.id, label: c.name, sub: <>{c.is_adult && <Badge tone="danger" className="mr-2">18+</Badge>}{type === 'series' ? `${c.item_count} ${t('admin.cat_col_titles')}` : t(c.stream_count === 1 ? 'admin.ord_n_channels_one' : 'admin.ord_n_channels', { n: c.stream_count })}</> }));
  return (
    <Card><CardBody className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Segmented<CatType> value={type} onChange={(v) => { if (same(order, saved) || confirm(t('admin.ord_discard_q'))) setType(v); }} size="sm" options={[
          { value: 'live', label: t('admin.ord_type_live') }, { value: 'vod', label: t('admin.ord_type_vod') }, { value: 'series', label: t('admin.ord_type_series') },
        ]} />
        <span className="text-xs text-muted">{t('admin.ord_categories_hint')}</span>
      </div>
      <SortableList items={items} order={order} onChange={setOrder} disabled={!canWrite} />
      <SaveBar dirty={!same(order, saved)} busy={save.isPending} onUndo={() => setOrder(saved)} onSave={() => save.mutate()} />
    </CardBody></Card>
  );
}

interface CatChannel { id: number; name: string; logo: string; enabled: boolean; position: number }

function ChannelOrder() {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const cats = useCategories();
  const live = useMemo(() => [...(cats.data ?? [])].filter((c) => c.category_type === 'live').sort((a, b) => a.sort_order - b.sort_order), [cats.data]);
  const [catId, setCatId] = useState(0);
  useEffect(() => { if (!catId && live[0]) setCatId(live[0].id); }, [live, catId]);
  const q = useQuery({
    queryKey: ['category-channels', catId], enabled: catId > 0,
    queryFn: () => api<{ channels: CatChannel[]; number_start: number | null }>('GET', `/api/admin/categories/${catId}/channels`),
  });
  const saved = useMemo(() => (q.data?.channels ?? []).map((c) => c.id), [q.data]);
  const [order, setOrder] = useState<number[]>([]);
  const [start, setStart] = useState('');
  useEffect(() => { setOrder(saved); setStart(q.data?.number_start ? String(q.data.number_start) : ''); }, [saved, q.data]);
  const savedStart = q.data?.number_start ? String(q.data.number_start) : '';
  const save = useMutation({
    mutationFn: () => api('PUT', `/api/admin/categories/${catId}/channels`, { ids: order, number_start: start ? Number(start) : null }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['category-channels', catId] }); qc.invalidateQueries({ queryKey: ['categories'] }); toast(t('admin.saved')); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const dirty = !same(order, saved) || start !== savedStart;
  const items: SortItem[] = (q.data?.channels ?? []).map((c) => ({
    id: c.id, label: c.name, muted: !c.enabled,
    icon: c.logo ? <img src={c.logo} alt="" loading="lazy" className="size-5 shrink-0 rounded object-contain" /> : <span className="size-5 shrink-0" />,
    sub: !c.enabled ? t('admin.disabled_flag') : undefined,
  }));
  return (
    <Card><CardBody className="space-y-3">
      <div className="grid gap-3 sm:grid-cols-[1fr_12rem]">
        <Field label={t('admin.col_category')}>
          {(id) => (
            <Select id={id} value={catId} onChange={(e) => { if (!dirty || confirm(t('admin.ord_discard_q'))) setCatId(Number(e.target.value)); }}>
              {live.map((c) => <option key={c.id} value={c.id}>{c.name} ({c.stream_count}){c.number_start ? ` · #${c.number_start}` : ''}</option>)}
            </Select>
          )}
        </Field>
        <Field label={t('admin.ord_number_start')} hint={t('admin.ord_number_start_hint')}>
          {(id) => <Input id={id} value={start} disabled={!canWrite} onChange={(e) => setStart(e.target.value.replace(/\D/g, '').slice(0, 6))} placeholder={t('admin.ord_number_auto')} className="tabular" />}
        </Field>
      </div>
      {q.isLoading ? <Skeleton className="h-96" /> : (
        <SortableList items={items} order={order} onChange={setOrder} disabled={!canWrite} numberFrom={start ? Number(start) : undefined} height={640} />
      )}
      <SaveBar dirty={dirty} busy={save.isPending} onUndo={() => { setOrder(saved); setStart(savedStart); }} onSave={() => save.mutate()} />
    </CardBody></Card>
  );
}
