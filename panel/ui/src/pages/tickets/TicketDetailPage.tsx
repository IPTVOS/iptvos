import { HostFlag } from '../../components/HostFlag';
import { useEffect, useState, type ReactNode } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { useQueryClient } from '@tanstack/react-query';
import {
  AlertTriangle, ArrowLeft, ArrowUpRight, CheckCircle2, ChevronDown, ChevronRight, Clock, ExternalLink, Globe, History, KeyRound, RotateCcw,
  ShieldOff, Tv, User,
} from 'lucide-react';
import { api, ApiError } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { useBackToList } from '../../lib/backToList';
import { useAuth } from '../../lib/auth';
import { fmtDate, fmtRelative } from '../../lib/format';
import { fromFirstUse, waitingDays } from '../../lib/lineStart';
import {
  apiForm, fmtDuration, minutesLeft, useSavedReplies, useTicketMeta, useTicketMutation, useTicketRefresh, useTicketView, type LineContext, type Ticket, type TicketStatus, type TicketView, denialTone,
} from '../../lib/tickets';
import { Stars, RateBox } from './Rating';
import { Alert, Badge, Button, buttonClass, Card, CardBody, CardHeader, Checkbox, Field, Input, Select, Skeleton, Textarea, useLeaveGuard, useToast } from '../../components/ui';
import { Composer, PriorityBadge, Prop, StatusBadge, Thread } from './parts';

/** One ticket on its own page: the conversation left, details and the line right. */
export function TicketDetailPage() {
  const { id: raw } = useParams();
  const id = Number(raw);
  const { t } = useI18n();
  const q = useTicketView(id);
  if (q.isLoadingError) return <Alert tone="danger">{q.error instanceof ApiError && q.error.status === 404 ? t('admin.tk_not_found') : q.error.message}</Alert>;
  if (!q.data) return <Skeleton className="h-96" />;
  return <TicketScreen key={q.data.ticket.id} v={q.data} />;
}

