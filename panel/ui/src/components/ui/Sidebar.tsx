import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent as ReactKeyboardEvent, type MouseEvent as ReactMouseEvent, type PointerEvent as ReactPointerEvent, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { ChevronRight, PanelLeftClose, PanelLeftOpen, X } from 'lucide-react';
import { Button } from './Button';
import { cn } from './cn';
import { typing } from './ListKeys';
import {
  SIDEBAR_MAX, SIDEBAR_MIN, SIDEBAR_RAIL, dragWidth, groupOpen, navStep, resizeKey, storedFlag, storedList, storedWidth, toggleIn, trapStep, type Stored,
} from '../../lib/sidebar';

// The side menu's frame, shared by the two shells (the vendor's AdminShell: dark; the panel's
// AppShell: light, a colour per section). The shells keep their entries and their look; what a
// side menu does is here:
//   * three shapes by the window's width: the full menu (from 1024 px; folds to the icon rail by
//     hand), the icon rail (768–1023 px, always) and the drawer (below 768 px, and behind the
//     menu button wherever the rail is forced);
//   * the width by dragging the edge (lib/sidebar's limits; arrow keys on the handle, a double
//     click for the default), the rail and the folded sub-menus and sections – remembered by
//     the browser;
//   * the keys: arrows / Home / End move between the entries, Tab stays in the open drawer,
//     Escape closes it and the focus goes back to where it was, "[" folds the menu to the rail;
//   * the page's entry in sight after a load and after every change of page.
// The rules themselves (limits, what is stored, which sub-menu is open) are lib/sidebar.ts.

function useStored<T>(key: string, { read, show }: Stored<T>): [T, (v: T) => void] {
  const [v, setV] = useState<T>(() => { try { return read(localStorage.getItem(key)); } catch { return read(null); } });
  const set = useCallback((next: T) => {
    setV(next);
    try { const s = show(next); if (s === null) localStorage.removeItem(key); else localStorage.setItem(key, s); } catch { /* a convenience only */ }
  }, [key, show]);
  return [v, set];
}

function useMedia(query: string) {
  const [on, setOn] = useState(() => typeof window !== 'undefined' && window.matchMedia(query).matches);
  useEffect(() => {
    const mq = window.matchMedia(query);
    const change = () => setOn(mq.matches);
    change();
    mq.addEventListener('change', change);
    return () => mq.removeEventListener('change', change);
  }, [query]);
  return on;
}

export type SidebarShape = 'full' | 'rail' | 'drawer';

export interface SidebarState {
  /** what the window's width and the member's choice make of the menu */
  shape: SidebarShape;
  /** the menu shows icons only (the rail) */
  rail: boolean;
  /** folded to the rail by hand (the full shape only; remembered) */
  collapsed: boolean;
  setCollapsed: (v: boolean) => void;
  /** the full menu's width in px, and the default */
  width: number;
  defaultWidth: number;
  setWidth: (px: number) => void;
  /** the px the page keeps free on its left */
  offset: number;
  /** a sub-menu or a section: open? (see lib/sidebar groupOpen) */
  isOpen: (id: string, here: boolean, openByDefault?: boolean) => boolean;
  toggle: (id: string, here: boolean) => void;
  /** the phone's drawer */
  drawer: boolean;
  setDrawer: (v: boolean) => void;
  /** the id of the menu's element (aria-controls of the buttons that fold it) */
  id: string;
  /** the edge is being dragged: no width transition meanwhile */
  dragging: boolean;
  setDragging: (v: boolean) => void;
}

/**
 * The menu's state. `prefix` names its keys in the browser's storage (`<prefix>.icons`, `.width`,
 * `.open`); `page` is the current path – a sub-menu folded by hand on its own page is open again
 * on the next one.
 */
