import { useState } from 'react';
import { Bell, ListChecks, Mail, Pencil, Plus, Send, Trash2, Webhook } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtRelative } from '../lib/format';
import { useDeleteNotify, useNotifyChannels, useSaveNotify, useSaveStreamDigest, useStreamDigest, useTestNotify, type NotifyChannel, type NotifyKind } from '../lib/queries';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Checkbox, Modal, EmptyState, Field, Input, Segmented, Skeleton, Switch, useDeleteAction, useToast } from '../components/ui';

const kindIcon: Record<NotifyKind, typeof Bell> = { telegram: Send, email: Mail, webhook: Webhook };

/** Settings tab: where the panel sends problems and events. */
export function NotifySettings() {
  const { t, lang } = useI18n();
  const { admin } = useAuth();
  const list = useNotifyChannels(admin?.role === 'owner' || admin?.role === 'admin');
  const del = useDeleteNotify();
  const test = useTestNotify();
  const toast = useToast();
  const deleteWith = useDeleteAction();
  const [editing, setEditing] = useState<NotifyChannel | 'new' | null>(null);
  const canEdit = admin?.role === 'owner' || admin?.role === 'admin';

  if (!canEdit) return <Alert tone="info">{t('error.forbidden')}</Alert>;
  if (list.isLoading || !list.data) return <Skeleton className="h-64" />;

  const runTest = (c: NotifyChannel) => test.mutateAsync(c.id).then(
    (r) => (r.ok ? toast(t('admin.notify_test_ok')) : toast(r.error ?? 'error', 'error')),
    (e) => toast((e as Error).message, 'error'));
  const remove = (c: NotifyChannel) => deleteWith({ title: t('admin.notify_delete_title', { name: c.name }), description: t('admin.notify_delete_desc'), action: () => del.mutateAsync(c.id) });

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader icon={<Bell />} title={t('admin.settings_tab_notify')}
          description={t('admin.notify_sub')}
          actions={<Button size="sm" variant="primary" icon={<Plus />} onClick={() => setEditing('new')}>{t('admin.notify_add')}</Button>} />
        <CardBody className="p-0">
          {list.data.channels.length === 0 ? (
            <EmptyState icon={<Bell />} title={t('admin.notify_empty')} action={<Button icon={<Plus />} onClick={() => setEditing('new')}>{t('admin.notify_add')}</Button>} />
          ) : (
            <ul className="divide-y divide-border">
              {list.data.channels.map((c) => {
                const Icon = kindIcon[c.kind];
                const target = c.kind === 'telegram' ? c.chat_id : c.kind === 'email' ? c.to : c.url;
                return (
                  <li key={c.id} className="flex flex-wrap items-center gap-3 px-5 py-3.5">
                    <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-surface-2 text-muted"><Icon className="size-4" /></span>
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-medium text-text">{c.name}</span>
                        <Badge>{t(`admin.notify_kind_${c.kind}`)}</Badge>
                        {!c.enabled && <Badge tone="warning">{t('admin.disabled_flag')}</Badge>}
                      </div>
                      <div className="truncate text-xs text-muted">
                        {target} · {t('admin.notify_n_events', { n: c.events.length })} · {c.last_sent_at ? t('admin.notify_last_sent', { time: fmtRelative(c.last_sent_at, lang) }) : t('admin.notify_never_sent')}
                      </div>
                      {c.config_lost && <div className="mt-1 text-xs text-danger">{t('admin.notify_config_lost')}</div>}
                      {!c.config_lost && c.last_error && <div className="mt-1 truncate text-xs text-danger" title={c.last_error}>{c.last_error}</div>}
                    </div>
                    <Button size="sm" icon={<Send />} loading={test.isPending && test.variables === c.id} onClick={() => runTest(c)}>{t('admin.notify_test')}</Button>
                    <Button size="icon-sm" variant="ghost" icon={<Pencil />} onClick={() => setEditing(c)} aria-label={t('admin.edit')} />
                    <Button size="icon-sm" variant="ghost" icon={<Trash2 />} onClick={() => remove(c)} aria-label={t('admin.delete')} />
                  </li>
                );
              })}
            </ul>
          )}
        </CardBody>
      </Card>
      <StreamDigestCard />
      {editing && <ChannelDrawer channel={editing === 'new' ? null : editing} types={list.data.types} emailReady={list.data.email_ready} onClose={() => setEditing(null)} />}
    </div>
  );
}

