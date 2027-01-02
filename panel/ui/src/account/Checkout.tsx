import { useEffect, useMemo, useState, type FormEvent, type ReactNode } from 'react';
import { track, withVisitTags } from '../lib/track';
import { Link, useNavigate, useSearchParams } from 'react-router';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArrowLeft, ArrowUpRight, BadgePercent, Bitcoin, Check, CircleHelp, Film, Landmark, Lock, MessageCircle, MonitorSmartphone, Moon, ReceiptText, Send, ShieldCheck, Sun, TicketPercent, TrendingUp, Zap,
} from 'lucide-react';
import { api } from '../lib/api';
import { webLink } from '../lib/weblink';
import { useAltcha } from '../components/Altcha';
import { useI18n } from '../lib/i18n';
import { useTheme } from '../lib/theme';
import { fmtMoney } from '../lib/money';
import { BrandMark } from '../components/BrandMark';
import { LanguageMenu } from '../components/LanguageMenu';
import { Alert, Button, Field, Input, Segmented, Select, Skeleton, buttonClass, cn } from '../components/ui';
import { useSession } from './AccountPage';
import { ShopLink, monthsOf, perMonth, planKey, savingPct, shopColors, tgLink, useShop, waLink, type ShopInfo, type ShopOptions, type ShopPlan } from './ShopPage';
import { MonthsPicker, periodName, periodPrice } from './Restream';
import { orderTileBackground, useBrand } from '../lib/brand';
import type { CustomerOrder } from './types';
import { UseRewards, storedRef, forgetRef, useInvite } from './Rewards';

/** The request the checkout prices (POST /api/shop/quote) and orders (POST /api/shop/order). */
interface CheckoutRequest {
  kind: 'line' | 'mag' | 'restream'; package_id: number; months?: number;
  extra_connections?: number; addon_package_id?: number; coupon?: string; use_rewards?: boolean;
  /** The visitor's variants of the storefront's A/B tests. */
  ab?: Record<string, string>;
}

/** The A/B variants the storefront gave this visitor (cookie sf_ab: "test1:a.test2:b"). */
function abVariants(): Record<string, string> | undefined {
  const m = /(?:^|;\s*)sf_ab=([^;]*)/.exec(document.cookie);
  if (!m) return undefined;
  let raw = m[1];
  try { raw = decodeURIComponent(raw); } catch { /* as it is */ }
  const out: Record<string, string> = {};
  for (const part of raw.split(/[.,]/)) {
    const i = part.indexOf(':');
    const test = part.slice(0, i).trim(), variant = part.slice(i + 1).trim();
    if (i > 0 && test && variant) out[test] = variant;
  }
  return Object.keys(out).length ? out : undefined;
}
/** addon: the VOD restream line bought with a live one; line_addon: an add-on of the line (id), renewed or bought. */
export interface PriceItem { type: 'plan' | 'extra' | 'upgrade' | 'period_discount' | 'addon' | 'addon_discount' | 'line_addon' | 'coupon' | 'rewards'; id?: number; name?: string; n?: number; cents: number }
/** An add-on of a line in its renewal: sold = the shop renews it (for cents), picked = it is renewed; ends: when it ends if it is not (none = with this renewal: the line has ended, or unfit: the add-on is not for the package). */
export interface LineAddonPrice { id: number; name: string; sold: boolean; picked: boolean; unfit: boolean; cents: number; ends?: string }
export interface CheckoutPrice { items: PriceItem[]; total_cents: number; currency: string; coupon_valid: boolean; months?: number; days?: number; line_addons?: LineAddonPrice[] }
type Method = '11pay' | 'manual';

const perConn = (p: ShopPlan) => p.price_cents / Math.max(1, p.max_connections);
const isTrial = (p: ShopPlan) => (p.trial_days ?? 0) > 0;