export function useSidebar({ prefix, defaultWidth, page }: { prefix: string; defaultWidth: number; page: string }): SidebarState {
  const wide = useMedia('(min-width: 1024px)');
  const mid = useMedia('(min-width: 768px)');
  const [collapsed, setCollapsed] = useStored(`${prefix}.icons`, storedFlag);
  const widthStore = useMemo(() => storedWidth(defaultWidth), [defaultWidth]);
  const [width, setWidth] = useStored(`${prefix}.width`, widthStore);
  const [toggled, setToggled] = useStored(`${prefix}.open`, storedList);
  const [foldedHere, setFoldedHere] = useState<string[]>([]);
  const [drawer, setDrawer] = useState(false);
  const [dragging, setDragging] = useState(false);
  useEffect(() => { setFoldedHere([]); setDrawer(false); }, [page]);
  const shape: SidebarShape = wide ? (collapsed ? 'rail' : 'full') : mid ? 'rail' : 'drawer';
  useEffect(() => { if (wide) setDrawer(false); }, [wide]);
  const isOpen = useCallback((id: string, here: boolean, openByDefault?: boolean) => groupOpen({ here, foldedHere: foldedHere.includes(id), openByDefault, toggled: toggled.includes(id) }), [foldedHere, toggled]);
  const toggle = useCallback((id: string, here: boolean) => {
    if (here) setFoldedHere((l) => toggleIn(l, id)); else setToggled(toggleIn(toggled, id));
  }, [toggled, setToggled]);
  return {
    shape, rail: shape === 'rail', collapsed, setCollapsed, width, defaultWidth, setWidth,
    offset: shape === 'drawer' ? 0 : shape === 'rail' ? SIDEBAR_RAIL : width,
    isOpen, toggle, drawer, setDrawer, id: `${prefix.replace(/\W+/g, '-')}-menu`, dragging, setDragging,
  };
}

/** The style the shell's root carries: `--sb-w`, the px the menu takes (fixed bars of the pages read it too). */
export const sidebarVars = (s: SidebarState) => ({ '--sb-w': `${s.offset}px` }) as CSSProperties;

/**
 * "[" folds the menu to the rail and back (not while typing, not with a dialog or a menu open).
 * Many keyboards type "[" with AltGr (Turkish, German, French, Spanish), which the browser
 * reports as Ctrl+Alt: that pair is let through, Ctrl or Alt alone is not.
 */
export function useSidebarKey(s: SidebarState) {
  const { shape, collapsed, setCollapsed } = s;
  useEffect(() => {
    if (shape === 'drawer' || (shape === 'rail' && !collapsed)) return; // the rail the width forces cannot be unfolded
    const on = (e: KeyboardEvent) => {
      if (e.key !== '[' || e.metaKey || e.ctrlKey !== e.altKey || e.defaultPrevented || typing(e) || document.querySelector('[role="dialog"],[role="menu"]')) return;
      e.preventDefault();
      setCollapsed(!collapsed);
    };
    window.addEventListener('keydown', on);
    return () => window.removeEventListener('keydown', on);
  }, [shape, collapsed, setCollapsed]);
}

/** The top bar's button that folds the menu to the rail (the full shape only: the rail a narrow window forces has the menu button). */
export function SidebarToggle({ state, expand, collapse, className }: { state: SidebarState; expand: string; collapse: string; className?: string }) {
  const label = state.collapsed ? expand : collapse;
  return (
    <Button variant="ghost" size="icon-sm" className={cn('max-lg:hidden', className)} onClick={() => state.setCollapsed(!state.collapsed)}
      icon={state.collapsed ? <PanelLeftOpen /> : <PanelLeftClose />} aria-label={label} title={`${label} ( [ )`} aria-expanded={!state.collapsed} aria-controls={state.id} />
  );
}

const FOCUSABLE = 'a[href],button:not([disabled]),input:not([disabled]),[tabindex]:not([tabindex="-1"])';
/** What the keys can reach in a box: shown, not in a folded part. */
function reachable(box: HTMLElement, selector = FOCUSABLE) {
  return [...box.querySelectorAll<HTMLElement>(selector)].filter((el) => !el.closest('[inert]') && el.getClientRects().length > 0);
}

/**
 * The fixed menu beside the page (the full menu or the rail). The header, the entries and the
 * footer are the shell's; the edge that resizes it is here.
 */
