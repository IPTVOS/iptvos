import { useState } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowLeft, BellRing, CheckCircle2, CircleCheck, Clock, Globe, Hand, MessageSquare, ShieldAlert, Siren, Wrench } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import { Alert, Badge, Button, Card, CardBody, CardHeader, DataTable, EmptyState, PageHeader, StatCard, Tabs, Textarea, useToast, type Column } from '../components/ui';
import { ProblemList, useProblems } from './EngineDashboard';
import { NotifyHint } from './NotifyHint';
import { RestreamSuspects, useRestreamCount } from './RestreamPage';
import { MaintenancePanel } from './MaintenancePanel';
import type { IncidentUpdate } from '../lib/statuspage';

// Incidents (internal/notify/incidents.go): what went wrong and is going
// wrong – servers, domains, channels, providers – from the first alert until
// it is over; acknowledge one so the reminders stop, add notes, resolve it.

interface Note { at: string; kind: string; actor?: string; text?: string }
interface Incident {
  id: number; key: string; type: string; level: 'warning' | 'critical'; title_key: string; title?: string; args: Record<string, string>; link: string;
  state: 'open' | 'acknowledged' | 'resolved'; opened_at: string; last_seen_at: string; occurrences: number;
  ack_at?: string; ack_by?: string; resolved_at?: string; resolved_by?: string; notes?: Note[];
  // the status page's side (#187): its component and, while public, the public incident and its updates
  status?: { component: string; name: string; state: string; incident?: { id: number; title: string; message: string; status: string }; updates: IncidentUpdate[] };
}
interface List { incidents: Incident[]; stats: { open: number; critical: number; month: number; mttr_seconds: number } }

const duration = (s: number) => s < 3600 ? `${Math.max(1, Math.round(s / 60))} min` : s < 86400 ? `${(s / 3600).toFixed(1)} h` : `${(s / 86400).toFixed(1)} d`;
const since = (from: string, to?: string) => duration(((to ? new Date(to) : new Date()).getTime() - new Date(from).getTime()) / 1000);

function LevelBadge({ i }: { i: Incident }) {
  const { t } = useI18n();
  if (i.state === 'resolved') return <Badge tone="success" dot>{t('admin.oi_resolved')}</Badge>;
  return <span className="inline-flex gap-1">
    <Badge tone={i.level === 'critical' ? 'danger' : 'warning'} dot pulse={i.state === 'open'}>{t(i.level === 'critical' ? 'admin.oi_critical' : 'admin.oi_warning')}</Badge>
    {i.state === 'acknowledged' && <Badge tone="info">{t('admin.oi_acknowledged')}</Badge>}
  </span>;
}

function useTitle() {
  const { t } = useI18n();
  // the panel renders the title (notify.* texts are not in the page's messages); the key is the fallback
  return (i: Incident) => i.title || t(i.title_key, i.args);
}

type Tab = 'open' | 'resolved' | 'maintenance' | 'restream';

