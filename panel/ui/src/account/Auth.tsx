import { storedRef } from './Rewards';
import { InviteNote } from './Checkout';
import { useState, type FormEvent, type ReactNode } from 'react';
import { takeIdleNote } from '../components/IdleGuard';
import { Link, useNavigate, useSearchParams } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ExternalLink, ShieldAlert, ShieldCheck } from 'lucide-react';
import { ApiError, api } from '../lib/api';
import { withVisitTags } from '../lib/track';
import { useAltcha } from '../components/Altcha';
import { useI18n } from '../lib/i18n';
import { Alert, Button, Card, CardBody, Field, Input, Segmented, buttonClass, cn } from '../components/ui';
import { Shell } from './App';
import { useShop } from './ShopPage';
import { portalKeyOf, type IPCheck } from './types';

/** Where to go after signing in (?next=/shop…), only paths of this app. */
export function useNext() {
  const [params] = useSearchParams();
  const next = params.get('next') ?? '';
  return /^\/(account|shop)(\/|\?|$)/.test(next) ? next : '/account';
}

export function IPStatus({ ip }: { ip: IPCheck }) {
  const { t } = useI18n();
  const blocked = ip.banned || ip.blocked;
  return (
    <div className={cn('flex items-start gap-3 rounded-md border px-3.5 py-3 text-sm', blocked ? 'border-danger/25 bg-danger-soft' : 'border-border bg-surface-2')}>
      {blocked ? <ShieldAlert className="mt-0.5 size-4 shrink-0 text-danger" /> : <ShieldCheck className="mt-0.5 size-4 shrink-0 text-success" />}
      <div>
        <div className="text-text">{t('account.your_ip')} <span className="font-mono">{ip.ip}</span></div>
        <div className="text-text-2">
          {ip.blocked ? t('account.ip_blocked')
            : ip.banned ? t('account.ip_banned', { min: Math.max(1, Math.ceil((ip.ban_expires_in ?? 60) / 60)) })
              : t('account.ip_ok')}
        </div>
      </div>
    </div>
  );
}

function AuthFrame({ title, sub, children, below }: { title: string; sub?: string; children: ReactNode; below?: ReactNode }) {
  const shop = useShop();
  return (
    <Shell name={shop.data?.server_name}>
      <div className="mx-auto max-w-md space-y-5 pt-6">
        <div className="text-center">
          <h1 className="text-2xl font-semibold tracking-tight text-text">{title}</h1>
          {sub && <p className="mt-1 text-sm text-text-2">{sub}</p>}
        </div>
        <Card><CardBody>{children}</CardBody></Card>
        {below}
      </div>
    </Shell>
  );
}

type Mode = 'account' | 'line' | 'mag';

