import { useMemo, useState } from 'react';
import { Pencil, Plus, Puzzle, Trash2 } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { useBillingSetup, useBouquets, usePackages } from '../lib/queries';
import { centsInput, fmtMoney, priceOf } from '../lib/money';
import { CurrencyPrices, pricesInput, pricesValue } from './Currencies';
import {
  useAddLineAddons, useAddons, useDeleteAddon, useLineAddons, useRemoveLineAddon, useSaveAddon, type Addon, type LineAddon,
} from '../lib/addons';
import type { User } from '../lib/types';
import { bouquetHint } from '../lib/bouquets';
import { dateTime, fmtDate } from '../lib/format';
import {
  Alert, Badge, Button, Card, Checkbox, CheckList, CreditInput, DataTable, actionsColumn, EmptyState, Field, FormModal, Input, Menu, Modal, MultiSelect,
  Skeleton, Switch, useConfirmAction, useDeleteAction, useToast, type Column,
} from '../components/ui';

type Translate = ReturnType<typeof useI18n>['t'];

const creditsText = (t: Translate, n: number) => (n === 0 ? t('admin.free') : t(n === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n }));
const sum = (list: number[]) => Number(list.reduce((a, b) => a + b, 0).toFixed(1));

/** Why a line takes no add-on: the text the panel answers with (store.AddonBlock). */
const BLOCKS: Record<string, string> = {
  restream: 'error.addon_line_restream', no_package: 'error.addon_line_no_package', trial: 'error.addon_line_trial', off: 'error.addon_line_off',
  not_started: 'error.addon_line_not_started', no_end: 'error.addon_line_no_end', expired: 'error.addon_line_expired', all_channels: 'error.addon_line_all_channels',
};

/** Add-ons: extra bouquets for a price a month, put on lines that have a package (Packages → Add-ons). */
export function AddonsTab() {
  const { t, lang } = useI18n();
  const { canWrite, isStaff } = useAuth();
  const currency = useBillingSetup(isStaff).data?.currency ?? 'EUR';
  const list = useAddons();
  const packages = usePackages();
  const del = useDeleteAddon();
  const deleteWith = useDeleteAction();
  const [edit, setEdit] = useState<Addon | 'new' | null>(null);
  const packageName = useMemo(() => new Map((packages.data ?? []).map((p) => [p.id, p.name])), [packages.data]);
  const columns: Column<Addon>[] = [
    {
      key: 'name', header: t('admin.col_name'), sortValue: (a) => a.name,
      cell: (a) => <div className="flex items-center gap-2"><span className="font-medium">{a.name}</span>{!a.enabled && <Badge>{t('admin.disabled_flag')}</Badge>}</div>,
    },
    { key: 'credits', header: t('admin.addon_col_month'), align: 'right', sortValue: (a) => a.credits, cell: (a) => (a.credits === 0 ? <span className="text-muted">{t('admin.free')}</span> : <span className="tabular">{a.credits}</span>) },
    ...(isStaff ? [{
      key: 'shop', header: t('admin.addon_col_shop'), align: 'right', hideBelow: 'sm', sortValue: (a) => a.price_cents,
      cell: (a) => (a.price_cents > 0 ? <span className="tabular">{fmtMoney(a.price_cents, currency, lang)}</span> : <span className="text-muted">{t('admin.addon_not_in_shop')}</span>),
    } satisfies Column<Addon>] : []),
    {
      key: 'bouquets', header: t('admin.nav_bouquets'), hideBelow: 'md',
      cell: (a) => <span title={a.bouquets.map((b) => b.name).join(', ')}><Badge tone="info">{t(a.bouquets.length === 1 ? 'admin.pkg_bouquets_count_one' : 'admin.pkg_bouquets_count', { n: a.bouquets.length })}</Badge></span>,
    },
    {
      key: 'fits', header: t('admin.addon_col_fits'), hideBelow: 'md',
      cell: (a) => (a.fits_package_ids ?? []).length === 0 ? <span className="text-muted">{t('admin.all_packages')}</span>
        : <span className="text-text-2">{(a.fits_package_ids ?? []).map((id) => packageName.get(id) ?? '#' + id).join(', ')}</span>,
    },
    { key: 'lines', header: t('admin.nav_lines'), align: 'right', hideBelow: 'sm', sortValue: (a) => a.line_count, cell: (a) => a.line_count },
    actionsColumn(t('admin.actions'), (a) => canWrite && (
      <Menu label={t('admin.actions')} items={[
        { label: t('admin.edit'), icon: <Pencil />, onSelect: () => setEdit(a) }, 'separator',
        { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => deleteWith({ title: t('admin.addon_delete_title', { name: a.name }), action: () => del.mutateAsync(a.id) }) },
      ]} />
    )),
  ];
  return (
    <>
      <Card>
        <div className="flex flex-wrap items-center gap-3 border-b border-border px-4 py-3">
          <p className="flex-1 text-[13px] text-muted">{t('admin.addons_about')}</p>
          {canWrite && <Button variant="primary" size="sm" icon={<Plus />} onClick={() => setEdit('new')}>{t('admin.addon_new')}</Button>}
        </div>
        <DataTable rows={list.data} columns={columns} rowKey={(a) => a.id} loading={list.isLoading} onRowClick={canWrite ? (a) => setEdit(a) : undefined}
          empty={<EmptyState icon={<Puzzle />} title={t('admin.addons_empty')} description={t('admin.addons_about')} />} />
      </Card>
      {edit && <AddonDialog addon={edit === 'new' ? undefined : edit} onClose={() => setEdit(null)} />}
    </>
  );
}