export function SidebarFrame({ state, resizeLabel, resizeHint, dark, top, className, children }: {
  state: SidebarState; /** the handle's name and its tooltip */ resizeLabel: string; resizeHint: string;
  /** a menu that is dark in both themes */ dark?: boolean; /** px a bar above the menu takes (the vendor's top bar) */ top?: number; className?: string; children: ReactNode;
}) {
  if (state.shape === 'drawer') return null;
  return (
    <aside id={state.id} data-theme={dark ? 'dark' : undefined} data-sidebar={state.shape} style={{ width: state.offset, top }}
      className={cn('fixed inset-y-0 left-0 z-30 flex flex-col border-r border-border bg-surface text-text', !state.dragging && 'motion-safe:transition-[width] motion-safe:duration-150', className)}>
      {children}
      {state.shape === 'full' && <SidebarResizer state={state} label={resizeLabel} hint={resizeHint} />}
    </aside>
  );
}

/** The menu's right edge: drag it, or focus it and use the arrow keys; a double click (or Enter) is the default width. */
function SidebarResizer({ state, label, hint }: { state: SidebarState; label: string; hint: string }) {
  const { width, defaultWidth, setWidth, setDragging } = state;
  const start = useRef<{ x: number; w: number } | null>(null);
  const down = (e: ReactPointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    e.currentTarget.setPointerCapture?.(e.pointerId);
    start.current = { x: e.clientX, w: width };
    setDragging(true);
  };
  const move = (e: ReactPointerEvent<HTMLDivElement>) => { if (start.current) setWidth(dragWidth(start.current.w, start.current.x, e.clientX)); };
  const up = () => { start.current = null; setDragging(false); };
  const key = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    const next = resizeKey(e.key, width, defaultWidth);
    if (next === null) return;
    e.preventDefault();
    setWidth(next);
  };
  // while dragging: no text selection, the resize cursor everywhere
  useEffect(() => {
    if (!state.dragging) return;
    const { userSelect, cursor } = document.body.style;
    document.body.style.userSelect = 'none'; document.body.style.cursor = 'col-resize';
    return () => { document.body.style.userSelect = userSelect; document.body.style.cursor = cursor; };
  }, [state.dragging]);
  return (
    <div role="separator" aria-orientation="vertical" aria-label={label} title={hint} tabIndex={0}
      aria-valuenow={width} aria-valuemin={SIDEBAR_MIN} aria-valuemax={SIDEBAR_MAX} aria-controls={state.id}
      onPointerDown={down} onPointerMove={move} onPointerUp={up} onPointerCancel={up} onDoubleClick={() => setWidth(defaultWidth)} onKeyDown={key}
      className={cn('sb-focus group/resize absolute inset-y-0 -right-1 z-10 w-2 cursor-col-resize touch-none', state.dragging && 'is-dragging')}>
      <span className="absolute inset-y-0 left-1/2 w-0.5 -translate-x-1/2 bg-primary opacity-0 transition-opacity group-hover/resize:opacity-100 group-focus-visible/resize:opacity-100 group-[.is-dragging]/resize:opacity-100" />
    </div>
  );
}

/**
 * The menu as a drawer over the page (a phone; a tablet's menu button): the focus moves in and
 * stays in, Escape and the backdrop close it, the focus returns to where it was, the page behind
 * does not scroll.
 */
export function SidebarDrawer({ state, label, closeLabel, dark, className, children }: {
  state: SidebarState; label: string; closeLabel: string; dark?: boolean; className?: string; children: ReactNode;
}) {
  const { setDrawer } = state;
  const close = useCallback(() => setDrawer(false), [setDrawer]);
  return <SidebarOverlay open={state.drawer && state.shape !== 'full'} onClose={close} label={label} closeLabel={closeLabel} dark={dark} className={className}>{children}</SidebarOverlay>;
}