/** The checkout page of a plan: plan (changeable), account, add-ons, payment and the priced order. */
export function CheckoutPage() {
  const { t, lang } = useI18n();
  const nav = useNavigate();
  const [params] = useSearchParams();
  const shop = useShop();
  const session = useSession();
  const s = shop.data;
  const cats = useMemo(() => s?.categories ?? [], [s]);
  const all = useMemo(() => cats.flatMap((c) => c.plans), [cats]);
  // "line:12:3" = package 12 for 3 months; "line:12" (an older link) = its first period
  const asked = params.get('plan') ?? '';
  const plan = all.find((p) => planKey(p) === asked) ?? all.find((p) => `${p.kind}:${p.id}` === asked);
  const cat = plan ? cats.find((c) => c.plans.includes(plan)) : undefined;
  const cur = s?.currency ?? 'EUR';
  const customer = session.data?.type === 'customer' ? session.data.customer : undefined;
  const brand = useBrand();

  const trial = !!plan && isTrial(plan);
  const restream = plan?.kind === 'restream';
  const [chosen, setDevice] = useState<'line' | 'mag'>('line');
  const opt = shop.data?.options;
  // the shop sells one kind of line only, or the package is for one kind only: no choice
  const onlyDevice = plan?.line_kinds ?? (opt?.no_app ? 'mag' : opt?.no_mag ? 'line' : null);
  const device = onlyDevice ?? chosen;
  const [mac, setMac] = useState('');
  const [extra, setExtra] = useState(0);
  const [months, setMonths] = useState(1);
  const [vod, setVod] = useState(0); // VOD add-on package (0 = none)
  const [code, setCode] = useState('');
  const [coupon, setCoupon] = useState('');
  const [couponOpen, setCouponOpen] = useState(false);
  const [useRw, setUseRw] = useState(false);
  const [method, setMethod] = useState<Method | ''>('');
  const ab = useMemo(abVariants, []);
  // 11Pay is preselected, then bank transfer.
  useEffect(() => { setMethod((prev) => {
    if (prev === '11pay' && s?.pay11 || prev === 'manual' && s?.manual) return prev;
    return s?.pay11 ? '11pay' : s?.manual ? 'manual' : '';
  }); }, [s]);
  // Options that do not fit the new plan are dropped when the plan changes.
  useEffect(() => { setExtra((x) => Math.min(x, device !== 'mag' && plan?.extra_conn_cents ? plan.extra_conn_max ?? 0 : 0)); }, [plan, device]);
  useEffect(() => { if (!restream || trial || plan?.restream_kind !== 'live') setVod(0); }, [restream, trial, plan?.restream_kind]);
  useEffect(() => { if (restream) setCoupon(''); }, [restream]);
  // a restream package's periods: the chosen one stays when the new package has it, else its first
  useEffect(() => {
    const list = plan?.periods ?? [];
    if (list.length) setMonths((m) => (list.some((p) => p.months === m) ? m : list[0].months));
  }, [plan]);
  // a plan ordered in the shop the storefront sells through: on to its cart
  useEffect(() => { if (plan?.order_url) window.location.replace(withVisitTags(plan.order_url)); }, [plan?.order_url]);

  // VOD tiers offered with a live restream package (at the add-on discount).
  const vodTiers = useMemo(() => all.filter((p) => p.kind === 'restream' && p.restream_kind === 'vod' && !isTrial(p))
    .sort((a, b) => a.max_connections - b.max_connections), [all]);
  const vodOffered = restream && !trial && plan?.restream_kind === 'live' && vodTiers.length > 0;

  const req: CheckoutRequest | undefined = plan && !plan.order_url ? {
    kind: restream ? 'restream' : device, package_id: plan.id,
    ...(restream && !trial ? { months } : !restream && plan.months ? { months: plan.months } : {}),
    ...(!restream && extra > 0 ? { extra_connections: extra } : {}),
    ...(vodOffered && vod ? { addon_package_id: vod } : {}),
    ...(!restream && coupon ? { coupon } : {}),
    ...(useRw ? { use_rewards: true } : {}),
    ...(ab ? { ab } : {}),
  } : undefined;
  const quote = useQuery({
    queryKey: ['shop-quote', req, customer?.id],
    queryFn: () => api<CheckoutPrice>('POST', '/api/shop/quote', req),
    enabled: !!req, placeholderData: keepPreviousData, retry: false,
  });
  const priced = !!quote.data && !quote.isPlaceholderData; // while another choice is priced, the old price is no longer what will be charged
  const couponBad = !!coupon && priced && !quote.data?.coupon_valid;

  const order = useMutation({
    mutationFn: () => api<CustomerOrder>('POST', '/api/shop/order', { ...req, mac: device === 'mag' && !restream ? mac : undefined, coupon: quote.data?.coupon_valid ? coupon : undefined, method }),
    onSuccess: (o) => { track('checkout', { item: plan?.name }); const url = webLink(o.checkout_url); if (url && o.method !== 'manual') window.location.href = url; else nav(`/shop/order/${o.ref}`); },
  });

  const switchPlan = (p: ShopPlan) => nav(`/shop/checkout?plan=${planKey(p)}`, { replace: true });
  const back = cat ? `/shop/${cat.slug}` : '/shop';

  if (plan?.order_url) return <CheckoutFrame shop={s} back={back}><div className="mx-auto max-w-xl px-4 py-24" aria-busy="true"><Skeleton className="h-40" /></div></CheckoutFrame>;
  if (!s || !plan) {
    return (
      <CheckoutFrame shop={s} back={back}>
        {shop.isLoading && (
          <div className="mx-auto grid max-w-6xl gap-6 px-4 py-6 lg:grid-cols-[1fr_400px]" aria-busy="true">
            <div className="space-y-4"><Skeleton className="h-24" /><Skeleton className="h-64" /><Skeleton className="h-40" /></div>
            <Skeleton className="h-96" />
          </div>
        )}
        {shop.isError && <div className="mx-auto max-w-xl px-4 py-12"><Alert tone="danger">{(shop.error as Error).message}</Alert></div>}
        {s && (
          <div className="mx-auto max-w-xl py-24 text-center">
            <h1 className="text-2xl font-semibold text-text">{t('account.co_not_found')}</h1>
            <ShopLink shop={s} to="plans" className="mt-6 inline-block text-sm font-medium text-primary hover:underline">{t('account.co_back')}</ShopLink>
          </div>
        )}
      </CheckoutFrame>
    );
  }

  // Plans the buyer can switch to without leaving the checkout.
  const siblings = restream
    ? all.filter((p) => p.kind === 'restream' && p.restream_kind === plan.restream_kind).sort((a, b) => Number(isTrial(b)) - Number(isTrial(a)) || a.max_connections - b.max_connections)
    : (cat?.plans ?? [plan]).filter((p) => p.kind === 'line').sort((a, b) => a.max_connections - b.max_connections || (a.duration_days ?? 0) - (b.duration_days ?? 0));
  const macOK = device !== 'mag' || restream || mac.replace(/[^0-9a-f]/gi, '').length === 12;
  const total = quote.data?.total_cents ?? 0;
  // Order box colour: the reseller's brand on its domain, else the shop colour (Payments › Shop).
  const accent = brand?.color || s.color || '';
  const light = /^#[0-9a-fA-F]{6}$/.test(accent) ? `color-mix(in oklab, ${accent} 55%, white)` : '#7dd3fc';
  // Every discount of the order together (period, VOD add-on, coupon).
  const saved = -(quote.data?.items ?? []).filter((i) => i.cents < 0).reduce((a, i) => a + i.cents, 0);
  const free = priced && !quote.isError && total === 0; // a coupon or the balance pays all of it: no payment method needed
  const payLabel = quote.isPlaceholderData ? t('account.co_pay_short')
    : t(free || method === 'manual' ? 'account.co_order_amount' : 'account.co_pay_amount', { amount: fmtMoney(total, cur, lang) });
  const canPay = !!customer && priced && !quote.isError && macOK && (!!method || free);
  const blocker = !customer ? t('account.co_need_account') : !macOK ? t('account.co_need_mac') : !method && !free ? t('account.co_need_method') : '';
  // Ordering by message (WhatsApp, Telegram): next to paying, or the only way this shop takes orders.
  const via = opt?.order_via;
  const viaOnly = via?.mode === 'only';
  const viaText = t('account.sf_order_msg', { plan: plan.name, price: fmtMoney(priced ? total : plan.price_cents, cur, lang) });
  const legal = { terms: s.storefront?.legal.terms_url || opt?.legal.terms_url, privacy: s.storefront?.legal.privacy_url || opt?.legal.privacy_url, imprint: s.storefront?.legal.imprint_url };
  let step = 0;
  const extraOffered = !restream && device !== 'mag' && // a MAG line is one box with one connection
    (plan.extra_conn_cents ?? 0) > 0 && (plan.extra_conn_max ?? 0) > 0;

  return (
    <CheckoutFrame shop={s} back={back}>
      <div className="mx-auto grid max-w-6xl gap-6 px-4 py-6 lg:grid-cols-[1fr_400px] lg:items-start lg:py-8">
        <div className="space-y-8">
          {/* account */}
          <Step n={++step} title={t('account.co_step_account')} sub={t('account.co_account_sub')}>
            <Panel className="p-5">
              {customer
                ? <p className="flex items-center gap-2 text-sm text-text-2"><Check className="size-4 text-success" />{t('account.co_signed_in', { email: customer.email })}</p>
                : <InlineAuth signup={s.signup} />}
            </Panel>
          </Step>

          {/* plan */}
          <Step n={++step} title={t('account.co_step_plan')} sub={t('account.co_step_plan_sub')}>
            <Panel>
              <div className="space-y-4 p-5">
                <Field label={restream ? t('account.co_connections') : t('account.co_package')}>
                  {(id) => (
                    <Select id={id} variant="prominent" value={planKey(plan)} onChange={(e) => { const p = siblings.find((x) => planKey(x) === e.target.value); if (p) switchPlan(p); }}>
                      {siblings.map((p) => <option key={planKey(p)} value={planKey(p)}>{planOption(p, cur, t, lang)}</option>)}
                    </Select>
                  )}
                </Field>
                {!restream && !onlyDevice && (
                  <Field label={t('account.co_device')}>
                    {() => <Segmented value={device} onChange={setDevice} options={[{ value: 'line', label: t('account.co_device_app') }, { value: 'mag', label: t('account.co_device_mag') }]} />}
                  </Field>
                )}
                {!restream && device === 'mag' && (
                  <Field label={t('account.mac')} hint={t('account.co_mac_hint')}>
                    {(id) => <Input id={id} value={mac} onChange={(e) => setMac(e.target.value)} placeholder="00:1A:79:12:34:56" className="max-w-xs font-mono" />}
                  </Field>
                )}
                {restream && !trial && (
                  <Field label={t('account.restream_period')} hint={t('account.restream_period_hint')}>
                    {() => <MonthsPicker monthly={plan.price_cents} periods={plan.periods ?? []} value={months} onChange={setMonths} currency={cur} />}
                  </Field>
                )}
                <PlanBreakdown plan={plan} all={siblings} months={months} currency={cur} />
                {trial && <Alert tone="info">{t('account.co_trial_note', { days: plan.trial_days ?? 0 })}</Alert>}
              </div>
              {!opt?.hide_upsell && <Upsell plan={plan} all={siblings} currency={cur} onSwitch={switchPlan} />}
            </Panel>
          </Step>

          {/* add-ons */}
          {(extraOffered || vodOffered) && (
            <Step n={++step} title={t('account.co_step_addons')} sub={t('account.co_addons_sub')}>
              <div className="space-y-3">
                {extraOffered && (
                  <AddonCard checked={extra > 0} onToggle={() => setExtra(extra > 0 ? 0 : 1)} icon={<MonitorSmartphone />}
                    title={t('account.co_addon_extra')} desc={t('account.co_addon_extra_desc', { n: plan.max_connections })}
                    price={`+${fmtMoney((extra || 1) * (plan.extra_conn_cents ?? 0), cur, lang)}`}>
                    <div className="space-y-3">
                      <Field label={t('account.co_extra_count')}>
                        {(id) => (
                          <Select id={id} variant="prominent" value={extra} onChange={(e) => setExtra(Number(e.target.value))} className="max-w-md">
                            {Array.from({ length: plan.extra_conn_max ?? 0 }, (_, i) => i + 1).map((n) => (
                              <option key={n} value={n}>{t('account.co_extra_option', { n, total: plan.max_connections + n, price: fmtMoney(n * (plan.extra_conn_cents ?? 0), cur, lang) })}</option>
                            ))}
                          </Select>
                        )}
                      </Field>
                      <Breakdown currency={cur} pay={extra * (plan.extra_conn_cents ?? 0)}
                        features={t('account.co_extra_features', { n: extra, total: plan.max_connections + extra })}
                        period={t('account.n_days', { n: plan.duration_days ?? 0 })}
                        note={t('account.co_extra_each', { price: fmtMoney(plan.extra_conn_cents ?? 0, cur, lang) })} />
                    </div>
                  </AddonCard>
                )}
                {vodOffered && (
                  <VodAddon plan={plan} tiers={vodTiers} value={vod} onChange={setVod} months={months} currency={cur} />
                )}
              </div>
            </Step>
          )}

          {/* payment */}
          <Step n={++step} title={t(viaOnly ? 'account.sf_order_via_title' : 'account.co_step_pay')} sub={viaOnly ? undefined : t('account.co_pay_sub')}>
            {viaOnly && via ? (
              <div className="space-y-3">
                <Alert tone="info">{t('account.sf_order_via_only')}</Alert>
                <OrderVia via={via} text={viaText} primary />
              </div>
            ) : (
            <div className="space-y-3">
              {(s.pay11 || s.manual) && (
                <div className="space-y-3" role="radiogroup" aria-label={t('account.co_step_pay')}>
                  {s.pay11 && (
                    <PayCard checked={method === '11pay'} onSelect={() => setMethod('11pay')} title="11Pay" desc={t('account.pay11_desc')}
                      icon={<Bitcoin className="size-7 text-primary" />} />
                  )}
                  {s.manual && (
                    <PayCard checked={method === 'manual'} onSelect={() => setMethod('manual')} title={t('account.pay_method_manual')} desc={t('account.co_pay_manual_desc')}
                      icon={<Landmark className="size-7 text-primary" />} />
                  )}
                </div>
              )}
              {!s.pay11 && !s.manual && !free && <Alert tone="warning">{t('account.co_no_payment')}</Alert>}
              <UseRewards rewards={s.storefront?.reseller ? undefined : session.data?.rewards} currency={s.currency ?? 'EUR'} value={useRw} onChange={setUseRw} />
              {!restream && s.coupons_active && !opt?.hide_coupon && (
                couponOpen || coupon ? (
                  <Panel className="p-4">
                    <Field label={t('account.coupon')} hint={couponBad ? t('account.coupon_bad') : quote.data?.coupon_valid ? t('account.co_coupon_ok') : undefined}>
                      {(id) => (
                        <div className="flex gap-2">
                          <Input id={id} value={code} autoFocus onChange={(e) => { setCode(e.target.value.toUpperCase()); if (coupon) setCoupon(''); }}
                            className="w-48 font-mono uppercase" placeholder={t('account.coupon_ph')} aria-invalid={!!couponBad} />
                          <Button icon={<TicketPercent />} disabled={!code.trim()} onClick={() => setCoupon(code.trim())}>{t('account.coupon_apply')}</Button>
                        </div>
                      )}
                    </Field>
                  </Panel>
                ) : (
                  <button type="button" onClick={() => setCouponOpen(true)} className="flex items-center gap-1.5 text-sm font-medium text-primary hover:underline">
                    <TicketPercent className="size-4" />{t('account.co_have_coupon')}
                  </button>
                )
              )}
            </div>
            )}
          </Step>
        </div>

        {/* order summary */}
        <aside className="lg:sticky lg:top-6">
          <div className="overflow-hidden rounded-2xl border border-border bg-surface shadow-lg">
            <div className="px-6 py-6 text-shop-fg" style={{ background: orderTileBackground(accent) }}>
              <div className="flex items-center gap-2.5 text-xs font-semibold tracking-widest uppercase" style={{ color: light }}>
                <span className="relative flex size-2.5" aria-hidden>
                  <span className="absolute inline-flex size-full rounded-full opacity-75 motion-safe:animate-ping" style={{ background: light }} />
                  <span className="relative inline-flex size-2.5 rounded-full" style={{ background: light }} />
                </span>
                {t('account.co_your_order')}
              </div>
              <h2 className="mt-2 text-xl leading-snug font-bold">{plan.name}</h2>
              <ul className="mt-4 space-y-2 text-sm text-shop-fg/85">
                {planPoints(plan, t, lang).map((x) => <li key={x} className="flex gap-2.5"><Check className="mt-0.5 size-4 shrink-0" style={{ color: light }} />{x}</li>)}
              </ul>
            </div>
            <div className="space-y-4 px-6 py-5">
              {quote.isError && <Alert tone="danger">{(quote.error as Error).message}</Alert>}
              <ul className={cn('space-y-2.5 text-sm', quote.isPlaceholderData && 'opacity-50')} aria-busy={quote.isPlaceholderData}>
                {(quote.data?.items ?? []).map((it, i) => (
                  <li key={i} className="flex items-start justify-between gap-3">
                    <span className={cn(it.cents < 0 ? 'text-success' : 'text-text-2')}>{itemLabel(it, t, lang)}</span>
                    <span className={cn('tabular shrink-0', it.cents < 0 ? 'text-success' : 'text-text')}>{fmtMoney(it.cents, cur, lang)}</span>
                  </li>
                ))}
              </ul>
              {saved > 0 && (
                <div className={cn('flex items-center justify-between gap-3 rounded-lg bg-success-soft px-3 py-2 text-sm font-semibold text-success', quote.isPlaceholderData && 'opacity-50')}>
                  <span className="flex items-center gap-1.5"><BadgePercent className="size-4" />{t('account.co_total_saved')}</span>
                  <span className="tabular">{fmtMoney(saved, cur, lang)}</span>
                </div>
              )}
              <div className="flex items-end justify-between gap-3 border-t border-dashed border-border pt-4">
                <div>
                  <div className="font-semibold text-text">{t('account.co_pay_now')}</div>
                  <div className="text-xs text-muted">
                    {quote.data?.days ? t('account.co_runtime_days', { n: quote.data.days })
                      : quote.data?.months ? t(quote.data.months === 1 ? 'account.co_runtime_month' : 'account.co_runtime_months', { n: quote.data.months }) : ''}
                  </div>
                </div>
                {quote.isPlaceholderData ? <Skeleton className="h-10 w-28" /> : <span className="text-4xl font-bold tracking-tight text-text tabular">{fmtMoney(total, cur, lang)}</span>}
              </div>
              {order.error && <Alert tone="danger">{(order.error as Error).message}</Alert>}
              {viaOnly && via ? <OrderVia via={via} text={viaText} primary /> : <>
                <Button variant="primary" className="h-12 w-full rounded-full text-base" icon={<Lock />} disabled={!canPay} loading={order.isPending} onClick={() => order.mutate()}>
                  {payLabel}
                </Button>
                {blocker && <p className="text-center text-[13px] text-muted">{blocker}</p>}
                {via && (
                  <div className="space-y-2">
                    <p className="text-center text-xs text-muted">{t('account.sf_order_via_or')}</p>
                    <OrderVia via={via} text={viaText} />
                  </div>
                )}
              </>}
              <ul className="space-y-3 border-t border-border pt-4 text-[13px] text-text-2">
                <Trust icon={<ShieldCheck />}>{t('account.co_trust_secure')}</Trust>
                <Trust icon={<Zap />}>{t('account.co_trust_instant')}</Trust>
                <Trust icon={<ReceiptText />}>{t('account.co_trust_once')}</Trust>
              </ul>
            </div>
          </div>
          <p className="mt-3 px-2 text-xs text-muted">{t('account.shop_prices_note')}{opt?.legal.refund ? ` ${opt.legal.refund}` : ''}</p>
          {(legal.terms || legal.privacy) && <p className="mt-1 px-2 text-xs text-muted">{t('account.co_legal_note')} {legal.terms && <a className="underline" href={legal.terms} target="_blank" rel="noreferrer">{t('account.co_terms')}</a>}{legal.terms && legal.privacy ? ' · ' : ''}{legal.privacy && <a className="underline" href={legal.privacy} target="_blank" rel="noreferrer">{t('account.co_privacy')}</a>}</p>}
          {legal.imprint && <p className="mt-1 px-2 text-xs text-muted"><a className="underline" href={legal.imprint} target="_blank" rel="noreferrer">{t('account.sf_imprint')}</a></p>}
        </aside>
      </div>
      <div className="sticky bottom-0 z-20 border-t border-border bg-surface/95 px-4 py-3 shadow-[0_-4px_16px_rgba(0,0,0,0.08)] backdrop-blur lg:hidden">
        <div className="mx-auto flex max-w-6xl items-center gap-3">
          <div className="min-w-0 flex-1">
            <div className="text-xs text-muted">{t('account.co_pay_now')}</div>
            <div className="text-xl font-bold text-text tabular">{quote.isPlaceholderData ? '…' : fmtMoney(total, cur, lang)}
              {saved > 0 && !quote.isPlaceholderData && <span className="ml-2 text-xs font-semibold text-success">−{fmtMoney(saved, cur, lang)}</span>}</div>
            {blocker && !viaOnly && <div className="truncate text-xs text-muted">{blocker}</div>}
          </div>
          {viaOnly && via ? (
            <a href={via.whatsapp ? waLink(via.whatsapp, viaText) : tgLink(via.telegram ?? '')} target="_blank" rel="noreferrer"
              className={buttonClass({ variant: 'primary', className: 'h-11 rounded-full px-5' })}>{via.whatsapp ? <MessageCircle /> : <Send />}{t('account.sf_order_via_short')}</a>
          ) : (
            <Button variant="primary" className="h-11 rounded-full px-5" icon={<Lock />} disabled={!canPay} loading={order.isPending}
              onClick={() => order.mutate()}>{t('account.co_pay_short')}</Button>
          )}
        </div>
      </div>
    </CheckoutFrame>
  );
}

