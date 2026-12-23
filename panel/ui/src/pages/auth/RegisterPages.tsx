import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router';
import { ArrowLeft, LoaderCircle, MailCheck } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { Alert, Button, Field, Input, PasswordInput } from '../../components/ui';
import { AuthLayout } from './AuthLayout';
import { ACCESS } from '../../lib/panel';
import { useAltcha } from '../../components/Altcha';

/** Public reseller sign-up. */
export function RegisterPage() {
  const { t } = useI18n();
  const { status } = useAuth();
  const nav = useNavigate();
  const [f, setF] = useState({ username: '', email: '', company: '', password: '' });
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [sentTo, setSentTo] = useState<string | null>(null);
  const captcha = useAltcha();
  const set = (k: keyof typeof f) => (v: string) => setF((s) => ({ ...s, [k]: v }));
  const labels = [t('admin.pw_weak'), t('admin.pw_weak'), t('admin.pw_fair'), t('admin.pw_good'), t('admin.pw_strong')];

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      const r = await api<{ verification_required: boolean }>('POST', '/api/auth/register', { ...f, username: f.username.trim(), email: f.email.trim(), access: ACCESS }, { altcha: captcha.value });
      if (r.verification_required) setSentTo(f.email.trim());
      else nav('/login', { replace: true, state: { notice: t('admin.register_done') } });
    } catch (err) { setError((err as Error).message); } finally { setBusy(false); captcha.reset(); }
  };

  const back = <Link to="/login" className="inline-flex items-center gap-1 font-medium text-primary hover:underline"><ArrowLeft className="size-3.5" />{t('admin.back_to_login')}</Link>;
  if (status && !status.registration_enabled) {
    return <AuthLayout title={t('admin.register_title')} footer={back}><Alert tone="warning">{t('error.registration_closed')}</Alert></AuthLayout>;
  }
  if (sentTo) {
    return (
      <AuthLayout title={t('admin.verify_sent_title')} footer={back}>
        <div className="flex flex-col items-center gap-3 text-center">
          <div className="flex size-12 items-center justify-center rounded-full bg-success-soft text-success"><MailCheck className="size-6" /></div>
          <p className="text-sm text-text-2">{t('admin.verify_sent', { email: sentTo })}</p>
        </div>
      </AuthLayout>
    );
  }
  return (
    <AuthLayout title={t('admin.register_title')} subtitle={t('admin.register_sub')} footer={<>{t('admin.have_account')} <Link to="/login" className="font-medium text-primary hover:underline">{t('admin.sign_in')}</Link></>}>
      <form onSubmit={submit} className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        <Field label={t('admin.f_username')} hint={t('admin.username_rules')}>{(id) => <Input id={id} value={f.username} onChange={(e) => set('username')(e.target.value)} autoComplete="username" autoFocus />}</Field>
        <Field label={t('admin.f_email')}>{(id) => <Input id={id} type="email" value={f.email} onChange={(e) => set('email')(e.target.value)} autoComplete="email" />}</Field>
        <Field label={t('admin.company')} hint={t('admin.optional')}>{(id) => <Input id={id} value={f.company} onChange={(e) => set('company')(e.target.value)} autoComplete="organization" />}</Field>
        <Field label={t('admin.f_password')} hint={t('admin.pw_rules')}>
          {(id) => <PasswordInput id={id} value={f.password} onChange={set('password')} autoComplete="new-password" strength strengthLabels={labels} showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
        </Field>
        {captcha.widget}
        <Button type="submit" variant="primary" className="w-full justify-center" loading={busy} disabled={!f.username || !f.email || f.password.length < 10 || !captcha.ready}>
          {t('admin.register_button')}
        </Button>
      </form>
    </AuthLayout>
  );
}

/** Landing page of the e-mail confirmation link. */
export function VerifyPage() {
  const { t } = useI18n();
  const nav = useNavigate();
  const [params] = useSearchParams();
  const [error, setError] = useState<string | null>(null);
  const once = useRef(false);

  useEffect(() => {
    if (once.current) return;
    once.current = true;
    api('POST', '/api/auth/verify', { token: params.get('token') ?? '' }, { silent401: true })
      .then(() => nav('/login', { replace: true, state: { notice: t('admin.verified') } }))
      .catch((e) => setError((e as Error).message));
  }, [params, nav, t]);

  return (
    <AuthLayout title={t('admin.verify_title')} footer={<Link to="/login" className="font-medium text-primary hover:underline">{t('admin.back_to_login')}</Link>}>
      {error ? <Alert tone="danger">{error}</Alert> : <div className="flex justify-center py-6 text-muted"><LoaderCircle className="size-5 animate-spin" /></div>}
    </AuthLayout>
  );
}
