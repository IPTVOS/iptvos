import { useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { ImageUp, Palette, Trash2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { Admin } from '../lib/types';
import { Alert, Button, Card, CardActions, CardBody, CardHeader, Field, Input, Textarea, useToast } from '../components/ui';

/**
 * Branding of a reseller (white label): name, logo, colour and support
 * contact shown under the reseller's own domain. accountId = null edits the
 * signed-in reseller (PATCH /api/auth/me), else a reseller as team.
 */
export function BrandingCard({ account, accountId, onSaved }: { account: Admin; accountId: number | null; onSaved?: (a: Admin) => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const file = useRef<HTMLInputElement>(null);
  const [f, setF] = useState({ name: account.brand_name ?? '', color: account.brand_color || '#2563eb', support: account.brand_support ?? '', logo: account.brand_logo ?? '' });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const patchPath = accountId === null ? '/api/auth/me' : `/api/admin/accounts/${accountId}`;
  const logoPath = accountId === null ? '/api/auth/me/brand-logo' : `/api/admin/accounts/${accountId}/brand-logo`;
  const done = (a: Admin) => { qc.invalidateQueries({ queryKey: ['me'] }); qc.invalidateQueries({ queryKey: ['accounts'] }); onSaved?.(a); };
  const save = async () => {
    setBusy(true); setError(null);
    try {
      const r = await api<{ admin?: Admin } & Admin>('PATCH', patchPath, { brand_name: f.name, brand_color: f.name ? f.color : '', brand_support: f.support, brand_logo: f.logo });
      done(r.admin ?? r);
      toast(t('admin.saved'));
    } catch (e) { setError((e as Error).message); } finally { setBusy(false); }
  };
  const upload = async (img: File) => {
    if (img.size > 1 << 20) { setError(t('admin.brand_logo_too_big')); return; }
    setBusy(true); setError(null);
    try {
      const res = await fetch(logoPath, { method: 'POST', body: img, credentials: 'same-origin', headers: { 'X-Requested-With': 'iptvos', 'Content-Type': img.type } });
      const body = await res.json();
      if (!res.ok) throw new Error(body?.error?.message ?? res.statusText);
      setF((x) => ({ ...x, logo: body.admin.brand_logo }));
      done(body.admin);
    } catch (e) { setError((e as Error).message); } finally { setBusy(false); }
  };
  const domain = account.dns ? account.dns.replace(/^https?:\/\//, '').replace(/[:/].*$/, '') : '';
  return (
    <Card>
      <CardHeader icon={<Palette />} accent="pink" title={t('admin.brand_title')} description={t('admin.brand_sub')} />
      <CardBody className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        {!domain ? <Alert tone="info">{t('admin.brand_need_dns')}</Alert> : <Alert tone="info">{t('admin.brand_domain', { domain })}</Alert>}
        <div className="grid gap-4 sm:grid-cols-[1fr_auto]">
          <Field label={t('admin.brand_name')} hint={t('admin.brand_name_hint')}>{(id) => <Input id={id} value={f.name} maxLength={60} onChange={(e) => setF({ ...f, name: e.target.value })} placeholder="TV Plus" />}</Field>
          <Field label={t('admin.brand_color')}>
            {(id) => <div className="flex items-center gap-2">
              <input id={id} type="color" value={f.color} onChange={(e) => setF({ ...f, color: e.target.value })} className="h-9 w-12 cursor-pointer rounded border border-border bg-transparent" />
              <Input value={f.color} onChange={(e) => setF({ ...f, color: e.target.value })} className="w-28 font-mono" />
            </div>}
          </Field>
        </div>
        <Field label={t('admin.brand_logo')} hint={t('admin.brand_logo_hint')}>
          {() => (
            <div className="flex flex-wrap items-center gap-3">
              <div className="flex h-14 w-36 items-center justify-center rounded-md border border-border bg-surface-2 p-1">
                {f.logo ? <img src={f.logo} alt="" className="max-h-full max-w-full object-contain" /> : <span className="text-xs text-muted">—</span>}
              </div>
              <input ref={file} type="file" accept="image/png,image/jpeg" className="hidden" onChange={(e) => { const x = e.target.files?.[0]; if (x) upload(x); e.target.value = ''; }} />
              <Button icon={<ImageUp />} loading={busy} onClick={() => file.current?.click()}>{t('admin.brand_upload')}</Button>
              {f.logo && <Button variant="ghost" icon={<Trash2 />} onClick={() => setF({ ...f, logo: '' })}>{t('admin.remove')}</Button>}
            </div>
          )}
        </Field>
        <Field label={t('admin.brand_support')} hint={t('admin.brand_support_hint')}>
          {(id) => <Textarea id={id} rows={2} maxLength={300} value={f.support} onChange={(e) => setF({ ...f, support: e.target.value })} placeholder="WhatsApp +49 … · support@tvplus.example" />}
        </Field>
        {/* Preview of the customer area header */}
        <div className="flex items-center gap-2.5 rounded-md border border-border bg-surface px-4 py-3">
          {f.logo ? <img src={f.logo} alt="" className="h-7 max-w-28 object-contain" /> : <span className="flex size-7 items-center justify-center rounded-md text-xs font-bold text-white" style={{ background: f.color }}>{(f.name || '?').slice(0, 1)}</span>}
          <span className="font-semibold text-text">{f.name || t('admin.brand_name')}</span>
          <span className="flex-1" />
          <span className="rounded-md px-3 py-1 text-xs font-medium text-white" style={{ background: f.color }}>{t('admin.brand_preview_button')}</span>
        </div>
      </CardBody>
      <CardActions><Button variant="primary" loading={busy} onClick={save}>{t('admin.save')}</Button></CardActions>
    </Card>
  );
}
