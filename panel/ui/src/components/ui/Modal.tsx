import { useEffect, useId, useRef, type FormEvent, type KeyboardEvent, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { X } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Button } from './Button';

// Open modals, innermost last: Escape closes only the top one.
const stack: symbol[] = [];

const FOCUSABLE = 'a[href],button:not([disabled]),input:not([disabled]):not([type=hidden]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex="-1"])';

/**
 * Centered dialog for create/edit forms and details (the page stays visible behind it).
 * Renders a <form>; `onSubmit` fires on Enter or the primary footer button.
 * `width` is the maximum width; long content scrolls inside the body, header and footer stay.
 */
export function Modal({ open, onClose, title, description, children, footer, onSubmit, onInvalid, width = 560 }: {
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  description?: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
  onSubmit?: (e: FormEvent) => void;
  /** a submit stopped by a field marked aria-invalid (the field has the focus) */
  onInvalid?: () => void;
  width?: number;
}) {
  const { t } = useI18n();
  const panel = useRef<HTMLFormElement>(null);
  const titleId = useId();
  // Callers pass an inline onClose; held in a ref so a parent re-render (a refetch on window
  // focus, a poll) does not re-run the effect below and pull the focus back to the first field.
  const close = useRef(onClose);
  close.current = onClose;

  useEffect(() => {
    if (!open) return;
    const me = Symbol('modal');
    stack.push(me);
    const onKey = (e: globalThis.KeyboardEvent) => { if (e.key === 'Escape' && stack[stack.length - 1] === me) { e.stopPropagation(); close.current(); } };
    document.addEventListener('keydown', onKey);
    const prev = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    const back = document.activeElement as HTMLElement | null;
    // Focus the first editable field, else the panel itself.
    requestAnimationFrame(() => (panel.current?.querySelector<HTMLElement>('input:not([disabled]):not([type=hidden]),select,textarea') ?? panel.current)?.focus());
    return () => {
      stack.splice(stack.indexOf(me), 1);
      document.removeEventListener('keydown', onKey);
      document.body.style.overflow = prev;
      back?.focus?.();
    };
  }, [open]);

  // Tab stays inside the dialog; ⌘/Ctrl+Enter submits it from anywhere – a textarea too –
  // unless its submit button is off.
  const onKeyDown = (e: KeyboardEvent<HTMLFormElement>) => {
    if (e.key === 'Enter' && (e.metaKey || e.ctrlKey) && onSubmit && panel.current?.contains(e.target as Node)) {
      e.preventDefault();
      e.stopPropagation();
      const button = panel.current.querySelector<HTMLButtonElement>('footer button[type=submit]');
      if (!button?.disabled) panel.current.requestSubmit(button ?? undefined);
      return;
    }
    if (e.key !== 'Tab' || !panel.current) return;
    const els = Array.from(panel.current.querySelectorAll<HTMLElement>(FOCUSABLE)).filter((el) => el.offsetParent !== null);
    if (els.length === 0) { e.preventDefault(); panel.current.focus(); return; }
    const first = els[0], last = els[els.length - 1];
    const active = document.activeElement;
    if (e.shiftKey && (active === first || active === panel.current)) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && active === last) { e.preventDefault(); first.focus(); }
  };

  if (!open) return null;
  return createPortal(
    <div className="fixed inset-0 z-40 flex items-end justify-center sm:items-center sm:p-6">
      <div className="animate-fade absolute inset-0 bg-[var(--overlay)]" onClick={onClose} />
      <form
        ref={panel}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        onKeyDown={onKeyDown}
        onSubmit={(e) => {
          e.preventDefault(); e.stopPropagation();
          // a field marked invalid (a mistyped amount) is not sent as empty: the cursor goes there
          const bad = panel.current?.querySelector<HTMLElement>('[aria-invalid="true"]');
          if (bad && onSubmit) { bad.focus(); onInvalid?.(); return; }
          onSubmit?.(e);
        }}
        noValidate
        style={{ maxWidth: `${width}px` }}
        className="animate-pop relative flex max-h-[92dvh] w-full flex-col overflow-hidden rounded-t-xl border border-border bg-surface shadow-pop outline-none sm:max-h-[calc(100dvh-3rem)] sm:rounded-xl"
      >
        <header className="flex items-start gap-3 border-b border-border px-5 py-4">
          <div className="min-w-0 flex-1">
            <h2 id={titleId} className="text-base font-semibold text-text">{title}</h2>
            {description && <p className="mt-0.5 text-[13px] text-muted">{description}</p>}
          </div>
          <Button variant="ghost" size="icon-sm" onClick={onClose} aria-label={t('ui.close')} icon={<X />} />
        </header>
        <div className="min-h-0 flex-1 space-y-5 overflow-y-auto p-5">{children}</div>
        {footer && <footer className="flex flex-wrap justify-end gap-2 border-t border-border bg-surface-2 px-5 py-3">{footer}</footer>}
      </form>
    </div>,
    document.body,
  );
}
