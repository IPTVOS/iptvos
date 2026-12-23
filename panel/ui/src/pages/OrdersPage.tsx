import { Link, Navigate, useLocation, useSearchParams } from 'react-router';
import { BookLock, Receipt, Store } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { buttonClass, PageHeader, Tabs } from '../components/ui';
import { BillingPage, NotReady, OrdersTab, settingsTabs, useBillingReady, type SettingsTab } from './BillingPage';
import { LedgerTab } from './LedgerTab';

type Tab = 'orders' | 'ledger';

/**
 * Customers & Sales › Orders (#179): what was sold and paid – the orders with
 * their invoices and, for the owner, the credit ledger. A reseller sees the
 * orders of its own sales (its storefronts, the credits it sells).
 */
export function OrdersPage() {
  const { isStaff } = useAuth();
  return isStaff ? <StaffOrders /> : <ResellerOrders />;
}

function StaffOrders() {
  const { t } = useI18n();
  const { isOwner } = useAuth();
  const [params, setParams] = useSearchParams();
  const { loaded, ready } = useBillingReady();
  const tab: Tab = params.get('tab') === 'ledger' && isOwner ? 'ledger' : 'orders';
  return (
    <>
      <PageHeader title={t('admin.nav_orders')} description={t('admin.billing_sub')}
        actions={<Link to="/storefronts" className={buttonClass()}><Store />{t('admin.nav_shop')}</Link>} />
      {loaded && !ready && <NotReady />}
      {isOwner && (
        <Tabs<Tab> value={tab} onChange={(v) => setParams({ tab: v })} className="mb-4" items={[
          { value: 'orders', label: t('admin.billing_orders'), icon: <Receipt /> },
          { value: 'ledger', label: t('admin.ledger'), icon: <BookLock /> },
        ]} />
      )}
      {tab === 'orders' && <OrdersTab />}
      {tab === 'ledger' && isOwner && <LedgerTab />}
    </>
  );
}

function ResellerOrders() {
  const { t } = useI18n();
  return (
    <>
      <PageHeader title={t('admin.nav_orders')} description={t('admin.orders_sub_reseller')}
        actions={<Link to="/billing/sell?tab=setup" className={buttonClass()}><Store />{t('admin.billing_setup')}</Link>} />
      <OrdersTab sell />
    </>
  );
}

/**
 * The old address /billing: the team's orders moved to /orders (?tab=ledger
 * kept), the shop's settings tabs to the storefronts; a reseller still buys its
 * credits there.
 */
export function BillingRoute() {
  const { isStaff } = useAuth();
  const { search } = useLocation();
  const tab = new URLSearchParams(search).get('tab') ?? '';
  if (!isStaff) return <BillingPage />;
  if (settingsTabs.includes(tab as SettingsTab)) return <Navigate to={`/storefronts?tab=${tab}`} replace />;
  return <Navigate to={`/orders${search}`} replace />;
}
