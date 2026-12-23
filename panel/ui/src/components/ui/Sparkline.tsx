import { useId, useState } from 'react';
import { sparkPath } from '../../lib/viz';
import { cn } from './cn';

/**
 * A sparkline (docs/design.md › Sparkline): one series over a short window (the Servers list: the last 60 minutes, a
 * point per minute) as a 1.5 px line over a 10 % wash, the newest point as a dot with a ring in the card's colour. No
 * axes; the scale starts at zero (`ceil` 100 for a share). A missing minute breaks the line. Hover shows the
 * minute's value; `summary` is the accessible name ("Viewers, last hour: now 60, peak 64").
 */
export function Sparkline({ values, summary, format = (v) => String(Math.round(v)), width = 96, height = 28, ceil, className, tone = 'viz-up', minutesAgo }: {
  values: (number | null)[];
  summary: string;
  format?: (v: number) => string;
  width?: number; height?: number; ceil?: number; className?: string;
  /** the series colour: a --viz token without its "--" */
  tone?: 'viz-up' | 'viz-down' | 'viz-fill';
  /** the hover text's time of point i ("12 min ago") */
  minutesAgo?: (n: number) => string;
}) {
  const id = useId();
  const [hover, setHover] = useState<number | null>(null);
  const p = sparkPath(values, width, height, { pad: 3, ceil });
  const n = values.length;
  const at = hover != null && n > 1 ? (hover * width) / (n - 1) : null;
  const hv = hover != null ? values[hover] : null;
  const move = (x: number) => {
    if (n < 2) return;
    setHover(Math.max(0, Math.min(n - 1, Math.round((x / width) * (n - 1)))));
  };
  if (!p.last) return <span className={cn('inline-block text-muted', className)} style={{ width }} aria-label={summary}>–</span>;
  return (
    <span className={cn('relative inline-flex', className)} style={{ width, height }}>
      <svg width={width} height={height} viewBox={`0 0 ${width} ${height}`} role="img" aria-label={summary} className="overflow-visible"
        style={{ color: `var(--${tone})` }}
        onPointerMove={(e) => move(e.clientX - e.currentTarget.getBoundingClientRect().left)} onPointerLeave={() => setHover(null)}>
        <title id={id}>{summary}</title>
        {p.area && <path d={p.area} fill="currentColor" opacity={0.1} />}
        <path d={p.line} fill="none" stroke="currentColor" strokeWidth={1.5} strokeLinejoin="round" strokeLinecap="round" />
        {at != null && <line x1={at} x2={at} y1={0} y2={height} stroke="var(--border-strong)" strokeWidth={1} />}
        <circle cx={p.last.x} cy={p.last.y} r={2.5} fill="currentColor" stroke="var(--surface)" strokeWidth={2} paintOrder="stroke" />
      </svg>
      {hover != null && (
        <span className="tabular pointer-events-none absolute bottom-full z-30 mb-1 -translate-x-1/2 rounded-md bg-text px-1.5 py-0.5 text-2xs whitespace-nowrap text-surface shadow-pop"
          style={{ left: at ?? 0 }}>
          {hv == null ? '–' : format(hv)}{minutesAgo ? ` · ${minutesAgo(n - 1 - hover)}` : ''}
        </span>
      )}
    </span>
  );
}
