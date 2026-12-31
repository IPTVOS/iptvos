import { useState } from 'react';
import { KeyRound, RefreshCw } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { useSaveSettings } from '../lib/queries';
import { changes, withEdits } from '../lib/edits';
import { PANEL } from '../lib/panel';
import type { SettingsValues } from '../lib/types';
import { Alert, Button, Card, CardActions, CardBody, CardHeader, CopyField, Field, Input, useConfirm } from '../components/ui';

const codeRe = /^[a-z0-9][a-z0-9_-]{2,39}$/;
const randomCode = () => {
  const chars = 'abcdefghjkmnpqrstuvwxyz23456789';
  const buf = new Uint32Array(10);
  crypto.getRandomValues(buf);
  return Array.from(buf, (n) => chars[n % chars.length]).join('');
};

/** Settings card: access codes (first path segment) of the admin and reseller panel. */
export function AccessCodes({ v }: { v: SettingsValues }) {
  const { t } = useI18n();
  const { isOwner } = useAuth();
  const save = useSaveSettings();
  const confirm = useConfirm();
  const [codes, setCodes] = useState<{ admin_path?: string; reseller_path?: string }>({}); // only what was typed here (lib/edits.ts)
  const { admin_path: admin, reseller_path: reseller } = withEdits({ admin_path: v.admin_path, reseller_path: v.reseller_path }, codes);
  const setAdmin = (x: string) => setCodes((s) => ({ ...s, admin_path: x }));
  const setReseller = (x: string) => setCodes((s) => ({ ...s, reseller_path: x }));
  const [error, setError] = useState<string | null>(null);
  const origin = location.origin;
  const copy = { copyLabel: t('admin.copy'), copiedLabel: t('admin.copied_short') };
  const patch = changes(v, codes);
  const changed = Object.keys(patch).length > 0;
  const valid = codeRe.test(admin) && codeRe.test(reseller) && admin !== reseller;

  const submit = async () => {
    setError(null);
    const ok = await confirm({
      title: t('admin.access_confirm_title'),
      description: t('admin.access_confirm_desc', { admin: `${origin}/${admin}/`, reseller: `${origin}/${reseller}/` }),
      confirmLabel: t('admin.save'), cancelLabel: t('admin.cancel'),
    });
    if (!ok) return;
    try {
      await save.mutateAsync(patch);
      setCodes({});
      // The panel now lives under the new code.
      if (admin !== v.admin_path) window.location.href = `/${admin}/settings`;
    } catch (e) { setError((e as Error).message); }
  };

  return (
    <Card>
      <CardHeader icon={<KeyRound />} title={t('admin.access_title')} description={t('admin.access_sub')} />
      <CardBody className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        {v.admin_path === 'admin' && <Alert tone="warning">{t('admin.access_default_warning')}</Alert>}
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('admin.access_admin')} hint={t('admin.access_admin_hint')}>
            {(id) => (
              <div className="flex gap-2">
                <div className="flex-1"><Input id={id} value={admin} disabled={!isOwner} onChange={(e) => setAdmin(e.target.value.toLowerCase())} className="font-mono" /></div>
                {isOwner && <Button icon={<RefreshCw />} aria-label={t('admin.generate')} onClick={() => setAdmin(randomCode())} />}
              </div>
            )}
          </Field>
          <Field label={t('admin.access_reseller')} hint={t('admin.access_reseller_hint')}>
            {(id) => <Input id={id} value={reseller} disabled={!isOwner} onChange={(e) => setReseller(e.target.value.toLowerCase())} className="font-mono" />}
          </Field>
        </div>
        {!valid && (admin || reseller) && <p className="text-[13px] text-danger">{t('admin.access_invalid')}</p>}
        <div className="grid gap-3 sm:grid-cols-2">
          <CopyField label={t('admin.access_admin_url')} value={`${origin}${PANEL.kind === 'admin' ? PANEL.base : `/${v.admin_path}`}/`} mono={false} {...copy} />
          <CopyField label={t('admin.access_reseller_url')} value={`${origin}/${v.reseller_path}/`} mono={false} {...copy} />
        </div>
        <p className="text-[13px] text-muted">{t('admin.access_help')}</p>
        {!isOwner && <p className="text-[13px] text-muted">{t('admin.access_owner_only')}</p>}
      </CardBody>
      {isOwner && <CardActions><Button variant="primary" disabled={!changed || !valid} loading={save.isPending} onClick={submit}>{t('admin.save')}</Button></CardActions>}
    </Card>
  );
}
