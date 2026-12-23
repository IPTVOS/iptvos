import { cn } from './cn';

/**
 * A part of a whole as a thin bar in the accent colour (a channel's share of the viewers): no thresholds –
 * a big share is not a warning (that is CapacityBar). The figure stays beside it.
 */
export function ShareBar({ value, total, label, className }: { value: number; total: number; label: string; className?: string }) {
  const pct = total > 0 ? Math.min(100, Math.max(0, (value / total) * 100)) : 0;
  return (
    <div role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(pct)} aria-valuetext={`${Math.round(pct)} %`}
      className={cn('h-1 w-full overflow-hidden rounded-full bg-surface-3', className)}>
      <div className="h-full rounded-full bg-primary motion-safe:transition-[width] motion-safe:duration-300" style={{ width: `${pct}%` }} />
    </div>
  );
}
