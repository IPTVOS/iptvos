import { USAGE, level, ringDash, type Level, type Thresholds } from '../../lib/viz';
import { cn } from './cn';

/** The stroke colour of a level (docs/design.md › Data-viz): the mark carries the level, the figure beside it stays text. */
export const levelStroke: Record<Level, string> = { none: 'text-viz-none', ok: 'text-viz-fill', warn: 'text-viz-warn', crit: 'text-viz-crit' };

const SIZES = { sm: { box: 28, stroke: 3.5 }, md: { box: 40, stroke: 4 }, lg: { box: 64, stroke: 6 } } as const;

/**
 * A ring gauge (docs/design.md › RingGauge): a share 0–100 as a full ring that starts at twelve o'clock, coloured by its
 * level (amber from 80, red from 95 – the panel's thresholds), on a track of its own colour. The figure is always shown
 * as text – beside the ring (sm, md) or inside it (lg) – so the colour never carries the value alone. `null`: not
 * measured, an empty grey ring and "–". An accessible meter: its name is `label`, its value the percent.
 */
export function RingGauge({ value, label, size = 'sm', thresholds = USAGE, detail, inside, className }: {
  value: number | null | undefined;
  /** what it measures ("CPU"): the meter's accessible name */
  label: string;
  size?: keyof typeof SIZES;
  thresholds?: Thresholds;
  /** more on hover and for screen readers ("8 cores", "3.1 GB of 12 GB") */
  detail?: string;
  /** the figure inside the ring (default for lg) */
  inside?: boolean;
  className?: string;
}) {
  const { box, stroke } = SIZES[size];
  const r = (box - stroke) / 2;
  const known = value != null && Number.isFinite(value);
  const v = known ? Math.max(0, Math.min(100, value)) : null;
  const lv = level(v, thresholds);
  const { c, drawn } = ringDash(v, r);
  const figure = v == null ? '–' : `${Math.round(v)}%`;
  const within = inside ?? size === 'lg';
  const text = v == null ? `${label}: –` : `${label}: ${Math.round(v)} %${detail ? ` · ${detail}` : ''}`;
  return (
    <div role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={v == null ? undefined : Math.round(v)}
      aria-valuetext={v == null ? '–' : `${Math.round(v)} %${detail ? `, ${detail}` : ''}`} title={text}
      className={cn('inline-flex items-center gap-2', className)}>
      <span className="relative inline-flex shrink-0" style={{ width: box, height: box }}>
        <svg width={box} height={box} viewBox={`0 0 ${box} ${box}`} aria-hidden className={cn(levelStroke[lv], '-rotate-90')}>
          <circle cx={box / 2} cy={box / 2} r={r} fill="none" stroke="currentColor" strokeWidth={stroke}
            style={{ opacity: v == null ? 1 : 'var(--viz-track-alpha)' }} />
          {v != null && v > 0 && (
            <circle cx={box / 2} cy={box / 2} r={r} fill="none" stroke="currentColor" strokeWidth={stroke} strokeLinecap="round"
              strokeDasharray={`${drawn} ${c}`}
              className="motion-safe:transition-[stroke-dasharray] motion-safe:duration-[var(--dur-slow)] motion-safe:ease-[var(--ease-ui)]" />
          )}
        </svg>
        {within && <span className={cn('tabular absolute inset-0 flex items-center justify-center font-semibold text-text', size === 'lg' ? 'text-sm' : 'text-2xs')}>{figure}</span>}
      </span>
      {!within && <span className={cn('tabular w-9 text-ui', v == null ? 'text-muted' : lv === 'ok' ? 'text-text-2' : 'font-semibold text-text')}>{figure}</span>}
    </div>
  );
}
