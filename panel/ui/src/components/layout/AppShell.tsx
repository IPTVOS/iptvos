import { CoreCredit } from '../CoreCredit';
import { useEffect, useMemo, useState, type CSSProperties, type ReactNode } from 'react';
import { MaintenanceStrip } from '../status/Maintenance';
import { GroupNoticeStrip } from '../status/GroupNotice';
import { PANEL } from '../../lib/panel';
import { IdleGuard } from '../IdleGuard';
import { Link, NavLink, Outlet, useLocation, useNavigate } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { Activity, Coins, ExternalLink, LogOut, Menu as MenuIcon, Monitor, Moon, Plus, Search, Sun, UserCog } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { useTheme, type ThemePref } from '../../lib/theme';
import { useAuth } from '../../lib/auth';
import { useInbox, useStats } from '../../lib/queries';
import { useTicketCounts } from '../../lib/tickets';
import {
  accentClass, AlphaBadge, Avatar, PageBarSlot, PageTopSlot, BetaBadge, Button, buttonClass, cn, Kbd, Menu, NavTip, PageMetaContext, SidebarChevron, SidebarCollapse, SidebarDrawer, SidebarFrame, SidebarNav,
  SidebarToggle, SkipToContent, sidebarVars, Tabs, titleWhenCut, plainKey, useSidebar, useSidebarKey, type Accent, type PageMeta, type SidebarState,
} from '../ui';
import { areaOfRoute } from '../../lib/permissions';
import { findNav, resellerNav, staffNav, useVisible, WAITING, type NavEntry } from './nav';
import { PanelDiscord } from '../PanelDiscord';
import { CommandPalette } from './CommandPalette';
import { UpdateStrip, useUpdates } from '../../pages/Updates';
import { MovedStrip } from '../../pages/MoveMainPage';
import { BrandMark } from '../BrandMark';
import { LanguageMenu } from '../LanguageMenu';

// The panel's side menu. Its behaviour is components/ui/Sidebar.tsx (shared with the vendor's
// AdminShell): the full menu from 1024 px (folds to the icon rail, its edge drags between 240
// and 320 px), the icon rail from 768 px, a drawer on a phone; the sections fold; all of it
// remembered by the browser. A menu group stays one entry (its pages are tabs above the page).
// At the foot: what is new with the running version, the status page, the own account.

const rowBase = 'sb-focus group relative flex items-center rounded-md text-sm font-medium transition-colors [&_svg]:size-4';
const rowIdle = 'text-text-2 hover:bg-surface-2 hover:text-text';
// the page's entry: a filled row, bolder, a bar in the section's colour on the menu's edge (and aria-current)
const rowOn = 'bg-surface-3 font-semibold text-text';

function NavItem({ entry, accent, label, count, waiting, on, rail, touch }: { entry: NavEntry; accent: Accent; label: string; count?: number; /** the counter is work waiting (the rail's dot), not a total */ waiting?: boolean; on: boolean; rail: boolean; /** the drawer: rows a finger hits */ touch?: boolean }) {
  const { t } = useI18n();
  const { can } = useAuth();
  const bar = on && <span aria-hidden className={cn('absolute inset-y-1.5 w-[3px] rounded-r', rail ? '-left-2' : '-left-3', accentClass[accent].bar)} />;
  const icon = <span className={cn('transition-opacity', accentClass[accent].text, !on && 'opacity-80 group-hover:opacity-100')}>{entry.icon}</span>;
  if (rail) {
    return (
      <li>
        <NavTip text={count ? `${label} · ${count}` : label}>
          <Link to={entry.to} aria-current={on ? 'page' : undefined} aria-label={count ? `${label}: ${count}` : label} className={cn(rowBase, 'h-9 justify-center', on ? rowOn : rowIdle)}>
            {bar}{icon}
            {!!count && waiting && <span aria-hidden className={cn('absolute top-1 right-2 size-1.5 rounded-full', accentClass[accent].bar)} />}
          </Link>
        </NavTip>
      </li>
    );
  }
  // not in the drawer, where a finger would hit it unseen
  const add = entry.add && !touch && can(areaOfRoute(entry.to), 'write') ? entry.add : null;
  return (
    <li className="group/row relative">
      <Link to={entry.to} aria-current={on ? 'page' : undefined} className={cn(rowBase, 'gap-2.5 px-2.5 py-1.5', touch && 'min-h-10', on ? rowOn : rowIdle)}>
        {bar}{icon}
        <span className="min-w-0 flex-1 truncate" onMouseEnter={titleWhenCut}>{label}</span>
        {entry.beta && <BetaBadge />}
        {entry.alpha && <AlphaBadge />}
        {!!count && <span className={cn('tabular rounded-full px-1.5 text-xs font-medium', on ? accentClass[accent].chip : 'bg-surface-3 text-text-2')}>{count}</span>}
      </Link>
      {add && (
        // the entry's own "new": beside it on hover and on keyboard focus (it covers the counter meanwhile)
        <Link to={add.to} replace={on && add.to.includes('?')} aria-label={t(add.label)} title={t(add.label)}
          className="sb-focus pointer-events-none absolute top-1/2 right-1 grid size-6 -translate-y-1/2 place-items-center rounded-md border border-border bg-surface text-text-2 opacity-0 transition-opacity group-hover/row:pointer-events-auto group-hover/row:opacity-100 hover:text-text focus-visible:pointer-events-auto focus-visible:opacity-100 [&_svg]:size-3.5">
          <Plus />
        </Link>
      )}
    </li>
  );
}

