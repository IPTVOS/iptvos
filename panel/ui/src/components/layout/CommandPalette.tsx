import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { createPortal } from 'react-dom';
import { useLocation, useNavigate } from 'react-router';
import { Clapperboard, CornerDownLeft, Download, History, Moon, Plus, RotateCw, Search, Settings, ShieldAlert, Sun, Tv, User, Users } from 'lucide-react';
import { useAuth } from '../../lib/auth';
import { areaOfRoute } from '../../lib/permissions';
import { useI18n } from '../../lib/i18n';
import { useTheme } from '../../lib/theme';
import { api } from '../../lib/api';
import { readPref, writePref } from '../../lib/browserPref';
import { viewersOf } from '../../lib/channelStatus';
import type { EngineStates } from '../../lib/engineStatus';
import { addRecent, MAX_RECENT, parseRecent, restartQuery } from '../../lib/palette';
import { useAccounts, searchLines, useSearchTitles, useStreams } from '../../lib/queries';
import { useTicketMeta } from '../../lib/tickets';
import { isResellerRole, type Stream } from '../../lib/types';
import { accountRightsPath } from '../../pages/resellers/AccountRightsPage';
import { useStartOutcome, type ControlResult } from '../../pages/StartReasons';
import { findSettings, useSettingsSections } from '../../pages/settingsSections';
import { cn, Kbd, useConfirm, useToast } from '../ui';
import { findNav, resellerNav, staffNav, useVisible, visiblePages } from './nav';

interface Item { id: string; group: string; label: string; hint?: string; icon: ReactNode; run: () => void }

const FOCUSABLE = 'button:not([disabled]),input:not([disabled]),[tabindex]:not([tabindex="-1"])';

/** Restarts a channel as its list does: asks first when somebody watches, then says how the start went. */
function useRestartChannel() {
  const { t } = useI18n();
  const qc = useQueryClient();
  const confirm = useConfirm();
  const toast = useToast();
  const outcome = useStartOutcome();
  return useCallback(async (s: Stream) => {
    try {
      const states = await api<EngineStates>('GET', '/api/admin/engine/states');
      const n = viewersOf({ engine: states.channels?.[s.id], live: undefined });
      if (n > 0 && !(await confirm({ title: t('admin.ctl_restart_title', { name: s.name }), description: t('admin.ctl_restart_desc', { n }),
        confirmLabel: t('admin.ctl_restart'), cancelLabel: t('admin.cancel'), danger: true }))) return;
      toast(t('admin.ctl_done_restart', { name: s.name }));
      outcome(s.name, await api<ControlResult>('POST', `/api/admin/streams/${s.id}/control`, { action: 'restart', wait: true }));
    } catch (e) { toast((e as Error).message, 'error'); }
    for (const k of ['streams', 'stats', 'stream-health', 'engine-states']) void qc.invalidateQueries({ queryKey: [k] });
  }, [t, qc, confirm, toast, outcome]);
}

/** The pages this account opened last, in this browser: menu pages by visiting them, others when the search opens them. */
function useRecentPages() {
  const { admin, isStaff } = useAuth();
  const { t } = useI18n();
  const { pathname } = useLocation();
  const key = `recent.${admin?.id ?? 0}`;
  const add = useCallback((to: string, label: string) => writePref(key, JSON.stringify(addRecent(parseRecent(readPref(key)), { to, label }))), [key]);
  useEffect(() => {
    const e = findNav(isStaff ? staffNav : resellerNav, pathname)?.item;
    if (e && e.to === pathname) add(e.to, e.label); // the label's key: shown in the language of then
  }, [pathname, isStaff, add]);
  const read = useCallback(() => parseRecent(readPref(key)).filter((r) => r.to !== pathname).slice(0, MAX_RECENT)
    .map((r) => ({ ...r, label: findNav(isStaff ? staffNav : resellerNav, r.to)?.item.to === r.to && r.label.includes('.') ? t(r.label) : r.label })), [key, pathname, isStaff, t]);
  return useMemo(() => ({ add, read }), [add, read]);
}

