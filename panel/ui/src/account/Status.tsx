import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router';
import { AlertTriangle, CalendarClock, CheckCircle2, CircleCheck, Clock, Info, LifeBuoy, LogIn, Megaphone, OctagonAlert, Rss, Wrench } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useBrand } from '../lib/brand';
import { fmtRelative } from '../lib/format';
import { uptimeText, type CompState, type IncidentUpdate, type MaintenanceView, type StatusComponentView, type StatusDay } from '../lib/statuspage';
import { Alert, Card, CardBody, Skeleton, buttonClass, cn, EmptyState } from '../components/ui';
import { MaintenanceLine } from '../components/status/Maintenance';
import { Shell } from './App';

type Severity = 'minor' | 'warning' | 'critical';
interface Incident {
  id: number; title: string; message: string; streams: { id: number; name: string }[]; since: string; severity: Severity; auto?: boolean;
  updates?: IncidentUpdate[];
}
interface Status {
  open: Incident[]; recent: (Incident & { resolved: string; minutes: number })[]; checked: string; server_name?: string;
  components: StatusComponentView[]; maintenance: MaintenanceView[]; overall: CompState; check_minutes?: number;
}

const sev = {
  minor: { icon: Info, color: 'text-minor', chip: 'bg-minor-soft text-minor', edge: 'border-l-minor' },
  warning: { icon: AlertTriangle, color: 'text-warning', chip: 'bg-warning-soft text-warning', edge: 'border-l-warning' },
  critical: { icon: OctagonAlert, color: 'text-danger', chip: 'bg-danger-soft text-danger', edge: 'border-l-danger' },
} as const;

// the look of a component state: headline box, icon, word colour, bar colour
const look: Record<CompState, { box: string; icon: typeof CheckCircle2; color: string; bar: string; chip: string }> = {
  ok: { box: 'border-success/40 bg-success-soft', icon: CheckCircle2, color: 'text-success', bar: 'bg-success', chip: 'bg-success-soft text-success' },
  degraded: { box: 'border-warning/40 bg-warning-soft', icon: AlertTriangle, color: 'text-warning', bar: 'bg-warning', chip: 'bg-warning-soft text-warning' },
  outage: { box: 'border-danger/40 bg-danger-soft', icon: OctagonAlert, color: 'text-danger', bar: 'bg-danger', chip: 'bg-danger-soft text-danger' },
  maintenance: { box: 'border-primary/30 bg-primary-soft', icon: Wrench, color: 'text-primary', bar: 'bg-primary', chip: 'bg-primary-soft text-primary' },
};

/** "1 h 20 min", "45 min", "2 d 3 h" */
function duration(min: number, t: (k: string, v?: Record<string, string | number>) => string) {
  if (min < 60) return t('account.st_min', { n: Math.max(1, min) });
  if (min < 48 * 60) return t('account.st_h_min', { h: Math.floor(min / 60), m: min % 60 });
  return t('account.st_d_h', { d: Math.floor(min / 1440), h: Math.floor((min % 1440) / 60) });
}

/**
 * Public status page (#131, #187): the overall state, announced maintenance
 * with its countdown, open incidents with the team's updates, every component
 * the operator shows with 90 days of bars (30 on a phone) and its uptime, the
 * incidents of the last 30 days, the feeds and the way to the customer area.
 */
