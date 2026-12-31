import { useMemo } from 'react';
import { fixed } from '../../lib/format';
import { useQuery } from '@tanstack/react-query';
import { FlaskConical, Receipt } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { fmtMoney } from '../../lib/money';
import { AnalyticsDashboard, useAnalyticsState } from '../../components/analytics/Dashboard';
import { FunnelCard } from '../../components/analytics/Funnel';
import { apiQuery } from '../../components/analytics/model';
import { Alert, Badge, Card, CardBody, CardHeader } from '../../components/ui';
import { sfApi, type ABResult } from './api';
import type { EditorApi } from './shared';

// Statistics of one storefront: its traffic (the same dashboard as the shop's
// statistics, for this storefront's site), the way from visitor to paid order,
// the sales per currency and the hero test (A against B) read in plain words –
// all for the period picked at the top.

const pct = (n: number, of: number) => (of > 0 ? (n / of) * 100 : 0);
const MIN_VIEWS = 200;

/**
 * Reads a hero test: which version gets more clicks on its button, and
 * whether the gap is larger than chance would explain (two-proportion z
 * test, 95 %). Under 200 views per version it says nothing yet.
 */
function reading(a: ABResult | undefined, b: ABResult | undefined): { key: string; vars?: Record<string, string | number>; tone: 'neutral' | 'success' | 'warning' } {
  if (!a || !b) return { key: 'admin.sf_ab_one', tone: 'neutral' };
  if (a.views < MIN_VIEWS || b.views < MIN_VIEWS) return { key: 'admin.sf_ab_early', vars: { n: MIN_VIEWS, a: a.views, b: b.views }, tone: 'neutral' };
  const pa = a.clicks / a.views, pb = b.clicks / b.views;
  const p = (a.clicks + b.clicks) / (a.views + b.views);
  const se = Math.sqrt(p * (1 - p) * (1 / a.views + 1 / b.views));
  const z = se > 0 ? Math.abs(pa - pb) / se : 0;
  const vars = { a: fixed(pa * 100, 1), b: fixed(pb * 100, 1) };
  if (pa === pb || z < 1) return { key: 'admin.sf_ab_same', vars, tone: 'neutral' };
  const win = pb > pa ? 'b' : 'a';
  return z >= 1.96 ? { key: `admin.sf_ab_clear_${win}`, vars, tone: 'success' } : { key: `admin.sf_ab_lean_${win}`, vars, tone: 'warning' };
}

