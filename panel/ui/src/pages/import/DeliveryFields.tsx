import { History } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Select } from '../../components/ui';
import { ModeSelect } from '../ChannelMode';
import { ARCHIVE_FROM_PLAYLIST, type Delivery } from './plan';

/** Mode and catch-up of imported channels (live only). adds: new channels come in
 * (existing ones keep their mode). catchup: the playlist gives catch-up days, so
 * "as in the playlist" is offered. */
export function DeliveryFields({ value, onChange, live, adds, catchup = false }: { value: Delivery; onChange: (d: Delivery) => void; live: boolean; adds: boolean; catchup?: boolean }) {
  const { t } = useI18n();
  const set = (patch: Partial<Delivery>) => onChange({ ...value, ...patch });
  return (
    <div className="space-y-4">
      {live && (
        <>
          {adds && <ModeSelect value={value.runMode} onChange={(runMode) => set({ runMode })} />}
          <div className="space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <span className="flex items-center gap-2 text-[13px] font-medium text-text"><History className="size-4 text-muted" />{t('admin.archive_title')}</span>
              <Select value={value.archiveDays} onChange={(e) => set({ archiveDays: Number(e.target.value) })} className="w-36!" aria-label={t('admin.archive_days')}>
                <option value={0}>{t('admin.archive_off')}</option>
                {(catchup || value.archiveDays === ARCHIVE_FROM_PLAYLIST) && <option value={ARCHIVE_FROM_PLAYLIST}>{t('admin.import_archive_playlist')}</option>}
                {[1, 2, 3, 5, 7, 14, 30].map((d) => <option key={d} value={d}>{t('admin.archive_n_days', { n: d })}</option>)}
              </Select>
            </div>
            {value.archiveDays === ARCHIVE_FROM_PLAYLIST && <p className="text-xs text-muted">{t('admin.import_archive_playlist_hint')}</p>}
            {value.archiveDays !== 0 && (
              <p className="text-xs text-muted">{t('admin.archive_warn_connection')}</p>
            )}
          </div>
        </>
      )}
    </div>
  );
}
