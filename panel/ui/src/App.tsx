import { lazy, Suspense, useState } from 'react';
import type { ReactNode } from 'react';
import { Navigate, Route, RouterProvider, Routes, createBrowserRouter, useLocation, useRouteError, useSearchParams } from 'react-router';
import { LoaderCircle } from 'lucide-react';
import { useAuth } from './lib/auth';
import { useI18n } from './lib/i18n';
import { AppShell } from './components/layout/AppShell';
import { LoginPage } from './pages/auth/LoginPage';
import { ForgotPage, ResetPage, SetupPage } from './pages/auth/RecoveryPages';
import { TwoFactorSetupPage } from './pages/auth/TwoFactorSetupPage';
import { OverviewPage } from './pages/OverviewPage';
import { LineEditPage, LinesPage } from './pages/LinesPage';
import { ChannelsPage } from './pages/ChannelsPage';
import { ChannelEditPage } from './pages/ChannelEditPage';
import { CategoriesPage } from './pages/CategoriesPage';
import { BouquetsPage } from './pages/BouquetsPage';
import { ConnectionsPage } from './pages/ConnectionsPage';
import { RefusalsPage } from './pages/RefusalsPage';
import { ReachPage } from './pages/ReachPage';
import { EventsPage } from './pages/EventsPage';
import { LogsPage } from './pages/LogsPage';
import { SupportBundlePage } from './pages/SupportBundlePage';
import { AccountPage } from './pages/AccountPage';
import { ApiDocsPage, WhmcsPage } from './pages/ApiKeys';
import { TicketsPage } from './pages/tickets/TicketsPage';
import { TicketDetailPage } from './pages/tickets/TicketDetailPage';
import { NewTicketPage } from './pages/tickets/NewTicketPage';
import { ShopSettingsPage } from './pages/BillingPage';
import { BillingRoute, OrdersPage } from './pages/OrdersPage';
import { SellCreditsPage } from './pages/SellCreditsPage';
import { CustomersPage } from './pages/CustomersPage';
import { MassEditPage } from './pages/MassEditPage';
import { ImportPage } from './pages/ImportPage';
import { XuiImportPage } from './pages/XuiImportPage';
const StatisticsPage = lazy(() => import('./pages/StatisticsPage').then((m) => ({ default: m.StatisticsPage })));
const ShopStatsPage = lazy(() => import('./pages/ShopStatsPage').then((m) => ({ default: m.ShopStatsPage })));
import { AccountsPage } from './pages/AccountsPage';
import { panelModules } from './lib/modules';
import { AccountNewPage } from './pages/AccountNewPage';
import { AccountRightsPage } from './pages/resellers/AccountRightsPage';
import { PackagesPage } from './pages/PackagesPage';
import { PackageEditPage } from './pages/PackageEditPage';
import { ProvidersPage } from './pages/ProvidersPage';
import { ProviderPage } from './pages/ProviderPage';
import { SettingsPage } from './pages/SettingsPage';
import { StorePage } from './pages/StorePage';
import { MaintenancePage } from './pages/MaintenancePage';
import { BackupsPage } from './pages/BackupsPage';
import { MoveMainPage } from './pages/MoveMainPage';
import { WhatsNewPage } from './pages/WhatsNewPage';
import { OrderPage } from './pages/OrderPage';
import { ToolsPage } from './pages/ToolsPage';
import { ResellerReportsPage } from './pages/ResellerReportsPage';
import { EPGPage } from './pages/EPGPage';
import { TitlesPage } from './pages/titles/TitlesPage';
import { VodOsPage } from './pages/titles/VodOsPage';
import { PlayerPreview } from './pages/titles/PlayerPreview';
import { TitleByTMDB, TitlePage } from './pages/titles/TitlePage';
import { LibrariesPage } from './pages/vod/LibrariesPage';
import { EngineServersPage } from './pages/EngineServersPage';
import { EngineServerPage } from './pages/EngineServerPage';
import { PlayoutPage } from './pages/playout/PlayoutPage';
import { PlayoutEditPage } from './pages/playout/PlayoutEditPage';
import { RecordingsPage } from './pages/RecordingsPage';
import { AuditPage } from './pages/AuditPage';
import { RequestsPage } from './pages/acq/RequestsPage';
import { ReportsPage } from './pages/acq/ReportsPage';
import { RegisterPage, VerifyPage } from './pages/auth/RegisterPages';
import { IncidentPage, IncidentsPage } from './pages/IncidentsPage';
import { NewsletterPage } from './pages/NewsletterPage';
import { CardsPage } from './pages/CardsPage';
import { NewsletterEditorPage } from './pages/NewsletterEditor';
import { StorefrontsPage } from './pages/storefronts/StorefrontsPage';
import { StorefrontWizard } from './pages/storefronts/Wizard';
import { PANEL } from './lib/panel';
const StorefrontEditorPage = lazy(() => import('./pages/storefronts/EditorPage').then((m) => ({ default: m.StorefrontEditorPage })));

