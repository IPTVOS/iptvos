import { createContext, useContext, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { cn } from './cn';

/**
 * The shell's bottom dock (AppShell): the page's bar sits here, right above the fixed footer, as wide as
 * the content column. Without a shell (a page shown on its own) the bar sticks to the bottom of the page.
 */
export const PageBarSlot = createContext<HTMLElement | null>(null);

/**
 * A page's bottom bar (the save bar of a form, a page's own actions): one place and one look on every page.
 * Its content lines up with the page's content (same width and side padding).
 */
export function PageBar({ children, className, label }: { children: ReactNode; className?: string; label?: string }) {
  const slot = useContext(PageBarSlot);
  const inner = (
    <div role={label ? 'region' : undefined} aria-label={label} className="border-t border-border bg-surface/95 backdrop-blur">
      <div className={cn('mx-auto flex w-full max-w-[1600px] flex-wrap items-center gap-2 px-4 py-2.5 lg:px-8', className)}>{children}</div>
    </div>
  );
  if (slot) return createPortal(inner, slot);
  return <div className="sticky bottom-[var(--bb-h,0px)] z-20 -mx-4 mt-6 lg:-mx-8">{inner}</div>;
}

/** The shell's top dock: right under the app header, sticky with it, as wide as the content column. */
export const PageTopSlot = createContext<HTMLElement | null>(null);

/**
 * A page's top bar (an edit page's name, its actions and section jumps): the counterpart of PageBar, drawn in
 * the shell's top dock so it spans the whole content column like the save bar below; its content lines up with
 * the page's content. Buttons in it are not inside the page's <form>: give a submit button `form`.
 */
export function PageTopBar({ children, className }: { children: ReactNode; className?: string }) {
  const slot = useContext(PageTopSlot);
  const inner = (
    <div className="border-b border-border bg-surface/95 backdrop-blur">
      <div className={cn('mx-auto w-full max-w-[1600px]', className)}>{children}</div>
    </div>
  );
  if (slot) return createPortal(inner, slot);
  return <div className="sticky top-14 z-20 -mx-4 -mt-6 mb-4 lg:-mx-8 lg:-mt-8">{inner}</div>;
}