function TicketScreen({ v }: { v: TicketView }) {
  const { t, lang } = useI18n();
  const { isStaff, canWrite } = useAuth();
  const navigate = useNavigate();
  const backToList = useBackToList('/tickets', true);
  const toast = useToast();
  const tk = v.ticket;
  const handler = v.level === 'handler' && canWrite;
  const requester = v.level === 'requester' && canWrite;
  const replies = useSavedReplies().data;
  const [escalating, setEscalating] = useState(false);
  const [answer, setAnswer] = useState(false); // written and not sent
  const [escalation, setEscalation] = useState(false);
  const leave = useLeaveGuard(answer || (escalating && escalation));
  const [showSource, setShowSource] = useState(true);
  const reply = useTicketMutation((x: { body: string; note: boolean; status: string; files: File[] }) =>
    apiForm<Ticket>('POST', `/api/admin/tickets/${tk.id}/messages`, { body: x.body, note: x.note, status: x.status }, x.files), tk.id);
  const patch = useTicketMutation((body: Record<string, unknown>) => api<Ticket>('PATCH', `/api/admin/tickets/${tk.id}`, body), tk.id);
  const setStatus = (status: TicketStatus) => patch.mutate({ status }, { onSuccess: () => toast(t('admin.saved')), onError: (e) => toast((e as Error).message, 'error') });
  const fileUrl = (a: { id: number }) => `/api/admin/tickets/${tk.id}/files/${a.id}`;
  const from = tk.kind === 'customer' ? (tk.requester_name || tk.line_name) : tk.account_name;
  const vars: Record<string, string> = {
    customer_name: tk.requester_name || tk.account_name, line_username: tk.line_name, ticket: `#${tk.id}`,
    expiry_date: v.context?.line.start_hours && !v.context.line.expired ? fromFirstUse(waitingDays(v.context.line), t) : v.context?.line.exp_date ? fmtDate(v.context.line.exp_date, lang) : '', package: v.context?.line.package ?? '', agent: '',
  };
  const closed = tk.status === 'closed' || tk.status === 'resolved';

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-start gap-3">
        <Button variant="ghost" size="icon" icon={<ArrowLeft />} aria-label={t('admin.back')} onClick={backToList} />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2 text-xs text-muted">
            <span className="font-mono">#{tk.id}</span>·<span>{t(`admin.tk_kind_${tk.kind}`)}</span>·<span>{from}</span>
            {tk.category_name && <>·<span>{tk.category_name}</span></>}
          </div>
          <h1 className="text-xl font-semibold tracking-tight break-words text-text">{tk.subject}</h1>
          <div className="mt-1.5 flex flex-wrap items-center gap-2">
            <StatusBadge status={tk.status} /><PriorityBadge priority={tk.priority} />
            {v.level === 'observe' && <Badge>{t('admin.tk_read_only')}</Badge>}
          </div>
        </div>
        <div className="flex flex-wrap gap-2">
          {handler && v.can_escalate && !escalating && <Button icon={<ArrowUpRight />} onClick={() => setEscalating(true)}>{t('admin.tk_escalate_to', { name: v.escalate_to || t('admin.tk_the_operator') })}</Button>}
          {(handler || requester) && !closed && <Button icon={<CheckCircle2 />} loading={patch.isPending} onClick={() => setStatus(handler ? 'resolved' : 'closed')}>{t(handler ? 'admin.tk_resolve' : 'admin.tk_close')}</Button>}
          {handler && closed && <Button icon={<RotateCcw />} loading={patch.isPending} onClick={() => setStatus('open')}>{t('admin.tk_reopen')}</Button>}
        </div>
      </div>

      <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_340px]">
        <div className="min-w-0 space-y-4">
          {escalating && <EscalateBox v={v} onDirty={setEscalation} onDone={(nid) => {
            setEscalating(false);
            if (!nid) return;
            if (answer) navigate(`/tickets/${nid}`); else leave(() => navigate(`/tickets/${nid}`)); // an answer still written here: asks
          }} />}
          {v.source && v.source_messages && (
            <Card>
              <button type="button" className="flex w-full items-center gap-2 px-5 py-3 text-left" onClick={() => setShowSource(!showSource)}>
                {showSource ? <ChevronDown className="size-4 text-muted" /> : <ChevronRight className="size-4 text-muted" />}
                <span className="text-[13px] font-medium text-text">{t('admin.tk_shared_conversation', { name: tk.account_name })}</span>
                <span className="text-xs text-muted">#{v.source.id} · {v.source.subject}</span>
              </button>
              {showSource && <div className="border-t border-border p-4"><Thread messages={v.source_messages} fileUrl={(a) => `/api/admin/tickets/${tk.id}/files/${a.id}`} labels={{ requester: t('admin.tk_side_customer'), handler: tk.account_name }} /></div>}
            </Card>
          )}
          {tk.incident_id && <Alert tone="warning" title={t('admin.tk_incident_linked')}>{tk.incident_title} · <Link className="font-medium underline" to="/tickets?tab=incidents">{t('admin.tk_incident_open')}</Link></Alert>}
          {v.source && !v.source_messages && (
            <Alert tone="info">{t('admin.tk_escalation_of')} <Link className="font-medium underline" to={`/tickets/${v.source.id}`}>#{v.source.id} {v.source.subject}</Link></Alert>
          )}
          <Thread messages={v.messages} fileUrl={fileUrl} mine={v.level === 'observe' ? undefined : v.level}
            labels={{ requester: tk.kind === 'customer' ? t('admin.tk_side_customer') : tk.account_name, handler: tk.handler_name || t('admin.tk_the_operator') }}
            onOpenTicket={(nid) => navigate(`/tickets/${nid}`)} />
          {(handler || requester) && (
            <Composer onDirty={setAnswer} canNote={handler} sending={reply.isPending} replies={handler ? replies : undefined} vars={vars}
              statuses={handler ? ['pending', 'resolved', 'open', 'closed'] : undefined}
              onSend={(x) => reply.mutateAsync(x).catch((e) => { toast((e as Error).message, 'error'); throw e; })} />
          )}
          {requester && (tk.status === 'resolved' || tk.status === 'closed') && !tk.rating && <RateBox url={`/api/admin/tickets/${tk.id}/rating`} onDone={() => reply.reset()} />}
          {v.level === 'observe' && <Alert>{t(isStaff ? 'admin.tk_observe_team' : 'admin.tk_observe_tree', { name: tk.handler_name })}</Alert>}
          {v.events && <EventLog v={v} />}
        </div>

        <div className="space-y-4">
          <DetailsCard v={v} editable={handler} patch={(b) => patch.mutate(b, { onError: (e) => toast((e as Error).message, 'error') })} />
          {v.context && <LineCard ctx={v.context} snapshot={v.snapshot} ticket={tk} actions={handler} />}
          {(v.escalations?.length ?? 0) > 0 && (
            <Card>
              <CardHeader title={t('admin.tk_escalations')} />
              <CardBody className="space-y-2">
                {v.escalations!.map((e) => (
                  <Link key={e.id} to={`/tickets/${e.id}`} className="flex items-center gap-2 rounded-md border border-border px-3 py-2 text-[13px] hover:bg-surface-2">
                    <span className="font-mono text-xs text-muted">#{e.id}</span>
                    <span className="min-w-0 flex-1 truncate text-text">{e.handler_name || t('admin.tk_the_operator')}</span>
                    <StatusBadge status={e.status} />
                  </Link>
                ))}
              </CardBody>
            </Card>
          )}
        </div>
      </div>
    </div>
  );
}

