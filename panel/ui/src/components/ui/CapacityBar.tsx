import { USAGE, level, pct, type Thresholds } from '../../lib/viz';
import { cn } from './cn';

const fill = { none: 'bg-viz-none', ok: 'bg-viz-fill', warn: 'bg-viz-warn', crit: 'bg-viz-crit' } as const;

/**
 * A capacity bar (docs/design.md › CapacityBar): how much of a maximum is in use, a thin rounded bar on a track of the
 * fill's own colour, amber from 80 %, red from 95 %. Its figures stay in the text next to it (MetricCell's second line);
 * the bar only shows the share. No maximum (0): nothing is drawn – a share of "unlimited" means nothing.
 */
export function CapacityBar({ value, max, label, thresholds = USAGE, className, size = 'sm' }: {
  value: number | null | undefined; max: number | null | undefined;
  /** the meter's accessible name ("Network card") */
  label: string;
  thresholds?: Thresholds; className?: string;
  /** sm: 4 px (table cells), md: 6 px (cards, the server page) */
  size?: 'sm' | 'md';
}) {
  const p = pct(value, max);
  if (p == null) return null;
  const lv = level(p, thresholds);
  return (
    <div role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(p)} aria-valuetext={`${Math.round(p)} %`}
      className={cn('relative w-full overflow-hidden rounded-full', size === 'md' ? 'h-1.5' : 'h-1', className)}>
      <span className={cn('absolute inset-0', fill[lv])} style={{ opacity: 'var(--viz-track-alpha)' }} />
      <span className={cn('absolute inset-y-0 left-0 rounded-full motion-safe:transition-[width] motion-safe:duration-[var(--dur-slow)] motion-safe:ease-[var(--ease-ui)]', fill[lv])}
        style={{ width: `${Math.max(p, p > 0 ? 3 : 0)}%` }} />
    </div>
  );
}
