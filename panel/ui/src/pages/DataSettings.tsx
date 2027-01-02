import { Database, Eraser, HardDrive, Trash2 } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtBytes, fmtDate, fmtRelative } from '../lib/format';
import { useLogAction, useLogStats } from '../lib/queries';
import type { SettingsValues } from '../lib/types';
import { Button, Card, CardBody, CardHeader, NumberInput, Switch, useConfirm, useToast } from '../components/ui';

const field: Record<string, keyof SettingsValues> = {
  audit: 'retain_audit_days', requests: 'retain_requests_days', reports: 'retain_reports_days',
  ip_history: 'retain_ip_history_days', watch_history: 'retain_watch_history_days', stats: 'retain_stats_days', stats_channels: 'retain_stats_days', stats_vod: 'retain_stats_days',
  refusals: 'retain_refusals_days',
  events: 'retain_events_days',
};

/** Settings tab: size of every log, how long it is kept, cleanup now / clear. */
export function DataSettings({ v, set, ro }: { v: SettingsValues; set: <K extends keyof SettingsValues>(k: K) => (val: SettingsValues[K]) => void; ro: boolean }) {
  const { t, lang } = useI18n();
  const { isOwner } = useAuth();
  const stats = useLogStats();
  const act = useLogAction();
  const toast = useToast();
  const confirm = useConfirm();
  const prune = () => act.mutateAsync({ action: 'prune' }).then(
    (r) => toast(t('admin.logs_pruned', { n: Object.values(r as Record<string, number>).reduce((a, b) => a + b, 0) })),
    (e) => toast((e as Error).message, 'error'));
  const clear = async (key: string) => {
    if (!(await confirm({ title: t('admin.logs_clear_title', { name: t(`admin.log_${key}`) }), description: t('admin.logs_clear_desc'), confirmLabel: t('admin.logs_clear'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    act.mutateAsync({ action: 'clear', key }).then(() => toast(t('admin.logs_cleared')), (e) => toast((e as Error).message, 'error'));
  };
  const db = stats.data?.database;
  return (
    <>
    {/* the database: how big, how busy, where the space goes */}
    <Card className="mb-5">
      <CardHeader icon={<HardDrive />} title={t('admin.db_title')}
        description={db ? t('admin.db_sub', { version: db.version, since: fmtRelative(db.started_at, lang) }) : undefined} />
      <div className="grid gap-3 px-5 py-4 sm:grid-cols-3">
        <div><div className="text-xs text-muted">{t('admin.db_total')}</div><div className="tabular text-lg font-semibold text-text">{stats.data ? fmtBytes(stats.data.database_bytes) : '–'}</div></div>
        <div><div className="text-xs text-muted">{t('admin.db_connections')}</div><div className="tabular text-lg font-semibold text-text">{db ? `${db.connections} / ${db.max_connections}` : '–'}</div></div>
        <div><div className="text-xs text-muted">{t('admin.db_logs')}</div><div className="tabular text-lg font-semibold text-text">{stats.data ? fmtBytes(stats.data.tables.reduce((a, x) => a + x.bytes, 0)) : '–'}</div></div>
      </div>
      {db && db.tables.length > 0 && (
        <div className="border-t border-border px-5 py-3">
          <div className="mb-2 text-xs font-medium text-text-2">{t('admin.db_biggest')}</div>
          <ul className="space-y-1.5">
            {db.tables.map((x) => (
              <li key={x.name} className="grid grid-cols-[minmax(0,10rem)_1fr_auto] items-center gap-3 text-[13px]">
                <span className="truncate font-mono text-xs text-text">{x.name}</span>
                <span className="h-1.5 overflow-hidden rounded-full bg-surface-3"><span className="block h-full rounded-full bg-primary" style={{ width: `${Math.max(2, (100 * x.bytes) / Math.max(1, db.tables[0].bytes))}%` }} /></span>
                <span className="tabular text-xs text-muted">{fmtBytes(x.bytes)} · {t('admin.logs_rows', { n: x.rows.toLocaleString(lang) })}</span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </Card>
    <Card>
      <CardHeader icon={<Database />} title={t('admin.logs_title')}
        description={t('admin.logs_sub')}
        actions={!ro && <Button size="sm" icon={<Eraser />} loading={act.isPending} onClick={prune}>{t('admin.logs_prune_now')}</Button>} />
      <div className="grid xl:grid-cols-2 [&>*]:border-b [&>*]:border-border xl:[&>*:nth-child(odd)]:border-r">
        {(stats.data?.tables ?? []).map((s) => {
          const k = field[s.key];
          return (
            <div key={s.key} className="flex flex-wrap items-center gap-3 px-5 py-3">
              <div className="min-w-0 flex-1">
                <div className="text-sm font-medium text-text">{t(`admin.log_${s.key}`)}</div>
                <div className="text-xs text-muted">
                  {t('admin.logs_rows', { n: s.rows.toLocaleString(lang) })} · {fmtBytes(s.bytes)}
                  {s.oldest && <> · {t('admin.logs_oldest', { date: fmtDate(s.oldest, lang) })}</>}
                </div>
                <div className="text-[11px] text-muted">{t(`admin.log_${s.key}_desc`)}</div>
              </div>
              <label className="flex items-center gap-2 text-[13px] text-text-2">
                {t('admin.logs_keep')}
                <NumberInput min={s.key === 'watch_history' || s.key === 'refusals' ? 1 : 0} max={s.key === 'watch_history' || s.key === 'refusals' ? 365 : 3650} value={v[k] as number} disabled={ro} style={{ width: '4.75rem' }}
                  onChange={(n) => set(k)(n as never)} aria-label={t('admin.logs_keep')} />
                {t('admin.days')}
              </label>
              {isOwner && <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.logs_clear')} title={t('admin.logs_clear')} onClick={() => clear(s.key)} />}
              {s.key === 'watch_history' && (
                <div className="basis-full"><Switch checked={v.watch_history} disabled={ro} onChange={set('watch_history')} label={t('admin.watch_history_rec')} /></div>
              )}
            </div>
          );
        })}
      </div>
      <CardBody className="border-t border-border text-xs text-muted">
        {t('admin.logs_hint')}
        {stats.data?.last_run && <> {t('admin.logs_last_run', { time: fmtRelative(stats.data.last_run, lang) })}</>}
      </CardBody>
    </Card>
    </>
  );
}