/** Escalation to the tier above, inline on the page. */
function EscalateBox({ v, onDirty, onDone }: { v: TicketView; onDirty: (dirty: boolean) => void; onDone: (id?: number) => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const [body, setBody] = useState('');
  const dirty = !!body.trim();
  useEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  const [share, setShare] = useState(true);
  const [priority, setPriority] = useState(v.ticket.priority);
  const go = useTicketMutation((x: { body: string; share_source: boolean; priority: string }) => api<Ticket>('POST', `/api/admin/tickets/${v.ticket.id}/escalate`, x), v.ticket.id);
  const to = v.escalate_to || t('admin.tk_the_operator');
  return (
    <Card>
      <CardHeader icon={<ArrowUpRight />} accent="amber" title={t('admin.tk_escalate_to', { name: to })} description={t('admin.tk_escalate_desc', { name: to })} />
      <CardBody className="space-y-3">
        <Field label={t('admin.tk_escalate_what')} required>
          {(id) => <Textarea id={id} rows={4} value={body} onChange={(e) => setBody(e.target.value)} placeholder={t('admin.tk_escalate_ph')} maxLength={10000} />}
        </Field>
        <div className="flex flex-wrap items-center gap-4">
          {v.ticket.kind === 'customer' && <Checkbox checked={share} onChange={setShare} label={t('admin.tk_share_conversation')} />}
          <Select value={priority} onChange={(e) => setPriority(e.target.value as typeof priority)} className="w-auto!" aria-label={t('admin.tk_priority')}>
            {['low', 'normal', 'high', 'urgent'].map((p) => <option key={p} value={p}>{t(`admin.tk_prio_${p}`)}</option>)}
          </Select>
          <div className="ml-auto flex gap-2">
            <Button onClick={() => onDone()}>{t('admin.cancel')}</Button>
            <Button variant="primary" icon={<ArrowUpRight />} disabled={!body.trim()} loading={go.isPending}
              onClick={() => go.mutate({ body, share_source: v.ticket.kind === 'customer' && share, priority }, {
                onSuccess: (n) => { toast(t('admin.tk_escalated', { name: to })); onDone(n.id); },
                onError: (e) => toast((e as Error).message, 'error'),
              })}>{t('admin.tk_escalate')}</Button>
          </div>
        </div>
        <p className="text-xs text-muted">{t('admin.tk_escalate_hint')}</p>
      </CardBody>
    </Card>
  );
}

function DetailsCard({ v, editable, patch }: { v: TicketView; editable: boolean; patch: (b: Record<string, unknown>) => void }) {
  const { t, lang } = useI18n();
  const { isStaff } = useAuth();
  const meta = useTicketMeta().data;
  const tk = v.ticket;
  const [tags, setTags] = useState<string | null>(null); // null: not edited
  return (
    <Card>
      <CardHeader title={t('admin.tk_details')} />
      <CardBody className="space-y-1">
        {editable ? (
          <>
            <Prop k={t('admin.tk_status')}>
              <Select value={tk.status} onChange={(e) => patch({ status: e.target.value })} className="w-40!">
                {(['open', 'pending', 'waiting', 'resolved', 'closed'] as const).map((s) => <option key={s} value={s}>{t(`admin.tk_status_${s}`)}</option>)}
              </Select>
            </Prop>
            <Prop k={t('admin.tk_priority')}>
              <Select value={tk.priority} onChange={(e) => patch({ priority: e.target.value })} className="w-40!">
                {['low', 'normal', 'high', 'urgent'].map((p) => <option key={p} value={p}>{t(`admin.tk_prio_${p}`)}</option>)}
              </Select>
            </Prop>
            <Prop k={t('admin.tk_category')}>
              <Select value={tk.category_id ?? 0} onChange={(e) => patch({ category_id: Number(e.target.value) })} className="w-40!">
                <option value={0}>—</option>
                {(meta?.categories ?? []).map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
              </Select>
            </Prop>
            {isStaff && tk.handler_id === null && (
              <Prop k={t('admin.tk_assignee')}>
                <Select value={tk.assignee_id ?? 0} onChange={(e) => patch({ assignee_id: Number(e.target.value) })} className="w-40!">
                  <option value={0}>{t('admin.tk_unassigned')}</option>
                  {(meta?.assignees ?? []).map((a) => <option key={a.id} value={a.id}>{a.username}</option>)}
                </Select>
              </Prop>
            )}
            <div className="pt-1">
              <Input value={tags ?? tk.tags.join(', ')} onChange={(e) => setTags(e.target.value)} placeholder={t('admin.tk_tags_ph')}
                onBlur={() => { if (tags === null) return; setTags(null); const next = tags.split(',').map((x) => x.trim()).filter(Boolean); if (next.join(',') !== tk.tags.join(',')) patch({ tags: next }); }} />
            </div>
          </>
        ) : (
          <>
            <Prop k={t('admin.tk_status')}><StatusBadge status={tk.status} /></Prop>
            <Prop k={t('admin.tk_priority')}>{t(`admin.tk_prio_${tk.priority}`)}</Prop>
            {tk.category_name && <Prop k={t('admin.tk_category')}>{tk.category_name}</Prop>}
            {tk.tags.length > 0 && <Prop k={t('admin.tk_tags')}>{tk.tags.join(', ')}</Prop>}
          </>
        )}
        <div className="my-2 border-t border-border" />
        {tk.kind === 'customer' ? (
          <>
            <Prop k={t('admin.tk_customer')}>{tk.requester_name || '—'}</Prop>
            {tk.requester_email && <Prop k={t('admin.f_email')}><a className="text-primary" href={`mailto:${tk.requester_email}`}>{tk.requester_email}</a></Prop>}
          </>
        ) : <Prop k={t('admin.tk_from')}>{tk.account_name}</Prop>}
        <Prop k={t('admin.tk_handler')}>{tk.handler_name || t('admin.tk_the_operator')}</Prop>
        {tk.stream_name && <Prop k={t('admin.tk_channel')}>{tk.stream_name}</Prop>}
        {tk.device && <Prop k={t('admin.tk_device')}>{tk.device}</Prop>}
        <Prop k={t('admin.tk_created')}>{fmtRelative(tk.created_at, lang)}</Prop>
        <Prop k={t('admin.tk_first_response')}>{tk.first_response_at ? fmtRelative(tk.first_response_at, lang) : '—'}</Prop>
        <SLARows tk={tk} />
        {tk.rating && <Prop k={t('admin.tk_rating')}><Stars value={tk.rating} /></Prop>}
        {tk.rating_comment && <p className="rounded-md bg-surface-2 px-2 py-1.5 text-[13px] text-text-2">“{tk.rating_comment}”</p>}
        {tk.via !== 'web' && <Prop k={t('admin.tk_via')}>{tk.via}</Prop>}
      </CardBody>
    </Card>
  );
}

/** The line: state now, recent addresses, why it was refused, the channel. */
function LineCard({ ctx, snapshot, ticket, actions }: { ctx: LineContext; snapshot?: LineContext; ticket: Ticket; actions: boolean }) {
  const { t, lang } = useI18n();
  const toast = useToast();
  const qc = useQueryClient();
  const refresh = useTicketRefresh();
  const [then, setThen] = useState(false);
  const c = then && snapshot?.line ? snapshot : ctx;
  const l = c.line;
  const log = (action: string, detail = '') => api('POST', `/api/admin/tickets/${ticket.id}/actions`, { action, detail }).catch(() => {});
  const run = async (action: string, body: Record<string, unknown>) => {
    try {
      await api('PATCH', `/api/admin/lines/${l.id}`, body);
      await log(action);
      refresh(ticket.id);
      for (const k of ['users', 'line', 'stats', 'dashboard']) qc.invalidateQueries({ queryKey: [k] });
      toast(t('admin.saved'));
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  return (
    <Card>
      <CardHeader icon={<Tv />} title={l.username} description={l.package || undefined}
        actions={<Link to={`/lines/${l.id}/edit`} target="_blank" rel="noopener" className="text-primary" title={t('admin.tk_open_line')}><ExternalLink className="size-4" /></Link>} />
      <CardBody className="space-y-3">
        {snapshot?.line && (
          <div className="flex gap-1 text-xs">
            {[false, true].map((x) => (
              <button key={String(x)} type="button" onClick={() => setThen(x)} className={x === then ? 'rounded bg-surface-3 px-2 py-0.5 text-text' : 'px-2 py-0.5 text-muted hover:text-text'}>
                {t(x ? 'admin.tk_ctx_then' : 'admin.tk_ctx_now')}
              </button>
            ))}
          </div>
        )}
        <div className="space-y-1">
          <Prop k={t('admin.tk_line_status')}>
            <Badge tone={l.status === 'active' && !l.expired ? 'success' : 'danger'} dot>{l.expired ? t('admin.tk_expired') : t(`admin.status_${l.status}`)}</Badge>
          </Prop>
          <Prop k={t('admin.tk_expires')}>{l.start_hours && !l.expired ? fromFirstUse(waitingDays(l), t) : l.exp_date ? fmtDate(l.exp_date, lang) : t('admin.tk_unlimited')}{l.is_trial && <span className="ml-1 text-muted">· {t('admin.tk_trial')}</span>}</Prop>
          <Prop k={t('admin.tk_connections')}>{l.active} / {l.max_connections}</Prop>
          {l.owner_name && <Prop k={t('admin.tk_owner')}>{l.owner_name}</Prop>}
          {l.isp_lock && <Prop k={t('admin.tk_isp_lock')}>{l.isp_name || t('admin.tk_isp_not_yet')}</Prop>}
          {l.countries.length > 0 && <Prop k={t('admin.tk_countries')}>{l.countries.join(', ')}</Prop>}
        </div>
        {c.stream && (
          <div className="rounded-md border border-border p-2.5 text-[13px]">
            <div className="flex items-center gap-2"><Tv className="size-4 text-muted" /><span className="font-medium text-text">{c.stream.name}</span>
              <Badge tone={c.stream.status === 'ok' || c.stream.status === '' ? 'success' : c.stream.status === 'backup' ? 'warning' : 'danger'} dot>{t(`admin.tk_stream_${c.stream.status || 'ok'}`)}</Badge>
            </div>
            {c.stream.last_error && c.stream.status !== 'ok' && <div className="mt-1 text-xs break-words text-muted">{c.stream.last_error}</div>}
          </div>
        )}
        {c.denials.length > 0 && (
          <Section icon={<AlertTriangle />} title={t('admin.tk_denials')}>
            {c.denials.slice(0, 6).map((d, i) => (
              <div key={i} className="flex items-center justify-between gap-2 text-[13px]">
                <Badge tone={denialTone(d.reason)}>{t(`admin.tk_deny_${d.reason}`)}</Badge>
                <span className="text-xs text-muted">{d.ip ? `${d.ip} · ` : ''}{fmtRelative(d.at, lang)}</span>
              </div>
            ))}
          </Section>
        )}
        {c.ips.length > 0 && (
          <Section icon={<Globe />} title={t('admin.tk_recent_ips')}>
            {c.ips.map((ip) => (
              <div key={ip.ip} className="text-[13px]">
                <div className="flex justify-between gap-2"><span className="inline-flex items-center gap-1.5 font-mono text-text">{ip.country && <HostFlag code={ip.country} />}{ip.ip}</span><span className="text-xs text-muted">{ip.country} · {fmtRelative(ip.last_seen, lang)}</span></div>
                {ip.user_agent && <div className="truncate text-xs text-muted" title={ip.user_agent}>{ip.user_agent}</div>}
              </div>
            ))}
          </Section>
        )}
        {actions && !then && (
          <div className="flex flex-wrap gap-2 border-t border-border pt-3">
            {l.status !== 'active' && <Button size="sm" icon={<User />} onClick={() => run('line_enabled', { status: 'active' })}>{t('admin.tk_act_enable')}</Button>}
            {l.isp_lock && l.isp_name && <Button size="sm" icon={<RotateCcw />} onClick={() => run('isp_reset', { reset_isp: true })}>{t('admin.tk_act_isp')}</Button>}
            {!l.allow_vpn && c.denials.some((d) => d.reason === 'vpn') && <Button size="sm" icon={<ShieldOff />} onClick={() => run('vpn_allowed', { allow_vpn: true })}>{t('admin.tk_act_vpn')}</Button>}
            <Link to={`/lines/${l.id}/edit`} target="_blank" rel="noopener" className={buttonClass({ size: 'sm' })}><KeyRound />{t('admin.tk_act_open')}</Link>
          </div>
        )}
        <p className="flex items-center gap-1 text-[11px] text-muted"><Clock className="size-3" />{t('admin.tk_ctx_at', { when: fmtRelative(c.at, lang) })}</p>
      </CardBody>
    </Card>
  );
}

function Section({ icon, title, children }: { icon: ReactNode; title: string; children: ReactNode }) {
  return (
    <div className="space-y-1.5">
      <div className="flex items-center gap-1.5 text-xs font-semibold tracking-wide text-muted uppercase [&_svg]:size-3.5">{icon}{title}</div>
      {children}
    </div>
  );
}

function EventLog({ v }: { v: TicketView }) {
  const { t, lang } = useI18n();
  const [open, setOpen] = useState(false);
  const events = (v.events ?? []).filter((e) => e.type !== 'message' && e.type !== 'note');
  if (events.length === 0) return null;
  return (
    <Card>
      <button type="button" className="flex w-full items-center gap-2 px-5 py-3 text-left text-[13px] font-medium text-text" onClick={() => setOpen(!open)}>
        <History className="size-4 text-muted" />{t('admin.tk_history', { n: events.length })}
        {open ? <ChevronDown className="ml-auto size-4 text-muted" /> : <ChevronRight className="ml-auto size-4 text-muted" />}
      </button>
      {open && (
        <ul className="divide-y divide-border border-t border-border">
          {events.map((e) => (
            <li key={e.id} className="flex flex-wrap items-baseline gap-x-2 px-5 py-2 text-[13px]">
              <span className="w-32 shrink-0 text-xs text-muted tabular">{new Date(e.at).toLocaleString(lang)}</span>
              <span className="text-text">{t(`admin.tk_ev_${e.type}`, e.type === 'mail_failed' ? { to: String(e.data.to ?? ''), error: mailReason(e.data, t) } : eventArgs(e.data, t))}</span>
              {e.actor_name && <span className="text-muted">· {e.actor_name}</span>}
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

// why an e-mail was not sent; events up to 2.0.3 have the mail server's answer, which only the owner gets
const MAIL_REASON: Record<string, string> = { connect: 'admin.int_mail_connect', tls: 'admin.int_mail_tls', login: 'admin.int_mail_login', address: 'admin.tk_mail_address' };
function mailReason(d: Record<string, unknown>, t: (k: string) => string): string {
  return typeof d.error === 'string' && d.error ? d.error : t(MAIL_REASON[String(d.reason)] ?? 'admin.tk_mail_other');
}

function eventArgs(d: Record<string, unknown>, t: (k: string) => string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, val] of Object.entries(d)) {
    if (k === 'from' || k === 'to') out[k] = typeof val === 'string' && ['open', 'pending', 'waiting', 'resolved', 'closed'].includes(val) ? t(`admin.tk_status_${val}`)
      : typeof val === 'string' && ['low', 'normal', 'high', 'urgent'].includes(val) ? t(`admin.tk_prio_${val}`) : String(val ?? '—');
    else if (k === 'action') out[k] = t(`admin.tk_action_${val}`);
    else out[k] = Array.isArray(val) ? val.join(', ') : String(val ?? '');
  }
  return out;
}

/** SLA due times of a ticket (met, left, overdue, paused). */
function SLARows({ tk }: { tk: Ticket }) {
  const { t, lang } = useI18n();
  if (!tk.sla_id) return null;
  const line = (due: string | null, done: string | null, breached: boolean, paused?: boolean) => {
    if (!due) return '—';
    if (done) return <span className={new Date(done) <= new Date(due) ? 'text-success' : 'text-danger'}>{t(new Date(done) <= new Date(due) ? 'admin.tk_sla_met' : 'admin.tk_sla_missed')}</span>;
    if (paused) return <span className="text-muted">{t('admin.tk_sla_paused')}</span>;
    const left = minutesLeft(due) ?? 0;
    return <span className={left < 0 || breached ? 'text-danger' : left < 60 ? 'text-warning' : 'text-text'} title={new Date(due).toLocaleString(lang)}>
      {left < 0 ? t('admin.tk_sla_over', { d: fmtDuration(left, t) }) : t('admin.tk_sla_left', { d: fmtDuration(left, t) })}</span>;
  };
  return (
    <>
      <Prop k={t('admin.tk_sla')}>{tk.sla_name}</Prop>
      <Prop k={t('admin.tk_sla_first_due')}>{line(tk.first_response_due, tk.first_response_at, tk.sla_first_breached)}</Prop>
      <Prop k={t('admin.tk_sla_res_due')}>{line(tk.resolution_due, tk.resolved_at ?? tk.closed_at, tk.sla_res_breached, !!tk.sla_paused_at)}</Prop>
    </>
  );
}
