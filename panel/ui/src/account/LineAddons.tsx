import { useState } from 'react';
import { useSearchParams } from 'react-router';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Puzzle, ShoppingCart } from 'lucide-react';
import { api } from '../lib/api';
import { webLink } from '../lib/weblink';
import { useI18n } from '../lib/i18n';
import { fmtDate } from '../lib/format';
import { fmtMoney } from '../lib/money';
import { Alert, Button, Card, CardBody, CardHeader, Checkbox, Field, Skeleton } from '../components/ui';
import { PayOptions, type PayChoice } from './PayOptions';
import { UseRewards } from './Rewards';
import type { CheckoutPrice, LineAddonPrice } from './Checkout';
import type { CustomerOrder, LineDetail, Offer, Rewards } from './types';

// Add-ons of a line (extra channel packages on top of its package). They are
// "line add-ons" in the API, apart from the VOD add-on of a restream checkout.

interface LineAddonHas { id: number; name: string; until: string; with_line: boolean }
interface LineAddonOffer { id: number; name: string; month_cents: number; days: number; cents: number }
/** What a line has (each included until a day) and what its shop sells for it, priced to the line's end. */
interface LineAddonsView { currency: string; until: string | null; has: LineAddonHas[] | null; offers: LineAddonOffer[] | null }

/** The add-ons a line has and those it can buy: nothing when there are neither. */
export function LineAddonsCard({ base, line, offer, rewards, viewOnly }: { base: string; line: LineDetail; offer: Offer; rewards?: Rewards; viewOnly: boolean }) {
  const { t, lang } = useI18n();
  const methods = line.pay ?? { pay11: offer.pay11, manual: offer.manual, coupons: false, rewards: true };
  const [, setParams] = useSearchParams();
  const q = useQuery({ queryKey: ['account-line-addons', base], queryFn: () => api<LineAddonsView>('GET', `${base}/line-addons`) });
  const [picked, setPicked] = useState<number[]>([]);
  const [pay, setPay] = useState<PayChoice>({ method: methods.pay11 ? '11pay' : 'manual', coupon: '' });
  const [useRw, setUseRw] = useState(false);
  const has = q.data?.has ?? [];
  const offers = q.data?.offers ?? [];
  const ids = offers.filter((o) => picked.includes(o.id)).map((o) => o.id);
  const body = { line_addon_ids: ids, use_rewards: useRw || undefined };
  // the server prices the order as it will charge it (the reward balance too)
  const quote = useQuery({
    queryKey: ['account-line-addons-quote', base, ids, useRw], queryFn: () => api<CheckoutPrice>('POST', `${base}/line-addons?quote=1`, body),
    enabled: ids.length > 0 && !viewOnly, retry: false, gcTime: 0,
  });
  const price = ids.length === 0 || quote.isFetching ? undefined : quote.data;
  const order = useMutation({
    mutationFn: () => api<CustomerOrder>('POST', `${base}/line-addons`, { ...body, method: pay.method }),
    onSuccess: (o) => { setPicked([]); const url = webLink(o.checkout_url); if (url) window.location.href = url; else setParams({ order: o.ref }); },
  });
  if (q.isLoading) return <Skeleton className="h-32" />;
  if (has.length === 0 && offers.length === 0) return null;
  const currency = q.data?.currency || line.currency;
  const until = q.data?.until ? fmtDate(q.data.until, lang) : '';
  return (
    <Card>
      <CardHeader icon={<Puzzle />} title={t('account.la_title')} description={t('account.la_sub')} />
      <CardBody className="space-y-4">
        {has.length > 0 && (
          <ul className="divide-y divide-border rounded-md border border-border">
            {has.map((a) => (
              <li key={a.id} className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 px-3.5 py-3">
                <span className="font-medium text-text">{a.name}</span>
                <span className="text-sm text-text-2">{t('account.la_included_until', { date: fmtDate(a.until, lang) })}</span>
                {!a.with_line && <span className="w-full text-xs text-muted">{t('account.la_not_renewed')}</span>}
              </li>
            ))}
          </ul>
        )}
        {offers.length > 0 && <>
          {order.error && <Alert tone="danger">{(order.error as Error).message}</Alert>}
          <Field label={t('account.la_add')} hint={t('account.la_add_hint', { date: until })}>
            {() => (
              <div className="space-y-2">
                {offers.map((o) => (
                  <div key={o.id} className="flex items-start justify-between gap-4 rounded-md border border-border px-3.5 py-3">
                    <Checkbox checked={picked.includes(o.id)} disabled={viewOnly} label={<span className="font-medium">{o.name}</span>}
                      description={t('account.la_per_month', { price: fmtMoney(o.month_cents, currency, lang) })}
                      onChange={(v) => setPicked(v ? [...picked, o.id] : picked.filter((x) => x !== o.id))} />
                    <span className="tabular shrink-0 text-right text-sm font-semibold text-text">{t('account.la_price_until', { price: fmtMoney(o.cents, currency, lang), date: until })}</span>
                  </div>
                ))}
              </div>
            )}
          </Field>
          {ids.length > 0 && <>
            <UseRewards rewards={methods.rewards ? rewards : undefined} currency={currency} value={useRw} onChange={setUseRw} />
            <PayOptions pay11={methods.pay11} manual={methods.manual} coupons={false} scope="renew" packageId={0} currency={currency} value={pay} onChange={setPay} />
            {quote.error && <Alert tone="danger">{quote.error.message}</Alert>}
            {quote.isFetching && !quote.data && <Skeleton className="h-16" />}
            {price && (
              <dl className="space-y-2 rounded-md border border-border bg-surface-2 p-4 text-sm">
                {price.items.length > 1 && price.items.map((it, i) => (
                  <div key={i} className="flex justify-between gap-4"><dt className="text-text-2">{it.type === 'rewards' ? t('account.co_item_rewards') : it.name}</dt><dd className="tabular-nums">{fmtMoney(it.cents, currency, lang)}</dd></div>
                ))}
                <div className="flex justify-between gap-4 font-medium text-text"><dt>{t('account.co_total')}</dt><dd className="tabular-nums">{fmtMoney(price.total_cents, currency, lang)}</dd></div>
              </dl>
            )}
            <Button variant="primary" icon={<ShoppingCart />} loading={order.isPending} disabled={!price} onClick={() => order.mutate()}>
              {price ? t(pay.method === 'manual' ? 'account.order_manual_amount' : 'account.pay_amount', { amount: fmtMoney(price.total_cents, currency, lang) })
                : t(pay.method === 'manual' ? 'account.pay_manual' : 'account.pay11_buy')}
            </Button>
            {pay.method !== 'manual' && <p className="text-xs text-muted">{t('account.pay11_desc')}</p>}
          </>}
        </>}
      </CardBody>
    </Card>
  );
}

