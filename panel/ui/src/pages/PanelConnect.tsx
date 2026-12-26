import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link2, RefreshCw } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Field, Input, Skeleton } from '../components/ui';

type Connection = {
  id: string; revision: number; enabled: boolean; origin: string; name: string; store_id: string;
};
type Response = { connection: Connection; webhook: boolean };
type Action = 'connect' | 'enable' | 'disable' | 'check';

export function PanelConnect({ sell, canWrite }: { sell: boolean; canWrite: boolean }) {
  const { t } = useI18n();
  const query = useQueryClient();
  const url = sell ? '/api/admin/billing/sell/11pay' : '/api/admin/billing/11pay';
  const queryKey = ['pay11', sell];
  const status = useQuery({ queryKey, queryFn: () => api<Response>('GET', url), retry: false });
  const [editing, setEditing] = useState(false);
  const [busy, setBusy] = useState<Action>();
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const c = status.data?.connection;
  async function run(action: Action, form?: HTMLFormElement) {
    if (!c || !canWrite || busy) return;
    setNotice(''); setError('');
    const values = form && new FormData(form);
    const key = String(values?.get('key') ?? '').trim();
    if (action === 'connect' && !/^ipk_st[0-9a-f]{16}\.[a-zA-Z0-9_-]{43}$/.test(key)) {
      form?.reset(); setError(t('admin.pay11_key_hint')); return;
    }
    setBusy(action);
    try {
      const result = await api<Response>('POST', url, {
        action, id: c.id, revision: c.revision,
        ...(values ? { origin: String(values.get('origin')).trim(), api_key: key } : {}),
      });
      query.setQueryData(queryKey, result);
      setEditing(false);
      setNotice(action === 'check' ? t('admin.btcpay_ok', { name: result.connection.name }) : t('admin.saved'));
      void query.invalidateQueries({ queryKey: ['credit-packs'] });
      void query.invalidateQueries({ queryKey: ['billing-setup', sell] });
    } catch (e) {
      setError((e as Error).message);
      void status.refetch();
    } finally {
      form?.reset(); setBusy(undefined);
    }
  }
  return <Card>
    <CardHeader icon={<Link2 />} title="11Pay" description={t('admin.pay11_intro')}
      actions={c?.id ? <Badge tone={c.enabled ? 'success' : 'neutral'}>{t(c.enabled ? 'admin.enabled' : 'admin.pay11_off')}</Badge> : undefined} />
    <CardBody className="space-y-4">
      {status.isLoading && <Skeleton className="h-16" />}
      {status.isError && <Button type="button" onClick={() => status.refetch()}>{t('admin.retry')}</Button>}
      {error && <Alert tone="danger">{error}</Alert>}
      {notice && <Alert tone="success">{notice}</Alert>}
      {c?.id && <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-0 break-all">
          <p className="font-medium">{c.name}</p>
          <p className="text-sm text-muted">{c.origin} · {c.store_id}</p>
        </div>
        {canWrite && !editing && <div className="flex flex-wrap gap-2">
          <Button type="button" icon={<RefreshCw />} loading={busy === 'check'} disabled={!!busy} onClick={() => run('check')}>{t('admin.btcpay_test')}</Button>
          {!c.enabled && <Button type="button" disabled={!!busy} onClick={() => { setEditing(true); setNotice(''); }}>{t('admin.pay11_replace')}</Button>}
          <Button type="button" variant={c.enabled ? 'danger' : 'primary'} loading={busy === 'enable' || busy === 'disable'} disabled={!!busy}
            onClick={() => run(c.enabled ? 'disable' : 'enable')}>{t(c.enabled ? 'admin.disable' : 'admin.pay11_enable')}</Button>
        </div>}
      </div>}
      {c?.enabled && <Alert tone="info">{t(status.data?.webhook ? 'admin.pay11_hook' : 'admin.btcpay_webhook_none')}</Alert>}
      {c && !c.enabled && canWrite && (!c.id || editing) && <form className="space-y-4" autoComplete="off" onSubmit={(e) => { e.preventDefault(); void run('connect', e.currentTarget); }}>
        <div className="grid gap-4 md:grid-cols-2">
          <Field label={t('admin.pay11_url')} required>{(id) => <Input type="url" id={id} name="origin" required maxLength={255} placeholder="https://pay.example.com" defaultValue={c.origin} />}</Field>
          <Field label={t('admin.btcpay_key')} hint={t('admin.pay11_key_hint')} required>{(id) => <Input id={id} name="key" type="password" autoComplete="new-password" required maxLength={80} placeholder="ipk_…" />}</Field>
        </div>
        <div className="flex flex-wrap gap-2">
          <Button type="submit" loading={busy === 'connect'} disabled={!!busy}>{t('admin.pay11_connect')}</Button>
          {!!c.id && <Button type="button" disabled={!!busy} onClick={() => setEditing(false)}>{t('admin.cancel')}</Button>}
        </div>
      </form>}
    </CardBody>
  </Card>;
}
