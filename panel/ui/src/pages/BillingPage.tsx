import { PanelConnect } from './PanelConnect';
import { useEffect, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { AlertTriangle, BellRing, LayoutGrid, Infinity as InfinityIcon, Radio, Bitcoin, Gift, CheckCircle2, Coins, ExternalLink, Landmark, MailX, Pencil, Plus, RefreshCw, Store, TicketPercent, Trash2, Wallet, Receipt, XCircle } from 'lucide-react';
import { PlansTab } from './Plans';
import { ShopTab } from './ShopAdmin';
import { StorefrontsPage } from './storefronts/StorefrontsPage';
import { RewardsTab } from './RewardsTab';
import { EmailGuardTab } from './EmailGuard';
import { CurrenciesCard, useCurrencyForm } from './Currencies';
import { useMutation } from '@tanstack/react-query';
import { api } from '../lib/api';
import { webLink } from '../lib/weblink';
import { useI18n } from '../lib/i18n';
import { AreaScope, useAuth } from '../lib/auth';
import {
  useBillingSetup, useBuyCredits, useCheckBilling, useCheckOrder, useCreditPacks, useDeleteCreditPack, useOrderByRef, useOrders,
  useSaveBillingSetup, useSaveCreditPack, useCoupons, useSaveCoupon, useDeleteCoupon, useOrderAction,
  useCurrencies,
} from '../lib/queries';
import { centsInput, fmtMoney, parseMoney } from '../lib/money';
import { fmtDate, fmtRelative } from '../lib/format';
import type { BillingCheck, BillingSetup, Coupon, CouponQuote, CreditPack, Order, OrderStatus } from '../lib/types';
import {
  Alert, Badge, Button, buttonClass, Card, CardBody, CardGrid, CardHeader, CopyField, DataTable, actionsColumn, FormBar, FormModal, EmptyState, Field, Input, CreditInput, NumberInput, Menu, PageHeader, Segmented,
  Select, Switch, Tabs, Textarea, Toolbar, useConfirm, useDeleteAction, useToast, type Column, type Tone,
} from '../components/ui';

const statusTone: Record<OrderStatus, Tone> = { paid: 'success', pending: 'warning', expired: 'neutral', invalid: 'danger', failed: 'danger' };

/** A reseller buys its credits here. The team's orders are Customers & Sales › Orders (OrdersPage, #179). */
export function BillingPage() {
  return <BuyCredits />;
}

/** Paid more or less than ordered: a notice, nothing is booked automatically. */
function PayNotice({ o, paid }: { o: Order; paid: number }) {
  const { t, lang } = useI18n();
  const over = paid > o.amount_cents;
  const v = fmtMoney(paid, o.currency, lang);
  return (
    <span className="mt-0.5 flex items-center justify-end gap-1 text-xs text-warning" title={t(over ? 'admin.order_overpaid_hint' : 'admin.order_underpaid_hint')}>
      <AlertTriangle className="size-3.5 shrink-0" />
      {t(over ? 'admin.order_overpaid' : 'admin.order_underpaid', { v })}
    </span>
  );
}

function OrderStatusBadge({ o }: { o: Order }) {
  const { t } = useI18n();
  const processing = o.status === 'pending' && o.invoice_status === 'Processing';
  return (
    <span title={o.error || undefined}>
      <Badge tone={processing ? 'info' : statusTone[o.status]} dot>{t(processing ? 'admin.order_processing' : `admin.order_${o.status}`)}</Badge>
    </span>
  );
}

function useOrderDescription() {
  const { t, lang } = useI18n();
  // Translate the generated credit quantity without rewriting a custom description.
  return (o: Order) => {
    const suffix = ` – ${o.credits} credits`;
    if (o.kind !== 'credits' || !o.description.endsWith(suffix)) return o.description;
    const quantity = t(o.credits === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n: o.credits.toLocaleString(lang) });
    return `${o.description.slice(0, -suffix.length)} – ${quantity}`;
  };
}

