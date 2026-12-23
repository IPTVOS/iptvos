import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Pencil, Plus, Radio, Trash2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { useBillingSetup, useBouquets } from '../lib/queries';
import { centsInput, fmtMoney, parseMoney } from '../lib/money';
import type { RestreamPackage } from '../lib/types';
import { PackageShopFields, TranslationFields } from './ShopAdmin';
import { CurrencyPrices, pricesInput, pricesValue } from './Currencies';
import {
  Alert, Badge, Button, Card, CheckList, DataTable, actionsColumn, FormModal, EmptyState, Field, Input, NumberInput, Menu, Segmented, Switch, useDeleteAction, type Column,
} from '../components/ui';
import { bouquetHint } from '../lib/bouquets';

const useRestreamPackages = () => useQuery({ queryKey: ['restream-packages'], queryFn: () => api<RestreamPackage[]>('GET', '/api/admin/restream-packages') });

/** Restream packages: connections for a price per month (own table, apart from the line packages). */
/** The periods a storefront can sell (months): 1–12 and 2 years (store.ShopPeriods). */
export const PERIODS = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 24];

/** The discount of a period: its own, else the highest tier below it (as billing.RestreamDiscount). */
export function tierOf(tiers: Record<string, number> | undefined, months: number): number {
  let best = 0, at = 0;
  for (const [k, v] of Object.entries(tiers ?? {})) {
    const m = Number(k);
    if (m <= months && m >= at && v > 0) { best = v; at = m; }
  }
  return best;
}

