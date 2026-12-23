import { Server } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { WhitelistEditor } from '../components/WhitelistEditor';
import { fmtMoney } from '../lib/money';
import { Card, CardBody, CardHeader, cn } from '../components/ui';
import type { ShopPackage } from './types';

/** A period a package is sold for in the storefront: its months, about how many days, its price. */
export interface Period { months: number; days: number; price_cents: number; full_cents?: number; discount?: number }

/** Restream offer of the shop: packages (price per month, each with its periods). */
export interface RestreamOffer { packages: ShopPackage[]; max_months: number }

/** The discount of a period: the highest tier at or below it (same rule as the server). */
export function restreamDiscount(tiers: Record<string, number> | undefined, months: number): number {
  let best = 0, at = 0;
  for (const [k, v] of Object.entries(tiers ?? {})) {
    const m = Number(k);
    if (m <= months && m >= at) { best = v; at = m; }
  }
  return best;
}

export function restreamPrice(monthly: number, months: number, tiers: Record<string, number> | undefined): number {
  const full = monthly * months;
  return full - Math.floor((full * restreamDiscount(tiers, months) + 50) / 100);
}

/** What a period costs: its price in the storefront, else the monthly price less the tier's discount. */
export function periodPrice(monthly: number, months: number, periods?: Period[] | null, tiers?: Record<string, number>): number {
  const p = periods?.find((x) => x.months === months);
  return p ? p.price_cents : restreamPrice(monthly, months, tiers);
}

/** The saving of a period against paying month by month (percent, 0 = none). */
export const periodSaving = (monthly: number, p: Period) => {
  const full = monthly * p.months;
  return full > p.price_cents ? Math.round((1 - p.price_cents / full) * 100) : 0;
};

/** A period's name: "1 month", "6 months", "2 years". */
export function periodName(t: (k: string, v?: Record<string, string | number>) => string, months: number): string {
  if (months === 24) return t('account.n_years', { n: 2 });
  return months === 1 ? t('account.one_month') : t('account.n_months', { n: months });
}

/** The periods a restream package is paid for ahead here: each option with its total and saving. */
export function MonthsPicker({ monthly, periods, value, onChange, currency }: {
  monthly: number; periods: Period[]; value: number; onChange: (m: number) => void; currency: string;
}) {
  const { t, lang } = useI18n();
  return (
    <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
      {periods.map((p) => {
        const d = periodSaving(monthly, p);
        return (
          <button key={p.months} type="button" onClick={() => onChange(p.months)} aria-pressed={value === p.months}
            className={cn('rounded-md border px-3 py-2.5 text-left transition-colors', value === p.months ? 'border-primary bg-primary-soft' : 'border-border hover:bg-surface-3')}>
            <div className="flex items-baseline justify-between gap-2">
              <span className="font-medium text-text">{periodName(t, p.months)}</span>
              {d > 0 && <span className="rounded bg-success-soft px-1.5 text-xs font-medium text-success">−{d} %</span>}
            </div>
            <div className="tabular text-sm text-text-2">{fmtMoney(p.price_cents, currency, lang)}</div>
          </button>
        );
      })}
    </div>
  );
}

/** A restream line's server IPs: it plays only from there (empty = from anywhere). */
export function RestreamIPs({ base }: { base: string; ips?: string[] }) {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader icon={<Server />} title={t('account.restream_ips_title')} description={t('account.restream_ips_sub')} />
      <CardBody>
        <WhitelistEditor getPath={`${base}/whitelist`} putPath={`${base}/ips`} />
      </CardBody>
    </Card>
  );
}
