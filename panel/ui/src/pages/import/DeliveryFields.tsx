import { History } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Select, Switch } from '../../components/ui';
import { ARCHIVE_FROM_PLAYLIST, type Delivery } from './plan';

/** Catch-up of imported channels (live only);
 * for VOD streams whether the player goes to the source itself. catchup: the playlist gives
 * catch-up days, so "as in the playlist" is offered. */
export function DeliveryFields({ value, onChange, live, vod = !live, catchup = false }: { value: Delivery; onChange: (d: Delivery) => void; live: boolean; vod?: boolean; catchup?: boolean }) {
  const { t } = useI18n();
  const set = (patch: Partial<Delivery>) => onChange({ ...value, ...patch });
  return (
    <div className="space-y-4">
      {vod && <Switch checked={value.direct} onChange={(direct) => set({ direct })} label={t('admin.import_vod_direct')} description={t('admin.import_vod_direct_desc')} />}
      {live && (
        <>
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