function useOrderColumns(staff: boolean, sell: boolean, onCheck?: (o: Order) => void, onManual?: (o: Order, action: 'confirm' | 'cancel' | 'deliver') => void): Column<Order>[] {
  const { t, lang } = useI18n();
  const description = useOrderDescription();
  return [
    {
      key: 'date', header: t('admin.col_date'), sortValue: (o) => o.created_at,
      cell: (o) => <div><div className="text-text">{fmtDate(o.created_at, lang)}</div><div className="text-xs text-muted">{fmtRelative(o.created_at, lang)}</div></div>,
    },
    {
      // takes the room that is left and shortens a long description (the other cells do not wrap)
      key: 'what', header: t('admin.order_what'), className: 'w-full max-w-0',
      cell: (o) => (
        <div className="min-w-0">
          <div className="flex min-w-0 items-center gap-2"><Badge tone="info">{t(`admin.order_kind_${o.kind}`)}</Badge><span className="min-w-0 truncate text-text" title={description(o)}>{description(o)}</span></div>
          {(o.method !== 'btcpay' || o.coupon_code) && (
            <div className="mt-0.5 flex flex-wrap gap-1.5 text-xs text-muted">
              {o.method !== 'btcpay' && <Badge tone={o.method === 'manual' ? 'warning' : 'neutral'}>{t(`admin.pay_method_${o.method}`)}</Badge>}
              {o.coupon_code && <span>{t('admin.coupon_used', { code: o.coupon_code, amount: fmtMoney(o.discount_cents, o.currency, lang) })}</span>}
            </div>
          )}
          {o.error && <div className="max-w-72 truncate text-xs text-danger">{o.error}</div>}
        </div>
      ),
    },
    ...(staff ? [{
      key: 'who', header: t('admin.order_who'), hideBelow: 'md' as const,
      cell: (o: Order) => <span className="text-text-2">{o.account_name || o.customer_email || o.username || o.email || '–'}{o.by_seller && !sell && <span className="block text-xs text-muted">{t('admin.order_sold_by', { name: o.seller_name || '–' })}</span>}</span>,
    }] : []),
    {
      key: 'amount', header: t('admin.col_price'), align: 'right', sortValue: (o) => o.amount_cents, cell: (o) => (
        <span className="tabular">
          {fmtMoney(o.amount_cents, o.currency, lang)}
          {o.paid_cents != null && o.paid_cents !== o.amount_cents && <PayNotice o={o} paid={o.paid_cents} />}
        </span>
      ),
    },
    { key: 'status', header: t('admin.col_status'), sortValue: (o) => o.status, cell: (o) => <OrderStatusBadge o={o} /> },
    actionsColumn(t('admin.actions'), (o) => (
        <span onClick={(e) => e.stopPropagation()}>
          <Menu label={t('admin.actions')} items={[
            ...(webLink(o.checkout_url) ? [{ label: t('admin.order_open_invoice'), icon: <ExternalLink />, onSelect: () => window.open(webLink(o.checkout_url), '_blank', 'noopener') }] : []),
            ...(staff && onCheck && o.status !== 'paid' && o.status !== 'failed' && o.invoice_id && (o.method === 'btcpay' || o.method === '11pay') ? [{ label: t('admin.order_check'), icon: <RefreshCw />, onSelect: () => onCheck(o) }] : []),
            ...(staff && onManual && o.method === 'manual' && o.status === 'pending' ? [
              { label: t('admin.order_confirm'), icon: <CheckCircle2 />, onSelect: () => onManual(o, 'confirm') },
              { label: t('admin.order_cancel'), icon: <XCircle />, danger: true, onSelect: () => onManual(o, 'cancel') },
            ] : []),
            // A seller's paid order that failed (not enough credits): deliver once topped up.
            ...(staff && onManual && o.by_seller && o.status === 'failed' && (o.invoice_id || o.method === 'manual' || o.method === 'free') ? [
              { label: t('admin.order_deliver'), icon: <CheckCircle2 />, onSelect: () => onManual(o, 'deliver') },
            ] : []),
          ]} />
        </span>
      ),
    ),
  ];
}

// ---- staff ------------------------------------------------------------------------------

// Orders (menu: customers & sales, OrdersPage) holds what happened – orders with
// their invoices, the credit ledger; Shop how it is sold.
export type SettingsTab = 'storefronts' | 'setup' | 'categories' | 'packs' | 'plans' | 'coupons' | 'rewards' | 'protection' | 'setup';
export const settingsTabs: SettingsTab[] = ['storefronts', 'setup', 'categories', 'packs', 'plans', 'coupons', 'rewards', 'protection', 'setup'];

export const useBillingReady = (enabled = true) => {
  const setup = useBillingSetup(enabled);
  const ready = !!setup.data?.pay11 || (!!setup.data?.has_api_key && !!setup.data?.server_url && !!setup.data?.store_id) || !!setup.data?.manual_enabled;
  return { loaded: !!setup.data, ready };
};

export function NotReady() {
  const { t } = useI18n();
  return (
    <Alert tone="warning" title={t('admin.billing_not_ready')} className="mb-4">
      {t('admin.billing_not_ready_desc')} <Link to="/storefronts?tab=setup" className="font-medium text-primary underline">{t('admin.billing_setup')}</Link>
    </Alert>
  );
}

/** The shop: the storefronts (each with its own look, pages, prices and domains) and what all of
 *  them share – the payment setup, categories and logos, coupons, rewards, credit packs, plans and
 *  the e-mail protection of sign-ups. The shop of before is the main storefront. */
export function ShopSettingsPage() {
  const { t } = useI18n();
  const { can } = useAuth();
  const [params, setParams] = useSearchParams();
  // The storefronts open with their own right; the payment tabs only with the payments' right.
  // The e-mail protection of sign-ups is a setting.
  const payments = can('billing', 'read');
  const protection = payments && can('settings', 'read');
  const asked = params.get('tab') === 'shop' ? 'storefronts' : params.get('tab');
  const tab = settingsTabs.find((x) => x === asked && (x === 'storefronts' || (x === 'protection' ? protection : payments))) ?? 'storefronts';
  const { loaded, ready } = useBillingReady(payments);
  const setup = useBillingSetup(payments);
  return (
    <>
      <PageHeader title={t('admin.nav_shop')} description={t('admin.shop_page_sub')}
        actions={payments && <Link to="/orders" className={buttonClass()}><Wallet />{t('admin.billing_orders')}</Link>} />
      {loaded && !ready && tab !== 'setup' && tab !== 'storefronts' && <NotReady />}
      {payments && (
        <Tabs<SettingsTab> value={tab} onChange={(v) => setParams({ tab: v })} className="mb-4" items={[
          { value: 'storefronts', label: t('admin.sf_title'), icon: <Store /> },
          { value: 'setup', label: t('admin.shop_tab_payments'), icon: <Landmark />, alert: loaded ? !ready : false },
          { value: 'categories', label: t('admin.shop_categories'), icon: <LayoutGrid /> },
          { value: 'packs', label: t('admin.credit_packs'), icon: <Coins /> },
          { value: 'plans', label: t('admin.plans_tab'), icon: <InfinityIcon /> },
          { value: 'coupons', label: t('admin.coupons'), icon: <TicketPercent /> },
          { value: 'rewards', label: t('admin.rw_tab'), icon: <Gift /> },
          ...(protection ? [{ value: 'protection' as const, label: t('admin.eg_tab'), icon: <MailX /> }] : []),
        ]} />
      )}
      {tab === 'storefronts' && <StorefrontsPage embedded />}
      <AreaScope area="billing">
        {tab === 'categories' && <ShopTab />}
        {tab === 'packs' && <PacksTab />}
        {tab === 'plans' && <PlansTab />}
        {tab === 'coupons' && <CouponsTab />}
        {tab === 'rewards' && <RewardsTab currency={setup.data?.currency ?? 'EUR'} />}
        {tab === 'setup' && <SetupTab />}
      </AreaScope>
      <AreaScope area="settings">{tab === 'protection' && <EmailGuardTab />}</AreaScope>
    </>
  );
}