export function IncidentsPage() {
  const { t, lang } = useI18n();
  const nav = useNavigate();
  const title = useTitle();
  const { can } = useAuth();
  // the operations incidents are the servers' area, the restream suspects the lines' (either opens the page)
  const ops = can('servers', 'read');
  const lines = can('lines', 'read');
  const [sp, setSp] = useSearchParams();
  const asked = sp.get('tab');
  const tab: Tab = asked === 'restream' && lines ? 'restream' : asked === 'resolved' && ops ? 'resolved' : asked === 'maintenance' && ops ? 'maintenance' : ops ? 'open' : 'restream';
  const setTab = (v: Tab) => setSp(v === 'open' ? {} : { tab: v }, { replace: true });
  const suspects = useRestreamCount(lines);
  // on the restream tab the open incidents still load: their count is on their tab
  const which = tab === 'resolved' ? 'resolved' : 'open';
  const q = useQuery({ queryKey: ['ops-incidents', which], refetchInterval: 30_000, enabled: ops,
    queryFn: () => api<List>('GET', `/api/admin/ops-incidents${which === 'resolved' ? '?state=resolved' : ''}`) });
  const s = q.data?.stats;
  // the same list as the dashboard: a problem that has not opened an incident yet is named here too
  const { problems, known } = useProblems(ops && tab === 'open');
  const unlisted = tab === 'open' && q.data?.incidents.length === 0 ? problems : [];
  const cols: Column<Incident>[] = [
    { key: 'level', header: t('admin.oi_state'), cell: (i) => <LevelBadge i={i} /> },
    // takes the room that is left; a long title is shortened (whole on hover and on the incident's page)
    { key: 'title', header: t('admin.oi_what'), className: 'w-full max-w-0', cell: (i) => <div className="min-w-0"><p className="truncate font-medium text-text" title={title(i)}>{title(i)}</p>
      <p className="text-xs text-muted">{t(`admin.oi_type_${i.type}`)}{i.occurrences > 1 ? ` · ${t('admin.oi_times', { n: i.occurrences })}` : ''}</p></div> },
    { key: 'opened', header: t('admin.oi_opened'), cell: (i) => <span title={new Date(i.opened_at).toLocaleString()}>{fmtRelative(i.opened_at, lang)}</span> },
    { key: 'duration', header: t('admin.oi_duration'), align: 'right', cell: (i) => <span className="tabular">{since(i.opened_at, i.resolved_at)}</span> },
  ];
  const tabs = [
    ...(ops ? [{ value: 'open' as Tab, label: t('admin.oi_tab_open'), icon: <Siren />, count: s?.open }, { value: 'resolved' as Tab, label: t('admin.oi_tab_resolved'), icon: <CircleCheck /> },
      { value: 'maintenance' as Tab, label: t('admin.mt_tab'), icon: <Wrench /> }] : []),
    ...(lines ? [{ value: 'restream' as Tab, label: t('admin.nav_restream'), icon: <ShieldAlert />, count: suspects.data }] : []),
  ];
  return (
    <>
      <PageHeader title={t('admin.nav_incidents')} description={t('admin.oi_desc')} />
      {(tab === 'open' || tab === 'resolved') && <NotifyHint />}
      {(tab === 'open' || tab === 'resolved') && <div className="mb-5 grid gap-5 sm:grid-cols-2 lg:grid-cols-4">
        <StatCard icon={<Siren />} label={t('admin.oi_open')} value={s?.open ?? '–'} sub={s ? t('admin.oi_critical_n', { n: s.critical }) : undefined} />
        <StatCard icon={<BellRing />} label={t('admin.oi_month')} value={s?.month ?? '–'} sub={t('admin.oi_month_sub')} />
        <StatCard icon={<Clock />} label={t('admin.oi_mttr')} value={s?.mttr_seconds ? duration(s.mttr_seconds) : '–'} sub={t('admin.oi_mttr_sub')} />
        <StatCard icon={<CheckCircle2 />} label={t('admin.oi_how')} value={<span className="block text-base leading-snug font-medium">{t('admin.oi_how_value')}</span>} sub={t('admin.oi_how_sub')} />
      </div>}
      {tabs.length > 1 && <Tabs<Tab> value={tab} onChange={setTab} items={tabs} className="mb-5" />}
      {tab === 'restream' ? <RestreamSuspects /> : tab === 'maintenance' ? <MaintenancePanel /> : (
        <div className="space-y-5">
        {unlisted.length > 0 && <ProblemList problems={unlisted} />}
        <Card>
          <DataTable rows={q.data?.incidents} loading={q.isLoading} columns={cols} rowKey={(i) => i.id} onRowClick={(i) => nav(`/incidents/${i.id}`)}
            empty={<EmptyState icon={<CheckCircle2 />} title={tab !== 'open' ? t('admin.oi_none') : known && unlisted.length === 0 ? t('admin.oi_none_open') : t('admin.oi_none_open_yet')}
              description={unlisted.length > 0 ? t('admin.oi_none_open_problems') : undefined} />} />
        </Card>
        </div>
      )}
    </>
  );
}

