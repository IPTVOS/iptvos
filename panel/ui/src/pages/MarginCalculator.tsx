import { useEffect, useMemo, useState } from 'react';
import { fixed } from '../lib/format';
import { useQuery } from '@tanstack/react-query';
import { Calculator } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtMoney, parseMoney, centsInput } from '../lib/money';
import { useCreditPacks } from '../lib/queries';
import { Alert, Card, CardBody, CardHeader, Field, Input, Skeleton } from '../components/ui';

interface SellerMargin {
  cost_per_credit_cents: number | null; bought_credits_90d: number; sold_30d: number; revenue_30d: number; used_30d: number; currency: string;
}

/**
 * Margin calculator of a seller: what a credit cost it (its purchases of the
 * last 90 days, or entered by hand), what it sells it for (slider, its packs)
 * and the profit of a month at a volume (slider).
 */
export function MarginCalculator() {
  const { t, lang } = useI18n();
  const margin = useQuery({ queryKey: ['sell-margin'], queryFn: () => api<SellerMargin>('GET', '/api/admin/billing/sell/margin') });
  const packs = useCreditPacks(true);
  const m = margin.data;
  const currency = m?.currency || packs.data?.offer.currency || 'EUR';
  const money = (c: number) => fmtMoney(Math.round(c), currency, lang);
  const ownPacks = useMemo(() => (packs.data?.packs ?? []).filter((p) => p.enabled), [packs.data]);
  const avgPrice = ownPacks.length ? ownPacks.reduce((s, p) => s + p.price_cents / p.credits, 0) / ownPacks.length : 0;

  const [cost, setCost] = useState('');
  const [price, setPrice] = useState(0);
  const [volume, setVolume] = useState(100);
  useEffect(() => {
    if (m) {
      setCost(m.cost_per_credit_cents != null ? centsInput(Math.round(m.cost_per_credit_cents)) : '');
      if (m.sold_30d > 0) setVolume(m.sold_30d);
    }
  }, [m]);
  const costCents = parseMoney(cost);
  const known = !Number.isNaN(costCents) && costCents > 0;
  // Start at the average price of the own packs once both are loaded (until moved).
  const [moved, setMoved] = useState(false);
  useEffect(() => {
    if (!moved && m && packs.data) setPrice(Math.round(avgPrice || (m.cost_per_credit_cents ? m.cost_per_credit_cents * 2 : 200)));
  }, [moved, m, packs.data, avgPrice]);
  const maxPrice = Math.max(Math.round((known ? costCents : avgPrice || 100) * 5), Math.round(avgPrice * 2), 100);
  const maxVolume = Math.max(1000, (m?.sold_30d ?? 0) * 3);
  const unit = known ? price - costCents : null;
  const pct = unit != null && price > 0 ? (unit / price) * 100 : null;

  return (
    <Card>
      <CardHeader icon={<Calculator />} accent="teal" title={t('admin.margin_title')} description={t('admin.margin_sub')} />
      {margin.isError ? <CardBody><Alert tone="danger">{(margin.error as Error).message}</Alert></CardBody> : margin.isLoading ? <CardBody><Skeleton className="h-64" /></CardBody> : (
      <CardBody className="space-y-5">
        <div className="grid gap-4 sm:grid-cols-3">
          <Field label={t('admin.margin_cost')} hint={m?.cost_per_credit_cents != null ? t('admin.margin_cost_from', { n: m.bought_credits_90d }) : t('admin.margin_cost_manual')}>
            {(id) => (
              <div className="flex items-center gap-2">
                <Input id={id} inputMode="decimal" value={cost} onChange={(e) => setCost(e.target.value)} placeholder="1.00" className="tabular w-28!" />
                <span className="text-[13px] text-muted">{currency}</span>
              </div>
            )}
          </Field>
          <div>
            <div className="text-[13px] font-medium text-text">{t('admin.margin_sold_30d')}</div>
            <div className="tabular mt-1 text-xl font-semibold text-text">{(m?.sold_30d ?? 0).toLocaleString(lang)}</div>
            <div className="text-xs text-muted">{t('admin.margin_revenue', { v: money(m?.revenue_30d ?? 0) })}</div>
          </div>
          <div>
            <div className="text-[13px] font-medium text-text">{t('admin.margin_used_30d')}</div>
            <div className="tabular mt-1 text-xl font-semibold text-text">{(m?.used_30d ?? 0).toLocaleString(lang)}</div>
            <div className="text-xs text-muted">{t('admin.margin_used_hint')}</div>
          </div>
        </div>

        <div className="grid gap-5 lg:grid-cols-2">
          <label className="block">
            <span className="flex justify-between text-[13px] font-medium text-text">
              <span>{t('admin.margin_price')}</span><span className="tabular">{money(price)}</span>
            </span>
            <input type="range" min={1} max={maxPrice} value={Math.min(price, maxPrice)} onChange={(e) => { setMoved(true); setPrice(Number(e.target.value)); }}
              className="mt-2 w-full accent-[var(--primary)]" aria-label={t('admin.margin_price')} />
            {avgPrice > 0 && <span className="text-xs text-muted">{t('admin.margin_price_packs', { v: money(avgPrice) })}</span>}
          </label>
          <label className="block">
            <span className="flex justify-between text-[13px] font-medium text-text">
              <span>{t('admin.margin_volume')}</span><span className="tabular">{volume.toLocaleString(lang)}</span>
            </span>
            <input type="range" min={0} max={maxVolume} step={Math.max(1, Math.round(maxVolume / 200))} value={volume}
              onChange={(e) => setVolume(Number(e.target.value))} className="mt-2 w-full accent-[var(--primary)]" aria-label={t('admin.margin_volume')} />
          </label>
        </div>

        <dl className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          {[
            [t('admin.margin_per_credit'), unit != null ? money(unit) : '–', unit],
            [t('admin.margin_percent'), pct != null ? `${fixed(pct, 1)} %` : '–', unit],
            [t('admin.margin_month_revenue'), money(price * volume), null],
            [t('admin.margin_month_profit'), unit != null ? money(unit * volume) : '–', unit],
          ].map(([label, value, sign]) => (
            <div key={label as string} className="rounded-md border border-border bg-surface-2 p-3">
              <dt className="text-xs text-muted">{label}</dt>
              <dd className={`tabular mt-1 text-lg font-semibold ${sign == null ? 'text-text' : (sign as number) >= 0 ? 'text-success' : 'text-danger'}`}>{value}</dd>
            </div>
          ))}
        </dl>
        {!known && <p className="text-[13px] text-warning">{t('admin.margin_need_cost')}</p>}

        {ownPacks.length > 0 && known && (
          <div className="relative overflow-x-auto">
            <table className="w-full text-[13px]">
              <thead className="text-left text-xs text-muted">
                <tr><th className="py-1 font-medium">{t('admin.col_name')}</th><th className="py-1 text-right font-medium">{t('admin.per_credit')}</th>
                  <th className="py-1 text-right font-medium">{t('admin.margin_per_credit')}</th><th className="py-1 text-right font-medium">{t('admin.margin_percent')}</th>
                  <th className="py-1 text-right font-medium">{t('admin.margin_per_pack')}</th></tr>
              </thead>
              <tbody className="divide-y divide-border">
                {ownPacks.map((p) => {
                  const per = p.price_cents / p.credits;
                  const u = per - costCents;
                  return (
                    <tr key={p.id}>
                      <td className="py-1.5 text-text">{p.name} <span className="text-muted">· {p.credits}</span></td>
                      <td className="tabular py-1.5 text-right">{money(per)}</td>
                      <td className={`tabular py-1.5 text-right ${u >= 0 ? 'text-success' : 'text-danger'}`}>{money(u)}</td>
                      <td className="tabular py-1.5 text-right">{per > 0 ? `${fixed((u / per) * 100, 1)} %` : '–'}</td>
                      <td className={`tabular py-1.5 text-right font-medium ${u >= 0 ? 'text-success' : 'text-danger'}`}>{money(u * p.credits)}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </CardBody>
      )}
    </Card>
  );
}
