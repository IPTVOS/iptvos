import { useCallback, type ReactNode } from 'react';
import {
  Activity, ArrowUpDown, BellRing, Boxes, Captions, Briefcase, Cable, CalendarClock, CalendarPlus, ChartLine, Clapperboard, Coins, Store, Contact, Flag, FolderTree, HardDrive, History, Inbox,
  ArrowRightLeft, BarChart3, DatabaseBackup, PackageCheck, Puzzle, Eye, LayoutTemplate, FileBarChart, LayoutDashboard, Layers, Megaphone, Library, LifeBuoy, MonitorPlay, Package, Radar, Receipt, Server, Settings, ShieldX, ShoppingBag, Siren, Sparkles, Truck, Tv, UserCog, Users, Wrench } from 'lucide-react';
import { FileArchive, ListTree, ScrollText } from 'lucide-react';
import type { Accent } from '../ui';
import { useAuth } from '../../lib/auth';
import { isResellerRole } from '../../lib/types';
import { pathLen } from '../../lib/sidebar';
import { moduleNavSections, moduleResellerNavSections } from '../../lib/modules';

/** Sidebar entry. `count` names a live counter the sidebar fills in. */
export interface NavEntry {
  to: string;
  icon: ReactNode;
  label: string; // i18n key, or a literal when it has no dot
  count?: 'connections' | 'lines' | 'requests' | 'reports' | 'tickets' | 'incidents' | 'orders' | 'nomatch_movies' | 'nomatch_series' | 'nomatch_files';
  /** Further paths that belong to this entry (detail pages, aliases). */
  also?: string[];
  // owner: the owner only; admin: an admin or the owner; subs: a reseller account with a tier below it;
  // buyer: a reseller account (buys its credits from the account above it or the operator);
  // leaf: a reseller account without a tier below it (sub reseller); cards: a reseller that may write its own reminder.
  only?: 'owner' | 'admin' | 'subs' | 'buyer' | 'leaf' | 'cards';
  /**
   * A group: one menu entry for related pages; the page shows tabs to switch
   * between them (AppShell). `to` is the first page.
   */
  children?: NavEntry[];
  /** not fully proven yet: BETA in the menu and on the page */
  beta?: boolean;
  /** early: ALPHA in the menu */
  alpha?: boolean;
  /** a "+" beside the entry: the page's own way to create one (`label`: i18n key); shown to who may write there */
  add?: { label: string; to: string };
  /** not a row of the list: shown at the menu's foot – what is new (with the version), the own account */
  slot?: 'updates' | 'account';
}

/** The counters that are work waiting (a folded section shows their sum); the others are totals. */
export const WAITING: NonNullable<NavEntry['count']>[] = ['tickets', 'reports', 'requests', 'incidents', 'orders', 'nomatch_movies', 'nomatch_series', 'nomatch_files'];

export interface NavSection { label?: string; accent: Accent; items: NavEntry[] }

