import { useEffect, useState } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Activity, ArrowLeft, BookOpen, CheckCircle2, ChevronRight, LifeBuoy, Plus, Search, Send } from 'lucide-react';
import { api, ApiError } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import { apiForm, type Category, type Ticket, type TicketMessage } from '../lib/tickets';
import { Alert, Button, Card, CardBody, EmptyState, Field, Input, Select, Skeleton, Textarea, buttonClass, cn, useLeaveGuard, useToast } from '../components/ui';
import { FilePicker, StatusBadge, Thread } from '../pages/tickets/parts';
import { Frame, WithSession } from './AccountPage';
import { HelpSuggestions, IncidentBanner } from './Help';
import { RateBox, Stars } from '../pages/tickets/Rating';

interface Meta { categories: Category[]; lines: { id: number; username: string; status: string }[]; email: string }

const catName = (c: Category, lang: string) => c.translations?.[lang]?.name || c.name;
const catDesc = (c: Category, lang: string) => c.translations?.[lang]?.description || c.description;

/** Support in the customer area: the customer's requests to its provider. */
export function TicketsHome() {
  return <WithSession>{(s) => <Frame s={s}><TicketList /></Frame>}</WithSession>;
}

function TicketList() {
  const { t, lang } = useI18n();
  const [params] = useSearchParams();
  const line = params.get('line');
  const q = useQuery({ queryKey: ['acc-tickets'], queryFn: () => api<{ items: Ticket[]; total: number }>('GET', '/api/account/tickets'), refetchInterval: 30_000 });
  const items = (q.data?.items ?? []).filter((tk) => !line || String(tk.line_id) === line);
  return (
    <>
      <Link to={line ? `/account/lines/${line}` : '/account'} className="inline-flex items-center gap-1.5 text-sm text-text-2 hover:text-text"><ArrowLeft className="size-4" />{t('account.back')}</Link>
      <div className="flex flex-wrap items-center gap-3">
        <div className="min-w-0 flex-1">
          <h1 className="text-xl font-semibold tracking-tight text-text">{t('account.tk_support')}</h1>
          <p className="text-sm text-text-2">{t('account.tk_support_sub')}</p>
        </div>
        <Link to="/status" className={buttonClass({ variant: 'ghost' })}><Activity />{t('account.st_link')}</Link>
        <Link to="/account/help" className={buttonClass()}><BookOpen />{t('account.kb_title')}</Link>
        <Link to={`/account/tickets/new${line ? `?line=${line}` : ''}`} className={buttonClass({ variant: 'primary' })}><Plus />{t('account.tk_new')}</Link>
      </div>
      <IncidentBanner />
      {q.isLoading ? <Skeleton className="h-40" /> : q.isError ? <Alert tone="danger">{(q.error as Error).message}</Alert> : items.length === 0 ? (
        <Card><EmptyState icon={<LifeBuoy />} title={t('account.tk_none')} description={t('account.tk_none_desc')} /></Card>
      ) : (
        <Card>
          <ul className="divide-y divide-border">
            {items.map((tk) => (
              <li key={tk.id}>
                <Link to={`/account/tickets/${tk.id}`} className="flex items-center gap-3 px-5 py-3 hover:bg-surface-2">
                  {tk.unread ? <span className="size-2 shrink-0 rounded-full bg-primary" /> : <span className="size-2 shrink-0" />}
                  <div className="min-w-0 flex-1">
                    <div className={cn('truncate', tk.unread ? 'font-semibold text-text' : 'text-text')}>{tk.subject}</div>
                    <div className="truncate text-xs text-muted">#{tk.id} · {tk.line_name}{tk.category_name ? ` · ${tk.category_name}` : ''} · {fmtRelative(tk.last_message_at, lang)}</div>
                  </div>
                  <StatusBadge status={tk.status} prefix="account" />
                  <ChevronRight className="size-4 text-muted" />
                </Link>
              </li>
            ))}
          </ul>
        </Card>
      )}
    </>
  );
}