export function Login() {
  const { t } = useI18n();
  const qc = useQueryClient();
  const nav = useNavigate();
  const next = useNext();
  const [mode, setMode] = useState<Mode>('account');
  const [idleOut] = useState(takeIdleNote); // signed out after inactivity
  const [f, setF] = useState({ email: '', username: '', password: '', mac: '', code: '' });
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF((x) => ({ ...x, [k]: e.target.value }));
  const ipcheck = useQuery({ queryKey: ['ipcheck'], queryFn: () => api<IPCheck>('GET', '/api/account/ipcheck') });
  const shop = useShop();
  const captcha = useAltcha();
  const login = useMutation({
    mutationFn: () => api('POST', '/api/account/login',
      mode === 'account' ? { email: f.email, password: f.password } : mode === 'line' ? { username: f.username, password: f.password } : { mac: f.mac, code: f.code }, { altcha: captcha.value }),
    onSettled: captcha.reset,
    onSuccess: async () => { await qc.resetQueries({ queryKey: ['account-session'] }); nav(next, { replace: true }); },
  });
  const submit = (e: FormEvent) => { e.preventDefault(); login.mutate(); };
  // the storefront's customers sign in to the shop that bills them, not here
  const closed = shop.data?.login_off || (login.error instanceof ApiError && login.error.code === 'error.panel_login_off');
  if (closed) {
    const url = shop.data?.manage_url;
    return (
      <AuthFrame title={t('account.login_title')} sub={t('error.panel_login_off')}>
        {url && <a href={withVisitTags(url)} rel="noopener" className={buttonClass({ variant: 'primary', className: 'w-full justify-center' })}><ExternalLink />{t('account.login_off_go')}</a>}
      </AuthFrame>
    );
  }
  return (
    <AuthFrame title={t('account.login_title')} sub={t('account.login_sub')}
      below={<>
        {ipcheck.data && <IPStatus ip={ipcheck.data} />}
        {shop.data?.signup && <p className="text-center text-sm text-text-2">{t('account.no_account')} <Link to={`/account/register?next=${encodeURIComponent(next)}`} className="font-medium text-primary hover:underline">{t('account.register')}</Link></p>}
      </>}>
      <form className="space-y-4" onSubmit={submit}>
        <Segmented<Mode> value={mode} onChange={(v) => { setMode(v); login.reset(); }} options={[
          { value: 'account', label: t('account.login_account') }, { value: 'line', label: t('account.login_line') }, { value: 'mag', label: t('account.login_mag') },
        ]} />
        {mode !== 'account' && <p className="text-[13px] text-muted">{t('account.login_line_hint')}</p>}
        {idleOut && !login.error && <Alert tone="info">{t('ui.idle_signed_out')}</Alert>}
        {login.error && <Alert tone="danger">{(login.error as Error).message}</Alert>}
        {mode === 'account' && <>
          <Field label={t('account.email_label')}>{(id) => <Input id={id} type="email" value={f.email} autoComplete="email" onChange={set('email')} autoFocus />}</Field>
          <Field label={t('account.password')}>{(id) => <Input id={id} type="password" value={f.password} autoComplete="current-password" onChange={set('password')} />}</Field>
        </>}
        {mode === 'line' && <>
          <Field label={t('account.username')}>{(id) => <Input id={id} value={f.username} autoComplete="username" onChange={set('username')} autoFocus />}</Field>
          <Field label={t('account.password')}>{(id) => <Input id={id} type="password" value={f.password} autoComplete="current-password" onChange={set('password')} />}</Field>
        </>}
        {mode === 'mag' && <>
          <Field label={t('account.mac')} hint={t('account.mac_hint')}>{(id) => <Input id={id} value={f.mac} onChange={set('mac')} placeholder="00:1A:79:12:34:56" className="font-mono" autoFocus />}</Field>
          <Field label={t('account.device_code')} hint={t('account.device_code_hint')}>{(id) => <Input id={id} value={f.code} maxLength={12} autoComplete="off" onChange={(e) => setF((x) => ({ ...x, code: portalKeyOf(e.target.value) }))} className="font-mono tracking-widest" />}</Field>
        </>}
        {captcha.widget}
        <Button type="submit" variant="primary" className="w-full" loading={login.isPending} disabled={!captcha.ready}>{t('account.login')}</Button>
        {mode === 'account' && <p className="text-center text-[13px]"><Link to="/account/forgot" className="text-text-2 hover:text-primary hover:underline">{t('account.forgot')}</Link></p>}
      </form>
    </AuthFrame>
  );
}

export function Register() {
  const { t } = useI18n();
  const qc = useQueryClient();
  const nav = useNavigate();
  const next = useNext();
  const [f, setF] = useState({ name: '', email: '', password: '', news: true });
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF((x) => ({ ...x, [k]: e.target.value }));
  const regCaptcha = useAltcha();
  const reg = useMutation({
    mutationFn: () => api('POST', '/api/account/register', { ...f, ref: storedRef() || undefined }, { altcha: regCaptcha.value }),
    onSettled: regCaptcha.reset,
    onSuccess: async () => { await qc.resetQueries({ queryKey: ['account-session'] }); nav(next, { replace: true }); },
  });
  return (
    <AuthFrame title={t('account.register_title')} sub={t('account.register_sub')}
      below={<p className="text-center text-sm text-text-2">{t('account.have_account')} <Link to={`/account?next=${encodeURIComponent(next)}`} className="font-medium text-primary hover:underline">{t('account.login')}</Link></p>}>
      <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); reg.mutate(); }}>
        {reg.error && <Alert tone="danger">{(reg.error as Error).message}</Alert>}
        <InviteNote />
        <Field label={t('account.name')}>{(id) => <Input id={id} value={f.name} autoComplete="name" onChange={set('name')} autoFocus />}</Field>
        <Field label={t('account.email_label')} required>{(id) => <Input id={id} type="email" value={f.email} autoComplete="email" onChange={set('email')} required />}</Field>
        <Field label={t('account.password')} required hint={t('account.password_rule')}>{(id) => <Input id={id} type="password" value={f.password} autoComplete="new-password" onChange={set('password')} required minLength={8} />}</Field>
        <label className="flex cursor-pointer items-start gap-2.5 text-[13px] text-text-2">
          <input type="checkbox" className="mt-0.5 size-4 accent-[var(--color-primary)]" checked={f.news} onChange={(e) => setF((x) => ({ ...x, news: e.target.checked }))} />
          <span>{t('account.news_signup')}</span>
        </label>
        {regCaptcha.widget}
        <Button type="submit" variant="primary" className="w-full" loading={reg.isPending} disabled={!regCaptcha.ready}>{t('account.register')}</Button>
      </form>
    </AuthFrame>
  );
}

