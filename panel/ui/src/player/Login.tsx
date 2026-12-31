import { useState } from 'react';
import { ChevronDown, LogIn, X } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { BrandMark } from '../components/BrandMark';
import { Alert, Button, Field, Input, cn } from '../components/ui';
import { PanelError, XC, accountKey, forgetAccount, savedAccounts, type Account, type UserInfo } from './api';
import { LanguageMenu } from '../components/LanguageMenu';

/** The panel answered and does not let the line in (an outage is no answer). */
export class Refused extends Error {
  /** The line signed in right but may not be used (expired, banned, not from this address or app). */
  readonly known: boolean;
  constructor(message = '', status = '') { super(message); this.known = ['Active', 'Expired', 'Banned'].includes(status); }
}

/** Why a sign-in failed, when the panel says so itself (address blocked, too many requests …): '' = it was not reached. */
export const panelSays = (e: unknown) => (e instanceof PanelError && (e.status === 403 || e.status === 429) ? e.text : '');

export async function signIn(acc: Account, lang: string): Promise<UserInfo> {
  const r = await new XC(acc).login(lang);
  if (!r.user_info || r.user_info.auth !== 1) throw new Refused(r.user_info?.message, r.user_info?.status);
  return { ...r.user_info, playlist_url_style: r.server_info?.playlist_url_style };
}

export function Login({ onLogin, error: initialError }: { onLogin: (a: Account, info: UserInfo, remember: boolean) => void; error?: string }) {
  const { t, lang } = useI18n();
  const [saved, setSaved] = useState(savedAccounts);
  const [server, setServer] = useState(location.origin);
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [remember, setRemember] = useState(true);
  const [advanced, setAdvanced] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const [failed, setError] = useState<string | null>(null);
  const error = failed ?? initialError;

  const attempt = async (acc: Account, rem: boolean) => {
    setBusy(accountKey(acc));
    setError('');
    try {
      const info = await signIn(acc, lang);
      onLogin(acc, info, rem);
    } catch (e) {
      setError(e instanceof Refused ? e.message || t('ui.login_failed') : panelSays(e) || t('error.panel_unreachable'));
    } finally {
      setBusy(null);
    }
  };

  return (
    <div className="flex min-h-full items-center justify-center bg-bg p-4">
      <div className="w-full max-w-sm space-y-4">
        <div className="flex items-center justify-center gap-2.5 text-text">
          <BrandMark size="lg" suffix={<span className="text-xl font-normal text-muted">Player</span>} />
        </div>

        {saved.length > 0 && (
          <div className="rounded-xl border border-border bg-surface p-2">
            <p className="px-2 pt-1 pb-2 text-xs font-medium text-muted">{t('ui.saved_logins')}</p>
            {saved.map((a) => (
              <div key={accountKey(a)} className="group flex items-center gap-1">
                <button type="button" disabled={!!busy} onClick={() => attempt(a, true)}
                  className="flex min-w-0 flex-1 items-center gap-3 rounded-lg px-2 py-2 text-left hover:bg-surface-2 disabled:opacity-60">
                  <span className="flex size-8 shrink-0 items-center justify-center rounded-full bg-primary-soft text-sm font-semibold text-primary uppercase">{a.username.slice(0, 2)}</span>
                  <span className="min-w-0">
                    <span className="block truncate text-sm font-medium text-text">{a.username}</span>
                    <span className="block truncate text-xs text-muted">{a.server.replace(/^https?:\/\//, '')}</span>
                  </span>
                  {busy === accountKey(a) && <span className="ml-auto size-4 animate-spin rounded-full border-2 border-border border-t-primary" />}
                </button>
                <button type="button" aria-label={t('ui.forget_login')} title={t('ui.forget_login')}
                  onClick={() => { forgetAccount(a); setSaved(savedAccounts()); }}
                  className="rounded-md p-1.5 text-muted opacity-0 group-hover:opacity-100 hover:bg-surface-2 hover:text-danger focus:opacity-100"><X className="size-4" /></button>
              </div>
            ))}
          </div>
        )}

        <form className="space-y-4 rounded-xl border border-border bg-surface p-5" autoComplete="on"
          onSubmit={(e) => { e.preventDefault(); attempt({ server: server.replace(/\/+$/, ''), username: username.trim(), password }, remember); }}>
          <div>
            <h1 className="text-base font-semibold text-text">{saved.length ? t('ui.other_login') : t('ui.login_title')}</h1>
            <p className="text-[13px] text-muted">{t('ui.login_sub')}</p>
          </div>
          {error && <Alert tone="danger">{error}</Alert>}
          <Field label={t('ui.username')}>{(id) => <Input id={id} value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" required autoFocus={!saved.length} />}</Field>
          <Field label={t('ui.password')}>{(id) => <Input id={id} type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" required />}</Field>
          <button type="button" onClick={() => setAdvanced((a) => !a)} className="flex items-center gap-1 text-xs text-muted hover:text-text">
            <ChevronDown className={cn('size-3.5 transition-transform', advanced && 'rotate-180')} />{t('ui.server')}: {server.replace(/^https?:\/\//, '')}
          </button>
          {advanced && <Field label={t('ui.server')} hint={t('ui.server_hint')}>{(id) => <Input id={id} value={server} onChange={(e) => setServer(e.target.value)} required />}</Field>}
          <label className="flex cursor-pointer items-start gap-2.5 text-sm text-text">
            <input type="checkbox" checked={remember} onChange={(e) => setRemember(e.target.checked)} className="mt-0.5 size-4 accent-[var(--primary)]" />
            <span>{t('ui.remember')}<span className="block text-xs text-muted">{t('ui.remember_hint')}</span></span>
          </label>
          <Button type="submit" variant="primary" className="w-full" icon={<LogIn />} loading={!!busy && busy === `${server.replace(/\/+$/, '')}|${username.trim()}`}>{t('ui.login')}</Button>
        </form>

        <div className="flex justify-center"><LanguageMenu /></div>
      </div>
    </div>
  );
}