/** The device of a ticket: the id is what is stored (unchanged), the label is translated. */
const DEVICES: { id: string; key: string }[] = [
  { id: 'Smart TV (Samsung / LG)', key: 'smart_tv' }, { id: 'Android TV / Fire TV', key: 'android_tv' }, { id: 'MAG / Formuler box', key: 'mag' }, { id: 'Apple TV', key: 'apple_tv' },
  { id: 'iPhone / iPad', key: 'iphone' }, { id: 'Android phone / tablet', key: 'android' }, { id: 'Windows / Mac', key: 'desktop' }, { id: 'Enigma2', key: 'enigma2' },
];

export function NewTicket() {
  return <WithSession>{(s) => <Frame s={s}><NewTicketForm /></Frame>}</WithSession>;
}

function NewTicketForm() {
  const { t, lang } = useI18n();
  const nav = useNavigate();
  const [params] = useSearchParams();
  const metaQ = useQuery({ queryKey: ['acc-ticket-meta'], queryFn: () => api<Meta>('GET', '/api/account/tickets/meta') });
  const meta = metaQ.data;
  const [line, setLine] = useState<number | null>(Number(params.get('line')) || null);
  const [cat, setCat] = useState<Category | null>(null);
  const [channel, setChannel] = useState<{ id: number; name: string } | null>(null);
  const [chQ, setChQ] = useState('');
  const [device, setDevice] = useState('');
  const [subject, setSubject] = useState('');
  const [body, setBody] = useState('');
  const [email, setEmail] = useState('');
  const [files, setFiles] = useState<File[]>([]);
  const leave = useLeaveGuard(!!subject.trim() || !!body.trim() || files.length > 0, { title: t('account.tk_leave_title'), text: t('account.tk_leave_text') });
  useEffect(() => { if (meta && !line && meta.lines.length > 0) setLine(meta.lines[0].id); }, [meta, line]);
  const [search, setSearch] = useState(''); // what is asked for: the typing, a moment later
  useEffect(() => { const h = setTimeout(() => setSearch(chQ.trim()), 300); return () => clearTimeout(h); }, [chQ]);
  const channels = useQuery({
    queryKey: ['acc-ticket-channels', line, search], enabled: !!line && !!cat?.needs_channel,
    queryFn: () => api<{ id: number; name: string }[]>('GET', `/api/account/tickets/channels?line_id=${line}&q=${encodeURIComponent(search)}`),
  });
  const create = useMutation({
    mutationFn: () => apiForm<{ id: number }>('POST', '/api/account/tickets', {
      subject, body, category_id: cat?.id ?? null, line_id: line, stream_id: channel?.id ?? null, device, email: meta?.email ? '' : email,
    }, files),
    onSuccess: (r) => leave(() => nav(`/account/tickets/${r.id}`, { replace: true })),
  });
  if (metaQ.isLoadingError) return <Alert tone="danger">{(metaQ.error as Error).message}</Alert>;
  if (!meta) return <Skeleton className="h-96" />;
  const noLine = meta.lines.length === 0;
  const ready = !!line && !!cat && subject.trim() && body.trim() && (!cat.needs_channel || channel) && (!cat.needs_device || device) && (meta.email || email.includes('@') || !email);
  return (
    <>
      <Link to="/account/tickets" className="inline-flex items-center gap-1.5 text-sm text-text-2 hover:text-text"><ArrowLeft className="size-4" />{t('account.tk_support')}</Link>
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-text">{t('account.tk_new')}</h1>
        <p className="text-sm text-text-2">{t('account.tk_new_sub')}</p>
      </div>
      {create.error && <Alert tone="danger">{(create.error as Error).message}</Alert>}
      {noLine && <Alert tone="warning">{t('account.tk_need_line')}</Alert>}
      <IncidentBanner only={channel?.id ?? null} />
      <Card>
        <CardBody className="space-y-5">
          {meta.lines.length > 1 && (
            <Field label={t('account.tk_which_line')}>
              {(id) => (
                <Select id={id} value={line ?? ''} onChange={(e) => { setLine(Number(e.target.value)); setChannel(null); }}>
                  {meta.lines.map((l) => <option key={l.id} value={l.id}>{l.username}</option>)}
                </Select>
              )}
            </Field>
          )}
          <div>
            <div className="mb-2 text-[13px] font-medium text-text">{t('account.tk_what_about')}</div>
            <div className="grid gap-2 sm:grid-cols-2">
              {meta.categories.map((c) => (
                <button key={c.id} type="button" onClick={() => { setCat(c); setChannel(null); }}
                  className={cn('rounded-lg border p-3 text-left transition-colors', cat?.id === c.id ? 'border-primary bg-primary-soft/50' : 'border-border hover:border-border-strong')}>
                  <div className="font-medium text-text">{catName(c, lang)}</div>
                  {catDesc(c, lang) && <div className="mt-0.5 text-xs text-text-2">{catDesc(c, lang)}</div>}
                </button>
              ))}
            </div>
          </div>
          {cat?.needs_channel && (
            <Field label={t('account.tk_which_channel')} required>
              {(id) => (
                <div className="space-y-2">
                  <div className="relative">
                    <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" />
                    <Input id={id} value={chQ} onChange={(e) => { setChQ(e.target.value); setChannel(null); }} placeholder={t('account.tk_channel_ph')} className="pl-9!" />
                  </div>
                  {channel ? (
                    <div className="flex items-center justify-between rounded-md border border-primary bg-primary-soft/50 px-3 py-2 text-[13px]">
                      <span className="font-medium text-text">{channel.name}</span>
                      <button type="button" className="text-primary" onClick={() => setChannel(null)}>{t('account.tk_change')}</button>
                    </div>
                  ) : (
                    <div className="max-h-48 overflow-auto rounded-md border border-border">
                      {(channels.data ?? []).map((ch) => (
                        <button key={ch.id} type="button" onClick={() => setChannel(ch)} className="block w-full px-3 py-1.5 text-left text-[13px] text-text hover:bg-surface-2">{ch.name}</button>
                      ))}
                      {channels.data && channels.data.length === 0 && <div className="px-3 py-2 text-[13px] text-muted">{t('account.tk_no_channels')}</div>}
                    </div>
                  )}
                </div>
              )}
            </Field>
          )}
          {cat?.needs_device && (
            <Field label={t('account.tk_which_device')} required>
              {(id) => (
                <Select id={id} value={device} onChange={(e) => setDevice(e.target.value)}>
                  <option value="">—</option>
                  {DEVICES.map((d) => <option key={d.id} value={d.id}>{t(`account.tk_dev_${d.key}`)}</option>)}
                  <option value="Other">{t('account.tk_device_other')}</option>
                </Select>
              )}
            </Field>
          )}
          <Field label={t('account.tk_subject')} required>{(id) => <Input id={id} value={subject} maxLength={200} onChange={(e) => setSubject(e.target.value)} />}</Field>
          <HelpSuggestions q={subject} category={cat?.id ?? null} />
          <Field label={t('account.tk_message')} required hint={t('account.tk_message_hint')}>
            {(id) => <Textarea id={id} rows={6} value={body} maxLength={10000} onChange={(e) => setBody(e.target.value)} />}
          </Field>
          <FilePicker files={files} onChange={setFiles} prefix="account" />
          {!meta.email && (
            <Field label={t('account.tk_email')} hint={t('account.tk_email_hint')}>
              {(id) => <Input id={id} type="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="name@example.com" />}
            </Field>
          )}
          <div className="flex justify-end border-t border-border pt-4">
            <Button variant="primary" icon={<Send />} disabled={!ready || noLine} loading={create.isPending} onClick={() => create.mutate()}>{t('account.tk_send')}</Button>
          </div>
        </CardBody>
      </Card>
    </>
  );
}

export function TicketPage() {
  return <WithSession>{(s) => <Frame s={s}><TicketView /></Frame>}</WithSession>;
}

function TicketView() {
  const { t, lang } = useI18n();
  const toast = useToast();
  const { id } = useParams();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['acc-ticket', id], queryFn: () => api<{ ticket: Ticket; messages: TicketMessage[]; incident?: { title: string; message: string; status: string } }>('GET', `/api/account/tickets/${id}`), refetchInterval: 20_000 });
  const [body, setBody] = useState('');
  const [files, setFiles] = useState<File[]>([]);
  useLeaveGuard(!!body.trim() || files.length > 0, { title: t('account.tk_leave_title'), text: t('account.tk_leave_text') });
  const refresh = () => { qc.invalidateQueries({ queryKey: ['acc-ticket', id] }); qc.invalidateQueries({ queryKey: ['acc-tickets'] }); };
  const reply = useMutation({
    mutationFn: () => apiForm('POST', `/api/account/tickets/${id}/messages`, { body }, files),
    onSuccess: () => { setBody(''); setFiles([]); refresh(); },
  });
  const close = useMutation({ mutationFn: () => api('PATCH', `/api/account/tickets/${id}`, { status: 'closed' }), onSuccess: refresh, onError: (e) => toast((e as Error).message, 'error') });
  if (q.isLoadingError) return <Alert tone="danger">{q.error instanceof ApiError && q.error.status === 404 ? t('account.tk_not_found') : q.error.message}</Alert>;
  if (!q.data) return <Skeleton className="h-96" />;
  const tk = q.data.ticket;
  const done = tk.status === 'closed';
  return (
    <>
      <Link to="/account/tickets" className="inline-flex items-center gap-1.5 text-sm text-text-2 hover:text-text"><ArrowLeft className="size-4" />{t('account.tk_support')}</Link>
      <div className="flex flex-wrap items-start gap-3">
        <div className="min-w-0 flex-1">
          <div className="text-xs text-muted">#{tk.id} · {tk.line_name}{tk.category_name ? ` · ${tk.category_name}` : ''} · {fmtRelative(tk.created_at, lang)}</div>
          <h1 className="text-xl font-semibold tracking-tight break-words text-text">{tk.subject}</h1>
          <div className="mt-1.5"><StatusBadge status={tk.status} prefix="account" /></div>
        </div>
        {!done && <Button icon={<CheckCircle2 />} loading={close.isPending} onClick={() => close.mutate()}>{t('account.tk_solved')}</Button>}
      </div>
      {tk.status === 'pending' && <Alert tone="info">{t('account.tk_pending_hint', { name: tk.handler_name })}</Alert>}
      {tk.status === 'waiting' && <Alert tone="info">{t('account.tk_waiting_hint')}</Alert>}
      {q.data.incident && (
        <Alert tone={q.data.incident.status === 'open' ? 'warning' : 'success'} title={q.data.incident.title}>
          {q.data.incident.message && <p>{q.data.incident.message}</p>}
          <p className="mt-1 text-xs opacity-80">{t(q.data.incident.status === 'open' ? 'account.inc_linked_open' : 'account.inc_linked_done')}</p>
        </Alert>
      )}
      <Thread messages={q.data.messages} prefix="account" mine="requester" fileUrl={(a) => `/api/account/tickets/${tk.id}/files/${a.id}`}
        labels={{ requester: t('account.tk_you'), handler: t('account.tk_team', { name: tk.handler_name }) }} />
      {(tk.status === 'resolved' || tk.status === 'closed') && (tk.rating
        ? <Card><CardBody className="flex flex-wrap items-center gap-3 text-[14px] text-text-2">{t('account.tk_rated')} <Stars value={tk.rating} /></CardBody></Card>
        : <RateBox prefix="account" url={`/api/account/tickets/${tk.id}/rating`} onDone={refresh} />)}
      {reply.error && <Alert tone="danger">{(reply.error as Error).message}</Alert>}
      <Card>
        <CardBody className="space-y-3">
          <Textarea rows={4} value={body} maxLength={10000} onChange={(e) => setBody(e.target.value)} placeholder={t(done ? 'account.tk_reopen_ph' : 'account.tk_reply_ph')} aria-label={t('account.tk_message')} />
          <div className="flex flex-wrap items-center gap-2">
            <FilePicker files={files} onChange={setFiles} prefix="account" />
            <Button className="ml-auto" variant="primary" icon={<Send />} disabled={!body.trim()} loading={reply.isPending} onClick={() => reply.mutate()}>{t('account.tk_send')}</Button>
          </div>
        </CardBody>
      </Card>
    </>
  );
}