/** A focused frame: brand, "secure checkout", help – no shop navigation that leads away. */
function CheckoutFrame({ shop, back, children }: { shop?: ShopInfo; back: string; children: ReactNode }) {
  const { t } = useI18n();
  const { resolved, setPref } = useTheme();
  const brand = useBrand();
  return (
    <div className="shop-theme min-h-dvh bg-bg" style={shopColors(brand?.color || shop?.color)}>
      <header className="border-b border-border bg-surface">
        <div className="mx-auto flex h-16 max-w-6xl items-center gap-3 px-4">
          <ShopLink shop={shop} to="home" className="min-w-0 shrink-0"><BrandMark fallback={shop?.server_name || 'IPTV'} /></ShopLink>
          <div className="flex-1" />
          <span className="hidden items-center gap-1.5 text-sm font-medium text-text-2 sm:flex"><Lock className="size-4" />{t('account.co_secure')}</span>
          <a href="/shop/faq" className="flex items-center gap-1.5 rounded-md px-2 py-1.5 text-sm font-medium text-text-2 hover:bg-surface-2 hover:text-text">
            <CircleHelp className="size-4" /><span className="hidden sm:inline">{t('account.co_help')}</span>
          </a>
          <LanguageMenu compact />
          <Button variant="ghost" size="icon-sm" aria-label={t('account.theme')} icon={resolved === 'dark' ? <Sun /> : <Moon />}
            onClick={() => setPref(resolved === 'dark' ? 'light' : 'dark')} />
        </div>
      </header>
      <div className="mx-auto max-w-6xl px-4 pt-5">
        <ShopLink shop={shop} to="plans" spa={back} className="inline-flex items-center gap-1.5 text-sm font-medium text-text-2 hover:text-primary"><ArrowLeft className="size-4" />{t('account.co_back')}</ShopLink>
      </div>
      <main>{children}</main>
    </div>
  );
}

