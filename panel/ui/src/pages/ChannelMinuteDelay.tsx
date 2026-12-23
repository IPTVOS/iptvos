import { useQuery } from '@tanstack/react-query';
import { api, ApiError } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { Alert, Field, NumberInput, Segmented } from '../components/ui';

// Minute Delay of the 2.0 engine (#31): live plays this many minutes behind,
// from the recording on the channel's timeshift server. It needs catch-up and
// must be shorter than it (minutes < days × 1440, as the engine bounds it).
// The API answers 404 when the engine is switched off.

export interface ChannelDelay { minute_delay: number; delay_fallback: 'live' | 'stop' }

/** The GET answer: the delay, the channel's catch-up and its 2.0 recording server. */
export interface ChannelRecording extends ChannelDelay {
  archive_days: number;
  record_server: number; record_server_name?: string; record_pinned: boolean; record_ready: boolean;
}

/** The channel's Minute Delay; null when the stream engine is off on this panel (or still loading). */
export function useChannelDelay(streamId: number | null) {
  const q = useQuery({
    queryKey: ['engine-channel-delay', streamId], enabled: streamId !== null, retry: false,
    queryFn: () => api<ChannelRecording>('GET', `/api/admin/engine/channels/${streamId}/delay`),
  });
  const off = q.error instanceof ApiError && q.error.status === 404;
  return off || !q.data ? null : q.data;
}

export function saveChannelDelay(streamId: number, d: ChannelDelay) {
  return api('PUT', `/api/admin/engine/channels/${streamId}/delay`, d);
}

/** The largest delay for a catch-up of `days` days. */
export const maxDelay = (days: number) => Math.max(0, days * 1440 - 1);

/** The Minute Delay fields of the channel editor's Catch-up card. */
export function MinuteDelayFields({ value, onChange, archiveDays, disabled }: {
  value: ChannelDelay; onChange: (d: ChannelDelay) => void; archiveDays: number; disabled?: boolean;
}) {
  const { t } = useI18n();
  const max = maxDelay(archiveDays);
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      <Field label={t('admin.delay_minutes')} hint={t('admin.delay_hint', { max })}>
        {(id) => (
          <NumberInput id={id} value={value.minute_delay} min={0} max={max} integer disabled={disabled}
            onChange={(n) => onChange({ ...value, minute_delay: n })} trailing={<span className="text-xs text-muted">{t('admin.delay_unit')}</span>} />
        )}
      </Field>
      {value.minute_delay > 0 && (
        <Field label={t('admin.delay_fallback')} hint={t(value.delay_fallback === 'stop' ? 'admin.delay_fallback_stop_hint' : 'admin.delay_fallback_live_hint')}>
          {() => (
            <Segmented<'live' | 'stop'> value={value.delay_fallback} onChange={(v) => !disabled && onChange({ ...value, delay_fallback: v })} options={[
              { value: 'live', label: t('admin.delay_fallback_live') },
              { value: 'stop', label: t('admin.delay_fallback_stop') },
            ]} />
          )}
        </Field>
      )}
    </div>
  );
}

/** Where the 2.0 engine records the channel (its timeshift server), for the Catch-up card. */
export function RecordServer2({ info }: { info: ChannelRecording }) {
  const { t } = useI18n();
  const name = info.record_server_name || `#${info.record_server}`;
  if (!info.record_server) return <Alert tone="danger">{t('admin.rec2_none')}</Alert>;
  return (
    <div className="space-y-2">
      <div className="space-y-1.5">
        <div className="text-[13px] font-medium text-text-2">{t('admin.archive_server')}</div>
        <p className="text-[13px] text-text">{t(info.record_pinned ? 'admin.rec2_pinned' : 'admin.rec2_auto', { name })}</p>
      </div>
      {!info.record_ready && <Alert tone="danger">{t('admin.rec2_offline', { name })}</Alert>}
    </div>
  );
}
