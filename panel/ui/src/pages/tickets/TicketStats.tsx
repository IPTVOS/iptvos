import { useState } from 'react';
import { Bar, BarChart, CartesianGrid, Legend, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts';
import { ArrowUpRight, Clock, Inbox, Mail, Timer, TrendingUp } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { useTicketStats } from '../../lib/tickets';
import { QualitySection } from './Quality';
import { Card, CardBody, CardHeader, DataTable, Segmented, Skeleton, StatCard, type Column, EmptyState } from '../../components/ui';

const fmtMinutes = (m: number | null, t: (k: string, v?: Record<string, string | number>) => string) => {
  if (m === null || m === undefined) return '—';
  if (m < 60) return t('admin.tk_minutes', { n: Math.max(1, Math.round(m)) });
  if (m < 60 * 48) return t('admin.tk_hours', { n: Math.round(m / 6) / 10 });
  return t('admin.tk_days', { n: Math.round(m / 144) / 10 });
};

/** Statistics of the tier: the team sees everything, an account its own and its tree's. */
export function TicketStatsView() {
  const { t, lang } = useI18n();
  const { isStaff } = useAuth();
  const [days, setDays] = useState<'7' | '30' | '90'>('30');
  const q = useTicketStats(Number(days));
  const s = q.data;
  if (!s) return <Skeleton className="h-96" />;
  const pct = (a: number, b: number) => (b > 0 ? `${Math.round((a / b) * 100)} %` : '—');
  const per = s.per_day.map((d) => ({ ...d, label: new Date(d.day + 'T00:00:00').toLocaleDateString(lang, { day: '2-digit', month: '2-digit' }) }));
  type H = (typeof s.by_handler)[number];
  const cols: Column<H>[] = [
    { key: 'name', header: t('admin.tk_handler'), sortValue: (h) => h.name, cell: (h) => <span className="text-text">{h.name || t('admin.tk_the_operator')}</span> },
    { key: 'created', header: t('admin.tk_st_created'), align: 'right', sortValue: (h) => h.created, cell: (h) => <span className="tabular">{h.created}</span> },
    { key: 'open', header: t('admin.tk_st_backlog'), align: 'right', sortValue: (h) => h.open, cell: (h) => <span className="tabular">{h.open}</span> },
    { key: 'frt', header: t('admin.tk_st_first'), align: 'right', sortValue: (h) => h.first_response_median_minutes ?? 1e9, cell: (h) => <span className="tabular">{fmtMinutes(h.first_response_median_minutes, t)}</span> },
    { key: 'esc', header: t('admin.tk_st_escalated'), align: 'right', sortValue: (h) => h.escalated, cell: (h) => <span className="tabular">{h.escalated} <span className="text-muted">({pct(h.escalated, h.created)})</span></span> },
  ];
  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between gap-3">
        <p className="text-[13px] text-text-2">{t(isStaff ? 'admin.tk_st_scope_team' : 'admin.tk_st_scope_account')}</p>
        <Segmented size="sm" value={days} onChange={setDays} options={(['7', '30', '90'] as const).map((d) => ({ value: d, label: t('admin.tk_st_days', { n: d }) }))} />
      </div>
      <div className="grid gap-5 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-6">
        <StatCard icon={<TrendingUp />} label={t('admin.tk_st_created')} value={s.created} sub={t('admin.tk_st_resolved_n', { n: s.resolved })} />
        <StatCard icon={<Inbox />} label={t('admin.tk_st_backlog')} value={s.backlog} sub={t('admin.tk_st_backlog_sub', { open: s.open_now, pending: s.pending_now, waiting: s.waiting_now })} />
        <StatCard icon={<Clock />} label={t('admin.tk_st_first')} value={fmtMinutes(s.first_response_median_minutes, t)} sub={t('admin.tk_st_median')} />
        <StatCard icon={<Timer />} label={t('admin.tk_st_resolution')} value={fmtMinutes(s.resolution_median_hours === null ? null : s.resolution_median_hours * 60, t)} sub={t('admin.tk_st_median')} />
        <StatCard icon={<ArrowUpRight />} label={t('admin.tk_st_escalated')} value={pct(s.escalated, s.created)} sub={t('admin.tk_st_escalated_n', { n: s.escalated })} />
        <StatCard icon={<Mail />} label={t('admin.tk_st_email')} value={pct(s.via_email, s.created)} sub={t('admin.tk_st_email_n', { n: s.via_email })} />
      </div>
      <Card>
        <CardHeader title={t('admin.tk_st_per_day')} />
        <CardBody>
          <div className="h-60" role="img" aria-label={t('admin.tk_st_per_day')}>
            <ResponsiveContainer width="100%" height="100%">
              <BarChart data={per} barGap={2} margin={{ top: 4, right: 4, bottom: 0, left: -16 }}>
                <CartesianGrid vertical={false} stroke="var(--border)" />
                <XAxis dataKey="label" tickLine={false} axisLine={false} tick={{ fill: 'var(--muted)', fontSize: 11 }} minTickGap={12} />
                <YAxis allowDecimals={false} tickLine={false} axisLine={false} tick={{ fill: 'var(--muted)', fontSize: 11 }} />
                <Tooltip cursor={{ fill: 'var(--surface-2)' }} contentStyle={{ background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 8, fontSize: 12, color: 'var(--text)' }} />
                <Legend verticalAlign="top" align="right" iconType="circle" wrapperStyle={{ fontSize: 12, color: 'var(--text-2)', paddingBottom: 8 }} />
                <Bar dataKey="created" name={t('admin.tk_st_created')} fill="var(--series-1)" radius={[4, 4, 0, 0]} maxBarSize={14} />
                <Bar dataKey="resolved" name={t('admin.tk_st_resolved')} fill="var(--series-2)" radius={[4, 4, 0, 0]} maxBarSize={14} />
              </BarChart>
            </ResponsiveContainer>
          </div>
        </CardBody>
      </Card>
      <div className="grid gap-4 lg:grid-cols-3">
        <TopList title={t('admin.tk_st_by_category')} rows={s.by_category.map((c) => ({ name: c.name || t('admin.tk_no_category'), count: c.count }))} />
        <TopList title={t('admin.tk_st_top_channels')} rows={s.top_channels} empty={t('admin.tk_st_no_channels')} />
        <TopList title={t('admin.tk_st_by_priority')} rows={s.by_priority.map((c) => ({ name: t(`admin.tk_prio_${c.name}`), count: c.count }))} />
      </div>
      <Card>
        <CardHeader title={t(isStaff ? 'admin.tk_st_by_handler_team' : 'admin.tk_st_by_handler')} />
        <DataTable rows={s.by_handler} columns={cols} rowKey={(h) => h.id ?? 0} defaultSort={{ key: 'created', dir: 'desc' }} />
      </Card>
      <QualitySection days={Number(days)} />
    </div>
  );
}

function TopList({ title, rows, empty }: { title: string; rows: { name: string; count: number }[]; empty?: string }) {
  const max = Math.max(1, ...rows.map((r) => r.count));
  return (
    <Card>
      <CardHeader title={title} />
      <CardBody className="space-y-2">
        {rows.length === 0 && <EmptyState title={empty ?? '—'} />}
        {rows.map((r) => (
          <div key={r.name} className="text-[13px]">
            <div className="flex justify-between gap-2"><span className="truncate text-text">{r.name}</span><span className="tabular text-text-2">{r.count}</span></div>
            <div className="mt-1 h-1.5 overflow-hidden rounded-full bg-surface-3"><div className="h-full rounded-full bg-[var(--series-1)]" style={{ width: `${(r.count / max) * 100}%` }} /></div>
          </div>
        ))}
      </CardBody>
    </Card>
  );
}
