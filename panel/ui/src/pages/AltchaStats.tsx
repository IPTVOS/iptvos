import { useQuery } from '@tanstack/react-query';
import { Bar, BarChart, ResponsiveContainer, Tooltip, XAxis } from 'recharts';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { EmptyState } from '../components/ui';

interface Day { day: string; issued: number; hard: number; passed: number; missing: number; invalid: number; replayed: number }

/** What ALTCHA did in the last two weeks: forms let through, refused, puzzles made harder for bot-like addresses. */
export function AltchaStats() {
  const { t, lang } = useI18n();
  const q = useQuery({ queryKey: ['altcha-stats'], queryFn: () => api<{ days: Day[] }>('GET', '/api/admin/settings/altcha?days=14'), refetchInterval: 60_000 });
  const days = q.data?.days ?? [];
  const sum = (k: keyof Omit<Day, 'day'>) => days.reduce((a, d) => a + d[k], 0);
  const refused = sum('missing') + sum('invalid');
  const tiles = [
    { label: t('admin.altcha_st_passed'), value: sum('passed'), hint: t('admin.altcha_st_passed_hint') },
    { label: t('admin.altcha_st_refused'), value: refused, hint: t('admin.altcha_st_refused_hint') },
    { label: t('admin.altcha_st_replayed'), value: sum('replayed'), hint: t('admin.altcha_st_replayed_hint') },
    { label: t('admin.altcha_st_hard'), value: sum('hard'), hint: t('admin.altcha_st_hard_hint') },
  ];
  const data = days.map((d) => ({
    label: new Date(d.day + 'T00:00:00Z').toLocaleDateString(lang, { day: '2-digit', month: '2-digit' }),
    passed: d.passed, refused: d.missing + d.invalid + d.replayed,
  }));
  return (
    <div className="space-y-3 border-t border-border pt-4">
      <div className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.altcha_st_title')}</div>
      <div className="grid grid-cols-2 gap-2 lg:grid-cols-4">
        {tiles.map((x) => (
          <div key={x.label} className="rounded-lg border border-border px-3 py-2" title={x.hint}>
            <div className="text-xl font-semibold text-text tabular">{x.value.toLocaleString(lang)}</div>
            <div className="text-xs text-text-2">{x.label}</div>
          </div>
        ))}
      </div>
      {days.some((d) => d.passed || d.missing || d.invalid || d.replayed) ? (
        <div className="h-28" role="img" aria-label={t('admin.altcha_st_chart')}>
          <ResponsiveContainer width="100%" height="100%">
            <BarChart data={data} barGap={1} margin={{ top: 4, right: 0, bottom: 0, left: 0 }}>
              <XAxis dataKey="label" tickLine={false} axisLine={false} tick={{ fill: 'var(--muted)', fontSize: 10 }} minTickGap={16} />
              <Tooltip cursor={{ fill: 'var(--surface-2)' }} contentStyle={{ background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 8, fontSize: 12, color: 'var(--text)' }} />
              <Bar dataKey="passed" name={t('admin.altcha_st_passed')} stackId="a" fill="var(--series-2)" maxBarSize={12} />
              <Bar dataKey="refused" name={t('admin.altcha_st_refused')} stackId="a" fill="var(--danger)" radius={[3, 3, 0, 0]} maxBarSize={12} />
            </BarChart>
          </ResponsiveContainer>
        </div>
      ) : <EmptyState title={t('admin.altcha_st_empty')} />}
    </div>
  );
}
