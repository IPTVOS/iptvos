import { useState } from 'react';
import { Fingerprint, LogOut, Smartphone } from 'lucide-react';
import { useAuth } from '../../lib/auth';
import { useI18n } from '../../lib/i18n';
import { Button } from '../../components/ui';
import { RecoveryCodesDrawer, TotpDrawer } from '../AccountPage';
import { PasskeysDrawer } from '../Passkeys';
import { AuthLayout } from './AuthLayout';

/**
 * A reseller whose group requires two-factor sign-in and that has none yet: the panel shows this
 * page and nothing else until an authenticator app or a passkey is set up (the server refuses
 * everything else). The recovery codes stay on screen until they are confirmed. A session a billing
 * system's sign-in link opened cannot set it up: it reads how to and signs out.
 */
export function TwoFactorSetupPage({ codes, onCodes }: { codes: string[] | null; onCodes: (c: string[] | null) => void }) {
  const { t } = useI18n();
  const { admin, logout, refresh } = useAuth();
  const sso = !!admin?.sso_session && !codes; // a billing system's sign-in: the setup needs the account's own
  const [open, setOpen] = useState<'' | 'totp' | 'passkeys'>('');
  return (
    <AuthLayout title={t('admin.twofa_required_title')} subtitle={t(sso ? 'admin.twofa_required_sso' : 'admin.twofa_required_sub')}>
      <div className="space-y-3">
        {!sso && <Button variant="primary" className="w-full justify-center" icon={<Smartphone />} onClick={() => setOpen('totp')}>{t('admin.enable_2fa')}</Button>}
        {!sso && <Button className="w-full justify-center" icon={<Fingerprint />} onClick={() => setOpen('passkeys')}>{t('admin.passkeys')}</Button>}
        <Button variant="ghost" className="w-full justify-center" icon={<LogOut />} onClick={() => { logout(); }}>{t('admin.sign_out')}</Button>
      </div>
      {open === 'totp' && <TotpDrawer onClose={() => setOpen('')} onCodes={onCodes} />}
      {open === 'passkeys' && <PasskeysDrawer onClose={() => { setOpen(''); refresh(); }} onCodes={onCodes} />}
      {codes && <RecoveryCodesDrawer codes={codes} onClose={() => onCodes(null)} />}
    </AuthLayout>
  );
}
