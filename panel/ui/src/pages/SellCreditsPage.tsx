import { Navigate, useSearchParams } from 'react-router';
import { Coins, Store, TicketPercent } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { useBillingSetup } from '../lib/queries';
import { Alert, Badge, PageHeader, Tabs } from '../components/ui';
import { CouponsTab, PacksTab, SetupTab } from './BillingPage';
import { MarginCalculator } from './MarginCalculator';

type Tab = 'packs' | 'coupons' | 'setup';

/**
 * What a reseller account sells itself. Every reseller: its payment setup
 * (BTCPay store, manual payments) for the lines its storefronts sell and its
 * coupons; the orders are a menu entry of their own (OrdersPage, #179). An account with a tier below it also sells credits
 * to those accounts: credit packs and the margin calculator.
 */
export function SellCreditsPage() {
  const { t } = useI18n();
  const { admin, hasSubs } = useAuth();
  const [params, setParams] = useSearchParams();
  const asked = params.get('tab');
  const tab: Tab = asked === 'coupons' || asked === 'setup' || (asked === 'packs' && hasSubs) ? asked : hasSubs ? 'packs' : 'setup';
  const setup = useBillingSetup(true, true);
  const s = setup.data;
  const payment = !!s && ((s.has_api_key && !!s.server_url && !!s.store_id) || s.pay11 || s.manual_enabled);
  const ready = payment && (!!s?.seller_shop || (hasSubs && !!s?.credits_enabled));
  // the orders have their own page now (old links, mails: ?tab=orders)
  if (asked === 'orders') return <Navigate to="/orders" replace />;
  return (
    <>
      <PageHeader title={t(hasSubs ? 'admin.sell_credits' : 'admin.sfb_sell_title')} description={t(hasSubs ? 'admin.sell_credits_sub' : 'admin.sfb_sell_sub')}
        actions={admin && <Badge tone="info"><Coins className="size-3.5" />{t(admin.credits === 1 ? (hasSubs ? 'admin.sell_balance_one' : 'admin.n_credits_one') : (hasSubs ? 'admin.sell_balance' : 'admin.n_credits'), { n: admin.credits })}</Badge>} />
      {s && !ready && tab !== 'setup' && (
        <Alert tone="warning" title={t(hasSubs ? 'admin.sell_not_ready' : 'admin.sfb_sell_not_ready')} className="mb-4">
          {t(hasSubs ? 'admin.sell_not_ready_desc' : 'admin.sfb_sell_not_ready_desc')} <button className="font-medium text-primary underline" onClick={() => setParams({ tab: 'setup' })}>{t('admin.billing_setup')}</button>
        </Alert>
      )}
      <Tabs<Tab> value={tab} onChange={(v) => setParams({ tab: v })} className="mb-4" items={[
        ...(hasSubs ? [{ value: 'packs' as const, label: t('admin.credit_packs'), icon: <Coins /> }] : []),
        { value: 'coupons', label: t('admin.coupons'), icon: <TicketPercent /> },
        { value: 'setup', label: t('admin.billing_setup'), icon: <Store />, alert: s ? !ready : false },
      ]} />
      {tab === 'packs' && hasSubs && <div className="space-y-4"><PacksTab sell /><MarginCalculator /></div>}
      {tab === 'coupons' && <CouponsTab sell />}
      {tab === 'setup' && <SetupTab sell />}
    </>
  );
}