/**
 * A menu over the page with the drawer's manners (focus in and held, Escape, the backdrop, focus
 * back, no scrolling behind): from the left (the drawer) or from the bottom (`side="bottom"`: a
 * phone's sheet, as high as its content; it stands on the shell's bottom bar (`--bb-h`), which
 * stays in reach under it).
 */
export function SidebarOverlay({ open, onClose: close, side = 'left', label, closeLabel, dark, className, children }: {
  open: boolean; onClose: () => void; side?: 'left' | 'bottom'; label: string; closeLabel: string; dark?: boolean; className?: string; children: ReactNode;
}) {
  const box = useRef<HTMLElement>(null);
  useEffect(() => {
    if (!open) return;
    const back = document.activeElement as HTMLElement | null;
    const { overflow } = document.body.style;
    document.body.style.overflow = 'hidden';
    const raf = requestAnimationFrame(() => {
      const el = box.current; if (!el) return;
      // the page's entry, unless it sits in a part folded by hand (inert: it would not take the focus)
      (reachable(el, 'nav [aria-current="page"]')[0] ?? reachable(el)[0])?.focus({ preventScroll: true });
    });
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        if (box.current?.querySelector('[role="menu"]')) return; // a menu open inside the drawer closes first (its own Escape)
        e.stopPropagation(); close(); return;
      }
      if (e.key !== 'Tab' || !box.current) return;
      const items = reachable(box.current);
      const next = trapStep(items.indexOf(document.activeElement as HTMLElement), items.length, e.shiftKey);
      if (next !== null) { e.preventDefault(); items[next]?.focus(); }
    };
    document.addEventListener('keydown', onKey, true);
    return () => { cancelAnimationFrame(raf); document.removeEventListener('keydown', onKey, true); document.body.style.overflow = overflow; back?.focus?.(); };
  }, [open, close]);
  if (!open) return null;
  return createPortal(
    <div className={cn('fixed inset-0 z-40', side === 'bottom' && 'bottom-[var(--bb-h,0px)] flex items-end')}>
      <div className="animate-fade absolute inset-0 bg-[var(--overlay)]" onClick={close} />
      {/* a tap on any link closes it – the page's own entry too, where the path does not change */}
      <aside ref={box} data-theme={dark ? 'dark' : undefined} data-sidebar={side === 'bottom' ? 'sheet' : 'drawer'} role="dialog" aria-modal="true" aria-label={label}
        onClick={(e) => { if ((e.target as HTMLElement).closest('a[href]')) close(); }}
        className={cn('relative flex flex-col border-border bg-surface text-text shadow-pop',
          side === 'bottom' ? 'animate-sheet-up max-h-[calc(100%-1rem)] w-full rounded-t-2xl border-t' : 'animate-drawer-left h-full w-72 max-w-[85vw] border-r', className)}>
        <Button variant="ghost" size="icon" className="sb-focus absolute top-3 right-2.5 z-10 h-10 w-10" onClick={close} icon={<X />} aria-label={closeLabel} />
        {children}
      </aside>
    </div>,
    document.body,
  );
}

/**
 * The list of entries: a labelled landmark that scrolls between the menu's header and footer.
 * Arrow keys, Home and End move the focus between the entries (Tab still walks them all); the
 * page's entry (`aria-current="page"`) is brought in sight when the page or the menu's shape changes.
 */