function Sidebar({ menu, rail, drawer }: { menu: SidebarState; rail: boolean; drawer?: boolean }) {
  const { t } = useI18n();
  const { isStaff, admin, status, canSee, isOwner } = useAuth();
  const { pathname } = useLocation();
  // development build: the version we work towards, e.g. "1.0.0-beta.2-dev"
  const devVersion = isStaff && status?.version?.endsWith('-dev') ? status.version.slice(0, -4) : null;
  const version = isStaff ? devVersion ?? status?.version : undefined;
  const upd = useUpdates().data; // owner only
  const stats = useStats(isStaff);
  const inbox = useInbox(isStaff);
  const ib = inbox.data;
  const tickets = useTicketCounts(!!admin && canSee('/tickets')).data;
  // the open incidents for the menu count (staff with custom rights: only with the servers area)
  const incidents = useQuery({ queryKey: ['ops-incidents', 'open'], enabled: isStaff && canSee('/incidents'), refetchInterval: 60_000,
    queryFn: () => api<{ stats: { open: number } }>('GET', '/api/admin/ops-incidents') }).data;
  const s = stats.data;
  const counts: Record<NonNullable<NavEntry['count']>, number | undefined> = {
    connections: s?.connections,
    lines: s?.users.total,
    requests: ib?.requests,
    reports: ib?.reports,
    // Open tickets to answer, plus the answers from the tier above not read yet.
    tickets: tickets ? tickets.open + (isStaff ? 0 : tickets.answered) || undefined : undefined,
    incidents: incidents?.stats.open || undefined,
    // titles TMDB found nothing for, files a scan could not place: matched by hand
    nomatch_movies: ib?.nomatch_movies || undefined,
    nomatch_series: ib?.nomatch_series || undefined,
    nomatch_files: ib?.nomatch_files || undefined,
    // manual payments waiting for the team to confirm them
    orders: ib?.orders || undefined,
  };
  const sections = isStaff ? staffNav : resellerNav;
  const visible = useVisible();
  const hit = findNav(sections, pathname);
  // A group is one entry (its visible pages; a single one shows as itself).
  const flat = (e: NavEntry): NavEntry | null => {
    if (!e.children) return e;
    const kids = e.children.filter(visible);
    if (kids.length <= 1) return kids[0] ?? null;
    return { ...e, to: kids[0].to, also: kids.flatMap((k) => [k.to, ...(k.also ?? [])]) };
  };
  const countOf = (e: NavEntry) => (e.children ?? [e]).reduce((n, k) => n + (k.count ? counts[k.count] ?? 0 : 0), 0) || undefined;
  const waitingOf = (items: NavEntry[]) => items.flatMap((e) => e.children ?? [e]).reduce((n, k) => n + (k.count && WAITING.includes(k.count) ? counts[k.count] ?? 0 : 0), 0);
  // the page's entry: the one with the longest matching path (a group: any of its pages)
  const isOn = (top: NavEntry) => !!hit && (hit.group ? hit.group === top : !top.children && hit.item.to === top.to);
  const labelOf = (e: NavEntry) => (e.label.includes('.') ? t(e.label) : e.label);
  const slots = sections.flatMap((sec) => sec.items).filter((e) => e.slot && visible(e));
  const updates = slots.find((e) => e.slot === 'updates');
  const account = admin ? slots.find((e) => e.slot === 'account') : undefined;
  const statusPage = !isStaff || status?.status_page !== false;
  const available = isOwner && upd?.status.available ? t('admin.upd_available_title', { v: upd.status.latest ?? '' }) : '';
  const ids = `${menu.id}${drawer ? '-d' : ''}`; // the rail and the drawer can be in the page together
  const brandLabel = isStaff ? t('admin.admin_panel') : t('admin.reseller_panel');
  return (
    <div className="flex h-full min-h-0 flex-col">
      <Link to="/" aria-label={rail ? brandLabel : undefined} className={cn('sb-focus flex h-14 shrink-0 items-center gap-2.5', rail ? 'justify-center' : 'px-4', drawer && 'pr-14')}>
        <BrandMark markOnly={rail} suffix={<span className="shrink-0 rounded bg-surface-3 px-1.5 py-px text-[11px] font-medium text-muted">{brandLabel}</span>} />
      </Link>
      <SidebarNav label={t('ui.menu')} page={pathname} shape={drawer ? 'drawer' : menu.shape} className={cn('py-3', rail ? 'space-y-2 px-2' : 'space-y-4 px-3')}>
        {sections.map((sec, i) => {
          const items = sec.items.filter((e) => !e.slot && visible(e));
          const rows = items.map((top) => ({ top, e: flat(top) })).filter((x): x is { top: NavEntry; e: NavEntry } => !!x.e);
          if (!rows.length) return null;
          const list = (
            <ul className="space-y-0.5">
              {rows.map(({ top, e }) => <NavItem key={e.to} entry={e} accent={sec.accent} label={labelOf(e)} count={countOf(e)} waiting={waitingOf([top]) > 0} on={isOn(top)} rail={rail} touch={drawer} />)}
            </ul>
          );
          if (rail || !sec.label) return <div key={sec.label ?? i} className={cn(rail && i > 0 && 'border-t border-border pt-2')}>{list}</div>;
          const sid = `section:${sec.label}`;
          const here = hit?.section === sec && rows.some(({ top }) => isOn(top));
          const open = menu.isOpen(sid, here, true);
          const waiting = open ? 0 : waitingOf(items);
          return (
            <div key={sec.label} role="group" aria-labelledby={`${ids}-s${i}`}>
              <button type="button" id={`${ids}-s${i}`} aria-expanded={open} aria-controls={`${ids}-l${i}`} onClick={() => menu.toggle(sid, here)}
                className={cn('sb-focus mb-0.5 flex w-full items-center gap-1.5 rounded-md px-2.5 py-1 text-left text-[11px] font-semibold tracking-wide uppercase transition-colors hover:text-text', drawer && 'min-h-10',
                  here && !open ? 'text-text' : 'text-muted')}>
                <span aria-hidden className={cn('size-1.5 shrink-0 rounded-full', accentClass[sec.accent].bar)} />
                <span className="min-w-0 flex-1 truncate">{t(sec.label)}</span>
                {waiting > 0 && <span className={cn('tabular rounded-full px-1.5 text-xs font-medium tracking-normal', accentClass[sec.accent].chip)}>{waiting}</span>}
                <SidebarChevron open={open} />
              </button>
              {/* the wrapper clips what slides: it reaches the menu's edge, where the page's bar is */}
              <SidebarCollapse open={open} id={`${ids}-l${i}`} className="-mx-3" inner="px-3">{list}</SidebarCollapse>
            </div>
          );
        })}
      </SidebarNav>
      {/* the menu's foot (what is new, status page, own account) only in the phone's drawer: on wider screens
          the footer and the header's account menu carry them */}
      {drawer && (updates || statusPage || account) && (rail ? (
        <div className="flex shrink-0 flex-col items-center gap-1 border-t border-border px-2 py-2">
          {updates && (
            <NavTip text={[t(updates.label), version, available].filter(Boolean).join(' · ')} className="w-full">
              <Link to={updates.to} aria-label={[t(updates.label), version, available].filter(Boolean).join(': ')} aria-current={isOn(updates) ? 'page' : undefined}
                className={cn(rowBase, 'h-9 justify-center', isOn(updates) ? rowOn : 'text-muted hover:bg-surface-2 hover:text-text')}>
                {updates.icon}
                {available && <span aria-hidden className="absolute top-1 right-2 size-1.5 rounded-full bg-primary" />}
              </Link>
            </NavTip>
          )}
          {statusPage && (
            <NavTip text={t('admin.status_page_link')} className="w-full">
              <a href="/status" target="_blank" rel="noreferrer" aria-label={t('admin.status_page_link')} className={cn(rowBase, 'h-9 justify-center text-muted hover:bg-surface-2 hover:text-text')}><Activity /></a>
            </NavTip>
          )}
          {account && admin && (
            <NavTip text={`${admin.username} · ${t(account.label)}`}>
              <Link to={account.to} aria-label={`${admin.username}: ${t(account.label)}`} aria-current={isOn(account) ? 'page' : undefined} className="sb-focus mt-1 block rounded-full"><Avatar name={admin.username} size={32} /></Link>
            </NavTip>
          )}
        </div>
      ) : (
        <div className="shrink-0 space-y-0.5 border-t border-border px-3 py-2.5">
          {/* the slot for what is new: quiet, one click; the running version beside it, an update at hand under it */}
          {updates && (
            <Link to={updates.to} aria-current={isOn(updates) ? 'page' : undefined} title={devVersion ? t('admin.dev_build_hint') : undefined}
              className={cn(rowBase, 'gap-2.5 px-2.5 py-1.5 text-[13px]', drawer && 'min-h-10', isOn(updates) ? rowOn : 'text-muted hover:bg-surface-2 hover:text-text')}>
              {updates.icon}
              <span className="min-w-0 flex-1 truncate">{t(updates.label)}</span>
              {version && (
                <span className={cn('tabular shrink-0 rounded px-1.5 py-px font-mono text-[11px] font-medium', devVersion ? 'bg-warning-soft text-warning' : 'text-muted')}>
                  {devVersion && <span className="font-sans font-semibold">DEV </span>}{version}
                </span>
              )}
            </Link>
          )}
          {available && (
            <Link to="/" className={cn(rowBase, 'gap-2.5 px-2.5 py-1.5 text-[13px] text-primary hover:bg-primary-soft', drawer && 'min-h-10')}>
              <span aria-hidden className="grid size-4 place-items-center"><span className="size-1.5 rounded-full bg-primary" /></span>
              <span className="min-w-0 flex-1 truncate" onMouseEnter={titleWhenCut}>{available}</span>
            </Link>
          )}
          {statusPage && (
            <a href="/status" target="_blank" rel="noreferrer" className={cn(rowBase, 'gap-2.5 px-2.5 py-1.5 text-[13px] text-muted hover:bg-surface-2 hover:text-text', drawer && 'min-h-10')}>
              <Activity />
              <span className="min-w-0 flex-1 truncate">{t('admin.status_page_link')}</span>
              <ExternalLink aria-hidden className="!size-3" />
            </a>
          )}
          {account && admin && (
            <Link to={account.to} aria-current={isOn(account) ? 'page' : undefined} title={t(account.label)}
              className={cn(rowBase, 'mt-1.5 gap-2.5 px-2 py-1.5', drawer && 'min-h-10', isOn(account) ? rowOn : 'bg-surface-2 text-text hover:bg-surface-3')}>
              <Avatar name={admin.username} />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-[13px] font-medium text-text">{admin.username}</span>
                <span className="block truncate text-[11px] font-normal text-muted">{t(`admin.role_${admin.role}`)}</span>
              </span>
            </Link>
          )}
        </div>
      ))}
    </div>
  );
}

