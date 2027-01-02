import { useEffect, useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { BellOff, HardDrive, Server, Tv } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { Alert, Card, CardBody, CardGrid, CardHeader, Field, FormBar, Input, MultiSelect, NumberInput, Switch, useToast } from '../components/ui';

// Streams › Events › Alert thresholds (internal/events/rules.go): when
// something that lasts becomes an alert, and which notification channels get
// it. Off until it is switched on here, but for the networks that do not
// arrive: the panel told of these before there was a threshold.

interface Rule { on: boolean; value: number; minutes: number; channels: number[] | null }
type RuleKey = 'channel_down' | 'provider_down' | 'server_cpu' | 'server_memory' | 'server_disk' | 'server_traffic' | 'provider_conns' | 'cert_expiry' | 'reach';
type Rules = Record<RuleKey, Rule> & { quiet_from: string; quiet_to: string; quiet_critical: boolean; resolved: boolean; again_minutes: number };
interface Channel { id: number; name: string; kind: string; enabled: boolean; events: string[] | null }
interface Data { rules: Rules; defaults: Rules; channels: Channel[]; timezone: string }

/** What each rule counts, and the notification kind its alerts belong to. */
const RULES: Record<RuleKey, { unit?: 'min' | 'n' | 'pct' | 'days'; min: number; max: number; lasts: boolean; type: 'stream' | 'health' }> = {
  channel_down: { unit: 'min', min: 1, max: 1440, lasts: false, type: 'stream' },
  provider_down: { unit: 'n', min: 2, max: 100000, lasts: true, type: 'stream' },
  server_cpu: { unit: 'pct', min: 50, max: 100, lasts: true, type: 'health' },
  server_memory: { unit: 'pct', min: 50, max: 100, lasts: true, type: 'health' },
  server_disk: { unit: 'pct', min: 50, max: 100, lasts: true, type: 'health' },
  server_traffic: { unit: 'pct', min: 50, max: 100, lasts: true, type: 'health' },
  provider_conns: { unit: 'pct', min: 50, max: 100, lasts: true, type: 'health' },
  cert_expiry: { unit: 'days', min: 1, max: 90, lasts: false, type: 'health' },
  reach: { min: 0, max: 0, lasts: false, type: 'health' }, // its limits: Settings › Streaming › Reach watch
};

export function AlertRules() {
  const { t } = useI18n();
  const { can } = useAuth();
  const ro = !can('settings', 'write');
  const qc = useQueryClient();
  const toast = useToast();
  const q = useQuery({ queryKey: ['alert-rules'], queryFn: () => api<Data>('GET', '/api/admin/alert-rules') });
  const [f, setF] = useState<Rules | null>(null);
  useEffect(() => { if (q.data) setF(q.data.rules); }, [q.data]);
  const save = useMutation({
    mutationFn: () => api('PUT', '/api/admin/alert-rules', f),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['alert-rules'] }); toast(t('admin.saved')); },
  });
  if (q.isLoadingError) return <Alert tone="danger">{(q.error as Error).message}</Alert>;
  if (!q.data || !f) return null;
  const saved = q.data.rules;
  const dirty = JSON.stringify(f) !== JSON.stringify(saved);
  const quiet = f.quiet_from !== '' || f.quiet_to !== '';
  const anyOn = (Object.keys(RULES) as RuleKey[]).some((k) => f[k].on);
  const takers = (type: string) => q.data.channels.filter((c) => c.enabled && (c.events ?? []).includes(type));

  const rule = (k: RuleKey): ReactNode => {
    const r = f[k], spec = RULES[k];
    const put = (patch: Partial<Rule>) => setF((x) => (x ? { ...x, [k]: { ...x[k], ...patch } } : x));
    const options = takers(spec.type).map((c) => ({ id: c.id, label: c.name }));
    return (
      <div key={k} className="space-y-3">
        <Switch checked={r.on} onChange={(v) => put({ on: v })} disabled={ro} label={t(`admin.at_${k}`)} description={t(`admin.at_${k}_hint`)} />
        {r.on && (
          <div className="grid gap-4 sm:grid-cols-2">
            {spec.unit && <Field label={t(`admin.at_unit_${spec.unit}`)}>{(id) => <NumberInput id={id} integer min={spec.min} max={spec.max} value={r.value} disabled={ro} onChange={(v) => put({ value: v })} />}</Field>}
            {spec.lasts && <Field label={t('admin.at_lasts')}>{(id) => <NumberInput id={id} integer min={1} max={1440} value={r.minutes} disabled={ro} onChange={(v) => put({ minutes: v })} />}</Field>}
            <Field className="sm:col-span-2" label={t('admin.at_to')} hint={options.length === 0 ? t(`admin.at_to_none_${spec.type}`) : t('admin.at_to_hint')}>
              {() => <MultiSelect options={options} value={(r.channels ?? []).filter((id) => options.some((o) => o.id === id))} disabled={ro || options.length === 0}
                onChange={(ids) => put({ channels: ids })} placeholder={t('admin.at_to_all')} />}
            </Field>
          </div>
        )}
      </div>
    );
  };

  return (
    <form className="space-y-5" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
      {save.error && <Alert tone="danger">{(save.error as Error).message}</Alert>}
      {!anyOn && <Alert tone="info" title={t('admin.at_off_title')}>{t('admin.at_off')}</Alert>}
      {anyOn && q.data.channels.filter((c) => c.enabled).length === 0 && (
        <Alert tone="warning" action={<Link to="/settings#notify" className="font-medium text-primary hover:underline">{t('admin.oi_add_channel')}</Link>}>{t('admin.at_no_channel')}</Alert>
      )}
      <CardGrid>
        <Card>
          <CardHeader icon={<Tv />} title={t('admin.at_card_channels')} description={t('admin.at_card_channels_sub')} />
          <CardBody className="space-y-5">{rule('channel_down')}{rule('provider_down')}{rule('provider_conns')}</CardBody>
        </Card>
        <Card>
          <CardHeader icon={<HardDrive />} title={t('admin.at_card_servers')} description={t('admin.at_card_servers_sub')} />
          <CardBody className="space-y-5">{rule('server_cpu')}{rule('server_memory')}{rule('server_disk')}{rule('server_traffic')}{rule('reach')}</CardBody>
        </Card>
        <Card>
          <CardHeader icon={<Server />} title={t('admin.at_card_certs')} description={t('admin.at_card_certs_sub')} />
          <CardBody className="space-y-5">{rule('cert_expiry')}</CardBody>
        </Card>
        <Card>
          <CardHeader icon={<BellOff />} title={t('admin.at_card_sending')} description={t('admin.at_card_sending_sub')} />
          <CardBody className="space-y-5">
            <Switch checked={quiet} disabled={ro} label={t('admin.at_quiet')} description={t('admin.at_quiet_hint', { tz: q.data.timezone || 'UTC' })}
              onChange={(v) => setF((x) => (x ? { ...x, quiet_from: v ? '23:00' : '', quiet_to: v ? '07:00' : '' } : x))} />
            {quiet && (
              <>
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label={t('admin.at_quiet_from')}>{(id) => <Input id={id} type="time" value={f.quiet_from} disabled={ro} className="w-32! tabular" onChange={(e) => e.target.value && setF((x) => (x ? { ...x, quiet_from: e.target.value } : x))} />}</Field>
                  <Field label={t('admin.at_quiet_to')}>{(id) => <Input id={id} type="time" value={f.quiet_to} disabled={ro} className="w-32! tabular" onChange={(e) => e.target.value && setF((x) => (x ? { ...x, quiet_to: e.target.value } : x))} />}</Field>
                </div>
                <Switch checked={f.quiet_critical} disabled={ro} label={t('admin.at_quiet_critical')} description={t('admin.at_quiet_critical_hint')}
                  onChange={(v) => setF((x) => (x ? { ...x, quiet_critical: v } : x))} />
              </>
            )}
            <Switch checked={f.resolved} disabled={ro} label={t('admin.at_resolved')} description={t('admin.at_resolved_hint')} onChange={(v) => setF((x) => (x ? { ...x, resolved: v } : x))} />
            <div className="grid gap-4 sm:grid-cols-2">
              <Field className="sm:col-span-2" label={t('admin.at_again')} hint={t('admin.at_again_hint')}>{(id) => <div className="sm:w-1/2 sm:pr-2"><NumberInput id={id} integer min={5} max={10080} value={f.again_minutes} disabled={ro} onChange={(v) => setF((x) => (x ? { ...x, again_minutes: v } : x))} /></div>}</Field>
            </div>
          </CardBody>
        </Card>
      </CardGrid>
      {!ro && <FormBar autoHide dirty={dirty} onDiscard={() => setF(saved)} saving={save.isPending} disabled={!dirty} saveLabel={t('admin.save')} />}
    </form>
  );
}
