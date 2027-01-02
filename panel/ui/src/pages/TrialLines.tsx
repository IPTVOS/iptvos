import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { FlaskConical, RefreshCw } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import type { Package } from '../lib/types';
import { Alert, Button, Modal, Field, Input, Meter, Select, useToast } from '../components/ui';

/** min_credits: the balance the account needs for test lines (0 = none); short: it has fewer. */
interface Quota { enabled: boolean; per_day: number; used_today: number; max_active: number; active: number; min_credits?: number; short?: boolean }
interface TrialsInfo { packages: Package[]; staff: boolean; quota?: Quota; stats: { created: number; converted: number } }

export const useTrials = () => useQuery({ queryKey: ['trials'], queryFn: () => api<TrialsInfo>('GET', '/api/admin/trials') });

const chars = 'abcdefghjkmnpqrstuvwxyz23456789';
const random = (n: number) => Array.from(crypto.getRandomValues(new Uint32Array(n)), (x) => chars[x % chars.length]).join('');

/** Runtime of a trial package: hours, else days. */
export function trialRuntime(p: Package, t: (k: string, v?: Record<string, string | number>) => string) {
  return p.trial_hours ? t('admin.trial_n_hours', { n: p.trial_hours }) : t('admin.n_days', { n: p.duration_days });
}

/** The quota of a reseller account: today's test lines and the running ones. */
export function TrialQuota({ q }: { q: Quota }) {
  const { t } = useI18n();
  if (!q.enabled || q.per_day === 0) return <Alert tone="warning">{t('admin.trial_off')}</Alert>;
  if (q.short) return <Alert tone="warning">{t('admin.trial_min_credits', { n: q.min_credits ?? 0 })}</Alert>;
  return (
    <div className="grid gap-3 rounded-lg border border-border bg-surface-2 p-3 sm:grid-cols-2">
      <div>
        <div className="mb-1 flex justify-between text-[13px]"><span className="text-text-2">{t('admin.trial_today')}</span><span className="font-medium text-text tabular">{q.used_today} / {q.per_day}</span></div>
        <Meter value={q.used_today} max={q.per_day} />
      </div>
      <div>
        <div className="mb-1 flex justify-between text-[13px]"><span className="text-text-2">{t('admin.trial_running')}</span><span className="font-medium text-text tabular">{q.active}{q.max_active ? ` / ${q.max_active}` : ''}</span></div>
        {q.max_active > 0 && <Meter value={q.active} max={q.max_active} />}
      </div>
    </div>
  );
}

/** Create a test line in one step: a trial package, generated login, the quota in view. */
export function TrialDrawer({ onClose, onCreated }: { onClose: () => void; onCreated: (id: number) => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const info = useTrials().data;
  const [pkg, setPkg] = useState<number | null>(null);
  const [username, setUsername] = useState(() => 'test' + random(6));
  const [password, setPassword] = useState(() => random(10));
  const [notes, setNotes] = useState('');
  const choice = pkg ?? info?.packages[0]?.id ?? null;
  const q = info?.quota;
  const { admin, isStaff } = useAuth();
  const hidden = !isStaff && admin?.reseller_permissions?.see_passwords === false;
  const blocked = !!q && (!q.enabled || q.per_day === 0 || !!q.short || q.used_today >= q.per_day || (q.max_active > 0 && q.active >= q.max_active));
  const create = useMutation({
    mutationFn: () => api<{ id: number }>('POST', '/api/admin/lines', { username, password, package_id: choice, notes }),
    onSuccess: (r) => {
      qc.invalidateQueries({ queryKey: ['users'] });
      qc.invalidateQueries({ queryKey: ['trials'] });
      toast(t('admin.trial_created', { name: username }));
      onCreated(r.id);
    },
  });
  const rate = info && info.stats.created > 0 ? Math.round((info.stats.converted / info.stats.created) * 100) : null;
  return (
    <Modal open onClose={onClose} onSubmit={() => create.mutate()} width={480} title={t('admin.trial_new')} description={t('admin.trial_new_sub')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" icon={<FlaskConical />} loading={create.isPending} disabled={!choice || blocked}>{t('admin.trial_create')}</Button></>}>
      {create.error && <Alert tone="danger">{(create.error as Error).message}</Alert>}
      {q && <TrialQuota q={q} />}
      {info && info.packages.length === 0 && <Alert tone="warning">{t('admin.trial_no_package')}</Alert>}
      {info && info.packages.length > 0 && (
        <Field label={t('admin.trial_package')}>
          {(id) => (
            <Select id={id} value={choice ?? ''} onChange={(e) => setPkg(Number(e.target.value))}>
              {info.packages.map((p) => <option key={p.id} value={p.id}>{p.name} · {trialRuntime(p, t)} · {t('admin.trial_conn', { n: p.max_connections })}{p.credits ? ` · ${t(p.credits === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n: p.credits })}` : ''}</option>)}
            </Select>
          )}
        </Field>
      )}
      <div className="grid grid-cols-2 gap-4">
        <Field label={t('admin.f_username')}>{(id) => <Input id={id} value={username} onChange={(e) => setUsername(e.target.value)} className="font-mono" />}</Field>
        <Field label={t('admin.f_password')} hint={hidden ? t('admin.password_once_hint') : undefined}>
          {(id) => (
            <div className="flex gap-1.5">
              <div className="flex-1"><Input id={id} value={password} onChange={(e) => setPassword(e.target.value)} className="font-mono" /></div>
              <Button size="icon" variant="ghost" icon={<RefreshCw />} aria-label={t('admin.generate')} onClick={() => setPassword(random(10))} />
            </div>
          )}
        </Field>
      </div>
      <Field label={t('admin.f_notes')} hint={t('admin.trial_notes_hint')}>{(id) => <Input id={id} value={notes} maxLength={500} onChange={(e) => setNotes(e.target.value)} />}</Field>
      {rate !== null && (
        <p className="text-[13px] text-muted">{t('admin.trial_conversion', { created: info!.stats.created, converted: info!.stats.converted, rate: rate })}</p>
      )}
    </Modal>
  );
}
