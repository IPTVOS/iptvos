import { Link } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { CircleAlert, CircleCheck, Clapperboard, HardDrive, Inbox, Lightbulb, MonitorPlay, Tv, TriangleAlert } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { fmtBytes, formatLocale } from '../../lib/format';
import { Alert, Card, CardBody, CardHeader, PageHeader, Skeleton, StatCard, cn } from '../../components/ui';

type Check = { key: string; level: 'ok' | 'warning' | 'critical'; count: number; detail?: string };
type Suggestion = { key: string; level: 'info' | 'warning'; count: number; count2?: number; bytes?: number; name?: string; link?: string };
type KindStats = { titles: number; in_library: number; files: number; bytes: number; episodes: number; res: Record<string, number>; servers: { node_id: number; name: string; files: number; bytes: number }[] };
type Overview = {
  checks: Check[]; movies: KindStats; series: KindStats; added: { day: string; movies: number; series: number }[];
  activity: { requests: number };
  suggestions: Suggestion[];
};

/** Where a missing piece is set up. */
const CHECK_LINK: Record<string, string> = {
  tmdb: '/settings#integrations', libraries: '/libraries', servers: '/libraries', disk: '/libraries',
};

export const useVodOverview = () => useQuery({ queryKey: ['vod-overview'], queryFn: () => api<Overview>('GET', '/api/admin/vod/overview'), refetchInterval: 30_000 });

/** The setup's gaps as a thin strip – shown on Movies and Series when TMDB (titles, posters, matching) is not set up. */
export function VodGaps() {
  const { t } = useI18n();
  const q = useVodOverview();
  const gaps = (q.data?.checks ?? []).filter((c) => c.level === 'critical' && c.key === 'tmdb');
  if (!gaps.length) return null;
  return (
    <Alert tone="warning" className="mb-4" title={t('admin.vo_gaps_title')}>
      <ul className="mt-1 space-y-1">
        {gaps.map((c) => (
          <li key={c.key} className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <span>{t(`admin.vo_check_${c.key}_missing`)}</span>
            <Link to={CHECK_LINK[c.key]} className="font-medium text-primary hover:underline">{t('admin.vo_set_up')}</Link>
          </li>
        ))}
      </ul>
    </Alert>
  );
}

/** The last 30 days, titles added per day (movies and series stacked). */
function AddedChart({ days }: { days: Overview['added'] }) {
  const { t, lang } = useI18n();
  const top = Math.max(1, ...days.map((d) => d.movies + d.series));
  return (
    <div>
      <div className="flex h-28 items-end gap-[3px]" role="img" aria-label={t('admin.vo_added')}>
        {days.map((d) => (
          <div key={d.day} className="group relative flex h-full flex-1 flex-col justify-end" title={`${new Date(d.day).toLocaleDateString(lang, { day: 'numeric', month: 'short' })}: ${d.movies} ${t('admin.movies')} · ${d.series} ${t('admin.series')}`}>
            {d.series > 0 && <div className="rounded-t-[2px] bg-[var(--series-2)]" style={{ height: `${(100 * d.series) / top}%` }} />}
            {d.movies > 0 && <div className={cn('bg-[var(--series-1)]', d.series === 0 && 'rounded-t-[2px]')} style={{ height: `${(100 * d.movies) / top}%` }} />}
            {d.movies + d.series === 0 && <div className="h-[2px] rounded bg-surface-3" />}
          </div>
        ))}
      </div>
      <div className="mt-2 flex items-center justify-between text-[11px] text-muted">
        <span>{days[0] && new Date(days[0].day).toLocaleDateString(lang, { day: 'numeric', month: 'short' })}</span>
        <span className="flex gap-3">
          <span className="flex items-center gap-1"><span className="size-2 rounded-sm bg-[var(--series-1)]" />{t('admin.nav_movies')}</span>
          <span className="flex items-center gap-1"><span className="size-2 rounded-sm bg-[var(--series-2)]" />{t('admin.nav_series')}</span>
        </span>
        <span>{t('admin.vo_today')}</span>
      </div>
    </div>
  );
}

