import { Link, useNavigate } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { CalendarClock, CheckCircle2, Megaphone, Plus, Send, Server } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import { Alert, Badge, Button, Card, CardBody, CardHeader, EmptyState, PageHeader, cn } from '../components/ui';

// The newsletter (internal/admin/newsletter.go): the list and how it goes
// out. Writing happens on its own page (NewsletterEditor.tsx).

export type NlState = 'draft' | 'scheduled' | 'sending' | 'paused' | 'sent';
export interface Newsletter {
  id: number; subject: string; body: string; lang: string; state: NlState; pause_reason?: string; format: 'text' | 'html'; preheader: string;
  audience: string; scheduled_at?: string; track: boolean; unsubscribed: number;
  sent_count: number; failed_count: number; created_by: string; created_at: string; started_at?: string; finished_at?: string; next_try_at?: string;
}
export interface ListState { newsletters: Newsletter[]; audience: Record<string, number>; mail: boolean; langs: string[] }

export const nlTone = { draft: 'neutral', scheduled: 'info', sending: 'info', paused: 'warning', sent: 'success' } as const;

export function useNewsletters() {
  return useQuery({ queryKey: ['newsletters'], queryFn: () => api<ListState>('GET', '/api/admin/newsletters'), refetchInterval: 30_000 });
}

/** Going out, but with nothing to do before next_try_at. */
export const waits = (n: Newsletter) => n.state === 'sending' && !!n.next_try_at && new Date(n.next_try_at) > new Date();

/** How the newsletter goes out: through the panel's own mail server, with no limit but its own. */
export function SendingCard({ state, audience }: { state: ListState; audience?: number }) {
  const { t, lang } = useI18n();
  const n = (v: number) => v.toLocaleString(lang);
  if (!state.mail) return <Alert tone="warning">{t('admin.nl_no_mail')}</Alert>;
  return (
    <Card><CardHeader icon={<Server />} title={t('admin.nlx_own_title')} description={t('admin.nlx_own_text')} />
      {audience !== undefined && <CardBody className="text-sm text-text-2">{t('admin.nlx_own_eta', { n: n(audience), min: Math.max(1, Math.ceil(audience / 60)) })}</CardBody>}
    </Card>
  );
}

export function NewsletterPage() {
  const { t, lang } = useI18n();
  const nav = useNavigate();
  const q = useNewsletters();
  const d = q.data;
  return (
    <>
      <PageHeader title={t('admin.nl_title')} description={t('admin.nl_sub')}
        actions={<Button variant="primary" icon={<Plus />} disabled={!d?.mail} onClick={() => nav('/newsletter/new')}>{t('admin.nl_new')}</Button>} />
      <div className="grid gap-5 xl:grid-cols-[minmax(0,1fr)_380px]">
        <div className="space-y-4">
          {d && (
            <Card><CardBody className="space-y-1 text-sm">
              <p className="font-medium text-text">{t('admin.nl_audience', { n: d.audience[''] ?? 0 })}</p>
              <p className="text-text-2">{t('admin.nl_rules')}</p>
            </CardBody></Card>
          )}
          {d && (d.newsletters.length === 0 ? (
            <EmptyState icon={<Megaphone />} title={t('admin.nl_empty')} description={t('admin.nlx_empty_text')}
              action={<Button variant="primary" icon={<Plus />} disabled={!d.mail} onClick={() => nav('/newsletter/new')}>{t('admin.nl_new')}</Button>} />
          ) : (
            <ul className="space-y-2">{d.newsletters.map((n) => (
              <li key={n.id}>
                <Link to={`/newsletter/${n.id}`} className="flex flex-wrap items-center gap-3 rounded-xl border border-border bg-surface px-4 py-3 transition hover:border-primary/50 hover:shadow-sm">
                  <span className={cn('grid size-10 shrink-0 place-items-center rounded-lg [&_svg]:size-5', n.state === 'sent' ? 'bg-success-soft text-success' : n.state === 'draft' ? 'bg-surface-3 text-text-2' : 'bg-primary-soft text-primary')}>
                    {n.state === 'sent' ? <CheckCircle2 /> : n.state === 'draft' ? <Megaphone /> : n.state === 'scheduled' ? <CalendarClock /> : <Send />}
                  </span>
                  <div className="min-w-0 flex-1">
                    <p className="truncate font-medium text-text">{n.subject}</p>
                    <p className="text-xs text-text-2">{t(`admin.nl_aud_${n.audience}`)} · {n.created_by} · {fmtRelative(n.created_at, lang)}
                      {n.state === 'scheduled' && n.scheduled_at && <> · {t('admin.nl_at', { when: new Date(n.scheduled_at).toLocaleString(lang) })}</>}
                      {n.state !== 'draft' && n.state !== 'scheduled' && <> · {t('admin.nl_progress', { sent: n.sent_count, failed: n.failed_count })}</>}</p>
                    {waits(n) && <p className="text-xs text-text-2">{t('admin.nl_waiting', { when: new Date(n.next_try_at!).toLocaleString(lang) })}</p>}
                    {n.state === 'paused' && n.pause_reason && <p className="text-xs text-warning">{n.pause_reason}</p>}
                  </div>
                  <Badge tone={nlTone[n.state]} dot={n.state === 'sending'}>{t(`admin.nl_state_${n.state}`)}</Badge>
                </Link>
              </li>
            ))}</ul>
          ))}
        </div>
        <div className="space-y-4">{d && <SendingCard state={d} />}</div>
      </div>
    </>
  );
}