export function IncidentPage() {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const { canWrite } = useAuth();
  const toast = useToast();
  const title = useTitle();
  const id = Number(useParams().id);
  const q = useQuery({ queryKey: ['ops-incident', id], queryFn: () => api<Incident>('GET', `/api/admin/ops-incidents/${id}`), refetchInterval: 30_000 });
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);
  const act = async (path: string, body?: object) => {
    setBusy(true);
    try { await api('POST', `/api/admin/ops-incidents/${id}/${path}`, body); setNote(''); qc.invalidateQueries({ queryKey: ['ops-incident', id] }); qc.invalidateQueries({ queryKey: ['ops-incidents'] }); }
    catch (e) { toast((e as Error).message, 'error'); }
    finally { setBusy(false); }
  };
  if (q.isLoadingError) return <Alert tone="danger">{(q.error as Error).message}</Alert>;
  const i = q.data;
  if (!i) return null;
  return (
    <>
      <Link to="/incidents" className="mb-3 inline-flex items-center gap-1 text-sm text-muted hover:text-text"><ArrowLeft className="size-4" />{t('admin.nav_incidents')}</Link>
      <PageHeader title={title(i)} description={`#${i.id} · ${t(`admin.oi_type_${i.type}`)} · ${t('admin.oi_opened')} ${new Date(i.opened_at).toLocaleString()}`}
        actions={<div className="flex flex-wrap items-center gap-2">
          <LevelBadge i={i} />
          {canWrite && i.state === 'open' && <Button icon={<Hand />} loading={busy} onClick={() => act('ack')}>{t('admin.oi_ack')}</Button>}
          {canWrite && i.state !== 'resolved' && <Button variant="primary" icon={<CheckCircle2 />} loading={busy} onClick={() => act('resolve', { note })}>{t('admin.oi_resolve')}</Button>}
        </div>} />
      <div className="grid gap-5 lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <Card>
          <CardHeader icon={<MessageSquare />} title={t('admin.oi_timeline')} />
          <CardBody className="space-y-4">
            <ol className="space-y-3">
              {(i.notes ?? []).map((n, k) => (
                <li key={k} className="flex gap-3 text-sm">
                  <span className="w-28 shrink-0 text-xs text-muted" title={new Date(n.at).toLocaleString()}>{fmtRelative(n.at, lang)}</span>
                  <span className="min-w-0"><span className="font-medium text-text">{t(`admin.oi_ev_${n.kind}`)}</span>{n.actor && n.actor !== 'auto' ? <span className="text-muted"> · {n.actor}</span> : null}
                    {n.text && <span className="mt-0.5 block whitespace-pre-wrap text-text">{n.text}</span>}</span>
                </li>
              ))}
            </ol>
            {canWrite && i.state !== 'resolved' && (
              <div className="space-y-2 border-t border-border pt-4">
                <Textarea rows={3} value={note} maxLength={4000} onChange={(e) => setNote(e.target.value)} placeholder={t('admin.oi_note_ph')} />
                <Button size="sm" disabled={!note.trim() || busy} onClick={() => act('notes', { text: note })}>{t('admin.oi_add_note')}</Button>
              </div>
            )}
          </CardBody>
        </Card>
        <div className="space-y-5">
        <Card>
          <CardHeader title={t('admin.oi_details')} />
          <CardBody className="space-y-2 text-sm">
            <p><span className="text-muted">{t('admin.oi_duration')}:</span> {since(i.opened_at, i.resolved_at)}</p>
            <p><span className="text-muted">{t('admin.oi_last_seen')}:</span> {fmtRelative(i.last_seen_at, lang)} · {t('admin.oi_times', { n: i.occurrences })}</p>
            {i.ack_by && <p><span className="text-muted">{t('admin.oi_acknowledged')}:</span> {i.ack_by}</p>}
            {i.resolved_by && <p><span className="text-muted">{t('admin.oi_resolved')}:</span> {i.resolved_by === 'auto' ? t('admin.oi_by_itself') : i.resolved_by}</p>}
            {i.link && <Link to={i.link} className="inline-block font-medium text-primary hover:underline">{t('admin.oi_open_page')}</Link>}
            {i.state !== 'resolved' && !i.status && <p className="pt-2 text-xs text-muted">{t('admin.oi_customers_hint')} <Link to="/tickets?tab=incidents" className="text-primary hover:underline">{t('admin.oi_status_page')}</Link></p>}
          </CardBody>
        </Card>
        {i.status && <PublicCard id={id} s={i.status} />}
        </div>
      </div>
    </>
  );
}

/**
 * The status page's side of an incident (#187): the component, whether it is
 * public yet, and the public explanation customers read (apart from the
 * notes); a new update replaces the incident's text in the customer area.
 */
function PublicCard({ id, s }: { id: number; s: NonNullable<Incident['status']> }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  const post = async () => {
    if (!s.incident) return;
    setBusy(true);
    try {
      await api('POST', `/api/admin/status-page/incidents/${s.incident.id}/updates`, { text });
      setText('');
      qc.invalidateQueries({ queryKey: ['ops-incident', id] });
      toast(t('admin.st_update_posted'));
    } catch (e) { toast((e as Error).message, 'error'); } finally { setBusy(false); }
  };
  return (
    <Card>
      <CardHeader icon={<Globe />} title={t('admin.st_public_title')} description={t('admin.st_public_sub', { name: s.name })} />
      <CardBody className="space-y-3 text-sm">
        {!s.incident ? <p className="text-text-2">{t('admin.st_public_not_yet')}</p> : (
          <>
            <p><span className="font-medium text-text">{s.incident.title}</span> <Link to="/tickets?tab=incidents" className="text-primary hover:underline">{t('admin.oi_status_page')}</Link></p>
            {s.updates.length === 0 ? <p className="text-text-2">{s.incident.message}</p> : (
              <ol className="space-y-2 border-l border-border pl-3">
                {[...s.updates].reverse().map((u) => <li key={u.id}><span className="block text-xs text-muted">{fmtRelative(u.created_at, lang)}{u.created_by ? ` · ${u.created_by}` : ''}</span>
                  <span className="whitespace-pre-line text-text">{u.body}</span></li>)}
              </ol>
            )}
            {canWrite && s.incident.status === 'open' && <div className="space-y-2 border-t border-border pt-3">
              <Textarea rows={3} value={text} maxLength={2000} onChange={(e) => setText(e.target.value)} placeholder={t('admin.st_update_ph')} aria-label={t('admin.st_update_ph')} />
              <Button size="sm" disabled={!text.trim() || busy} loading={busy} onClick={post}>{t('admin.st_update_post')}</Button>
            </div>}
          </>
        )}
      </CardBody>
    </Card>
  );
}
