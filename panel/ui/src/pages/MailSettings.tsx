import { useEffect, useState } from 'react';
import { Mail, MailWarning, MailX, Save, Send, Trash2 } from 'lucide-react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { api } from '../lib/api';
import { fmtRelative } from '../lib/format';
import { Alert, Badge, Button, Card, CardActions, CardBody, CardGrid, CardHeader, DataTable, Field, Input, NumberInput, PasswordInput, Select, Skeleton, errorMessage, useConfirm, useToast, type Column } from '../components/ui';

type TLS = 'starttls' | 'tls' | 'none';
interface MailForm { host: string; port: number; user: string; pass: string; from: string; tls: TLS }
interface MailState { source: 'panel' | 'none'; settings: MailForm; has_password: boolean; configured: boolean }

// Common providers: server, port and user name filled in (the password / API key stays yours).
// Resend (resend.com/docs/send-with-smtp): user "resend", the API key as password, port 465 with TLS.
const PRESETS: Record<string, Partial<MailForm>> = {
  resend: { host: 'smtp.resend.com', port: 465, tls: 'tls', user: 'resend' },
  mailgun: { host: 'smtp.mailgun.org', port: 587, tls: 'starttls' },
  brevo: { host: 'smtp-relay.brevo.com', port: 587, tls: 'starttls' },
  ses: { host: 'email-smtp.eu-central-1.amazonaws.com', port: 587, tls: 'starttls' },
};
const PRESET_NAMES: Record<string, string> = { resend: 'Resend', mailgun: 'Mailgun', brevo: 'Brevo', ses: 'Amazon SES' };
// Providers whose form is only the API key and the sender (server, port and user are fixed).
const SIMPLE = ['resend'];
const detect = (f: MailForm) => Object.keys(PRESETS).find((k) => PRESETS[k].host === f.host && (!PRESETS[k].user || PRESETS[k].user === f.user)) ?? '';

