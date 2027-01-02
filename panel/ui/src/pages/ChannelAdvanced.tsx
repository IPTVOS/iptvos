import type { ReactNode } from 'react';
import { Settings2 } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { ChannelOptions } from '../lib/types';
import { QualitiesPicker } from './ChannelQualities';
import { TranscodeChoices } from './TranscodeProfiles';
import { StartBufferOptions } from './EngineSettings';
import { Card, CardBody, CardHeader, Field, Input, NumberInput, Segmented, Select, Switch } from '../components/ui';

// The channel editor's Advanced card: the channel settings of plan §8 (#102).
// Sensible defaults; one short line of help per setting. The settings the 2.0
// stream servers apply show only while the panel uses them (engine); Allow
// recording, Custom channel SID and title sync are the panel's own.

type Delivery = 'normal' | 'direct_source' | 'direct_stream';

/** Whether the channel may be recorded (catch-up, Minute Delay). */
export const recordable = (o: ChannelOptions) => o.allow_recording && !o.direct_source && !o.direct_stream;

/** The catch-up days offered (0 = off). */
export const ARCHIVE_DAYS = [1, 2, 3, 5, 7, 14, 30];

export function ChannelAdvanced({ value, onChange, engine, disabled, nameSync, onNameSync, hasProvider }: {
  value: ChannelOptions; onChange: (o: ChannelOptions) => void;
  /** the 2.0 stream servers deliver the panel's channels */
  engine: boolean; disabled?: boolean;
  nameSync: boolean; onNameSync: (v: boolean) => void; hasProvider: boolean;
}) {
  const { t } = useI18n();
  const set = <K extends keyof ChannelOptions>(k: K, v: ChannelOptions[K]) => onChange({ ...value, [k]: v });
  const delivery: Delivery = value.direct_source ? 'direct_source' : value.direct_stream ? 'direct_stream' : 'normal';
  return (
    <Card>
      <CardHeader icon={<Settings2 />} title={t('admin.adv_title')} description={t('admin.adv_sub')} />
      <CardBody className="space-y-5">
        {engine && (
          <Group title={t('admin.adv_group_source')}>
            <Switch checked={value.fps_restart} onChange={(v) => set('fps_restart', v)} disabled={disabled}
              label={t('admin.adv_fps_restart')} description={t('admin.adv_fps_restart_hint')} />
            {value.fps_restart && (
              <Field label={t('admin.adv_fps_threshold')} hint={t('admin.adv_fps_threshold_hint')}>
                {(id) => <NumberInput id={id} value={value.fps_threshold} min={50} max={100} integer disabled={disabled} className="tabular"
                  onChange={(n) => set('fps_threshold', n)} trailing={<span className="text-xs text-muted">%</span>} />}
              </Field>
            )}
            <Field label={t('admin.adv_llod')} hint={t('admin.adv_llod_hint')}>
              {(id) => (
                <Select id={id} value={value.llod} disabled={disabled} onChange={(e) => set('llod', e.target.value as ChannelOptions['llod'])}>
                  <option value="">{t('admin.adv_llod_off')}</option>
                  <option value="v3">{t('admin.adv_llod_v3')}</option>
                  <option value="v2">{t('admin.adv_llod_v2')}</option>
                </Select>
              )}
            </Field>
            <Field label={t('admin.adv_probesize')} hint={t('admin.adv_probesize_hint')}>
              {(id) => <NumberInput id={id} value={value.probesize} min={32} max={52428800} integer disabled={disabled} className="tabular"
                onChange={(n) => set('probesize', n)} trailing={<span className="text-xs text-muted">B</span>} />}
            </Field>
            <Switch checked={value.gen_pts} onChange={(v) => set('gen_pts', v)} disabled={disabled}
              label={t('admin.adv_gen_pts')} description={t('admin.adv_gen_pts_hint')} />
            <Switch checked={value.native_frames} onChange={(v) => set('native_frames', v)} disabled={disabled}
              label={t('admin.adv_native_frames')} description={t('admin.adv_native_frames_hint')} />
          </Group>
        )}

        <Group title={t('admin.adv_group_output')}>
          {engine && (
            <>
              <Field label={t('admin.adv_delivery')} hint={t(`admin.adv_delivery_${delivery}_hint`)} className="sm:col-span-2">
                {() => (
                  <div className="overflow-x-auto">
                    <Segmented<Delivery> value={delivery} onChange={(v) => !disabled && onChange({ ...value, direct_source: v === 'direct_source', direct_stream: v === 'direct_stream' })} options={[
                      { value: 'normal', label: t('admin.adv_delivery_normal') },
                      { value: 'direct_source', label: t('admin.adv_delivery_direct_source') },
                      { value: 'direct_stream', label: t('admin.adv_delivery_direct_stream') },
                    ]} />
                  </div>
                )}
              </Field>
              <Switch checked={value.all_streams} onChange={(v) => set('all_streams', v)} disabled={disabled || delivery !== 'normal'}
                label={t('admin.adv_all_codecs')} description={t('admin.adv_all_codecs_hint')} />
            </>
          )}
          <Switch checked={value.allow_recording && delivery === 'normal'} onChange={(v) => set('allow_recording', v)} disabled={disabled || delivery !== 'normal'}
            label={t('admin.adv_allow_recording')} description={t('admin.adv_allow_recording_hint')} />
          {engine && (
            <Field label={t('admin.adv_transcode')} hint={t(delivery === 'normal' ? 'admin.adv_transcode_hint' : 'admin.adv_transcode_direct')}>
              {(id) => (
                <Select id={id} value={delivery === 'normal' ? value.transcode : ''} disabled={disabled || delivery !== 'normal'}
                  onChange={(e) => set('transcode', e.target.value)}>
                  <option value="">{t('admin.adv_llod_off')}</option>
                  <TranscodeChoices current={value.transcode} />
                </Select>
              )}
            </Field>
          )}
          {engine && (
            <Field label={t('admin.adv_start_buffer')} hint={t(value.direct_stream ? 'admin.adv_start_buffer_direct' : 'admin.adv_start_buffer_hint')}>
              {(id) => (
                <Select id={id} value={value.direct_stream ? '' : value.start_buffer} disabled={disabled || value.direct_stream}
                  onChange={(e) => set('start_buffer', e.target.value as ChannelOptions['start_buffer'])}>
                  <option value="">{t('admin.cs_dist_default')}</option>
                  <StartBufferOptions />
                </Select>
              )}
            </Field>
          )}
          {engine && (
            <>
              <Field label={t('admin.q_lower')} hint={t(delivery === 'normal' ? 'admin.q_lower_hint' : 'admin.adv_transcode_direct')}>
                {() => <QualitiesPicker value={delivery === 'normal' ? value.qualities : []} disabled={disabled || delivery !== 'normal'} onChange={(v) => set('qualities', v)} />}
              </Field>
              {value.qualities.length > 0 && delivery === 'normal' && (
                <Switch checked={value.qualities_ready} onChange={(v) => set('qualities_ready', v)} disabled={disabled}
                  label={t('admin.q_ready')} description={t('admin.q_ready_hint')} />
              )}
            </>
          )}
        </Group>

        {engine && (
          <Group title={t('admin.adv_group_keep')}>
            <Switch checked={value.keep_running && !value.direct_stream} disabled={disabled || value.direct_stream}
              onChange={(v) => onChange({ ...value, keep_running: v, keep_from: '', keep_to: '' })}
              label={t('admin.adv_keep_running')} description={t(value.direct_stream ? 'admin.adv_keep_running_direct' : 'admin.adv_keep_running_hint')} />
            {value.keep_running && !value.direct_stream && (
              <KeepTimes from={value.keep_from} to={value.keep_to} disabled={disabled} onChange={(from, to) => onChange({ ...value, keep_from: from, keep_to: to })} />
            )}
          </Group>
        )}

        {engine && (
          <Group title={t('admin.adv_group_restarts')}>
            <div className="space-y-2">
              <Switch checked={value.auto_restart} onChange={(v) => set('auto_restart', v)} disabled={disabled}
                label={t('admin.adv_auto_restart')} description={t('admin.adv_auto_restart_hint')} />
              {value.auto_restart && (
                <Field label={t('admin.adv_auto_restart_time')}>
                  {(id) => <Input id={id} type="time" value={value.auto_restart_time} disabled={disabled} className="w-32! tabular"
                    onChange={(e) => e.target.value && set('auto_restart_time', e.target.value)} />}
                </Field>
              )}
            </div>
            <Switch checked={value.restart_on_edit} onChange={(v) => set('restart_on_edit', v)} disabled={disabled}
              label={t('admin.adv_restart_on_edit')} description={t('admin.adv_restart_on_edit_hint')} />
          </Group>
        )}

        <Group title={t('admin.adv_group_players')}>
          <Field label={t('admin.adv_custom_sid')} hint={t('admin.adv_custom_sid_hint')}>
            {(id) => <Input id={id} value={value.custom_sid} maxLength={64} disabled={disabled} className="font-mono text-[13px]"
              onChange={(e) => set('custom_sid', e.target.value)} />}
          </Field>
          <span title={hasProvider ? undefined : t('admin.title_sync_needs_provider')}>
            <Switch checked={nameSync && hasProvider} onChange={onNameSync} disabled={disabled || !hasProvider}
              label={t('admin.title_sync_switch')} description={hasProvider ? t('admin.title_sync_switch_desc') : t('admin.title_sync_needs_provider')} />
          </span>
        </Group>
      </CardBody>
    </Card>
  );
}

