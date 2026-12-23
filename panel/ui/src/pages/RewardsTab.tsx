import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Gift, Sparkles } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtMoney } from '../lib/money';
import { Alert, Card, CardBody, CardGrid, CardHeader, Field, FormBar, Input, NumberInput, Switch, useToast } from '../components/ui';

// Shop → Rewards: invite a friend (both rewarded on the friend's first paid
// order), a share of every paid order (loyalty), how much of an order the
// balance may pay.

interface Config { enabled: boolean; referrer_cents: number; referred_cents: number; loyalty_percent: number; min_order_cents: number; max_per_customer: number; max_spend_percent: number; share_percent: number; share_months: number; expire_days: number }

function Money({ id, cents, onChange }: { id?: string; cents: number; onChange: (c: number) => void }) {
  const [raw, setRaw] = useState<string | null>(null);
  return <Input id={id} inputMode="decimal" value={raw ?? (cents / 100).toFixed(2)} onChange={(e) => setRaw(e.target.value)}
    onBlur={() => { if (raw !== null) { const v = Math.round(parseFloat(raw.replace(',', '.')) * 100); if (!Number.isNaN(v) && v >= 0) onChange(v); setRaw(null); } }} className="w-32 tabular" />;
}

export function RewardsTab({ currency }: { currency: string }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const q = useQuery({ queryKey: ['rewards-config'], queryFn: () => api<{ config: Config }>('GET', '/api/admin/billing/rewards') });
  const [f, setF] = useState<Config>({ enabled: false, referrer_cents: 500, referred_cents: 500, loyalty_percent: 0, min_order_cents: 0, max_per_customer: 0, max_spend_percent: 100, share_percent: 0, share_months: 12, expire_days: 0 });
  const [saved, setSaved] = useState<Config>(f);
  useEffect(() => {
    if (!q.data) return;
    const v = { ...f, ...q.data.config, max_spend_percent: q.data.config.max_spend_percent || 100 };
    setF(v); setSaved(v);
  }, [q.data]); // eslint-disable-line react-hooks/exhaustive-deps
  const save = useMutation({ mutationFn: () => api('PUT', '/api/admin/billing/rewards', f), onSuccess: () => { qc.invalidateQueries({ queryKey: ['rewards-config'] }); toast(t('admin.saved')); } });
  if (!q.data) return null;
  const changes = (Object.keys(f) as (keyof Config)[]).filter((k) => f[k] !== saved[k]).length;
  const set = <K extends keyof Config>(k: K) => (v: Config[K]) => setF((x) => ({ ...x, [k]: v }));
  const money = (c: number) => fmtMoney(c, currency, lang);
  return (
    <form className="space-y-5" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
      {save.error && <Alert tone="danger">{(save.error as Error).message}</Alert>}
      <CardGrid>
        <Card>
          <CardHeader icon={<Gift />} title={t('admin.rw_title')} description={t('admin.rw_sub')} />
          <CardBody className="space-y-4">
            <Switch checked={f.enabled} onChange={set('enabled')} disabled={!canWrite} label={t('admin.rw_enabled')} description={t('admin.rw_enabled_hint')} />
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t('admin.rw_referrer')} hint={t('admin.rw_referrer_hint')}>{(id) => <Money id={id} cents={f.referrer_cents} onChange={set('referrer_cents')} />}</Field>
              <Field label={t('admin.rw_referred')} hint={t('admin.rw_referred_hint')}>{(id) => <Money id={id} cents={f.referred_cents} onChange={set('referred_cents')} />}</Field>
              <Field label={t('admin.rw_min_order')} hint={t('admin.rw_min_order_hint')}>{(id) => <Money id={id} cents={f.min_order_cents} onChange={set('min_order_cents')} />}</Field>
              <Field label={t('admin.rw_cap')} hint={t('admin.rw_cap_hint')}>{(id) => <Money id={id} cents={f.max_per_customer} onChange={set('max_per_customer')} />}</Field>
            </div>
          </CardBody>
        </Card>
        <Card>
          <CardHeader icon={<Sparkles />} title={t('admin.rw_loyalty_title')} description={t('admin.rw_loyalty_sub')} />
          <CardBody className="space-y-4">
            <Field label={t('admin.rw_loyalty')} hint={t('admin.rw_loyalty_hint')}>{(id) => <NumberInput id={id} min={0} max={50} value={f.loyalty_percent} onChange={(v) => set('loyalty_percent')(v)} className="w-28" trailing={<span className="text-sm text-text-2">%</span>} />}</Field>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t('admin.rw_share')} hint={t('admin.rw_share_hint')}>{(id) => <NumberInput id={id} min={0} max={50} value={f.share_percent} onChange={(v) => set('share_percent')(v)} className="w-28" trailing={<span className="text-sm text-text-2">%</span>} />}</Field>
              <Field label={t('admin.rw_share_months')} hint={t('admin.rw_share_months_hint')}>{(id) => <NumberInput id={id} min={0} max={120} value={f.share_months} onChange={(v) => set('share_months')(v)} className="w-28" />}</Field>
            </div>
            <Field label={t('admin.rw_expire')} hint={t('admin.rw_expire_hint')}>{(id) => <NumberInput id={id} min={0} max={3650} value={f.expire_days} onChange={(v) => set('expire_days')(v)} className="w-28" />}</Field>
            <Field label={t('admin.rw_spend')} hint={t('admin.rw_spend_hint')}>{(id) => <NumberInput id={id} min={1} max={100} value={f.max_spend_percent} onChange={(v) => set('max_spend_percent')(v)} className="w-28" trailing={<span className="text-sm text-text-2">%</span>} />}</Field>
            <div className="rounded-md bg-surface-2 p-3 text-sm text-text-2">
              <p className="font-medium text-text">{t('admin.rw_example_title')}</p>
              <p>{t('admin.rw_example', { you: money(f.referrer_cents), friend: money(f.referred_cents) })}{f.loyalty_percent > 0 ? ' ' + t('admin.rw_example_loyalty', { pct: f.loyalty_percent }) : ''}</p>
              <p className="mt-1">{t('admin.rw_rules')}</p>
            </div>
          </CardBody>
        </Card>
      </CardGrid>
      {canWrite && <FormBar autoHide dirty={changes > 0} onDiscard={() => setF(saved)} saving={save.isPending} disabled={changes === 0}
        saveLabel={changes > 0 ? t(changes === 1 ? 'admin.save_n_changes_one' : 'admin.save_n_changes', { n: changes }) : t('admin.save')} />}
    </form>
  );
}
