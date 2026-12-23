import type { ReactNode } from 'react';
import { Filter } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Alert, Card, CardBody, CardHeader, Skeleton } from '../ui';

/** A step of a funnel; unit says what its count is (visitors, customers, orders). */
export interface FunnelStep { key: string; count: number; unit: string }

/**
 * The way to a sale, step by step. Each bar is the step's share of the first
 * step that counts the same thing; the percentage against the step before is
 * only shown between steps of the same unit (a visitor is not an order).
 */
export function FunnelCard({ title, description, steps, label, unitLabel, hint, loading, error }: {
  title: ReactNode; description?: ReactNode; steps: FunnelStep[] | undefined;
  label: (key: string) => string; unitLabel: (unit: string) => string;
  hint?: ReactNode; loading?: boolean; error?: string;
}) {
  const { t, lang } = useI18n();
  const base: Record<string, number> = {};
  for (const s of steps ?? []) if (!(s.unit in base)) base[s.unit] = s.count;
  return (
    <Card>
      <CardHeader title={title} icon={<Filter />} description={description} />
      <CardBody>
        {error ? <Alert tone="danger">{error}</Alert> : loading || !steps ? <div className="space-y-2">{[0, 1, 2, 3].map((i) => <Skeleton key={i} className="h-8" />)}</div> : (
          <ol className="space-y-2">
            {steps.map((s, i) => {
              const prev = i > 0 && steps[i - 1].unit === s.unit ? steps[i - 1].count : null;
              const ofPrev = prev ? Math.round((s.count / prev) * 1000) / 10 : null;
              const width = base[s.unit] > 0 ? Math.min(100, (s.count / base[s.unit]) * 100) : 0;
              return (
                <li key={s.key} className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1 text-sm sm:grid-cols-[minmax(0,13rem)_minmax(0,1fr)_5rem_9rem]">
                  <span className="min-w-0"><span className="block truncate text-text">{label(s.key)}</span><span className="block truncate text-xs text-text-2">{unitLabel(s.unit)}</span></span>
                  <span className="order-last col-span-2 h-2 overflow-hidden rounded bg-surface-3 sm:order-none sm:col-span-1" aria-hidden><span className="block h-full rounded bg-primary" style={{ width: `${Math.max(width, s.count ? 1 : 0)}%` }} /></span>
                  <span className="tabular text-right font-semibold text-text">{s.count.toLocaleString(lang)}</span>
                  <span className="col-span-2 -mt-1 text-xs text-text-2 sm:col-span-1 sm:mt-0">{ofPrev === null ? '' : t('ui.an_of_prev', { p: ofPrev.toLocaleString(lang) })}</span>
                </li>
              );
            })}
          </ol>
        )}
        {hint && <p className="mt-3 text-xs text-text-2">{hint}</p>}
      </CardBody>
    </Card>
  );
}