function AddonDialog({ addon, onClose }: { addon?: Addon; onClose: () => void }) {
  const { t } = useI18n();
  const bouquets = useBouquets();
  const packages = usePackages();
  const save = useSaveAddon();
  const [name, setName] = useState(addon?.name ?? '');
  const [credits, setCredits] = useState(addon?.credits ?? 1);
  const [enabled, setEnabled] = useState(addon?.enabled ?? true);
  const [bouquetIds, setBouquetIds] = useState<number[]>(addon?.bouquet_ids ?? []);
  const [fits, setFits] = useState<number[]>(addon?.fits_package_ids ?? []);
  const currency = useBillingSetup().data?.currency ?? 'EUR';
  const [price, setPrice] = useState(centsInput(addon?.price_cents ?? 0));
  const [prices, setPrices] = useState(() => pricesInput(addon?.prices));
  const [minPrices, setMinPrices] = useState(() => pricesInput(addon?.min_prices));
  const priceCents = priceOf(price);
  const all = fits.length === 0;
  const choices = (packages.data ?? []).filter((p) => !p.is_trial);
  const submit = async () => {
    if (!name.trim()) throw new Error(t('admin.required'));
    if (bouquetIds.length === 0) throw new Error(t('error.addon_needs_bouquet'));
    const priceList = pricesValue(prices), minList = pricesValue(minPrices);
    if (Number.isNaN(priceCents) || !priceList || !minList) throw new Error(t('admin.price_invalid'));
    await save.mutateAsync({ id: addon?.id, body: { name: name.trim(), enabled, credits, bouquet_ids: bouquetIds, fits_package_ids: fits, price_cents: priceCents, prices: priceList, min_prices: minList } });
  };
  return (
    <FormModal onClose={onClose} onSubmit={submit} saving={save.isPending} width={520} title={addon ? addon.name : t('admin.addon_new')} description={t('admin.addons_about')}>
      <Field label={t('admin.col_name')} required>{(id) => <Input id={id} value={name} maxLength={100} onChange={(e) => setName(e.target.value)} />}</Field>
      <Field label={t('admin.addon_price_month')} hint={t('admin.addon_price_hint')}>
        {(id) => <CreditInput id={id} min={0} max={1_000_000} value={credits} onChange={(v) => setCredits(v ?? 0)} className="tabular w-28!" />}
      </Field>
      <Field label={t('admin.addon_shop_price', { currency })} hint={t('admin.addon_shop_price_hint')}>
        {(id) => <Input id={id} inputMode="decimal" value={price} onChange={(e) => setPrice(e.target.value)} placeholder="–" className="tabular w-32!" />}
      </Field>
      <CurrencyPrices base={currency} baseCents={priceCents || 0} prices={prices} onPrices={setPrices} minPrices={minPrices} onMinPrices={setMinPrices} />
      <Field label={t('admin.addon_fits')} hint={t('admin.addon_fits_hint')}>
        {() => (
          <div className="space-y-2">
            <Checkbox checked={all} label={t('admin.all_packages')} onChange={(v) => setFits(v ? [] : choices.slice(0, 1).map((p) => p.id))} />
            {!all && <MultiSelect options={choices.map((p) => ({ id: p.id, label: p.name }))} value={fits} onChange={setFits}
              placeholder={t('admin.rp_pick_packages')} emptyLabel={t('admin.no_results')} removeLabel={t('admin.remove')} />}
          </div>
        )}
      </Field>
      <Switch checked={enabled} onChange={setEnabled} label={t('admin.f_enabled')} description={t('admin.addon_enabled_desc')} />
      <section className="space-y-3 border-t border-border pt-5">
        <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.nav_bouquets')}</h3>
        <p className="text-[13px] text-muted">{t('admin.addon_bouquets_hint')}</p>
        <CheckList value={bouquetIds} onChange={setBouquetIds} maxHeight={260} emptyLabel={t('admin.no_results')} searchPlaceholder={t('admin.search')} allLabel={t('admin.select_all')}
          options={(bouquets.data ?? []).map((b) => ({ id: b.id, label: b.name, hint: bouquetHint(t, b) }))} />
      </section>
    </FormModal>
  );
}

