import { BarChart3 } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { fmtMoney } from '../lib/money';
import { AnalyticsDashboard, useAnalyticsState } from '../components/analytics/Dashboard';
import { PageHeader } from '../components/ui';

/** /shop-stats – the visitors of the shop and of every storefront, and what they bought there. */
export function ShopStatsPage() {
  const { t, lang } = useI18n();
  const [state, setState] = useAnalyticsState(true);
  return (
    <>
      <PageHeader title={t('ui.an_title')} description={t('ui.an_text')} icon={<BarChart3 />} />
      <AnalyticsDashboard endpoint="/api/admin/shop/analytics" queryKey="shop-analytics" state={state} setState={setState}
        money={(c, cur) => fmtMoney(c, cur, lang)}
        conversions={[{ key: 'orders', label: t('ui.an_paid_orders') }, { key: 'revenue', label: t('ui.an_revenue'), money: true }]} />
    </>
  );
}