/**
 * The line's add-ons in its renewal: those the shop renews are ticked, each with its price for the term;
 * one that is unticked, or that the shop does not renew, ends – the row says when.
 */
export function RenewLineAddons({ rows, currency, disabled, onToggle }: { rows: LineAddonPrice[]; currency: string; disabled: boolean; onToggle: (id: number, on: boolean) => void }) {
  const { t, lang } = useI18n();
  if (rows.length === 0) return null;
  const ends = (r: LineAddonPrice) => (r.ends ? t('account.la_renew_ends', { date: fmtDate(r.ends, lang) }) : t('account.la_renew_ends_now'));
  const sold = rows.filter((r) => r.sold);
  return (
    <Field label={t('account.la_renew_label')} hint={sold.length > 0 ? t('account.la_renew_hint') : undefined}>
      {() => (
        <div className="space-y-2">
          {sold.map((r) => (
            <div key={r.id} className="flex items-start justify-between gap-4 rounded-md border border-border px-3.5 py-3">
              <Checkbox checked={r.picked} disabled={disabled} label={<span className="font-medium">{r.name}</span>} description={r.picked ? undefined : ends(r)} onChange={(v) => onToggle(r.id, v)} />
              <span className="tabular shrink-0 text-sm font-semibold text-text">{fmtMoney(r.cents, currency, lang)}</span>
            </div>
          ))}
          {rows.filter((r) => !r.sold).map((r) => (
            <p key={r.id} className="text-[13px] text-text-2">{r.ends ? t('account.la_renew_unsold', { name: r.name, date: fmtDate(r.ends, lang) }) : `${r.name}: ${t('account.la_renew_ends_now')}`}</p>
          ))}
        </div>
      )}
    </Field>
  );
}
