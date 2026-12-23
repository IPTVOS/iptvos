import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { KeyRound, Plus, Trash2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { Provider } from '../lib/types';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Field, Input, Meter, NumberInput, Switch, useConfirm, useToast } from '../components/ui';

/** An extra account of a provider (the 2.0 account pool, #119). */
interface ProviderLogin { id: number; username: string; max_connections: number; enabled: boolean }
/** Connections in use and allowed per account (0: the provider's own line); null without an enforced limit. */
export interface PoolUse { account: number; in_use: number; max: number }
interface LoginsAnswer { accounts: ProviderLogin[]; pool: PoolUse[] | null }

/** The provider's accounts and their use (admins and owners only: the API is theirs). */
export function useProviderLogins(providerId: number, enabled = true) {
  return useQuery({
    queryKey: ['provider-logins', providerId], enabled, refetchInterval: 15_000,
    queryFn: () => api<LoginsAnswer>('GET', `/api/admin/providers/${providerId}/logins`),
  });
}

/**
 * Card on the provider page: the provider's accounts. A channel start takes one connection of an
 * account with room, and the stream servers open the source with that account's login.
 */
export function ProviderLoginsCard({ provider }: { provider: Provider }) {
  const { t } = useI18n();
  const toast = useToast();
  const confirm = useConfirm();
  const qc = useQueryClient();
  const key = ['provider-logins', provider.id];
  const q = useProviderLogins(provider.id);
  const [user, setUser] = useState('');
  const [pass, setPass] = useState('');
  const [maxConn, setMaxConn] = useState(1);
  const done = () => qc.invalidateQueries({ queryKey: key });
  const add = useMutation({
    mutationFn: () => api('POST', `/api/admin/providers/${provider.id}/logins`, { username: user.trim(), password: pass, max_connections: maxConn }),
    onSuccess: () => { setUser(''); setPass(''); setMaxConn(1); toast(t('admin.plogin_added')); done(); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const update = useMutation({
    mutationFn: (l: ProviderLogin) => api('PATCH', `/api/admin/providers/${provider.id}/logins/${l.id}`, { max_connections: l.max_connections, enabled: l.enabled }),
    onSuccess: done,
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const remove = useMutation({
    mutationFn: (l: ProviderLogin) => api('DELETE', `/api/admin/providers/${provider.id}/logins/${l.id}`),
    onSuccess: () => { toast(t('admin.plogin_removed')); done(); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const pooled = provider.enforce_limit && provider.max_connections > 0;
  const use = (acct: number) => q.data?.pool?.find((p) => p.account === acct);
  const accounts = q.data?.accounts ?? [];
  const line = use(0);

  return (
    <Card className="mb-4">
      <CardHeader icon={<KeyRound />} title={t('admin.plogin_title')} description={t('admin.plogin_sub')} />
      <CardBody className="space-y-4">
        {!pooled && <Alert tone="info">{t('admin.plogin_no_limit')}</Alert>}
        <ul className="divide-y divide-border rounded-md border border-border">
          <li className="flex flex-wrap items-center gap-3 p-3">
            <div className="min-w-0 flex-1 basis-full sm:basis-auto">
              <div className="font-medium">{t('admin.plogin_line')}</div>
              <div className="text-xs text-muted">{t('admin.plogin_line_hint')}</div>
            </div>
            <PoolMeter use={line} fallback={provider.max_connections} />
          </li>
          {accounts.map((l) => (
            <li key={l.id} className="flex flex-wrap items-center gap-3 p-3">
              <div className="min-w-0 flex-1 basis-full sm:basis-auto">
                <div className="flex min-w-0 items-center gap-2 font-medium"><code className="truncate">{l.username}</code>{!l.enabled && <Badge tone="neutral">{t('admin.plogin_off')}</Badge>}</div>
              </div>
              {l.enabled && <PoolMeter use={use(l.id)} fallback={l.max_connections} />}
              <div className="w-24">
                <NumberInput aria-label={t('admin.plogin_max')} value={l.max_connections} min={1} max={10000} integer
                  onChange={(n) => { if (n !== l.max_connections) update.mutate({ ...l, max_connections: n }); }} />
              </div>
              <Switch checked={l.enabled} label={t('admin.plogin_use')} onChange={(on) => update.mutate({ ...l, enabled: on })} />
              <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.plogin_remove')} title={t('admin.plogin_remove')}
                onClick={async () => {
                  if (await confirm({ title: t('admin.plogin_remove_title', { name: l.username }), description: t('admin.plogin_remove_desc'),
                    confirmLabel: t('admin.plogin_remove'), cancelLabel: t('admin.cancel'), danger: true })) remove.mutate(l);
                }} />
            </li>
          ))}
        </ul>
        <form className="grid gap-3 sm:grid-cols-[1fr_1fr_8rem_auto] sm:items-end" onSubmit={(e) => { e.preventDefault(); if (!add.isPending) add.mutate(); }}>
          <Field label={t('admin.plogin_username')}>{(id) => <Input id={id} value={user} onChange={(e) => setUser(e.target.value)} autoComplete="off" />}</Field>
          <Field label={t('admin.plogin_password')}>{(id) => <Input id={id} type="password" value={pass} onChange={(e) => setPass(e.target.value)} autoComplete="new-password" />}</Field>
          <Field label={t('admin.plogin_max')}>{(id) => <NumberInput id={id} value={maxConn} onChange={setMaxConn} min={1} max={10000} integer />}</Field>
          <Button type="submit" icon={<Plus />} loading={add.isPending} disabled={!user.trim() || !pass}>{t('admin.plogin_add')}</Button>
        </form>
      </CardBody>
    </Card>
  );
}

/** Connections in use / allowed; without the engine's numbers the configured limit. */
function PoolMeter({ use, fallback }: { use?: PoolUse; fallback: number }) {
  const { t } = useI18n();
  if (!use) return <span className="tabular text-xs text-muted">{t('admin.plogin_limit', { n: fallback || '∞' })}</span>;
  return (
    <Meter className="whitespace-nowrap" value={use.in_use} max={use.max} label={t('admin.plogin_in_use', { n: use.in_use, max: use.max })} />
  );
}
