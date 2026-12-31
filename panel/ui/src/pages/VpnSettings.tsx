import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Search, ShieldOff } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { countryName, flag } from '../lib/countries';
import type { SettingsValues } from '../lib/types';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Field, Input, Select, Switch, Textarea, useToast } from '../components/ui';

interface NetInfo { ip: string; asn: number; org: string; country?: string; vpn: boolean; reason: string; source: string }
interface NetStatus { asn_loaded: boolean; asn_built?: string; key_set: boolean; attribution: string }

/** Settings → Protection: block VPNs, proxies and data centres for lines. */
export function VpnSettings({ v, set, ro }: { v: SettingsValues; set: <K extends keyof SettingsValues>(k: K) => (val: SettingsValues[K]) => void; ro: boolean }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const status = useQuery({ queryKey: ['netguard'], queryFn: () => api<NetStatus>('GET', '/api/admin/netguard') });
  const [key, setKey] = useState('');
  const saveKey = useMutation({
    mutationFn: (k: string) => api('PUT', '/api/admin/netguard/key', { key: k }),
    onSuccess: () => { setKey(''); qc.invalidateQueries({ queryKey: ['netguard'] }); qc.invalidateQueries({ queryKey: ['integrations'] }); toast(t('admin.saved')); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const [ip, setIp] = useState('');
  const check = useMutation({ mutationFn: () => api<NetInfo>('GET', `/api/admin/netguard/check?ip=${encodeURIComponent(ip.trim())}`) });
  const r = check.data;
  return (
    <Card className="col-span-full">
      <CardHeader icon={<ShieldOff />} accent="red" title={t('admin.vpn_title')} description={t('admin.vpn_sub')} />
      <CardBody className="grid gap-5 lg:grid-cols-2">
        <div className="space-y-5">
          <Switch checked={v.vpn_block} onChange={set('vpn_block')} disabled={ro} label={t('admin.vpn_block')} description={t('admin.vpn_block_desc')} />
          <Field label={t('admin.vpn_detection')} hint={t(`admin.vpn_detection_${v.vpn_detection || 'builtin'}_hint`)}>
            {(id) => (
              <Select id={id} value={v.vpn_detection || 'builtin'} disabled={ro} onChange={(e) => set('vpn_detection')(e.target.value as SettingsValues['vpn_detection'])}>
                <option value="builtin">{t('admin.vpn_detection_builtin')}</option>
                <option value="proxycheck">proxycheck.io</option>
              </Select>
            )}
          </Field>
          {v.vpn_detection === 'proxycheck' && (
            <Field label={t('admin.vpn_key')} hint={status.data?.key_set ? t('admin.vpn_key_set') : t('admin.vpn_key_hint')}>
              {(id) => (
                <div className="flex gap-2">
                  <div className="flex-1"><Input id={id} type="password" value={key} onChange={(e) => setKey(e.target.value)} placeholder={status.data?.key_set ? '••••••••' : ''} autoComplete="off" disabled={ro} className="font-mono" /></div>
                  <Button disabled={ro || !key.trim()} loading={saveKey.isPending} onClick={() => saveKey.mutate(key)}>{t('admin.save')}</Button>
                  {status.data?.key_set && <Button variant="ghost" disabled={ro} onClick={() => saveKey.mutate('')}>{t('admin.remove')}</Button>}
                </div>
              )}
            </Field>
          )}
          {status.data && !status.data.asn_loaded && <Alert tone="warning">{t('admin.vpn_no_db')}</Alert>}
        </div>
        <div className="space-y-5">
          <Field label={t('admin.vpn_block_asns')} hint={t('admin.vpn_asns_hint_never')}>
            {(id) => <Textarea id={id} rows={4} value={v.vpn_block_asns} disabled={ro} onChange={(e) => set('vpn_block_asns')(e.target.value)} className="font-mono text-[13px]" placeholder={'AS9009\n60068 # Datacamp'} />}
          </Field>
          <Field label={t('admin.vpn_test')} hint={t('admin.vpn_test_hint')}>
            {(id) => (
              <div className="flex gap-2">
                <div className="flex-1"><Input id={id} value={ip} onChange={(e) => setIp(e.target.value)} placeholder="203.0.113.7" className="font-mono"
                  onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); if (ip.trim()) check.mutate(); } }} /></div>
                <Button icon={<Search />} loading={check.isPending} disabled={!ip.trim()} onClick={() => check.mutate()}>{t('admin.vpn_check')}</Button>
              </div>
            )}
          </Field>
          {check.error && <Alert tone="danger">{(check.error as Error).message}</Alert>}
          {r && (
            <div className="flex flex-wrap items-center gap-2 rounded-md border border-border bg-surface-2 px-3 py-2.5 text-[13px]">
              {r.vpn ? <Badge tone="danger" dot>{t('admin.vpn_is_vpn')}</Badge> : <Badge tone="success" dot>{t('admin.vpn_is_home')}</Badge>}
              <span className="font-medium text-text">{r.org || t('admin.vpn_unknown_net')}</span>
              {r.asn > 0 && <span className="text-muted">AS{r.asn}</span>}
              {r.country && <span className="text-text-2">{flag(r.country)} {countryName(r.country, lang)}</span>}
              {r.reason && <span className="text-muted">· {t(`admin.vpn_reason_${r.reason.startsWith('proxycheck') ? 'proxycheck' : r.reason}`)}</span>}
            </div>
          )}
          <p className="text-xs text-muted">{status.data?.attribution}</p>
        </div>
      </CardBody>
    </Card>
  );
}