function ChannelDrawer({ channel, types, emailReady, onClose }: { channel: NotifyChannel | null; types: string[]; emailReady: boolean; onClose: () => void }) {
  const { t } = useI18n();
  const save = useSaveNotify();
  const toast = useToast();
  const edit = !!channel;
  const [kind, setKind] = useState<NotifyKind>(channel?.kind ?? 'telegram');
  const [name, setName] = useState(channel?.name ?? '');
  const [events, setEvents] = useState<string[]>(channel?.events ?? ['health', 'stream']);
  const [enabled, setEnabled] = useState(channel?.enabled ?? true);
  const [botToken, setBotToken] = useState('');
  const [chatId, setChatId] = useState(channel?.chat_id ?? '');
  const [to, setTo] = useState(channel?.to ?? '');
  const [url, setUrl] = useState('');
  const [secret, setSecret] = useState('');
  const [error, setError] = useState<string | null>(null);

  const submit = async () => {
    setError(null);
    const body: Record<string, unknown> = { name: name.trim() || t(`admin.notify_kind_${kind}`), events, enabled };
    if (!edit) body.kind = kind;
    if (kind === 'telegram') Object.assign(body, { bot_token: botToken, chat_id: chatId });
    if (kind === 'email') body.to = to;
    if (kind === 'webhook') {
      if (url) body.url = url;
      if (secret || !edit) body.secret = secret;
    }
    try {
      await save.mutateAsync({ id: channel?.id, body });
      toast(t('admin.saved'));
      onClose();
    } catch (e) { setError((e as Error).message); }
  };
  const toggle = (ev: string, on: boolean) => setEvents((l) => (on ? [...l, ev] : l.filter((x) => x !== ev)));

  return (
    <Modal open onClose={onClose} onSubmit={submit} width={560}
      title={edit ? t('admin.notify_edit') : t('admin.notify_new')} description={edit ? channel!.name : t('admin.notify_sub')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" loading={save.isPending}>{edit ? t('admin.save') : t('admin.create')}</Button></>}>
      {error && <Alert tone="danger">{error}</Alert>}
      {!edit && (
        <Field label={t('admin.notify_kind')}>
          {() => <Segmented value={kind} onChange={(v) => setKind(v as NotifyKind)}
            options={(['telegram', 'email', 'webhook'] as const).map((k) => ({ value: k, label: t(`admin.notify_kind_${k}`) }))} />}
        </Field>
      )}
      <Field label={t('admin.name')}>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} placeholder={t(`admin.notify_kind_${kind}`)} />}</Field>
      {kind === 'telegram' && <>
        <Field label={t('admin.notify_bot_token')} required={!edit} hint={channel?.has_token ? t('admin.notify_keep_secret') : t('admin.notify_bot_token_hint')}>
          {(id) => <Input id={id} value={botToken} onChange={(e) => setBotToken(e.target.value.trim())} autoComplete="off" className="font-mono text-[13px]"
            placeholder={channel?.has_token ? '••••••••' : '123456789:AA…'} />}
        </Field>
        <Field label={t('admin.notify_chat_id')} required hint={t('admin.notify_chat_id_hint')}>
          {(id) => <Input id={id} value={chatId} onChange={(e) => setChatId(e.target.value.trim())} className="font-mono text-[13px]" placeholder="-1001234567890" />}
        </Field>
      </>}
      {kind === 'email' && <>
        {!emailReady && <Alert tone="warning">{t('admin.notify_no_smtp')}</Alert>}
        <Field label={t('admin.notify_to')} required hint={t('admin.notify_to_hint')}>
          {(id) => <Input id={id} value={to} onChange={(e) => setTo(e.target.value)} placeholder="ops@example.com" />}
        </Field>
      </>}
      {kind === 'webhook' && <>
        <Field label={t('admin.notify_url')} required={!edit} hint={edit ? `${channel!.url} · ${t('admin.notify_keep_secret')}` : t('admin.notify_url_hint')}>
          {(id) => <Input id={id} type="url" value={url} onChange={(e) => setUrl(e.target.value.trim())} className="font-mono text-[13px]" placeholder="https://example.com/hooks/iptvos" />}
        </Field>
        <Field label={t('admin.notify_secret')} hint={channel?.has_secret ? t('admin.notify_keep_secret') : t('admin.notify_secret_hint')}>
          {(id) => <Input id={id} value={secret} onChange={(e) => setSecret(e.target.value)} autoComplete="off" className="font-mono text-[13px]" placeholder={channel?.has_secret ? '••••••••' : ''} />}
        </Field>
      </>}
      <Field label={t('admin.notify_events')}>
        {() => (
          <div className="space-y-2.5">
            {types.map((ev) => (
              <Checkbox key={ev} checked={events.includes(ev)} onChange={(on) => toggle(ev, on)}
                label={t(`admin.notify_ev_${ev}`)} description={t(`admin.notify_ev_${ev}_desc`)} />
            ))}
          </div>
        )}
      </Field>
      {edit && <Switch checked={enabled} onChange={setEnabled} label={t('admin.enabled')} />}
    </Modal>
  );
}

/** Channel problems as one report every few minutes instead of one message per channel. */
function StreamDigestCard() {
  const { t } = useI18n();
  const q = useStreamDigest();
  const save = useSaveStreamDigest();
  const toast = useToast();
  const [threshold, setThreshold] = useState<string | null>(null);
  if (!q.data) return <Skeleton className="h-40" />;
  const d = q.data.digest;
  const put = (next: Partial<typeof d>) =>
    save.mutateAsync({ ...d, ...next }).then(() => toast(t('admin.saved')), (e) => toast((e as Error).message, 'error'));
  const th = threshold ?? String(d.threshold);
  return (
    <Card>
      <CardHeader icon={<ListChecks />} title={t('admin.digest_title')} description={t('admin.digest_desc')} />
      <CardBody className="space-y-4">
        <Alert tone="info">{t('admin.digest_email_hint')}</Alert>
        <Field label={t('admin.digest_interval')}>
          {() => <Segmented value={String(d.interval)} onChange={(v) => put({ interval: Number(v) })}
            options={q.data.intervals.map((n) => ({ value: String(n), label: n === 0 ? t('admin.digest_off') : t('admin.digest_every', { n }) }))} />}
        </Field>
        {d.interval === 0 && <Alert tone="warning">{t('admin.digest_off_hint')}</Alert>}
        {d.interval > 0 && (
          <Field label={t('admin.digest_threshold')} hint={t('admin.digest_threshold_hint', { n: th })}>
            {(id) => <div className="flex items-center gap-2">
              <Input id={id} type="number" min={1} max={1000} className="w-28" value={th} onChange={(e) => setThreshold(e.target.value)} />
              <Button size="sm" disabled={th === String(d.threshold) || !(Number(th) >= 1 && Number(th) <= 1000)} loading={save.isPending}
                onClick={() => put({ threshold: Number(th) }).then(() => setThreshold(null))}>{t('admin.save')}</Button>
            </div>}
          </Field>
        )}
      </CardBody>
    </Card>
  );
}