export function SidebarNav({ label, page, shape, className, children }: { label: string; page: string; shape: SidebarShape; className?: string; children: ReactNode }) {
  const ref = useRef<HTMLElement>(null);
  const first = useRef(true);
  useLayoutEffect(() => {
    const nav = ref.current; if (!nav) return;
    const show = (center: boolean) => {
      const el = nav.querySelector<HTMLElement>('[aria-current="page"]'); if (!el) return;
      const r = el.getBoundingClientRect(), n = nav.getBoundingClientRect();
      if (r.top >= n.top + 4 && r.bottom <= n.bottom - 4) return;
      nav.scrollTop += center ? r.top - n.top - (n.height - r.height) / 2 : r.top < n.top + 4 ? r.top - n.top - 8 : r.bottom - n.bottom + 8;
    };
    show(first.current);
    first.current = false;
    // a sub-menu that opens for the page takes a moment to unfold
    const t = setTimeout(() => show(false), 240);
    return () => clearTimeout(t);
  }, [page, shape]);
  const onKeyDown = (e: ReactKeyboardEvent<HTMLElement>) => {
    if (e.altKey || e.ctrlKey || e.metaKey || !ref.current) return;
    const items = reachable(ref.current, 'a[href],button:not([disabled])');
    const next = navStep(e.key, items.indexOf(e.target as HTMLElement), items.length);
    if (next === null) return;
    e.preventDefault();
    items[next]?.focus();
  };
  return <nav ref={ref} aria-label={label} onKeyDown={onKeyDown} className={cn('scroll-thin min-h-0 flex-1 overflow-x-hidden overflow-y-auto overscroll-contain', className)}>{children}</nav>;
}

/** A part that folds: its height slides (not with reduced motion); folded, the keys and screen readers pass it by. */
export function SidebarCollapse({ open, id, className, inner, children }: { open: boolean; id?: string; className?: string; /** classes of the box that clips while it slides */ inner?: string; children: ReactNode }) {
  return (
    <div id={id} inert={!open} className={cn('grid motion-safe:transition-[grid-template-rows,opacity] motion-safe:duration-200 motion-safe:ease-out', open ? 'grid-rows-[1fr] opacity-100' : 'grid-rows-[0fr] opacity-0', className)}>
      <div className={cn('min-h-0 overflow-hidden', inner)}>{children}</div>
    </div>
  );
}

/** The chevron of a part that folds. */
export function SidebarChevron({ open, className }: { open: boolean; className?: string }) {
  return <ChevronRight aria-hidden className={cn('!size-3.5 shrink-0 text-muted motion-safe:transition-transform motion-safe:duration-200', open && 'rotate-90', className)} />;
}

/**
 * A tooltip to the right of an entry of the rail (the menu scrolls, so it is fixed to the window):
 * on hover and on keyboard focus, gone with Escape. The entry carries the same words as its
 * aria-label; the tooltip is for the eyes.
 */
export function NavTip({ text, children, className }: { text: string; children: ReactNode; className?: string }) {
  const [at, setAt] = useState<{ top: number; left: number } | null>(null);
  const ref = useRef<HTMLDivElement>(null);
  const show = () => { const r = ref.current?.getBoundingClientRect(); if (r) setAt({ top: r.top + r.height / 2, left: r.right + 8 }); };
  const hide = () => setAt(null);
  return (
    <div ref={ref} className={className} onMouseEnter={show} onMouseLeave={hide} onFocus={show} onBlur={hide} onKeyDown={(e) => { if (e.key === 'Escape') hide(); }}>
      {children}
      {at && createPortal(
        <span role="tooltip" style={{ top: at.top, left: at.left }}
          className="animate-fade pointer-events-none fixed z-50 -translate-y-1/2 rounded-lg bg-text px-2.5 py-1 text-xs font-medium whitespace-nowrap text-surface shadow-pop">{text}</span>,
        document.body)}
    </div>
  );
}

/**
 * The first stop of the Tab key: past the menu, straight to the page (shown only while it has the
 * focus). The shell's <main> carries the id and tabIndex={-1}.
 */
export function SkipToContent({ label, target = 'main-content' }: { label: string; target?: string }) {
  return (
    <a href={`#${target}`} onClick={(e) => { e.preventDefault(); document.getElementById(target)?.focus(); }}
      className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-[60] focus:rounded-md focus:bg-primary focus:px-3 focus:py-2 focus:text-sm focus:font-medium focus:text-primary-fg focus:shadow-pop">{label}</a>
  );
}

/** onMouseEnter of an entry's label: a title only where the text is cut off (a narrow menu). */
export function titleWhenCut(e: ReactMouseEvent<HTMLElement>) {
  const el = e.currentTarget;
  if (el.scrollWidth > el.clientWidth + 1) el.title = el.textContent ?? ''; else el.removeAttribute('title');
}
