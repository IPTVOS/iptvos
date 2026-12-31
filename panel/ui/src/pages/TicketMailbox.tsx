import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Inbox, Mail } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtRelative } from '../lib/format';
import { Alert, Button, Card, CardActions, CardBody, CardHeader, Checkbox, Field, InfoTip, Input, NumberInput, Select, Skeleton, Switch, TipPart, useToast } from '../components/ui';

interface Mailbox { enabled: boolean; address: string; plus: boolean; host: string; port: number; tls: string; user: string; folder: string; has_password: boolean }
interface MailboxState { mailbox: Mailbox; status: { last_poll: string | null; last_error: string; imported: number; rejected: number; last_import: string | null } }

/** Settings › E-mail › incoming: the support mailbox replies to ticket mails are read from (IMAP). */
export function TicketMailboxCard() {
  const { t, lang } = useI18n();
  const { isOwner } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const q = useQuery({ queryKey: ['ticket-mailbox'], queryFn: () => api<MailboxState>('GET', '/api/admin/tickets/mailbox'), refetchInterval: 30_000 });
  const [m, setM] = useState<Mailbox | null>(null);
  const [password, setPassword] = useState('');
  useEffect(() => { if (q.data && !m) setM(q.data.mailbox); }, [q.data, m]);
  const save = useMutation({
    mutationFn: () => api<MailboxState>('PUT', '/api/admin/tickets/mailbox', { ...m, ...(password ? { password } : {}) }),
    onSuccess: (r) => { qc.setQueryData(['ticket-mailbox'], r); qc.invalidateQueries({ queryKey: ['integrations'] }); setM(r.mailbox); setPassword(''); toast(t('admin.saved')); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const test = useMutation({
    mutationFn: () => api<{ unread: number }>('POST', '/api/admin/tickets/mailbox/test'),
    onSuccess: (r) => toast(t('admin.tk_mailbox_ok', { n: r.unread })),
    onError: (e) => toast((e as Error).message, 'error'),
  });
  if (q.isLoadingError) return <Alert tone="danger">{(q.error as Error).message}</Alert>;
  if (!m) return <Skeleton className="h-80" />;
  const st = q.data?.status;
  const ro = !isOwner;
  return (
    <Card>
      <CardHeader icon={<Mail />} title={<span className="flex items-center gap-2">{t('admin.tk_mailbox')}
        <InfoTip label={t('admin.or_info')} title={t('admin.tk_mailbox')}>
          <TipPart label={t('admin.or_tip_does')}>{t('admin.tk_mailbox_does')}</TipPart>
          <TipPart label={t('admin.or_tip_rec')}>{t('admin.tk_mailbox_rec')}</TipPart>
        </InfoTip></span>} />
      <CardBody className="space-y-4">
        <Switch checked={m.enabled} disabled={ro} onChange={(v) => setM({ ...m, enabled: v })} label={t('admin.tk_mailbox_on')} description={t('admin.tk_mailbox_on_desc')} />
        <Field label={t('admin.tk_mailbox_address')} hint={t('admin.tk_mailbox_address_hint')}>{(id) => <Input id={id} type="email" value={m.address} disabled={ro} onChange={(e) => setM({ ...m, address: e.target.value })} placeholder="support@example.com" />}</Field>
        <Checkbox checked={m.plus} disabled={ro} onChange={(v) => setM({ ...m, plus: v })} label={t('admin.tk_mailbox_plus')} description={t('admin.tk_mailbox_plus_desc')} />
        <div className="grid grid-cols-[1fr_96px] gap-3">
          <Field label={t('admin.tk_mailbox_host')}>{(id) => <Input id={id} value={m.host} disabled={ro} onChange={(e) => setM({ ...m, host: e.target.value })} placeholder="imap.example.com" />}</Field>
          <Field label={t('admin.tk_mailbox_port')}>{(id) => <NumberInput id={id} integer fallback={993} value={m.port} disabled={ro} onChange={(v) => setM({ ...m, port: v })} />}</Field>
        </div>
        <div className="grid grid-cols-2 gap-3">
          <Field label={t('admin.tk_mailbox_tls')}>
            {(id) => (
              <Select id={id} value={m.tls} disabled={ro} onChange={(e) => setM({ ...m, tls: e.target.value })}>
                <option value="tls">TLS (993)</option><option value="starttls">STARTTLS (143)</option><option value="none">{t('admin.tk_mailbox_tls_none')}</option>
              </Select>
            )}
          </Field>
          <Field label={t('admin.tk_mailbox_folder')}>{(id) => <Input id={id} value={m.folder} disabled={ro} onChange={(e) => setM({ ...m, folder: e.target.value })} />}</Field>
        </div>
        <div className="grid grid-cols-2 gap-3">
          <Field label={t('admin.tk_mailbox_user')}>{(id) => <Input id={id} value={m.user} disabled={ro} autoComplete="off" onChange={(e) => setM({ ...m, user: e.target.value })} />}</Field>
          <Field label={t('admin.tk_mailbox_password')} hint={m.has_password ? t('admin.tk_mailbox_password_kept') : undefined}>
            {(id) => <Input id={id} type="password" value={password} disabled={ro} autoComplete="new-password" onChange={(e) => setPassword(e.target.value)} placeholder={m.has_password ? '••••••' : ''} />}
          </Field>
        </div>
        {st?.last_error && <Alert tone="danger">{st.last_error}</Alert>}
        {st?.last_poll && (
          <p className="flex items-center gap-1.5 text-xs text-muted"><Inbox className="size-3.5" />
            {t('admin.tk_mailbox_status', { when: fmtRelative(st.last_poll, lang), imported: st.imported, rejected: st.rejected })}</p>
        )}
      </CardBody>
      {isOwner && (
        <CardActions>
          <Button loading={test.isPending} disabled={!m.host} onClick={() => test.mutate()}>{t('admin.tk_mailbox_test')}</Button>
          <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>{t('admin.save')}</Button>
        </CardActions>
      )}
    </Card>
  );
}