/** When an add-on of a line ends: on its own day if it was left out of a renewal, else with the line. */
const endText = (t: Translate, a: LineAddon, lang: string) => (a.ends_at ? t('admin.addon_ends_on', { date: fmtDate(a.ends_at, lang) }) : t('admin.addon_ends_with_line'));

/** A line's add-ons: what it has (remove, with what comes back) and what it can get, priced for the days it still runs. */
export function LineAddonsModal({ line, onClose }: { line: User; onClose: () => void }) {
  const { t, lang } = useI18n();
  const { admin, isStaff, canWrite } = useAuth();
  const q = useLineAddons(line.id);
  const add = useAddLineAddons();
  const remove = useRemoveLineAddon();
  const confirm = useConfirmAction();
  const toast = useToast();
  const [picked, setPicked] = useState<number[]>([]);
  const [error, setError] = useState<string | null>(null);
  const d = q.data;
  const offers = d?.offers ?? [];
  const chosen = offers.filter((o) => picked.includes(o.id));
  const cost = sum(chosen.map((o) => o.credits));
  const balance = admin?.credits ?? 0;
  const short = !!d && !d.free && cost > balance;
  const row = 'flex items-start justify-between gap-4';
  const submit = async () => {
    setError(null);
    try {
      const r = await add.mutateAsync({ id: line.id, addon_ids: chosen.map((o) => o.id) });
      toast(r.charged > 0 ? t('admin.addon_added_charged', { n: r.added.length, credits: creditsText(t, r.charged) }) : t('admin.addon_added', { n: r.added.length }));
      onClose();
    } catch (e) { setError((e as Error).message); }
  };
  const take = (a: LineAddon) => confirm({
    title: t('admin.addon_remove_title', { name: a.name }),
    description: a.refund > 0 ? t('admin.addon_remove_refund', { credits: creditsText(t, a.refund) }) : q.data?.refund_off ? t('admin.addon_remove_no_right') : t('admin.addon_remove_no_refund'),
    confirmLabel: t('admin.remove'), danger: true, success: t('admin.addon_removed', { name: a.name }),
    action: () => remove.mutateAsync({ id: line.id, addon: a.id }),
  });
  return (
    <Modal open onClose={onClose} onSubmit={submit} width={520} title={t('admin.addons_title', { name: line.username })} description={t('admin.addons_line_sub')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button>{canWrite && <Button type="submit" variant="primary" loading={add.isPending} disabled={chosen.length === 0 || short}>{t('admin.addon_add')}</Button>}</>}>
      {error && <Alert tone="danger">{error}</Alert>}
      {q.error && <Alert tone="danger">{(q.error as Error).message}</Alert>}
      {!d && !q.error && <Skeleton className="h-24" />}
      {d && d.has.length > 0 && (
        <section className="space-y-2">
          <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.addons_has')}</h3>
          <ul className="divide-y divide-border rounded-md border border-border">
            {d.has.map((a) => (
              <li key={a.id} className="flex items-center justify-between gap-3 px-3 py-2 text-sm">
                <div className="min-w-0"><div className="truncate font-medium">{a.name}</div><div className="text-xs text-muted">{endText(t, a, lang)}</div></div>
                {canWrite && <Button size="sm" variant="ghost" icon={<Trash2 />} onClick={() => { void take(a); }}>{t('admin.remove')}</Button>}
              </li>
            ))}
          </ul>
        </section>
      )}
      {d && d.block !== '' && <Alert tone="info">{t(BLOCKS[d.block] ?? 'error.addon_not_allowed')}</Alert>}
      {d && d.block === '' && offers.length === 0 && <Alert tone="info">{t(d.has.length > 0 ? 'admin.addons_none_left' : 'admin.addons_none_fit')}</Alert>}
      {d && d.block === '' && offers.length > 0 && (
        <section className="space-y-2">
          <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.addons_can_get')}</h3>
          <ul className="divide-y divide-border rounded-md border border-border">
            {offers.map((o) => (
              <li key={o.id} className="flex items-start justify-between gap-3 px-3 py-2 text-sm">
                <Checkbox checked={picked.includes(o.id)} disabled={!canWrite} onChange={(v) => setPicked((p) => (v ? [...p, o.id] : p.filter((x) => x !== o.id)))}
                  label={o.name} description={d.free ? undefined : t('admin.addon_offer_price', { monthly: creditsText(t, o.monthly), days: o.days })} />
                {!d.free && <span className="shrink-0 pt-0.5 font-medium tabular-nums">{creditsText(t, o.credits)}</span>}
              </li>
            ))}
          </ul>
          <div className="space-y-2 rounded-md border border-border bg-surface-2 p-4 text-sm">
            <div className={row}><span className="text-muted">{t('admin.addon_line_ends')}</span><span className="text-right">{dateTime(line.exp_date)} · {t(d.days === 1 ? 'admin.addon_days_left_one' : 'admin.addon_days_left', { n: d.days })}</span></div>
            {d.free
              ? <div className={row}><span className="text-muted">{t('admin.cost')}</span><span className="text-right font-medium">{isStaff ? t('admin.addon_free_team') : t('admin.plan_free')}</span></div>
              : <div className={row}><span className="text-muted">{t('admin.cost')}</span>
                  <span className="text-right font-medium tabular-nums">{chosen.length === 0 ? '–' : `${creditsText(t, cost)} · ${t('admin.balance_after', { n: Number((balance - cost).toFixed(1)) })}`}</span></div>}
            {!d.free && <p className="text-xs text-muted">{t('admin.addon_rule')}</p>}
          </div>
          {short && <Alert tone="danger">{t('error.insufficient_credits')}</Alert>}
        </section>
      )}
    </Modal>
  );
}

