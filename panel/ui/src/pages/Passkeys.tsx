import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Fingerprint, Trash2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import { createPasskey, deviceName, passkeyCancelled, passkeysSupported } from '../lib/passkey';
import { Alert, Button, Field, Input, Modal, PasswordInput, EmptyState } from '../components/ui';

// My account › Passkeys (internal/adminauth/passkeys.go): several per account,
// each opens this panel without a password or stands in for the code; adding
// and removing one asks for the password.

interface Passkey { id: number; name: string; rp_id: string; created_at: string; last_used_at?: string }

export function PasskeysDrawer({ onClose, onCodes }: { onClose: () => void; onCodes: (c: string[]) => void }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const list = useQuery({ queryKey: ['passkeys'], queryFn: () => api<Passkey[]>('GET', '/api/auth/passkeys') });
  const [mode, setMode] = useState<'' | 'add' | Passkey>('');
  const [name, setName] = useState(deviceName());
  const [pw, setPw] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const refresh = () => { qc.invalidateQueries({ queryKey: ['passkeys'] }); qc.invalidateQueries({ queryKey: ['me'] }); };
  const submit = async (e: React.FormEvent) => {
    e.preventDefault(); setBusy(true); setErr('');
    try {
      if (mode === 'add') {
        const b = await api<{ ceremony: string; options: Record<string, unknown> }>('POST', '/api/auth/passkeys/register/begin', { password: pw });
        const credential = await createPasskey(b.options);
        const r = await api<{ recovery_codes?: string[] }>('POST', '/api/auth/passkeys/register/finish', { ceremony: b.ceremony, name, credential });
        if (r.recovery_codes?.length) onCodes(r.recovery_codes);
      } else if (mode) {
        await api('DELETE', `/api/auth/passkeys/${mode.id}`, { password: pw });
      }
      setMode(''); setPw(''); refresh();
    } catch (e) { if (!passkeyCancelled(e)) setErr((e as Error).message); }
    finally { setBusy(false); }
  };
  return (
    <Modal open onClose={onClose} title={t('admin.passkeys')} description={t('admin.passkeys_desc')} onSubmit={mode ? submit : undefined}
      footer={mode ? <>
        <Button variant="ghost" onClick={() => { setMode(''); setErr(''); }}>{t('admin.cancel')}</Button>
        <Button type="submit" variant={mode === 'add' ? 'primary' : 'danger'} icon={mode === 'add' ? <Fingerprint /> : <Trash2 />} loading={busy} disabled={!pw}>
          {mode === 'add' ? t('admin.passkey_create') : t('admin.passkey_remove')}</Button></> : <Button variant="primary" onClick={onClose}>{t('admin.done')}</Button>}>
      <div className="space-y-4">
        {!passkeysSupported() && <Alert tone="info">{t('admin.passkey_unsupported')}</Alert>}
        {err && <Alert tone="danger">{err}</Alert>}
        {(list.data ?? []).length > 0 ? (
          <ul className="divide-y divide-border rounded-lg border border-border">
            {list.data!.map((p) => (
              <li key={p.id} className="flex items-center gap-3 px-4 py-2.5">
                <Fingerprint className="size-4 text-muted" />
                <span className="min-w-0 flex-1"><span className="text-sm font-medium text-text">{p.name}</span>
                  <span className="block text-xs text-muted">{p.rp_id} · {t('admin.passkey_added', { when: fmtRelative(p.created_at, lang) })}{p.last_used_at ? ` · ${t('admin.passkey_used', { when: fmtRelative(p.last_used_at, lang) })}` : ''}</span></span>
                {!mode && <Button size="sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.passkey_remove')} onClick={() => { setMode(p); setPw(''); setErr(''); }} />}
              </li>
            ))}
          </ul>
        ) : <EmptyState title={t('admin.passkeys_none')} />}
        {mode === '' && passkeysSupported() && <Button variant="primary" icon={<Fingerprint />} onClick={() => { setMode('add'); setPw(''); setErr(''); }}>{t('admin.passkey_add')}</Button>}
        {mode === 'add' && <Field label={t('admin.passkey_name')} hint={t('admin.passkey_name_hint')}>{(id) => <Input id={id} value={name} maxLength={60} onChange={(e) => setName(e.target.value)} />}</Field>}
        {mode && mode !== 'add' && <p className="text-sm text-text">{t('admin.passkey_remove_text', { name: mode.name })}</p>}
        {mode && <Field label={t('admin.f_password')}>{(id) => <PasswordInput id={id} value={pw} onChange={setPw} autoComplete="current-password" showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}</Field>}
      </div>
    </Modal>
  );
}
