import { Input, Select, cn } from '../components/ui';
import { useI18n } from '../lib/i18n';
import type { RestartSchedule } from '../lib/types';

// Automatic restarts of a channel (Stream.restart_schedule): the fields of
// the stream editor and the bulk dialog, and the short label of the list.

export const RESTART_OFF: RestartSchedule = { mode: 'off' };
const HOURS = [1, 2, 3, 4, 6, 8, 12, 24];
const DAYS = [1, 2, 3, 4, 5, 6, 7]; // ISO, Monday first

/** A complete, normalised schedule for the form (defaults for the mode's fields). */
export function normalizeRestart(s?: RestartSchedule | null): RestartSchedule {
  if (!s || !s.mode || s.mode === 'off') return RESTART_OFF;
  if (s.mode === 'interval') return { mode: 'interval', every_hours: s.every_hours || 12 };
  const time = s.time || '03:00';
  return s.mode === 'daily' ? { mode: 'daily', time } : { mode: 'weekly', time, days: s.days?.length ? [...s.days].sort() : [1] };
}

/** Short weekday names in the UI language, Monday first (2024-01-01 is a Monday). */
export function weekdayShort(lang: string): Map<number, string> {
  const f = new Intl.DateTimeFormat(lang, { weekday: 'short' });
  return new Map(DAYS.map((d) => [d, f.format(new Date(2024, 0, d)).replace(/\.$/, '')]));
}

/** The list's label: "12 h", "daily 21:00", "Mon, Wed 03:00"; '' when off. */
export function restartLabel(s: RestartSchedule | undefined, lang: string, t: (k: string, v?: Record<string, string | number>) => string): string {
  const n = normalizeRestart(s);
  if (n.mode === 'off') return '';
  if (n.mode === 'interval') return t('admin.ar_every_h', { n: n.every_hours! });
  if (n.mode === 'daily') return t('admin.ar_daily_short', { time: n.time! });
  const names = weekdayShort(lang);
  const days = n.days!.length === 7 ? t('admin.ar_daily_short', { time: '' }).trim() : n.days!.map((d) => names.get(d)).join(', ');
  return `${days} ${n.time}`;
}

/** A button per day of the week (ISO, Monday first). */
export function WeekdayButtons({ value, onToggle, disabled, label }: { value: number[]; onToggle: (d: number) => void; disabled?: boolean; label: string }) {
  const { lang } = useI18n();
  const names = weekdayShort(lang);
  return (
    <div role="group" aria-label={label} className="flex flex-wrap gap-1">
      {DAYS.map((d) => {
        const on = value.includes(d);
        return (
          <button key={d} type="button" disabled={disabled} aria-pressed={on} onClick={() => onToggle(d)}
            className={cn('h-7 min-w-9 rounded-md border px-1.5 text-[12px] font-medium transition-colors', on ? 'border-primary bg-primary-soft text-primary' : 'border-border text-text-2 hover:bg-surface-3', disabled && 'opacity-60')}>
            {names.get(d)}
          </button>
        );
      })}
    </div>
  );
}

/** The schedule's fields: mode, then hours / time / weekdays as the mode needs. */
export function RestartScheduleFields({ value, onChange, disabled, hint }: { value: RestartSchedule; onChange: (v: RestartSchedule) => void; disabled?: boolean; hint?: boolean }) {
  const { t } = useI18n();
  const v = normalizeRestart(value);
  const setMode = (mode: string) => onChange(normalizeRestart({ ...v, mode: mode as RestartSchedule['mode'] }));
  const toggleDay = (d: number) => {
    const cur = v.days ?? [];
    const next = cur.includes(d) ? cur.filter((x) => x !== d) : [...cur, d].sort();
    if (next.length) onChange({ ...v, days: next });
  };
  return (
    <div className="space-y-2">
      <Select value={v.mode} disabled={disabled} onChange={(e) => setMode(e.target.value)} aria-label={t('admin.auto_restart')} className="w-full">
        <option value="off">{t('admin.ar_off')}</option>
        <option value="interval">{t('admin.ar_interval')}</option>
        <option value="daily">{t('admin.ar_daily')}</option>
        <option value="weekly">{t('admin.ar_weekly')}</option>
      </Select>
      {v.mode === 'interval' && (
        <Select value={v.every_hours} disabled={disabled} onChange={(e) => onChange({ ...v, every_hours: Number(e.target.value) })} aria-label={t('admin.ar_interval')} className="w-full">
          {HOURS.map((h) => <option key={h} value={h}>{t('admin.ar_n_hours', { n: h })}</option>)}
        </Select>
      )}
      {(v.mode === 'daily' || v.mode === 'weekly') && (
        <div className="flex flex-wrap items-center gap-2">
          <Input type="time" value={v.time} disabled={disabled} required onChange={(e) => onChange({ ...v, time: e.target.value || v.time })} aria-label={t('admin.ar_time')} className="w-28" />
          {v.mode === 'weekly' && (
            <WeekdayButtons value={v.days!} onToggle={toggleDay} disabled={disabled} label={t('admin.ar_days')} />
          )}
        </div>
      )}
      {hint && v.mode !== 'off' && <p className="text-xs text-muted">{t('admin.ar_hint')}</p>}
    </div>
  );
}
