import type { ReactNode } from 'react';
import { cn } from './cn';

/**
 * The one usage bar: a value against a maximum, amber from 80 %, red at 100 %, neutral
 * when there is no limit (max 0). Bare, or with a label row (label left, figure right).
 * `unlimitedFill`: how full to draw it without a limit (Meter shows "in use" that way).
 * `tone="progress"`: for progress and coverage, where full is the good state – the
 * accent colour while under way, green when complete; never amber or red.
 */
export function UsageBar({ value, max, size = 'sm', className, label, sub, unlimitedFill = 0, tone: kind = 'usage' }: {
  value: number; max: number; size?: 'sm' | 'md'; className?: string;
  label?: ReactNode; sub?: ReactNode; unlimitedFill?: number;
  /** usage (default): amber from 80 %, red at 100 %; progress: accent, green when done */
  tone?: 'usage' | 'progress';
}) {
  const unlimited = max <= 0;
  const pct = unlimited ? (value ? unlimitedFill : 0) : Math.min(100, (value / max) * 100);
  const tone = kind === 'progress'
    ? (!unlimited && pct >= 100 ? 'bg-success' : 'bg-primary')
    : !unlimited && pct >= 100 ? 'bg-danger' : !unlimited && pct >= 80 ? 'bg-warning' : 'bg-primary';
  const bar = (
    <div className={cn('w-full overflow-hidden rounded-full bg-surface-3', size === 'md' ? 'h-2' : 'h-1.5', !label && className)}
      role="progressbar" aria-valuemin={0} aria-valuemax={unlimited ? undefined : max} aria-valuenow={unlimited ? undefined : Math.min(value, max)}>
      <div className={cn('h-full rounded-full transition-[width]', tone)} style={{ width: `${pct}%` }} />
    </div>
  );
  if (!label) return bar;
  return (
    <div className={cn('space-y-1.5', className)}>
      <div className="flex flex-wrap items-baseline justify-between gap-x-3 text-[13px]">
        <span className="font-medium text-text">{label}</span>
        {sub !== undefined && <span className="tabular text-text-2">{sub}</span>}
      </div>
      {bar}
    </div>
  );
}
