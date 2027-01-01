import { useState } from 'react';
import { Pencil, Plus, Power, RadioTower, Trash2 } from 'lucide-react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../lib/api';
import { fmtBytes } from '../lib/format';
import { useI18n } from '../lib/i18n';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Field, FormModal, Input, Menu, PasswordInput, Switch, useDeleteAction, useToast } from '../components/ui';

// Sending a channel to other platforms over RTMP (streamlink/push.go). Saved
// at once, like the channel's other parts that act on a running channel.

type State = 'off' | 'starting' | 'sending' | 'failed' | 'no_server';
interface Push { id: number; name: string; url: string; enabled: boolean; state: State; since: string | null; error: string; bytes: number; server_name: string }
interface Answer { pushes: Push[]; max: number }

const TONE: Record<State, 'neutral' | 'info' | 'success' | 'danger' | 'warning'> = { off: 'neutral', starting: 'info', sending: 'success', failed: 'danger', no_server: 'warning' };
const stateText: Record<State, string> = { off: 'admin.push_state_off', starting: 'admin.push_state_starting', sending: 'admin.push_state_sending', failed: 'admin.push_state_failed', no_server: 'admin.push_state_no_server' };

/** The card in the channel editor; direct: the stream servers do not read the channel. */
export function ChannelPushes({ streamId, direct, disabled }: { streamId: number; direct: boolean; disabled?: boolean }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const deleteWith = useDeleteAction();
  const [edit, setEdit] = useState<Push | 'new' | null>(null);
  const path = `/api/admin/engine/channels/${streamId}/pushes`;
  const key = ['engine-channel-pushes', streamId];
  const q = useQuery({ queryKey: key, retry: false, queryFn: () => api<Answer>('GET', path),
    refetchInterval: (x) => (x.state.data?.pushes.some((p) => p.enabled) ? 5_000 : false) });
  if (!q.data) return null; // loading, or the servers may not be seen
  const { pushes, max } = q.data;
  const apply = (a: Answer) => qc.setQueryData(key, a);
  const toggle = async (p: Push) => {
    try { apply(await api<Answer>('PUT', `${path}/${p.id}`, { name: p.name, url: p.url, stream_key: '', enabled: !p.enabled })); }
    catch (e) { toast((e as Error).message, 'error'); }
  };
  const line = (p: Push) => [p.server_name && t('admin.push_from', { server: p.server_name }), p.bytes > 0 && fmtBytes(p.bytes)].filter(Boolean).join(' · ');
  return (
    <Card>
      <CardHeader icon={<RadioTower />} title={t('admin.push_title')} description={t('admin.push_hint')}
        actions={<Button icon={<Plus />} disabled={disabled || direct || pushes.length >= max} onClick={() => setEdit('new')}>{t('admin.push_add')}</Button>} />
      {(direct || pushes.length > 0) && <CardBody className="space-y-4">
        {direct && <p className="text-[13px] text-muted">{t('admin.push_direct')}</p>}
        {pushes.length > 0 && <ul className="divide-y divide-border rounded-lg border border-border">
          {pushes.map((p) => (
            <li key={p.id} className="flex items-center gap-3 px-4 py-3">
              <div className="min-w-0 flex-1 space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="truncate text-[13px] font-semibold text-text">{p.name}</span>
                  <Badge tone={TONE[p.state]} dot>{t(stateText[p.state])}</Badge>
                </div>
                <p className="truncate font-mono text-xs text-muted" title={p.url}>{p.url}</p>
                {line(p) && <p className="text-xs text-muted">{line(p)}</p>}
                {p.state === 'failed' && p.error && <p className="text-xs break-words text-danger">{p.error}</p>}
                {p.state === 'no_server' && <p className="text-xs text-muted">{t('admin.push_no_server_hint')}</p>}
              </div>
              {!disabled && <Menu label={t('admin.actions')} items={[
                { label: t('admin.edit'), icon: <Pencil />, onSelect: () => setEdit(p) },
                { label: t(p.enabled ? 'admin.disable' : 'admin.push_on'), icon: <Power />, onSelect: () => toggle(p) },
                'separator',
                { label: t('admin.delete'), icon: <Trash2 />, danger: true,
                  onSelect: () => deleteWith({ title: t('admin.push_delete', { name: p.name }), action: async () => { apply(await api<Answer>('DELETE', `${path}/${p.id}`)); } }) },
              ]} />}
            </li>
          ))}
        </ul>}
        {pushes.length > 0 && <Alert tone="warning">{t('admin.push_warn')}</Alert>}
      </CardBody>}
      {edit && <PushModal push={edit === 'new' ? undefined : edit} path={path} onClose={() => setEdit(null)} onSaved={apply} />}
    </Card>
  );
}

function PushModal({ push, path, onClose, onSaved }: { push?: Push; path: string; onClose: () => void; onSaved: (a: Answer) => void }) {
  const { t } = useI18n();
  const [name, setName] = useState(push?.name ?? '');
  const [url, setUrl] = useState(push?.url ?? '');
  const [streamKey, setStreamKey] = useState('');
  const [enabled, setEnabled] = useState(push?.enabled ?? true);
  const keeps = !!push && url.trim().replace(/\/+$/, '') === push.url;
  const ready = !!name.trim() && /^rtmps?:\/\/[^/\s]+\/\S/.test(url.trim()) && (keeps || !!streamKey.trim());
  return (
    <FormModal onClose={onClose} width={520} title={t(push ? 'admin.push_edit' : 'admin.push_add')} description={t('admin.push_warn')} submitDisabled={!ready}
      onSubmit={async () => {
        onSaved(await api<Answer>(push ? 'PUT' : 'POST', push ? `${path}/${push.id}` : path, { name: name.trim(), url: url.trim(), stream_key: streamKey.trim(), enabled }));
        onClose();
      }}>
      <Field label={t('admin.name')}>{(id) => <Input id={id} value={name} maxLength={100} placeholder="YouTube" onChange={(e) => setName(e.target.value)} />}</Field>
      <Field label={t('admin.push_url')} hint={t('admin.push_url_hint')}>
        {(id) => <Input id={id} value={url} maxLength={500} spellCheck={false} placeholder="rtmps://" className="font-mono text-[13px]" onChange={(e) => setUrl(e.target.value)} />}
      </Field>
      <Field label={t('admin.push_key')} hint={t(push ? 'admin.push_key_keep' : 'admin.push_key_hint')}>
        {(id) => <PasswordInput id={id} value={streamKey} onChange={setStreamKey} autoComplete="new-password" showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
      </Field>
      <Switch checked={enabled} onChange={setEnabled} label={t('admin.f_enabled')} />
    </FormModal>
  );
}