/** "Order by WhatsApp / Telegram": opens the chat with the shop, WhatsApp with the plan and its price filled in. */
function OrderVia({ via, text, primary }: { via: NonNullable<ShopOptions['order_via']>; text: string; primary?: boolean }) {
  const { t } = useI18n();
  const cls = buttonClass({ variant: primary ? 'primary' : 'secondary', className: 'h-11 w-full justify-center rounded-full' });
  return (
    <div className="grid gap-2">
      {via.whatsapp && <a href={waLink(via.whatsapp, text)} target="_blank" rel="noreferrer" className={cls}><MessageCircle />{t('account.sf_order_whatsapp')}</a>}
      {via.telegram && <a href={tgLink(via.telegram)} target="_blank" rel="noreferrer" className={cls}><Send />{t('account.sf_order_telegram')}</a>}
    </div>
  );
}

function Step({ n, title, sub, children }: { n: number; title: string; sub?: string; children: ReactNode }) {
  return (
    <section className="space-y-3">
      <div className="flex items-start gap-3">
        <span className="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-full bg-primary text-sm font-bold text-primary-fg">{n}</span>
        <div>
          <h2 className="text-xl font-bold tracking-tight text-text">{title}</h2>
          {sub && <p className="text-sm text-text-2">{sub}</p>}
        </div>
      </div>
      {children}
    </section>
  );
}