export function OrdersTab({ sell = false }: { sell?: boolean }) {
  const { t, lang } = useI18n();
  const toast = useToast();
  const [status, setStatus] = useState('');
  const orders = useOrders(status, sell);
  const check = useCheckOrder(sell);
  const action = useOrderAction(sell);
  const confirm = useConfirm();
  const description = useOrderDescription();
  const manual = async (o: Order, a: 'confirm' | 'cancel' | 'deliver') => {
    if (a === 'deliver') {
      action.mutateAsync({ id: o.id, action: a }).then(() => toast(t('admin.order_confirmed')), (e) => toast((e as Error).message, 'error'));
      return;
    }
    if (!(await confirm({ title: t(`admin.order_${a}_title`, { what: description(o) }), description: t(`admin.order_${a}_desc`, { amount: fmtMoney(o.amount_cents, o.currency, lang), ref: o.ref.slice(0, 8) }),
      confirmLabel: t(`admin.order_${a}`), cancelLabel: t('admin.cancel'), danger: a === 'cancel' }))) return;
    action.mutateAsync({ id: o.id, action: a }).then(() => toast(t(a === 'confirm' ? 'admin.order_confirmed' : 'admin.order_cancelled')), (e) => toast((e as Error).message, 'error'));
  };
  const columns = useOrderColumns(true, sell, (o) => check.mutateAsync(o.id).then((n) => toast(t(`admin.order_${n.status}`)), (e) => toast((e as Error).message, 'error')), manual);
  return (
    <Card>
      <Toolbar>
        <Segmented value={status} onChange={setStatus} size="sm" options={[
          { value: '', label: t('admin.filter_all') }, { value: 'paid', label: t('admin.order_paid') },
          { value: 'pending', label: t('admin.order_pending') }, { value: 'failed', label: t('admin.order_failed') },
        ]} />
      </Toolbar>
      <DataTable rows={orders.data} columns={columns} rowKey={(o) => o.id} loading={orders.isLoading} defaultSort={{ key: 'date', dir: 'desc' }}
        empty={<EmptyState icon={<Wallet />} title={t('admin.no_orders')} description={t('admin.no_orders_desc')} />} />
    </Card>
  );
}

export function PacksTab({ sell = false }: { sell?: boolean }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const packs = useCreditPacks(sell);
  const del = useDeleteCreditPack(sell);
  const deleteWith = useDeleteAction();
  const [drawer, setDrawer] = useState<CreditPack | 'new' | null>(null);
  const currency = packs.data?.offer.currency ?? 'EUR';
  const remove = (p: CreditPack) => deleteWith({ title: t('admin.delete_pack_title', { name: p.name }), action: () => del.mutateAsync(p.id) });
  const columns: Column<CreditPack>[] = [
    { key: 'name', header: t('admin.col_name'), cell: (p) => <span className="flex items-center gap-2 font-medium">{p.name}{!p.enabled && <Badge>{t('admin.disabled_flag')}</Badge>}</span> },
    { key: 'credits', header: t('admin.col_credits'), align: 'right', sortValue: (p) => p.credits, cell: (p) => <span className="tabular">{p.credits.toLocaleString(lang)}</span> },
    { key: 'price', header: t('admin.col_price'), align: 'right', sortValue: (p) => p.price_cents, cell: (p) => <span className="tabular">{fmtMoney(p.price_cents, currency, lang)}</span> },
    { key: 'per', header: t('admin.per_credit'), align: 'right', hideBelow: 'sm', cell: (p) => <span className="tabular text-text-2">{fmtMoney(Math.round(p.price_cents / p.credits), currency, lang)}</span> },
    actionsColumn(t('admin.actions'), (p) => canWrite && <Menu label={t('admin.actions')} items={[
        { label: t('admin.edit'), icon: <Pencil />, onSelect: () => setDrawer(p) }, 'separator',
        { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => remove(p) },
      ]} />,
    ),
  ];
  return (
    <Card>
      <CardHeader icon={<Coins />} title={t('admin.credit_packs')} description={t(sell ? 'admin.sell_packs_sub' : 'admin.credit_packs_sub')}
        actions={canWrite && <Button variant="primary" size="sm" icon={<Plus />} onClick={() => setDrawer('new')}>{t('admin.new_pack')}</Button>} />
      <DataTable rows={packs.data?.packs} columns={columns} rowKey={(p) => p.id} loading={packs.isLoading}
        onRowClick={canWrite ? (p) => setDrawer(p) : undefined}
        empty={<EmptyState icon={<Coins />} title={t('admin.no_packs')} description={t('admin.credit_packs_sub')} />} />
      {drawer && <PackDrawer pack={drawer === 'new' ? undefined : drawer} currency={currency} sell={sell} onClose={() => setDrawer(null)} />}
    </Card>
  );
}

