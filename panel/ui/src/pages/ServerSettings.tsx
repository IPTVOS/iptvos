import { useMemo, useRef, useState } from 'react';
import { ImageUp, Server, Trash2 } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import type { SettingsResponse, SettingsValues } from '../lib/types';
import { Alert, Button, Card, CardBody, CardHeader, Field, Input, Select } from '../components/ui';
import { ChannelSelect, channelHint, useUpdates } from './Updates';

/** Settings › General › Server: name, language, timezone and release channel (in the database); the address is set on the server.
 */
export function ServerSettings({ v, set, ro, info }: {
  v: SettingsValues; set: <K extends keyof SettingsValues>(k: K) => (val: SettingsValues[K]) => void; ro: boolean; info: SettingsResponse['info'];
}) {
  const { t, supported, languageName } = useI18n();
  const { isOwner } = useAuth();
  // IANA zones of the browser; the stored one stays selectable even if the browser lacks it.
  const zones = useMemo(() => {
    let list: string[] = [];
    try { list = Intl.supportedValuesOf('timeZone'); } catch { /* old browser: only the stored zone and UTC */ }
    return [...new Set(['UTC', v.timezone, ...list])].filter(Boolean);
  }, [v.timezone]);
  const langs = supported.includes(v.default_lang) ? supported : [v.default_lang, ...supported];
  const stable = useUpdates().data?.status.stable; // Stable refused only once none is published; unknown: checked on save (#195)
  return (
    <Card>
      <CardHeader icon={<Server />} accent="blue" title={t('admin.server_title')} description={t('admin.server_sub')} />
      <CardBody className="space-y-5">
        <Field label={t('admin.server_name')} hint={t('admin.server_name_hint')} required>
          {(id) => <Input id={id} value={v.server_name} maxLength={60} disabled={ro} onChange={(e) => set('server_name')(e.target.value)} placeholder="IPTVOS" />}
        </Field>
        <ServerLogo value={v.server_logo ?? ''} onChange={set('server_logo')} ro={ro} name={v.server_name} />
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('admin.default_language')} hint={t('admin.default_language_hint')}>
            {(id) => (
              <Select id={id} value={v.default_lang} disabled={ro} onChange={(e) => set('default_lang')(e.target.value)}>
                {langs.map((l) => <option key={l} value={l}>{languageName(l)} ({l})</option>)}
              </Select>
            )}
          </Field>
          <Field label={t('admin.timezone')} hint={t('admin.timezone_hint')}>
            {(id) => (
              <Select id={id} value={v.timezone} disabled={ro} onChange={(e) => set('timezone')(e.target.value)}>
                {zones.map((z) => <option key={z} value={z}>{z.replaceAll('_', ' ')}</option>)}
              </Select>
            )}
          </Field>
        </div>
        <Field label={t('admin.update_channel')} hint={!isOwner ? t('admin.update_channel_owner')
          : channelHint(t, v.update_channel, stable) ?? t(`admin.update_channel_${v.update_channel === 'stable' ? 'stable' : 'beta'}_hint`)}>
          {(id) => <ChannelSelect id={id} value={v.update_channel} stable={stable} disabled={ro || !isOwner} onChange={set('update_channel')} />}
        </Field>
        <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2 border-t border-border pt-4 text-[13px]">
          <dt className="text-muted">{t('admin.panel_url')}</dt><dd className="truncate">{info.public_url || <span className="text-muted">{t('admin.auto_from_request')}</span>}</dd>
        </dl>
        <p className="text-xs text-muted">{t('admin.server_address_hint')}</p>
      </CardBody>
    </Card>
  );
}

/** The panel's logo: uploaded at once, saved with the settings (Save). Shown in the web player and the panel instead of IPTVOS. */
function ServerLogo({ value, onChange, ro, name }: { value: string; onChange: (v: string) => void; ro: boolean; name: string }) {
  const { t } = useI18n();
  const file = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const upload = async (img: File) => {
    if (img.size > 1 << 20) { setError(t('admin.brand_logo_too_big')); return; }
    setBusy(true); setError('');
    try {
      const res = await fetch('/api/admin/settings/logo', { method: 'POST', body: img, credentials: 'same-origin', headers: { 'X-Requested-With': 'iptvos', 'Content-Type': img.type } });
      const body = await res.json();
      if (!res.ok) throw new Error(body?.error?.message ?? res.statusText);
      onChange(body.path);
    } catch (e) { setError((e as Error).message); } finally { setBusy(false); }
  };
  return (
    <Field label={t('admin.server_logo')} hint={t('admin.server_logo_hint')}>
      {() => (
        <div className="space-y-2">
          {error && <Alert tone="danger">{error}</Alert>}
          <div className="flex flex-wrap items-center gap-3">
            <div className="flex h-14 min-w-36 items-center gap-2.5 rounded-md border border-border bg-surface-2 px-3">
              {value ? <img src={value} alt="" className="h-8 max-w-32 object-contain" /> : <span className="text-xs text-muted">IPTVOS</span>}
              {value && <span className="truncate text-sm font-semibold text-text">{name}</span>}
            </div>
            <input ref={file} type="file" accept="image/png,image/jpeg" className="hidden" onChange={(e) => { const x = e.target.files?.[0]; if (x) upload(x); e.target.value = ''; }} />
            <Button icon={<ImageUp />} loading={busy} disabled={ro} onClick={() => file.current?.click()}>{t('admin.brand_upload')}</Button>
            {value && <Button variant="ghost" icon={<Trash2 />} disabled={ro} onClick={() => onChange('')}>{t('admin.remove')}</Button>}
          </div>
        </div>
      )}
    </Field>
  );
}
