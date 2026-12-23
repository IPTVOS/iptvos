import type { ReactNode } from 'react';
import type { Level } from '../../lib/viz';
import { cn } from './cn';

/**
 * A metric in a table cell or a card (docs/design.md › MetricCell): the figure on the first line (tabular figures,
 * emphasis by weight: medium, semibold from the warn level), its context on the second in muted 12 px ("of 200",
 * "1 Gbit/s"), an optional mark under or beside it (a CapacityBar). Fixed widths come from the column, so a live
 * update never moves its neighbours; the figure fades in once when it changes (`animateKey`), not with reduced motion.
 */
export function MetricCell({ value, sub, mark, level = 'ok', align = 'left', animateKey, className }: {
  value: ReactNode; sub?: ReactNode; mark?: ReactNode; level?: Level; align?: 'left' | 'right';
  /** the value as text: when it changes the figure fades in */
  animateKey?: string | number; className?: string;
}) {
  return (
    <div className={cn('flex min-w-0 flex-col gap-1', align === 'right' && 'items-end text-right', className)}>
      <span key={animateKey} className={cn('tabular leading-5', animateKey !== undefined && 'animate-value', level === 'warn' || level === 'crit' ? 'font-semibold text-text' : level === 'none' ? 'text-muted' : 'font-medium text-text')}>{value}</span>
      {mark && <span className="w-full">{mark}</span>}
      {sub != null && sub !== '' && <span className="tabular truncate text-xs leading-4 text-muted">{sub}</span>}
    </div>
  );
}