const Panel = ({ className, children }: { className?: string; children: ReactNode }) => (
  <div className={cn('rounded-2xl border border-border bg-surface', className)}>{children}</div>
);

function Radio({ checked }: { checked: boolean }) {
  return (
    <span className={cn('mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full border-2', checked ? 'border-primary bg-primary' : 'border-muted bg-surface')}>
      {checked && <Check className="size-3 text-primary-fg" strokeWidth={3} />}
    </span>
  );
}

function AddonCard({ checked, onToggle, icon, title, desc, price, badge, children }: {
  checked: boolean; onToggle: () => void; icon: ReactNode; title: string; desc: string; price: ReactNode; badge?: string; children: ReactNode;
}) {
  return (
    <div className={cn('rounded-2xl border bg-surface transition-colors', checked ? 'border-primary ring-1 ring-primary' : 'border-border hover:border-primary/50')}>
      <button type="button" onClick={onToggle} aria-pressed={checked} className="flex w-full items-start gap-4 p-5 text-left">
        <Radio checked={checked} />
        <span className="min-w-0 flex-1">
          <span className="flex flex-wrap items-center gap-2 font-semibold text-text"><span className="text-primary [&_svg]:size-4">{icon}</span>{title}
            {badge && <span className="rounded-full bg-success px-2 py-0.5 text-xs font-bold text-success-fg">{badge}</span>}</span>
          <span className="mt-1 block text-sm text-text-2">{desc}</span>
        </span>
        <span className="shrink-0 font-bold whitespace-nowrap text-text tabular">{price}</span>
      </button>
      {checked && <div className="border-t border-border px-5 py-4 sm:pl-14">{children}</div>}
    </div>
  );
}