export function Forgot() {
  const { t } = useI18n();
  const [email, setEmail] = useState('');
  const forgotCaptcha = useAltcha();
  const forgot = useMutation({ mutationFn: () => api('POST', '/api/account/forgot', { email }, { altcha: forgotCaptcha.value }), onSettled: forgotCaptcha.reset });
  return (
    <AuthFrame title={t('account.forgot_title')} sub={t('account.forgot_sub')}
      below={<p className="text-center text-sm"><Link to="/account" className="font-medium text-primary hover:underline">{t('account.back_to_login')}</Link></p>}>
      {forgot.isSuccess ? <Alert tone="success">{t('account.forgot_sent')}</Alert> : (
        <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); forgot.mutate(); }}>
          {forgot.error && <Alert tone="danger">{(forgot.error as Error).message}</Alert>}
          <Field label={t('account.email_label')}>{(id) => <Input id={id} type="email" value={email} onChange={(e) => setEmail(e.target.value)} autoFocus required />}</Field>
          {forgotCaptcha.widget}
          <Button type="submit" variant="primary" className="w-full" loading={forgot.isPending} disabled={!forgotCaptcha.ready}>{t('account.forgot_send')}</Button>
        </form>
      )}
    </AuthFrame>
  );
}

export function Reset() {
  const { t } = useI18n();
  const [params] = useSearchParams();
  const [password, setPassword] = useState('');
  const resetCaptcha = useAltcha();
  const reset = useMutation({ mutationFn: () => api('POST', '/api/account/reset', { token: params.get('token') ?? '', password }, { altcha: resetCaptcha.value }), onSettled: resetCaptcha.reset });
  return (
    <AuthFrame title={t('account.reset_title')}
      below={<p className="text-center text-sm"><Link to="/account" className="font-medium text-primary hover:underline">{t('account.back_to_login')}</Link></p>}>
      {reset.isSuccess ? <Alert tone="success">{t('account.reset_done')}</Alert> : (
        <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); reset.mutate(); }}>
          {reset.error && <Alert tone="danger">{(reset.error as Error).message}</Alert>}
          <Field label={t('account.new_password')} hint={t('account.password_rule')}>{(id) => <Input id={id} type="password" value={password} autoComplete="new-password" onChange={(e) => setPassword(e.target.value)} autoFocus required minLength={8} />}</Field>
          {resetCaptcha.widget}
          <Button type="submit" variant="primary" className="w-full" loading={reset.isPending} disabled={!resetCaptcha.ready}>{t('account.reset_save')}</Button>
        </form>
      )}
    </AuthFrame>
  );
}

export function Verify() {
  const { t } = useI18n();
  const [params] = useSearchParams();
  const token = params.get('token') ?? '';
  const verify = useQuery({ queryKey: ['verify', token], queryFn: () => api('POST', '/api/account/verify', { token }), retry: false });
  return (
    <AuthFrame title={t('account.verify_title')}
      below={<p className="text-center text-sm"><Link to="/account" className="font-medium text-primary hover:underline">{t('account.to_account')}</Link></p>}>
      {verify.isLoading ? <p className="text-sm text-muted">…</p>
        : verify.isError ? <Alert tone="danger">{(verify.error as Error).message}</Alert>
          : <Alert tone="success">{t('account.verify_done')}</Alert>}
    </AuthFrame>
  );
}

/** /account/unsubscribe?t=…: the newsletter's link (one more click, so link scanners do not unsubscribe anyone). */
export function Unsubscribe() {
  const { t } = useI18n();
  const [q] = useSearchParams();
  const run = useMutation({ mutationFn: () => api('POST', '/api/account/news/unsubscribe', { token: q.get('t') ?? '', n: q.get('n') ?? '' }) });
  return (
    <AuthFrame title={t('account.unsub_title')} sub={run.isSuccess ? undefined : t('account.unsub_text')}>
      {run.isSuccess ? <Alert tone="success">{t('account.unsub_done')}</Alert>
        : run.isError ? <Alert tone="danger">{t('account.unsub_bad')}</Alert>
        : <Button variant="primary" className="w-full" loading={run.isPending} onClick={() => run.mutate()}>{t('account.unsub_button')}</Button>}
    </AuthFrame>
  );
}
