import { useEffect, type ReactNode } from 'react';
import { Link, Navigate, Route, RouterProvider, Routes, createBrowserRouter, useLocation, useRouteError } from 'react-router';
import { Moon, Sun } from 'lucide-react';
import { MaintenanceStrip } from '../components/status/Maintenance';
import { useBrand } from '../lib/brand';
import { BrandMark } from '../components/BrandMark';
import { useI18n } from '../lib/i18n';
import { useTrackViews } from '../lib/track';
import { useCaptureRef } from './Rewards';
import { useTheme } from '../lib/theme';
import { Button } from '../components/ui';
import { LanguageMenu } from '../components/LanguageMenu';
import { AccountPage, LinePage } from './AccountPage';
import { Forgot, Register, Reset, Unsubscribe, Verify } from './Auth';
import { ResellerPage, ShopOrderPage, ShopPage, SupportContacts, storefrontSupport, useShop, useStorefrontFavicon } from './ShopPage';
import { FaqPage } from './ShopLanding';
import { CheckoutPage } from './Checkout';
import { NewTicket, TicketPage, TicketsHome } from './Tickets';
import { HelpArticle, HelpHome } from './Help';
import { StatusPage } from './Status';

/** An error of a page goes on to CrashGuard, as without the router's own error page. */
function RouteError(): never {
  throw useRouteError();
}

// a data router, so a page can ask before it is left (useLeaveGuard)
const router = createBrowserRouter([{ path: '*', element: <Pages />, errorElement: <RouteError /> }]);

export function AccountApp() {
  const { ready } = useI18n();
  return ready ? <RouterProvider router={router} /> : null;
}

function Pages() {
  return (
    <>
      <TabTitle />
      <Tracker />
      <Routes>
        <Route path="/account" element={<AccountPage />} />
        <Route path="/account/lines/:id" element={<LinePage />} />
        <Route path="/account/tickets" element={<TicketsHome />} />
        <Route path="/account/tickets/new" element={<NewTicket />} />
        <Route path="/account/tickets/:id" element={<TicketPage />} />
        <Route path="/account/help" element={<HelpHome />} />
        <Route path="/account/help/:id" element={<HelpArticle />} />
        <Route path="/status" element={<StatusPage />} />
        <Route path="/account/register" element={<Register />} />
        <Route path="/account/forgot" element={<Forgot />} />
        <Route path="/account/reset" element={<Reset />} />
        <Route path="/account/verify" element={<Verify />} />
        <Route path="/account/unsubscribe" element={<Unsubscribe />} />
        <Route path="/shop" element={<ShopPage />} />
        <Route path="/shop/checkout" element={<CheckoutPage />} />
        <Route path="/shop/reseller" element={<ResellerPage />} />
        <Route path="/shop/faq" element={<FaqPage />} />
        <Route path="/shop/:cat" element={<ShopPage />} />
        <Route path="/shop/order/:ref" element={<ShopOrderPage />} />
        <Route path="*" element={<Navigate to="/account" replace />} />
      </Routes>
    </>
  );
}

/** Browser tab title: shop or customer area. */
function TabTitle() {
  const { t } = useI18n();
  const { pathname } = useLocation();
  const brand = useBrand();
  useEffect(() => { document.title = `${brand?.name ?? 'IPTVOS'} | ${t(pathname.startsWith('/shop') ? 'account.tab_shop' : 'account.tab_customer')}`; }, [pathname, brand?.name, t]);
  return null;
}

/** Page frame: brand, language and theme, centred content. */
export function Shell({ name, actions, children, strip = true }: { name?: string; actions?: ReactNode; children: ReactNode; strip?: boolean }) {
  const { t } = useI18n();
  const { resolved, setPref } = useTheme();
  const brand = useBrand();
  const support = storefrontSupport(useShop().data); // the storefront's own contacts come before the brand's support text
  return (
    <div className="min-h-dvh bg-bg">
      <header className="border-b border-border bg-surface">
        <div className="mx-auto flex h-14 max-w-7xl items-center gap-3 px-4">
          <Link to="/account" className="min-w-0"><BrandMark fallback={name || 'IPTV'} /></Link>
          <div className="flex-1" />
          <LanguageMenu compact />
          <Button variant="ghost" size="icon-sm" aria-label={t('account.theme')} icon={resolved === 'dark' ? <Sun /> : <Moon />}
            onClick={() => setPref(resolved === 'dark' ? 'light' : 'dark')} />
          {actions}
        </div>
      </header>
      <main className="mx-auto max-w-7xl space-y-5 px-4 py-6">{strip && <MaintenanceStrip />}{children}</main>
      <footer className="mx-auto flex max-w-7xl flex-wrap items-center gap-x-5 gap-y-1 px-4 pb-8 text-sm text-text-2">
        {support ? <span className="inline-flex flex-wrap items-center gap-x-2 gap-y-1"><span className="font-medium text-text">{t('account.support')}:</span> <SupportContacts support={support} /></span>
          : brand?.support && <span><span className="font-medium text-text">{t('account.support')}:</span> {brand.support}</span>}
        <span className="flex-1" />
        <Link to="/status" className="hover:text-text hover:underline">{t('account.st_link')}</Link>
        <Link to="/account/help" className="hover:text-text hover:underline">{t('account.st_help_center')}</Link>
      </footer>
    </div>
  );
}

/** Visitor statistics of the shop (the customer area is not counted). */
const isShop = (p: string) => p === '/shop' || p.startsWith('/shop/');
function Tracker() {
  useTrackViews(isShop);
  useCaptureRef();
  useStorefrontFavicon(useShop().data);
  return null;
}
