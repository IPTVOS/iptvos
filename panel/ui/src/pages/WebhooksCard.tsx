import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { KeyRound, Pencil, Plus, Send, Trash2, Webhook } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import { Alert, Badge, Button, Card, CardHeader, CheckList, CopyField, FormModal, Modal, EmptyState, Field, Input, Menu, Switch, useConfirm, useDeleteAction, useToast } from '../components/ui';

interface Hook { id: number; url: string; events: string[]; enabled: boolean; description: string; last_status: number; last_error: string; last_at: string | null; offered?: string[] }
interface Delivery { id: number; event: string; status: number; error: string; attempt: number; duration_ms: number; created_at: string }

const useHooks = () => useQuery({ queryKey: ['webhooks'], queryFn: () => api<{ webhooks: Hook[]; events: string[] }>('GET', '/api/admin/webhooks') });

/** Account › Webhooks: event URLs of the public API (signed POSTs). */
export function WebhooksCard() {
  const { t, lang } = useI18n();
  const hooks = useHooks();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const deleteWith = useDeleteAction();
  const [edit, setEdit] = useState<Hook | 'new' | null>(null);
  const [secret, setSecret] = useState<string | null>(null);
  const [log, setLog] = useState<Hook | null>(null);
  const reload = () => qc.invalidateQueries({ queryKey: ['webhooks'] });
  const test = async (h: Hook) => {
    const d = await api<Delivery>('POST', `/api/admin/webhooks/${h.id}/test`);
    toast(d.status >= 200 && d.status < 300 ? t('admin.hook_test_ok', { status: d.status }) : t('admin.hook_test_failed', { error: d.error || String(d.status) }), d.status >= 200 && d.status < 300 ? 'success' : 'error');
    reload();
  };
  const rotate = async (h: Hook) => {
    if (!(await confirm({ title: t('admin.hook_rotate_title'), description: t('admin.hook_rotate_desc'), confirmLabel: t('admin.hook_rotate'), cancelLabel: t('admin.cancel') }))) return;
    const r = await api<{ secret: string }>('POST', `/api/admin/webhooks/${h.id}/secret`);
    setSecret(r.secret);
  };
  const remove = (h: Hook) => deleteWith({ title: t('admin.hook_delete', { url: h.url }), action: async () => { await api('DELETE', `/api/admin/webhooks/${h.id}`); reload(); } });
  const list = hooks.data?.webhooks ?? [];
  return (
    <Card>
      <CardHeader icon={<Webhook />} accent="violet" title={t('admin.hooks_title')} description={t('admin.hooks_sub')}
        actions={<Button size="sm" icon={<Plus />} onClick={() => setEdit('new')}>{t('admin.hook_add')}</Button>} />
      {list.length === 0 ? <EmptyState icon={<Webhook />} title={t('admin.hooks_empty')} description={t('admin.hooks_empty_desc')} /> : (
        <ul className="divide-y divide-border">
          {list.map((h) => (
            <li key={h.id} className="flex flex-wrap items-center gap-3 px-5 py-3">
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <code className="truncate text-[13px] text-text">{h.url}</code>
                  {!h.enabled && <Badge>{t('admin.disabled_flag')}</Badge>}
                </div>
                <div className="truncate text-xs text-muted">
                  {h.events.length ? h.events.join(', ') : t('admin.hook_all_events')}
                  {h.last_at && <> · <span className={h.last_status >= 200 && h.last_status < 300 ? 'text-success' : 'text-danger'}>{h.last_status || h.last_error}</span> {fmtRelative(h.last_at, lang)}</>}
                </div>
              </div>
              <Button size="sm" variant="ghost" icon={<Send />} onClick={() => test(h)}>{t('admin.hook_test')}</Button>
              <Menu label={t('admin.actions')} items={[
                { label: t('admin.edit'), icon: <Pencil />, onSelect: () => setEdit(h) },
                { label: t('admin.hook_log'), icon: <Webhook />, onSelect: () => setLog(h) },
                { label: t('admin.hook_rotate'), icon: <KeyRound />, onSelect: () => rotate(h) },
                'separator',
                { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => remove(h) },
              ]} />
            </li>
          ))}
        </ul>
      )}
      {edit && <HookDrawer hook={edit === 'new' ? undefined : edit} events={(edit !== 'new' && edit.offered) || (hooks.data?.events ?? [])} onClose={() => setEdit(null)} onSecret={setSecret} />}
      {secret && (
        <Modal open onClose={() => setSecret(null)} width={520} title={t('admin.hook_secret_title')} description={t('admin.hook_secret_desc')}
          footer={<Button variant="primary" onClick={() => setSecret(null)}>{t('admin.done')}</Button>}>
          <CopyField label={t('admin.hook_secret')} value={secret} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />
          <Alert tone="info">{t('admin.hook_verify')}</Alert>
        </Modal>
      )}
      {log && <DeliveriesDrawer hook={log} onClose={() => setLog(null)} />}
    </Card>
  );
}

