import { UpdateBanner } from './Updates';
import { AccountLinkNudge } from './AccountLink';
import { SetupChecklist } from './SetupChecklist';
import { Link } from 'react-router';
import { Activity, ArrowRight, CalendarClock, Clapperboard, Inbox, Coins, Network, Server, Tv, Users, Sparkles } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useConnections, useDashboard, useMyPlan, useEPGSources, useInbox, usePlayoutList, useProviders, useRecentVOD, useStats, useTitleTotals } from '../lib/queries';
import { DayCards } from './DayCards';
import { HealthBanner } from './HealthWidgets';
import { EngineHealth, useEngineDashboard } from './EngineDashboard';
import { MostWatched } from './Ranking';
import { Poster, resLabel } from './vod/Poster';
import { useAuth } from '../lib/auth';
import { fmtDate, formatLocale } from '../lib/format';
import { fmtRelative } from '../lib/format';
import { Alert, Card, CardHeader, DataTable, EmptyState, PageHeader, Skeleton, StatCard } from '../components/ui';

export function OverviewPage() {
  const { isStaff } = useAuth();
  return isStaff ? <StaffOverview /> : <ResellerOverview />;
}

function StaffOverview() {
  const { t, lang } = useI18n();
  const stats = useStats();
  const epg = useEPGSources();
  const providers = useProviders();
  const recent = useRecentVOD();
  const playout = usePlayoutList();
  // the stream servers' health (#73)
  const dash = useEngineDashboard();
  const v2 = dash.data;
  const s = stats.data;
  const inbox = useInbox();
  // the same numbers as VOD OS and above the Movies / Series lists: on the servers and from M3U sources
  const movieTotals = useTitleTotals('movie').data;
  const seriesTotals = useTitleTotals('series').data;
  const movies = movieTotals?.in_library ?? 0;
  const series = seriesTotals?.in_library ?? 0;
  const epgStats = epg.data?.stats;
  // the card counts providers (no cap on how many); connections are the sub line,
  // the limit is the enabled lines' total and ∞ once one of them has no limit
  const provList = providers.data ?? [];
  const provUsed = provList.reduce((a, p) => a + p.in_use.length, 0);
  const provEnabled = provList.filter((p) => p.enabled);
  const provMax = provEnabled.some((p) => p.max_connections <= 0) ? '∞' : provEnabled.reduce((a, p) => a + p.max_connections, 0);


  return (
    <>
      <PageHeader title={t('admin.nav_dashboard')} description={t('admin.overview_sub')}
        actions={s && <dl className="hidden items-center gap-4 text-xs text-muted sm:flex">
          <div className="flex items-baseline gap-1.5"><dt>{t('admin.server_time')}</dt><dd className="tabular font-medium text-text-2">{new Date(s.server_time).toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' })}</dd></div>
        </dl>} />
      <UpdateBanner className="mb-5" />
      <AccountLinkNudge className="mb-5" />
      {v2 ? <EngineHealth d={v2} /> : dash.isLoading ? <Skeleton className="mb-5 h-16" /> : <HealthBanner />}
      <SetupChecklist className="mb-5" />
      <DayCards />

      <div className="grid grid-cols-2 gap-5 sm:grid-cols-3 lg:grid-cols-5">
        <StatCard
          label={t('admin.stat_users')} icon={<Users />} accent="violet" loading={!s} to="/lines"
          value={s?.users.total ?? 0}
          sub={s && `${s.users.active} ${t('admin.stat_active')} · ${s.users.expired} ${t('admin.stat_expired')}`}
        />
        <StatCard
          label={t('admin.stat_channels')} icon={<Tv />} accent="teal" loading={!s} to="/channels"
          value={s?.streams.total ?? 0}
          sub={s && [
            s.streams.vod > 0 && `${s.streams.live} ${t('admin.type_live')} · ${s.streams.vod} VOD`,
          ].filter(Boolean).join(' · ') || undefined}
        />
        <StatCard
          label={t('admin.nav_movies')} icon={<Clapperboard />} accent="orange" loading={!movieTotals} to="/movies"
          value={movies.toLocaleString(formatLocale())}
          sub={movieTotals && t('admin.t_stat_files', { n: movieTotals.files.toLocaleString(formatLocale()) })}
        />
        <StatCard
          label={t('admin.nav_series')} icon={<Tv />} accent="orange" loading={!seriesTotals} to="/series"
          value={series.toLocaleString(formatLocale())}
          sub={seriesTotals && t('admin.t_stat_files', { n: seriesTotals.files.toLocaleString(formatLocale()) })}
        />
        <StatCard
          label={t('admin.nav_requests')} icon={<Inbox />} accent={(inbox.data?.requests ?? 0) > 0 ? 'orange' : 'green'} loading={!inbox.data} to="/requests"
          value={inbox.data?.requests ?? 0}
        />
        <StatCard
          label={t('admin.nav_epg')} icon={<CalendarClock />} accent="teal" loading={!epgStats} to="/epg"
          value={epgStats ? `${Math.round((100 * epgStats.with_guide) / Math.max(1, epgStats.live_channels))} %` : '–'}
          sub={epgStats && t('admin.epg_coverage', { n: epgStats.with_guide.toLocaleString(formatLocale()), total: epgStats.live_channels.toLocaleString(formatLocale()) })}
        />
        <StatCard
          label={t('admin.nav_providers')} icon={<Server />} accent="teal" loading={!providers.data} to="/providers"
          value={provList.length}
          sub={providers.data && t('admin.provider_connections_used', { used: provUsed, max: provMax })}
        />
      </div>

      <div className="mt-5">
        <MostWatched hasPlayout={(playout.data?.length ?? 0) > 0} hasVOD={movies + series > 0} />

      </div>

      {(recent.data?.length ?? 0) > 0 && (
        <Card className="mt-5">
          <CardHeader icon={<Sparkles />} title={t('admin.recently_added')}
            actions={<Link to="/movies" className="inline-flex items-center gap-1 text-[13px] font-medium text-primary hover:underline">{t('admin.view_all')}<ArrowRight className="size-3.5" /></Link>} />
          <div className="grid grid-cols-3 gap-4 p-5 sm:grid-cols-4 md:grid-cols-6 xl:grid-cols-12">
            {recent.data!.map((it) => (
              <Link key={it.id} to={`/vod/${it.id}`} className="group space-y-1">
                <div className="relative">
                  <Poster item={it} className="transition-transform group-hover:scale-[1.03]" />
                  {resLabel(it.max_resolution) && <span className="absolute top-1 left-1 rounded bg-black/70 px-1 text-[10px] font-semibold text-white">{resLabel(it.max_resolution)}</span>}
                </div>
                <div className="truncate text-xs font-medium group-hover:text-primary" title={it.title}>{it.title}</div>
                <div className="text-[11px] text-muted">{fmtRelative(it.added_at, lang)}</div>
              </Link>
            ))}
          </div>
        </Card>
      )}
    </>
  );
}

/** Dashboard for resellers and sub-resellers: their own lines and credits. */
function ResellerOverview() {
  const { t, lang } = useI18n();
  const { admin, hasSubs, canWrite } = useAuth();
  const d = useDashboard();
  const conns = useConnections();
  const plan = useMyPlan().data?.plan;
  // The plan of the account above: this account cannot pay it – it contacts its provider.
  const covered = !!plan && plan.account_id !== admin?.id;
  const s = d.data;
  return (
    <>
      {plan && plan.status !== 'active' && (
        <Alert tone={plan.status === 'suspended' ? 'danger' : 'warning'} className="mb-4" title={t(covered ? (plan.status === 'suspended' ? 'admin.plan_parent_suspended_title' : 'admin.plan_parent_overdue_title') : plan.status === 'suspended' ? 'admin.plan_suspended_title' : 'admin.plan_overdue_title')}>
          {covered ? t(plan.status === 'suspended' ? 'admin.plan_parent_suspended' : 'admin.plan_parent_overdue', { name: plan.account_name })
            : <>{t('admin.plan_banner', { fee: plan.fee })} <Link to="/account" className="font-medium text-primary underline">{t('admin.account_title')}</Link></>}
        </Alert>
      )}
      <PageHeader title={t('admin.welcome_back', { name: admin?.username ?? '' })} description={admin?.company || t('admin.reseller_overview_sub')}
        actions={<Link to="/lines/new" className="inline-flex h-9 items-center gap-2 rounded-md bg-primary px-3.5 text-sm font-medium text-primary-fg hover:bg-primary-hover"><Users className="size-4" />{t('admin.new_line')}</Link>} />
      <div className="grid grid-cols-2 gap-5 lg:grid-cols-4">
        <StatCard label={t('admin.col_credits')} icon={<Coins />} accent="amber" loading={!s} value={(s?.credits ?? 0).toLocaleString(formatLocale())} sub={t('admin.credits_sub')} />
        <StatCard label={t('admin.active_lines')} icon={<Users />} accent="violet" loading={!s} to="/lines" value={s?.active ?? 0}
          sub={s && `${s.total} ${t('admin.total')} · ${s.expired} ${t('admin.stat_expired')} · ${s.trial} ${t('admin.trial')}`} />
        <StatCard label={t('admin.stat_connections')} icon={<Activity />} accent="blue" loading={!s} to="/connections" value={s?.online ?? 0} />
        <StatCard label={hasSubs ? t('admin.nav_subresellers') : t('admin.expiring_7d')} icon={hasSubs ? <Network /> : <CalendarClock />}
          loading={!s} to={hasSubs ? '/accounts' : '/lines?filter=due'} value={hasSubs ? s?.sub_accounts ?? 0 : s?.expiring.length ?? 0} />
      </div>
      <div className="mt-5 grid gap-5 xl:grid-cols-2">
        <Card>
          <CardHeader icon={<CalendarClock />} title={t('admin.expiring_7d')} description={t('admin.expiring_hint')}
            actions={<Link to="/lines?filter=due" className="inline-flex items-center gap-1 text-[13px] font-medium text-primary hover:underline">{t('admin.view_all')}<ArrowRight className="size-3.5" /></Link>} />
          <DataTable rows={s?.expiring} rowKey={(e) => e.id} loading={d.isLoading}
            columns={[
              { key: 'user', header: t('admin.col_username'), cell: (e) => <span className="font-medium">{e.username}</span> },
              { key: 'exp', header: t('admin.col_expires'), align: 'right', cell: (e) => <span className="text-warning">{fmtDate(e.exp_date, lang)} · {fmtRelative(e.exp_date, lang)}</span> },
              { key: 'extend', header: <span className="sr-only">{t('admin.actions')}</span>, align: 'right', cell: (e) => canWrite && <Link to={`/lines?filter=due&extend=${e.id}`} className="text-[13px] font-medium text-primary hover:underline">{t('admin.extend')}</Link> },
            ]}
            empty={<EmptyState icon={<CalendarClock />} title={t('admin.nothing_expiring')} />} />
        </Card>
        <Card>
          <CardHeader icon={<Activity />} title={t('admin.recent_connections')}
            actions={<Link to="/connections" className="inline-flex items-center gap-1 text-[13px] font-medium text-primary hover:underline">{t('admin.view_all')}<ArrowRight className="size-3.5" /></Link>} />
          <DataTable rows={conns.data?.slice(0, 6)} rowKey={(c) => c.id} loading={conns.isLoading}
            columns={[
              { key: 'user', header: t('admin.col_user'), cell: (c) => <span className="font-medium">{c.username}</span> },
              { key: 'channel', header: t('admin.col_channel'), cell: (c) => (c.kind ?? 'live') === 'live' && !c.stream_name ? <code className="text-[13px]">{c.stream}</code> : <span title={c.stream_name ? c.stream : undefined}>{c.stream_name || c.stream}</span> },
              { key: 'since', header: t('admin.col_since'), align: 'right', cell: (c) => <span className="text-text-2">{fmtRelative(c.created, lang)}</span> },
            ]}
            empty={<EmptyState icon={<Activity />} title={t('admin.empty_connections')} />} />
        </Card>
      </div>
    </>
  );
}