export default function StatsTab({ ed }: { ed: EditorApi }) {
  const { t, lang } = useI18n();
  const [state, setState] = useAnalyticsState(false);
  // the period (and the data-centre switch) of the dashboard; its filters are the traffic's own
  const query = apiQuery({ ...state, site: '', filters: {} });
  const q = useQuery({ queryKey: ['storefront-stats', ed.sf.id, query], queryFn: () => sfApi.stats(ed.sf.id, query), retry: false });
  const d = q.data;
  const tests = useMemo(() => [...new Set((d?.ab ?? []).map((r) => r.test))], [d]);
  const sales = d?.sales ?? [];

  return (
    <div className="space-y-5">
      <AnalyticsDashboard compact endpoint={sfApi.analytics(ed.sf.id)} queryKey={`storefront-analytics-${ed.sf.id}`} state={state} setState={setState}
        money={(c, cur) => fmtMoney(c, cur, lang)}
        conversions={[{ key: 'orders', label: t('ui.an_paid_orders') }, { key: 'revenue', label: t('ui.an_revenue'), money: true }]} />

      <FunnelCard title={t('admin.sf_funnel_title')} description={t('admin.sf_funnel_sub')} steps={d?.funnel} loading={q.isLoading}
        error={q.error ? (q.error as Error).message : undefined}
        label={(k) => t(`admin.sf_funnel_${k}`)} unitLabel={(u) => t(`admin.sf_funnel_unit_${u}`)} hint={t('admin.sf_funnel_hint')} />

      {d && (
        <>
          <Card>
            <CardHeader icon={<Receipt />} title={t('admin.sf_sales_title')} description={t('admin.sf_sales_sub')} />
            {sales.length === 0 ? <CardBody><p className="text-sm text-muted">{t('admin.sf_sales_empty')}</p></CardBody> : (
              <div className="overflow-x-auto">
                <table className="w-full text-sm">
                  <thead className="bg-surface-2 text-left text-xs text-muted"><tr>
                    <th className="px-5 py-2 font-medium">{t('admin.currency')}</th><th className="px-3 py-2 text-right font-medium">{t('admin.sf_orders')}</th>
                    <th className="px-3 py-2 text-right font-medium">{t('admin.nav_customers')}</th><th className="px-5 py-2 text-right font-medium">{t('ui.an_revenue')}</th>
                  </tr></thead>
                  <tbody className="divide-y divide-border">
                    {sales.map((s) => (
                      <tr key={s.currency}><td className="px-5 py-2 font-medium text-text">{s.currency}</td><td className="tabular px-3 py-2 text-right">{s.orders}</td>
                        <td className="tabular px-3 py-2 text-right">{s.customers}</td><td className="tabular px-5 py-2 text-right font-semibold text-text">{fmtMoney(s.cents, s.currency, lang)}</td></tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>

          <Card>
            <CardHeader icon={<FlaskConical />} title={t('admin.sf_ab_title')} description={t('admin.sf_ab_sub')} />
            {tests.length === 0 ? <CardBody><p className="text-sm text-muted">{t('admin.sf_ab_none')}</p></CardBody> : tests.map((test) => {
              const rows = (d.ab ?? []).filter((r) => r.test === test);
              const read = reading(rows.find((r) => r.variant === 'a'), rows.find((r) => r.variant === 'b'));
              return (
                <div key={test} className="border-b border-border last:border-b-0">
                  <div className="flex flex-wrap items-center gap-2 px-5 pt-4">
                    <code className="text-[13px] font-medium text-text">{test}</code>
                    <button type="button" className="text-xs font-medium text-primary underline" onClick={() => ed.jump({ tab: 'pages', section: test })}>{t('admin.sf_ab_open')}</button>
                  </div>
                  <div className="overflow-x-auto">
                    <table className="mt-2 w-full text-sm">
                      <thead className="text-left text-xs text-muted"><tr>
                        <th className="px-5 py-1.5 font-medium">{t('admin.sf_ab_variant')}</th><th className="px-3 py-1.5 text-right font-medium">{t('admin.sf_ab_views')}</th>
                        <th className="px-3 py-1.5 text-right font-medium">{t('admin.sf_ab_clicks')}</th><th className="px-3 py-1.5 text-right font-medium">{t('admin.sf_ab_rate')}</th>
                        <th className="px-5 py-1.5 text-right font-medium">{t('admin.sf_ab_orders')}</th>
                      </tr></thead>
                      <tbody>
                        {rows.map((r) => (
                          <tr key={r.variant} className="border-t border-border">
                            <td className="px-5 py-1.5"><Badge tone={r.variant === 'a' ? 'neutral' : 'info'}>{r.variant.toUpperCase()}</Badge></td>
                            <td className="tabular px-3 py-1.5 text-right">{r.views.toLocaleString(lang)}</td><td className="tabular px-3 py-1.5 text-right">{r.clicks.toLocaleString(lang)}</td>
                            <td className="tabular px-3 py-1.5 text-right">{fixed(pct(r.clicks, r.views), 1)} %</td><td className="tabular px-5 py-1.5 text-right">{r.orders.toLocaleString(lang)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                  <div className="px-5 py-3"><Alert tone={read.tone === 'success' ? 'success' : read.tone === 'warning' ? 'warning' : 'info'}>{t(read.key, read.vars)}</Alert></div>
                </div>
              );
            })}
          </Card>
        </>
      )}
    </div>
  );
}