/** A text that changes only when typing pauses (the titles are searched on the server). */
function useSettled(v: string, ms = 200) {
  const [s, setS] = useState(v);
  useEffect(() => { const id = setTimeout(() => setS(v), ms); return () => clearTimeout(id); }, [v, ms]);
  return s;
}

/**
 * Ctrl/⌘+K: pages, actions, settings, lines, channels (also "restart <channel>"), titles and
 * accounts – what the account may see; with nothing typed the pages opened last come first.
 */
export function CommandPalette({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n();
  const { resolved, setPref } = useTheme();
  const nav = useNavigate();
  const { isStaff, canSee, admin, can, hasSubs } = useAuth();
  const visible = useVisible();
  const [q, setQ] = useState('');
  // lines and channels load once something is searched, not with every page
  const searching = open && q.trim() !== '';
  const streams = useStreams(isStaff && searching && canSee('/channels'));
  const accounts = useAccounts(searching && canSee(isStaff ? '/resellers' : '/accounts') && (isStaff || hasSubs));
  const titleQ = useSettled(q.trim());
  const users = useQuery({ queryKey: ['users', 'search', titleQ], queryFn: () => searchLines(titleQ, 6), enabled: searching && titleQ !== '' && canSee('/lines'), placeholderData: keepPreviousData });
  const titlesOn = isStaff && searching && titleQ.length >= 2 && canSee('/movies');
  const movies = useSearchTitles('movie', titleQ, titlesOn);
  const series = useSearchTitles('series', titleQ, titlesOn);
  const ticketMeta = useTicketMeta(open && canSee('/tickets'));
  const sections = useSettingsSections();
  const recent = useRecentPages();
  const restart = useRestartChannel();
  const [active, setActive] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLDivElement>(null);

  // Focus moves into the search field and back to where it was when the palette closes.
  useEffect(() => {
    if (!open) return;
    setQ(''); setActive(0);
    const back = document.activeElement as HTMLElement | null;
    requestAnimationFrame(() => input.current?.focus());
    return () => back?.focus?.();
  }, [open]);

  const items = useMemo<Item[]>(() => {
    const go = (to: string, state?: unknown) => () => { nav(to, { state }); onClose(); };
    // a page of its own (a line, a channel, a title …): also among the recent ones next time
    const open_ = (to: string, label: string) => () => { recent.add(to, label); nav(to); onClose(); };
    const menu = isStaff ? staffNav : resellerNav;
    // The same pages as the sidebar: groups opened up, hidden entries left out.
    const entries = visiblePages(menu, visible);
    const pages: Item[] = [
      ...entries.map((e) => ({
        id: 'p-' + e.to, group: t('admin.cmd_pages'), icon: e.icon, run: go(e.to),
        label: e.label.includes('.') ? t(e.label) : e.label,
      })),
      // a section of the Settings page that was a page of its own
      ...(isStaff && canSee('/settings') ? [{ id: 'p-security', group: t('admin.cmd_pages'), label: t('admin.nav_security'), icon: <ShieldAlert />, run: go('/settings#protection') }] : []),
    ];
    const meta = ticketMeta.data;
    const mayTicket = can('support', 'write') && canSee('/tickets') && (isStaff ? (meta?.top_resellers ?? []).length > 0 : !!meta?.escalate_to || (admin?.role === 'reseller' && !admin.parent_id));
    const actions: Item[] = [
      // every "+" of the menu (New line, New channel, New bouquet, …), where one may write
      ...entries.flatMap((e) => (e.add && can(areaOfRoute(e.to), 'write')
        ? [{ id: 'a-' + e.to, group: t('admin.cmd_actions'), label: t(e.add.label), icon: <Plus />, run: go(e.add.to) }] : [])),
      ...(isStaff && can('channels', 'write') ? [{ id: 'a-import', group: t('admin.cmd_actions'), label: t('admin.import_m3u'), icon: <Download />, run: go('/import') }] : []),
      ...(mayTicket ? [{ id: 'a-ticket', group: t('admin.cmd_actions'), label: t('admin.tk_new'), icon: <Plus />, run: go('/tickets/new') }] : []),
      {
        id: 'a-theme', group: t('admin.cmd_actions'), label: t('admin.toggle_theme'), icon: resolved === 'dark' ? <Sun /> : <Moon />,
        run: () => { setPref(resolved === 'dark' ? 'light' : 'dark'); onClose(); },
      },
    ];
    const needle = q.trim().toLowerCase();
    if (!needle) {
      const icons = new Map(entries.map((e) => [e.to, e.icon]));
      return [
        ...recent.read().filter((r) => icons.has(r.to) || (canSee(r.to) && findNav(menu, r.to)?.item.to !== r.to))
          .map((r) => ({ id: 'r-' + r.to, group: t('admin.cmd_recent'), label: r.label, icon: icons.get(r.to) ?? <History />, run: go(r.to) })),
        ...actions, ...pages,
      ];
    }
    const match = (x: string) => x.toLowerCase().includes(needle);
    const mayRestart = isStaff && can('channels', 'write');
    const restartItem = (c: Stream): Item => ({
      id: `x-${c.id}`, group: t('admin.cmd_channels'), label: t('admin.cmd_restart', { name: c.name }), icon: <RotateCw />, run: () => { onClose(); void restart(c); },
    });
    const channel = (x: string) => (streams.data ?? []).filter((c) => `${c.name} ${c.stream_slug}`.toLowerCase().includes(x));
    const live = (c: Stream) => c.stream_type === 'live' && c.enabled;
    const wanted = mayRestart ? restartQuery(q, t('admin.ctl_restart')) : null;
    if (wanted) return channel(wanted).filter(live).slice(0, 8).map(restartItem);
    const userItems: Item[] = (titleQ === q.trim() && !users.isPlaceholderData ? users.data ?? [] : []).map((u) => ({
      id: `u-${u.id}`, group: t('admin.cmd_lines'), label: u.username, hint: u.macs[0] || u.customer_email || undefined, icon: <User />, run: open_(`/lines/${u.id}/edit`, u.username),
    }));
    const found = channel(needle).slice(0, 6);
    const chanItems: Item[] = [
      ...found.map((s) => ({ id: `c-${s.id}`, group: t('admin.cmd_channels'), label: s.name, hint: s.stream_slug, icon: <Tv />, run: open_(`/channels/${s.id}`, s.name) })),
      ...(mayRestart ? found.filter(live).slice(0, 3).map(restartItem) : []),
    ];
    const titleItems: Item[] = titlesOn ? [...(movies.data ?? []).slice(0, 5), ...(series.data ?? []).slice(0, 5)].map((x) => ({
      id: `t-${x.id}`, group: t('admin.cmd_titles'), label: x.year ? `${x.title} (${x.year})` : x.title, hint: t(x.kind === 'movie' ? 'admin.nav_movies' : 'admin.nav_series'),
      icon: x.kind === 'movie' ? <Clapperboard /> : <Tv />, run: open_(`/${x.kind === 'movie' ? 'movies' : 'series'}/${x.id}`, x.title),
    })) : [];
    const accountItems: Item[] = (accounts.data ?? []).filter((a) => isResellerRole(a.role) && a.id !== admin?.id && match(`${a.username} ${a.company ?? ''}`)).slice(0, 6).map((a) => ({
      id: `k-${a.id}`, group: t('admin.cmd_accounts'), label: a.username, hint: a.company || undefined, icon: <Users />, run: open_(accountRightsPath(a.id, isStaff), a.username),
    }));
    const settingItems: Item[] = isStaff && canSee('/settings') ? findSettings(q, sections.shown, sections.label, t, 8).map((h) => ({
      id: `s-${h.s}-${h.l}`, group: t('admin.nav_settings'), label: h.label, hint: h.l ? sections.label(h.s) : undefined, icon: <Settings />, run: go(`/settings#${h.s}`, h.l ? { setting: h.label } : undefined),
    })) : [];
    return [...pages.filter((i) => match(i.label)), ...actions.filter((i) => match(i.label)), ...userItems, ...chanItems, ...titleItems, ...accountItems, ...settingItems];
  }, [q, t, nav, onClose, users.data, users.isPlaceholderData, titleQ, streams.data, accounts.data, movies.data, series.data, titlesOn, ticketMeta.data, sections, recent, restart, resolved, setPref, isStaff, can, canSee, visible, admin]);

  useEffect(() => { setActive(0); }, [q]);
  useEffect(() => {
    list.current?.querySelector<HTMLElement>(`[data-idx="${active}"]`)?.scrollIntoView({ block: 'nearest' });
  }, [active]);

  if (!open) return null;

  const onKey = (e: React.KeyboardEvent) => {
    if (e.key === 'ArrowDown') { e.preventDefault(); setActive((a) => Math.min(items.length - 1, a + 1)); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); setActive((a) => Math.max(0, a - 1)); }
    else if (e.key === 'Enter') { e.preventDefault(); items[active]?.run(); }
    else if (e.key === 'Escape') onClose();
    else if (e.key === 'Tab' && panel.current) {
      // Tab stays inside the dialog.
      const els = Array.from(panel.current.querySelectorAll<HTMLElement>(FOCUSABLE));
      if (els.length === 0) return;
      const first = els[0], last = els[els.length - 1];
      if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
      else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
    }
  };

  let lastGroup = '';
  const optionId = (i: number) => `cmd-opt-${i}`;
  return createPortal(
    <div className="fixed inset-0 z-50 flex items-start justify-center px-4 pt-[12vh]">
      <div className="animate-fade absolute inset-0 bg-[var(--overlay)]" onClick={onClose} />
      <div ref={panel} role="dialog" aria-modal="true" aria-label={t('admin.search')} className="animate-pop relative w-full max-w-xl overflow-hidden rounded-xl border border-border bg-surface shadow-pop" onKeyDown={onKey}>
        <div className="flex items-center gap-3 border-b border-border px-4">
          <Search className="size-4 text-muted" />
          <input
            ref={input}
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder={t('admin.cmd_placeholder')}
            role="combobox"
            aria-expanded="true"
            aria-controls="cmd-list"
            aria-autocomplete="list"
            aria-activedescendant={items[active] ? optionId(active) : undefined}
            className="h-12 flex-1 bg-transparent text-[15px] text-text outline-none placeholder:text-muted"
          />
          <Kbd>Esc</Kbd>
        </div>
        <div ref={list} id="cmd-list" role="listbox" aria-label={t('admin.search')} className="max-h-[50vh] overflow-y-auto p-1.5">
          {items.length === 0 && <p className="px-3 py-8 text-center text-sm text-muted">{t('admin.cmd_empty')}</p>}
          {items.map((it, i) => {
            const header = it.group !== lastGroup ? (lastGroup = it.group) : null;
            return (
              <div key={it.id}>
                {header && <div className="px-2.5 pt-2.5 pb-1 text-[11px] font-semibold tracking-wide text-muted uppercase">{header}</div>}
                <button
                  type="button"
                  id={optionId(i)}
                  role="option"
                  aria-selected={i === active}
                  tabIndex={-1}
                  data-idx={i}
                  onMouseMove={() => setActive(i)}
                  onClick={it.run}
                  className={cn(
                    'flex w-full items-center gap-3 rounded-md px-2.5 py-2 text-left text-sm [&_svg]:size-4',
                    i === active ? 'bg-primary-soft text-text' : 'text-text-2',
                  )}
                >
                  <span className={i === active ? 'text-primary' : 'text-muted'}>{it.icon}</span>
                  <span className="flex-1 truncate">{it.label}</span>
                  {it.hint && <span className="max-w-40 shrink-0 truncate text-xs text-muted">{it.hint}</span>}
                  {i === active && <CornerDownLeft className="text-muted" />}
                </button>
              </div>
            );
          })}
        </div>
        <div className="flex gap-4 border-t border-border bg-surface-2 px-4 py-2 text-xs text-muted">
          <span className="inline-flex items-center gap-1.5"><Kbd>↑</Kbd><Kbd>↓</Kbd>{t('admin.cmd_navigate')}</span>
          <span className="inline-flex items-center gap-1.5"><Kbd>↵</Kbd>{t('admin.cmd_select')}</span>
        </div>
      </div>
    </div>,
    document.body,
  );
}
