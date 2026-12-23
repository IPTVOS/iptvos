import { useCallback, useMemo, useState, type ReactNode } from 'react';
import { useSearchParams } from 'react-router';
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { Area, CartesianGrid, ComposedChart, Line, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts';
import { ArrowDownRight, ArrowUpRight, BarChart3, CalendarRange, ChevronDown, Download, FileText, Globe, Link2, Minus, MonitorSmartphone, RefreshCw, Target, X } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { Alert, Button, Card, CardBody, CardHeader, DateInput, EmptyState, InfoTip, Menu, Modal, Segmented, Select, Skeleton, buttonClass, cn } from '../ui';
import {
  DEFAULT_STATE, FILTERS, LOWER_IS_BETTER, METRICS, RANGES, apiQuery, change, convRate, filterValue, fmtMetric, fmtRate, fmtSlot, fmtSpan,
  metricOf, readState, share, writeState, type FilterName, type List, type Metric, type Report, type Row, type State,
} from './model';

// The traffic dashboard (analytics-spec.md, section 6): the same page for the
// vendor's site, a panel's shops and one storefront. Head (site, live visitors,
// range, export, filters), five figures with their change, one chart with two
// series, and cards with tabs whose rows filter the whole report.

/** What the application counts beside the traffic: a conversion of the report (by key) and how to show it. */
export interface ConversionDef { key: string; label: string; money?: boolean }

/** The dashboard's state: in the page's address (a link, a reload and "back" keep it) or in memory (a tab inside another page). */
export function useAnalyticsState(inUrl: boolean): [State, (patch: Partial<State>) => void] {
  const [sp, setSp] = useSearchParams();
  const [mem, setMem] = useState<State>(DEFAULT_STATE);
  const fromUrl = useMemo(() => readState(sp), [sp]);
  const state = inUrl ? fromUrl : mem;
  const set = useCallback((patch: Partial<State>) => {
    if (inUrl) setSp((cur) => writeState(cur, { ...readState(cur), ...patch }), { replace: true });
    else setMem((cur) => ({ ...cur, ...patch }));
  }, [inUrl, setSp]);
  return [state, set];
}

const flag = (cc: string) => (/^[A-Z]{2}$/.test(cc) ? String.fromCodePoint(...[...cc].map((c) => 0x1f1e6 + c.charCodeAt(0) - 65)) : '');

/** How a row of a breakdown is named for people. */
function useRowLabel() {
  const { t, lang } = useI18n();
  return useCallback((dim: string, key: string): string => {
    if (key === '' || key === '(none)') return dim === 'referrer' ? t('ui.an_direct') : t('ui.an_unknown');
    try {
      if (dim === 'country') return `${flag(key)} ${new Intl.DisplayNames([lang], { type: 'region' }).of(key) ?? key}`.trim();
      if (dim === 'lang') return new Intl.DisplayNames([lang], { type: 'language' }).of(key) ?? key;
    } catch { return key; }
    if (dim === 'device') return ['desktop', 'mobile', 'tablet'].includes(key) ? t(`ui.an_dev_${key}`) : key;
    if ((dim === 'browser' || dim === 'os') && key === 'Other') return t('ui.an_other');
    return key;
  }, [t, lang]);
}

const SERIES = ['var(--series-1)', 'var(--series-2)'];

export function AnalyticsDashboard({ endpoint, queryKey, state, setState, money, conversions = [], compact }: {
  /** the report's address; its full lists are at `<endpoint>/list`, its exports at `<endpoint>/export` */
  endpoint: string; queryKey: string;
  state: State; setState: (patch: Partial<State>) => void;
  money: (cents: number, currency: string) => string;
  conversions?: ConversionDef[];
  /** inside another page: no site switcher */
  compact?: boolean;
}) {
  const { t, lang } = useI18n();
  const rowLabel = useRowLabel();
  const qc = useQueryClient();
  const qs = apiQuery(state);
  const q = useQuery({
    queryKey: [queryKey, 'report', qs], queryFn: () => api<Report>('GET', `${endpoint}?${qs}`),
    placeholderData: keepPreviousData, refetchInterval: 60_000, retry: false,
  });
  const d = q.data;
  const [custom, setCustom] = useState<{ from: string; to: string } | null>(null);
  const [details, setDetails] = useState<{ dim: string; title: string } | null>(null);

  const rangeLabel = (r: string) => t(`ui.an_range_${r}`);
  const setFilter = (dim: FilterName, key: string | null) => {
    const filters = { ...state.filters };
    if (key === null) delete filters[dim]; else filters[dim] = filterValue(key);
    setState({ filters });
  };
  const canFilter = (dim: string): dim is FilterName => (FILTERS as readonly string[]).includes(dim);

  if (q.error && !d) {
    return (
      <div className="space-y-5">
        <Alert tone="danger" title={t('ui.an_error_title')} action={<Button size="sm" onClick={() => q.refetch()}>{t('ui.an_retry')}</Button>}>
          {(q.error as Error).message}
        </Alert>
      </div>
    );
  }

  const ranges = [...RANGES];
  const exportHref = (dim?: string) => `${endpoint}/export?${apiQuery(state, dim ? { dim } : {})}`;
  const period = d ? `${fmtSlot(d.from, 'day', lang, true)} – ${fmtSlot(d.to, 'day', lang, true)}` : '';
  const filters = Object.entries(state.filters) as [FilterName, string][];
  const sinceLater = !!d?.sessions_since && d.sessions_since > d.from;

  return (
    <div className="space-y-5">
      {/* head: site, live visitors, refresh, range, export */}
      <div className="flex flex-wrap items-center gap-2">
        {!compact && !!d?.sites?.length && (
          <Select aria-label={t('ui.an_site')} className="w-full sm:w-56" value={state.site || 'all'} onChange={(e) => setState({ site: e.target.value === 'all' ? '' : e.target.value })}>
            {d.sites.map((s) => <option key={s.key} value={s.key}>{s.key === 'all' ? t('ui.an_site_all') : s.name || (s.key === 'shop' ? t('ui.an_site_shop') : s.key)}</option>)}
          </Select>
        )}
        <span className="inline-flex items-center gap-2 rounded-full border border-border bg-surface px-3 py-1 text-sm text-text" aria-live="polite">
          <span className={cn('size-2 rounded-full', d?.live ? 'bg-success' : 'bg-border-strong')} aria-hidden />
          {d ? t(d.live === 1 ? 'ui.an_live_one' : 'ui.an_live', { n: d.live.toLocaleString(lang) }) : t('ui.an_live_loading')}
        </span>
        <span className="hidden text-xs text-text-2 lg:inline">{period}</span>
        <span className="flex-1" />
        <Button size="icon" aria-label={t('ui.an_refresh')} title={t('ui.an_refresh')} icon={<RefreshCw className={cn(q.isFetching && 'animate-spin')} />} onClick={() => qc.invalidateQueries({ queryKey: [queryKey] })} />
        <Menu align="end" label={t('ui.an_range')} items={[
          ...ranges.map((r) => ({ label: rangeLabel(r), checked: state.range === r, onSelect: () => { setCustom(null); setState({ range: r, from: '', to: '' }); } })),
          'separator' as const, { label: t('ui.an_range_custom'), icon: <CalendarRange />, checked: state.range === 'custom', onSelect: () => setCustom({ from: d?.from ?? '', to: d?.to ?? '' }) },
        ]} trigger={(p) => (
          <Button {...p} icon={<CalendarRange />}>{state.range === 'custom' ? period || t('ui.an_range_custom') : rangeLabel(state.range)}<ChevronDown /></Button>
        )} />
        <a className={buttonClass({})} href={exportHref()} download title={t('ui.an_export_hint')}><Download />{t('ui.an_export')}</a>
      </div>

      {custom && (
        <form className="flex flex-wrap items-end gap-2 rounded-lg border border-border bg-surface px-4 py-3"
          onSubmit={(e) => { e.preventDefault(); if (custom.from && custom.to && custom.from <= custom.to) { setState({ range: 'custom', from: custom.from, to: custom.to }); setCustom(null); } }}>
          <label className="text-xs font-medium text-text-2">{t('ui.an_from')}<DateInput className="mt-1 block w-40" value={custom.from} max={custom.to || undefined} onChange={(v) => setCustom({ ...custom, from: v })} required /></label>
          <label className="text-xs font-medium text-text-2">{t('ui.an_to')}<DateInput className="mt-1 block w-40" value={custom.to} min={custom.from || undefined} onChange={(v) => setCustom({ ...custom, to: v })} required /></label>
          <Button type="submit" variant="primary" disabled={!custom.from || !custom.to || custom.from > custom.to}>{t('ui.an_apply')}</Button>
          <Button type="button" variant="ghost" onClick={() => setCustom(null)}>{t('ui.an_cancel')}</Button>
        </form>
      )}

      {filters.length > 0 && (
        <div className="flex flex-wrap items-center gap-2" aria-label={t('ui.an_filters')}>
          {filters.map(([dim, v]) => (
            <button key={dim} type="button" onClick={() => setFilter(dim, null)} title={t('ui.an_filter_remove')}
              className="inline-flex max-w-full items-center gap-1.5 rounded-full border border-primary/30 bg-primary-soft px-2.5 py-1 text-xs font-medium text-text hover:border-primary">
              <span className="text-text-2">{t(`ui.an_dim_${dim}`)}:</span><span className="truncate">{rowLabel(dim, v)}</span><X className="size-3.5 shrink-0" aria-hidden />
            </button>
          ))}
          {filters.length > 1 && <Button size="sm" variant="ghost" onClick={() => setState({ filters: {} })}>{t('ui.an_filters_clear')}</Button>}
        </div>
      )}

      {q.error && d && <Alert tone="danger" title={t('ui.an_error_title')} action={<Button size="sm" onClick={() => q.refetch()}>{t('ui.an_retry')}</Button>}>{(q.error as Error).message}</Alert>}

      {/* the five figures */}
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-5">
        {METRICS.map((m) => (
          <Kpi key={m} label={t(`ui.an_m_${m}`)} tip={t(`ui.an_m_${m}_tip`)} loading={!d}
            value={d ? fmtMetric(m, metricOf(d.totals, m), lang) : ''}
            delta={d?.previous ? change(metricOf(d.totals, m), metricOf(d.previous, m), LOWER_IS_BETTER[m]) : undefined}
            versus={d?.previous_span ? t('ui.an_vs_span', { span: fmtSpan(d.previous_span, lang) }) : t('ui.an_vs_prev_short')} />
        ))}
      </div>

      {d && (sinceLater || d.dc_sessions > 0 || d.include_dc) && (
        <div className="space-y-1 text-xs text-text-2">
          {sinceLater && <p>{t('ui.an_sessions_since', { date: fmtSlot(d.sessions_since!, 'day', lang, true) })}</p>}
          {(d.dc_sessions > 0 || d.include_dc) && (
            <p>
              {d.include_dc ? t('ui.an_dc_shown') : t(d.dc_sessions === 1 ? 'ui.an_dc_hidden_one' : 'ui.an_dc_hidden', { n: d.dc_sessions.toLocaleString(lang) })}{' '}
              <button type="button" className="font-medium text-primary underline" onClick={() => setState({ dc: !state.dc })}>{d.include_dc ? t('ui.an_dc_hide') : t('ui.an_dc_show')}</button>
            </p>
          )}
        </div>
      )}

      <ChartCard d={d} state={state} setState={setState} />

      {/* the breakdowns */}
      <div className="grid gap-5 lg:grid-cols-2">
        <Panel title={t('ui.an_location')} icon={<Globe />} d={d} lists={d?.location} dims={['country', 'lang']} rowLabel={rowLabel}
          onFilter={setFilter} canFilter={canFilter} onDetails={setDetails} active={state.filters} />
        <Panel title={t('ui.an_pages')} icon={<FileText />} d={d} lists={d?.pages} dims={['page', 'entry', 'exit', 'notfound']} rowLabel={rowLabel} mono
          onFilter={setFilter} canFilter={canFilter} onDetails={setDetails} active={state.filters} />
        <Panel title={t('ui.an_sources')} icon={<Link2 />} d={d} lists={d?.sources} dims={['referrer', 'campaign', 'source', 'medium', 'term']} rowLabel={rowLabel}
          onFilter={setFilter} canFilter={canFilter} onDetails={setDetails} active={state.filters}
          sub={(r) => convLine(r, conversions, d?.currency ?? 'EUR', money, lang)} emptyHint={{ campaign: t('ui.an_no_campaigns'), source: t('ui.an_no_campaigns'), medium: t('ui.an_no_campaigns'), term: t('ui.an_no_campaigns') }} />
        <Panel title={t('ui.an_devices')} icon={<MonitorSmartphone />} d={d} lists={d?.tech} dims={['device', 'browser', 'os']} rowLabel={rowLabel}
          onFilter={setFilter} canFilter={canFilter} onDetails={setDetails} active={state.filters} />
        <ConversionsCard d={d} defs={conversions} money={money} filtered={filters.length > 0} onDetails={setDetails} />
      </div>

      {details && <DetailsModal endpoint={endpoint} queryKey={queryKey} state={state} dim={details.dim} title={details.title} onClose={() => setDetails(null)}
        rowLabel={rowLabel} exportHref={exportHref(details.dim)} />}
    </div>
  );
}

/** A campaign row's conversions as a line under its name ("2 sign-ups · 1 paid order · 29,00 €"). */
function convLine(r: Row, defs: ConversionDef[], currency: string, money: (cents: number, currency: string) => string, lang: string): string {
  if (!r.conv) return '';
  const parts: string[] = [];
  for (const def of defs) {
    const c = r.conv[def.key];
    if (!c) continue;
    if (def.money) { if (c.cents > 0) parts.push(money(c.cents, currency)); } else if (c.count > 0) parts.push(`${c.count.toLocaleString(lang)} ${def.label}`);
  }
  return parts.join(' · ');
}

function Kpi({ label, tip, value, delta, versus, loading }: {
  label: string; tip: string; value: string; delta?: { pct: number | null; good: boolean | null };
  /** what the change is against, by its days ("vs. 1 Nov – 3 Nov") */
  versus: string; loading: boolean;
}) {
  const { t } = useI18n();
  return (
    <div className="rounded-lg border border-border bg-surface px-4 py-3">
      <div className="flex items-center gap-1.5">
        <span className="min-w-0 truncate text-[11px] font-semibold tracking-wide text-muted uppercase">{label}</span>
        <InfoTip label={label}>{tip}</InfoTip>
      </div>
      {loading ? <Skeleton className="mt-2 h-7 w-20" /> : <div className="tabular mt-1.5 text-2xl leading-8 font-semibold tracking-tight text-text">{value}</div>}
      {!loading && delta && (
        <div className={cn('mt-0.5 flex items-center gap-1 text-xs', delta.good === true ? 'text-success' : delta.good === false ? 'text-danger' : 'text-text-2')} title={versus}>
          {delta.pct === null ? <span>{t('ui.an_no_prev')}</span> : (
            <>
              {delta.pct > 0 ? <ArrowUpRight className="size-3.5" aria-hidden /> : delta.pct < 0 ? <ArrowDownRight className="size-3.5" aria-hidden /> : <Minus className="size-3.5" aria-hidden />}
              <span className="tabular font-medium whitespace-nowrap">{delta.pct > 0 ? '+' : ''}{delta.pct} %</span>
              <span className="hidden truncate text-text-2 2xl:inline">{versus}</span>
              <span className="sr-only 2xl:hidden">{versus}</span>
            </>
          )}
        </div>
      )}
    </div>
  );
}

/** The main chart: two of the five figures over the period – the first as an area, the second as a line on its own axis. */
function ChartCard({ d, state, setState }: { d: Report | undefined; state: State; setState: (patch: Partial<State>) => void }) {
  const { t, lang } = useI18n();
  const m1 = state.m1, m2 = state.m2 === 'none' ? null : state.m2;
  const data = useMemo(() => (d?.series ?? []).map((p) => ({ t: p.t, a: metricOf(p, m1), b: m2 ? metricOf(p, m2) : null })), [d, m1, m2]);
  const g = d?.granularity ?? 'day';
  const empty = !!d && d.totals.visitors === 0 && d.totals.sessions === 0;
  const tick = (m: Metric) => (v: number) => fmtMetric(m, v, lang);
  const name = (m: Metric) => t(`ui.an_m_${m}`);
  const summary = d ? t('ui.an_chart_aria', { a: name(m1), b: m2 ? name(m2) : '–', from: fmtSlot(d.from, 'day', lang, true), to: fmtSlot(d.to, 'day', lang, true) }) : '';
  return (
    <Card>
      <CardHeader title={t('ui.an_chart')} icon={<BarChart3 />} description={d ? t(`ui.an_by_${g}`) : undefined} />
      <CardBody>
        <div className="mb-3 flex flex-wrap items-center gap-x-5 gap-y-2">
          <label className="flex items-center gap-2 text-xs text-text-2"><span className="size-2.5 rounded-sm" style={{ background: SERIES[0] }} aria-hidden />
            <Select aria-label={t('ui.an_series_1')} className="w-44" value={m1} onChange={(e) => setState({ m1: e.target.value as Metric, m2: e.target.value === state.m2 ? 'none' : state.m2 })}>
              {METRICS.map((m) => <option key={m} value={m}>{name(m)}</option>)}
            </Select></label>
          <label className="flex items-center gap-2 text-xs text-text-2"><span className="h-0.5 w-3.5 rounded" style={{ background: SERIES[1] }} aria-hidden />
            <Select aria-label={t('ui.an_series_2')} className="w-44" value={state.m2} onChange={(e) => setState({ m2: e.target.value as Metric | 'none' })}>
              <option value="none">{t('ui.an_series_none')}</option>
              {METRICS.filter((m) => m !== m1).map((m) => <option key={m} value={m}>{name(m)}</option>)}
            </Select></label>
        </div>
        {!d ? <Skeleton className="h-72" /> : empty ? <EmptyState icon={<BarChart3 />} title={t('ui.an_empty')} description={t('ui.an_empty_text')} /> : (
          <>
            <div className="h-72" role="img" aria-label={summary}>
              <ResponsiveContainer>
                <ComposedChart data={data} margin={{ top: 8, right: m2 ? 0 : 8, left: 0, bottom: 0 }}>
                  <defs><linearGradient id="an-area" x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stopColor={SERIES[0]} stopOpacity={0.28} /><stop offset="100%" stopColor={SERIES[0]} stopOpacity={0.03} /></linearGradient></defs>
                  <CartesianGrid vertical={false} stroke="var(--border)" />
                  <XAxis dataKey="t" tickFormatter={(v) => fmtSlot(String(v), g, lang)} tick={{ fontSize: 11, fill: 'var(--text-2)' }} axisLine={false} tickLine={false} minTickGap={28} />
                  <YAxis yAxisId="a" width={52} tickFormatter={tick(m1)} tick={{ fontSize: 11, fill: 'var(--text-2)' }} axisLine={false} tickLine={false} allowDecimals={m1 === 'bounce_rate'} domain={m1 === 'bounce_rate' ? [0, 1] : [0, 'auto']} />
                  {m2 && <YAxis yAxisId="b" orientation="right" width={56} tickFormatter={tick(m2)} tick={{ fontSize: 11, fill: 'var(--text-2)' }} axisLine={false} tickLine={false} allowDecimals={m2 === 'bounce_rate'} domain={m2 === 'bounce_rate' ? [0, 1] : [0, 'auto']} />}
                  <Tooltip cursor={{ stroke: 'var(--border-strong)' }} content={(p: { active?: boolean; label?: unknown; payload?: readonly { dataKey?: unknown; value?: unknown }[] }) => {
                    if (!p.active || !p.payload?.length) return null;
                    const v = (k: string) => p.payload!.find((x) => x.dataKey === k)?.value as number | null | undefined;
                    return (
                      <div className="rounded-lg border border-border bg-surface px-3 py-2 text-xs shadow-lg">
                        <p className="mb-1 font-medium text-text">{fmtSlot(String(p.label), g, lang, true)}</p>
                        <p className="flex items-center gap-2 text-text-2"><span className="size-2 rounded-sm" style={{ background: SERIES[0] }} />{name(m1)}<span className="tabular ml-auto pl-4 font-semibold text-text">{fmtMetric(m1, v('a') ?? null, lang)}</span></p>
                        {m2 && <p className="flex items-center gap-2 text-text-2"><span className="h-0.5 w-2 rounded" style={{ background: SERIES[1] }} />{name(m2)}<span className="tabular ml-auto pl-4 font-semibold text-text">{fmtMetric(m2, v('b') ?? null, lang)}</span></p>}
                      </div>
                    );
                  }} />
                  <Area yAxisId="a" type="monotone" dataKey="a" name={name(m1)} stroke={SERIES[0]} strokeWidth={2} fill="url(#an-area)" connectNulls dot={false} activeDot={{ r: 4 }} isAnimationActive={false} />
                  {m2 && <Line yAxisId="b" type="monotone" dataKey="b" name={name(m2)} stroke={SERIES[1]} strokeWidth={2} dot={false} connectNulls activeDot={{ r: 4 }} isAnimationActive={false} />}
                </ComposedChart>
              </ResponsiveContainer>
            </div>
            {/* the same numbers for a screen reader */}
            <table className="sr-only">
              <caption>{summary}</caption>
              <thead><tr><th scope="col">{t('ui.an_date')}</th><th scope="col">{name(m1)}</th>{m2 && <th scope="col">{name(m2)}</th>}</tr></thead>
              <tbody>{(d.series ?? []).map((p) => <tr key={p.t}><th scope="row">{fmtSlot(p.t, g, lang, true)}</th><td>{fmtMetric(m1, metricOf(p, m1), lang)}</td>{m2 && <td>{fmtMetric(m2, metricOf(p, m2), lang)}</td>}</tr>)}</tbody>
            </table>
          </>
        )}
      </CardBody>
    </Card>
  );
}

/** Which number a list shows beside the name. */
const VALUE: Record<string, 'visitors' | 'sessions' | 'views'> = { entry: 'sessions', exit: 'sessions', notfound: 'views', item: 'views' };
const valueKey = (dim: string) => VALUE[dim] ?? 'visitors';
const valueHead = (dim: string) => ({ visitors: 'ui.an_m_visitors', sessions: 'ui.an_m_sessions', views: 'ui.an_col_count' })[valueKey(dim)];

function RowList({ dim, rows, rowLabel, mono, onPick, picked, sub }: {
  dim: string; rows: Row[]; rowLabel: (dim: string, key: string) => string; mono?: boolean;
  onPick?: (key: string) => void; picked?: string; sub?: (r: Row) => string;
}) {
  const { t, lang } = useI18n();
  const k = valueKey(dim);
  const max = Math.max(1, ...rows.map((r) => r[k]));
  return (
    <div>
      <div className="flex items-center justify-between px-2 pb-1 text-[11px] font-medium tracking-wide text-muted uppercase"><span>{t(`ui.an_dim_${dim}`)}</span><span>{t(valueHead(dim))}</span></div>
      <ul className="space-y-0.5">
        {rows.map((r) => {
          const on = picked !== undefined && picked === filterValue(r.key);
          const extra = sub?.(r);
          const body = (
            <>
              <span className="absolute inset-y-0.5 left-0 rounded bg-primary/10" style={{ width: `${share(r[k], max)}%` }} aria-hidden />
              <span className="relative min-w-0 flex-1">
                <span className={cn('block truncate', mono && 'font-mono text-[13px]')} title={r.key}>{rowLabel(dim, r.key)}</span>
                {extra && <span className="block truncate text-xs text-text-2">{extra}</span>}
              </span>
              <span className="tabular relative shrink-0 font-medium text-text">{r[k].toLocaleString(lang)}</span>
            </>
          );
          const cls = cn('relative flex w-full items-center gap-3 rounded px-2 py-1.5 text-left text-sm text-text', on && 'ring-1 ring-primary/40');
          return (
            <li key={r.key}>
              {onPick ? <button type="button" className={cn(cls, 'hover:bg-surface-2 focus-visible:outline-2 focus-visible:outline-primary')} aria-pressed={on} title={t('ui.an_filter_by')} onClick={() => onPick(r.key)}>{body}</button> : <div className={cls}>{body}</div>}
            </li>
          );
        })}
      </ul>
    </div>
  );
}

/** A card of breakdowns: one list per tab, the top rows with a bar behind each; a row filters the report, "Details" opens the full list. */
function Panel({ title, icon, d, lists, dims, rowLabel, mono, onFilter, canFilter, onDetails, active, sub, emptyHint }: {
  title: string; icon: ReactNode; d: Report | undefined; lists: Record<string, Row[]> | undefined; dims: string[];
  rowLabel: (dim: string, key: string) => string; mono?: boolean;
  onFilter: (dim: FilterName, key: string | null) => void; canFilter: (dim: string) => dim is FilterName;
  onDetails: (v: { dim: string; title: string }) => void; active: State['filters'];
  sub?: (r: Row) => string; emptyHint?: Record<string, string>;
}) {
  const { t } = useI18n();
  const [tab, setTab] = useState(dims[0]);
  const dim = dims.includes(tab) ? tab : dims[0];
  const rows = lists?.[dim];
  return (
    <Card>
      <CardHeader title={title} icon={icon} actions={rows && rows.length > 0 && <Button size="sm" variant="ghost" onClick={() => onDetails({ dim, title: `${title} · ${t(`ui.an_tab_${dim}`)}` })}>{t('ui.an_details')}</Button>} />
      <CardBody className="space-y-3">
        {dims.length > 1 && <Segmented size="sm" value={dim} onChange={setTab} options={dims.map((x) => ({ value: x, label: t(`ui.an_tab_${x}`) }))} />}
        {!d || !rows ? <div className="space-y-2">{[0, 1, 2, 3, 4].map((i) => <Skeleton key={i} className="h-7" />)}</div>
          : rows.length === 0 ? <EmptyState title={emptyHint?.[dim] ?? t('ui.an_empty_rows')} />
          : <RowList dim={dim} rows={rows} rowLabel={rowLabel} mono={mono} sub={sub} picked={canFilter(dim) ? active[dim] : undefined}
              onPick={canFilter(dim) ? (key) => onFilter(dim, active[dim] === filterValue(key) ? null : key) : undefined} />}
      </CardBody>
    </Card>
  );
}

/** Events and conversions: what the application counts beyond page views, with the rate against the sessions. */
function ConversionsCard({ d, defs, money, filtered, onDetails }: {
  d: Report | undefined; defs: ConversionDef[]; money: (cents: number, currency: string) => string; filtered: boolean;
  onDetails: (v: { dim: string; title: string }) => void;
}) {
  const { t, lang } = useI18n();
  const tabs = [...(defs.length ? ['conversions'] : []), 'events', 'items'];
  const [tab, setTab] = useState(tabs[0]);
  const cur = tabs.includes(tab) ? tab : tabs[0];
  // a rate against the sessions only where sessions were counted for the whole period
  const sessions = d && (!d.sessions_since || d.sessions_since > d.from) ? 0 : d?.totals.sessions ?? 0;
  const events = (d?.events ?? []);
  const rows = defs.flatMap((def) => (d?.conversions ?? []).filter((c) => c.key === def.key).map((c) => ({ def, c })));
  const th = 'pb-1.5 font-medium';
  return (
    <Card className="lg:col-span-2">
      <CardHeader title={t('ui.an_conversions')} icon={<Target />}
        actions={cur === 'items' && !!d?.items.length && <Button size="sm" variant="ghost" onClick={() => onDetails({ dim: 'item', title: `${t('ui.an_conversions')} · ${t('ui.an_tab_items')}` })}>{t('ui.an_details')}</Button>} />
      <CardBody className="space-y-3">
        {tabs.length > 1 && <Segmented size="sm" value={cur} onChange={setTab} options={tabs.map((x) => ({ value: x, label: t(`ui.an_tab_${x}`) }))} />}
        {!d ? <div className="space-y-2">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-7" />)}</div> : cur === 'conversions' ? (
          <>
            <table className="w-full text-sm">
              <thead><tr className="text-left text-[11px] tracking-wide text-muted uppercase"><th className={th}>{t('ui.an_conversion')}</th><th className={cn(th, 'text-right')}>{t('ui.an_col_total')}</th>
                <th className={cn(th, 'hidden text-right sm:table-cell')}>{t('ui.an_vs_prev_short')}</th><th className={cn(th, 'text-right')}>{t('ui.an_col_rate')}</th></tr></thead>
              <tbody className="divide-y divide-border">
                {rows.map(({ def, c }) => {
                  const ch = c.prev ? change(def.money ? c.cents : c.count, def.money ? c.prev.cents : c.prev.count) : null;
                  return (
                    <tr key={def.label + (c.currency ?? '')}>
                      <td className="py-1.5 pr-3 text-text">{def.label}{def.money && c.currency && rows.filter((x) => x.def === def).length > 1 && <span className="text-text-2"> ({c.currency})</span>}</td>
                      <td className="tabular py-1.5 text-right font-medium text-text">{def.money ? money(c.cents, c.currency || d.currency || 'EUR') : c.count.toLocaleString(lang)}</td>
                      <td className={cn('tabular hidden py-1.5 text-right text-xs sm:table-cell', ch?.good === true ? 'text-success' : ch?.good === false ? 'text-danger' : 'text-text-2')}>
                        {ch === null || ch.pct === null ? '–' : `${ch.pct > 0 ? '+' : ''}${ch.pct} %`}</td>
                      <td className="tabular py-1.5 text-right text-text-2">{def.money ? '' : fmtRate(convRate(c.count, sessions), lang)}</td>
                    </tr>
                  );
                })}
                {rows.length === 0 && <tr><td colSpan={4} className="py-6 text-center text-text-2">{t('ui.an_empty_rows')}</td></tr>}
              </tbody>
            </table>
            <p className="text-xs text-text-2">{t('ui.an_conv_hint')}{filtered ? ` ${t('ui.an_conv_unfiltered')}` : ''}</p>
          </>
        ) : cur === 'events' ? (
          events.length === 0 ? <EmptyState title={t('ui.an_no_events')} /> : (
            <>
              <table className="w-full text-sm">
                <thead><tr className="text-left text-[11px] tracking-wide text-muted uppercase"><th className={th}>{t('ui.an_event')}</th><th className={cn(th, 'text-right')}>{t('ui.an_col_count')}</th>
                  <th className={cn(th, 'text-right')}>{t('ui.an_m_visitors')}</th><th className={cn(th, 'text-right')}>{t('ui.an_col_rate')}</th></tr></thead>
                <tbody className="divide-y divide-border">
                  {events.map((e) => (
                    <tr key={e.kind}><td className="py-1.5 pr-3 text-text">{['notfound', 'package', 'checkout', 'signup', 'trial'].includes(e.kind) ? t(`ui.an_ev_${e.kind}`) : e.kind}</td>
                      <td className="tabular py-1.5 text-right font-medium text-text">{e.count.toLocaleString(lang)}</td>
                      <td className="tabular py-1.5 text-right text-text">{e.visitors.toLocaleString(lang)}</td>
                      <td className="tabular py-1.5 text-right text-text-2">{fmtRate(convRate(e.visitors, sessions), lang)}</td></tr>
                  ))}
                </tbody>
              </table>
              <p className="text-xs text-text-2">{t('ui.an_events_hint')}</p>
            </>
          )
        ) : d.items.length === 0 ? <EmptyState title={t('ui.an_no_items')} />
          : <RowList dim="item" rows={d.items} rowLabel={(_, k) => k} />}
      </CardBody>
    </Card>
  );
}

