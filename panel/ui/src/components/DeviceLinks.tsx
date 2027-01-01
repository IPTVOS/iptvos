import { useState } from 'react';
import { Download } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { DeviceLink } from '../lib/types';
import { CopyField, Field, Select } from './ui';

/** "More devices": a line's channel list in the format of a receiver – the link or the install
 *  command, the download under the name the device expects, and how it gets onto the device.
 *  plain: the addresses inside the files carry the login too (playlist links "legacy"). */
export function DeviceLinks({ devices, plain, copyLabel, copiedLabel }: { devices: DeviceLink[]; plain?: boolean; copyLabel: string; copiedLabel: string }) {
  const { t } = useI18n();
  const [key, setKey] = useState('');
  const d = devices.find((x) => x.key === key) ?? devices[0];
  if (!d) return null;
  const hint = d.hint === 'script' ? t('ui.devices_hint_script') : d.hint === 'bouquet' ? t('ui.devices_hint_bouquet', { file: d.file }) : t('ui.devices_hint_file', { file: d.file });
  return (
    <div className="space-y-3">
      <Field label={t('ui.devices_pick')}>
        {(id) => (
          <Select id={id} value={d.key} onChange={(e) => setKey(e.target.value)}>
            {devices.map((x) => <option key={x.key} value={x.key}>{x.name}</option>)}
          </Select>
        )}
      </Field>
      {d.hint === 'script'
        // single quotes: nothing in the address is the shell's to expand (a quote in a login is always escaped in it)
        ? <CopyField label={t('ui.devices_command')} value={`wget -qO- '${d.url}' | sh`} copyLabel={copyLabel} copiedLabel={copiedLabel} />
        : <CopyField label={t('ui.devices_link')} value={d.url} copyLabel={copyLabel} copiedLabel={copiedLabel}
            actions={<a href={d.url} download={d.file} className="inline-flex items-center gap-1.5 border-l border-border px-3 text-[13px] font-medium text-text-2 hover:bg-surface-3"><Download className="size-4" />{t('ui.devices_download')}</a>} />}
      <p className="text-[13px] text-muted">{hint}</p>
      <p className="text-[13px] text-muted">{t(plain ? 'ui.devices_secret_plain' : 'ui.devices_secret')}</p>
    </div>
  );
}
