import { useEffect, useRef, useState, type ReactNode } from 'react';
import { AlarmClock, ArrowUpRight, FileText, Lock, Mail, MessageSquareText, Paperclip, PauseCircle, Send, ShieldCheck, StickyNote, X } from 'lucide-react';
import { useQuery } from '@tanstack/react-query';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { fmtRelative } from '../../lib/format';
import { fmtDuration, fmtSize, minutesLeft, priorityTone, statusTone, systemText, type Priority, type SavedReply, type Ticket, type TicketMessage, type TicketStatus } from '../../lib/tickets';
import { Badge, Button, Select, Textarea, cn } from '../../components/ui';

export function StatusBadge({ status, prefix = 'admin' }: { status: TicketStatus; prefix?: 'admin' | 'account' }) {
  const { t } = useI18n();
  return <Badge tone={statusTone[status]} dot>{t(`${prefix}.tk_status_${status}`)}</Badge>;
}

export function PriorityBadge({ priority }: { priority: Priority }) {
  const { t } = useI18n();
  if (priority === 'normal') return null;
  return <Badge tone={priorityTone[priority]}>{t(`admin.tk_prio_${priority}`)}</Badge>;
}

const urlRe = /(https?:\/\/[^\s<>"]+)/g;

/** Text with line breaks and clickable links (never HTML). */
export function RichText({ text }: { text: string }) {
  const parts = text.split(urlRe);
  return (
    <div className="text-[14px] leading-relaxed break-words whitespace-pre-wrap text-text">
      {parts.map((p, i) => (i % 2 === 1 ? <a key={i} href={p} target="_blank" rel="noopener noreferrer nofollow" className="text-primary underline underline-offset-2">{p}</a> : p))}
    </div>
  );
}

/** The conversation. `mine` is the viewer's side (its messages are tinted). */
export function Thread({ messages, fileUrl, mine, labels, prefix = 'admin', onOpenTicket }: {
  messages: TicketMessage[]; fileUrl: (a: { id: number }) => string; mine?: 'requester' | 'handler';
  labels?: { requester?: string; handler?: string }; prefix?: 'admin' | 'account'; onOpenTicket?: (id: number) => void;
}) {
  const { t, lang } = useI18n();
  return (
    <ol className="space-y-3">
      {messages.map((m) => {
        if (m.kind === 'system') {
          const s = systemText(m.body);
          return (
            <li key={m.id} className="flex items-center justify-center gap-2 py-1 text-xs text-muted">
              <ArrowUpRight className="size-3.5" />
              <span>{t(`${prefix}.tk_sys_${s.key}`, { name: m.author_name, id: s.id ?? '' })}</span>
              {s.id && onOpenTicket && <button type="button" className="text-primary hover:underline" onClick={() => onOpenTicket(s.id!)}>#{s.id}</button>}
              <span>· {fmtRelative(m.created_at, lang)}</span>
            </li>
          );
        }
        const note = m.kind === 'note';
        const own = m.side === mine;
        return (
          <li key={m.id} className={cn('rounded-lg border p-4', note ? 'border-dashed border-warning/50 bg-warning-soft/40' : own ? 'border-primary/25 bg-primary-soft/40' : 'border-border bg-surface')}>
            <div className="mb-2 flex flex-wrap items-center gap-2 text-[13px]">
              <span className="font-medium text-text">{m.author_name || '—'}</span>
              {labels?.[m.side as 'requester' | 'handler'] && labels[m.side as 'requester' | 'handler'] !== m.author_name && <span className="text-muted">{labels[m.side as 'requester' | 'handler']}</span>}
              {note && <Badge tone="warning"><StickyNote className="size-3" />{t('admin.tk_note')}</Badge>}
              {m.via === 'email' && <span className="inline-flex items-center gap-1 text-muted"><Mail className="size-3.5" />{t(`${prefix}.tk_via_email`)}</span>}
              {m.masked && <span className="inline-flex items-center gap-1 text-muted" title={t(`${prefix}.tk_masked_hint`)}><ShieldCheck className="size-3.5" />{t(`${prefix}.tk_masked`)}</span>}
              <span className="ml-auto text-muted" title={new Date(m.created_at).toLocaleString(lang)}>{fmtRelative(m.created_at, lang)}</span>
            </div>
            <RichText text={m.body} />
            {m.attachments.length > 0 && (
              <div className="mt-3 flex flex-wrap gap-2">
                {m.attachments.map((a) => a.mime.startsWith('image/') ? (
                  <a key={a.id} href={fileUrl(a)} target="_blank" rel="noopener noreferrer" className="block overflow-hidden rounded-md border border-border">
                    <img src={fileUrl(a)} alt={a.name} className="h-24 w-auto max-w-56 object-cover" loading="lazy" />
                  </a>
                ) : (
                  <a key={a.id} href={fileUrl(a)} target="_blank" rel="noopener noreferrer"
                    className="inline-flex items-center gap-1.5 rounded-md border border-border px-2.5 py-1.5 text-[13px] text-text-2 hover:bg-surface-2">
                    <FileText className="size-4" />{a.name}<span className="text-muted">{fmtSize(a.size)}</span>
                  </a>
                ))}
              </div>
            )}
          </li>
        );
      })}
    </ol>
  );
}

const accept = 'image/png,image/jpeg,image/gif,image/webp,video/mp4,video/webm,video/quicktime,text/plain,application/pdf';

/** File picker with chips (max 5). */
export function FilePicker({ files, onChange, prefix = 'admin' }: { files: File[]; onChange: (f: File[]) => void; prefix?: 'admin' | 'account' }) {
  const { t } = useI18n();
  const ref = useRef<HTMLInputElement>(null);
  const [error, setError] = useState('');
  // Settings: the largest attachment
  const meta = useQuery({ queryKey: [prefix === 'admin' ? 'ticket-meta' : 'acc-ticket-meta'], queryFn: () => api<{ file_mb?: number }>('GET', `/api/${prefix}/tickets/meta`), staleTime: 60_000 });
  const maxMB = meta.data?.file_mb ?? 5;
  return (
    <div className="flex flex-wrap items-center gap-2">
      <input ref={ref} type="file" multiple accept={accept} className="hidden" onChange={(e) => {
        const picked = Array.from(e.target.files ?? []);
        const big = picked.find((f) => f.size > maxMB << 20);
        setError(big ? t(`${prefix}.tk_file_big`, { name: big.name, mb: maxMB }) : '');
        onChange([...files, ...picked.filter((f) => f.size <= maxMB << 20)].slice(0, 5));
        e.target.value = '';
      }} />
      <Button size="sm" variant="ghost" icon={<Paperclip />} disabled={files.length >= 5} onClick={() => ref.current?.click()}>{t(`${prefix}.tk_attach`)}</Button>
      {files.map((f, i) => (
        <span key={i} className="inline-flex items-center gap-1 rounded-md bg-surface-2 px-2 py-1 text-xs text-text-2">
          {f.name} <span className="text-muted">{fmtSize(f.size)}</span>
          <button type="button" aria-label={t('admin.remove')} onClick={() => onChange(files.filter((_, j) => j !== i))}><X className="size-3.5" /></button>
        </span>
      ))}
      {error && <span className="text-xs text-danger">{error}</span>}
    </div>
  );
}

/** Answer box of the panel: reply or internal note, saved replies, files, status after sending. */
export function Composer({ canNote, onSend, sending, replies, vars, defaultStatus = 'pending', statuses, placeholder, toolbar, onDirty }: {
  canNote: boolean; onSend: (v: { body: string; note: boolean; status: string; files: File[] }) => Promise<unknown>; sending: boolean;
  replies?: SavedReply[]; vars?: Record<string, string>; defaultStatus?: string; statuses?: TicketStatus[]; placeholder?: string; toolbar?: ReactNode; /** there is something written that is not sent */ onDirty?: (dirty: boolean) => void;
}) {
  const { t } = useI18n();
  const [body, setBody] = useState('');
  const [note, setNote] = useState(false);
  const [files, setFiles] = useState<File[]>([]);
  const [status, setStatus] = useState(defaultStatus);
  const dirty = !!body.trim() || files.length > 0;
  useEffect(() => { onDirty?.(dirty); }, [dirty]); // eslint-disable-line react-hooks/exhaustive-deps
  const running = useRef(false); // Ctrl+Enter pressed twice sends once
  const send = async () => {
    if (!body.trim() || running.current) return;
    running.current = true;
    try {
      await onSend({ body, note, status: note ? '' : status, files });
      setBody((b) => (b === body ? '' : b)); setFiles([]); setNote(false);
    } catch { /* onSend has shown it; the text stays */ } finally { running.current = false; }
  };
  const fill = (r: SavedReply) => {
    let text = r.body;
    if (vars) text = text.replace(/\{(\w+)\}/g, (m, k: string) => (k in vars ? vars[k] : m));
    setBody((b) => (b.trim() ? b + '\n\n' + text : text));
  };
  return (
    <div className={cn('rounded-lg border bg-surface', note ? 'border-dashed border-warning/60' : 'border-border')}>
      {canNote && (
        <div className="flex gap-1 border-b border-border px-2 pt-2">
          {([false, true] as const).map((n) => (
            <button key={String(n)} type="button" onClick={() => setNote(n)}
              className={cn('inline-flex items-center gap-1.5 rounded-t-md px-3 py-1.5 text-[13px] font-medium', note === n ? 'bg-surface-2 text-text' : 'text-muted hover:text-text')}>
              {n ? <Lock className="size-3.5" /> : <MessageSquareText className="size-3.5" />}{t(n ? 'admin.tk_tab_note' : 'admin.tk_tab_reply')}
            </button>
          ))}
        </div>
      )}
      <Textarea rows={6} value={body} onChange={(e) => setBody(e.target.value)} placeholder={placeholder ?? t(note ? 'admin.tk_note_ph' : 'admin.tk_reply_ph')}
        className="rounded-none border-0 shadow-none focus:ring-0" maxLength={10000}
        onKeyDown={(e) => { if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') { e.preventDefault(); send(); } }} />
      <div className="flex flex-wrap items-center gap-2 border-t border-border p-2">
        <FilePicker files={files} onChange={setFiles} />
        {replies && replies.length > 0 && (
          <Select value="" onChange={(e) => { const r = replies.find((x) => x.id === Number(e.target.value)); if (r) fill(r); }} className="w-auto! max-w-56">
            <option value="">{t('admin.tk_insert_reply')}</option>
            {replies.map((r) => <option key={r.id} value={r.id}>{r.title}</option>)}
          </Select>
        )}
        {toolbar}
        <div className="ml-auto flex items-center gap-2">
          {!note && statuses && (
            <Select value={status} onChange={(e) => setStatus(e.target.value)} className="w-auto!" aria-label={t('admin.tk_after_send')}>
              {statuses.map((s) => <option key={s} value={s}>{t('admin.tk_send_as', { status: t(`admin.tk_status_${s}`) })}</option>)}
            </Select>
          )}
          <Button variant="primary" icon={note ? <Lock /> : <Send />} loading={sending} disabled={!body.trim()} onClick={send}>
            {t(note ? 'admin.tk_add_note' : 'admin.tk_send')}
          </Button>
        </div>
      </div>
    </div>
  );
}

export function Prop({ k, children }: { k: ReactNode; children: ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-3 py-1 text-[13px]">
      <span className="text-muted">{k}</span>
      <span className="min-w-0 text-right text-text">{children}</span>
    </div>
  );
}

/** The next SLA due time of a ticket: left or overdue; paused while waiting for the requester. */
export function SLABadge({ t: tk }: { t: Ticket }) {
  const { t } = useI18n();
  if (tk.status === 'resolved' || tk.status === 'closed') return <span className="text-xs text-muted">—</span>;
  const due = tk.first_response_at ? tk.resolution_due : tk.first_response_due;
  if (!due) return <span className="text-xs text-muted">—</span>;
  if (tk.first_response_at && tk.sla_paused_at) return <Badge><PauseCircle className="size-3" />{t('admin.tk_sla_paused')}</Badge>;
  const left = minutesLeft(due) ?? 0;
  const label = tk.first_response_at ? 'res' : 'first';
  if (left < 0) return <Badge tone="danger"><AlarmClock className="size-3" />{t('admin.tk_sla_over', { d: fmtDuration(left, t) })}</Badge>;
  return <Badge tone={left < 60 ? 'warning' : 'neutral'} className="tabular" >{t(`admin.tk_sla_${label}_in`, { d: fmtDuration(left, t) })}</Badge>;
}

/** Sort key: the most urgent first (overdue, then soon). */
export function slaSort(tk: Ticket) {
  if (tk.status === 'resolved' || tk.status === 'closed') return 1e12;
  const due = tk.first_response_at ? tk.resolution_due : tk.first_response_due;
  if (!due || (tk.first_response_at && tk.sla_paused_at)) return 1e11;
  return new Date(due).getTime();
}
