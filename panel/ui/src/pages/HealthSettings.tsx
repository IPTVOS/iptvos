import { HeartPulse } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { SettingsValues } from '../lib/types';
import { Alert, Card, CardBody, CardHeader, Field, NumberInput, Select } from '../components/ui';

/** Settings › Streaming: passive stream health and the manual check. */
export function HealthSettings({ v, set, ro }: { v: SettingsValues; set: <K extends keyof SettingsValues>(k: K) => (val: SettingsValues[K]) => void; ro: boolean }) {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader icon={<HeartPulse />} accent="teal" title={t('admin.health_title')} description={t('admin.health_sub')} />
      <CardBody className="space-y-5">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('admin.health_unstable_after')} hint={t('admin.health_unstable_hint')}>
            {(id) => <NumberInput id={id} min={1} max={1000} value={v.health_unstable_fails} disabled={ro} className="tabular w-28!"
              onChange={(n) => set('health_unstable_fails')(n)} />}
          </Field>
          <Field label={t('admin.health_window')}>
            {(id) => (
              <Select id={id} value={v.health_window_hours} disabled={ro} onChange={(e) => set('health_window_hours')(Number(e.target.value))}>
                {[1, 3, 6, 12, 24, 48].map((h) => <option key={h} value={h}>{t('admin.health_last_hours', { n: h })}</option>)}
              </Select>
            )}
          </Field>
        </div>
        <Field label={t('admin.check_duration')} hint={t('admin.check_duration_hint')}>
          {(id) => (
            <Select id={id} value={v.stream_check_seconds} disabled={ro} onChange={(e) => set('stream_check_seconds')(Number(e.target.value))}>
              {[5, 10, 15, 20, 30, 45, 60].map((s) => <option key={s} value={s}>{t('admin.n_seconds', { n: s })}</option>)}
            </Select>
          )}
        </Field>
        <Alert tone="info">{t('admin.health_passive')}</Alert>
      </CardBody>
    </Card>
  );
}