function PayCard({ checked, onSelect, title, desc, icon }: { checked: boolean; onSelect: () => void; title: string; desc: string; icon: ReactNode }) {
  return (
    <button type="button" role="radio" aria-checked={checked} onClick={onSelect}
      className={cn('flex w-full items-center gap-4 rounded-2xl border bg-surface p-5 text-left transition-colors', checked ? 'border-primary ring-1 ring-primary' : 'border-border hover:border-primary/50')}>
      <Radio checked={checked} />
      <span className="min-w-0 flex-1">
        <span className="block font-semibold text-text">{title}</span>
        <span className="mt-0.5 block text-sm text-text-2">{desc}</span>
      </span>
      {icon}
    </button>
  );
}

function Trust({ icon, children }: { icon: ReactNode; children: ReactNode }) {
  return (
    <li className="flex items-center gap-3">
      <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-border bg-primary-soft text-primary [&_svg]:size-4">{icon}</span>
      {children}
    </li>
  );
}

type T = (k: string, v?: Record<string, string | number>) => string;

function planOption(p: ShopPlan, cur: string, t: T, lang: string): string {
  if (p.kind === 'restream') {
    return isTrial(p)
      ? `${t('account.shop_trial_badge', { days: p.trial_days ?? 0, n: p.max_connections })} – ${fmtMoney(p.price_cents, cur, lang)}`
      : `${t('account.shop_n_connections', { n: p.max_connections.toLocaleString(lang) })} – ${fmtMoney(p.price_cents, cur, lang)} / ${t('account.month')} (${fmtMoney(perConn(p), cur, lang)} / ${t('account.shop_per_connection')})`;
  }
  const m = monthsOf(p);
  const name = p.months ? `${p.name} · ${periodName(t, p.months)}` : p.name;
  return `${name} – ${fmtMoney(p.price_cents, cur, lang)}${m > 1 ? ` (${fmtMoney(Math.round(perMonth(p)), cur, lang)} / ${t('account.month')})` : ''}`;
}

function planPoints(p: ShopPlan, t: T, lang: string): string[] {
  const auto = p.kind === 'restream'
    ? [t('account.shop_n_connections', { n: p.max_connections.toLocaleString(lang) }), t(p.restream_kind === 'vod' ? 'account.shop_f_vod_catalog' : 'account.shop_f_direct_feed')]
    : [
      t(p.max_connections > 1 ? 'account.shop_f_screens' : 'account.shop_f_screen', { n: p.max_connections || '∞' }),
      ...(p.channels > 0 ? [t('account.shop_f_channels', { n: p.channels.toLocaleString(lang) })] : []),
      t('account.shop_f_devices'),
    ];
  return [...auto, ...p.features].slice(0, 5);
}

/** A VOD package's price for the period: before and after the live package's discount (as the server prices it). */
function vodQuote(v: ShopPlan, months: number, pct: number) {
  const full = periodPrice(v.price_cents, months, v.periods, v.period_discounts);
  const off = Math.floor((full * pct + 50) / 100);
  return { full, off, pay: full - off };
}

/** The plan in the same form as the add-ons: what it includes, its price and the saving (period discount). */
function PlanBreakdown({ plan, all, months, currency }: { plan: ShopPlan; all: ShopPlan[]; months: number; currency: string }) {
  const { t, lang } = useI18n();
  if (plan.kind === 'restream') {
    const conns = t('account.shop_n_connections', { n: plan.max_connections.toLocaleString(lang) });
    if (isTrial(plan)) return <Breakdown currency={currency} features={conns} pay={plan.price_cents} period={t('account.n_days', { n: plan.trial_days ?? 0 })} />;
    const full = plan.price_cents * months;
    const pay = periodPrice(plan.price_cents, months, plan.periods, plan.period_discounts);
    return <Breakdown currency={currency} pay={pay} full={pay < full ? full : undefined} pct={pay < full ? Math.round((1 - pay / full) * 100) : 0}
      features={`${conns} · ${fmtMoney(perConn(plan), currency, lang)} / ${t('account.shop_per_connection')}`}
      period={months === 1 ? t('account.co_item_month') : t('account.co_item_months', { n: months })} />;
  }
  // Line: against the dearest month of the same screens (as the plan cards show it).
  const pct = savingPct(plan, all);
  const peers = all.filter((x) => x.kind === 'line' && x.max_connections === plan.max_connections && monthsOf(x) >= 1);
  const full = pct > 0 ? Math.round(Math.max(...peers.map(perMonth)) * monthsOf(plan)) : undefined;
  return <Breakdown currency={currency} pay={plan.price_cents} full={full} pct={pct}
    features={planPoints(plan, t, lang).slice(0, 2).join(' · ')} period={t('account.n_days', { n: plan.duration_days ?? 0 })} />;
}

