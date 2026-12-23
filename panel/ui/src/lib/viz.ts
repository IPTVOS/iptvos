// The data-viz primitives' pure helpers (IPTV OS 2.0 design language, docs/design.md, #156):
// thresholds, the ring's arc, the sparkline's path, capacities and compact figures.
// Tested in scripts/viz.test.mjs; the components are in components/ui (RingGauge, CapacityBar,
// UpDownChip, Sparkline, StatusDot, MetricCell).

/** A value's level against its thresholds: ok, warn, crit; none without a value. */
export type Level = 'none' | 'ok' | 'warn' | 'crit';

/** Thresholds of a metric where more is worse; `warn` and `crit` are the first values of their level. */
export interface Thresholds { warn: number; crit: number }

/**
 * The panel's thresholds, the same numbers everywhere (a gauge never invents its own):
 * usage (CPU, RAM, disk, network card, viewers of their max) amber from 80 %, red from 95 %;
 * ping amber from 150 ms, red from 400 ms.
 */
export const USAGE: Thresholds = { warn: 80, crit: 95 };
export const PING: Thresholds = { warn: 150, crit: 400 };

export function level(v: number | null | undefined, t: Thresholds = USAGE): Level {
  if (v == null || !Number.isFinite(v)) return 'none';
  return v >= t.crit ? 'crit' : v >= t.warn ? 'warn' : 'ok';
}

/** A share in percent (0–100) of used against max; null without a max or a value. */
export function pct(used: number | null | undefined, max: number | null | undefined): number | null {
  if (used == null || max == null || !Number.isFinite(used) || !(max > 0)) return null;
  return Math.max(0, Math.min(100, (100 * used) / max));
}

/** The ring's stroke: its circumference and the drawn length for a share (0–100) at radius r. */
export function ringDash(value: number | null | undefined, r: number): { c: number; drawn: number } {
  const c = 2 * Math.PI * r;
  if (value == null || !Number.isFinite(value)) return { c, drawn: 0 };
  return { c, drawn: (c * Math.max(0, Math.min(100, value))) / 100 };
}

export interface SparkPath {
  /** the line: one "M…L…" run per stretch without gaps */
  line: string;
  /** the wash under the line, closed to the baseline (one sub-path per stretch) */
  area: string;
  /** the newest point, for its dot; null when the series has no value */
  last: { x: number; y: number } | null;
  min: number | null;
  max: number | null;
}

const r1 = (n: number) => Math.round(n * 10) / 10;

/**
 * A sparkline's SVG paths for values in time order (null: a gap, the line breaks) in a box of
 * w × h with `pad` px kept free at the top and bottom (for the end dot). The scale starts at
 * `floor` (default 0: amounts start at zero) and reaches the highest value, or `ceil` when that
 * is higher (a share drawn against 100). A flat series lies on the baseline.
 */
export function sparkPath(values: (number | null)[], w: number, h: number, opts: { pad?: number; floor?: number; ceil?: number } = {}): SparkPath {
  const pad = opts.pad ?? 2;
  const known = values.filter((v): v is number => v != null && Number.isFinite(v));
  if (!known.length) return { line: '', area: '', last: null, min: null, max: null };
  const min = Math.min(...known), max = Math.max(...known);
  const lo = Math.min(opts.floor ?? 0, min);
  const hi = Math.max(opts.ceil ?? max, max);
  const span = hi - lo || 1;
  const step = values.length > 1 ? w / (values.length - 1) : 0;
  const y = (v: number) => r1(h - pad - ((v - lo) / span) * (h - 2 * pad));
  const base = r1(h - pad);
  let line = '', area = '';
  let run: { x: number; y: number }[] = [];
  let last: { x: number; y: number } | null = null;
  const flush = () => {
    if (!run.length) return;
    line += run.map((p, i) => `${i ? 'L' : 'M'}${p.x} ${p.y}`).join('');
    if (run.length > 1) area += `M${run[0].x} ${base}` + run.map((p) => `L${p.x} ${p.y}`).join('') + `L${run[run.length - 1].x} ${base}Z`;
    run = [];
  };
  values.forEach((v, i) => {
    if (v == null || !Number.isFinite(v)) { flush(); return; }
    const p = { x: r1(values.length > 1 ? i * step : w), y: y(v) };
    run.push(p);
    last = p;
  });
  flush();
  return { line, area, last, min, max };
}

/** Minutes of a load history put on a fixed grid of `minutes` slots ending at `now` (a missing minute: null). */
export function lastMinutes<T extends { t: string }>(points: T[] | null | undefined, now: number, minutes: number, pick: (p: T) => number | null): (number | null)[] {
  const end = Math.floor(now / 60_000);
  const out: (number | null)[] = Array.from({ length: minutes }, () => null);
  for (const p of points ?? []) {
    const m = Math.floor(Date.parse(p.t) / 60_000);
    const i = minutes - 1 - (end - m);
    if (i >= 0 && i < minutes) out[i] = pick(p);
  }
  return out;
}

/** A rate in bit/s, compact for a cell: "0", "840 k", "12.4 M", "1.2 G" (unit: bit/s). */
export function compactBps(bps: number | null | undefined): string {
  if (bps == null || !Number.isFinite(bps) || bps <= 0) return '0';
  if (bps >= 1e9) return `${trim(bps / 1e9)} G`;
  if (bps >= 1e6) return `${trim(bps / 1e6)} M`;
  if (bps >= 1e3) return `${Math.round(bps / 1e3)} k`;
  return `${Math.round(bps)}`;
}

/** A network card's speed in Mbit/s as people say it: "100 Mbit/s", "1 Gbit/s", "2.5 Gbit/s", "10 Gbit/s". */
export function linkSpeed(mbps: number | null | undefined): string {
  if (mbps == null || !(mbps > 0)) return '';
  return mbps >= 1000 ? `${trim(mbps / 1000)} Gbit/s` : `${Math.round(mbps)} Mbit/s`;
}

/** One decimal under 10, none from 10 ("1.2", "12", "120"); never "1.0". */
function trim(n: number): string {
  return n >= 10 ? String(Math.round(n)) : String(Math.round(n * 10) / 10);
}

/** A round trip in ms for a cell: "0.4 ms" under 10 ms, whole ms above; "–" without one. */
export function fmtPing(ms: number | null | undefined): string {
  if (ms == null || !Number.isFinite(ms) || ms < 0) return '–';
  return ms < 10 ? `${Math.round(ms * 10) / 10} ms` : `${Math.round(ms)} ms`;
}

/** Data older than this is stale: the live control says so (three missed reports). */
export const STALE_MS = 15_000;