function HookDrawer({ hook, events, onClose, onSecret }: { hook?: Hook; events: string[]; onClose: () => void; onSecret: (s: string) => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const [url, setUrl] = useState(hook?.url ?? 'https://');
  const [desc, setDesc] = useState(hook?.description ?? '');
  const [enabled, setEnabled] = useState(hook?.enabled ?? true);
  const [sel, setSel] = useState<number[]>((hook?.events ?? []).map((e) => events.indexOf(e)).filter((i) => i >= 0));
  const save = useMutation({
    mutationFn: () => {
      const body = { url: url.trim(), description: desc, enabled, events: sel.map((i) => events[i]) };
      return hook ? api<{ secret?: string }>('PUT', `/api/admin/webhooks/${hook.id}`, body) : api<{ secret?: string }>('POST', '/api/admin/webhooks', body);
    },
  });
  const submit = async () => {
    const r = await save.mutateAsync();
    qc.invalidateQueries({ queryKey: ['webhooks'] });
    if (r.secret) onSecret(r.secret); // shown once, after this dialog closes
  };
  return (
    <FormModal onClose={onClose} onSubmit={submit} saving={save.isPending} width={520} title={hook ? t('admin.edit') : t('admin.hook_add')} description={t('admin.hooks_sub')} success={false}>
      <Field label="URL" required hint={t('admin.hook_url_hint')}>{(id) => <Input id={id} type="url" value={url} onChange={(e) => setUrl(e.target.value)} className="font-mono text-[13px]" />}</Field>
      <Field label={t('admin.f_notes')}>{(id) => <Input id={id} value={desc} maxLength={200} onChange={(e) => setDesc(e.target.value)} placeholder="WHMCS" />}</Field>
      <Field label={t('admin.hook_events')} hint={t('admin.hook_events_hint')}>
        {() => <CheckList value={sel} onChange={setSel} maxHeight={260} options={events.map((e, i) => ({ id: i, label: e, hint: t(`admin.hook_ev_${e.replace('.', '_')}`) }))} />}
      </Field>
      <Switch checked={enabled} onChange={setEnabled} label={t('admin.f_enabled')} />
    </FormModal>
  );
}

function DeliveriesDrawer({ hook, onClose }: { hook: Hook; onClose: () => void }) {
  const { t, lang } = useI18n();
  const list = useQuery({ queryKey: ['webhook-log', hook.id], queryFn: () => api<Delivery[]>('GET', `/api/admin/webhooks/${hook.id}/deliveries`) });
  return (
    <Modal open onClose={onClose} width={560} title={t('admin.hook_log')} description={hook.url}
      footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
      {(list.data ?? []).length === 0 ? <EmptyState title={t('admin.hook_log_empty')} /> : (
        <ul className="divide-y divide-border rounded-md border border-border text-[13px]">
          {list.data!.map((d) => (
            <li key={d.id} className="flex items-center gap-3 px-3 py-2">
              <Badge tone={d.status >= 200 && d.status < 300 ? 'success' : 'danger'}>{d.status || '–'}</Badge>
              <span className="font-mono text-text">{d.event}</span>
              <span className="min-w-0 flex-1 truncate text-xs text-danger">{d.error}</span>
              <span className="text-xs text-muted">#{d.attempt} · {d.duration_ms} ms · {fmtRelative(d.created_at, lang)}</span>
            </li>
          ))}
        </ul>
      )}
    </Modal>
  );
}