export function StatusPage() {
  const { t, lang } = useI18n();
  const brand = useBrand();
  const q = useQuery({
    queryKey: ['public-status', lang],
    queryFn: () => api<Status>('GET', `/api/status?lang=${encodeURIComponent(lang)}`),
    refetchInterval: 60_000,
    retry: false,
  });
  const s = q.data;
  // the operator's notes for this visitor: for everybody, or for the network the visitor comes from
  const notes = useQuery({
    queryKey: ['public-status-notes', lang], refetchInterval: 60_000, retry: false,
    queryFn: () => api<{ id: number; text: string; at: string }[]>('GET', `/api/status/notes?lang=${encodeURIComponent(lang)}`),
  });
  const name = brand?.name || s?.server_name || 'IPTV';
  const overall: CompState = s?.overall ?? 'ok';
  const L = look[overall];
  // an outage of some components is partial; of all of them (or a critical incident alone) major
  const comps = s?.components ?? [];
  const partOut = comps.some((c) => c.state === 'outage') && !comps.every((c) => c.state === 'outage');
  const headline = overall === 'ok' ? t('account.st_ok') : overall === 'maintenance' ? t('account.st_maint_now')
    : overall === 'outage' ? (partOut ? t('account.st_partial_outage') : t('account.st_critical')) : t('account.st_partial');
  const channels = (i: Incident) => i.streams.length === 0 ? (i.auto ? '' : t('account.st_all_channels'))
    : i.streams.slice(0, 8).map((x) => x.name).join(', ') + (i.streams.length > 8 ? ` +${i.streams.length - 8}` : '');
  return (
    <Shell name={brand?.name || s?.server_name} strip={false} actions={
      <Link to="/account" className={buttonClass({ size: 'sm', variant: 'primary' })}><LogIn />{t('account.st_sign_in')}</Link>
    }>
      <div className="mx-auto max-w-3xl space-y-5">
        <div className="flex flex-wrap items-end justify-between gap-3">
          <div className="min-w-0">
            <h1 className="text-2xl font-semibold tracking-tight text-text">{t('account.st_title', { name })}</h1>
            <p className="text-sm text-text-2">{t('account.st_sub')}</p>
          </div>
          <div className="flex flex-wrap gap-2">
            <a href="/api/status/feed.atom" className={buttonClass({ size: 'sm' })} title={t('account.st_feed_hint')}><Rss />{t('account.st_subscribe')}</a>
            <Link to="/account/tickets/new" className={buttonClass({ size: 'sm' })}><LifeBuoy />{t('account.st_report')}</Link>
          </div>
        </div>
        {q.isError ? <Alert tone="info">{t('account.st_off')}</Alert> : !s ? <><Skeleton className="h-24" /><Skeleton className="h-64" /></> : (
          <>
            <div className={cn('flex items-center gap-4 rounded-lg border p-5', L.box)}>
              <L.icon className={cn('size-8 shrink-0', L.color)} aria-hidden />
              <div className="min-w-0">
                <h2 className="text-base font-semibold text-text">{headline}</h2>
                <p className="text-xs text-text-2">
                  {t('account.st_checked', { when: fmtRelative(s.checked, lang) })}
                  {s.check_minutes ? ` · ${t('account.st_every', { n: s.check_minutes })}` : ''}
                </p>
              </div>
            </div>

            {(notes.data ?? []).map((n) => (
              <Card key={n.id} className="border-l-4 border-l-primary">
                <CardBody className="flex items-start gap-3">
                  <Megaphone className="mt-0.5 size-4 shrink-0 text-primary" aria-hidden />
                  <div className="min-w-0 flex-1 space-y-1">
                    <h2 className="text-sm font-semibold text-text">{t('account.st_note')}</h2>
                    <p className="text-sm break-words whitespace-pre-line text-text-2">{n.text}</p>
                    <p className="text-xs text-muted">{fmtRelative(n.at, lang)}</p>
                  </div>
                </CardBody>
              </Card>
            ))}

            {s.maintenance.map((m) => <MaintenanceCard key={m.id} m={m} />)}

            {s.open.map((i) => {
              const S = sev[i.severity] ?? sev.warning;
              return (
                <Card key={i.id} className={cn('border-l-4', S.edge)}>
                  <CardBody className="space-y-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className={cn('inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium', S.chip)}>
                        <S.icon className="size-3" aria-hidden />{t(`account.st_sev_${i.severity}`)}
                      </span>
                      <h2 className="font-semibold text-text">{i.title}</h2>
                    </div>
                    {(!i.updates || i.updates.length === 0) && i.message && <p className="text-sm text-text-2">{i.message}</p>}
                    {i.updates && i.updates.length > 0 && <Updates list={i.updates} />}
                    <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
                      {channels(i) && <span>{channels(i)}</span>}
                      <span className="inline-flex items-center gap-1"><Clock className="size-3" aria-hidden />{t('account.inc_since', { when: fmtRelative(i.since, lang) })}</span>
                    </p>
                  </CardBody>
                </Card>
              );
            })}

            {s.components.length > 0 && <Components list={s.components} />}

            <section className="space-y-2">
              <h2 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('account.st_recent')}</h2>
              {s.recent.length === 0 ? <Card><EmptyState title={t('account.st_recent_none')} /></Card> : (
                <Card>
                  <ul className="divide-y divide-border">
                    {s.recent.map((i) => (
                      <li key={i.id} className="flex items-start gap-3 px-5 py-3">
                        <CircleCheck className="mt-0.5 size-4 shrink-0 text-success" aria-hidden />
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2 text-sm font-medium text-text">
                            {i.title}
                            {i.severity === 'critical' && <span className="rounded-full bg-danger-soft px-1.5 text-2xs font-medium text-danger">{t('account.st_sev_critical')}</span>}
                          </div>
                          <div className="text-xs text-muted">
                            {[channels(i), t('account.st_fixed', { when: fmtRelative(i.resolved, lang) }), t('account.st_lasted', { d: duration(i.minutes, t) })].filter(Boolean).join(' · ')}
                          </div>
                          {i.updates && i.updates.length > 0 && <p className="mt-1 text-xs text-text-2">{i.updates[i.updates.length - 1].body}</p>}
                        </div>
                      </li>
                    ))}
                  </ul>
                </Card>
              )}
            </section>

            <Card>
              <CardBody className="flex flex-wrap items-center justify-between gap-3">
                <div className="min-w-0">
                  <div className="font-medium text-text">{t('account.st_help_title')}</div>
                  <div className="text-sm text-text-2">{t('account.st_help_sub')}</div>
                </div>
                <div className="flex flex-wrap gap-2">
                  <Link to="/account/help" className={buttonClass({ size: 'sm' })}>{t('account.st_help_center')}</Link>
                  <Link to="/account/tickets/new" className={buttonClass({ size: 'sm', variant: 'primary' })}><LifeBuoy />{t('account.st_report')}</Link>
                </div>
              </CardBody>
            </Card>
            <p className="text-center text-xs text-muted">
              {t('account.st_feeds')} <a href="/api/status/feed.atom" className="font-medium text-primary hover:underline">Atom</a> · <a href="/api/status/feed.rss" className="font-medium text-primary hover:underline">RSS</a> · <a href="/api/status" className="font-medium text-primary hover:underline">JSON</a>
            </p>
          </>
        )}
      </div>
    </Shell>
  );
}

