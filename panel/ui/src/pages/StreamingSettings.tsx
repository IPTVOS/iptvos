import { MonitorPlay } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { StatusClipsCard } from './StatusClips';
import { DistributionCard, ENGINE_KEY, useEngineOverview } from './EngineSettings';
import { EngineCertificateCard } from './EngineCertificateCard';
import { HealthSettings } from './HealthSettings';
import { ReachWatchCard } from './ReachSettings';
import { TitleSyncSettings } from './TitleSync';
import type { SettingsValues } from '../lib/types';
import { Card, CardBody, CardGrid, CardHeader, Field, Select, Wide } from '../components/ui';

type Setter = <K extends keyof SettingsValues>(k: K) => (val: SettingsValues[K]) => void;

/** One format explained (what it is, strengths, who uses it). */
function FormatNote({ name }: { name: 'ts' | 'hls' }) {
  const { t } = useI18n();
  return (
    <div className="rounded-lg border border-border p-3">
      <div className="text-[13px] font-semibold text-text">{t(`admin.fmt_${name}`)}</div>
      <p className="mt-1 text-[13px] text-text-2">{t(`admin.fmt_${name}_desc`)}</p>
      <p className="mt-1 text-xs text-muted">{t(`admin.fmt_${name}_use`)}</p>
    </div>
  );
}

/** Settings › Streaming, everything about delivering the streams in one place (#143): the stream servers' viewer
 *  distribution and play certificate (once on the Servers page), the output format (every channel's default),
 *  stream health and title sync (once under General), and the status clips. */
export function StreamingSettings({ v, set, ro }: { v: SettingsValues; set: Setter; ro: boolean }) {
  const { t } = useI18n();
  const engine = useEngineOverview(10_000).data; // undefined while the 2.0 engine is off
  return (
    <CardGrid>
      {/* paired by height (#149): the stream servers with title sync, the certificate across, formats with health */}
      {engine && <DistributionCard s={engine.settings} />}
      <TitleSyncSettings v={v} set={set} ro={ro} />
      {engine?.certificate && <Wide><EngineCertificateCard c={engine.certificate} queryKey={ENGINE_KEY} /></Wide>}
      <Card>
        <CardHeader icon={<MonitorPlay />} accent="blue" title={t('admin.stream_formats')} description={t('admin.stream_formats_sub')} />
        <CardBody className="space-y-5">
          <Field label={t('admin.stream_ts_output')} hint={t('admin.stream_ts_output_hint')}>
            {(id) => (
              <Select id={id} value={v.stream_ts_output} disabled={ro} onChange={(e) => set('stream_ts_output')(e.target.value as SettingsValues['stream_ts_output'])}>
                <option value="ts">{t('admin.fmt_ts')} ({t('admin.recommended')})</option>
                <option value="hls">{t('admin.stream_ts_as_hls')}</option>
              </Select>
            )}
          </Field>
          <div className="grid gap-3">
            <FormatNote name="ts" />
            <FormatNote name="hls" />
          </div>
          <p className="text-xs text-muted">{t('admin.stream_per_channel')}</p>
        </CardBody>
      </Card>
      <HealthSettings v={v} set={set} ro={ro} />
      {engine && <Wide><ReachWatchCard /></Wide>}
      <Wide><StatusClipsCard /></Wide>
    </CardGrid>
  );
}
