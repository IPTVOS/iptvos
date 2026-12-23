import { ArrowDown, ArrowUp } from 'lucide-react';
import { compactBps } from '../../lib/viz';
import { cn } from './cn';

/**
 * Up / down (docs/design.md › UpDownChip): what a server sends (↑) and receives (↓) in one quiet chip, each rate after
 * its arrow; the arrows carry the colours (--viz-up, --viz-down), the figures stay text. Units: bit/s, compact
 * ("184 M"); the full figures are in the accessible name and on hover.
 */
export function UpDownChip({ up, down, upLabel, downLabel, className }: {
  up: number | null | undefined; down: number | null | undefined;
  /** "Sending 184 Mbit/s" / "Receiving 2.1 Mbit/s": the accessible text of each side */
  upLabel: string; downLabel: string; className?: string;
}) {
  const label = `${upLabel} · ${downLabel}`;
  return (
    <span role="img" aria-label={label} title={label}
      className={cn('tabular inline-flex items-center gap-2 rounded-md bg-surface-3 px-1.5 py-0.5 text-ui whitespace-nowrap text-text', className)}>
      <span className="inline-flex items-center gap-0.5"><ArrowUp aria-hidden className="size-3.5 text-viz-up" strokeWidth={2.5} />{up == null ? '–' : compactBps(up)}</span>
      <span className="inline-flex items-center gap-0.5 text-text-2"><ArrowDown aria-hidden className="size-3.5 text-viz-down" strokeWidth={2.5} />{down == null ? '–' : compactBps(down)}</span>
    </span>
  );
}
