import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { Ellipsis } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Button } from './Button';
import { cn } from './cn';

export interface MenuItem {
  label: ReactNode;
  icon?: ReactNode;
  onSelect: () => void;
  danger?: boolean;
  checked?: boolean;
}

/**
 * Popover menu. Default trigger is a "…" icon button (row actions).
 * Clicks inside never bubble to a clickable table row.
 */
export function Menu({ items, trigger, label, align = 'end' }: {
  items: (MenuItem | 'separator')[];
  trigger?: (props: { onClick: () => void; 'aria-expanded': boolean }) => ReactNode;
  label?: string;
  align?: 'start' | 'end';
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [pos, setPos] = useState<{ top: number; left: number; maxHeight?: number }>({ top: 0, left: 0 });
  const anchor = useRef<HTMLSpanElement>(null);
  const pop = useRef<HTMLDivElement>(null);
  const back = useRef<HTMLElement | null>(null);

  useLayoutEffect(() => {
    if (!open || !anchor.current || !pop.current) return;
    const r = anchor.current.getBoundingClientRect();
    const w = pop.current.offsetWidth, h = pop.current.scrollHeight;
    let left = align === 'end' ? r.right - w : r.left;
    left = Math.max(8, Math.min(left, innerWidth - w - 8));
    // Below the trigger when it fits, else on the side with more room; a long
    // menu stays inside the window and scrolls instead of running off it.
    const below = innerHeight - r.bottom - 12, above = r.top - 12;
    const up = h > below && above > below;
    const room = Math.max(120, up ? above : below);
    const height = Math.min(h, room);
    let top = up ? r.top - 4 - height : r.bottom + 4;
    top = Math.max(8, Math.min(top, innerHeight - height - 8));
    setPos({ top, left, maxHeight: room });
  }, [open, align]);

  useEffect(() => {
    if (!open) return;
    back.current = document.activeElement as HTMLElement | null;
    requestAnimationFrame(() => pop.current?.querySelector<HTMLElement>('[role=menuitem]')?.focus());
    const onDown = (e: MouseEvent) => {
      if (!pop.current?.contains(e.target as Node) && !anchor.current?.contains(e.target as Node)) setOpen(false);
    };
    // Capture phase: a Modal behind the menu listens for Escape too; only the menu closes.
    const onKey = (e: globalThis.KeyboardEvent) => { if (e.key === 'Escape') { e.stopPropagation(); setOpen(false); } };
    // the page scrolled: the menu would hang in the air – but not when the menu scrolls itself
    const onScroll = (e: Event) => { if (!pop.current?.contains(e.target as Node)) setOpen(false); };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey, true);
    window.addEventListener('scroll', onScroll, true);
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('keydown', onKey, true);
      window.removeEventListener('scroll', onScroll, true);
      back.current?.focus?.();
    };
  }, [open]);

  // Roving focus over the items.
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const els = Array.from(pop.current?.querySelectorAll<HTMLElement>('[role=menuitem]') ?? []);
    if (els.length === 0) return;
    const i = els.indexOf(document.activeElement as HTMLElement);
    let next = -1;
    if (e.key === 'ArrowDown') next = i < 0 || i >= els.length - 1 ? 0 : i + 1;
    else if (e.key === 'ArrowUp') next = i <= 0 ? els.length - 1 : i - 1;
    else if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = els.length - 1;
    else if (e.key === 'Tab') { setOpen(false); return; }
    if (next < 0) return;
    e.preventDefault();
    els[next].focus();
  };

  const toggle = () => setOpen((o) => !o);
  return (
    <span ref={anchor} className="inline-flex" onClick={(e) => e.stopPropagation()}>
      {trigger ? trigger({ onClick: toggle, 'aria-expanded': open }) : (
        <Button variant="ghost" size="icon-sm" aria-label={label ?? t('ui.actions')} aria-expanded={open} onClick={toggle} icon={<Ellipsis />} />
      )}
      {open && createPortal(
        <div
          ref={pop}
          role="menu"
          aria-label={label ?? t('ui.actions')}
          style={{ top: pos.top, left: pos.left, maxHeight: pos.maxHeight }}
          className="animate-pop fixed z-50 min-w-44 overflow-y-auto overscroll-contain rounded-lg border border-border bg-surface p-1 shadow-pop"
          onClick={(e) => e.stopPropagation()}
          onKeyDown={onKeyDown}
        >
          {items.map((it, i) =>
            it === 'separator' ? (
              <div key={i} role="separator" className="my-1 h-px bg-border" />
            ) : (
              <button
                key={i}
                type="button"
                role="menuitem"
                tabIndex={-1}
                onClick={() => { setOpen(false); it.onSelect(); }}
                className={cn(
                  'flex w-full items-center gap-2.5 rounded-md px-2.5 py-1.5 text-left text-sm [&_svg]:size-4 focus-visible:bg-surface-3',
                  it.danger ? 'text-danger hover:bg-danger-soft' : 'text-text hover:bg-surface-3',
                  it.checked && 'font-medium',
                )}
              >
                <span className={cn('text-muted', it.danger && 'text-danger')}>{it.icon}</span>
                <span className="flex-1">{it.label}</span>
                {it.checked && <span className="size-1.5 rounded-full bg-primary" />}
              </button>
            ),
          )}
        </div>,
        document.body,
      )}
    </span>
  );
}
