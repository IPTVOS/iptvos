import { useMemo, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { ArrowLeft, Boxes, FlaskConical, ShieldCheck, Store, Trash2 } from 'lucide-react';
import { PackageShopFields, TranslationFields } from './ShopAdmin';
import { CurrencyPrices, pricesInput, pricesValue } from './Currencies';
import { useI18n } from '../lib/i18n';
import { useBackToList } from '../lib/backToList';
import { useBillingSetup, useBouquets, useDeletePackage, usePackages, useSavePackage } from '../lib/queries';
import { centsInput, fmtMoney, priceOf } from '../lib/money';
import type { Package } from '../lib/types';
import {
  Alert, Badge, Button, buttonClass, Card, CardBody, CardHeader, CheckList, EmptyState, Field, FormBar, Input, CreditInput, NumberInput, PageHeader, Segmented, Skeleton, Switch, useDeleteAction, useLeaveGuard,
} from '../components/ui';
import { bouquetHint } from '../lib/bouquets';
import { ApplyRulesModal, PackageRuleFields, packageRules, packageRulesBody } from './LineRules';
import { DeliveryFields, deliveryBody, deliveryOf } from './LineDelivery';

/** Create or edit a line package on its own page: /packages/new and /packages/:id. */
export function PackageEditPage() {
  const { t } = useI18n();
  const { id } = useParams();
  const backToList = useBackToList('/packages', !!id);
  const packages = usePackages();
  const currency = useBillingSetup().data?.currency ?? 'EUR';
  const pkg = id ? packages.data?.find((p) => String(p.id) === id) : undefined;
  if (id && packages.isLoading) return <Skeleton className="h-96" />;
  if (id && packages.isLoadingError) return <EmptyState title={packages.error.message} action={<Link to="/packages" className={buttonClass()}>{t('admin.nav_packages')}</Link>} />;
  if (id && !pkg) return <EmptyState icon={<Boxes />} title={t('admin.pkg_not_found')} action={<Link to="/packages" className={buttonClass()}>{t('admin.nav_packages')}</Link>} />;
  return <PackageForm key={pkg?.id ?? 'new'} pkg={pkg} currency={currency} onClose={backToList} />;
}

type Kind = 'official' | 'trial';
type Unit = 'hours' | 'days';

/** Days of the official presets: one day, a week, then 1, 3, 6 and 12 months. */
const DAY_PRESETS = [1, 7, 30, 90, 180, 365];
const HOUR_PRESETS = [3, 6, 12, 24, 48, 72];
const TRIAL_DAY_PRESETS = [1, 2, 3, 7];
const CREDIT_PRESETS = [0, 1, 2, 3, 5, 10];

function PackageForm({ pkg, currency, onClose }: { pkg?: Package; currency: string; onClose: () => void }) {
  const { t, lang } = useI18n();
  const nav = useNavigate();
  const save = useSavePackage();
  const del = useDeletePackage();
  const deleteWith = useDeleteAction();
  const bouquets = useBouquets();
  const edit = !!pkg;

  const [kind, setKind] = useState<Kind>(pkg?.is_trial ? 'trial' : 'official');
  const [enabled, setEnabled] = useState(pkg?.enabled ?? true);
  const [name, setName] = useState(pkg?.name ?? '');
  const [days, setDays] = useState(pkg?.duration_days ?? 30);
  const [unit, setUnit] = useState<Unit>(pkg?.is_trial && !pkg.trial_hours ? 'days' : 'hours');
  const [hours, setHours] = useState(pkg?.trial_hours || 24);
  const [conn, setConn] = useState(pkg?.max_connections ?? 1);
  const [credits, setCredits] = useState(pkg?.credits ?? (pkg?.is_trial ? 0 : 1));
  const [bouquetIds, setBouquetIds] = useState<number[]>(pkg?.bouquet_ids ?? []);
  // shop (official packages only)
  const [inShop, setInShop] = useState(pkg?.in_shop ?? false);
  const [price, setPrice] = useState(centsInput(pkg?.price_cents ?? 0));
  const [prices, setPrices] = useState(() => pricesInput(pkg?.prices));
  const [minPrices, setMinPrices] = useState(() => pricesInput(pkg?.min_prices));
  const [shopCat, setShopCat] = useState(pkg?.shop_category_id ?? 0);
  const [featured, setFeatured] = useState(pkg?.featured ?? false);
  const [features, setFeatures] = useState(pkg?.features ?? '');
  const [extraPrice, setExtraPrice] = useState(centsInput(pkg?.extra_conn_cents ?? 0));
  const [extraMax, setExtraMax] = useState(pkg?.extra_conn_max ?? 0);
  const [translations, setTranslations] = useState(pkg?.translations ?? {});
  const [badge, setBadge] = useState(pkg?.badge ?? '');
  const [tagline, setTagline] = useState(pkg?.tagline ?? '');
  const [compare, setCompare] = useState(centsInput(pkg?.compare_cents ?? 0));
  const [firstOnly, setFirstOnly] = useState(pkg?.first_only ?? false);
  const [renewOnly, setRenewOnly] = useState(pkg?.renew_only ?? false);
  const [rules, setRules] = useState(() => packageRules(pkg));
  const [delivery, setDelivery] = useState(() => deliveryOf(pkg));
  const [applying, setApplying] = useState(false);
  const [error, setError] = useState('');
  const form = JSON.stringify([rules, delivery, kind, enabled, name, days, unit, hours, conn, credits, bouquetIds, inShop, price, prices, minPrices, shopCat, featured, features, extraPrice, extraMax, translations, badge, tagline, compare, firstOnly, renewOnly]);
  const [initial] = useState(form);
  const dirty = form !== initial;
  const leave = useLeaveGuard(dirty);

  const trial = kind === 'trial';
  const trialHours = trial && unit === 'hours';
  const priceCents = priceOf(price);
  const bouquetOptions = useMemo(() => (bouquets.data ?? []).map((b) => ({ id: b.id, label: b.name, hint: bouquetHint(t, b) })), [bouquets.data, t]);

  const runtime = trialHours ? t('admin.trial_n_hours', { n: hours }) : t('admin.n_days', { n: days });
  const summary = [
    runtime,
    t('admin.trial_conn', { n: conn || '∞' }),
    credits ? t(credits === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n: credits }) : t('admin.free'),
    !trial && inShop && priceCents > 0 && fmtMoney(priceCents, currency, lang),
    bouquetIds.length ? t(bouquetIds.length === 1 ? 'admin.pkg_bouquets_count_one' : 'admin.pkg_bouquets_count', { n: bouquetIds.length }) : t('admin.all_channels'),
  ].filter(Boolean).join(' · ');

  const submit = async () => {
    setError('');
    try {
      if (!name.trim()) throw new Error(t('admin.required'));
      if (trialHours && hours < 1) throw new Error(t('admin.required'));
      const priceList = pricesValue(prices), minList = pricesValue(minPrices);
      if ((!trial && Number.isNaN(priceCents)) || !priceList || !minList) throw new Error(t('admin.price_invalid'));
      if (!trial && inShop && priceCents <= 0) throw new Error(t('admin.price_needed_for_shop'));
      const extraCents = priceOf(extraPrice);
      if (Number.isNaN(extraCents) || extraCents < 0) throw new Error(t('admin.price_invalid'));
      const compareCents = priceOf(compare);
      if (Number.isNaN(compareCents) || compareCents < 0) throw new Error(t('admin.price_invalid'));
      const base = {
        name: name.trim(), enabled, is_trial: trial, max_connections: conn, credits, bouquet_ids: bouquetIds,
        duration_days: trialHours ? Math.max(1, Math.ceil(hours / 24)) : days, trial_hours: trialHours ? hours : 0,
      };
      // A trial package sends the shop settings cleared; an official one sends what is set.
      const shop = trial
        ? { in_shop: false, price_cents: 0, prices: {}, min_prices: {}, shop_category_id: 0, featured: false, features: '', extra_conn_cents: 0, extra_conn_max: 0, badge: '', tagline: '', compare_cents: 0, first_only: false, renew_only: false, translations: {} }
        : {
          in_shop: inShop, price_cents: priceCents, prices: priceList, min_prices: minList, shop_category_id: shopCat, featured, features,
          extra_conn_cents: extraMax > 0 ? extraCents : 0, extra_conn_max: extraCents > 0 ? extraMax : 0, translations,
          badge: badge.trim(), tagline: tagline.trim(), compare_cents: compareCents, first_only: inShop && firstOnly, renew_only: inShop && renewOnly,
        };
      await save.mutateAsync({ id: pkg?.id, body: { ...base, ...shop, ...packageRulesBody(rules), ...deliveryBody(delivery) } });
      leave(onClose);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  const remove = () => pkg && deleteWith({
    title: t('admin.delete_package_title', { name: pkg.name }), description: pkg.line_count ? t('admin.delete_package_desc', { n: pkg.line_count }) : undefined,
    action: async () => { await del.mutateAsync(pkg.id); leave(() => nav('/packages', { replace: true })); },
  });

  const presetButton = (active: boolean, label: string, onClick: () => void, key: string | number) => (
    <Button key={key} size="sm" variant={active ? 'primary' : 'secondary'} onClick={onClick}>{label}</Button>
  );
  const dayLabel = (d: number) => (d === 1 ? t('admin.pkg_one_day') : d === 7 ? t('admin.pkg_one_week') : d === 30 ? t('admin.pkg_one_month') : d % 30 === 0 && d >= 60 ? t('admin.pkg_n_months', { n: d / 30 }) : d === 365 ? t('admin.pkg_n_months', { n: 12 }) : t('admin.n_days', { n: d }));

  return (
    <form onSubmit={(e) => { e.preventDefault(); submit(); }} noValidate>
      <Link to="/packages" className="mb-3 inline-flex items-center gap-1 text-sm text-muted hover:text-text"><ArrowLeft className="size-3.5" />{t('admin.nav_packages')}</Link>
      <PageHeader icon={edit ? false : undefined}
        title={<span className="flex items-center gap-2">{edit ? pkg.name : t('admin.new_package')}{trial && <Badge tone="info"><FlaskConical className="size-3" />{t('admin.trial_package')}</Badge>}</span>}
        description={edit ? (pkg.line_count ? t('admin.pkg_lines_using', { n: pkg.line_count }) : t('admin.pkg_edit')) : t('admin.packages_sub')}
        actions={edit && <Button variant="danger-ghost" icon={<Trash2 />} onClick={remove}>{t('admin.delete')}</Button>} />
      {error && <Alert tone="danger" className="mb-4">{error}</Alert>}
      <div className="grid items-start gap-4 lg:grid-cols-2">
        <div className="space-y-4">
          <Card><CardHeader title={t('admin.pkg_section_basics')} /><CardBody className="space-y-5">
            <Switch checked={enabled} onChange={setEnabled} label={t('admin.f_enabled')} description={t('admin.package_enabled_desc')} />
            <Field label={t('admin.pkg_kind')} hint={trial ? t('admin.pkg_kind_trial_desc') : t('admin.pkg_kind_official_desc')}>
              {() => (
                <Segmented<Kind> value={kind} onChange={(k) => { setKind(k); if (k === 'trial') { setInShop(false); if (!pkg?.is_trial) setCredits(0); } }} options={[
                  { value: 'official', label: <><Store className="size-3.5" />{t('admin.pkg_kind_official')}</> },
                  { value: 'trial', label: <><FlaskConical className="size-3.5" />{t('admin.pkg_kind_trial')}</> },
                ]} />
              )}
            </Field>
            <Field label={t('admin.col_name')} required hint={t('admin.package_name_hint')}>
              {(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} placeholder={trial ? t('admin.pkg_name_ph_trial') : t('admin.pkg_name_ph')} />}
            </Field>
            <Field label={t('admin.duration')} hint={trial ? t('admin.pkg_runtime_hint_trial') : runtime}>
              {(id) => (
                <div className="space-y-2">
                  <div className="flex flex-wrap items-center gap-2">
                    {trialHours
                      ? <NumberInput id={id} min={1} max={720} value={hours} onChange={(v) => setHours(v)} className="tabular w-28!" />
                      : <NumberInput id={id} min={1} max={3660} value={days} onChange={(v) => setDays(v)} className="tabular w-28!" />}
                    {trial
                      ? <Segmented<Unit> size="sm" value={unit} onChange={setUnit} options={[{ value: 'hours', label: t('admin.pkg_unit_hours') }, { value: 'days', label: t('admin.pkg_unit_days') }]} />
                      : <span className="text-sm text-muted">{t('admin.pkg_unit_days')}</span>}
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {trialHours
                      ? HOUR_PRESETS.map((h) => presetButton(h === hours, t('admin.trial_n_hours', { n: h }), () => setHours(h), h))
                      : (trial ? TRIAL_DAY_PRESETS : DAY_PRESETS).map((d) => presetButton(d === days, dayLabel(d), () => setDays(d), d))}
                  </div>
                </div>
              )}
            </Field>
            <Field label={t('admin.f_max_connections')} hint={t('admin.f_max_hint')}>{(id) => <NumberInput id={id} min={0} value={conn} onChange={(v) => setConn(v)} className="tabular" />}</Field>
          </CardBody></Card>

          <Card><CardHeader title={t('admin.pkg_section_reseller')} description={t('admin.pkg_credits_sub')} /><CardBody className="space-y-3">
            <Field label={t('admin.price_credits')} hint={credits === 0 ? t('admin.pkg_free_hint') : t('admin.pkg_credits_hint')}>
              {(id) => (
                <div className="space-y-2">
                  <CreditInput id={id} min={0} value={credits} onChange={(v) => setCredits(v)} className="tabular w-28!" />
                  <div className="flex flex-wrap gap-1.5">{CREDIT_PRESETS.map((c) => presetButton(c === credits, c === 0 ? t('admin.free') : t(c === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n: c }), () => setCredits(c), c))}</div>
                </div>
              )}
            </Field>
          </CardBody></Card>
        </div>

        <div className="space-y-4">
          {trial ? (
            <Card><CardHeader icon={<FlaskConical />} title={t('admin.trial_package')} /><CardBody className="space-y-3 text-[13px] text-muted">
              <p>{t('admin.trial_package_desc')} {t('admin.trial_package_hint')}</p>
              <p>{t('admin.pkg_trial_shop_note')} <Link to="/storefronts" className="font-medium text-primary underline">{t('admin.sf_title')}</Link></p>
            </CardBody></Card>
          ) : (
            <>
              <Card><CardHeader icon={<Store />} title={t('admin.package_sale')} description={t('admin.pkg_sale_sub')} /><CardBody className="space-y-5">
                <Switch checked={inShop} onChange={setInShop} label={t('admin.in_shop_label')} description={t('admin.in_shop_desc')} />
                <Field label={t('admin.price_money', { currency })} hint={t('admin.price_money_hint')}>
                  {(id) => <Input id={id} inputMode="decimal" value={price} onChange={(e) => setPrice(e.target.value)} placeholder="9.99" className="tabular w-32!" />}
                </Field>
                <CurrencyPrices base={currency} baseCents={priceCents || 0} prices={prices} onPrices={setPrices} minPrices={minPrices} onMinPrices={setMinPrices} />
                {priceCents > 0 && (
                  <div className="grid grid-cols-2 gap-4">
                    <Field label={t('admin.extra_conn_price', { currency })} hint={t('admin.extra_conn_price_hint')}>
                      {(id) => <Input id={id} inputMode="decimal" value={extraPrice} onChange={(e) => setExtraPrice(e.target.value)} placeholder="2.00" className="tabular" />}
                    </Field>
                    <Field label={t('admin.extra_conn_max')} hint={t('admin.extra_conn_max_hint')}>
                      {(id) => <NumberInput id={id} min={0} max={20} value={extraMax} onChange={(v) => setExtraMax(v)} className="tabular" />}
                    </Field>
                  </div>
                )}
              </CardBody></Card>
              {inShop && (
                <Card><CardHeader title={t('admin.pkg_presentation')} /><CardBody className="space-y-4">
                  <PackageShopFields category={shopCat} featured={featured} features={features} onCategory={setShopCat} onFeatured={setFeatured} onFeatures={setFeatures} />
                  <div className="grid grid-cols-2 gap-4">
                    <Field label={t('admin.pkg_badge')} hint={t('admin.pkg_badge_hint')}>{(id) => <Input id={id} value={badge} maxLength={40} onChange={(e) => setBadge(e.target.value)} placeholder="Best value" />}</Field>
                    <Field label={t('admin.pkg_compare', { currency })} hint={t('admin.pkg_compare_hint')}>{(id) => <Input id={id} inputMode="decimal" value={compare} onChange={(e) => setCompare(e.target.value)} placeholder="14.99" className="tabular" />}</Field>
                  </div>
                  <Field label={t('admin.pkg_tagline')} hint={t('admin.pkg_tagline_hint')}>{(id) => <Input id={id} value={tagline} maxLength={160} onChange={(e) => setTagline(e.target.value)} placeholder="For the whole family" />}</Field>
                  <TranslationFields value={translations} onChange={setTranslations} main={{ name, features, badge, tagline }}
                    fields={[{ key: 'name', label: t('admin.col_name') }, { key: 'tagline', label: t('admin.pkg_tagline') }, { key: 'badge', label: t('admin.pkg_badge') }, { key: 'features', label: t('admin.shop_features'), rows: 3 }]} />
                  <h3 className="pt-2 text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.pkg_who')}</h3>
                  <Switch checked={firstOnly} onChange={(v) => { setFirstOnly(v); if (v) setRenewOnly(false); }} label={t('admin.pkg_first_only')} description={t('admin.pkg_first_only_desc')} />
                  <Switch checked={renewOnly} onChange={(v) => { setRenewOnly(v); if (v) setFirstOnly(false); }} label={t('admin.pkg_renew_only')} description={t('admin.pkg_renew_only_desc')} />
                </CardBody></Card>
              )}
            </>
          )}

          <Card>
            <CardHeader icon={<Boxes />} title={t('admin.nav_bouquets')}
              description={bouquetIds.length === 0 ? t('admin.package_bouquets_none') : t(bouquetIds.length === 1 ? 'admin.user_bouquets_some_one' : 'admin.user_bouquets_some', { n: bouquetIds.length })}
              actions={bouquetIds.length > 0 && <Button size="sm" onClick={() => setBouquetIds([])}>{t('admin.pkg_bouquets_clear')}</Button>} />
            <CardBody>
              {pkg && <p className="mb-3 text-[13px] text-text-2">{t('admin.pkg_bouquets_follow')}</p>}
              <CheckList value={bouquetIds} onChange={setBouquetIds} maxHeight={320} emptyLabel={t('admin.no_results')} searchPlaceholder={t('admin.search')} allLabel={t('admin.select_all')} options={bouquetOptions} />
            </CardBody>
          </Card>

          <Card>
            <CardHeader icon={<ShieldCheck />} title={t('admin.pkg_rules_title')} description={t('admin.pkg_rules_sub')} />
            <CardBody className="space-y-4">
              <PackageRuleFields value={rules} onChange={setRules} />
              <DeliveryFields value={delivery} onChange={setDelivery} mag={rules.kinds === 'all' ? undefined : rules.kinds === 'mag'} />
              {pkg && (
                <div className="flex flex-wrap items-center gap-3 border-t border-border pt-4">
                  <p className="min-w-0 flex-1 text-[13px] text-text-2">{dirty ? t('admin.pkg_rules_save_first') : t('admin.pkg_rules_keep')}</p>
                  <Button disabled={dirty || !pkg.line_count} onClick={() => setApplying(true)}>{t('admin.pkg_rules_apply')}…</Button>
                </div>
              )}
            </CardBody>
          </Card>
        </div>
      </div>
      {applying && pkg && <ApplyRulesModal pkg={pkg} onClose={() => setApplying(false)} />}
      <FormBar dirty={dirty} onCancel={onClose} saveLabel={edit ? t('admin.save') : t('admin.create')} saving={save.isPending} info={<span className="truncate">{summary}</span>} />
    </form>
  );
}
