import { useEffect, useState, type ChangeEvent } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Radar } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { REACH_LIMITS, reachFieldOk, reachParse, type ReachValues } from '../lib/reach';
import { Button, Card, CardActions, CardBody, CardHeader, Field, Input, Switch, useToastError } from '../components/ui';

// The reach watch's settings (#193; the findings are Monitor › Reach): from how many viewers a drop of one country or
// network counts, and from how many lines that do not arrive a network is a finding. Nothing changes by itself.

const REACH_KEY = ['engine-reach'];

export function ReachWatchCard() {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toastError = useToastError();
  const q = useQuery({ queryKey: REACH_KEY, queryFn: () => api<ReachValues>('GET', '/api/admin/engine/reach') });
  const init = (v?: ReachValues) => ({
    min_viewers: String(v?.min_viewers ?? ''), drop_pct: String(v?.drop_pct ?? ''), min_starts: String(v?.min_starts ?? ''), fail_pct: String(v?.fail_pct ?? ''),
    min_lines: String(v?.min_lines ?? ''),
  });
  const [f, setF] = useState(() => init(q.data));
  const [on, setOn] = useState(q.data?.on ?? true);
  const [busy, setBusy] = useState(false);
  useEffect(() => { if (q.data) { setF(init(q.data)); setOn(q.data.on); } }, [q.data]);
  const parsed = reachParse(f, on);
  const changed = !!q.data && (on !== q.data.on || JSON.stringify(f) !== JSON.stringify(init(q.data)));
  const set = (k: keyof typeof f) => (e: ChangeEvent<HTMLInputElement>) => setF({ ...f, [k]: e.target.value });
  const save = async () => {
    if (!parsed) return;
    setBusy(true);
    try {
      await api('PUT', '/api/admin/engine/reach', parsed);
      await qc.invalidateQueries({ queryKey: REACH_KEY });
    } catch (e) { toastError(e); } finally { setBusy(false); }
  };
  const ro = !canWrite || !q.data;
  const num = (k: keyof typeof f, label: string, hint: string, trailing?: string) => (
    <Field label={label} hint={hint} error={q.data && !reachFieldOk(k, f[k]) ? t('admin.reach_range', { min: REACH_LIMITS[k][0], max: REACH_LIMITS[k][1] }) : null}>
      {(id) => <Input id={id} inputMode="numeric" value={f[k]} disabled={ro || !on} onChange={set(k)} className="tabular-nums" trailing={trailing} />}
    </Field>
  );
  return (
    <Card>
      <CardHeader icon={<Radar />} accent="orange" title={t('admin.reach_title')} description={t('admin.reach_sub')} link={{ to: '/reach', label: t('admin.nav_reach') }} />
      <CardBody className="space-y-5">
        <Switch checked={on} onChange={setOn} disabled={ro} label={t('admin.reach_on')} description={t('admin.reach_on_desc')} />
        <div className="grid items-start gap-4 md:grid-cols-2 xl:grid-cols-5">
          {num('min_viewers', t('admin.reach_min_viewers'), t('admin.reach_min_viewers_hint'))}
          {num('drop_pct', t('admin.reach_drop_pct'), t('admin.reach_drop_pct_hint'), '%')}
          {num('min_starts', t('admin.reach_min_starts'), t('admin.reach_min_starts_hint'))}
          {num('fail_pct', t('admin.reach_fail_pct'), t('admin.reach_fail_pct_hint'), '%')}
          {num('min_lines', t('admin.reach_min_lines'), t('admin.reach_min_lines_hint'))}
        </div>
        <p className="text-xs text-muted">{t('admin.reach_note')}</p>
      </CardBody>
      {canWrite && <CardActions><Button variant="primary" disabled={!changed || !parsed} loading={busy} onClick={() => void save()}>{t('admin.save')}</Button></CardActions>}
    </Card>
  );
}