/** Team menu: every section has its own colour, used for page and card icons too. */
export const staffNav: NavSection[] = [
  {
    label: 'admin.nav_section_monitor', accent: 'blue', items: [
      { to: '/', icon: <LayoutDashboard />, label: 'admin.nav_dashboard' },
      // the machines: every server as a card (the main server's system is folded in)
      // Main and the load balancers (panel/internal/streamlink, #65)
      { to: '/servers', icon: <HardDrive />, label: 'admin.nav_servers', also: ['/system'] },
      // what went wrong and is going wrong (operations incidents, from the alerts), and the lines that look
      // like a restream (a tab: /incidents?tab=restream)
      { beta: true, to: '/incidents', icon: <Siren />, label: 'admin.nav_incidents', count: 'incidents' },
      { to: '/connections', icon: <Activity />, label: 'admin.nav_connections', count: 'connections' },
      // what the panel refused over all lines: wrong sign-ins, blocked addresses, the security rules
      { to: '/refusals', icon: <ShieldX />, label: 'admin.nav_refusals' },
      // which networks' viewers arrive at which stream servers (panel/internal/streamlink/reachapi.go)
      { to: '/reach', icon: <Radar />, label: 'admin.nav_reach' },
      { to: '/statistics', icon: <ChartLine />, label: 'admin.nav_statistics' },
    ],
  },
  {
    // customers and sales: who buys, what they have, what they paid
    label: 'admin.nav_section_manage', accent: 'violet', items: [
      { to: '/customers', icon: <Contact />, label: 'admin.nav_customers' },
      { to: '/lines', icon: <Cable />, label: 'admin.nav_lines', count: 'lines', add: { label: 'admin.new_line', to: '/lines/new' } },
      { to: '/packages', icon: <Boxes />, label: 'admin.nav_packages' },
      // what was sold and paid (#179): orders with their invoices, the credit ledger; the count is the manual payments to confirm
      { to: '/orders', icon: <Receipt />, label: 'admin.nav_orders', count: 'orders' },
      // the shop: the storefronts on their own domains (the operator's, and the resellers' ones to look
      // over) and what they share – payments, categories, coupons, rewards, credit packs (the orders: Orders above)
      {
        to: '/storefronts', icon: <Store />, label: 'admin.nav_shop', children: [
          { to: '/storefronts', icon: <Store />, label: 'admin.sf_title', also: ['/shop-settings'] },
          { to: '/shop-stats', icon: <BarChart3 />, label: 'admin.nav_shop_stats' },
          { to: '/whmcs', icon: <Puzzle />, label: 'admin.nav_whmcs' }, // billing in the operator's own WHMCS, in place of the storefront
          // the newsletter to the customers who agreed (own mail server or IPTVOS mail)
          { to: '/newsletter', icon: <Megaphone />, label: 'admin.nav_newsletter' },
        ],
      },
      {
        to: '/resellers', icon: <Users />, label: 'admin.nav_resellers', children: [
          { to: '/resellers', icon: <Users />, label: 'admin.nav_resellers', also: ['/accounts'] },
          { to: '/reseller-reports', icon: <FileBarChart />, label: 'admin.nav_reseller_reports' },
        ],
      },
      // announcements and the renewal reminder over the picture
      { to: '/cards', icon: <Captions />, label: 'admin.nav_cards' },
      { to: '/mass-edit', icon: <Layers />, label: 'admin.nav_mass_edit' },
    ],
  },
  {
    label: 'admin.nav_section_streams', accent: 'teal', items: [
      { to: '/channels', icon: <Tv />, label: 'admin.nav_streams', also: ['/import'], add: { label: 'admin.new_stream', to: '/channels/new' } },
      // what goes wrong with the channels and servers, now and before; when it becomes an alert (a tab)
      { to: '/events', icon: <ListTree />, label: 'admin.nav_events' },
      // VOD streams are listed under Library › Movies with their source (#450); /vod-streams stays for their bulk actions
      { to: '/playout', icon: <MonitorPlay />, label: 'admin.nav_playout', add: { label: 'admin.playout_new', to: '/playout/new' } },
      { to: '/recordings', icon: <CalendarPlus />, label: 'admin.nav_recordings' },
      { to: '/providers', icon: <Server />, label: 'admin.nav_providers', add: { label: 'admin.new_provider', to: '/providers?new=1' } },
      { to: '/epg', icon: <CalendarClock />, label: 'admin.nav_epg', add: { label: 'admin.epg_add_source', to: '/epg?new=1' } },
      // how the channels are arranged for the viewers – each its own entry (a "Lineup" group hid Bouquets)
      { to: '/categories', icon: <FolderTree />, label: 'admin.nav_categories', add: { label: 'admin.new_category', to: '/categories?new=1' } },
      { to: '/bouquets', icon: <Package />, label: 'admin.nav_bouquets', add: { label: 'admin.new_bouquet', to: '/bouquets?new=1' } },
      { to: '/order', icon: <ArrowUpDown />, label: 'admin.nav_order' },
    ],
  },
  {
    label: 'admin.nav_section_library', accent: 'orange', items: [
      { beta: true, to: '/vod', icon: <MonitorPlay />, label: 'admin.nav_vod_os' },
      { to: '/movies', icon: <Clapperboard />, label: 'admin.nav_movies', also: ['/vod-streams'], count: 'nomatch_movies' },
      { to: '/series', icon: <Tv />, label: 'admin.nav_series', count: 'nomatch_series' },
      { to: '/vod/preview', icon: <Eye />, label: 'admin.nav_player_preview' },
      { to: '/requests', icon: <Inbox />, label: 'admin.nav_requests', count: 'requests' },
      { to: '/libraries', icon: <Library />, label: 'admin.nav_libraries', count: 'nomatch_files' },
    ],
  },
  {
    label: 'admin.nav_section_support', accent: 'pink', items: [
      { to: '/tickets', icon: <LifeBuoy />, label: 'admin.nav_tickets', count: 'tickets' },
      { to: '/reports', icon: <Flag />, label: 'admin.nav_reports', count: 'reports' },
    ],
  },
  {
    label: 'admin.nav_section_settings', accent: 'slate', items: [
      { to: '/settings', icon: <Settings />, label: 'admin.nav_settings' },
      // the IPTV OS store: paid modules for this panel (K-229 / plan 22 WP4; a linked panel only asks IPTV OS)
      { to: '/store', icon: <ShoppingBag />, label: 'admin.nav_store', only: 'owner' },
      { to: '/team', icon: <Briefcase />, label: 'admin.nav_team' },
      {
        to: '/tools', icon: <Wrench />, label: 'admin.nav_group_maintenance', children: [
          { to: '/tools', icon: <Wrench />, label: 'admin.nav_tools' },
          { to: '/backups', icon: <DatabaseBackup />, label: 'admin.nav_backups', only: 'owner' },
          { to: '/maintenance', icon: <PackageCheck />, label: 'admin.nav_maintenance', only: 'owner' },
          // moving the panel to another server (#147)
          { to: '/move-main', icon: <Truck />, label: 'admin.nav_move_main', only: 'owner' },
          { beta: true, to: '/migrate', icon: <ArrowRightLeft />, label: 'admin.nav_migrate', only: 'admin' },
          // the last log lines of the panel and the stream servers; one file for support
          { to: '/logs', icon: <ScrollText />, label: 'admin.nav_logs' },
          { to: '/support-bundle', icon: <FileArchive />, label: 'admin.nav_support_bundle', only: 'owner' },
        ],
      },
      { to: '/audit', icon: <History />, label: 'admin.nav_audit' },
      { to: '/whats-new', icon: <Sparkles />, label: 'admin.nav_whats_new', slot: 'updates' },
      { to: '/account', icon: <UserCog />, label: 'admin.account_title', slot: 'account' },
    ],
  },
];