function PackDrawer({ pack, currency, sell, onClose }: { pack?: CreditPack; currency: string; sell: boolean; onClose: () => void }) {
  const { t } = useI18n();
  const save = useSaveCreditPack(sell);
  const [name, setName] = useState(pack?.name ?? '');
  const [credits, setCredits] = useState(pack?.credits ?? 10);
  const [price, setPrice] = useState(centsInput(pack?.price_cents ?? 0));
  const [enabled, setEnabled] = useState(pack?.enabled ?? true);
  const submit = async () => {
    const cents = parseMoney(price);
    if (!name.trim()) throw new Error(t('admin.required'));
    if (Number.isNaN(cents) || cents <= 0) throw new Error(t('admin.price_invalid'));
    await save.mutateAsync({ id: pack?.id, body: { name: name.trim(), credits, price_cents: cents, enabled } });
  };
  return (
    <FormModal onClose={onClose} onSubmit={submit} saving={save.isPending} width={460} title={pack ? pack.name : t('admin.new_pack')} description={t('admin.credit_packs_sub')}>
      <Field label={t('admin.col_name')} required>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} placeholder="Starter" />}</Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('admin.col_credits')} required>{(id) => <CreditInput id={id} min={0.1} value={credits} onChange={(v) => setCredits(v)} className="tabular" />}</Field>
        <Field label={t('admin.price_money', { currency })} required>{(id) => <Input id={id} inputMode="decimal" value={price} onChange={(e) => setPrice(e.target.value)} placeholder="50.00" className="tabular" />}</Field>
      </div>
      <Switch checked={enabled} onChange={setEnabled} label={t('admin.f_enabled')} description={t('admin.pack_enabled_desc')} />
    </FormModal>
  );
}

type SetupForm = {
  server_url: string; store_id: string; currency: string; credits_enabled: boolean; renew_enabled: boolean; shop_enabled: boolean; signup_enabled: boolean;
  shop_info: string; manual_enabled: boolean; manual_info: string; reminder_days: number; restream_enabled: boolean;
  seller_shop: boolean;
};
const setupForm = (s: BillingSetup): SetupForm => ({
  server_url: s.server_url, store_id: s.store_id, currency: s.currency, credits_enabled: s.credits_enabled, renew_enabled: s.renew_enabled, shop_enabled: s.shop_enabled,
  signup_enabled: s.signup_enabled, shop_info: s.shop_info, manual_enabled: s.manual_enabled, manual_info: s.manual_info, reminder_days: s.reminder_days,
  restream_enabled: !!s.restream_enabled, seller_shop: !!s.seller_shop,
});