export function AppShell() {
  const { t } = useI18n();
  const { pref, setPref } = useTheme();
  const { logout, admin, isReseller, isStaff, impersonator, endImpersonation, idle, can } = useAuth();
  const nav = useNavigate();
  // Language choice is also stored on the admin profile (used for e-mails).
  const saveLang = (c: string) => {
    api('PATCH', '/api/auth/me', { lang_preference: c }).catch(() => {});
  };
  const [palette, setPalette] = useState(false);
  // the bottom dock (page bar + footer) and its height (--bb-h)
  const [dock, setDock] = useState<HTMLDivElement | null>(null);
  const [barSlot, setBarSlot] = useState<HTMLDivElement | null>(null);
  const [dockH, setDockH] = useState(0);
  useEffect(() => {
    if (!dock) return;
    const ro = new ResizeObserver(() => setDockH(dock.offsetHeight));
    ro.observe(dock);
    return () => ro.disconnect();
  }, [dock]);
  // the top dock (header + a page's top bar) and its height (--th-h): sticky table heads stop under it
  const [topDock, setTopDock] = useState<HTMLDivElement | null>(null);
  const [topSlot, setTopSlot] = useState<HTMLDivElement | null>(null);
  const [topH, setTopH] = useState(56);
  useEffect(() => {
    if (!topDock) return;
    const ro = new ResizeObserver(() => setTopH(topDock.offsetHeight));
    ro.observe(topDock);
    return () => ro.disconnect();
  }, [topDock]);
  const loc = useLocation();
  // the side menu: its shape by the window's width, its width, what is folded (components/ui/Sidebar)
  const menu = useSidebar({ prefix: `${PANEL.kind}.sidebar`, defaultWidth: 240, page: loc.pathname });
  useSidebarKey(menu);
  // Icon, colour and section of the current page's menu entry (PageHeader, CardHeader).
  const pageMeta = useMemo<PageMeta>(() => {
    const hit = findNav(isStaff ? staffNav : resellerNav, loc.pathname);
    if (!hit) return { accent: 'blue' };
    return { icon: hit.item.icon, accent: hit.section.accent, section: hit.section.label ? t(hit.section.label) : undefined, beta: !!(hit.item.beta || hit.group?.beta), alpha: !!(hit.item.alpha || hit.group?.alpha) };
  }, [loc.pathname, isStaff, t]);
  // Pages of a menu group: tabs above the page to switch between them.
  const visible = useVisible();
  const groupTabs = useMemo(() => {
    const hit = findNav(isStaff ? staffNav : resellerNav, loc.pathname);
    const kids = hit?.group?.children?.filter(visible) ?? [];
    return kids.length > 1 && hit ? { value: hit.item.to, kids } : null;
  }, [loc.pathname, isStaff, visible]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); setPalette((p) => !p); }
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, []);
  // N on a list whose menu entry has a "+": the same "new" – not while typing or with a dialog open
  useEffect(() => {
    const hit = findNav(isStaff ? staffNav : resellerNav, loc.pathname);
    const add = hit?.item.add;
    if (!add || hit.item.to !== loc.pathname || !can(areaOfRoute(hit.item.to), 'write')) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.code !== 'KeyN' || e.shiftKey || e.repeat || !plainKey(e)) return;
      e.preventDefault();
      // on its own list: no second history entry (the page drops ?new=1 again)
      nav(add.to, { replace: add.to.startsWith(loc.pathname + '?') });
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [loc.pathname, isStaff, can, nav]);

  const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);
  const themeIcon = pref === 'dark' ? <Moon /> : pref === 'system' ? <Monitor /> : <Sun />;
  const themes: { v: ThemePref; icon: ReactNode }[] = [
    { v: 'light', icon: <Sun /> }, { v: 'dark', icon: <Moon /> }, { v: 'system', icon: <Monitor /> },
  ];

  return (
    <div className="min-h-full" style={{ ...sidebarVars(menu), '--bb-h': `${dockH}px`, '--th-h': `${topH}px` } as CSSProperties}>
      <SkipToContent label={t('ui.skip_to_content')} />
      <SidebarFrame state={menu} resizeLabel={t('ui.sidebar_width')} resizeHint={t('ui.sidebar_width_hint')}>
        <Sidebar menu={menu} rail={menu.rail} />
      </SidebarFrame>
      <SidebarDrawer state={menu} label={t('ui.menu')} closeLabel={t('ui.close')}>
        <Sidebar menu={menu} rail={false} drawer />
      </SidebarDrawer>

      <div className={cn('flex min-h-screen min-w-0 flex-col pl-(--sb-w)', !menu.dragging && 'motion-safe:transition-[padding] motion-safe:duration-150')}>
        {impersonator && admin && (
          <div role="status" className="flex flex-wrap items-center justify-center gap-x-3 gap-y-1 bg-warning px-4 py-1.5 text-center text-sm font-medium text-warning-fg">
            <span>{t('admin.impersonating_banner', { name: admin.username, by: impersonator.username })}</span>
            <button type="button" onClick={() => endImpersonation()} className="rounded-full bg-black/85 px-3 py-0.5 text-xs font-semibold text-white hover:bg-black">
              {t('admin.impersonate_end')}
            </button>
          </div>
        )}
        {/* the top dock: the app header and, under it, a page's top bar (PageTopBar); its height is --th-h */}
        <div ref={setTopDock} className="sticky top-0 z-30">
        <header className="flex h-14 shrink-0 items-center gap-2 border-b border-border bg-surface/90 px-4 backdrop-blur lg:px-6">
          <Button variant="ghost" size="icon-sm" className="lg:hidden" onClick={() => menu.setDrawer(true)} icon={<MenuIcon />} aria-label={t('ui.menu')} aria-haspopup="dialog" aria-expanded={menu.drawer} />
          <SidebarToggle state={menu} expand={t('ui.sidebar_expand')} collapse={t('ui.sidebar_collapse')} />
          <button
            type="button"
            onClick={() => setPalette(true)}
            aria-label={t('admin.search')}
            className="flex h-9 w-9 shrink-0 items-center justify-center gap-2 rounded-md border border-border-strong bg-surface-2 text-sm text-muted transition-colors hover:border-primary/40 sm:w-full sm:max-w-sm sm:shrink sm:justify-start sm:px-3"
          >
            <Search className="size-4 shrink-0" />
            <span className="hidden min-w-0 flex-1 truncate text-left sm:block">{t('admin.search')}</span>
            <span className="hidden sm:inline-flex"><Kbd>{isMac ? '⌘' : 'Ctrl'} K</Kbd></span>
          </button>
          <div className="flex-1" />
          {isReseller && admin && (
            <button type="button" onClick={() => nav('/account')} title={t('admin.col_credits')}
              className="tabular inline-flex h-8 shrink-0 items-center gap-1.5 rounded-full border border-border bg-surface-2 px-3 text-sm font-medium text-text hover:border-primary/40">
              <Coins className="size-4 text-warning" />{admin.credits}
            </button>
          )}
          <IdleGuard info={idle} touchPath="/api/auth/touch" storageKey={PANEL.kind} signOut={() => { logout(); }} />
          <LanguageMenu compact onChange={saveLang} />
          <Menu
            label={t('admin.theme')}
            trigger={(p) => <Button variant="ghost" size="icon-sm" icon={themeIcon} aria-label={t('admin.theme')} {...p} />}
            items={themes.map((x) => ({ label: t(`admin.theme_${x.v}`), icon: x.icon, onSelect: () => setPref(x.v), checked: pref === x.v }))}
          />
          <span className="hidden sm:contents">
            <a href="/account/player" target="_blank" rel="noreferrer" className={buttonClass({ variant: 'ghost', size: 'sm' })}>
              <ExternalLink />{t('admin.open_player')}
            </a>
          </span>
          {admin && (
            <Menu
              label={admin.username}
              trigger={(p) => (
                <button type="button" {...p} className="ml-1 flex items-center gap-2 rounded-full p-0.5 pr-2 hover:bg-surface-3">
                  <Avatar name={admin.username} />
                  <span className="hidden text-sm font-medium lg:inline">{admin.username}</span>
                </button>
              )}
              items={[
                { label: <span className="block"><span className="block font-medium">{admin.username}</span><span className="block text-xs text-muted">{admin.email} · {t(`admin.role_${admin.role}`)}</span></span>, icon: <UserCog />, onSelect: () => nav('/account') },
                'separator',
                { label: impersonator ? t('admin.impersonate_end') : t('admin.sign_out'), icon: <LogOut />, onSelect: () => { logout(); } },
              ]}
            />
          )}
        </header>
        <div ref={setTopSlot} />
        </div>
        <main id="main-content" tabIndex={-1} className="relative flex-1 pb-(--bb-h) outline-none">
          <div className="mx-auto w-full max-w-[1600px] px-4 py-6 lg:px-8 lg:py-8">
            <MovedStrip />
            {!loc.pathname.endsWith('/maintenance') && <UpdateStrip />}
            <MaintenanceStrip className="mb-5" reseller={isReseller} />
            {isReseller && <GroupNoticeStrip className="mb-5" />}
            <PageMetaContext.Provider value={pageMeta}>
              {groupTabs && (
                <Tabs<string> value={groupTabs.value} onChange={(to) => nav(to)} className="mb-5"
                  items={groupTabs.kids.map((k) => ({ value: k.to, label: t(k.label), icon: k.icon }))} />
              )}
              <PageTopSlot.Provider value={topSlot}>
                <PageBarSlot.Provider value={barSlot}>
                  <Outlet />
                </PageBarSlot.Provider>
              </PageTopSlot.Provider>
            </PageMetaContext.Provider>
          </div>
        </main>
        {/* the bottom dock, always in view: a page's bar (FormBar, PageBar) above the footer; its height is
            --bb-h, so the content, toasts, bulk bars and docked sheets end above it */}
        <div ref={setDock} className="fixed right-0 bottom-0 left-(--sb-w) z-30">
          <div ref={setBarSlot} />
          <Footer />
        </div>
      </div>
      <CommandPalette open={palette} onClose={() => setPalette(false)} />
    </div>
  );
}

