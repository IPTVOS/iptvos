import { useMemo, useState, type ReactNode } from 'react';
import { Area, AreaChart, Bar, BarChart, CartesianGrid, Legend, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts';
import { Activity, Database, Gauge, TrendingUp, Users } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { fmtKbps } from '../lib/format';
import { useStatistics, type StatRange } from '../lib/queries';
import { ViewingRanking } from './Ranking';
import { Alert, Card, CardBody, CardHeader, EmptyState, PageHeader, Segmented, Skeleton, StatCard } from '../components/ui';

// Categorical slots in fixed order (never cycled); values live in styles.css.
const SERIES = Array.from({ length: 8 }, (_, i) => `var(--series-${i + 1})`);

// kbit/s -> the Mbit/s axis: decimals below 10 Mbit/s, so small values do not all read "0" (#443)
export const mbitTick = (kbps: number) => {
  const m = kbps / 1000;
  if (m >= 1000) return `${(m / 1000).toFixed(1)}G`;
  if (m >= 10 || m === 0) return String(Math.round(m));
  return m >= 1 ? m.toFixed(1) : m.toFixed(2);
};
const fmtGB = (gb: number) => (gb >= 1000 ? `${(gb / 1000).toFixed(1)} TB` : `${gb.toFixed(gb < 10 ? 1 : 0)} GB`);

/** Tooltip in the panel's own look (text never wears the series color). */
function ChartTip({ active, label, payload, fmtLabel, fmtValue }: {
  active?: boolean; label?: string | number; payload?: { name?: string; value?: number; color?: string }[];
  fmtLabel: (v: string | number) => string; fmtValue: (v: number) => string;
}) {
  if (!active || !payload?.length) return null;
  return (
    <div className="rounded-md border border-border bg-surface px-3 py-2 text-xs shadow-pop">
      <div className="mb-1 font-medium text-text">{fmtLabel(label ?? '')}</div>
      {payload.map((p) => (
        <div key={p.name} className="flex items-center gap-2 text-text-2">
          <span className="size-2 rounded-full" style={{ background: p.color }} />
          <span className="min-w-0 flex-1 truncate">{p.name}</span>
          <span className="tabular font-medium text-text">{fmtValue(p.value ?? 0)}</span>
        </div>
      ))}
    </div>
  );
}

function ChartCard({ title, sub, children, height = 240 }: { title: ReactNode; sub?: ReactNode; children: ReactNode; height?: number }) {
  return (
    <Card>
      <CardHeader title={title} description={sub} />
      <CardBody className="pt-0"><div style={{ height }}>{children}</div></CardBody>
    </Card>
  );
}

const axis = { stroke: 'var(--muted)', fontSize: 11, tickLine: false, axisLine: false } as const;

export function StatisticsPage() {
  const { t, lang } = useI18n();
  const [range, setRange] = useState<StatRange>('24h');
  const q = useStatistics(range);
  const d = q.data;

  const time = (v: string | number) => {
    const dt = new Date(v);
    return range === '24h' ? dt.toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' })
      : range === '7d' ? dt.toLocaleString(lang, { weekday: 'short', hour: '2-digit', minute: '2-digit' })
      : dt.toLocaleDateString(lang, { day: '2-digit', month: '2-digit' });
  };
  const tick = (v: string | number) => {
    const dt = new Date(v);
    return range === '24h' ? dt.toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' })
      : range === '7d' ? dt.toLocaleDateString(lang, { weekday: 'short' })
      : dt.toLocaleDateString(lang, { day: '2-digit', month: '2-digit' });
  };

  // One row per bucket: viewers / lines (main) and tx per server.
  const { rows, servers } = useMemo(() => {
    const byT = new Map<string, Record<string, number | string>>();
    const servers = (d?.servers ?? []).map((s) => ({ id: s.id, name: s.id === 'main' ? t('admin.stats_main') : s.name }));
    for (const s of d?.servers ?? []) {
      for (const p of s.points) {
        const row = byT.get(p.t) ?? { t: p.t };
        row[`tx_${s.id}`] = p.tx_kbps;
        if (s.id === 'main') { row.viewers = p.viewers; row.lines = p.lines; }
        byT.set(p.t, row);
      }
    }
    return { rows: [...byT.values()].sort((a, b) => String(a.t).localeCompare(String(b.t))), servers };
  }, [d, t]);

  const tot = d?.totals;
  const noData = d && rows.length === 0;

  return (
    <>
      <PageHeader title={t('admin.nav_statistics')} description={t('admin.stats_sub')}
        actions={<Segmented value={range} onChange={setRange} options={(['24h', '7d', '30d', '90d'] as const).map((r) => ({ value: r, label: t(`admin.stats_range_${r}`) }))} />} />

      <div className="mb-5 grid grid-cols-2 gap-5 lg:grid-cols-4">
        <StatCard loading={!d} icon={<Users />} accent="violet" label={t('admin.stats_peak_viewers')} value={tot?.peak_viewers ?? 0}
          sub={tot?.peak_at ? time(tot.peak_at) : '–'} />
        <StatCard loading={!d} icon={<Activity />} accent="blue" label={t('admin.stats_avg_viewers')} value={(tot?.avg_viewers ?? 0).toLocaleString(lang, { maximumFractionDigits: 1 })}
          sub={t('admin.stats_peak_lines', { n: tot?.peak_lines ?? 0 })} />
        <StatCard loading={!d} icon={<Gauge />} accent="teal" label={t('admin.stats_peak_bandwidth')} value={fmtKbps(tot?.peak_tx_kbps ?? 0)} sub={t('admin.stats_all_servers')} />
        <StatCard loading={!d} icon={<Database />} accent="orange" label={t('admin.stats_data_out')} value={fmtGB(tot?.data_out_gb ?? 0)} sub={t('admin.stats_all_servers')} />
      </div>

      {q.isError ? <Alert tone="danger">{(q.error as Error).message}</Alert> : !d ? <Skeleton className="h-80" /> : noData ? (
        <Card><EmptyState icon={<TrendingUp />} title={t('admin.stats_empty')} description={t('admin.stats_empty_desc')} /></Card>
      ) : (
        <div className="space-y-5">
          <ChartCard title={t('admin.stats_viewers')} sub={t('admin.stats_viewers_sub')}>
            <ResponsiveContainer>
              <LineChart data={rows} margin={{ top: 8, right: 8, left: -12, bottom: 0 }}>
                <CartesianGrid stroke="var(--border)" vertical={false} />
                <XAxis dataKey="t" tickFormatter={tick} minTickGap={40} {...axis} />
                <YAxis allowDecimals={false} width={44} {...axis} />
                <Tooltip content={<ChartTip fmtLabel={time} fmtValue={(v) => v.toLocaleString(lang)} />} cursor={{ stroke: 'var(--border-strong)' }} />
                <Legend iconType="plainline" wrapperStyle={{ fontSize: 12, color: 'var(--text-2)' }} />
                <Line type="monotone" dataKey="viewers" name={t('admin.stats_series_viewers')} stroke={SERIES[0]} strokeWidth={2} dot={false} activeDot={{ r: 4, strokeWidth: 2, stroke: 'var(--surface)' }} isAnimationActive={false} />
                <Line type="monotone" dataKey="lines" name={t('admin.stats_series_lines')} stroke={SERIES[1]} strokeWidth={2} dot={false} activeDot={{ r: 4, strokeWidth: 2, stroke: 'var(--surface)' }} isAnimationActive={false} />
              </LineChart>
            </ResponsiveContainer>
          </ChartCard>

          <ChartCard title={`${t('admin.stats_bandwidth')} (Mbit/s)`} sub={t('admin.stats_bandwidth_sub')}>
            <ResponsiveContainer>
              <AreaChart data={rows} margin={{ top: 8, right: 8, left: 4, bottom: 0 }}>
                <CartesianGrid stroke="var(--border)" vertical={false} />
                <XAxis dataKey="t" tickFormatter={tick} minTickGap={40} {...axis} />
                <YAxis width={48} tickFormatter={mbitTick} {...axis} />
                <Tooltip content={<ChartTip fmtLabel={time} fmtValue={fmtKbps} />} cursor={{ stroke: 'var(--border-strong)' }} />
                <Legend iconType="plainline" wrapperStyle={{ fontSize: 12, color: 'var(--text-2)' }} />
                {servers.map((s, i) => (
                  <Area key={s.id} type="monotone" dataKey={`tx_${s.id}`} name={s.name} stackId="tx" stroke={SERIES[i % 8]} fill={SERIES[i % 8]} fillOpacity={0.18}
                    strokeWidth={2} isAnimationActive={false} />
                ))}
              </AreaChart>
            </ResponsiveContainer>
          </ChartCard>

          <div className="grid gap-5 lg:grid-cols-2">
            <ChartCard title={t('admin.stats_new_lines')} sub={t('admin.stats_per_day')} height={200}>
              <ResponsiveContainer>
                <BarChart data={d.days} margin={{ top: 8, right: 8, left: -12, bottom: 0 }} barCategoryGap={2}>
                  <CartesianGrid stroke="var(--border)" vertical={false} />
                  <XAxis dataKey="day" tickFormatter={(v: string) => new Date(v).toLocaleDateString(lang, { day: '2-digit', month: '2-digit' })} minTickGap={24} {...axis} />
                  <YAxis allowDecimals={false} width={44} {...axis} />
                  <Tooltip content={<ChartTip fmtLabel={(v) => new Date(v).toLocaleDateString(lang)} fmtValue={(v) => v.toLocaleString(lang)} />} cursor={{ fill: 'var(--surface-2)' }} />
                  <Bar dataKey="lines" name={t('admin.stats_new_lines')} fill={SERIES[0]} radius={[4, 4, 0, 0]} maxBarSize={28} isAnimationActive={false} />
                </BarChart>
              </ResponsiveContainer>
            </ChartCard>
            <ChartCard title={t('admin.stats_credits')} sub={t('admin.stats_credits_sub')} height={200}>
              <ResponsiveContainer>
                <BarChart data={d.days} margin={{ top: 8, right: 8, left: -12, bottom: 0 }} barCategoryGap={2}>
                  <CartesianGrid stroke="var(--border)" vertical={false} />
                  <XAxis dataKey="day" tickFormatter={(v: string) => new Date(v).toLocaleDateString(lang, { day: '2-digit', month: '2-digit' })} minTickGap={24} {...axis} />
                  <YAxis allowDecimals={false} width={44} {...axis} />
                  <Tooltip content={<ChartTip fmtLabel={(v) => new Date(v).toLocaleDateString(lang)} fmtValue={(v) => v.toLocaleString(lang)} />} cursor={{ fill: 'var(--surface-2)' }} />
                  <Bar dataKey="credits" name={t('admin.stats_credits')} fill={SERIES[1]} radius={[4, 4, 0, 0]} maxBarSize={28} isAnimationActive={false} />
                </BarChart>
              </ResponsiveContainer>
            </ChartCard>
          </div>

          <ViewingRanking />
        </div>
      )}
    </>
  );
}
