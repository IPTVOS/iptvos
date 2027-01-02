import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { ChannelOptions } from '../lib/types';
import { KeepTimes } from './ChannelAdvanced';
import { QualitiesPicker } from './ChannelQualities';
import { TranscodeChoices } from './TranscodeProfiles';
import { StartBufferOptions } from './EngineSettings';
import { Alert, Button, Field, Input, Modal, NumberInput, Select, errorMessage } from '../components/ui';

// The advanced options of many channels at once (the channel list and Mass
// edit › More › Advanced options): the options of a channel's Advanced card,
// its Minute Delay and Keep running. Every one is "Leave as is" until it is
// changed here; only what was changed is sent, and the panel lays it over each
// channel's own options by the rules of the channel editor. Before anything is
// applied the panel counts the channels that would change and names those
// that cannot take the change.

type Change = Partial<Omit<ChannelOptions, 'custom_sid'>>;
type Preview = { change: number; unchanged: number; refused_count: number; refused: { id: number; name: string; message: string }[] };

const LEAVE = '';

export function BulkAdvancedDialog({ ids, busy, onClose, onApply }: {
  ids: number[]; busy: boolean; onClose: () => void;
  /** sends the change as the bulk action "advanced" */
  onApply: (extra: Record<string, unknown>) => Promise<void>;
}) {
  const { t } = useI18n();
  const selected = useRef(ids).current; // the window is modal: the selection of when it opened
  const [ch, setCh] = useState<Change>({});
  const [delay, setDelay] = useState<number | null>(null);
  const [fallback, setFallback] = useState<'' | 'live' | 'stop'>(LEAVE);
  const [lower, setLower] = useState<'' | 'off' | 'set'>(LEAVE); // the lower qualities: "set" stays while the last one is exchanged
  const put = (v: Change) => setCh((c) => ({ ...c, ...v }));
  const drop = (...keys: (keyof Change)[]) => setCh((c) => Object.fromEntries(Object.entries(c).filter(([k]) => !keys.includes(k as keyof Change))) as Change);

  const body = useMemo(() => ({
    ...(Object.keys(ch).length > 0 && { advanced: ch }),
    ...(delay !== null && { minute_delay: delay }),
    ...(fallback && { delay_fallback: fallback }),
  }), [ch, delay, fallback]);
  const touched = Object.keys(body).length > 0;
  const sameTimes = !!ch.keep_running && !!ch.keep_from && ch.keep_from === ch.keep_to;

  // what the change would do, counted by the panel a moment after the last change
  const [pre, setPre] = useState<Preview | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    setPre(null);
    setError(null);
    if (!touched || sameTimes) return;
    let gone = false;
    const timer = setTimeout(() => {
      api<Preview>('POST', '/api/admin/streams/bulk/preview', { ids: selected, action: 'advanced', ...body })
        .then((p) => { if (!gone) setPre(p); }, (e) => { if (!gone) setError(errorMessage(e)); });
    }, 400);
    return () => { gone = true; clearTimeout(timer); };
  }, [body, touched, sameTimes, selected]);

  /** On, off or as it is. */
  const onOff = (k: 'all_streams' | 'allow_recording' | 'gen_pts' | 'native_frames' | 'fps_restart' | 'restart_on_edit' | 'qualities_ready', label: string, hint: string) => (
    <Field label={label} hint={hint}>
      {(id) => (
        <Select id={id} value={k in ch ? (ch[k] ? 'on' : 'off') : LEAVE} onChange={(e) => (e.target.value === LEAVE ? drop(k) : put({ [k]: e.target.value === 'on' }))}>
          <option value={LEAVE}>{t('admin.bulk_adv_leave')}</option>
          <option value="on">{t('admin.on')}</option>
          <option value="off">{t('admin.off')}</option>
        </Select>
      )}
    </Field>
  );
  /** A number that is set, or left as it is. */
  const number = (k: 'fps_threshold' | 'probesize', label: string, hint: string, first: number, min: number, max: number, unit: string) => (
    <Field label={label} hint={hint}>
      {(id) => (
        <div className="flex gap-2">
          <Select id={id} value={k in ch ? 'set' : LEAVE} onChange={(e) => (e.target.value === LEAVE ? drop(k) : put({ [k]: first }))}>
            <option value={LEAVE}>{t('admin.bulk_adv_leave')}</option>
            <option value="set">{t('admin.bulk_adv_set')}</option>
          </Select>
          {k in ch && <NumberInput aria-label={label} value={ch[k] ?? first} min={min} max={max} integer className="tabular"
            onChange={(n) => put({ [k]: n })} trailing={<span className="text-xs text-muted">{unit}</span>} />}
        </div>
      )}
    </Field>
  );
  const delivery = !('direct_source' in ch) ? LEAVE : ch.direct_source ? 'direct_source' : ch.direct_stream ? 'direct_stream' : 'normal';
  const keep = !('keep_running' in ch) ? LEAVE : ch.keep_running ? 'on' : 'off';
  const restart = !('auto_restart' in ch) ? LEAVE : ch.auto_restart ? 'on' : 'off';

  return (
    <Modal open onClose={onClose} onSubmit={() => { void onApply(body); }} title={t('admin.bulk_adv_title')} width={760}
      description={`${t('admin.bulk_applies_to', { n: selected.length })} ${t('admin.bulk_adv_desc')}`}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button>
        <Button type="submit" variant="primary" loading={busy} disabled={!pre || pre.change === 0}>{t('admin.bulk_apply', { n: pre?.change ?? 0 })}</Button></>}>
      <div className="space-y-5">
        <Group title={t('admin.adv_group_output')}>
          <Field label={t('admin.adv_delivery')} hint={delivery === LEAVE ? undefined : t(`admin.adv_delivery_${delivery}_hint`)} className="sm:col-span-2">
            {(id) => (
              <Select id={id} value={delivery} onChange={(e) => (e.target.value === LEAVE ? drop('direct_source', 'direct_stream')
                : put({ direct_source: e.target.value === 'direct_source', direct_stream: e.target.value === 'direct_stream' }))}>
                <option value={LEAVE}>{t('admin.bulk_adv_leave')}</option>
                <option value="normal">{t('admin.adv_delivery_normal')}</option>
                <option value="direct_source">{t('admin.adv_delivery_direct_source')}</option>
                <option value="direct_stream">{t('admin.adv_delivery_direct_stream')}</option>
              </Select>
            )}
          </Field>
          <Field label={t('admin.adv_transcode')} hint={t('admin.adv_transcode_direct')}>
            {(id) => (
              <Select id={id} value={!('transcode' in ch) ? LEAVE : ch.transcode || 'off'}
                onChange={(e) => (e.target.value === LEAVE ? drop('transcode') : put({ transcode: e.target.value === 'off' ? '' : e.target.value }))}>
                <option value={LEAVE}>{t('admin.bulk_adv_leave')}</option>
                <option value="off">{t('admin.off')}</option>
                <TranscodeChoices />
              </Select>
            )}
          </Field>
          <Field label={t('admin.adv_start_buffer')} hint={t('admin.adv_start_buffer_hint')}>
            {(id) => (
              <Select id={id} value={!('start_buffer' in ch) ? LEAVE : ch.start_buffer || 'panel'}
                onChange={(e) => (e.target.value === LEAVE ? drop('start_buffer') : put({ start_buffer: (e.target.value === 'panel' ? '' : e.target.value) as ChannelOptions['start_buffer'] }))}>
                <option value={LEAVE}>{t('admin.bulk_adv_leave')}</option>
                <option value="panel">{t('admin.cs_dist_default')}</option>
                <StartBufferOptions />
              </Select>
            )}
          </Field>
          <Field label={t('admin.q_lower')} hint={t('admin.q_lower_hint')} className="sm:col-span-2">
            {(id) => (
              <div className="grid grid-cols-1 gap-x-6 gap-y-2 sm:grid-cols-2">
                <Select id={id} value={lower} onChange={(e) => {
                  const v = e.target.value as typeof lower;
                  setLower(v);
                  drop('qualities', 'qualities_ready');
                  if (v !== LEAVE) put({ qualities: v === 'set' ? ['480p'] : [] });
                }}>
                  <option value={LEAVE}>{t('admin.bulk_adv_leave')}</option>
                  <option value="off">{t('admin.off')}</option>
                  <option value="set">{t('admin.bulk_adv_set')}</option>
                </Select>
                {lower === 'set' && <QualitiesPicker value={ch.qualities ?? []} onChange={(v) => { if (!v.length) drop('qualities_ready'); put({ qualities: v }); }} />}
              </div>
            )}
          </Field>
          {!!ch.qualities?.length && onOff('qualities_ready', t('admin.q_ready'), t('admin.q_ready_hint'))}
          {onOff('all_streams', t('admin.adv_all_codecs'), t('admin.adv_all_codecs_hint'))}
          {onOff('allow_recording', t('admin.adv_allow_recording'), t('admin.adv_allow_recording_hint'))}
          <Field label={t('admin.delay_minutes')} hint={t('admin.bulk_adv_delay_hint')}>
            {(id) => (
              <div className="flex gap-2">
                <Select id={id} value={delay === null ? LEAVE : delay === 0 ? 'off' : 'set'} onChange={(e) => setDelay(e.target.value === LEAVE ? null : e.target.value === 'off' ? 0 : 5)}>
                  <option value={LEAVE}>{t('admin.bulk_adv_leave')}</option>
                  <option value="off">{t('admin.off')}</option>
                  <option value="set">{t('admin.bulk_adv_set')}</option>
                </Select>
                {!!delay && <NumberInput aria-label={t('admin.delay_minutes')} value={delay} min={1} max={43200} integer className="tabular"
                  onChange={(n) => setDelay(Math.max(1, n))} trailing={<span className="text-xs text-muted">{t('admin.delay_unit')}</span>} />}
              </div>
            )}
          </Field>
          <Field label={t('admin.delay_fallback')} hint={fallback ? t(`admin.delay_fallback_${fallback}_hint`) : undefined}>
            {(id) => (
              <Select id={id} value={fallback} onChange={(e) => setFallback(e.target.value as typeof fallback)}>
                <option value={LEAVE}>{t('admin.bulk_adv_leave')}</option>
                <option value="live">{t('admin.delay_fallback_live')}</option>
                <option value="stop">{t('admin.delay_fallback_stop')}</option>
              </Select>
            )}
          </Field>
        </Group>

        <Group title={t('admin.adv_group_keep')}>
          <Field label={t('admin.adv_keep_running')} hint={t('admin.adv_keep_running_hint')}>
            {(id) => (
              <Select id={id} value={keep} onChange={(e) => (e.target.value === LEAVE ? drop('keep_running', 'keep_from', 'keep_to')
                : put({ keep_running: e.target.value === 'on', keep_from: '', keep_to: '' }))}>
                <option value={LEAVE}>{t('admin.bulk_adv_leave')}</option>
                <option value="on">{t('admin.on')}</option>
                <option value="off">{t('admin.off')}</option>
              </Select>
            )}
          </Field>
          {keep === 'on' && <KeepTimes from={ch.keep_from ?? ''} to={ch.keep_to ?? ''} onChange={(from, to) => put({ keep_from: from, keep_to: to })} />}
        </Group>

        <Group title={t('admin.adv_group_source')}>
          {onOff('fps_restart', t('admin.adv_fps_restart'), t('admin.adv_fps_restart_hint'))}
          {number('fps_threshold', t('admin.adv_fps_threshold'), t('admin.adv_fps_threshold_hint'), 85, 50, 100, '%')}
          <Field label={t('admin.adv_llod')} hint={t('admin.adv_llod_hint')}>
            {(id) => (
              <Select id={id} value={!('llod' in ch) ? LEAVE : ch.llod || 'off'}
                onChange={(e) => (e.target.value === LEAVE ? drop('llod') : put({ llod: (e.target.value === 'off' ? '' : e.target.value) as ChannelOptions['llod'] }))}>
                <option value={LEAVE}>{t('admin.bulk_adv_leave')}</option>
                <option value="off">{t('admin.adv_llod_off')}</option>
                <option value="v3">{t('admin.adv_llod_v3')}</option>
                <option value="v2">{t('admin.adv_llod_v2')}</option>
              </Select>
            )}
          </Field>
          {number('probesize', t('admin.adv_probesize'), t('admin.adv_probesize_hint'), 512000, 32, 52428800, 'B')}
          {onOff('gen_pts', t('admin.adv_gen_pts'), t('admin.adv_gen_pts_hint'))}
          {onOff('native_frames', t('admin.adv_native_frames'), t('admin.adv_native_frames_hint'))}
        </Group>

        <Group title={t('admin.adv_group_restarts')}>
          <Field label={t('admin.adv_auto_restart')} hint={t('admin.adv_auto_restart_hint')}>
            {(id) => (
              <div className="flex gap-2">
                <Select id={id} value={restart} onChange={(e) => (e.target.value === LEAVE ? drop('auto_restart', 'auto_restart_time')
                  : e.target.value === 'on' ? put({ auto_restart: true, auto_restart_time: '06:00' }) : (drop('auto_restart_time'), put({ auto_restart: false })))}>
                  <option value={LEAVE}>{t('admin.bulk_adv_leave')}</option>
                  <option value="on">{t('admin.on')}</option>
                  <option value="off">{t('admin.off')}</option>
                </Select>
                {restart === 'on' && <Input type="time" aria-label={t('admin.adv_auto_restart_time')} value={ch.auto_restart_time ?? '06:00'} className="w-32! tabular"
                  onChange={(e) => e.target.value && put({ auto_restart_time: e.target.value })} />}
              </div>
            )}
          </Field>
          {onOff('restart_on_edit', t('admin.adv_restart_on_edit'), t('admin.adv_restart_on_edit_hint'))}
        </Group>

        {!touched && <p className="text-[13px] text-muted">{t('admin.bulk_adv_untouched')}</p>}
        {touched && !pre && !error && !sameTimes && <p className="text-[13px] text-muted" role="status">{t('admin.bulk_adv_counting')}</p>}
        {error && <Alert tone="danger">{error}</Alert>}
        {pre && (
          <Alert tone={pre.change > 0 ? 'info' : 'warning'}>
            <span className="font-semibold">{t('admin.bulk_adv_change', { n: pre.change, total: selected.length })}</span>
            {pre.unchanged > 0 && ` ${t('admin.bulk_adv_unchanged', { n: pre.unchanged })}`}
          </Alert>
        )}
        {pre && pre.refused_count > 0 && (
          <Alert tone="warning">
            <p>{t('admin.bulk_adv_refused', { n: pre.refused_count })}</p>
            <ul className="mt-1 max-h-40 space-y-0.5 overflow-y-auto text-[13px]">
              {pre.refused.map((r) => <li key={r.id}><span className="font-medium">{r.name}</span>: {r.message}</li>)}
            </ul>
            {pre.refused_count > pre.refused.length && <p className="mt-1 text-[13px]">{t('admin.bulk_adv_refused_more', { n: pre.refused_count - pre.refused.length })}</p>}
          </Alert>
        )}
      </div>
    </Modal>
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
