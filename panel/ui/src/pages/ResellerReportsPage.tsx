import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Coins, Download, FileBarChart, Users } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { addMoneySums, fmtMoney, fmtMoneySums, type MoneySum } from '../lib/money';
import { useBillingSetup } from '../lib/queries';
import { Alert, buttonClass, Card, CardHeader, DataTable, EmptyState, Input, PageHeader, Skeleton, StatCard, type Column } from '../components/ui';

interface Row {
  account_id: number; username: string; role: string; parent_id: number | null; balance: number;
  credits_in: number; credits_used: number; credits_out: number; lines_created: number; lines_extended: number;
  lines_active: number; lines_total: number; paid_cents: number; paid: MoneySum[];
}
interface Month { month: string; in: number; used: number; lines: number }

/** Reseller reports: credits bought and used, lines created and extended per period. */
export function ResellerReportsPage() {
  const { t, lang } = useI18n();
  const { isStaff } = useAuth();
  // empty: this month, in the panel's time (the answer says which days)
  const [period, setPeriod] = useState({ from: '', to: '' });
  const q = new URLSearchParams(Object.entries(period).filter(([, day]) => day)).toString();
  const report = useQuery({ queryKey: ['reseller-reports', q], queryFn: () => api<{ from: string; to: string; resellers: Row[] }>('GET', `/api/admin/reseller-reports?${q}`) });
  const months = useQuery({ queryKey: ['reseller-months'], queryFn: () => api<Month[]>('GET', '/api/admin/reseller-reports/credits?months=12') });
  const currency = useBillingSetup(isStaff).data?.currency ?? 'EUR';
  const rows = report.data?.resellers;
  const from = period.from || report.data?.from || '';
  const to = period.to || report.data?.to || '';
  const money = (sums: MoneySum[]) => fmtMoneySums(sums, lang) || fmtMoney(0, currency, lang);
  const sum = useMemo(() => (rows ?? []).reduce((a, r) => ({
    in: a.in + r.credits_in, used: a.used + r.credits_used, created: a.created + r.lines_created, extended: a.extended + r.lines_extended,
  }), { in: 0, used: 0, created: 0, extended: 0 }), [rows]);
  const max = Math.max(1, ...(months.data ?? []).map((m) => Math.max(m.in, m.used)));
  const columns: Column<Row>[] = [
    { key: 'name', header: t('admin.col_account'), sortValue: (r) => r.username, cell: (r) => <span className="inline-flex items-center gap-2 font-medium text-text">{r.username}{r.role !== 'reseller' && <span className="text-xs font-normal text-muted">{t(`admin.role_${r.role}`)}</span>}</span> },
    { key: 'in', header: t('admin.rep_in'), align: 'right', sortValue: (r) => r.credits_in, cell: (r) => <span className="tabular">{r.credits_in}</span> },
    { key: 'used', header: t('admin.rep_used'), align: 'right', sortValue: (r) => r.credits_used, cell: (r) => <span className="tabular">{r.credits_used}</span> },
    { key: 'out', header: t('admin.rep_out'), align: 'right', hideBelow: 'lg', sortValue: (r) => r.credits_out, cell: (r) => <span className="tabular">{r.credits_out}</span> },
    { key: 'created', header: t('admin.rep_created'), align: 'right', sortValue: (r) => r.lines_created, cell: (r) => <span className="tabular">{r.lines_created}</span> },
    { key: 'extended', header: t('admin.rep_extended'), align: 'right', sortValue: (r) => r.lines_extended, cell: (r) => <span className="tabular">{r.lines_extended}</span> },
    { key: 'active', header: t('admin.rep_active'), align: 'right', hideBelow: 'md', sortValue: (r) => r.lines_active, cell: (r) => <span className="tabular">{r.lines_active} / {r.lines_total}</span> },
    { key: 'balance', header: t('admin.col_credits'), align: 'right', hideBelow: 'md', sortValue: (r) => r.balance, cell: (r) => <span className="tabular">{r.balance}</span> },
    ...(isStaff ? [{ key: 'paid', header: t('admin.rep_paid'), align: 'right' as const, hideBelow: 'lg' as const, sortValue: (r: Row) => r.paid_cents, cell: (r: Row) => <span className="tabular">{money(r.paid)}</span> }] : []),
  ];
  return (
    <>
      <PageHeader title={t('admin.nav_reseller_reports')} description={t('admin.rep_sub')}
        actions={<>
          <Input type="date" value={from} onChange={(e) => setPeriod({ from: e.target.value, to })} className="w-40!" aria-label={t('admin.rep_from')} />
          <Input type="date" value={to} onChange={(e) => setPeriod({ from, to: e.target.value })} className="w-40!" aria-label={t('admin.rep_to')} />
          <a href={`/api/admin/reseller-reports?${q}&format=csv`} className={buttonClass()}><Download />CSV</a>
        </>} />
      <div className="mb-5 grid gap-5 sm:grid-cols-2 xl:grid-cols-4">
        <StatCard label={t('admin.rep_in')} icon={<Coins />} accent="amber" loading={!rows} value={sum.in.toLocaleString(lang)} />
        <StatCard label={t('admin.rep_used')} icon={<Coins />} accent="orange" loading={!rows} value={sum.used.toLocaleString(lang)} />
        <StatCard label={t('admin.rep_created')} icon={<Users />} accent="violet" loading={!rows} value={sum.created.toLocaleString(lang)} sub={t('admin.rep_extended_n', { n: sum.extended })} />
        {isStaff && <StatCard label={t('admin.rep_paid')} icon={<FileBarChart />} accent="green" loading={!rows} value={money(addMoneySums((rows ?? []).map((r) => r.paid)))} />}
      </div>
      <Card className="mb-5">
        <CardHeader icon={<FileBarChart />} title={t('admin.rep_months')} description={t('admin.rep_months_sub')} />
        {months.isError && <Alert tone="danger" className="m-5">{(months.error as Error).message}</Alert>}
        {months.isLoading && <Skeleton className="m-5 h-44" />}
        {months.data && <div className="flex h-44 items-end gap-2 px-5 py-4" role="img" aria-label={t('admin.rep_months')}>
          {months.data.map((m) => (
            <div key={m.month} className="flex min-w-0 flex-1 flex-col items-center gap-1" title={`${m.month}: +${m.in} / −${m.used} · ${t('admin.rep_created')}: ${m.lines}`}>
              <div className="flex h-32 w-full items-end justify-center gap-0.5">
                <div className="w-1/2 max-w-4 rounded-t bg-[var(--series-4)]" style={{ height: `${(m.in / max) * 100}%` }} />
                <div className="w-1/2 max-w-4 rounded-t bg-[var(--series-2)]" style={{ height: `${(m.used / max) * 100}%` }} />
              </div>
              <span className="text-[11px] text-muted">{m.month.slice(5)}</span>
            </div>
          ))}
        </div>}
        <div className="flex gap-4 px-5 pb-4 text-xs text-text-2">
          <span className="inline-flex items-center gap-1.5"><span className="size-2.5 rounded-sm bg-[var(--series-4)]" />{t('admin.rep_in')}</span>
          <span className="inline-flex items-center gap-1.5"><span className="size-2.5 rounded-sm bg-[var(--series-2)]" />{t('admin.rep_used')}</span>
        </div>
      </Card>
      <Card>
        {report.isError && <Alert tone="danger" className="m-5">{(report.error as Error).message}</Alert>}
        <DataTable rows={rows} columns={columns} rowKey={(r) => r.account_id} loading={report.isLoading} defaultSort={{ key: 'used', dir: 'desc' }}
          empty={<EmptyState icon={<Users />} title={t('admin.rep_empty')} />} />
      </Card>
    </>
  );
}
