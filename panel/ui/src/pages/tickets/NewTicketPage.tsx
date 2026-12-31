import { useState } from 'react';
import { useNavigate } from 'react-router';
import { ArrowLeft, Send, Tv } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { apiForm, useTicketMeta, useTicketMutation, type Priority, type Ticket } from '../../lib/tickets';
import { searchTicketChannels, type TicketChannel } from '../../lib/queries';
import { Alert, Button, Card, CardBody, ComboBox, Field, FormBar, Input, PageHeader, Select, Skeleton, Textarea, useLeaveGuard, useToast } from '../../components/ui';
import { FilePicker } from './parts';

/** A new ticket to the tier above (the team: to a super reseller), on its own page. */
export function NewTicketPage() {
  const { t } = useI18n();
  const { isStaff, admin } = useAuth();
  const meta = useTicketMeta().data;
  const navigate = useNavigate();
  const toast = useToast();
  const [account, setAccount] = useState<number | null>(null);
  const [category, setCategory] = useState<number | null>(null);
  const [priority, setPriority] = useState<Priority>('normal');
  const [subject, setSubject] = useState('');
  const [body, setBody] = useState('');
  const [files, setFiles] = useState<File[]>([]);
  const [channel, setChannel] = useState<TicketChannel | null>(null);
  const leave = useLeaveGuard(!!subject.trim() || !!body.trim() || files.length > 0);
  const create = useTicketMutation((x: Record<string, unknown>) => apiForm<Ticket>('POST', '/api/admin/tickets', x, files));
  if (!meta) return <Skeleton className="h-96" />;
  const cats = meta.categories.filter((c) => c.audience !== 'customer');
  const to = isStaff ? null : meta.escalate_to ?? (!admin?.parent_id ? t('admin.tk_the_operator') : null); // a top-level reseller writes to the team
  const supers = meta.top_resellers ?? [];
  const target = account ?? supers[0]?.id ?? null;
  const needsChannel = !!cats.find((c) => c.id === category)?.needs_channel;
  const ready = subject.trim() && body.trim() && (!isStaff || target) && (!needsChannel || channel);
  const submit = () => create.mutate({ subject, body, priority, category_id: category, stream_id: channel?.id ?? null, ...(isStaff ? { account_id: target } : {}) }, {
    onSuccess: (tk) => { toast(t('admin.tk_created_ok')); leave(() => navigate(`/tickets/${tk.id}`, { replace: true })); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  return (
    <form onSubmit={(e) => { e.preventDefault(); if (ready && (isStaff || to)) submit(); }} className="space-y-4">
      <PageHeader title={t('admin.tk_new')} description={isStaff ? t('admin.tk_new_team_sub') : t('admin.tk_new_sub', { name: to ?? '' })}
        actions={<Button variant="ghost" icon={<ArrowLeft />} onClick={() => navigate('/tickets')}>{t('admin.back')}</Button>} />
      {!isStaff && !to && <Alert tone="warning">{t('admin.tk_no_upper')}</Alert>}
      <Card>
        <CardBody className="space-y-4">
          {isStaff ? (
            <Field label={t('admin.tk_to_super')} hint={t('admin.tk_to_super_hint')} required>
              {(id) => supers.length === 0 ? <Alert tone="warning">{t('admin.tk_no_supers')}</Alert> : (
                <Select id={id} value={target ?? ''} onChange={(e) => setAccount(Number(e.target.value))}>
                  {supers.map((s) => <option key={s.id} value={s.id}>{s.username}{s.company ? ` · ${s.company}` : ''}</option>)}
                </Select>
              )}
            </Field>
          ) : to && <Field label={t('admin.tk_to')}>{() => <div className="text-[14px] font-medium text-text">{to}</div>}</Field>}
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('admin.tk_category')}>
              {(id) => (
                <Select id={id} value={category ?? ''} onChange={(e) => {
                  const c = cats.find((x) => x.id === Number(e.target.value));
                  setCategory(c?.id ?? null);
                  if (c) setPriority(c.default_priority);
                }}>
                  <option value="">—</option>
                  {cats.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
                </Select>
              )}
            </Field>
            <Field label={t('admin.tk_priority')}>
              {(id) => (
                <Select id={id} value={priority} onChange={(e) => setPriority(e.target.value as Priority)}>
                  {(['low', 'normal', 'high', 'urgent'] as const).map((p) => <option key={p} value={p}>{t(`admin.tk_prio_${p}`)}</option>)}
                </Select>
              )}
            </Field>
          </div>
          <Field label={t('admin.tk_channel')} required={needsChannel}
            hint={`${needsChannel ? t('admin.tk_channel_hint_req') : t('admin.tk_channel_hint_opt')}${isStaff ? '' : ` ${t('admin.tk_channel_hint_lines')}`}`}>
            {(id) => (
              <ComboBox<TicketChannel> id={id} value={channel} onChange={setChannel} search={(q) => searchTicketChannels(q)}
                getKey={(c) => c.id} getLabel={(c) => c.name} renderOption={(c) => <ChannelRow channel={c} />}
                placeholder={t('admin.tk_channel_ph')} minCharsLabel={t('admin.tk_channel_min', { n: 2 })} emptyLabel={t('admin.tk_channel_none')}
                loadingLabel={t('admin.tk_channel_searching')} errorLabel={t('admin.tk_channel_failed')} clearLabel={t('admin.tk_channel_clear')} />
            )}
          </Field>
          <Field label={t('admin.tk_subject')} required>{(id) => <Input id={id} value={subject} maxLength={200} onChange={(e) => setSubject(e.target.value)} />}</Field>
          <Field label={t('admin.tk_message')} required hint={t('admin.tk_message_hint')}>
            {(id) => <Textarea id={id} rows={8} value={body} maxLength={10000} onChange={(e) => setBody(e.target.value)} />}
          </Field>
          <FilePicker files={files} onChange={setFiles} />
        </CardBody>
      </Card>
      <FormBar onCancel={() => navigate('/tickets')} saveIcon={<Send />} saveLabel={t('admin.tk_send')} saving={create.isPending} disabled={!ready || (!isStaff && !to)} />
    </form>
  );
}

/** A channel in the picker: logo, name and category. */
function ChannelRow({ channel: c }: { channel: TicketChannel }) {
  const [broken, setBroken] = useState(false);
  return (
    <span className="flex min-w-0 flex-1 items-center gap-2">
      {c.logo && !broken
        ? <img src={c.logo} alt="" loading="lazy" onError={() => setBroken(true)} className="size-6 shrink-0 rounded bg-surface-3 object-contain p-0.5" />
        : <span className="flex size-6 shrink-0 items-center justify-center rounded bg-surface-3 text-muted"><Tv className="size-3.5" /></span>}
      <span className="min-w-0 flex-1 truncate">{c.name}</span>
      {c.category && <span className="max-w-[40%] shrink-0 truncate text-xs text-muted">{c.category}</span>}
    </span>
  );
}
