import { useMemo } from 'react';
import { Link } from 'react-router';
import { ArrowRight, BellRing, ChartLine, ChevronRight } from 'lucide-react';
import { changePct, daySeries, waitingWork } from '../lib/dayCard';
import { useAuth } from '../lib/auth';
import { fmtGB, fmtKbps, formatLocale } from '../lib/format';
import { useI18n } from '../lib/i18n';
import { useInbox, useProviders, useStatistics } from '../lib/queries';
import { useTicketCounts } from '../lib/tickets';
import { Card, CardBody, CardHeader, cn, Sparkline } from '../components/ui';

const SLOTS = 48; // half hours
const dot = { danger: 'bg-danger', warning: 'bg-warning', info: 'bg-primary' } as const;

/** The dashboard's day: the last 24 hours and what waits for a person. Side by side and equally high; each is left out when it is empty. */
export function DayCards() {
  const { t } = useI18n();
  const { canSee } = useAuth();
  const stats = useStatistics('24h', canSee('/statistics')).data;
  const providers = useProviders().data;
  const inbox = useInbox().data;
  const tickets = useTicketCounts(canSee('/tickets')).data;
  const waiting = useMemo(() => waitingWork({ providers, inbox, tickets: tickets?.open }, canSee), [providers, inbox, tickets, canSee]);
  const series = useMemo(() => (stats ? daySeries(stats.servers, stats.since, SLOTS) : null), [stats]);
  const day = !!stats && stats.servers.some((s) => s.points.length > 0);
  if (!day && waiting.length === 0) return null;
  const ago = (n: number) => t('admin.day_hours_ago', { n: (n / 2).toLocaleString(formatLocale()) });
  const tot = stats?.totals, prev = stats?.previous;
  return (
    <div className={cn('mb-5 grid gap-5', day && waiting.length > 0 && 'lg:grid-cols-2')}>
      {day && tot && series && (
        <Card className="h-full">
          <CardHeader icon={<ChartLine />} title={t('admin.day_title')} description={t(prev ? 'admin.day_sub' : 'admin.day_sub_first')}
            actions={<Link to="/statistics" className="inline-flex items-center gap-1 text-[13px] font-medium text-primary hover:underline">{t('admin.nav_statistics')}<ArrowRight className="size-3.5" /></Link>} />
          <CardBody className={cn('grid gap-4', waiting.length === 0 && 'sm:grid-cols-2')}>
            <Figure label={t('admin.stats_peak_viewers')} value={tot.peak_viewers.toLocaleString(formatLocale())} change={changePct(tot.peak_viewers, prev?.peak_viewers)}
              sub={t('admin.day_avg', { n: Math.round(tot.avg_viewers).toLocaleString(formatLocale()) })}
              chart={<Sparkline values={series.viewers} width={120} height={40} minutesAgo={ago} summary={`${t('admin.stats_viewers')}, ${t('admin.day_title')}`} />} />
            <Figure label={t('admin.stats_peak_bandwidth')} value={fmtKbps(tot.peak_tx_kbps)} change={changePct(tot.peak_tx_kbps, prev?.peak_tx_kbps)}
              sub={t('admin.day_sent', { v: fmtGB(tot.data_out_gb) })}
              chart={<Sparkline values={series.tx} width={120} height={40} format={(v) => fmtKbps(v)} minutesAgo={ago} summary={`${t('admin.stats_bandwidth')}, ${t('admin.day_title')}`} />} />
          </CardBody>
        </Card>
      )}
      {waiting.length > 0 && (
        <Card className="h-full">
          <CardHeader icon={<BellRing />} title={t('admin.wait_title')} description={t('admin.wait_sub')} />
          <ul className="divide-y divide-border">
            {waiting.map((w) => (
              <li key={w.key}>
                <Link to={w.to} className="flex items-center gap-3 px-5 py-2.5 text-sm text-text hover:bg-surface-2">
                  <span className={cn('size-2 shrink-0 rounded-full', dot[w.tone])} aria-hidden />
                  <span className="min-w-0 flex-1">{t(w.text, w.args)}</span>
                  <ChevronRight className="size-4 shrink-0 text-muted" aria-hidden />
                </Link>
              </li>
            ))}
          </ul>
        </Card>
      )}
    </div>
  );
}

/** A figure of the day: its name, the value with the change to the day before, one line of context, the day's course. */
function Figure({ label, value, change, sub, chart }: { label: string; value: string; change: number | null; sub: string; chart: React.ReactNode }) {
  const { t } = useI18n();
  return (
    <div className="flex items-end justify-between gap-4">
      <div className="min-w-0 space-y-1">
        <p className="text-[13px] text-text-2">{label}</p>
        <p className="tabular flex flex-wrap items-baseline gap-x-2 text-xl font-semibold text-text">{value}
          {change !== null && <span className="text-xs font-medium whitespace-nowrap text-text-2" title={t('admin.day_change_hint')}>{change > 0 ? '+' : change < 0 ? '−' : '±'}{Math.abs(change).toLocaleString(formatLocale())} %</span>}
        </p>
        <p className="tabular text-xs text-muted">{sub}</p>
      </div>
      {chart}
    </div>
  );
}
