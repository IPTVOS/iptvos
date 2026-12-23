import type { ReactNode } from 'react';
import { cn } from './cn';

/**
 * A half-ring gauge: a share (0..1) as an arc with its percentage in the middle, a title above and
 * a line below ("22.2 GiB of 38.6 GiB"). Amber from 80 %, red from 95 % – as UsageBar. No share
 * (undefined): a dash and an empty ring.
 */
export function Gauge({ title, value, sub, className, size = 148 }: {
  title: ReactNode; value?: number; sub?: ReactNode; className?: string; size?: number;
}) {
  const known = value != null && Number.isFinite(value);
  const v = known ? Math.max(0, Math.min(1, value)) : 0;
  const pct = Math.round(v * 100);
  const r = 42, c = Math.PI * r; // the half circle's length
  const tone = !known ? '' : pct >= 95 ? 'text-danger' : pct >= 80 ? 'text-warning' : 'text-primary';
  return (
    <figure className={cn('flex min-w-0 flex-col items-center gap-1 text-center', className)}>
      <figcaption className="text-sm font-semibold text-text">{title}</figcaption>
      <div className="relative w-full" style={{ maxWidth: size, aspectRatio: '100 / 62' }}>
        <svg viewBox="0 0 100 58" className="size-full" aria-hidden>
          <path d="M 8 50 A 42 42 0 0 1 92 50" fill="none" stroke="var(--border)" strokeWidth="7" strokeLinecap="round" />
          {known && v > 0 && (
            <path d="M 8 50 A 42 42 0 0 1 92 50" fill="none" stroke="currentColor" strokeWidth="7" strokeLinecap="round"
              strokeDasharray={`${c * v} ${c}`} className={cn(tone, 'motion-safe:transition-[stroke-dasharray] motion-safe:duration-500')} />
          )}
        </svg>
        <span className="tabular absolute inset-x-0 bottom-0 text-2xl font-semibold text-text">{known ? `${pct}%` : '–'}</span>
      </div>
      {sub && <p className="tabular text-xs text-text-2">{sub}</p>}
      <span className="sr-only">{known ? `${pct} percent` : 'not measured'}</span>
    </figure>
  );
}