// the paid modules of the package with modules (lib/modules.tsx), before the settings; none in the open build
staffNav.splice(staffNav.length - 1, 0, ...moduleNavSections());

/** Reseller panel menu. */
export const resellerNav: NavSection[] = [
  {
    accent: 'violet', items: [
      { to: '/', icon: <LayoutDashboard />, label: 'admin.nav_dashboard' },
      { to: '/lines', icon: <Cable />, label: 'admin.nav_lines', add: { label: 'admin.new_line', to: '/lines/new' } },
      { to: '/accounts', icon: <Users />, label: 'admin.nav_subresellers', only: 'subs' },
      { to: '/billing', icon: <Coins />, label: 'admin.buy_credits', only: 'buyer' },
      // the orders of its own sales (its storefronts, the credits it sells)
      { to: '/orders', icon: <Receipt />, label: 'admin.nav_orders', count: 'orders' },
      { to: '/billing/sell', icon: <Store />, label: 'admin.sell_credits', only: 'subs' },
      // its own branded shops (as many as the slots it was given)
      { beta: true, to: '/storefronts', icon: <LayoutTemplate />, label: 'admin.sf_nav' },
      // no accounts below to sell credits to: the payment setup, orders and coupons of its storefronts
      { to: '/billing/sell', icon: <Store />, label: 'admin.sfb_sell_title', only: 'leaf' },
      { to: '/reseller-reports', icon: <FileBarChart />, label: 'admin.nav_reseller_reports' },
      { to: '/connections', icon: <Activity />, label: 'admin.nav_connections' },
      { to: '/tickets', icon: <LifeBuoy />, label: 'admin.nav_tickets', count: 'tickets' },
      { to: '/requests', icon: <Inbox />, label: 'admin.nav_requests' },
      { to: '/reports', icon: <Flag />, label: 'admin.nav_reports' },
      // the renewal reminder its lines see on the screen, in its own words (the right "cards")
      { to: '/cards', icon: <BellRing />, label: 'admin.osm_own_title', only: 'cards' },
    ],
  },
  {
    label: 'admin.nav_section_settings', accent: 'slate', items: [
      { to: '/account', icon: <UserCog />, label: 'admin.account_title', slot: 'account' },
    ],
  },
];

// the modules' reseller pages (a module open to every account), before the settings; none in the open build
resellerNav.splice(resellerNav.length - 1, 0, ...moduleResellerNavSections());

/** Entries this account may see: role (`only`) and staff rights. */
export function useVisible() {
  const { admin, canSee, hasSubs } = useAuth();
  return useCallback((e: NavEntry) => (!e.only || (e.only === 'owner' ? admin?.role === 'owner' : e.only === 'admin' ? admin?.role === 'owner' || admin?.role === 'admin' : e.only === 'subs' ? hasSubs : e.only === 'cards' ? !!admin?.reseller_permissions?.cards : e.only === 'leaf' ? isResellerRole(admin?.role) && !hasSubs : isResellerRole(admin?.role)))
    && (e.children ? true : canSee(e.to)), [admin, canSee, hasSubs]);
}

/** Every page of the menu (groups opened up) this account may see. */
export function visiblePages(sections: NavSection[], visible: (e: NavEntry) => boolean): NavEntry[] {
  return sections.flatMap((sec) => sec.items.filter(visible).flatMap((e) => (e.children ? e.children.filter(visible) : [e])));
}

// the dashboard is its own page only; every other entry takes the pages below it (lib/sidebar pathLen)
const matches = (path: string, to: string) => pathLen(path, to, to === '/') > 0;

/** The menu entry (and its section, and its group) a path belongs to: the longest matching prefix. */
export function findNav(sections: NavSection[], path: string): { section: NavSection; item: NavEntry; group?: NavEntry } | null {
  let best: { section: NavSection; item: NavEntry; group?: NavEntry; len: number } | null = null;
  for (const section of sections) {
    for (const top of section.items) {
      for (const [item, group] of top.children ? top.children.map((c) => [c, top] as const) : [[top, undefined] as const]) {
        for (const p of [item.to, ...(item.also ?? [])]) {
          if (matches(path, p) && (!best || p.length > best.len)) best = { section, item, group, len: p.length };
        }
      }
    }
  }
  return best;
}
