import { ExternalLink, MonitorPlay, ShieldCheck } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { SettingsValues } from '../lib/types';
import { Card, CardBody, CardGrid, CardHeader, CopyField, Field, Input, Switch, Textarea, InfoTip, TipPart } from '../components/ui';

/** Settings tab: the own set-top box portal (MAG, Smart STB). */
export function PortalSettings({ v, set, ro }: { v: SettingsValues; set: <K extends keyof SettingsValues>(k: K) => (val: SettingsValues[K]) => void; ro: boolean }) {
  const { t } = useI18n();
  const url = `${location.origin}/c/`;
  return (
    <CardGrid>
      <Card>
        <CardHeader icon={<MonitorPlay />} accent="blue" title={t('admin.portal_title')} description={t('admin.portal_sub')} />
        <CardBody className="space-y-5">
          <CopyField label={t(v.stb_portal_per_line ? 'admin.portal_shared_url' : 'admin.portal_url')} value={url} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')}
            actions={<a href={`${url}?mac=00:1A:79:00:00:00`} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1.5 border-l border-border px-3 text-[13px] font-medium text-text-2 hover:bg-surface-3"><ExternalLink className="size-4" />{t('admin.portal_open')}</a>} />
          <p className="text-[13px] text-muted">{t(v.stb_portal_per_line ? 'admin.portal_shared_closed_hint' : 'admin.portal_url_hint')}</p>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('admin.portal_name')} hint={t('admin.portal_name_hint')}>
              {(id) => <Input id={id} value={v.portal_name} maxLength={60} disabled={ro} onChange={(e) => set('portal_name')(e.target.value)} />}
            </Field>
            <Field label={t('admin.portal_color')}>
              {(id) => (
                <div className="flex items-center gap-2">
                  <input id={id} type="color" value={v.portal_color || '#3b82f6'} disabled={ro} onChange={(e) => set('portal_color')(e.target.value)} className="h-9 w-12 cursor-pointer rounded border border-border bg-transparent" />
                  <Input value={v.portal_color} disabled={ro} onChange={(e) => set('portal_color')(e.target.value)} className="font-mono w-28!" />
                </div>
              )}
            </Field>
          </div>
          <Field label={t('admin.portal_mag_host')} hint={t('admin.portal_mag_host_hint')}>
            {(id) => <Input id={id} value={v.mag_portal_host} disabled={ro} maxLength={253} placeholder="mag.example.com" className="font-mono" onChange={(e) => set('mag_portal_host')(e.target.value.trim().toLowerCase())} />}
          </Field>
          <Field label={t('admin.portal_logo')} hint={t('admin.portal_logo_hint')}>
            {(id) => <Input id={id} value={v.portal_logo} disabled={ro} onChange={(e) => set('portal_logo')(e.target.value)} placeholder="https://…/logo.png" />}
          </Field>
          <Field label={t('admin.portal_css')} hint={t('admin.portal_css_hint')}>
            {(id) => <Textarea id={id} rows={8} value={v.portal_css} disabled={ro} onChange={(e) => set('portal_css')(e.target.value)} className="font-mono text-[12px]"
              placeholder={':root { --bg: #000; --panel: rgba(10,10,10,.9); }\n.tile { border-radius: 4px; }'} />}
          </Field>
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<ShieldCheck />} accent="green" title={t('admin.stb_security_title')} description={t('admin.stb_security_sub')} />
        <CardBody className="space-y-5">
          <div className="flex items-start gap-2">
            <div className="min-w-0 flex-1"><Switch checked={v.stb_boxes_only} onChange={set('stb_boxes_only')} disabled={ro} label={t('admin.stb_boxes_only')} description={t('admin.stb_boxes_only_desc')} /></div>
            <InfoTip label={t('admin.or_info')} title={t('admin.stb_boxes_only')} align="end">
              <TipPart label={t('admin.or_tip_does')}>{t('admin.stb_boxes_only_does')}</TipPart>
              <TipPart label={t('admin.or_tip_brings')}>{t('admin.stb_boxes_only_brings')}</TipPart>
              <TipPart label={t('admin.or_tip_rec')}>{t('admin.stb_boxes_only_rec')}</TipPart>
            </InfoTip>
          </div>
          <Switch checked={v.stb_lock_serial} onChange={set('stb_lock_serial')} disabled={ro} label={t('admin.stb_lock_serial')} description={t('admin.stb_lock_serial_desc')} />
          <Switch checked={v.stb_portal_per_line} onChange={set('stb_portal_per_line')} disabled={ro} label={t('admin.portal_per_line')} description={t('admin.portal_per_line_desc')} />
        </CardBody>
      </Card>
    </CardGrid>
  );
}