/** The hours of the day a channel keeps running: all day, or between two times (the panel's time zone; may cross midnight). */
const KEEP_FROM = '06:00';
const KEEP_TO = '23:00';
export function KeepTimes({ from, to, disabled, onChange }: { from: string; to: string; disabled?: boolean; onChange: (from: string, to: string) => void }) {
  const { t } = useI18n();
  const timed = from !== '' || to !== '';
  return (
    <div className="space-y-2">
      <Field label={t('admin.adv_keep_when')} hint={timed ? t('admin.adv_keep_times_hint') : undefined} error={timed && from === to ? t('admin.adv_keep_times_same') : undefined}>
        {(id) => (
          <Select id={id} value={timed ? 'times' : 'all'} disabled={disabled} onChange={(e) => (e.target.value === 'times' ? onChange(KEEP_FROM, KEEP_TO) : onChange('', ''))}>
            <option value="all">{t('admin.adv_keep_all_day')}</option>
            <option value="times">{t('admin.adv_keep_between')}</option>
          </Select>
        )}
      </Field>
      {timed && (
        <div className="flex flex-wrap gap-3">
          <Field label={t('admin.adv_keep_from')}>
            {(id) => <Input id={id} type="time" value={from} disabled={disabled} className="w-32! tabular" onChange={(e) => e.target.value && onChange(e.target.value, to)} />}
          </Field>
          <Field label={t('admin.adv_keep_to')}>
            {(id) => <Input id={id} type="time" value={to} disabled={disabled} className="w-32! tabular" onChange={(e) => e.target.value && onChange(from, e.target.value)} />}
          </Field>
        </div>
      )}
    </div>
  );
}

function Group({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-3 border-t border-border pt-4 first:border-t-0 first:pt-0">
      <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{title}</h3>
      <div className="grid grid-cols-1 gap-x-6 gap-y-4 sm:grid-cols-2">{children}</div>
    </section>
  );
}