/**
 * The add-ons a renewal takes along: all ticked; one that is unticked ends with the day the line
 * would have ended. packageId: the package the line is renewed with; an add-on that is not for it goes at once.
 * value undefined = those that run to the line's end (what the API does when addon_ids is left out).
 */
export function RenewAddons({ lineId, packageId, value, onChange }: { lineId: number; packageId: number | null | undefined; value: number[] | undefined; onChange: (ids: number[] | undefined) => void }) {
  const { t, lang } = useI18n();
  const q = useLineAddons(lineId);
  const has = q.data?.has ?? [];
  if (has.length === 0) return null;
  const all = has.map((a) => a.id);
  // as the API does without addon_ids: one that was left out before stays out until it is ticked
  const ticked = value ?? has.filter((a) => !a.ends_at).map((a) => a.id);
  const fits = (a: LineAddon) => a.fits_package_ids.length === 0 || packageId == null || a.fits_package_ids.includes(packageId);
  const set = (id: number, on: boolean) => onChange(all.filter((x) => (x === id ? on : ticked.includes(x))));
  return (
    <Field label={t('admin.addons_renew')} hint={t('admin.addons_renew_hint')}>
      {() => (
        <ul className="divide-y divide-border rounded-md border border-border">
          {has.map((a) => (
            <li key={a.id} className="px-3 py-2 text-sm">
              <Checkbox checked={fits(a) && ticked.includes(a.id)} disabled={!fits(a)} onChange={(v) => set(a.id, v)} label={a.name}
                description={!fits(a) ? t('admin.addon_ends_unfit') : ticked.includes(a.id) ? undefined : a.ends_at ? endText(t, a, lang) : t('admin.addon_ends_old')} />
            </li>
          ))}
        </ul>
      )}
    </Field>
  );
}