export function RestreamPackagesTab() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const setup = useBillingSetup();
  const currency = setup.data?.currency ?? 'EUR';
  const list = useRestreamPackages();
  const bouquets = useBouquets();
  const qc = useQueryClient();
  const deleteWith = useDeleteAction();
  const [drawer, setDrawer] = useState<RestreamPackage | 'new' | null>(null);
  const bouquetName = useMemo(() => new Map((bouquets.data ?? []).map((b) => [b.id, b.name])), [bouquets.data]);
  const del = useMutation({
    mutationFn: (id: number) => api('DELETE', `/api/admin/restream-packages/${id}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['restream-packages'] }),
  });
  const columns: Column<RestreamPackage>[] = [
    {
      key: 'name', header: t('admin.col_name'), sortValue: (p) => p.name,
      cell: (p) => (
        <div className="flex items-center gap-2">
          <span className="font-medium">{p.name}</span>
          <Badge tone={p.kind === 'vod' ? 'info' : 'neutral'}>{t(p.kind === 'vod' ? 'admin.restream_kind_vod' : 'admin.restream_kind_live')}</Badge>
          {(p.trial_days ?? 0) > 0 && <Badge tone="warning">{t('admin.restream_trial_badge', { n: p.trial_days ?? 0 })}</Badge>}
          {!p.enabled && <Badge>{t('admin.disabled_flag')}</Badge>}
          {p.enabled && p.in_shop && <Badge tone="success">{t('admin.in_shop')}</Badge>}
        </div>
      ),
    },
    { key: 'conn', header: t('admin.restream_connections'), align: 'right', sortValue: (p) => p.max_connections, cell: (p) => <span className="tabular">{p.max_connections}</span> },
    { key: 'price', header: t('admin.restream_price_col'), align: 'right', sortValue: (p) => p.price_cents, cell: (p) => <span className="tabular">{fmtMoney(p.price_cents, currency, lang)}{(p.trial_days ?? 0) > 0 ? '' : <span className="text-muted"> · {fmtMoney(p.price_cents / Math.max(1, p.max_connections), currency, lang)}/{t('admin.restream_per_conn')}</span>}</span> },
    {
      key: 'bouquets', header: t('admin.nav_bouquets'), hideBelow: 'md',
      cell: (p) => p.bouquet_ids.length === 0 ? <span className="text-muted">{t('admin.all_channels')}</span>
        : <span className="inline-flex max-w-72 flex-wrap gap-1">{p.bouquet_ids.map((id) => <Badge key={id} tone="info">{bouquetName.get(id) ?? '#' + id}</Badge>)}</span>,
    },
    { key: 'lines', header: t('admin.nav_lines'), align: 'right', hideBelow: 'sm', cell: (p) => p.line_count },
    actionsColumn(t('admin.actions'), (p) => canWrite && <Menu label={t('admin.actions')} items={[
        { label: t('admin.edit'), icon: <Pencil />, onSelect: () => setDrawer(p) }, 'separator',
        {
          label: t('admin.delete'), icon: <Trash2 />, danger: true,
          onSelect: () => deleteWith({ title: t('admin.delete_package_title', { name: p.name }), description: p.line_count ? t('admin.delete_package_desc', { n: p.line_count }) : undefined,
            action: () => del.mutateAsync(p.id) }),
        },
      ]} />,
    ),
  ];
  return (
    <>
      {setup.data && !setup.data.restream_enabled && <Alert tone="info" className="mb-4">{t('admin.restream_off_hint')}</Alert>}
      <Card>
        <div className="flex flex-wrap items-center gap-3 border-b border-border px-4 py-3">
          <p className="flex-1 text-[13px] text-muted">{t('admin.restream_packages_sub')}</p>
          {canWrite && <Button variant="primary" size="sm" icon={<Plus />} onClick={() => setDrawer('new')}>{t('admin.restream_new')}</Button>}
        </div>
        <DataTable rows={list.data} columns={columns} rowKey={(p) => p.id} loading={list.isLoading} onRowClick={canWrite ? (p) => setDrawer(p) : undefined}
          empty={<EmptyState icon={<Radio />} title={t('admin.restream_empty')} description={t('admin.restream_packages_sub')} />} />
      </Card>
      {drawer && <RestreamPackageDrawer pkg={drawer === 'new' ? undefined : drawer} currency={currency} onClose={() => setDrawer(null)} />}
    </>
  );
}

function RestreamPackageDrawer({ pkg, currency, onClose }: { pkg?: RestreamPackage; currency: string; onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const bouquets = useBouquets();
  const [name, setName] = useState(pkg?.name ?? '');
  const [conn, setConn] = useState(pkg?.max_connections ?? 50);
  const [price, setPrice] = useState(centsInput(pkg?.price_cents ?? 0));
  const [enabled, setEnabled] = useState(pkg?.enabled ?? true);
  const [inShop, setInShop] = useState(pkg?.in_shop ?? true);
  const [bouquetIds, setBouquetIds] = useState<number[]>(pkg?.bouquet_ids ?? []);
  const [shopCat, setShopCat] = useState(pkg?.shop_category_id ?? 0);
  const [featured, setFeatured] = useState(pkg?.featured ?? false);
  const [features, setFeatures] = useState(pkg?.features ?? '');
  const [kind, setKind] = useState<'live' | 'vod'>(pkg?.kind ?? 'live');
  const [vodDiscount, setVodDiscount] = useState(pkg?.vod_discount ?? 10);
  const [trialDays, setTrialDays] = useState(pkg?.trial_days ?? 0);
  const [translations, setTranslations] = useState(pkg?.translations ?? {});
  const [prices, setPrices] = useState(() => pricesInput(pkg?.prices));
  const [discounts, setDiscounts] = useState<Record<string, number>>(() => ({ ...(pkg?.period_discounts ?? (pkg ? {} : { 3: 5, 6: 10, 12: 15 })) }));
  const save = useMutation({
    mutationFn: (body: Partial<RestreamPackage>) => pkg ? api('PUT', `/api/admin/restream-packages/${pkg.id}`, body) : api('POST', '/api/admin/restream-packages', body),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['restream-packages'] }),
  });
  const submit = async () => {
    const cents = parseMoney(price);
    if (!name.trim()) throw new Error(t('admin.required'));
    if (Number.isNaN(cents) || cents <= 0) throw new Error(t('admin.price_invalid'));
    const priceList = pricesValue(prices);
    if (!priceList) throw new Error(t('admin.price_invalid'));
    await save.mutateAsync({ name: name.trim(), max_connections: conn, price_cents: cents, enabled, in_shop: inShop, bouquet_ids: bouquetIds, shop_category_id: shopCat || null, featured, features, kind, trial_days: trialDays, translations, vod_discount: vodDiscount, prices: priceList,
      period_discounts: Object.fromEntries(Object.entries(discounts).filter(([, v]) => v > 0)) });
  };
  return (
    <FormModal onClose={onClose} onSubmit={submit} saving={save.isPending} width={520} title={pkg ? pkg.name : t('admin.restream_new')} description={t('admin.restream_packages_sub')}>
      <Field label={t('admin.col_name')} required>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} placeholder="Restream 50" />}</Field>
      <Field label={t('admin.restream_kind')} hint={t('admin.restream_kind_hint')}>
        {() => <Segmented value={kind} onChange={setKind} options={[{ value: 'live', label: t('admin.restream_kind_live') }, { value: 'vod', label: t('admin.restream_kind_vod') }]} />}
      </Field>
      {kind === 'live' && trialDays === 0 && (
        <Field label={t('admin.restream_vod_discount')} hint={t('admin.restream_vod_discount_hint')}>
          {(id) => <NumberInput id={id} min={0} max={90} value={vodDiscount} onChange={(v) => setVodDiscount(v)} className="tabular w-24!" />}
        </Field>
      )}
      <Field label={t('admin.restream_trial_days')} hint={t('admin.restream_trial_days_hint')}>
        {(id) => <NumberInput id={id} min={0} max={30} value={trialDays} onChange={(v) => setTrialDays(v)} className="tabular w-32!" />}
      </Field>
      <div className="grid grid-cols-2 gap-4">
        <Field label={t('admin.restream_connections')} hint={t('admin.restream_connections_hint')}>
          {(id) => <NumberInput id={id} min={1} fallback={1} value={conn} onChange={(v) => setConn(v)} className="tabular" />}
        </Field>
        <Field label={trialDays > 0 ? t('admin.price_once', { currency }) : t('admin.price_month', { currency })} hint={trialDays > 0 ? t('admin.restream_trial_price_hint') : t('admin.price_month_hint')}>
          {(id) => <Input id={id} inputMode="decimal" value={price} onChange={(e) => setPrice(e.target.value)} placeholder="49.00" className="tabular" />}
        </Field>
      </div>
      <CurrencyPrices base={currency} baseCents={Number.isNaN(parseMoney(price)) ? 0 : parseMoney(price)} prices={prices} onPrices={setPrices} />
      {trialDays === 0 && (
        <Field label={t('admin.restream_discounts')} hint={t('admin.restream_discounts_hint')}>
          {() => (
            <div className="grid grid-cols-4 gap-2 sm:grid-cols-6">
              {PERIODS.filter((m) => m > 1).map((m) => (
                <label key={m} className="space-y-1 text-center text-xs text-muted">
                  <span>{m === 24 ? t('admin.n_years', { n: 2 }) : t('admin.n_months', { n: m })}</span>
                  <Input type="number" min={0} max={90} value={discounts[String(m)] || ''} placeholder={tierOf(discounts, m) ? String(tierOf(discounts, m)) : '–'} className="tabular text-center"
                    aria-label={t('admin.restream_discount_for', { n: m })}
                    onChange={(e) => setDiscounts((d) => ({ ...d, [String(m)]: Math.min(90, Math.max(0, Number(e.target.value) || 0)) }))} />
                </label>
              ))}
            </div>
          )}
        </Field>
      )}
      <Switch checked={inShop} onChange={setInShop} label={t('admin.in_shop_label')} description={t('admin.restream_in_shop_desc')} />
      {inShop && <PackageShopFields category={shopCat} featured={featured} features={features} onCategory={setShopCat} onFeatured={setFeatured} onFeatures={setFeatures} />}
      {inShop && <TranslationFields value={translations} onChange={setTranslations} main={{ name, features }}
        fields={[{ key: 'name', label: t('admin.col_name') }, { key: 'features', label: t('admin.shop_features'), rows: 3 }]} />}
      <Switch checked={enabled} onChange={setEnabled} label={t('admin.f_enabled')} description={t('admin.restream_enabled_desc')} />
      <section className="space-y-3 border-t border-border pt-5">
        <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.nav_bouquets')}</h3>
        <p className="text-[13px] text-muted">{bouquetIds.length === 0 ? t('admin.package_bouquets_none') : t(bouquetIds.length === 1 ? 'admin.user_bouquets_some_one' : 'admin.user_bouquets_some', { n: bouquetIds.length })}</p>
        <CheckList value={bouquetIds} onChange={setBouquetIds} maxHeight={260} emptyLabel={t('admin.no_results')} searchPlaceholder={t('admin.search')} allLabel={t('admin.select_all')}
          options={(bouquets.data ?? []).map((b) => ({ id: b.id, label: b.name, hint: bouquetHint(t, b) }))} />
      </section>
    </FormModal>
  );
}
