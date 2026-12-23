// The traffic report (internal/analytics, analytics-spec.md section 5) as the
// dashboard reads it, and the dashboard's own state – plain functions, no React, so
// they are tested on their own (scripts/analytics.test.mjs).

export interface Totals {
  visitors: number; sessions: number; views: number;
  /** 0..1; null while there is no session to compute it from */
  bounce_rate: number | null;
  duration_avg_s: number | null;
  views_per_session: number | null;
}
export interface Point { t: string; visitors: number; sessions: number; views: number; bounce_rate: number | null; duration_avg_s: number | null }
export interface Conv { count: number; cents: number }
export interface Row { key: string; visitors: number; sessions: number; views: number; conv?: Record<string, Conv> }
export interface Conversion { key: string; currency?: string; count: number; cents: number; prev: Conv | null }
export interface EventRow { kind: string; count: number; visitors: number }
export interface SiteOption { key: string; name: string }
export type Granularity = 'hour' | 'day' | 'week' | 'month';

export interface Report {
  range: string; from: string; to: string; tz: string; granularity: Granularity;
  sessions_since: string | null;
  totals: Totals; previous: Totals | null;
  /** the days `previous` covers (both included): the same span of the period before for a running month or year */
  previous_span: { from: string; to: string } | null;
  series: Point[];
  pages: Record<string, Row[]>;
  sources: Record<string, Row[]>;
  location: Record<string, Row[]>;
  tech: Record<string, Row[]>;
  events: EventRow[];
  items: Row[];
  live: number;
  filters: Record<string, string>;
  include_dc: boolean; dc_sessions: number;
  conversions: Conversion[];
  currency?: string;
  sites?: SiteOption[]; site?: string;
}
export interface List { dim: string; total: number; offset: number; limit: number; rows: Row[] }

export const METRICS = ['visitors', 'sessions', 'views', 'bounce_rate', 'duration_avg_s'] as const;
export type Metric = (typeof METRICS)[number];
export const RANGES = ['today', 'yesterday', '7d', '30d', '90d', '12m', 'month', 'lastmonth', 'year', 'all'] as const;
export type RangeName = (typeof RANGES)[number];
export const DEFAULT_RANGE: RangeName = '30d';
export const FILTERS = ['page', 'entry', 'exit', 'referrer', 'source', 'medium', 'campaign', 'term', 'country', 'device', 'browser', 'os', 'lang'] as const;
export type FilterName = (typeof FILTERS)[number];
/** How a filter names the empty value (unknown country, no referrer). */
export const NO_VALUE = '(none)';

/** What the dashboard shows: all of it can live in the URL. */
export interface State {
  /** a range's name, or 'custom' with from and to */
  range: string; from: string; to: string;
  /** '' = the default (all storefronts, or the only site) */
  site: string;
  /** hits from data-centre networks too */
  dc: boolean;
  filters: Partial<Record<FilterName, string>>;
  /** the chart's two series */
  m1: Metric; m2: Metric | 'none';
}
export const DEFAULT_STATE: State = { range: DEFAULT_RANGE, from: '', to: '', site: '', dc: false, filters: {}, m1: 'sessions', m2: 'duration_avg_s' };

const isDay = (v: string | null): v is string => !!v && /^\d{4}-\d{2}-\d{2}$/.test(v);
const isMetric = (v: string | null): v is Metric => (METRICS as readonly string[]).includes(v ?? '');

/** The state in a page's address; anything unknown counts as unset. Filters are `f_<name>`. */
export function readState(sp: URLSearchParams): State {
  const s: State = { ...DEFAULT_STATE, filters: {} };
  const from = sp.get('from'), to = sp.get('to'), range = sp.get('range');
  if (isDay(from) && isDay(to) && from <= to) { s.range = 'custom'; s.from = from; s.to = to; }
  else if ((RANGES as readonly string[]).includes(range ?? '')) s.range = range!;
  s.site = sp.get('site') ?? '';
  s.dc = sp.get('dc') === '1';
  for (const f of FILTERS) { const v = sp.get('f_' + f); if (v) s.filters[f] = v; }
  const m1 = sp.get('m1'), m2 = sp.get('m2');
  if (isMetric(m1)) s.m1 = m1;
  if (m2 === 'none' || isMetric(m2)) s.m2 = m2;
  if (s.m2 === s.m1) s.m2 = 'none';
  return s;
}