/** What an add-on brings and costs: features, price (with the old price and discount) and the saving. */
function Breakdown({ features, period, pay, full, pct = 0, note, currency }: {
  features: string; period: string; pay: number; full?: number; pct?: number; note?: string; currency: string;
}) {
  const { t, lang } = useI18n();
  const saving = full !== undefined ? full - pay : 0;
  return (
    <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2 rounded-xl border border-border bg-surface-2 px-4 py-3 text-sm">
      <dt className="text-text-2">{t('account.co_bd_features')}</dt>
      <dd className="font-medium text-text">{features}</dd>
      <dt className="text-text-2">{t('account.co_bd_price')}</dt>
      <dd className="flex flex-wrap items-baseline gap-x-2">
        <span className="text-base font-bold text-text tabular">{fmtMoney(pay, currency, lang)}</span>
        {saving > 0 && <s className="text-muted tabular">{fmtMoney(full ?? 0, currency, lang)}</s>}
        {pct > 0 && <span className="rounded-full bg-success px-2 py-0.5 text-xs font-bold text-success-fg">{t('account.co_off', { n: pct })}</span>}
        <span className="text-xs text-muted">· {period}</span>
        {note && <span className="w-full text-xs text-muted">{note}</span>}
      </dd>
      {saving > 0 && <>
        <dt className="font-semibold text-success">{t('account.co_bd_save')}</dt>
        <dd className="font-bold text-success tabular">{fmtMoney(saving, currency, lang)}</dd>
      </>}
    </dl>
  );
}

/** The VOD add-on of a live package: on/off, the connections, the discount and the saving. */
function VodAddon({ plan, tiers, value, onChange, months, currency }: {
  plan: ShopPlan; tiers: ShopPlan[]; value: number; onChange: (id: number) => void; months: number; currency: string;
}) {
  const { t, lang } = useI18n();
  const pct = plan.vod_discount ?? 0;
  const cur = tiers.find((v) => v.id === value) ?? tiers.find((v) => v.max_connections >= plan.max_connections) ?? tiers[0];
  const q = vodQuote(cur, months, pct);
  const period = months === 1 ? t('account.co_item_month') : t('account.co_item_months', { n: months });
  return (
    <AddonCard checked={value > 0} icon={<Film />} onToggle={() => onChange(value ? 0 : cur.id)}
      title={t('account.co_addon_vod_title')} desc={t('account.co_vod_sub')}
      badge={pct > 0 ? t('account.co_off', { n: pct }) : undefined}
      price={<span className="text-right">
        {pct > 0 && <s className="block text-xs font-medium text-muted">{fmtMoney(q.full, currency, lang)}</s>}
        +{fmtMoney(q.pay, currency, lang)}
        <span className="block text-xs font-normal text-muted">{period}</span>
      </span>}>
      <div className="space-y-3">
        <Field label={t('account.co_connections')}>
          {(id) => (
            <Select id={id} variant="prominent" value={cur.id} onChange={(e) => onChange(Number(e.target.value))} className="max-w-md">
              {tiers.map((v) => {
                const x = vodQuote(v, months, pct);
                return <option key={v.id} value={v.id}>{t('account.shop_n_connections', { n: v.max_connections.toLocaleString(lang) })} – {fmtMoney(x.pay, currency, lang)}{pct > 0 ? ` (${t('account.co_instead', { price: fmtMoney(x.full, currency, lang) })})` : ''}</option>;
              })}
            </Select>
          )}
        </Field>
        <Breakdown currency={currency} features={t('account.shop_n_connections', { n: cur.max_connections.toLocaleString(lang) })}
          period={period} pay={q.pay} full={q.full} pct={pct} />
      </div>
    </AddonCard>
  );
}

export function itemLabel(it: PriceItem, t: T, lang: string): string {
  switch (it.type) {
    case 'plan': return it.n ? `${it.name} · ${t(it.n === 1 ? 'account.co_item_month' : 'account.co_item_months', { n: it.n })}` : it.name ?? '';
    case 'extra': return t('account.co_item_extra', { n: it.n ?? 0 });
    case 'upgrade': return t(it.n === 1 ? 'account.co_item_upgrade_one' : 'account.co_item_upgrade', { n: it.n ?? 0 });
    case 'period_discount': return t('account.co_item_period', { n: it.n ?? 0 });
    case 'addon': return `${it.name} · ${t('account.shop_n_connections', { n: (it.n ?? 0).toLocaleString(lang) })}`;
    case 'addon_discount': return t('account.co_item_addon_discount', { n: it.n ?? 0 });
    case 'line_addon': return it.name ?? '';
    case 'coupon': return t('account.co_item_coupon', { code: it.name ?? '' });
    case 'rewards': return t('account.co_item_rewards');
  }
}

/**
 * Upgrade offer: a longer period of the same screens (cheaper per month) or the
 * next restream tier (cheaper per connection) – with the bonus in money.
 */
