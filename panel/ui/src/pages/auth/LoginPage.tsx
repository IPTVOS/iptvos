import { useState } from 'react';
import { takeIdleNote } from '../../components/IdleGuard';
import { Link, useLocation, useNavigate } from 'react-router';
import { ArrowLeft, AtSign, Fingerprint, ShieldCheck } from 'lucide-react';
import { useAuth } from '../../lib/auth';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { Alert, Button, CodeInput, Field, Input, PasswordInput } from '../../components/ui';
import { AuthLayout } from './AuthLayout';
import { PANEL } from '../../lib/panel';
import { useAltcha } from '../../components/Altcha';
import { passkeyCancelled, passkeysSupported } from '../../lib/passkey';

export function LoginPage() {
  const { t } = useI18n();
  const { login, verify2FA, passkeyLogin, status } = useAuth();
  const nav = useNavigate();
  const loc = useLocation();
  const from = (loc.state as { from?: string } | null)?.from ?? '/';
  const [idleOut] = useState(takeIdleNote); // signed out after inactivity
  const notice = (loc.state as { notice?: string } | null)?.notice ?? (idleOut ? t('ui.idle_signed_out') : undefined);

  const [name, setName] = useState('');
  const [password, setPassword] = useState('');
  const [mfaToken, setMfaToken] = useState<string | null>(null);
  const [code, setCode] = useState('');
  const [useRecovery, setUseRecovery] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [unverified, setUnverified] = useState(false);
  const [busy, setBusy] = useState(false);
  const captcha = useAltcha();

  const resend = async () => {
    await api('POST', '/api/auth/verify/resend', { login: name.trim() }, { altcha: captcha.value }).catch(() => {});
    captcha.reset();
    setUnverified(false);
    setError(null);
    setInfo(t('admin.verify_resent'));
  };
  const [info, setInfo] = useState<string | null>(null);

  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    setError(null);
    setInfo(null);
    setUnverified(false);
    try { await fn(); } catch (e) {
      setError((e as Error).message);
      setUnverified((e as { code?: string }).code === 'error.email_not_verified');
    } finally { setBusy(false); }
  };

  const submitPassword = (e: React.FormEvent) => {
    e.preventDefault();
    run(async () => {
      const r = await login(name.trim(), password, captcha.value).finally(captcha.reset);
      if (r.mfa) { setMfaToken(r.token); setCode(''); } else nav(from, { replace: true });
    });
  };

  // a passkey: instead of the password, or instead of the code after it
  const withPasskey = (token?: string) => run(async () => {
    try { await passkeyLogin(token); nav(from, { replace: true }); }
    catch (err) {
      if (passkeyCancelled(err)) return;
      if ((err as { code?: string }).code === 'error.mfa_expired') { setMfaToken(null); setPassword(''); }
      throw err;
    }
  });

  const submitCode = (e: React.FormEvent) => {
    e.preventDefault();
    run(async () => {
      try {
        await verify2FA(mfaToken!, code);
        nav(from, { replace: true });
      } catch (err) {
        if ((err as { code?: string }).code === 'error.mfa_expired') { setMfaToken(null); setPassword(''); }
        setCode('');
        throw err;
      }
    });
  };

  if (mfaToken) {
    return (
      <AuthLayout title={t('admin.mfa_title')} subtitle={t(useRecovery ? 'admin.mfa_recovery_hint' : 'admin.mfa_hint')}>
        <form onSubmit={submitCode} className="space-y-4">
          <div className="flex justify-center"><div className="flex size-12 items-center justify-center rounded-full bg-primary-soft text-primary"><ShieldCheck className="size-6" /></div></div>
          {error && <Alert tone="danger">{error}</Alert>}
          <CodeInput key={String(useRecovery)} value={code} onChange={setCode} allowText={useRecovery} autoFocus invalid={!!error} label={t('admin.mfa_code')} />
          <Button type="submit" variant="primary" className="w-full justify-center" loading={busy}
            disabled={useRecovery ? code.replace(/[-\s]/g, '').length < 10 : code.length !== 6}>
            {t('admin.verify')}
          </Button>
          {passkeysSupported() && <Button variant="ghost" className="w-full justify-center" icon={<Fingerprint />} disabled={busy} onClick={() => withPasskey(mfaToken)}>{t('admin.passkey_use')}</Button>}
          <div className="flex items-center justify-between text-sm">
            <button type="button" className="inline-flex items-center gap-1 text-muted hover:text-text" onClick={() => { setMfaToken(null); setError(null); }}>
              <ArrowLeft className="size-3.5" />{t('admin.back')}
            </button>
            <button type="button" className="font-medium text-primary hover:underline" onClick={() => { setUseRecovery((v) => !v); setCode(''); setError(null); }}>
              {t(useRecovery ? 'admin.use_authenticator' : 'admin.use_recovery_code')}
            </button>
          </div>
        </form>
      </AuthLayout>
    );
  }

  return (
    <AuthLayout title={t('admin.login_title')} subtitle={t('admin.login_sub')}
      footer={PANEL.kind === 'reseller' && status?.registration_enabled && <>{t('admin.no_account')} <Link to="/register" className="font-medium text-primary hover:underline">{t('admin.register_link')}</Link></>}>
      <form onSubmit={submitPassword} className="space-y-4">
        {(info || notice) && !error && <Alert tone="success">{info ?? notice}</Alert>}
        {error && (
          <Alert tone="danger">
            {error}
            {unverified && status?.email_enabled && <button type="button" onClick={resend} className="mt-1 block font-medium text-primary hover:underline">{t('admin.verify_resend')}</button>}
          </Alert>
        )}
        <Field label={t('admin.login_name')}>
          {(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} autoComplete="username" autoFocus leading={<AtSign />} />}
        </Field>
        {/* The link sits in the label row but comes after the field: Tab goes from the name to the password. */}
        <div className="relative">
          <Field label={t('admin.f_password')}>
            {(id) => <PasswordInput id={id} value={password} onChange={setPassword} showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
          </Field>
          {status?.email_enabled && <Link to="/forgot" className="absolute top-0 right-0 text-[13px] text-primary hover:underline">{t('admin.forgot_link')}</Link>}
        </div>
        {captcha.widget}
        <Button type="submit" variant="primary" className="w-full justify-center" loading={busy} disabled={!name.trim() || !password || !captcha.ready}>
          {t('admin.sign_in')}
        </Button>
        {passkeysSupported() && <Button variant="ghost" className="w-full justify-center" icon={<Fingerprint />} disabled={busy} onClick={() => withPasskey()}>{t('admin.passkey_sign_in')}</Button>}
      </form>
    </AuthLayout>
  );
}
