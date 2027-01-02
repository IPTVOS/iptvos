import { isResellerRole } from '../lib/types';
import { useEffect, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Copy, Download, Fingerprint, KeyRound, LogOut, ShieldCheck, ShieldOff, Smartphone, UserRound, Building2, Coins } from 'lucide-react';
import { PasskeysDrawer } from './Passkeys';
import { useAuth } from '../lib/auth';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { BrandingCard } from './BrandingCard';
import { AccessTextCard } from './AccessText';
import { MyDomainCard, MY_DOMAIN_KEY } from './MyDomainCard';
import { InheritedBrand } from './InheritedBrand';
import { MyPlanCard } from './Plans';
import { useAccount, useCreditLog } from '../lib/queries';
import { CreditLogList } from './AccountsPage';
import { ApiKeysCard } from './ApiKeys';
import { WebhooksCard } from './WebhooksCard';
import { fmtDate, fmtRelative, formatLocale } from '../lib/format';
import {
  Alert, Avatar, Badge, Button, Card, CardActions, CardBody, CardHeader, CodeInput, Modal, Field, Input, PageHeader, PasswordInput, QRCode, Select,
  useConfirm, useToast,
} from '../components/ui';
import { useCopy } from '../components/useCopy';

export function AccountPage() {
  const { t, lang, supported, languageName, setLang } = useI18n();
  const { admin, impersonator } = useAuth();
  const account = useAccount();
  const toast = useToast();
  const confirm = useConfirm();
  const [username, setUsername] = useState(admin?.username ?? '');
  const [email, setEmail] = useState(admin?.email ?? '');
  const [emailPw, setEmailPw] = useState(''); // a new username or e-mail address needs the password
  const [pwOpen, setPwOpen] = useState(false);
  const [totpOpen, setTotpOpen] = useState(false);
  const [passkeysOpen, setPasskeysOpen] = useState(false);
  const [codes, setCodes] = useState<string[] | null>(null);
  const [passwordPrompt, setPasswordPrompt] = useState<null | 'disable' | 'codes'>(null);

  if (!admin) return null;
  const nameChanged = username.trim() !== admin.username, emailChanged = email.trim() !== admin.email;

  const saveProfile = async (field: 'username' | 'email') => {
    try {
      const body = field === 'username' ? { username: username.trim() } : { email: email.trim() };
      await account.mutateAsync({ path: 'me', method: 'PATCH', body: { ...body, current_password: emailPw } });
      if (!(field === 'username' ? emailChanged : nameChanged)) setEmailPw('');
      toast(t('admin.saved'));
    } catch (e) { toast((e as Error).message, 'error'); }
  };

  const changeLang = async (code: string) => {
    setLang(code);
    await account.mutateAsync({ path: 'me', method: 'PATCH', body: { lang_preference: code } }).catch(() => {});
  };

  const revokeOthers = async () => {
    const ok = await confirm({ title: t('admin.revoke_others'), description: t('admin.revoke_others_desc'), confirmLabel: t('admin.revoke_others'), cancelLabel: t('admin.cancel') });
    if (!ok) return;
    try { await account.mutateAsync({ path: 'sessions/revoke-others' }); toast(t('admin.revoked_others')); } catch (e) { toast((e as Error).message, 'error'); }
  };

  return (
    <>
      <PageHeader title={t('admin.account_title')} description={t('admin.account_sub')} />
      <div className="grid gap-5 xl:grid-cols-[1fr_1fr]">
        <Card>
          <CardHeader icon={<UserRound />} title={t('admin.profile')} />
          <CardBody className="space-y-5">
            <div className="flex items-center gap-3">
              <Avatar name={admin.username} size={44} />
              <div>
                <div className="font-semibold">{admin.username}</div>
                <div className="flex items-center gap-2 text-[13px] text-muted">
                  <Badge tone={admin.role === 'owner' ? 'info' : 'neutral'}>{t(`admin.role_${admin.role}`)}</Badge>
                  {admin.last_login_at && <span>{t('admin.last_login')}: {fmtRelative(admin.last_login_at, lang)}</span>}
                </div>
              </div>
            </div>
            <Field label={t('admin.f_username')} hint={t('admin.username_email_hint')}>
              {(id) => (
                <div className="flex gap-2">
                  <div className="flex-1"><Input id={id} value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" autoCapitalize="none" spellCheck={false} maxLength={32} /></div>
                  <Button onClick={() => saveProfile('username')} loading={account.isPending} disabled={!nameChanged || !emailPw}>{t('admin.save')}</Button>
                </div>
              )}
            </Field>
            <Field label={t('admin.f_email')}>
              {(id) => (
                <div className="flex gap-2">
                  <div className="flex-1"><Input id={id} type="email" value={email} onChange={(e) => setEmail(e.target.value)} /></div>
                  <Button onClick={() => saveProfile('email')} loading={account.isPending} disabled={!emailChanged || !emailPw}>{t('admin.save')}</Button>
                </div>
              )}
            </Field>
            {(nameChanged || emailChanged) && (
              <Field label={t('admin.current_password')} hint={t(nameChanged ? 'admin.username_change_password' : 'admin.email_change_password')}>
                {(id) => <PasswordInput id={id} value={emailPw} onChange={setEmailPw} autoComplete="current-password" showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
              </Field>
            )}
            <Field label={t('admin.f_language')} hint={t('admin.lang_hint')}>
              {(id) => (
                <Select id={id} value={lang} onChange={(e) => changeLang(e.target.value)}>
                  {supported.map((c) => <option key={c} value={c}>{languageName(c)}</option>)}
                </Select>
              )}
            </Field>
            <p className="text-xs text-muted">{t('admin.member_since', { date: fmtDate(admin.created_at, lang) })}</p>
          </CardBody>
        </Card>

        <Card>
          <CardHeader icon={<ShieldCheck />} title={t('admin.security')} />
          {impersonator ? <CardBody><Alert tone="info">{t('admin.impersonating_security')}</Alert></CardBody> : (
          <div className="divide-y divide-border">
            <Row icon={<KeyRound />} title={t('admin.f_password')} desc={t('admin.password_desc')}
              action={<Button onClick={() => setPwOpen(true)}>{t('admin.change_password')}</Button>} />
            <Row
              icon={admin.totp_enabled ? <ShieldCheck className="text-success" /> : <Smartphone />}
              title={<span className="flex items-center gap-2">{t('admin.twofa')}{admin.totp_enabled ? <Badge tone="success" dot>{t('admin.enabled')}</Badge> : <Badge tone="warning">{t('admin.off')}</Badge>}</span>}
              desc={admin.totp_enabled ? t('admin.twofa_on_desc', { n: admin.recovery_codes_left }) : t('admin.twofa_off_desc')}
              action={admin.totp_enabled ? (
                <div className="flex flex-wrap justify-end gap-2">
                  <Button onClick={() => setPasswordPrompt('codes')}>{t('admin.new_recovery_codes')}</Button>
                  <Button variant="danger-ghost" icon={<ShieldOff />} onClick={() => setPasswordPrompt('disable')}>{t('admin.disable')}</Button>
                </div>
              ) : <Button variant="primary" onClick={() => setTotpOpen(true)}>{t('admin.enable_2fa')}</Button>}
            />
            <Row icon={<Fingerprint className={admin.passkeys ? 'text-success' : undefined} />}
              title={<span className="flex items-center gap-2">{t('admin.passkeys')}{admin.passkeys ? <Badge tone="success" dot>{admin.passkeys}</Badge> : null}</span>}
              desc={admin.passkeys ? t('admin.passkeys_on_desc', { n: admin.passkeys }) : t('admin.passkeys_off_desc')}
              action={<Button onClick={() => setPasskeysOpen(true)}>{t('admin.passkeys_manage')}</Button>} />
            <Row icon={<LogOut />} title={t('admin.sessions')} desc={t('admin.sessions_desc')}
              action={<Button onClick={revokeOthers}>{t('admin.revoke_others')}</Button>} />
          </div>
          )}
        </Card>
      </div>

      {isResellerRole(admin.role) && <ResellerCard />}
      {!impersonator && <ApiKeysCard />}
      <div className="mt-5"><WebhooksCard /></div>

      {pwOpen && <ChangePasswordDrawer onClose={() => setPwOpen(false)} />}
      {totpOpen && <TotpDrawer onClose={() => setTotpOpen(false)} onCodes={setCodes} />}
      {passkeysOpen && <PasskeysDrawer onClose={() => setPasskeysOpen(false)} onCodes={setCodes} />}
      {passwordPrompt && (
        <PasswordPromptDrawer
          mode={passwordPrompt}
          onClose={() => setPasswordPrompt(null)}
          onCodes={(c) => { setPasswordPrompt(null); setCodes(c); }}
        />
      )}
      {codes && <RecoveryCodesDrawer codes={codes} onClose={() => setCodes(null)} />}
    </>
  );
}

function Row({ icon, title, desc, action }: { icon: React.ReactNode; title: React.ReactNode; desc: React.ReactNode; action: React.ReactNode }) {
  return (
    <div className="flex flex-wrap items-center gap-4 px-5 py-4">
      <div className="flex size-9 shrink-0 items-center justify-center rounded-md bg-surface-3 text-text-2 [&_svg]:size-4">{icon}</div>
      <div className="min-w-48 flex-1">
        <div className="text-sm font-medium">{title}</div>
        <div className="mt-0.5 text-[13px] text-muted">{desc}</div>
      </div>
      <div className="shrink-0">{action}</div>
    </div>
  );
}

function strengthLabels(t: (k: string) => string) {
  return [t('admin.pw_weak'), t('admin.pw_weak'), t('admin.pw_fair'), t('admin.pw_good'), t('admin.pw_strong')];
}

function ChangePasswordDrawer({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const account = useAccount();
  const toast = useToast();
  const [cur, setCur] = useState('');
  const [pw, setPw] = useState('');
  const [pw2, setPw2] = useState('');
  const [error, setError] = useState<string | null>(null);

  const submit = async () => {
    if (pw !== pw2) { setError(t('admin.pw_mismatch')); return; }
    try {
      await account.mutateAsync({ path: 'password', body: { current_password: cur, new_password: pw } });
      toast(t('admin.pw_changed'));
      onClose();
    } catch (e) { setError((e as Error).message); }
  };
  return (
    <Modal open onClose={onClose} onSubmit={submit} title={t('admin.change_password')} description={t('admin.pw_change_desc')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" loading={account.isPending} disabled={!cur || pw.length < 10}>{t('admin.save')}</Button></>}>
      {error && <Alert tone="danger">{error}</Alert>}
      <input type="text" autoComplete="username" hidden readOnly />
      <Field label={t('admin.current_password')}>{(id) => <PasswordInput id={id} value={cur} onChange={setCur} showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}</Field>
      <Field label={t('admin.new_password')} hint={t('admin.pw_rules')}>
        {(id) => <PasswordInput id={id} value={pw} onChange={setPw} autoComplete="new-password" strength strengthLabels={strengthLabels(t)} showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
      </Field>
      <Field label={t('admin.repeat_password')}>
        {(id) => <PasswordInput id={id} value={pw2} onChange={setPw2} autoComplete="new-password" invalid={!!pw2 && pw !== pw2} showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
      </Field>
    </Modal>
  );
}

export function TotpDrawer({ onClose, onCodes }: { onClose: () => void; onCodes: (c: string[]) => void }) {
  const { t } = useI18n();
  const account = useAccount();
  const toast = useToast();
  const [setup, setSetup] = useState<{ secret: string; otpauth_url: string } | null>(null);
  const [code, setCode] = useState('');
  const [error, setError] = useState<string | null>(null);
  const started = useRef(false);

  // Request a fresh pending secret once when the drawer opens.
  useEffect(() => {
    if (started.current) return;
    started.current = true;
    api<{ secret: string; otpauth_url: string }>('POST', '/api/auth/2fa/setup')
      .then(setSetup)
      .catch((e) => setError((e as Error).message));
  }, []);

  const submit = async () => {
    try {
      const r = await account.mutateAsync({ path: '2fa/enable', body: { code } });
      toast(t('admin.twofa_enabled'));
      onClose();
      onCodes(r.recovery_codes as string[]);
    } catch (e) { setError((e as Error).message); setCode(''); }
  };

  const grouped = setup?.secret.match(/.{1,4}/g)?.join(' ');
  return (
    <Modal open onClose={onClose} onSubmit={submit} title={t('admin.enable_2fa')} description={t('admin.twofa_setup_desc')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" loading={account.isPending} disabled={code.length !== 6}>{t('admin.activate')}</Button></>}>
      {error && <Alert tone="danger">{error}</Alert>}
      <ol className="space-y-5">
        <li>
          <p className="text-sm font-medium">1. {t('admin.twofa_step1')}</p>
          <p className="mt-0.5 text-[13px] text-muted">{t('admin.twofa_step1_desc')}</p>
        </li>
        <li>
          <p className="text-sm font-medium">2. {t('admin.twofa_step2')}</p>
          <div className="mt-3 flex flex-col items-center gap-3">
            {setup ? <QRCode value={setup.otpauth_url} label={t('admin.twofa_step2')} /> : <div className="size-44 animate-pulse rounded-md bg-surface-3" />}
            {grouped && (
              <div className="w-full text-center">
                <p className="text-xs text-muted">{t('admin.twofa_manual')}</p>
                <code className="mt-1 inline-block rounded bg-surface-3 px-2 py-1 text-[13px] tracking-wider select-all">{grouped}</code>
              </div>
            )}
          </div>
        </li>
        <li>
          <p className="mb-2 text-sm font-medium">3. {t('admin.twofa_step3')}</p>
          <CodeInput value={code} onChange={setCode} invalid={!!error} label={t('admin.mfa_code')} />
        </li>
      </ol>
    </Modal>
  );
}

function PasswordPromptDrawer({ mode, onClose, onCodes }: { mode: 'disable' | 'codes'; onClose: () => void; onCodes: (c: string[]) => void }) {
  const { t } = useI18n();
  const account = useAccount();
  const toast = useToast();
  const [pw, setPw] = useState('');
  const [error, setError] = useState<string | null>(null);
  const submit = async () => {
    try {
      if (mode === 'disable') {
        await account.mutateAsync({ path: '2fa/disable', body: { password: pw } });
        toast(t('admin.twofa_disabled'));
        onClose();
      } else {
        const r = await account.mutateAsync({ path: '2fa/recovery-codes', body: { password: pw } });
        onCodes(r.recovery_codes as string[]);
      }
    } catch (e) { setError((e as Error).message); }
  };
  return (
    <Modal open onClose={onClose} onSubmit={submit}
      title={t(mode === 'disable' ? 'admin.disable_2fa' : 'admin.new_recovery_codes')}
      description={t(mode === 'disable' ? 'admin.disable_2fa_desc' : 'admin.new_codes_desc')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button>
        <Button type="submit" variant={mode === 'disable' ? 'danger' : 'primary'} loading={account.isPending} disabled={!pw}>{t('admin.confirm')}</Button></>}>
      {error && <Alert tone="danger">{error}</Alert>}
      <input type="text" autoComplete="username" hidden readOnly />
      <Field label={t('admin.current_password')}>{(id) => <PasswordInput id={id} value={pw} onChange={setPw} autoFocus showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}</Field>
    </Modal>
  );
}

export function RecoveryCodesDrawer({ codes, onClose }: { codes: string[]; onClose: () => void }) {
  const { t } = useI18n();
  const text = codes.join('\n');
  const copy = useCopy();
  const download = () => {
    const a = document.createElement('a');
    a.href = URL.createObjectURL(new Blob([`IPTVOS recovery codes\n\n${text}\n`], { type: 'text/plain' }));
    a.download = 'iptvos-recovery-codes.txt';
    a.click();
    URL.revokeObjectURL(a.href);
  };
  return (
    <Modal open onClose={onClose} title={t('admin.recovery_codes')} description={t('admin.recovery_codes_desc')}
      footer={<Button variant="primary" onClick={onClose}>{t('admin.saved_codes')}</Button>}>
      <Alert tone="warning">{t('admin.recovery_codes_once')}</Alert>
      <div className="grid grid-cols-2 gap-2 rounded-md border border-border bg-surface-2 p-4 font-mono text-sm">
        {codes.map((c) => <span key={c} className="tabular select-all">{c}</span>)}
      </div>
      <div className="flex gap-2">
        <Button icon={<Copy />} onClick={() => copy(text)}>{t('admin.copy')}</Button>
        <Button icon={<Download />} onClick={download}>{t('admin.download')}</Button>
      </div>
    </Modal>
  );
}

/** Business settings for resellers: company, DNS for their lines, credits. */
function ResellerCard() {
  const { t, lang } = useI18n();
  const { admin } = useAuth();
  const account = useAccount();
  const log = useCreditLog('me');
  const toast = useToast();
  const qc = useQueryClient();
  const [company, setCompany] = useState(admin?.company ?? '');
  const [dns, setDns] = useState(admin?.dns ?? '');
  // Without the right to brand itself, the domain comes from the account above.
  const isSub = !admin?.brand_allowed;

  const save = async () => {
    try {
      await account.mutateAsync({ path: 'me', method: 'PATCH', body: isSub ? { company } : { company, dns: dns.trim() } });
      void qc.invalidateQueries({ queryKey: MY_DOMAIN_KEY });
      toast(t('admin.saved'));
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  return (
    <div className="mt-5 grid gap-5 xl:grid-cols-[1fr_1fr]">
      <Card>
        <CardHeader icon={<Building2 />} title={t('admin.business')} description={t('admin.business_sub')} />
        <CardBody className="space-y-4">
          <Field label={t('admin.company')}>{(id) => <Input id={id} value={company} onChange={(e) => setCompany(e.target.value)} />}</Field>
          {isSub
            ? <Alert>{t('admin.dns_inherited_note')}</Alert>
            : <Field label="DNS" hint={t('admin.dns_hint')}>{(id) => <Input id={id} type="url" value={dns} onChange={(e) => setDns(e.target.value)} placeholder="http://tv.example.com" className="font-mono text-[13px]" />}</Field>}
        </CardBody>
        <CardActions><Button variant="primary" onClick={save} loading={account.isPending}>{t('admin.save')}</Button></CardActions>
      </Card>
      <Card>
        <CardHeader icon={<Coins />} title={t('admin.col_credits')} actions={<span className="tabular text-xl font-semibold">{(log.data?.credits ?? admin?.credits ?? 0).toLocaleString(formatLocale())}</span>} />
        <CardBody><CreditLogList entries={log.data?.log ?? []} lang={lang} /></CardBody>
      </Card>
      <MyPlanCard />
      {admin && (admin.brand_allowed ? <BrandingCard account={admin} accountId={null} /> : <InheritedBrand accountId={null} />)}
      {!isSub && <MyDomainCard />}
      <AccessTextCard className="xl:col-span-2" />
    </div>
  );
}