/** Page footer: product and version (with the update at hand), quick links, the search shortcut. */
function Footer() {
  const { t } = useI18n();
  const { isStaff, admin, canSee } = useAuth();
  const { status: info } = useAuth();
  const upd = useUpdates().data; // owner only
  const year = new Date().getFullYear();
  const dev = !!info?.version && /-dev$/.test(info.version);
  return (
    <footer className="border-t border-border bg-surface">
      {/* Stack the credit on small screens and keep it independent of the server name. */}
      <div className="grid min-h-10 w-full grid-cols-1 items-center gap-2 px-4 py-2 text-xs text-muted sm:grid-cols-[minmax(0,1fr)_auto] md:grid-cols-[minmax(0,auto)_minmax(0,1fr)_auto] md:gap-4 lg:px-8">
        <div className="flex min-w-0 items-center gap-2 whitespace-nowrap">
          <span className="truncate">© {year} {info?.server_name || 'IPTVOS'}</span>
          {isStaff && info?.version && (
            <NavLink to="/whats-new" title={t('admin.nav_whats_new')}
              className={cn('inline-flex items-center gap-1.5 rounded-md border px-1.5 py-0.5 font-mono tabular transition-colors hover:border-border-strong hover:text-text', dev ? 'border-warning/40 bg-warning/10 text-warning' : 'border-border bg-surface')}>
              {dev && <span className="font-sans font-semibold">DEV</span>}{info.version}
            </NavLink>
          )}
          {isStaff && upd?.status.available && (
            <NavLink to="/" className="inline-flex items-center gap-1.5 rounded-md bg-primary-soft px-1.5 py-0.5 font-medium text-primary hover:underline">
              <span className="relative flex size-1.5"><span className="absolute inline-flex size-full animate-ping rounded-full bg-primary opacity-75" /><span className="relative inline-flex size-1.5 rounded-full bg-primary" /></span>
              {t('admin.upd_available_title', { v: upd.status.latest ?? '' })}
            </NavLink>
          )}
        </div>
        <nav aria-label={t('ui.footer_links')} className="hidden min-w-0 items-center justify-center gap-x-4 overflow-hidden whitespace-nowrap md:flex">
          {isStaff && !info?.version && <NavLink to="/whats-new" className="hover:text-text">{t('admin.nav_whats_new')}</NavLink>}
          {(!isStaff || info?.status_page !== false) && <a href="/status" target="_blank" rel="noreferrer" className="hover:text-text">{t('admin.status_page_link')}</a>}
          {isStaff && canSee("/servers") && <NavLink to="/servers" className="hover:text-text">{t('admin.nav_servers')}</NavLink>}
          {admin && <NavLink to="/account" className="hover:text-text">{t('admin.account_title')}</NavLink>}
          <PanelDiscord className="inline-flex items-center gap-1.5 hover:text-text" />
        </nav>
        <div className="flex items-center gap-3 sm:justify-end">
          <CoreCredit />
          <span className="hidden items-center gap-1.5 lg:inline-flex"><Kbd>{navigator.platform.includes('Mac') ? '⌘K' : 'Ctrl K'}</Kbd>{t('admin.search')}</span>
        </div>
      </div>
    </footer>
  );
}
