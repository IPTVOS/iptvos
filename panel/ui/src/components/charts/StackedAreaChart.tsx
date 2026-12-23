import { useEffect, useMemo, useRef, useState } from 'react';

export interface Series {
  key: string;
  label: string;
  /** CSS color, normally var(--series-N) so it follows the theme. */
  color: string;
}

export interface Datum {
  t: number;
  values: Record<string, number>;
}

const niceMax = (v: number) => {
  if (!(v > 0)) return 1;
  const p = 10 ** Math.floor(Math.log10(v));
  const n = v / p;
  return (n <= 1 ? 1 : n <= 2 ? 2 : n <= 2.5 ? 2.5 : n <= 5 ? 5 : 10) * p;
};

/**
 * Stacked area chart for parts of a whole over time (CPU / RAM per service).
 * One y-axis, fixed series order and color, legend above, crosshair tooltip
 * with every series and the total. Pair it with a table for exact values.
 */
export function StackedAreaChart({ data, series, format, axisFormat = format, formatTime, height = 220, totalLabel, ariaLabel, emptyLabel, stacked = true }: {
  data: Datum[];
  series: Series[];
  format: (v: number) => string;
  /** Tick label format (defaults to `format`). */
  axisFormat?: (v: number) => string;
  formatTime: (t: number, withSeconds?: boolean) => string;
  height?: number;
  totalLabel: string;
  ariaLabel: string;
  emptyLabel: string;
  /** false: each series from zero, drawn over the others (in and out, read and write – not parts of a whole); no total */
  stacked?: boolean;
}) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(600);
  const [hover, setHover] = useState<number | null>(null);

  useEffect(() => {
    if (!box.current) return;
    const ro = new ResizeObserver(([e]) => setWidth(Math.max(240, e.contentRect.width)));
    ro.observe(box.current);
    return () => ro.disconnect();
  }, []);

  const m = { l: 64, r: 8, t: 8, b: 22 };
  const geo = useMemo(() => {
    if (data.length < 2) return null;
    const stacks = data.map((d) => {
      let acc = 0;
      const s: Record<string, [number, number]> = {};
      for (const se of series) {
        const v = d.values[se.key] ?? 0;
        s[se.key] = stacked ? [acc, acc + v] : [0, v];
        acc = stacked ? acc + v : Math.max(acc, v);
      }
      return { t: d.t, s, total: acc };
    });
    const ymax = niceMax(Math.max(...stacks.map((s) => s.total)) * 1.08);
    const t0 = data[0].t, t1 = data[data.length - 1].t;
    const x = (t: number) => m.l + ((t - t0) / (t1 - t0 || 1)) * (width - m.l - m.r);
    const y = (v: number) => height - m.b - (v / ymax) * (height - m.t - m.b);
    const paths = series.map((se) => {
      const top = stacks.map((p) => `${x(p.t).toFixed(1)},${y(p.s[se.key][1]).toFixed(1)}`);
      const bot = [...stacks].reverse().map((p) => `${x(p.t).toFixed(1)},${y(p.s[se.key][0]).toFixed(1)}`);
      return { key: se.key, color: se.color, d: `M${top.join('L')}L${bot.join('L')}Z` };
    });
    return { stacks, ymax, x, y, paths };
  }, [data, series, width, height, stacked]);

  if (!geo) {
    return <div ref={box} style={{ height }} className="flex items-center justify-center text-sm text-muted">{emptyLabel}</div>;
  }

  const { stacks, ymax, x, y, paths } = geo;
  const onMove = (e: React.MouseEvent<SVGRectElement>) => {
    const r = e.currentTarget.ownerSVGElement!.getBoundingClientRect();
    const px = e.clientX - r.left;
    let best = 0, dist = Infinity;
    stacks.forEach((p, i) => { const d = Math.abs(x(p.t) - px); if (d < dist) { dist = d; best = i; } });
    setHover(best);
  };
  const hp = hover !== null ? stacks[hover] : null;
  const tipLeft = hp ? (x(hp.t) > width - 200 ? x(hp.t) - 196 : x(hp.t) + 12) : 0;

  return (
    <div>
      {series.length > 1 && (
        <div className="mb-3 flex flex-wrap gap-x-4 gap-y-1.5 text-[13px] text-text-2">
          {series.map((s) => (
            <span key={s.key} className="inline-flex items-center gap-1.5">
              <span className="size-2.5 rounded-[3px]" style={{ background: s.color }} />
              {s.label}
            </span>
          ))}
        </div>
      )}
      <div ref={box} className="relative overflow-hidden" style={{ height }}>
        <svg width={width} height={height} role="img" aria-label={ariaLabel} className="block">
          {[0, 1, 2, 3, 4].map((i) => {
            const v = (ymax * i) / 4, yy = y(v);
            return (
              <g key={i}>
                <line x1={m.l} x2={width - m.r} y1={yy} y2={yy} stroke="var(--border)" />
                <text x={m.l - 8} y={yy + 4} textAnchor="end" className="tabular fill-[var(--muted)] text-[11px]">{axisFormat(v)}</text>
              </g>
            );
          })}
          {[0, Math.floor(stacks.length / 2), stacks.length - 1].map((i, k) => (
            <text key={k} x={x(stacks[i].t)} y={height - 4} textAnchor={(['start', 'middle', 'end'] as const)[k]} className="tabular fill-[var(--muted)] text-[11px]">
              {formatTime(stacks[i].t)}
            </text>
          ))}
          {paths.map((p) => (
            <path key={p.key} d={p.d} fill={p.color} fillOpacity={stacked ? 0.82 : 0.18} stroke={stacked ? 'var(--surface)' : p.color} strokeWidth={stacked ? 1 : 1.5} />
          ))}
          {hp && <line x1={x(hp.t)} x2={x(hp.t)} y1={m.t} y2={height - m.b} stroke="var(--text-2)" strokeDasharray="3 3" />}
          <rect x={m.l} y={m.t} width={Math.max(0, width - m.l - m.r)} height={height - m.t - m.b} fill="transparent"
            onMouseMove={onMove} onMouseLeave={() => setHover(null)} />
        </svg>
        {hp && (
          <div className="pointer-events-none absolute top-2 z-10 w-[184px] rounded-md border border-border bg-surface px-3 py-2 text-xs shadow-pop" style={{ left: tipLeft }}>
            <div className="mb-1 text-muted">{formatTime(hp.t, true)}</div>
            {[...series].reverse().map((s) => (
              <div key={s.key} className="flex items-center justify-between gap-3 py-px">
                <span className="inline-flex min-w-0 items-center gap-1.5 text-text-2">
                  <span className="size-2 shrink-0 rounded-[2px]" style={{ background: s.color }} />
                  <span className="truncate">{s.label}</span>
                </span>
                <span className="tabular font-medium text-text">{format(hp.s[s.key][1] - hp.s[s.key][0])}</span>
              </div>
            ))}
            {stacked && <div className="mt-1 flex justify-between border-t border-border pt-1 font-medium text-text">
              <span>{totalLabel}</span><span className="tabular">{format(hp.total)}</span>
            </div>}
          </div>
        )}
      </div>
    </div>
  );
}