const PAGE = 50;

/** The full list of a breakdown, paged, with its export. */
function DetailsModal({ endpoint, queryKey, state, dim, title, onClose, rowLabel, exportHref }: {
  endpoint: string; queryKey: string; state: State; dim: string; title: string; onClose: () => void;
  rowLabel: (dim: string, key: string) => string; exportHref: string;
}) {
  const { t, lang } = useI18n();
  const [offset, setOffset] = useState(0);
  const qs = apiQuery(state, { dim, offset, limit: PAGE });
  const q = useQuery({ queryKey: [queryKey, 'list', qs], queryFn: () => api<List>('GET', `${endpoint}/list?${qs}`), placeholderData: keepPreviousData, retry: false });
  const l = q.data;
  const n = (v: number) => v.toLocaleString(lang);
  const th = 'px-3 py-2 font-medium';
  return (
    <Modal open onClose={onClose} title={title} width={720}
      footer={<>
        <a className={buttonClass({ size: 'sm' })} href={exportHref} download><Download />{t('ui.an_export')}</a>
        <span className="flex-1" />
        {l && l.total > PAGE && (
          <span className="flex items-center gap-2 text-xs text-text-2">
            {t('ui.an_list_range', { from: n(l.total ? l.offset + 1 : 0), to: n(l.offset + l.rows.length), total: n(l.total) })}
            <Button size="sm" disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - PAGE))}>{t('ui.an_prev')}</Button>
            <Button size="sm" disabled={offset + PAGE >= l.total} onClick={() => setOffset(offset + PAGE)}>{t('ui.an_next')}</Button>
          </span>
        )}
        <Button size="sm" onClick={onClose}>{t('ui.close')}</Button>
      </>}>
      {q.error ? <Alert tone="danger" title={t('ui.an_error_title')}>{(q.error as Error).message}</Alert> : !l ? <Skeleton className="h-64" /> : l.rows.length === 0 ? <EmptyState title={t('ui.an_empty_rows')} /> : (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="bg-surface-2 text-left text-xs text-muted"><tr>
              <th className={th}>{t(`ui.an_dim_${dim}`)}</th><th className={cn(th, 'text-right')}>{t('ui.an_m_visitors')}</th>
              <th className={cn(th, 'text-right')}>{t('ui.an_m_sessions')}</th><th className={cn(th, 'text-right')}>{t(dim === 'notfound' || dim === 'item' ? 'ui.an_col_count' : 'ui.an_m_views')}</th>
            </tr></thead>
            <tbody className="divide-y divide-border">
              {l.rows.map((r) => (
                <tr key={r.key}><td className="max-w-0 truncate px-3 py-1.5 text-text" style={{ width: '55%' }} title={r.key}>{rowLabel(dim, r.key)}</td>
                  <td className="tabular px-3 py-1.5 text-right">{n(r.visitors)}</td><td className="tabular px-3 py-1.5 text-right">{n(r.sessions)}</td><td className="tabular px-3 py-1.5 text-right">{n(r.views)}</td></tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Modal>
  );
}
