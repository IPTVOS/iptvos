import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { useNavigate } from 'react-router';
import { CornerDownLeft, Moon, Plus, Search, Sun, Tv, User, ShieldAlert } from 'lucide-react';
import { useAuth } from '../../lib/auth';
import { areaOfRoute } from '../../lib/permissions';
import { useI18n } from '../../lib/i18n';
import { useTheme } from '../../lib/theme';
import { useStreams, useUsers } from '../../lib/queries';
import { cn, Kbd } from '../ui';
import { resellerNav, staffNav, useVisible, visiblePages } from './nav';

interface Item { id: string; group: string; label: string; hint?: string; icon: ReactNode; run: () => void }

const FOCUSABLE = 'button:not([disabled]),input:not([disabled]),[tabindex]:not([tabindex="-1"])';

/** Ctrl/⌘+K quick switcher: pages, actions, users and channels. */
export function CommandPalette({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n();
  const { resolved, setPref } = useTheme();
  const nav = useNavigate();
  const { isStaff, canSee, admin, can } = useAuth();
  const visible = useVisible();
  const [q, setQ] = useState('');
  // lines and channels load once something is searched, not with every page
  const searching = open && q.trim() !== '';
  const users = useUsers({ enabled: searching && canSee('/lines'), live: false });
  const streams = useStreams(isStaff && searching && canSee('/channels'));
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
    const go = (to: string) => () => { nav(to); onClose(); };
    // The same pages as the sidebar: groups opened up, hidden entries left out.
    const pages: Item[] = visiblePages(isStaff ? staffNav : resellerNav, visible).map((e) => ({
      id: 'p-' + e.to, group: t('admin.cmd_pages'), icon: e.icon, run: go(e.to),
      label: e.label.includes('.') ? t(e.label) : e.label,
    }));
    const base: Item[] = [
      ...pages,
      // a section of the Settings page that was a page of its own
      ...(isStaff && canSee('/settings') ? [{ id: 'p-security', group: t('admin.cmd_pages'), label: t('admin.nav_security'), icon: <ShieldAlert />, run: go('/settings#protection') }] : []),
      // every "+" of the menu (New line, New channel, New bouquet, …), where one may write
      ...visiblePages(isStaff ? staffNav : resellerNav, visible).flatMap((e) => (e.add && can(areaOfRoute(e.to), 'write')
        ? [{ id: 'a-' + e.to, group: t('admin.cmd_actions'), label: t(e.add.label), icon: <Plus />, run: go(e.add.to) }] : [])),
      {
        id: 'a-theme', group: t('admin.cmd_actions'), label: t('admin.toggle_theme'), icon: resolved === 'dark' ? <Sun /> : <Moon />,
        run: () => { setPref(resolved === 'dark' ? 'light' : 'dark'); onClose(); },
      },
    ];
    const needle = q.trim().toLowerCase();
    if (!needle) return base;
    const match = (s: string) => s.toLowerCase().includes(needle);
    const userItems: Item[] = (users.data ?? []).filter((u) => match(u.username)).slice(0, 6).map((u) => ({
      id: `u-${u.id}`, group: t('admin.cmd_lines'), label: u.username, icon: <User />, run: go(`/lines/${u.id}/edit`),
    }));
    const chanItems: Item[] = (streams.data ?? []).filter((s) => match(`${s.name} ${s.stream_slug}`)).slice(0, 6).map((s) => ({
      id: `c-${s.id}`, group: t('admin.cmd_channels'), label: s.name, hint: s.stream_slug, icon: <Tv />, run: go(`/channels/${s.id}`),
    }));
    return [...base.filter((i) => match(i.label)), ...userItems, ...chanItems];
  }, [q, t, nav, onClose, users.data, streams.data, resolved, setPref, isStaff, can, canSee, visible, admin?.role]);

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
                  {it.hint && <code className="text-xs text-muted">{it.hint}</code>}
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