/** The payment setup (and, for the operator, the currencies): one form, one save bar in the shell's dock (docs/design.md › 7a). */
export function SetupTab({ sell = false }: { sell?: boolean }) {
  const { t } = useI18n();
  const { canWrite, hasSubs } = useAuth();
  const setup = useBillingSetup(true, sell);
  const save = useSaveBillingSetup(sell);
  const recheck = useCheckBilling(sell);
  const toast = useToast();
  const currencies = useCurrencyForm(!sell);
  const s = setup.data;
  const [form, setForm] = useState<SetupForm>(() => setupForm(s ?? ({} as BillingSetup)));
  const [apiKey, setApiKey] = useState('');
  const [check, setCheck] = useState<BillingCheck | null>(null);
  const [error, setError] = useState<string | null>(null);
  // Independent 11Pay checks refresh readiness without discarding edits here.
  useEffect(() => { if (s) setForm(setupForm(s)); }, [s?.updated_at, sell]);
  if (!s) return null;
  const saved = setupForm(s);
  const setupChanges = (Object.keys(saved) as (keyof SetupForm)[]).filter((k) => JSON.stringify(form[k]) !== JSON.stringify(saved[k])).length + Number(apiKey !== '');
  const changes = setupChanges + (sell ? 0 : currencies.changes);
  const set = <K extends keyof SetupForm>(k: K) => (v: SetupForm[K]) => setForm((f) => ({ ...f, [k]: v }));
  const discard = () => { setForm(saved); setApiKey(''); currencies.reset(); setError(null); };
  const submit = async () => {
    setError(null);
    try {
      if (!sell) await currencies.submit(t);
      if (setupChanges > 0) {
        const res = await save.mutateAsync({ ...form, ...(sell ? { restream_enabled: undefined } : { seller_shop: undefined }), ...(apiKey ? { api_key: apiKey } : {}) });
        setApiKey('');
        setCheck(res.setup.server_url || res.setup.has_api_key || res.setup.store_id ? res.check : null);
      }
      toast(t('admin.saved'));
    } catch (e) { setError((e as Error).message); }
  };
  const origin = location.origin;
  const copy = { copyLabel: t('admin.copy'), copiedLabel: t('admin.copied_short') };
  return (
    <div className="space-y-5">
    <PanelConnect sell={sell} canWrite={canWrite} />
    <form className="space-y-5" onSubmit={(e) => { e.preventDefault(); submit(); }}>
      {error && <Alert tone="danger">{error}</Alert>}
      {check && (check.ok
        ? <Alert tone="success" title={t('admin.btcpay_ok', { name: check.store_name ?? '' })}>
            {check.webhook === 'ok' ? t('admin.btcpay_webhook_ok') : check.webhook === 'no_public_url' ? t('admin.btcpay_webhook_none') : t('admin.btcpay_webhook_failed', { error: check.webhook })}
          </Alert>
        : <Alert tone="danger" title={t('admin.btcpay_failed')}>{check.error}</Alert>)}
      <CardGrid>
      <Card>
        <CardHeader icon={<Bitcoin />} accent="orange" title="BTCPay Server" description={t('admin.btcpay_sub')}
          actions={s.has_api_key && <Button size="sm" icon={<RefreshCw />} loading={recheck.isPending}
            onClick={() => recheck.mutateAsync().then((r) => setCheck(r.check), (e) => setError((e as Error).message))}>{t('admin.btcpay_test')}</Button>} />
        <CardBody className="space-y-4">
          <Field label={t('admin.btcpay_url')} hint={t('admin.btcpay_url_hint')}>
            {(id) => <Input id={id} value={form.server_url} disabled={!canWrite} onChange={(e) => set('server_url')(e.target.value)} placeholder="https://pay.example.com" />}
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('admin.btcpay_store')} hint={t('admin.btcpay_store_hint')}>
              {(id) => <Input id={id} value={form.store_id} disabled={!canWrite} onChange={(e) => set('store_id')(e.target.value)} className="font-mono" />}
            </Field>
            <Field label={t('admin.currency')} hint={t('admin.currency_hint')}>
              {(id) => <Input id={id} value={form.currency} disabled={!canWrite} maxLength={4} onChange={(e) => set('currency')(e.target.value.toUpperCase())} className="font-mono w-28!" />}
            </Field>
          </div>
          <Field label={t('admin.btcpay_key')} hint={t('admin.btcpay_key_hint')}>
            {(id) => <Input id={id} type="password" autoComplete="off" value={apiKey} disabled={!canWrite} onChange={(e) => setApiKey(e.target.value)}
              placeholder={s.has_api_key ? t('admin.btcpay_key_saved') : ''} className="font-mono" />}
          </Field>
          {s.webhook_url
            ? <CopyField label={t('admin.btcpay_webhook')} value={s.webhook_url} {...copy} />
            : <Alert tone="info">{t('admin.btcpay_webhook_none')}</Alert>}
          {s.webhook_id && <p className="text-[13px] text-muted">{t('admin.btcpay_webhook_ok')}</p>}
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<Store />} title={t('admin.billing_offers')} description={t('admin.billing_offers_sub')} />
        <CardBody className="space-y-4">
          {(!sell || hasSubs) && <Switch checked={form.credits_enabled} onChange={set('credits_enabled')} disabled={!canWrite} label={t('admin.offer_credits')} description={t(sell ? 'admin.sell_offer_credits_desc' : 'admin.offer_credits_desc')} />}
          {sell && <>
            <Switch checked={form.seller_shop} onChange={set('seller_shop')} disabled={!canWrite} label={t('admin.sfb_seller_shop')} description={t('admin.sfb_seller_shop_desc')} />
            {form.seller_shop && <Alert tone="info">{t('admin.sfb_seller_shop_note')}</Alert>}
          </>}
          {!sell && <>
          <Switch checked={form.renew_enabled} onChange={set('renew_enabled')} disabled={!canWrite} label={t('admin.offer_renew')} description={t('admin.offer_renew_desc')} />
          <Switch checked={form.shop_enabled} onChange={set('shop_enabled')} disabled={!canWrite} label={t('admin.offer_shop')} description={t('admin.offer_shop_desc')} />
          <Switch checked={form.signup_enabled} onChange={set('signup_enabled')} disabled={!canWrite} label={t('admin.offer_signup')} description={t('admin.offer_signup_desc')} />
          <Field label={t('admin.shop_info')} hint={t('admin.shop_info_hint')}>
            {(id) => <Textarea id={id} rows={4} value={form.shop_info} disabled={!canWrite} onChange={(e) => set('shop_info')(e.target.value)} />}
          </Field>
          <div className="grid gap-3 sm:grid-cols-2">
            <CopyField label={t('admin.shop_url')} value={`${origin}/shop`} mono={false} {...copy} />
            <CopyField label={t('admin.account_url')} value={`${origin}/account`} mono={false} {...copy} />
          </div>
          <p className="text-[13px] text-muted">{t('admin.shop_packages_hint')}</p>
          </>}
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<Landmark />} accent="amber" title={t('admin.manual_title')} description={t('admin.manual_sub')} />
        <CardBody className="space-y-4">
          <Switch checked={form.manual_enabled} onChange={set('manual_enabled')} disabled={!canWrite} label={t('admin.manual_enable')} description={t('admin.manual_enable_desc')} />
          {form.manual_enabled && (
            <Field label={t('admin.manual_info')} hint={t('admin.manual_info_hint')}>
              {(id) => <Textarea id={id} rows={5} value={form.manual_info} disabled={!canWrite} onChange={(e) => set('manual_info')(e.target.value)} placeholder={'IBAN: DE00 0000 0000 0000 0000 00\nPayPal: pay@example.com'} />}
            </Field>
          )}
        </CardBody>
      </Card>
      {!sell && <>
      <Card>
        <CardHeader icon={<BellRing />} accent="violet" title={t('admin.reminder_title')} description={t('admin.reminder_sub')} />
        <CardBody>
          <Field label={t('admin.reminder_days')}>
            {(id) => (
              <Select id={id} value={form.reminder_days} disabled={!canWrite} onChange={(e) => set('reminder_days')(Number(e.target.value))}>
                <option value={0}>{t('admin.health_off')}</option>
                {[1, 2, 3, 5, 7, 14].map((d) => <option key={d} value={d}>{t('admin.reminder_n_days', { n: d })}</option>)}
              </Select>
            )}
          </Field>
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<Radio />} accent="violet" title={t('admin.restream_title')} description={t('admin.restream_sub')} />
        <CardBody className="space-y-4">
          <Switch checked={form.restream_enabled} onChange={set('restream_enabled')} disabled={!canWrite} label={t('admin.restream_enable')} description={t('admin.restream_enable_desc')} />
          <p className="text-[13px] text-muted">{t('admin.restream_packages_hint')}</p>
        </CardBody>
      </Card>
      <CurrenciesCard form={currencies} />
      </>}
      </CardGrid>
      {canWrite && <FormBar autoHide dirty={changes > 0} onDiscard={discard} saving={save.isPending || currencies.saving} disabled={changes === 0}
        saveLabel={changes > 0 ? t(changes === 1 ? 'admin.save_n_changes_one' : 'admin.save_n_changes', { n: changes }) : t('admin.save')} />}
    </form>
    </div>
  );
}