const Spinner = () => <div className="flex h-full items-center justify-center text-muted"><LoaderCircle className="size-5 animate-spin" /></div>;

/** Signed-in area; first run goes to /setup, signed-out users to /login. */
function RequireAuth({ children }: { children: ReactNode }) {
  const { admin, status, loading } = useAuth();
  const loc = useLocation();
  // the recovery codes of a second factor just set up stay on screen until confirmed
  const [codes, setCodes] = useState<string[] | null>(null);
  if (loading) return <Spinner />;
  if (admin && (admin.two_factor_setup || codes)) return <TwoFactorSetupPage codes={codes} onCodes={setCodes} />;
  if (admin) return <>{children}</>; // a signed-in admin always wins (status may be stale)
  if (status?.setup_required) return <Navigate to="/setup" replace />;
  return <Navigate to="/login" replace state={{ from: loc.pathname + loc.search }} />;
}

/** Signed-out pages bounce a signed-in admin back into the panel. */
function PublicOnly({ children }: { children: ReactNode }) {
  const { admin, status, loading } = useAuth();
  const loc = useLocation();
  if (loading) return <Spinner />;
  if (admin) return <Navigate to="/" replace />;
  if (status?.setup_required && PANEL.kind === 'admin' && loc.pathname !== '/setup') return <Navigate to="/setup" replace />;
  if (!status?.setup_required && loc.pathname === '/setup') return <Navigate to="/login" replace />;
  return <>{children}</>;
}

/** Catalog, packages and host metrics are staff-only. */
/** The shop page for the team; a reseller sees its own storefronts there. */
function ShopOrStorefronts() {
  const { isStaff } = useAuth();
  return isStaff ? <ShopSettingsPage /> : <StorefrontsPage />;
}

/** Old links to Settings › Shop & payment open the shop page on the same tab. */
function ToShop() {
  const [params] = useSearchParams();
  const tab = params.get('tab');
  return <Navigate to={tab && tab !== 'shop' ? `/storefronts?tab=${tab}` : '/storefronts'} replace />;
}

function StaffOnly({ children }: { children: ReactNode }) {
  const { isStaff } = useAuth();
  return isStaff ? <>{children}</> : <Navigate to="/" replace />;
}

/** Old link /accounts: staff go to the resellers, a reseller sees its sub-resellers. */
function AccountsHome() {
  const { isStaff } = useAuth();
  return isStaff ? <Navigate to="/resellers" replace /> : <AccountsPage />;
}

/** Staff manage all accounts; a reseller manages its own sub-resellers. */
function AccountsGuard({ children }: { children: ReactNode }) {
  const { isStaff, hasSubs } = useAuth();
  return isStaff || hasSubs ? <>{children}</> : <Navigate to="/" replace />;
}

/** A reseller account's own sales: its payment setup, orders and coupons (credit packs with accounts below it). */
function ResellerOnly({ children }: { children: ReactNode }) {
  const { isReseller } = useAuth();
  return isReseller ? <>{children}</> : <Navigate to="/" replace />;
}

/** An error of a page goes on to CrashGuard, as without the router's own error page. */
function RouteError(): never {
  throw useRouteError();
}

// a data router, so a page can ask before it is left (useLeaveGuard)
const router = createBrowserRouter([{ path: '*', element: <Pages />, errorElement: <RouteError /> }], { basename: PANEL.base || '/' });

export function App() {
  const { ready } = useI18n();
  if (!ready) return <Spinner />;
  return <RouterProvider router={router} />;
}