/** A running or announced maintenance, with its countdown. */
function MaintenanceCard({ m }: { m: MaintenanceView }) {
  const { t } = useI18n();
  const running = m.state === 'running';
  return (
    <Card className={cn('border-l-4', running ? 'border-l-warning' : 'border-l-primary')}>
      <CardBody className="space-y-2">
        <div className="flex items-start gap-3">
          {running ? <Wrench className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden /> : <CalendarClock className="mt-0.5 size-4 shrink-0 text-primary" aria-hidden />}
          <div className="min-w-0 flex-1 space-y-1 text-sm">
            <MaintenanceLine m={m} />
            {m.body && <p className="whitespace-pre-line text-text-2">{m.body}</p>}
            {m.emergency && <p className="text-xs text-muted">{t('account.mt_emergency')}</p>}
          </div>
        </div>
      </CardBody>
    </Card>
  );
}

/** The team's public updates of an incident, newest first. */
function Updates({ list }: { list: IncidentUpdate[] }) {
  const { lang } = useI18n();
  return (
    <ol className="space-y-2 border-l border-border pl-3">
      {[...list].reverse().map((u) => (
        <li key={u.id} className="text-sm">
          <span className="block text-xs text-muted" title={new Date(u.created_at).toLocaleString(lang)}>{fmtRelative(u.created_at, lang)}</span>
          <span className="whitespace-pre-line text-text-2">{u.body}</span>
        </li>
      ))}
    </ol>
  );
}