/** Settings tab: the SMTP server the panel sends e-mail with (owner only). */
export function MailSettings() {
  const { t } = useI18n();
  const { admin, isOwner } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const q = useQuery({ queryKey: ['mail-settings'], queryFn: () => api<MailState>('GET', '/api/admin/mail-settings'), enabled: isOwner });
  const [f, setF] = useState<MailForm | null>(null);
  const [provider, setProvider] = useState('');
  const [to, setTo] = useState(admin?.email ?? '');
  const [result, setResult] = useState<{ ok: boolean; error?: string } | null>(null);
  useEffect(() => {
    if (q.data && !f) { setF({ ...q.data.settings, pass: '' }); setProvider(q.data.source === 'panel' ? detect(q.data.settings) : ''); }
  }, [q.data, f]);

  const done = (r: MailState) => {
    qc.setQueryData(['mail-settings'], r);
    setF({ ...r.settings, pass: '' });
    qc.invalidateQueries({ queryKey: ['settings'] });
    qc.invalidateQueries({ queryKey: ['notify'] });
    qc.invalidateQueries({ queryKey: ['integrations'] });
  };
  const save = useMutation({ mutationFn: (body: MailForm) => api<MailState>('PUT', '/api/admin/mail-settings', body), onSuccess: done });
  const reset = useMutation({ mutationFn: () => api<MailState>('DELETE', '/api/admin/mail-settings'), onSuccess: done });
  const test = useMutation({ mutationFn: (body: MailForm & { to: string }) => api<{ ok: boolean; error?: string }>('POST', '/api/admin/mail-settings/test', body) });

  if (!isOwner) return <Alert tone="info">{t('admin.mail_owner_only')}</Alert>;
  if (!q.data || !f) return <Skeleton className="h-96" />;
  const set = <K extends keyof MailForm>(k: K) => (v: MailForm[K]) => setF((s) => s && { ...s, [k]: v });
  const st = q.data;
  const sourceBadge = st.source === 'panel' ? <Badge tone="success">{t('admin.mail_source_panel')}</Badge> : <Badge>{t('admin.not_configured')}</Badge>;
  const ready = !!f.host && !!f.from;

  const onSave = () => save.mutateAsync(f).then(() => toast(t('admin.saved')), (e) => toast((e as Error).message, 'error'));
  const onTest = () => {
    setResult(null);
    test.mutateAsync({ ...f, to }).then(setResult, (e) => setResult({ ok: false, error: (e as Error).message }));
  };
  const onReset = async () => {
    if (!(await confirm({ title: t('admin.mail_reset'), description: t('admin.mail_reset_confirm'), confirmLabel: t('admin.mail_reset'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    reset.mutateAsync().then(() => toast(t('admin.saved')), (e) => toast((e as Error).message, 'error'));
  };
  const preset = (name: string) => {
    setProvider(name);
    const p = PRESETS[name];
    if (p) setF((s) => s && { ...s, ...p, user: p.user ?? (s.user === 'resend' ? '' : s.user) });
  };
  const simple = SIMPLE.includes(provider);
  // The stored password belongs to the stored account: kept while server and user stay the same.
  const passKept = st.has_password && st.source === 'panel' && f.host === st.settings.host && f.user === st.settings.user;

  return (
    <CardGrid>
      <Card>
        <CardHeader icon={<Mail />} title={t('admin.mail_title')} description={t('admin.mail_sub')} actions={sourceBadge} />
        <CardBody className="space-y-4">
          {st.source === 'none' && <Alert tone="warning">{t('admin.mail_none_hint')}</Alert>}
          <Field label={t('admin.mail_provider')} hint={t('admin.mail_provider_hint')}>
            {(id) => (
              <Select id={id} value={provider} onChange={(e) => preset(e.target.value)}>
                <option value="">{t('admin.mail_provider_custom')}</option>
                {Object.keys(PRESETS).map((k) => <option key={k} value={k}>{PRESET_NAMES[k]}</option>)}
              </Select>
            )}
          </Field>
          {simple ? (
            <Field label={t('admin.mail_api_key')} required={!passKept} hint={passKept ? t('admin.notify_keep_secret') : t('admin.mail_api_key_hint', { provider: PRESET_NAMES[provider] })}>
              {(id) => <PasswordInput id={id} value={f.pass} onChange={set('pass')} autoComplete="new-password" placeholder={passKept ? '••••••' : 're_…'} showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
            </Field>
          ) : <>
          <div className="grid gap-4 sm:grid-cols-[1fr_7rem]">
            <Field label={t('admin.mail_host')} required>
              {(id) => <Input id={id} value={f.host} onChange={(e) => set('host')(e.target.value.trim())} placeholder="smtp.example.com" className="font-mono text-[13px]" />}
            </Field>
            <Field label={t('admin.mail_port')} required>
              {(id) => <NumberInput id={id} min={1} max={65535} integer value={f.port} onChange={(v) => set('port')(v)} className="tabular" />}
            </Field>
          </div>
          <Field label={t('admin.mail_tls')}>
            {(id) => (
              <Select id={id} value={f.tls} onChange={(e) => {
                const v = e.target.value as TLS;
                setF((s) => s && { ...s, tls: v, port: s.port === 587 || s.port === 465 || s.port === 25 ? { starttls: 587, tls: 465, none: 25 }[v] : s.port });
              }}>
                <option value="starttls">{t('admin.mail_tls_starttls')}</option>
                <option value="tls">{t('admin.mail_tls_tls')}</option>
                <option value="none">{t('admin.mail_tls_none')}</option>
              </Select>
            )}
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('admin.mail_user')}>
              {(id) => <Input id={id} value={f.user} onChange={(e) => set('user')(e.target.value.trim())} autoComplete="off" />}
            </Field>
            <Field label={t('admin.mail_pass')} hint={passKept ? t('admin.notify_keep_secret') : undefined}>
              {(id) => <PasswordInput id={id} value={f.pass} onChange={set('pass')} autoComplete="new-password" placeholder={passKept ? '••••••' : ''} showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
            </Field>
          </div>
          </>}
          <Field label={t('admin.mail_from')} required hint={t('admin.mail_from_hint')}>
            {(id) => <Input id={id} value={f.from} onChange={(e) => set('from')(e.target.value)} placeholder="IPTVOS <no-reply@example.com>" />}
          </Field>
        </CardBody>
        <CardActions>
          {st.source === 'panel' && <Button icon={<MailX />} loading={reset.isPending} onClick={onReset}>{t('admin.mail_reset')}</Button>}
          <Button variant="primary" icon={<Save />} loading={save.isPending} disabled={!ready || (simple && !f.pass && !passKept)} onClick={onSave}>{t('admin.save')}</Button>
        </CardActions>
      </Card>
      <Card>
        <CardHeader icon={<Send />} title={t('admin.mail_test_title')} description={t('admin.mail_test_sub')} />
        <CardBody className="space-y-4">
          <Field label={t('admin.mail_test_to')}>
            {(id) => <Input id={id} type="email" value={to} onChange={(e) => setTo(e.target.value.trim())} placeholder="you@example.com" />}
          </Field>
          {result && (result.ok
            ? <Alert tone="success">{t('admin.mail_test_ok', { to })}</Alert>
            : <Alert tone="danger">{t('admin.mail_test_failed')}<div className="mt-1 break-words font-mono text-xs">{result.error}</div></Alert>)}
          <div className="flex justify-end">
            <Button icon={<Send />} loading={test.isPending} disabled={!ready || !to} onClick={onTest}>{t('admin.mail_test_send')}</Button>
          </div>
          <div className="border-t border-border pt-4 text-[13px] text-muted">
            <div className="mb-1 font-medium text-text-2">{t('admin.mail_used_for')}</div>
            <ul className="list-disc space-y-0.5 pl-5">
              <li>{t('admin.mail_use_accounts')}</li>
              <li>{t('admin.mail_use_customers')}</li>
              <li>{t('admin.mail_use_tickets')}</li>
              <li>{t('admin.mail_use_notify')}</li>
            </ul>
          </div>
        </CardBody>
      </Card>
      <MailFailures />
    </CardGrid>
  );
}

interface MailFailure { id: number; at: string; recipient: string; category: string; error: string }
// what an e-mail was, in groups (mailer.Message.Category and the templates' keys)
const KIND: Record<string, string> = {
  signin: 'account', account: 'account', verify: 'account', reset: 'account', invite: 'account',
  order: 'customer', line: 'customer', reminder: 'customer', recover: 'customer', recovery: 'customer', reward: 'customer', review: 'customer',
  ticket: 'ticket', alert: 'notify', report: 'notify', credits_low: 'notify', expiry: 'notify', api_key_expiring: 'notify', test: 'test',
};

/** The e-mails that were not sent: who misses one and what the mail server said. */
function MailFailures() {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const q = useQuery({ queryKey: ['mail-failures'], queryFn: () => api<{ items: MailFailure[] }>('GET', '/api/admin/mail-failures'), refetchInterval: 60_000 });
  const clear = useMutation({
    mutationFn: () => api('DELETE', '/api/admin/mail-failures'),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['mail-failures'] }),
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  const items = q.data?.items ?? [];
  const cols: Column<MailFailure>[] = [
    { key: 'at', header: t('admin.mailfail_when'), sortValue: (x) => x.at, cell: (x) => <span className="whitespace-nowrap text-text-2">{fmtRelative(x.at, lang)}</span> },
    { key: 'to', header: t('admin.mailfail_to'), sortValue: (x) => x.recipient, cell: (x) => <span className="break-all">{x.recipient}</span> },
    { key: 'what', header: t('admin.mailfail_what'), hideBelow: 'md', cell: (x) => <span className="text-text-2">{t(`admin.mailfail_c_${KIND[x.category] ?? 'other'}`)}</span> },
    { key: 'why', header: t('admin.mailfail_why'), cell: (x) => <span className="line-clamp-3 break-words text-text-2" title={x.error}>{x.error}</span> },
  ];
  return (
    <Card className="col-span-full">
      <CardHeader icon={<MailWarning />} accent="orange" title={t('admin.mailfail_title')} description={t('admin.mailfail_sub')}
        actions={items.length > 0 && <Button size="sm" icon={<Trash2 />} loading={clear.isPending} onClick={() => clear.mutate()}>{t('admin.mailfail_clear')}</Button>} />
      {q.isError ? <CardBody><Alert tone="danger">{errorMessage(q.error)}</Alert></CardBody>
        : items.length === 0 ? <CardBody><p className="text-[13px] text-muted">{t('admin.mailfail_none')}</p></CardBody>
        : <DataTable rows={items} columns={cols} rowKey={(x) => x.id} pageSize={10} />}
    </Card>
  );
}
