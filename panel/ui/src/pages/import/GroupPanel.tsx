import { useI18n } from '../../lib/i18n';
import type { Bouquet, Category } from '../../lib/types';
import { Badge, Card, CardBody, CardHeader, Checkbox, Field, Input, MultiSelect, Select, Switch, cn } from '../../components/ui';
import { DeliveryFields } from './DeliveryFields';
import type { CategoryOption } from './EntryModal';
import { EntryTable } from './EntryTable';
import { keyOf, prefixName, targetType, type Delivery, type Group, type Plan } from './plan';

/** Review of the active group: target category, bouquets, adult, delivery and its channels. */
export function GroupPanel({ group: g, plan: p, onPlan, cats, bouquets, defaults, categories }: {
  group: Group;
  plan: Plan;
  onPlan: (patch: Partial<Plan>) => void;
  cats: Category[] | undefined;
  bouquets: Bouquet[] | undefined;
  defaults: Delivery;
  categories: CategoryOption[]; // per-channel category choices (all types)
}) {
  const { t } = useI18n();
  const typ = targetType(p, cats);
  const groupCategory = p.target === 'existing' ? cats?.find((c) => c.id === p.categoryId)?.name ?? '' : p.name.trim() || g.name;
  // other categories of the same type (the group's own is the default)
  const own = p.target === 'existing' ? `id:${p.categoryId}` : `name:${groupCategory}`;
  const choices = categories.filter((c) => c.type === typ && c.value !== own);
  // the bouquets the server suggests by the group's name
  const suggested = [...(g.suggest?.bouquet_ids ?? []).map((id) => bouquets?.find((b) => b.id === id)?.name ?? ''), g.suggest?.new_bouquet ?? '']
    .filter(Boolean).join(', ');
  return (
    <Card className="min-w-0">
      <CardHeader title={<span className="flex items-center gap-2">{g.name}{g.type === 'vod' && <Badge tone="info">VOD</Badge>}</span>}
        description={t('admin.import_group_info_v2', { n: g.count, existing: g.existing, matched: g.matched })}
        actions={<Switch checked={p.include} onChange={(v) => onPlan({ include: v })} label={t('admin.import_include')} />} />
      <CardBody className={cn('space-y-5', !p.include && 'pointer-events-none opacity-50')}>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('admin.import_target')}>
            {(id) => (
              <Select id={id} value={p.target === 'existing' ? String(p.categoryId) : 'new'}
                onChange={(e) => e.target.value === 'new' ? onPlan({ target: 'new', categoryId: 0 }) : onPlan({ target: 'existing', categoryId: Number(e.target.value) })}>
                <option value="new">{t('admin.import_new_category')}</option>
                <optgroup label={t('admin.import_existing_categories')}>
                  {(cats ?? []).filter((c) => c.category_type !== 'series').map((c) => <option key={c.id} value={c.id}>{c.name} · {c.category_type === 'vod' ? 'VOD' : 'Live'}</option>)}
                </optgroup>
              </Select>
            )}
          </Field>
          {p.target === 'new' && (
            <div className="grid grid-cols-[1fr_auto] gap-2">
              <Field label={t('admin.import_category_name')}>{(id) => <Input id={id} value={p.name} maxLength={100} onChange={(e) => onPlan({ name: e.target.value })} />}</Field>
              <Field label={t('admin.col_type')}>
                {(id) => <Select id={id} value={p.type} onChange={(e) => onPlan({ type: e.target.value as 'live' | 'vod' })} className="w-28!"><option value="live">{t('admin.type_channel')}</option><option value="vod">{t('admin.type_vod')}</option></Select>}
              </Field>
            </div>
          )}
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('admin.import_bouquets_existing')} hint={p.bouquetBy === 'fallback' ? t('admin.import_bouquet_by_fallback')
            : suggested ? t('admin.import_bouquet_suggested', { names: suggested })
            : g.suggest?.ambiguous && p.bouquetBy === 'name' ? t('admin.import_bouquet_ambiguous') : undefined}>
            {() => <MultiSelect options={(bouquets ?? []).map((b) => ({ id: b.id, label: b.name }))} value={p.bouquetIds}
              onChange={(ids) => onPlan({ bouquetIds: ids, bouquetBy: 'manual' })} placeholder={t('admin.import_no_bouquet')} removeLabel={t('admin.remove')} />}
          </Field>
          <Field label={t('admin.import_bouquet_new')} hint={g.prefix ? t('admin.import_prefix_hint', { prefix: g.prefix, name: prefixName(g.prefix) }) : undefined}>
            {(id) => <Input id={id} value={p.newBouquet} maxLength={100} onChange={(e) => onPlan({ newBouquet: e.target.value, bouquetBy: 'manual' })} placeholder={g.prefix ? prefixName(g.prefix) : ''} />}
          </Field>
        </div>
        {(g.episodes ?? 0) > 0 && typ === 'vod' && (
          <Switch checked={p.asSeries} onChange={(v) => onPlan({ asSeries: v })} label={t('admin.import_as_series')}
            description={t('admin.import_as_series_desc', { episodes: g.episodes!, shows: g.shows ?? 0 })} />
        )}
        {(g.catchup ?? 0) > 0 && typ === 'live' && <p className="text-xs text-muted">{t('admin.import_group_catchup', { n: g.catchup! })}</p>}
        <Checkbox checked={p.adult} label={t('admin.import_adult')}
          onChange={(v) => onPlan(v && p.bouquetBy === 'fallback' ? { adult: v, bouquetIds: [], newBouquet: '', bouquetBy: '' } : { adult: v })} />
        <div className="space-y-4 rounded-lg border border-border p-4">
          <Switch checked={!!p.delivery} onChange={(v) => onPlan({ delivery: v ? { ...defaults } : null })}
            label={t('admin.import_own_delivery')} description={t(p.delivery ? 'admin.import_own_delivery_on' : 'admin.import_own_delivery_desc')} />
          {p.delivery && <DeliveryFields value={p.delivery} onChange={(delivery) => onPlan({ delivery })} live={typ === 'live'} vod={typ === 'vod'} catchup={(g.catchup ?? 0) > 0} />}
        </div>
        <EntryTable key={keyOf(g)} group={g} plan={p} live={typ === 'live'} onPlan={onPlan} groupCategory={groupCategory} categories={choices} />
      </CardBody>
    </Card>
  );
}