function Pages() {
  return (
    <Routes>
      <Route path="login" element={<PublicOnly><LoginPage /></PublicOnly>} />
      <Route path="forgot" element={<PublicOnly><ForgotPage /></PublicOnly>} />
      {/* Resellers register on the reseller panel; the owner is set up on the admin panel. */}
      <Route path="register" element={PANEL.kind === 'reseller' ? <PublicOnly><RegisterPage /></PublicOnly> : <Navigate to="/login" replace />} />
      <Route path="setup" element={PANEL.kind === 'admin' ? <PublicOnly><SetupPage /></PublicOnly> : <Navigate to="/login" replace />} />
      {/* Reset links work whether or not someone is signed in on this browser. */}
      <Route path="reset" element={<ResetPage />} />
      <Route path="verify" element={<VerifyPage />} />
      <Route element={<RequireAuth><AppShell /></RequireAuth>}>
        <Route index element={<OverviewPage />} />
        <Route path="lines" element={<LinesPage />} />
        <Route path="lines/new" element={<LineEditPage />} />
        <Route path="lines/:id/edit" element={<LineEditPage />} />
        <Route path="users" element={<Navigate to="/lines" replace />} />
        <Route path="channels" element={<StaffOnly><ChannelsPage key="live" kind="live" /></StaffOnly>} />
        <Route path="vod-streams" element={<StaffOnly><ChannelsPage key="vod" kind="vod" /></StaffOnly>} />
        <Route path="channels/:id" element={<StaffOnly><ChannelEditPage /></StaffOnly>} />
        <Route path="categories" element={<StaffOnly><CategoriesPage /></StaffOnly>} />
        <Route path="bouquets" element={<StaffOnly><BouquetsPage /></StaffOnly>} />
        <Route path="packages" element={<StaffOnly><PackagesPage /></StaffOnly>} />
        <Route path="packages/new" element={<StaffOnly><PackageEditPage /></StaffOnly>} />
        <Route path="packages/:id" element={<StaffOnly><PackageEditPage /></StaffOnly>} />
        <Route path="providers" element={<StaffOnly><ProvidersPage /></StaffOnly>} />
        <Route path="providers/:id" element={<StaffOnly><ProviderPage /></StaffOnly>} />
        <Route path="settings" element={<StaffOnly><SettingsPage /></StaffOnly>} />
        {/* the IPTV OS store (K-229 / plan 22 WP4): the owner's; the page says so to anyone else */}
        <Route path="store" element={<StaffOnly><StorePage /></StaffOnly>} />
        <Route path="maintenance" element={<StaffOnly><MaintenancePage /></StaffOnly>} />
        <Route path="backups" element={<StaffOnly><BackupsPage /></StaffOnly>} />
        <Route path="move-main" element={<StaffOnly><MoveMainPage /></StaffOnly>} />
        <Route path="whats-new" element={<StaffOnly><WhatsNewPage /></StaffOnly>} />
        <Route path="order" element={<StaffOnly><OrderPage /></StaffOnly>} />
        <Route path="tools" element={<StaffOnly><ToolsPage /></StaffOnly>} />
        <Route path="reseller-reports" element={<ResellerReportsPage />} />
        <Route path="epg" element={<StaffOnly><EPGPage /></StaffOnly>} />
        <Route path="vod" element={<StaffOnly><VodOsPage /></StaffOnly>} />
        <Route path="vod/preview" element={<StaffOnly><PlayerPreview /></StaffOnly>} />
        <Route path="movies" element={<StaffOnly><TitlesPage key="movie" kind="movie" /></StaffOnly>} />
        <Route path="series" element={<StaffOnly><TitlesPage key="series" kind="series" /></StaffOnly>} />
        <Route path="movies/:id" element={<StaffOnly><TitlePage key="movie" kind="movie" /></StaffOnly>} />
        <Route path="series/:id" element={<StaffOnly><TitlePage key="series" kind="series" /></StaffOnly>} />
        <Route path="movies/:lib/:tmdb" element={<StaffOnly><TitleByTMDB key="movie" kind="movie" /></StaffOnly>} />
        <Route path="series/:lib/:tmdb" element={<StaffOnly><TitleByTMDB key="series" kind="series" /></StaffOnly>} />
        <Route path="vod/:id" element={<StaffOnly><TitlePage /></StaffOnly>} />
        <Route path="libraries" element={<StaffOnly><LibrariesPage /></StaffOnly>} />
        <Route path="playout" element={<StaffOnly><PlayoutPage /></StaffOnly>} />
        <Route path="playout/:id" element={<StaffOnly><PlayoutEditPage /></StaffOnly>} />
        <Route path="recordings" element={<StaffOnly><RecordingsPage /></StaffOnly>} />
        <Route path="audit" element={<StaffOnly><AuditPage /></StaffOnly>} />
        <Route path="requests" element={<RequestsPage />} />
        <Route path="tickets" element={<TicketsPage />} />
        <Route path="tickets/new" element={<NewTicketPage />} />
        <Route path="tickets/:id" element={<TicketDetailPage />} />
        {/* the team's orders moved to /orders (#179); a reseller still buys its credits here */}
        <Route path="billing" element={<BillingRoute />} />
        <Route path="orders" element={<OrdersPage />} />
        <Route path="shop-settings" element={<ToShop />} />
        <Route path="storefronts" element={<ShopOrStorefronts />} />
        <Route path="storefronts/new" element={<StorefrontWizard />} />
        <Route path="storefronts/:id" element={<Suspense fallback={<Spinner />}><StorefrontEditorPage /></Suspense>} />
        <Route path="shop-stats" element={<StaffOnly><Suspense fallback={<Spinner />}><ShopStatsPage /></Suspense></StaffOnly>} />
        <Route path="billing/sell" element={<ResellerOnly><SellCreditsPage /></ResellerOnly>} />
        <Route path="customers" element={<StaffOnly><CustomersPage /></StaffOnly>} />
        <Route path="newsletter" element={<StaffOnly><NewsletterPage /></StaffOnly>} />
        <Route path="newsletter/new" element={<StaffOnly><NewsletterEditorPage /></StaffOnly>} />
        <Route path="newsletter/:id" element={<StaffOnly><NewsletterEditorPage /></StaffOnly>} />
        {/* on-screen messages; a reseller with the right: its own renewal reminder */}
        <Route path="cards" element={<CardsPage />} />
        <Route path="mass-edit" element={<StaffOnly><MassEditPage /></StaffOnly>} />
        <Route path="import" element={<StaffOnly><ImportPage /></StaffOnly>} />
        <Route path="migrate" element={<StaffOnly><XuiImportPage /></StaffOnly>} />
        <Route path="import/xui" element={<Navigate to="/migrate" replace />} />
        <Route path="reports" element={<ReportsPage />} />
        {/* one Servers page (#65): Main and the load balancers; /servers/1x was the 1.x page (#61) */}
        <Route path="servers" element={<StaffOnly><EngineServersPage /></StaffOnly>} />
        <Route path="servers/1x" element={<Navigate to="/servers" replace />} />
        <Route path="servers/:id" element={<StaffOnly><EngineServerPage /></StaffOnly>} />
        <Route path="stream-servers" element={<Navigate to="/servers" replace />} />
        <Route path="incidents" element={<StaffOnly><IncidentsPage /></StaffOnly>} />
        <Route path="incidents/:id" element={<StaffOnly><IncidentPage /></StaffOnly>} />
        <Route path="connections" element={<ConnectionsPage />} />
        <Route path="refusals" element={<StaffOnly><RefusalsPage /></StaffOnly>} />
        <Route path="reach" element={<StaffOnly><ReachPage /></StaffOnly>} />
        <Route path="events" element={<StaffOnly><EventsPage /></StaffOnly>} />
        <Route path="logs" element={<StaffOnly><LogsPage /></StaffOnly>} />
        <Route path="support-bundle" element={<StaffOnly><SupportBundlePage /></StaffOnly>} />
        <Route path="restream" element={<Navigate to="/incidents?tab=restream" replace />} />
        <Route path="statistics" element={<StaffOnly><Suspense fallback={<Spinner />}><StatisticsPage /></Suspense></StaffOnly>} />
        <Route path="system" element={<Navigate to="/servers" replace />} />
        <Route path="account" element={<AccountPage />} />
        <Route path="api-docs" element={<ApiDocsPage />} />
        <Route path="whmcs" element={<WhmcsPage />} />
        <Route path="accounts" element={<AccountsGuard><AccountsHome /></AccountsGuard>} />
        <Route path="accounts/new" element={<AccountsGuard><AccountNewPage key="accounts" scope="resellers" /></AccountsGuard>} />
        <Route path="accounts/:id" element={<AccountsGuard><AccountRightsPage /></AccountsGuard>} />
        <Route path="team" element={<StaffOnly><AccountsPage key="team" scope="team" /></StaffOnly>} />
        <Route path="team/new" element={<StaffOnly><AccountNewPage key="team" scope="team" /></StaffOnly>} />
        <Route path="resellers" element={<StaffOnly><AccountsPage key="resellers" scope="resellers" /></StaffOnly>} />
        <Route path="resellers/new" element={<StaffOnly><AccountNewPage key="resellers" scope="resellers" /></StaffOnly>} />
        <Route path="resellers/:id" element={<StaffOnly><AccountRightsPage /></StaffOnly>} />
        <Route path="admins" element={<Navigate to="/team" replace />} />
        {/* the paid modules' pages (lib/modules.tsx; none in the open build) */}
        {panelModules.flatMap((m) => m.routes.map((r) => <Route key={`${m.key}:${r.path}`} path={r.path} element={r.accounts ? r.element : <StaffOnly>{r.element}</StaffOnly>} />))}
        <Route path="*" element={<Navigate to="/" replace />} />
      </Route>
    </Routes>
  );
}
