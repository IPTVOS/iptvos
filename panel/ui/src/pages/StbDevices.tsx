import { MonitorCog, RotateCcw } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import { useLineDevices, useResetDevice } from '../lib/queries';
import { Badge, Button, Field, Input, useToast } from '../components/ui';

/** MAG line editor: the MAC address of its set-top box (one box per line) and the box. */
export function StbDevicesSection({ lineId, value, onChange, disabled, onBox }: { lineId?: number; value: string; onChange: (v: string) => void; disabled?: boolean; onBox?: () => void }) {
  const { t } = useI18n();
  return (
    <div className="space-y-3">
      <Field label={t('admin.stb_macs')} required hint={t('admin.stb_macs_hint')}>
        {(id) => <Input id={id} value={value} disabled={disabled} onChange={(e) => onChange(e.target.value.trim())} placeholder="00:1A:79:12:34:56" autoComplete="off" className="font-mono text-[13px]" />}
      </Field>
      {lineId && <StbDeviceList lineId={lineId} disabled={disabled} onBox={onBox} />}
    </div>
  );
}

/** The boxes of a MAG line: binding, last sign-in, unbind; onBox opens what can be sent to the box. */
export function StbDeviceList({ lineId, disabled, onBox }: { lineId: number; disabled?: boolean; onBox?: () => void }) {
  const { t, lang } = useI18n();
  const devices = useLineDevices(lineId);
  const reset = useResetDevice();
  const toast = useToast();
  if (!devices.data?.length) return null;
  return (
    <ul className="divide-y divide-border rounded-md border border-border text-[13px]">
      {devices.data.map((d) => (
        <li key={d.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5">
          <div className="min-w-0 flex-1 basis-56">
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <span className="font-mono text-text">{d.mac}</span>
              {d.bound_at ? <Badge tone="success" dot>{t('admin.stb_state_bound')}</Badge> : <Badge tone="warning" dot>{t('admin.stb_state_new')}</Badge>}
            </div>
            <div className="truncate text-xs text-muted">
              {d.model || '–'} · {d.last_seen_at ? t('admin.stb_seen', { time: fmtRelative(d.last_seen_at, lang), ip: d.last_ip }) : t('admin.stb_never')}
              {d.bound_at && d.serial && <> · {t('admin.stb_bound', { serial: d.serial })}</>}
            </div>
          </div>
          {onBox && !disabled && <Button size="sm" variant="ghost" icon={<MonitorCog />} onClick={onBox}>{t('admin.box_actions')}…</Button>}
          {d.bound_at && !disabled && (
            <Button size="sm" variant="ghost" icon={<RotateCcw />} loading={reset.isPending && reset.variables?.device === d.id}
              onClick={() => reset.mutateAsync({ line: lineId, device: d.id }).then(() => toast(t('admin.stb_unbound')), (e) => toast((e as Error).message, 'error'))}>
              {t('admin.stb_unbind')}
            </Button>
          )}
        </li>
      ))}
    </ul>
  );
}
