import { Children, cloneElement, Fragment, isValidElement, useSyncExternalStore, type ReactNode } from 'react';
import { Link } from 'react-router';
import { ChevronRight } from 'lucide-react';
import { cn } from './cn';
import { IconChip, usePageMeta, type Accent } from './Accent';

export function Card({ children, className }: { children: ReactNode; className?: string }) {
  // min-w-0: in a grid or flex row the card shrinks with the screen instead of its widest table or chart.
  // --card-shadow: a skin's lift of the cards off the page (styles.css .staff-skin); none elsewhere
  // ("0 0 #0000", as Tailwind's shadow-none: `none` is not valid inside the box-shadow list it builds).
  // flex column: a CardFooter / CardActions sits at the foot when the card is stretched to its row (#149)
  return <section className={cn('flex min-w-0 flex-col rounded-lg border border-border bg-surface shadow-[var(--card-shadow,0_0_#0000)]', className)}>{children}</section>;
}

/**
 * Card title row. `icon` shows a tinted icon (colour of the page's menu section unless `accent` is set).
 * `link`: where the whole of what the card shows a part of is ("View all"), right of the title.
 */
export function CardHeader({ title, description, actions, link, icon, accent, className }: {
  title: ReactNode; description?: ReactNode; actions?: ReactNode; icon?: ReactNode; accent?: Accent; className?: string;
  /** "View all" by default */
  link?: { to: string; label?: ReactNode };
}) {
  const page = usePageMeta();
  return (
    <header className={cn('flex flex-wrap items-start gap-3 border-b border-border px-5 py-3.5', className)}>
      {icon && <IconChip icon={icon} accent={accent ?? page.accent} />}
      {/* min-w-48: on a phone the actions wrap below a description instead of squeezing it */}
      <div className={cn('min-w-48 flex-1', icon && !description && 'self-center')}>
        <h3 className="text-sm font-semibold text-text">{title}</h3>
        {description && <p className="mt-0.5 text-[13px] text-muted">{description}</p>}
      </div>
      {(actions || link) && (
        // centred on the title (and its description); without an icon -my-1.5 keeps a small button beside the
        // title from making this header higher than one without (#149)
        <div className={cn('flex max-w-full flex-wrap items-center gap-2 self-center', !icon && actions && 'sm:-my-1.5')}>
          {actions}
          {link && <Link to={link.to} className="inline-flex items-center gap-0.5 rounded text-[13px] font-medium text-primary hover:underline">{link.label ?? 'View all'}<ChevronRight className="size-3.5" aria-hidden /></Link>}
        </div>
      )}
    </header>
  );
}

/** One inner spacing for every card (#149): 20 px on all sides. A card that needs other padding says so
 *  (`p-0`, `py-3`, `pt-0` …): the default of that side then steps back, so the two never fight over the same edge. */
export function CardBody({ children, className }: { children: ReactNode; className?: string }) {
  const own = className ?? '';
  const has = (re: string) => new RegExp(`(^|\\s)(${re})-`).test(own);
  return <div className={cn(!has('p|px|pl') && 'pl-5', !has('p|px|pr') && 'pr-5', !has('p|py|pt') && 'pt-5', !has('p|py|pb') && 'pb-5', className)}>{children}</div>;
}

export function CardFooter({ children, className }: { children: ReactNode; className?: string }) {
  return <footer className={cn('mt-auto border-t border-border px-5 py-3 text-[13px] text-muted', className)}>{children}</footer>;
}

/** A card's own Save (and the buttons beside it), right-aligned at the card's foot (#149): in a row of
 *  equal-height cards every card's Save stands on the same line, not under its last field. */
export function CardActions({ children, className }: { children: ReactNode; className?: string }) {
  return <footer className={cn('mt-auto flex flex-wrap items-center justify-end gap-2 border-t border-border px-5 py-3', className)}>{children}</footer>;
}

/** Marks a child of CardGrid that spans the whole width (for card components that cannot take `col-span-full`). */
export function Wide({ children }: { children: ReactNode }) {
  return <>{children}</>;
}

const mq = (q: string) => (typeof window !== 'undefined' ? window.matchMedia(q) : null);
const XL = mq('(min-width: 1280px)'), LG = mq('(min-width: 1024px)'), XXL = mq('(min-width: 1536px)');
const subscribe = (cb: () => void) => {
  [XL, LG, XXL].forEach((m) => m?.addEventListener('change', cb));
  return () => [XL, LG, XXL].forEach((m) => m?.removeEventListener('change', cb));
};

/** Columns of a CardGrid at the current width (1 on small screens). */
function useColumns(cols: 1 | 2 | 3): number {
  return useSyncExternalStore(subscribe, () => (cols === 3 ? (XXL?.matches ? 3 : LG?.matches ? 2 : 1) : cols === 2 && XL?.matches ? 2 : 1), () => 1);
}

/**
 * Page content grid: cards side by side on wide screens so pages use the full
 * width. `cols` is the column count on wide screens. The cards of one row start
 * on the same line and end on the same line (#149: boxes the same size and
 * aligned): every card stretches to the row's highest; a card that renders nothing leaves no hole. A child with
 * `col-span-full` (or wrapped in <Wide>) spans the whole width. The cards keep
 * one parent while the width changes, so they never lose their state.
 */
export function CardGrid({ children, cols = 2, className }: { children: ReactNode; cols?: 1 | 2 | 3; className?: string }) {
  const n = useColumns(cols);
  const wide = (c: ReactNode) => isValidElement(c) && (c.type === Wide || String((c.props as { className?: string }).className ?? '').includes('col-span-full'));
  return (
    <div className={cn('grid items-stretch gap-5', className)} style={{ gridTemplateColumns: `repeat(${n}, minmax(0, 1fr))` }}>
      {cards(children).map((c) => (
        <div key={isValidElement(c) ? c.key : undefined} style={{ gridColumn: wide(c) ? '1 / -1' : undefined }} className="flex min-w-0 flex-col empty:hidden [&>*]:flex-1">{c}</div>
      ))}
    </div>
  );
}

// The cards of a grid: fragments (`{cond && <>…</>}`) are opened, so every card
// gets its own cell and gap instead of stacking inside one.
function cards(children: ReactNode): ReactNode[] {
  return Children.toArray(children).flatMap((c) =>
    isValidElement(c) && c.type === Fragment
      ? cards((c.props as { children?: ReactNode }).children).map((n) => (isValidElement(n) ? cloneElement(n, { key: `${c.key}/${n.key}` }) : n))
      : [c]);
}
