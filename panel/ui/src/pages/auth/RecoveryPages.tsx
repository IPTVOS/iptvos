import { useState } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { ArrowLeft, LoaderCircle, MailCheck } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { Alert, Button, Field, Input, PasswordInput } from '../../components/ui';
import { AuthLayout } from './AuthLayout';
import { ACCESS } from '../../lib/panel';
import { useAltcha } from '../../components/Altcha';

const useStrengthLabels = () => {
  const { t } = useI18n();
  return [t('admin.pw_weak'), t('admin.pw_weak'), t('admin.pw_fair'), t('admin.pw_good'), t('admin.pw_strong')];
};

export function ForgotPage() {
  const { t } = useI18n();
  const [email, setEmail] = useState('');
  const [sent, setSent] = useState(false);
  const captcha = useAltcha();
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try { await api('POST', '/api/auth/forgot', { email: email.trim(), access: ACCESS }, { altcha: captcha.value }); setSent(true); }
    catch (err) { setError((err as Error).message); }
    finally { setBusy(false); captcha.reset(); }
  };

  const back = <Link to="/login" className="inline-flex items-center gap-1 font-medium text-primary hover:underline"><ArrowLeft className="size-3.5" />{t('admin.back_to_login')}</Link>;

  if (sent) {
    return (
      <AuthLayout title={t('admin.forgot_sent_title')} footer={back}>
        <div className="flex flex-col items-center gap-3 text-center">
          <div className="flex size-12 items-center justify-center rounded-full bg-success-soft text-success"><MailCheck className="size-6" /></div>
          <p className="text-sm text-text-2">{t('admin.forgot_sent', { email: email.trim() })}</p>
        </div>
      </AuthLayout>
    );
  }
  return (
    <AuthLayout title={t('admin.forgot_title')} subtitle={t('admin.forgot_sub')} footer={back}>
      <form onSubmit={submit} className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        <Field label={t('admin.f_email')}>
          {(id) => <Input id={id} type="email" value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="email" autoFocus />}
        </Field>
        {captcha.widget}
        <Button type="submit" variant="primary" className="w-full justify-center" loading={busy} disabled={!email.includes('@') || !captcha.ready}>
          {t('admin.send_link')}
        </Button>
      </form>
    </AuthLayout>
  );
}

/** Set a new password from an e-mailed link (reset or invitation). */
export function ResetPage() {
  const { t } = useI18n();
  const resetCaptcha = useAltcha();
  const nav = useNavigate();
  const labels = useStrengthLabels();
  const [params] = useSearchParams();
  const token = params.get('token') ?? '';
  const check = useQuery({
    queryKey: ['reset-check', token],
    queryFn: () => api<{ username: string; email: string; invite: boolean }>('GET', `/api/auth/reset?token=${encodeURIComponent(token)}`, undefined, { silent401: true }),
    retry: false,
    enabled: !!token,
  });
  const [pw, setPw] = useState('');
  const [pw2, setPw2] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (pw !== pw2) { setError(t('admin.pw_mismatch')); return; }
    setBusy(true);
    setError(null);
    try {
      await api('POST', '/api/auth/reset', { token, password: pw }, { altcha: resetCaptcha.value });
      nav('/login', { replace: true, state: { notice: t('admin.pw_set_done') } });
    } catch (err) { setError((err as Error).message); } finally { setBusy(false); resetCaptcha.reset(); }
  };

  const back = <Link to="/login" className="inline-flex items-center gap-1 font-medium text-primary hover:underline"><ArrowLeft className="size-3.5" />{t('admin.back_to_login')}</Link>;
  if (check.isLoading) return <AuthLayout title={t('admin.reset_title')}><div className="flex justify-center py-6 text-muted"><LoaderCircle className="size-5 animate-spin" /></div></AuthLayout>;
  if (!token || check.isLoadingError) {
    return (
      <AuthLayout title={t('admin.reset_title')} footer={back}>
        <Alert tone="danger">{check.error?.message ?? t('error.reset_invalid')}</Alert>
        <Link to="/forgot" className="mt-4 block text-center text-sm font-medium text-primary hover:underline">{t('admin.request_new_link')}</Link>
      </AuthLayout>
    );
  }
  const d = check.data!;
  return (
    <AuthLayout title={t(d.invite ? 'admin.invite_title' : 'admin.reset_title')} subtitle={t('admin.reset_for', { name: d.username, email: d.email })} footer={back}>
      <form onSubmit={submit} className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        <input type="text" value={d.username} autoComplete="username" readOnly hidden />
        <Field label={t('admin.new_password')} hint={t('admin.pw_rules')}>
          {(id) => <PasswordInput id={id} value={pw} onChange={setPw} autoComplete="new-password" strength strengthLabels={labels} autoFocus showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
        </Field>
        <Field label={t('admin.repeat_password')}>
          {(id) => <PasswordInput id={id} value={pw2} onChange={setPw2} autoComplete="new-password" invalid={!!pw2 && pw !== pw2} showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
        </Field>
        {resetCaptcha.widget}
        <Button type="submit" variant="primary" className="w-full justify-center" loading={busy} disabled={pw.length < 10 || !pw2 || !resetCaptcha.ready}>
          {t('admin.set_password')}
        </Button>
      </form>
    </AuthLayout>
  );
}

/** First-run: create the owner account (needs the server's ADMIN_TOKEN). */
export function SetupPage() {
  const { t } = useI18n();
  const setupCaptcha = useAltcha();
  const nav = useNavigate();
  const { refresh } = useAuth();
  const labels = useStrengthLabels();
  const [f, setF] = useState({ setup_token: '', username: '', email: '', password: '' });
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const set = (k: keyof typeof f) => (v: string) => setF((s) => ({ ...s, [k]: v }));

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await api('POST', '/api/auth/setup', { ...f, username: f.username.trim(), email: f.email.trim(), access: ACCESS }, { altcha: setupCaptcha.value });
      await refresh();
      nav('/', { replace: true });
    } catch (err) { setError((err as Error).message); } finally { setBusy(false); setupCaptcha.reset(); }
  };

  return (
    <AuthLayout title={t('admin.first_setup_title')} subtitle={t('admin.setup_sub')}>
      <form onSubmit={submit} className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        <Field label={t('admin.setup_token')} hint={t('admin.setup_token_hint')}>
          {(id) => <PasswordInput id={id} value={f.setup_token} onChange={set('setup_token')} autoComplete="off" autoFocus showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
        </Field>
        <div className="border-t border-border pt-4" />
        <Field label={t('admin.f_username')}>
          {(id) => <Input id={id} value={f.username} onChange={(e) => set('username')(e.target.value)} autoComplete="username" />}
        </Field>
        <Field label={t('admin.f_email')}>
          {(id) => <Input id={id} type="email" value={f.email} onChange={(e) => set('email')(e.target.value)} autoComplete="email" />}
        </Field>
        <Field label={t('admin.f_password')} hint={t('admin.pw_rules')}>
          {(id) => <PasswordInput id={id} value={f.password} onChange={set('password')} autoComplete="new-password" strength strengthLabels={labels} showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
        </Field>
        {setupCaptcha.widget}
        <Button type="submit" variant="primary" className="w-full justify-center" loading={busy}
          disabled={!f.setup_token || !f.username || !f.email || f.password.length < 10 || !setupCaptcha.ready}>
          {t('admin.create_owner')}
        </Button>
      </form>
    </AuthLayout>
  );
}
