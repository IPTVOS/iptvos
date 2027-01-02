import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { CalendarClock, Wrench } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { countdown, type MaintenanceView } from '../../lib/statuspage';
import { cn } from '../ui';

// Announced maintenance (#187): the countdown, the time span, and the strip
// the customer area and the reseller panel show above their pages.

/** "2 d 3 h", "3 h 4 min", "4 min 5 s" until `to`. */
export function useCountdown(to: string) {
  const { t } = useI18n();
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => { const id = setInterval(() => setNow(Date.now()), 1000); return () => clearInterval(id); }, []);
  const c = countdown(new Date(to).getTime(), now);
  if (c.d > 0) return t('account.mt_dur_dh', { d: c.d, h: c.h });
  if (c.h > 0) return t('account.mt_dur_hm', { h: c.h, m: c.m });
  return t('account.mt_dur_ms', { m: c.m, s: c.s });
}

/** "24 Dec 2026, 02:00 – 04:00" in the reader's language and zone. */
export function spanText(from: string, to: string, lang: string) {
  const a = new Date(from), b = new Date(to);
  const full = new Intl.DateTimeFormat(lang, { dateStyle: 'medium', timeStyle: 'short' });
  const sameDay = a.toDateString() === b.toDateString();
  return `${full.format(a)} – ${sameDay ? new Intl.DateTimeFormat(lang, { timeStyle: 'short' }).format(b) : full.format(b)}`;
}

/** One maintenance: title, span, countdown (to its start, or to its end while it runs). */
export function MaintenanceLine({ m, compact }: { m: MaintenanceView; compact?: boolean }) {
  const { t, lang } = useI18n();
  const running = m.state === 'running';
  const left = useCountdown(running ? m.ends_at : m.starts_at);
  return (
    <div className="flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-1">
      <span className="font-semibold text-text">{t(running ? 'account.mt_running' : 'account.mt_planned', { title: m.title })}</span>
      <span className="text-text-2 tabular-nums">{spanText(m.starts_at, m.ends_at, lang)}</span>
      <span className="text-text-2 tabular-nums" aria-live="off">{t(running ? 'account.mt_ends_in' : 'account.mt_starts_in', { d: left })}</span>
      {!compact && m.components.length > 0 && <span className="text-muted">{t('account.mt_affects', { list: m.components.join(', ') })}</span>}
    </div>
  );
}

/**
 * The strip above the pages of the customer area and the reseller panel: the
 * announced and running maintenance, with a link to the status page when it
 * is on.
 */
export function MaintenanceStrip({ className, reseller }: { className?: string; /** the reseller panel: says when it is read only */ reseller?: boolean }) {
  const { t, lang } = useI18n();
  const q = useQuery({
    queryKey: ['public-maintenance', lang], refetchInterval: 60_000, retry: false, staleTime: 30_000,
    queryFn: () => api<{ maintenance: MaintenanceView[]; status_page: boolean }>('GET', `/api/maintenance?lang=${encodeURIComponent(lang)}`),
  });
  const list = q.data?.maintenance ?? [];
  if (list.length === 0) return null;
  const running = list.some((m) => m.state === 'running');
  return (
    <div role="status" className={cn('flex gap-3 rounded-md border px-3.5 py-3 text-sm',
      running ? 'border-warning/30 bg-warning-soft' : 'border-primary/25 bg-primary-soft', className)}>
      {running ? <Wrench className="mt-0.5 size-4 shrink-0 text-warning" /> : <CalendarClock className="mt-0.5 size-4 shrink-0 text-primary" />}
      <div className="min-w-0 flex-1 space-y-1">
        {list.slice(0, 3).map((m) => <MaintenanceLine key={m.id} m={m} compact />)}
        {reseller && list.some((m) => m.state === 'running' && m.reseller_read_only) && <p className="font-semibold text-text">{t('admin.mt_panel_read_only')}</p>}
      </div>
      {q.data?.status_page && <a href="/status" target="_blank" rel="noreferrer" className="shrink-0 self-center font-medium text-primary hover:underline">{t('account.mt_details')}</a>}
    </div>
  );
}