// ---- resellers ---------------------------------------------------------------------------

function OrderReturn({ refId, onDone }: { refId: string; onDone: () => void }) {
  const description = useOrderDescription();
  const { t, lang } = useI18n();
  const order = useOrderByRef(refId);
  const o = order.data;
  if (!o) return null;
  const tone = o.status === 'paid' ? 'success' : o.status === 'pending' ? 'info' : 'danger';
  return (
    <Alert tone={tone} className="mb-4" title={t(o.status === 'pending' && o.invoice_status === 'Processing' ? 'admin.order_processing' : `admin.order_${o.status}`)}>
      <span>{description(o)} · {fmtMoney(o.amount_cents, o.currency, lang)}</span>
      {o.status === 'pending' && o.method === 'manual' && <ManualInfo ref8={o.ref.slice(0, 8)} />}
      {o.status === 'pending' && o.method !== 'manual' && <span className="block text-text-2">{t('admin.order_waiting')}</span>}
      {o.status !== 'pending' && <button type="button" className="mt-1 block text-[13px] font-medium text-primary underline" onClick={onDone}>{t('admin.close')}</button>}
    </Alert>
  );
}

function BuyCredits() {
  const { t, lang } = useI18n();
  const { admin } = useAuth();
  const [params, setParams] = useSearchParams();
  const packs = useCreditPacks();
  const orders = useOrders();
  const buy = useBuyCredits();
  const toast = useToast();
  const columns = useOrderColumns(false, false);
  const ref = params.get('order');
  const d = packs.data;
  const [coupon, setCoupon] = useState('');
  const [quotes, setQuotes] = useState<Record<number, CouponQuote>>({});
  const off = d?.offer;
  const [method, setMethod] = useState<'btcpay' | '11pay' | 'manual'>('btcpay');
  const options = [
    ...(off?.btcpay ? [{ value: 'btcpay' as const, label: t('admin.pay_method_btcpay') }] : []),
    ...(off?.pay11 ? [{ value: '11pay' as const, label: '11Pay' }] : []),
    ...(off?.manual ? [{ value: 'manual' as const, label: t('admin.pay_method_manual') }] : []),
  ];
  const useMethod = options.find((x) => x.value === method)?.value ?? options[0]?.value;
  const applyCoupon = useMutation({
    mutationFn: async () => {
      const out: Record<number, CouponQuote> = {};
      for (const p of d?.packs ?? []) out[p.id] = await api<CouponQuote>('POST', '/api/admin/billing/quote', { code: coupon, pack_id: p.id });
      return out;
    },
    onSuccess: (out) => {
      setQuotes(out);
      if (!Object.values(out).some((q) => q.valid)) toast(t('error.coupon_invalid'), 'error');
    },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const pay = async (p: CreditPack) => {
    try {
      const o = await buy.mutateAsync({ pack_id: p.id, coupon: quotes[p.id]?.valid ? coupon : undefined, method: useMethod });
      const url = webLink(o.checkout_url);
      if (url) window.location.href = url;
      else setParams({ order: o.ref });
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  return (
    <>
      <PageHeader title={t('admin.buy_credits')} description={!d?.can_buy ? undefined : d.seller ? t('admin.buy_credits_from', { name: d.seller.company || d.seller.name }) : t('admin.buy_credits_sub')}
        actions={admin && <Badge tone="info"><Coins className="size-3.5" />{t(admin.credits === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n: admin.credits.toLocaleString(lang) })}</Badge>} />
      {ref && <OrderReturn refId={ref} onDone={() => setParams({})} />}
      {d && !d.can_buy ? (
        <Card><EmptyState icon={<Coins />} title={t('admin.buy_closed')} description={t(d.seller || admin?.parent_id ? 'admin.buy_from_parent' : 'admin.buy_closed_desc')} /></Card>
      ) : (
        <>
        {(off?.coupons_active || (options.length > 1)) && (
          <Card className="mb-4">
            <CardBody className="flex flex-wrap items-end gap-4">
              {options.length > 1 && (
                <Field label={t('admin.pay_method')}>
                  {() => <Segmented value={useMethod} onChange={setMethod} options={options} />}
                </Field>
              )}
              {off?.coupons_active && (
                <Field label={t('admin.coupon_code')}>
                  {(id) => (
                    <div className="flex gap-2">
                      <Input id={id} value={coupon} onChange={(e) => { setCoupon(e.target.value.toUpperCase()); setQuotes({}); }} className="w-44 font-mono uppercase" placeholder="SUMMER25" />
                      <Button disabled={!coupon.trim()} loading={applyCoupon.isPending} onClick={() => applyCoupon.mutate()}>{t('admin.coupon_apply')}</Button>
                    </div>
                  )}
                </Field>
              )}
            </CardBody>
          </Card>
        )}
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {(d?.packs ?? []).map((p) => (
            <Card key={p.id}>
              <CardBody className="space-y-3">
                <div className="text-sm font-medium text-text-2">{p.name}</div>
                <div className="flex items-baseline gap-2"><span className="text-3xl font-semibold tracking-tight text-text">{p.credits.toLocaleString(lang)}</span><span className="text-text-2">{t(p.credits === 1 ? 'admin.credit_word' : 'admin.credits_word')}</span></div>
                <div className="text-sm text-muted">
                  {quotes[p.id]?.valid ? <><s>{fmtMoney(p.price_cents, d!.offer.currency, lang)}</s> <b className="text-success">{fmtMoney(quotes[p.id].total_cents, d!.offer.currency, lang)}</b></> : fmtMoney(p.price_cents, d!.offer.currency, lang)}
                  {' · '}{t('admin.per_credit_value', { v: fmtMoney(Math.round((quotes[p.id]?.valid ? quotes[p.id].total_cents : p.price_cents) / p.credits), d!.offer.currency, lang) })}
                </div>
                <Button variant="primary" className="w-full" loading={buy.isPending && buy.variables?.pack_id === p.id} onClick={() => pay(p)}>
                  {useMethod === 'manual' ? t('admin.pay_manual') : useMethod === '11pay' ? t('admin.pay11_buy') : t('admin.pay_with_btcpay')}
                </Button>
              </CardBody>
            </Card>
          ))}
        </div>
        </>
      )}
      <Card className="mt-5">
        <CardHeader icon={<Receipt />} title={t('admin.my_orders')} />
        <DataTable rows={orders.data} columns={columns} rowKey={(o) => o.id} loading={orders.isLoading} defaultSort={{ key: 'date', dir: 'desc' }}
          empty={<EmptyState icon={<Wallet />} title={t('admin.no_orders')} />} />
      </Card>
    </>
  );
}

/** Payment details of a manual order (from the billing offer). */
function ManualInfo({ ref8 }: { ref8: string }) {
  const { t } = useI18n();
  const packs = useCreditPacks();
  const info = packs.data?.offer.manual_info;
  return (
    <span className="mt-1 block space-y-1 text-text-2">
      <span className="block">{t('admin.manual_pending', { ref: ref8 })}</span>
      {info && <span className="block rounded-md border border-border bg-surface px-3 py-2 font-mono text-xs whitespace-pre-wrap">{info}</span>}
    </span>
  );
}

// ---- coupons --------------------------------------------------------------------------------

/** The currencies a storefront can sell in: a reseller's fixed coupon is in one of them. */
const SELL_CURRENCIES = ['EUR', 'USD', 'GBP', 'CAD', 'AUD', 'CHF', 'TRY'];

/** Coupons of the operator, or (sell) of a reseller account: those work in all of its storefronts. */
export function CouponsTab({ sell = false }: { sell?: boolean }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const coupons = useCoupons(sell);
  const setup = useBillingSetup(true, sell);
  const del = useDeleteCoupon(sell);
  const deleteWith = useDeleteAction();
  const [edit, setEdit] = useState<Coupon | 'new' | null>(null);
  const cur = setup.data?.currency ?? 'EUR';
  const remove = (c: Coupon) => deleteWith({
    title: t('admin.coupon_delete', { code: c.code }),
    action: () => del.mutateAsync(c.id),
  });
  const columns: Column<Coupon>[] = [
    { key: 'code', header: t('admin.coupon_code'), sortValue: (c) => c.code, cell: (c) => <span className="inline-flex items-center gap-2"><code className="font-mono font-medium text-text">{c.code}</code>{!c.enabled && <Badge>{t('admin.disabled_flag')}</Badge>}</span> },
    { key: 'value', header: t('admin.coupon_value'), cell: (c) => c.kind === 'percent' ? `${c.value} %` : fmtMoney(c.value, c.currency || cur, lang) },
    { key: 'scope', header: t('admin.coupon_scope'), hideBelow: 'md', cell: (c) => t(`admin.coupon_scope_${c.scope}`) },
    { key: 'uses', header: t('admin.coupon_uses'), align: 'right', sortValue: (c) => c.used, cell: (c) => <span className="tabular">{c.used}{c.max_uses ? ` / ${c.max_uses}` : ''}</span> },
    { key: 'until', header: t('admin.coupon_until'), hideBelow: 'sm', cell: (c) => c.valid_until ? fmtDate(c.valid_until, lang) : <span className="text-muted">{t('admin.never')}</span> },
    actionsColumn(t('admin.actions'), (c) => canWrite && <Menu label={t('admin.actions')} items={[
        { label: t('admin.edit'), icon: <Pencil />, onSelect: () => setEdit(c) },
        { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => remove(c) },
      ]} />,
    ),
  ];
  return (
    <Card>
      <CardHeader icon={<TicketPercent />} title={t('admin.coupons')} description={t(sell ? 'admin.sfb_coupons_sub' : 'admin.coupons_sub')}
        actions={canWrite && <Button size="sm" variant="primary" icon={<Plus />} onClick={() => setEdit('new')}>{t('admin.coupon_new')}</Button>} />
      <DataTable rows={coupons.data} columns={columns} rowKey={(c) => c.id} loading={coupons.isLoading}
        empty={<EmptyState icon={<TicketPercent />} title={t('admin.coupons_empty')} />} />
      {edit && <CouponDrawer coupon={edit === 'new' ? undefined : edit} currency={cur} sell={sell} onClose={() => setEdit(null)} />}
    </Card>
  );
}

function CouponDrawer({ coupon, currency, sell, onClose }: { coupon?: Coupon; currency: string; sell: boolean; onClose: () => void }) {
  const { t } = useI18n();
  const save = useSaveCoupon(sell);
  // A fixed amount is in one currency. The operator's is the base currency unless another one
  // with a rate is picked; a reseller always names it (its storefronts may sell in several).
  const currencies = useCurrencies(!sell).data;
  const offered = sell ? SELL_CURRENCIES : (currencies?.currencies ?? []).filter((c) => c !== currencies?.base && (currencies?.fx[c] ?? 0) > 0);
  const [f, setF] = useState({
    code: coupon?.code ?? '', kind: coupon?.kind ?? 'percent', value: coupon ? (coupon.kind === 'fixed' ? coupon.value / 100 : coupon.value) : 10,
    scope: coupon?.scope ?? 'all', max_uses: coupon?.max_uses ?? 0, once_per_buyer: coupon?.once_per_buyer ?? true,
    valid_until: coupon?.valid_until ? coupon.valid_until.slice(0, 10) : '', enabled: coupon?.enabled ?? true, note: coupon?.note ?? '',
    currency: coupon?.currency || (sell ? (SELL_CURRENCIES.includes(currency) ? currency : 'EUR') : ''),
  });
  const set = <K extends keyof typeof f>(k: K, v: (typeof f)[K]) => setF((x) => ({ ...x, [k]: v }));
  const submit = () => save.mutateAsync({
    id: coupon?.id, body: {
      code: f.code.trim().toUpperCase(), kind: f.kind as Coupon['kind'], value: f.kind === 'fixed' ? Math.round(Number(f.value) * 100) : Math.round(Number(f.value)),
      scope: f.scope as Coupon['scope'], max_uses: f.max_uses, once_per_buyer: f.once_per_buyer, enabled: f.enabled, note: f.note,
      currency: f.kind === 'fixed' ? f.currency : '',
      valid_until: f.valid_until ? new Date(`${f.valid_until}T23:59:59`).toISOString() : null,
    },
  });
  return (
    <FormModal onClose={onClose} onSubmit={submit} saving={save.isPending} width={480} title={coupon ? coupon.code : t('admin.coupon_new')} description={t(sell ? 'admin.sfb_coupons_sub' : 'admin.coupons_sub')}>
      {save.error && <Alert tone="danger">{(save.error as Error).message}</Alert>}
      <Field label={t('admin.coupon_code')} required hint={t('admin.coupon_code_hint')}>
        {(id) => <Input id={id} value={f.code} onChange={(e) => set('code', e.target.value.toUpperCase())} maxLength={40} className="font-mono uppercase" placeholder="SUMMER25" />}
      </Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('admin.coupon_kind')}>
          {(id) => <Select id={id} value={f.kind} onChange={(e) => set('kind', e.target.value as 'percent' | 'fixed')}>
            <option value="percent">{t('admin.coupon_percent')}</option>
            <option value="fixed">{t('admin.coupon_fixed', { cur: f.currency || currency })}</option>
          </Select>}
        </Field>
        <Field label={t('admin.coupon_value')}>
          {(id) => <NumberInput id={id} min={f.kind === 'percent' ? 1 : 0.01} max={f.kind === 'percent' ? 100 : 100000} step={f.kind === 'percent' ? 1 : 0.01} value={f.value} onChange={(v) => set('value', v)} className="tabular" />}
        </Field>
        <Field label={t('admin.coupon_scope')}>
          {(id) => <Select id={id} value={f.scope} onChange={(e) => set('scope', e.target.value as Coupon['scope'])}>
            {(sell ? ['all', 'shop', 'renew'] as const : ['all', 'credits', 'renew', 'shop'] as const).map((x) => <option key={x} value={x}>{t(`admin.coupon_scope_${x}`)}</option>)}
          </Select>}
        </Field>
        {f.kind === 'fixed' && (sell || offered.length > 0 || !!f.currency) && (
          <Field label={t('admin.currency')} hint={t(sell ? 'admin.sfb_coupon_currency_sell_hint' : 'admin.sfb_coupon_currency_hint')}>
            {(id) => <Select id={id} value={f.currency} onChange={(e) => set('currency', e.target.value)}>
              {!sell && <option value="">{t('admin.sfb_coupon_currency_base', { currency })}</option>}
              {[...new Set([...offered, ...(f.currency ? [f.currency] : [])])].map((c) => <option key={c} value={c}>{c}</option>)}
            </Select>}
          </Field>
        )}
        <Field label={t('admin.coupon_max_uses')} hint={t('admin.zero_unlimited')}>
          {(id) => <NumberInput id={id} min={0} value={f.max_uses} onChange={(v) => set('max_uses', v)} className="tabular" />}
        </Field>
        <Field label={t('admin.coupon_until')} hint={t('admin.coupon_until_hint')}>
          {(id) => <Input id={id} type="date" value={f.valid_until} onChange={(e) => set('valid_until', e.target.value)} />}
        </Field>
      </div>
      <Switch checked={f.once_per_buyer} onChange={(v) => set('once_per_buyer', v)} label={t('admin.coupon_once')} description={t('admin.coupon_once_desc')} />
      <Switch checked={f.enabled} onChange={(v) => set('enabled', v)} label={t('admin.f_enabled')} />
      <Field label={t('admin.f_notes')}>{(id) => <Input id={id} value={f.note} maxLength={200} onChange={(e) => set('note', e.target.value)} />}</Field>
    </FormModal>
  );
}