/** Every component with its state word, uptime and days. */
function Components({ list }: { list: StatusComponentView[] }) {
  const { t } = useI18n();
  const days = list[0]?.days.length ?? 90;
  return (
    <Card>
      <CardBody className="space-y-5">
        <div className="flex flex-wrap items-baseline justify-between gap-2">
          <h2 className="text-xs font-semibold tracking-wide text-muted uppercase">
            <span className="max-sm:hidden">{t('account.st_days', { n: days })}</span>
            <span className="sm:hidden">{t('account.st_days', { n: Math.min(30, days) })}</span>
          </h2>
          <Legend />
        </div>
        <ul className="space-y-5">
          {list.map((c) => <ComponentRow key={c.key} c={c} />)}
        </ul>
      </CardBody>
    </Card>
  );
}

function Legend() {
  const { t } = useI18n();
  return (
    <ul className="flex flex-wrap gap-x-3 gap-y-1 text-2xs text-muted" aria-label={t('account.st_legend')}>
      {(['ok', 'degraded', 'outage', 'maintenance'] as CompState[]).map((k) => (
        <li key={k} className="inline-flex items-center gap-1"><span className={cn('size-2 rounded-[2px]', look[k].bar)} aria-hidden />{t(`account.st_state_${k}`)}</li>
      ))}
    </ul>
  );
}

function ComponentRow({ c }: { c: StatusComponentView }) {
  const { t, lang } = useI18n();
  const L = look[c.state];
  const dayLabel = (d: StatusDay) => {
    const date = new Date(`${d.date}T12:00:00Z`).toLocaleDateString(lang);
    const parts = [
      d.outage ? `${t('account.st_state_outage')}: ${duration(d.outage, t)}` : '',
      d.degraded ? `${t('account.st_state_degraded')}: ${duration(d.degraded, t)}` : '',
      d.maintenance ? `${t('account.st_state_maintenance')}: ${duration(d.maintenance, t)}` : '',
    ].filter(Boolean);
    return `${date} – ${parts.length ? parts.join(', ') : t('account.st_day_ok')}`;
  };
  return (
    <li className="space-y-2">
      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
        <span className="min-w-0 truncate font-medium text-text" title={c.name}>{c.name}</span>
        <span className="flex items-center gap-3">
          <span className="text-xs text-text-2 tabular-nums">{t('account.st_uptime_v', { pct: uptimeText(c.uptime) })}</span>
          <span className={cn('inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-xs font-medium', L.chip)}>
            <L.icon className="size-3" aria-hidden />{t(`account.st_state_${c.state}`)}
          </span>
        </span>
      </div>
      {/* one bar per day; a phone shows the last 30 only (90 would be 2 px each) */}
      <ul className="flex h-8 list-none items-stretch gap-[2px]" role="img"
        aria-label={t('account.st_bar_summary', { name: c.name, n: c.days.filter((d) => d.state !== 'ok').length, days: c.days.length })}>
        {c.days.map((d, i) => {
          const label = dayLabel(d);
          return (
            <li key={d.date} title={label}
              className={cn('flex-1 rounded-[2px] transition-opacity hover:opacity-70 focus-visible:opacity-70', look[d.state].bar,
                d.state === 'ok' && 'opacity-80', i < c.days.length - 30 && 'max-sm:hidden')} />
          );
        })}
      </ul>
      <div className="flex justify-between text-2xs text-muted">
        <span className="max-sm:hidden">{t('account.st_days_ago', { n: c.days.length })}</span>
        <span className="sm:hidden">{t('account.st_days_ago', { n: Math.min(30, c.days.length) })}</span>
        <span>{t('account.st_today')}</span>
      </div>
    </li>
  );
}
