import { CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts';
import { useI18n } from '../lib/i18n';
import { fmtBps } from '../lib/engineStatus';
import { chartRows, rateTick, seriesNow, type LoadPoint } from '../lib/serverPage';

// The server page's four small charts (#145): CPU, RAM, disk (%) and the network
// (Mbit/s, in and out) over the last 24 hours, one point per minute. Loaded with the
// page's Overview only (recharts is large).

const SERIES = ['var(--series-1)', 'var(--series-2)'];
const axis = { stroke: 'var(--muted)', fontSize: 11, tickLine: false, axisLine: false } as const;

type Key = 'cpu' | 'mem' | 'disk' | 'in' | 'out';

function Tip({ active, label, payload, fmt, lang }: {
  active?: boolean; label?: number; payload?: { name?: string; value?: number | null; color?: string }[]; fmt: (v: number) => string; lang: string;
}) {
  if (!active || !payload?.length || label == null) return null;
  return (
    <div className="rounded-md border border-border bg-surface px-3 py-2 text-xs shadow-pop">
      <div className="mb-1 font-medium text-text">{new Date(label).toLocaleString(lang, { weekday: 'short', hour: '2-digit', minute: '2-digit' })}</div>
      {payload.map((p) => (
        <div key={p.name} className="flex items-center gap-2 text-text-2">
          <span className="size-2 rounded-full" style={{ background: p.color }} />
          <span className="min-w-0 flex-1 truncate">{p.name}</span>
          <span className="tabular font-medium text-text">{p.value == null ? '–' : fmt(p.value)}</span>
        </div>
      ))}
    </div>
  );
}

const pct = (v: number) => `${Math.round(v)} %`;
const mbit = (v: number) => fmtBps(v * 1e6);

function Small({ title, rows, keys, names, fmt, max, now }: {
  title: string; rows: ReturnType<typeof chartRows>; keys: Key[]; names: string[]; fmt: (v: number) => string; max?: number; now: string;
}) {
  const { lang } = useI18n();
  const tick = (v: number) => new Date(v).toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' });
  return (
    <div className="min-w-0 rounded-lg border border-border p-4">
      <div className="mb-2 flex items-baseline justify-between gap-2 text-[13px]">
        <span className="font-medium text-text">{title}</span>
        <span className="tabular text-text-2">{now}</span>
      </div>
      <div className="h-24 sm:h-32">
        <ResponsiveContainer>
          <LineChart data={rows} margin={{ top: 4, right: 4, left: -8, bottom: 0 }}>
            <CartesianGrid stroke="var(--border)" vertical={false} />
            <XAxis dataKey="t" type="number" scale="time" domain={['dataMin', 'dataMax']} tickFormatter={tick} minTickGap={48} {...axis} />
            {max ? <YAxis width={36} domain={[0, max]} ticks={[0, 50, 100]} {...axis} />
              : <YAxis width={48} domain={[0, 'auto']} tickFormatter={rateTick} allowDecimals {...axis} />}
            <Tooltip content={<Tip fmt={fmt} lang={lang} />} cursor={{ stroke: 'var(--border-strong)' }} />
            {keys.map((k, i) => (
              <Line key={k} type="monotone" dataKey={k} name={names[i]} stroke={SERIES[i]} strokeWidth={1.5} dot={false} connectNulls={false}
                activeDot={{ r: 3, strokeWidth: 2, stroke: 'var(--surface)' }} isAnimationActive={false} />
            ))}
          </LineChart>
        </ResponsiveContainer>
      </div>
    </div>
  );
}

export default function ServerCharts({ points }: { points: LoadPoint[] }) {
  const { t } = useI18n();
  const rows = chartRows(points);
  const now = (k: Key, f: (v: number) => string) => { const v = seriesNow(rows, k).now; return v == null ? '–' : f(v); };
  return (
    <div className="grid gap-4 sm:grid-cols-2">
      <Small title={t('admin.srv_col_cpu')} rows={rows} keys={['cpu']} names={[t('admin.srv_col_cpu')]} fmt={pct} max={100} now={now('cpu', pct)} />
      <Small title={t('admin.srv_col_ram')} rows={rows} keys={['mem']} names={[t('admin.srv_col_ram')]} fmt={pct} max={100} now={now('mem', pct)} />
      <Small title={t('admin.srv_disk_fullest_title')} rows={rows} keys={['disk']} names={[t('admin.srv_disk_short')]} fmt={pct} max={100} now={now('disk', pct)} />
      <Small title={t('admin.srv_col_network')} rows={rows} keys={['out', 'in']} names={[t('admin.srv_net_out'), t('admin.srv_net_in')]}
        fmt={mbit} now={`↑ ${now('out', mbit)}`} />
    </div>
  );
}