/** The address with the state written into it; defaults stay out, other keys stay as they are. */
export function writeState(sp: URLSearchParams, s: State): URLSearchParams {
  const n = new URLSearchParams(sp);
  for (const k of ['range', 'from', 'to', 'site', 'dc', 'm1', 'm2', ...FILTERS.map((f) => 'f_' + f)]) n.delete(k);
  if (s.range === 'custom') { n.set('from', s.from); n.set('to', s.to); }
  else if (s.range !== DEFAULT_RANGE) n.set('range', s.range);
  if (s.site) n.set('site', s.site);
  if (s.dc) n.set('dc', '1');
  for (const f of FILTERS) { const v = s.filters[f]; if (v) n.set('f_' + f, v); }
  if (s.m1 !== DEFAULT_STATE.m1) n.set('m1', s.m1);
  if (s.m2 !== DEFAULT_STATE.m2) n.set('m2', s.m2);
  return n;
}

/** The report request's query for a state (the API's own names). */
export function apiQuery(s: State, extra: Record<string, string | number> = {}): string {
  const q = new URLSearchParams();
  if (s.range === 'custom') { q.set('from', s.from); q.set('to', s.to); } else q.set('range', s.range);
  if (s.site) q.set('site', s.site);
  if (s.dc) q.set('dc', '1');
  // the visitors' language travels as "language": "lang" is the interface's language, which the panel's API client adds to every request
  for (const f of FILTERS) { const v = s.filters[f]; if (v) q.set(f === 'lang' ? 'language' : f, v); }
  for (const [k, v] of Object.entries(extra)) q.set(k, String(v));
  return q.toString();
}

/** A filter's value for a row's key: the empty key has a name. */
export const filterValue = (key: string) => key || NO_VALUE;

/** Seconds as `1h 3m`, `40m 27s`, `52s`; nothing known is a dash. */
export function fmtDuration(seconds: number | null | undefined): string {
  if (seconds == null || !isFinite(seconds)) return '–';
  const s = Math.max(0, Math.round(seconds));
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), r = s % 60;
  if (h) return `${h}h ${m}m`;
  if (m) return `${m}m ${r}s`;
  return `${r}s`;
}

/** A rate 0..1 as a percentage with one decimal below 10 %. */
export function fmtRate(rate: number | null | undefined, lang: string): string {
  if (rate == null || !isFinite(rate)) return '–';
  const p = rate * 100;
  return `${p.toLocaleString(lang, { maximumFractionDigits: p < 10 && p > 0 ? 1 : 0 })} %`;
}

export interface Change {
  /** percent against the period before; null = no base to compare with */
  pct: number | null;
  /** whether the change is good for the metric; null = no change or no base */
  good: boolean | null;
}
/** The change of a number against the period before. For a bounce rate, lower is better. */
export function change(now: number | null | undefined, before: number | null | undefined, lowerIsBetter = false): Change {
  if (now == null || before == null || before === 0) return { pct: null, good: null };
  const pct = Math.round(((now - before) / before) * 100);
  return { pct, good: pct === 0 ? null : (pct > 0) !== lowerIsBetter };
}

/** A metric's value in the totals or a point. */
export const metricOf = (o: Totals | Point, m: Metric): number | null => o[m];
export const LOWER_IS_BETTER: Partial<Record<Metric, boolean>> = { bounce_rate: true };

/** A metric's value as text. */
export function fmtMetric(m: Metric, v: number | null | undefined, lang: string): string {
  if (m === 'duration_avg_s') return fmtDuration(v);
  if (m === 'bounce_rate') return fmtRate(v, lang);
  return (v ?? 0).toLocaleString(lang);
}

/** A slot of the series as a date for people: the report's own wall clock, not the browser's zone. */
export function fmtSlot(t: string, g: Granularity, lang: string, long = false): string {
  const [day, time] = t.split('T');
  const [y, mo, d] = day.split('-').map(Number);
  const [h, mi] = (time ?? '00:00').split(':').map(Number);
  const date = new Date(Date.UTC(y, mo - 1, d, h, mi));
  const f = (o: Intl.DateTimeFormatOptions) => date.toLocaleString(lang, { timeZone: 'UTC', ...o });
  switch (g) {
    case 'hour': return long ? f({ weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : f({ hour: '2-digit', minute: '2-digit' });
    case 'month': return f({ month: long ? 'long' : 'short', year: 'numeric' });
    default: return long ? f({ weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' }) : f({ day: 'numeric', month: 'short' });
  }
}

/** A share 0..100 of a row against the list's largest (the bar behind the row). */
export const share = (n: number, max: number) => (max > 0 ? Math.max(0, Math.min(100, (n / max) * 100)) : 0);

/** A conversion's rate against the sessions, 0..1; null without sessions. */
export const convRate = (count: number, sessions: number) => (sessions > 0 ? count / sessions : null);

/** A span of days for people: "1 – 3 Nov 2026" is written as its two days, one day alone as itself. */
export function fmtSpan(span: { from: string; to: string }, lang: string): string {
  const a = fmtSlot(span.from, 'day', lang), b = fmtSlot(span.to, 'day', lang);
  return span.from === span.to ? a : `${a} – ${b}`;
}
