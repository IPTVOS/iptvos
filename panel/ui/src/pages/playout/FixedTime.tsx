import { useState } from 'react';
import { Field, FormModal, Input, Select } from '../../components/ui';
import { useI18n } from '../../lib/i18n';
import { WeekdayButtons, weekdayShort } from '../StreamRestart';

// A title's fixed time in a 24/7 channel: the time of day and the days of the
// week as bits (bit 0: Monday; 0: every day), in the panel's time zone.

export interface FixedTime { at: string; days: number }
const ALL = 127;
const list = (days: number) => [1, 2, 3, 4, 5, 6, 7].filter((d) => days & (1 << (d - 1)));

/** "daily 20:15", "Mon, Fri 20:15"; '' without a fixed time. */
export function timeLabel(f: FixedTime, lang: string, t: (k: string, v?: Record<string, string | number>) => string) {
  if (!f.at) return '';
  if (!f.days || f.days === ALL) return t('admin.ar_daily_short', { time: f.at });
  const names = weekdayShort(lang);
  return `${list(f.days).map((d) => names.get(d)).join(', ')} ${f.at}`;
}

export function FixedTimeModal({ title, several, value, onSave, onClose }: { title: string; several: boolean; value: FixedTime; onSave: (v: FixedTime) => void; onClose: () => void }) {
  const { t } = useI18n();
  const [mode, setMode] = useState(!value.at ? 'off' : value.days && value.days !== ALL ? 'weekly' : 'daily');
  const [at, setAt] = useState(value.at || '20:15');
  const [days, setDays] = useState(value.days && value.days !== ALL ? value.days : 1);
  return (
    <FormModal title={t('admin.playout_time')} description={title} width={460} success={false} submitLabel={t('admin.done')} onClose={onClose}
      onSubmit={() => onSave(mode === 'off' ? { at: '', days: 0 } : { at, days: mode === 'weekly' && days !== ALL ? days : 0 })}>
      <Field label={t('admin.playout_time_when')} hint={mode === 'off' ? t('admin.playout_time_off_hint') : undefined}>
        {(id) => <Select id={id} value={mode} onChange={(e) => setMode(e.target.value)} className="w-full">
          <option value="off">{t('admin.playout_time_off')}</option>
          <option value="daily">{t('admin.ar_daily')}</option>
          <option value="weekly">{t('admin.ar_weekly')}</option>
        </Select>}
      </Field>
      {mode !== 'off' && (
        <Field label={t('admin.ar_time')} hint={t('admin.playout_time_zone')}>
          {(id) => <Input id={id} type="time" value={at} required onChange={(e) => setAt(e.target.value)} className="w-32! tabular" />}
        </Field>
      )}
      {mode === 'weekly' && (
        <Field label={t('admin.ar_days')}>
          {() => <WeekdayButtons value={list(days)} label={t('admin.ar_days')} onToggle={(d) => setDays((v) => (v ^ (1 << (d - 1))) || v)} />}
        </Field>
      )}
      {mode !== 'off' && <p className="text-[13px] text-muted">{t('admin.playout_time_info')}{several && ` ${t('admin.playout_time_turns')}`}</p>}
    </FormModal>
  );
}