/** VOD OS: is everything there that fills the libraries, what the libraries hold, what is going on and what could be better. */
export function VodOsPage() {
  const { t } = useI18n();
  const q = useVodOverview();
  const d = q.data;
  const problems = (d?.checks ?? []).filter((c) => c.level !== 'ok').length;
  const res = (k: string) => (d?.movies.res[k] ?? 0) + (d?.series.res[k] ?? 0);
  return (
    <>
      <PageHeader title={t('admin.nav_vod_os')} description={t('admin.vo_sub')} />
      {q.isError && <Alert tone="danger" className="mb-4">{(q.error as Error).message}</Alert>}
      {!d && !q.isError && <Skeleton className="h-96" />}
      {d && <>
        <Card className="mb-5">
          <CardHeader icon={problems ? <TriangleAlert /> : <CircleCheck />} title={problems ? t('admin.vo_setup_problems', { n: problems }) : t('admin.vo_setup_ok')} description={t('admin.vo_setup_sub')} />
          <CardBody className="grid gap-2 sm:grid-cols-2 xl:grid-cols-4">
            {d.checks.map((c) => (
              <div key={c.key} className={cn('flex items-start gap-2.5 rounded-lg border p-3 text-[13px]',
                c.level === 'critical' ? 'border-danger/40 bg-danger-soft/40' : c.level === 'warning' ? 'border-warning/40 bg-warning-soft/40' : 'border-border')}>
                {c.level === 'ok' ? <CircleCheck className="mt-0.5 size-4 shrink-0 text-success" /> : <CircleAlert className={cn('mt-0.5 size-4 shrink-0', c.level === 'critical' ? 'text-danger' : 'text-warning')} />}
                <div className="min-w-0 flex-1">
                  <div className="font-medium text-text">{t(`admin.vo_check_${c.key}`)}</div>
                  <div className="text-xs text-text-2">{t(c.key === 'servers' && c.level === 'ok' && c.count === 0 ? 'admin.vo_check_servers_none' : `admin.vo_check_${c.key}_${c.level}`, { n: c.count, detail: c.detail ?? '' })}</div>
                  {c.level !== 'ok' && (
                    <div className="mt-1 flex flex-wrap gap-x-3 text-xs">
                      <Link to={CHECK_LINK[c.key]} className="font-medium text-primary hover:underline">{t('admin.vo_set_up')}</Link>
                    </div>
                  )}
                </div>
              </div>
            ))}
          </CardBody>
        </Card>

        <div className="mb-5 grid grid-cols-2 gap-5 md:grid-cols-3 xl:grid-cols-5">
          <StatCard icon={<Clapperboard />} accent="orange" label={t('admin.nav_movies')} to="/movies" value={d.movies.in_library.toLocaleString(formatLocale())} />
          <StatCard icon={<Tv />} accent="orange" label={t('admin.nav_series')} to="/series" value={d.series.in_library.toLocaleString(formatLocale())} />
          <StatCard icon={<MonitorPlay />} accent="blue" label={t('admin.episodes')} value={d.series.episodes.toLocaleString(formatLocale())} />
          <StatCard icon={<HardDrive />} accent="teal" label={t('admin.size')} value={fmtBytes(d.movies.bytes + d.series.bytes)} sub={t('admin.t_stat_files', { n: (d.movies.files + d.series.files).toLocaleString(formatLocale()) })} />
          <StatCard icon={<Inbox />} accent={d.activity.requests ? 'orange' : 'green'} label={t('admin.nav_requests')} to="/requests" value={d.activity.requests} />
        </div>

        <div className="mb-5 grid gap-5 lg:grid-cols-3">
          <Card className="lg:col-span-2">
            <CardHeader title={t('admin.vo_added')} description={t('admin.vo_added_sub')} />
            <CardBody><AddedChart days={d.added} /></CardBody>
          </Card>
          <Card>
            <CardHeader title={t('admin.t_quality')} />
            <CardBody className="space-y-2 text-[13px]">
              {[['2160', '4K'], ['1080', '1080p'], ['720', '720p'], ['sd', 'SD']].map(([k, l]) => {
                const all = res('2160') + res('1080') + res('720') + res('sd');
                const p = all ? (100 * res(k)) / all : 0;
                return (
                  <div key={k} className="grid grid-cols-[3.5rem_1fr_4rem] items-center gap-2">
                    <span>{l}</span>
                    <div className="h-1.5 overflow-hidden rounded-full bg-surface-3"><div className="h-full rounded-full bg-[var(--series-1)]" style={{ width: `${p}%` }} /></div>
                    <span className="text-right tabular text-text-2">{res(k).toLocaleString(formatLocale())}</span>
                  </div>
                );
              })}
              <div className="border-t border-border pt-2 text-xs text-text-2">
                {[...d.movies.servers, ...d.series.servers].reduce((m, x) => m.set(x.name, (m.get(x.name) ?? 0) + x.bytes), new Map<string, number>()).size > 0
                  && [...[...d.movies.servers, ...d.series.servers].reduce((m, x) => m.set(x.name, (m.get(x.name) ?? 0) + x.bytes), new Map<string, number>())].map(([n, b]) => <div key={n} className="flex justify-between"><span>{n}</span><span className="tabular">{fmtBytes(b)}</span></div>)}
              </div>
            </CardBody>
          </Card>
        </div>

        <div>
          <Card>
            <CardHeader icon={<Lightbulb />} title={t('admin.vo_suggestions')} description={t('admin.vo_suggestions_sub')} />
            <CardBody className="space-y-2">
              {d.suggestions.length === 0 && <p className="text-[13px] text-muted">{t('admin.vo_suggestions_none')}</p>}
              {d.suggestions.map((s, i) => (
                <div key={i} className="flex flex-wrap items-center gap-3 rounded-lg border border-border px-3 py-2 text-[13px]">
                  {s.level === 'warning' ? <TriangleAlert className="size-4 shrink-0 text-warning" /> : <Lightbulb className="size-4 shrink-0 text-primary" />}
                  <span className="min-w-0 flex-1">{t(`admin.vo_s_${s.key}`, { n: s.count, m: s.count2 ?? 0, size: fmtBytes(s.bytes ?? 0), name: s.name ?? '' })}</span>
                  {s.link && <Link to={s.link} className="text-xs font-medium text-primary hover:underline">{t('admin.vo_open')}</Link>}
                </div>
              ))}
            </CardBody>
          </Card>
        </div>
      </>}
    </>
  );
}