function Upsell({ plan, all, currency, onSwitch }: { plan: ShopPlan; all: ShopPlan[]; currency: string; onSwitch: (p: ShopPlan) => void }) {
  const { t, lang } = useI18n();
  const money = (c: number) => fmtMoney(c, currency, lang);
  let target: ShopPlan | undefined;
  let pct = 0, title = '', lines: string[] = [];
  if (plan.kind === 'line') {
    target = all.filter((p) => p.max_connections === plan.max_connections && monthsOf(p) > monthsOf(plan) && perMonth(p) < perMonth(plan))
      .sort((a, b) => perMonth(a) - perMonth(b))[0];
    if (target) {
      pct = Math.round((1 - perMonth(target) / perMonth(plan)) * 100) || savingPct(target, all);
      const saved = Math.round(perMonth(plan) * monthsOf(target) - target.price_cents);
      title = target.name;
      lines = [
        t('account.co_up_per_month', { price: money(Math.round(perMonth(target))), old: money(Math.round(perMonth(plan))) }),
        ...(saved > 0 ? [t('account.co_up_saved', { amount: money(saved), n: monthsOf(target) })] : []),
      ];
    }
  } else if (!isTrial(plan)) {
    target = all.filter((p) => !isTrial(p) && p.max_connections > plan.max_connections).sort((a, b) => a.max_connections - b.max_connections)[0];
    if (target && perConn(target) < perConn(plan)) {
      pct = Math.round((1 - perConn(target) / perConn(plan)) * 100);
      title = t('account.shop_n_connections', { n: target.max_connections.toLocaleString(lang) });
      lines = [
        t('account.co_up_per_conn', { price: money(perConn(target)), old: money(perConn(plan)) }),
        t('account.co_up_more_conn', { n: (target.max_connections - plan.max_connections).toLocaleString(lang), price: money(target.price_cents - plan.price_cents) }),
        ...((target.vod_discount ?? 0) > (plan.vod_discount ?? 0) ? [t('account.co_up_vod', { n: target.vod_discount ?? 0 })] : []),
      ];
    } else target = undefined;
  }
  if (!target) return null;
  const to = target;
  return (
    <div className="m-5 mt-0 rounded-xl border-2 border-dashed border-success/60 bg-success-soft/50 p-4">
      <div className="flex flex-wrap items-start gap-3">
        <span className="flex size-10 shrink-0 items-center justify-center rounded-full bg-success text-success-fg"><TrendingUp className="size-5" /></span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs font-bold tracking-wide text-success uppercase">{t('account.co_up_label')}</span>
            {pct > 0 && <span className="rounded-full bg-success px-2 py-0.5 text-xs font-bold text-success-fg">{t('account.co_save_pct', { n: pct })}</span>}
          </div>
          <div className="mt-1 font-semibold text-text">{title}</div>
          <ul className="mt-1 space-y-0.5 text-sm text-text-2">
            {lines.map((l) => <li key={l} className="flex gap-1.5"><Check className="mt-0.5 size-3.5 shrink-0 text-success" />{l}</li>)}
          </ul>
        </div>
        <Button variant="secondary" icon={<ArrowUpRight />} onClick={() => onSwitch(to)}>{t('account.co_upgrade')}</Button>
      </div>
    </div>
  );
}

/** Sign in or create the account without leaving the checkout. */
function InlineAuth({ signup }: { signup: boolean }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const [mode, setMode] = useState<'register' | 'login'>(signup ? 'register' : 'login');
  const [f, setF] = useState({ name: '', email: '', password: '' });
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF((x) => ({ ...x, [k]: e.target.value }));
  const captcha = useAltcha();
  const auth = useMutation({
    mutationFn: () => mode === 'login' ? api('POST', '/api/account/login', { email: f.email, password: f.password }, { altcha: captcha.value }) : api('POST', '/api/account/register', { ...f, ref: storedRef() || undefined }, { altcha: captcha.value }),
    onSettled: captcha.reset,
    onSuccess: () => qc.resetQueries({ queryKey: ['account-session'] }),
  });
  const submit = (e: FormEvent) => { e.preventDefault(); auth.mutate(); };
  return (
    <form className="space-y-4" onSubmit={submit}>
      {signup && <Segmented value={mode} onChange={(m) => { setMode(m); auth.reset(); }} options={[{ value: 'register', label: t('account.co_new_customer') }, { value: 'login', label: t('account.co_have_account') }]} />}
      {auth.error && <Alert tone="danger">{(auth.error as Error).message}</Alert>}
      {mode === 'register' && <InviteNote />}
      <div className="grid gap-4 sm:grid-cols-2">
        {mode === 'register' && <Field label={t('account.name')}>{(id) => <Input id={id} value={f.name} autoComplete="name" onChange={set('name')} />}</Field>}
        <Field label={t('account.email_label')} required>{(id) => <Input id={id} type="email" value={f.email} autoComplete="email" onChange={set('email')} required />}</Field>
        <Field label={t('account.password')} required hint={mode === 'register' ? t('account.password_rule') : undefined}>
          {(id) => <Input id={id} type="password" value={f.password} autoComplete={mode === 'register' ? 'new-password' : 'current-password'} onChange={set('password')} required minLength={mode === 'register' ? 8 : undefined} />}
        </Field>
      </div>
      <div className="max-w-sm">{captcha.widget}</div>
      <div className="flex flex-wrap items-center gap-3">
        <Button type="submit" variant="primary" loading={auth.isPending} disabled={!captcha.ready}>{t(mode === 'register' ? 'account.co_register_continue' : 'account.co_login_continue')}</Button>
        {mode === 'login' && <Link to="/account/forgot" className="text-[13px] text-text-2 hover:text-primary hover:underline">{t('account.forgot')}</Link>}
      </div>
    </form>
  );
}

/** "Invited by X – you get Y with your first order" on a sign-up form. */
export function InviteNote() {
  const { t, lang } = useI18n();
  const code = storedRef();
  const inv = useInvite(code);
  if (!code || !inv.data) return null;
  if (!inv.data.valid) { forgetRef(); return null; }
  return <Alert tone="success">{t('account.rw_invited_by', { name: inv.data.name ?? '', amount: fmtMoney(inv.data.referred_cents ?? 0, inv.data.currency ?? 'EUR', lang) })}</Alert>;
}
