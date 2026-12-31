import { Link } from 'react-router';
import { AlarmClock, ShieldCheck, Siren, Star, Timer } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { useQuality, type Quality } from '../../lib/tickets';
import { fmtRelative, fmtShare, fixed } from '../../lib/format';
import { Card, CardBody, CardHeader, DataTable, Skeleton, StatCard, type Column, EmptyState } from '../../components/ui';
import { Stars } from './Rating';


/** Service quality: SLA kept, overdue now, satisfaction (CSAT) and the latest ratings. */
export function QualitySection({ days }: { days: number }) {
  const { t, lang } = useI18n();
  const q = useQuality(days).data;
  if (!q) return <Skeleton className="h-48" />;
  const max = Math.max(1, ...q.rating_dist);
  type H = Quality['per_handler'][number];
  const cols: Column<H>[] = [
    { key: 'name', header: t('admin.tk_handler'), sortValue: (h) => h.name, cell: (h) => <span className="text-text">{h.name || t('admin.tk_the_operator')}</span> },
    { key: 'sla', header: t('admin.tk_q_first_met'), align: 'right', sortValue: (h) => (h.first_total ? h.first_met / h.first_total : -1), cell: (h) => <span className="tabular">{fmtShare(h.first_met, h.first_total)}</span> },
    { key: 'csat', header: t('admin.tk_q_csat'), align: 'right', sortValue: (h) => h.rating_avg ?? -1,
      cell: (h) => <span className="tabular">{h.rating_avg === null ? '—' : `${fixed(h.rating_avg, 1)} / 5`} <span className="text-muted">({h.ratings})</span></span> },
  ];
  return (
    <div className="space-y-4">
      <h3 className="pt-2 text-[15px] font-semibold text-text">{t('admin.tk_q_title')}</h3>
      <div className="grid gap-5 sm:grid-cols-2 lg:grid-cols-5">
        <StatCard icon={<ShieldCheck />} label={t('admin.tk_q_first_met')} value={fmtShare(q.first_met, q.first_total)} sub={t('admin.tk_q_of', { a: q.first_met, b: q.first_total })} />
        <StatCard icon={<Timer />} label={t('admin.tk_q_res_met')} value={fmtShare(q.res_met, q.res_total)} sub={t('admin.tk_q_of', { a: q.res_met, b: q.res_total })} />
        <StatCard icon={<AlarmClock />} label={t('admin.tk_q_overdue')} value={q.overdue_now} sub={<Link className="underline" to="/tickets?overdue=1">{t('admin.tk_q_overdue_show')}</Link>} />
        <StatCard icon={<Star />} label={t('admin.tk_q_csat')} value={q.rating_avg === null ? '—' : `${fixed(q.rating_avg, 1)} / 5`} sub={t('admin.tk_q_ratings_n', { n: q.ratings })} />
        <StatCard icon={<Siren />} label={t('admin.tk_q_incidents')} value={q.incidents} sub={t('admin.tk_q_incidents_sub')} />
      </div>
      <div className="grid gap-4 lg:grid-cols-3">
        <Card>
          <CardHeader title={t('admin.tk_q_dist')} />
          <CardBody className="space-y-1.5">
            {[5, 4, 3, 2, 1].map((n) => {
              const c = q.rating_dist[n - 1] ?? 0;
              return (
                <div key={n} className="flex items-center gap-2 text-[13px]" title={`${n}★: ${c}`}>
                  <span className="w-6 tabular text-text-2">{n}★</span>
                  <div className="h-2.5 flex-1 overflow-hidden rounded-full bg-surface-2">
                    <div className="h-full rounded-full bg-[var(--series-1)]" style={{ width: `${(c / max) * 100}%` }} />
                  </div>
                  <span className="w-8 text-right tabular text-text-2">{c}</span>
                </div>
              );
            })}
          </CardBody>
        </Card>
        <Card className="lg:col-span-2">
          <CardHeader title={t('admin.tk_q_latest')} />
          <CardBody className="divide-y divide-border p-0!">
            {q.latest_ratings.length === 0 && <EmptyState title={t('admin.tk_q_no_ratings')} />}
            {q.latest_ratings.map((r) => (
              <Link key={r.ticket_id} to={`/tickets/${r.ticket_id}`} className="block px-4 py-2.5 hover:bg-surface-2">
                <div className="flex items-center gap-2 text-[13px]">
                  <Stars value={r.rating} />
                  <span className="truncate font-medium text-text">#{r.ticket_id} {r.subject}</span>
                  <span className="ml-auto shrink-0 text-muted">{r.handler} · {fmtRelative(r.at, lang)}</span>
                </div>
                {r.comment && <p className="mt-1 line-clamp-2 text-[13px] text-text-2">“{r.comment}”</p>}
              </Link>
            ))}
          </CardBody>
        </Card>
      </div>
      {q.per_handler.length > 1 && (
        <Card>
          <CardHeader title={t('admin.tk_q_per_handler')} />
          <DataTable rows={q.per_handler} columns={cols} rowKey={(h) => h.id ?? 0} defaultSort={{ key: 'csat', dir: 'desc' }} />
        </Card>
      )}
    </div>
  );
}
