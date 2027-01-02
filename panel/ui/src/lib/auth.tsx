import { createContext, useCallback, useContext, useEffect, useMemo, type ReactNode } from 'react';
import { isResellerRole } from './types';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { api, configureApi } from './api';
import { ACCESS, PANEL } from './panel';
import { getPasskey } from './passkey';
import type { Admin, AuthStatus, ResellerPermissions } from './types';
import { allows, areaOfRoute, seesRoute, type Area } from './permissions';

type LoginResult = { mfa: false } | { mfa: true; token: string };
/** The account that signed in as the current one ("sign in as"). */
export interface Impersonator { id: number; username: string; /** a team member (not an account above) */ team?: boolean }
import type { IdleInfo } from './idle';

interface AuthValue {
  admin: Admin | null;
  status: AuthStatus | undefined;
  loading: boolean;
  canWrite: boolean;
  isOwner: boolean;
  /** Operator team (owner/admin/viewer) as opposed to resellers. */
  isStaff: boolean;
  isReseller: boolean;
  hasSubs: boolean; // a reseller that may create sub-resellers
  /** Staff rights for an area (other roles: by role). */
  can: (area: Area | 'monitor' | 'self' | undefined, level: 'read' | 'write') => boolean;
  /** Whether a nav route may be shown. */
  canSee: (path: string) => boolean;
  login: (login: string, password: string, altcha?: string | null) => Promise<LoginResult>;
  verify2FA: (token: string, code: string) => Promise<void>;
  /** A passkey: the sign-in without a password, or the step after it (mfa token). */
  passkeyLogin: (mfaToken?: string) => Promise<void>;
  logout: () => Promise<void>;
  /** Set while signed in as another account. */
  impersonator: Impersonator | null;
  /** Opens the panel of a reseller account as that account. */
  impersonate: (id: number) => Promise<void>;
  /** Back to the own account (and its panel). */
  endImpersonation: () => Promise<void>;
  /** Sign-out after inactivity (null = none). */
  idle: IdleInfo | null;
  refresh: () => Promise<unknown>;
}

const AuthContext = createContext<AuthValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const qc = useQueryClient();
  const status = useQuery({ queryKey: ['auth-status'], queryFn: () => api<AuthStatus>('GET', '/api/auth/status'), staleTime: 60_000 });
  const me = useQuery({
    queryKey: ['me'],
    queryFn: () => api<{ admin: Admin; impersonator?: Impersonator; idle?: IdleInfo; api_enabled?: boolean; reseller_permissions?: ResellerPermissions; two_factor_setup?: boolean; sso_key?: { id: number; name: string } }>('GET', '/api/auth/me', undefined, { silent401: true })
      .then((r) => { qc.setQueryData(['impersonator'], r.impersonator ?? null); qc.setQueryData(['idle'], r.idle ?? null); qc.setQueryData(['api-enabled'], r.api_enabled ?? true); return r.admin && { ...r.admin, reseller_permissions: r.reseller_permissions, two_factor_setup: r.two_factor_setup, sso_session: !!r.sso_key }; })
      .catch(() => null),
    staleTime: 30_000,
  });
  const impersonator = useQuery<Impersonator | null>({ queryKey: ['impersonator'], queryFn: () => null, enabled: false, initialData: null }).data;
  const idle = useQuery<IdleInfo | null>({ queryKey: ['idle'], queryFn: () => null, enabled: false, initialData: null }).data;

  const signedOut = useCallback(() => {
    qc.setQueryData(['me'], null);
    // Drop all cached panel data so nothing leaks to the next account.
    qc.removeQueries({ predicate: (q) => !['me', 'auth-status'].includes(q.queryKey[0] as string) });
  }, [qc]);

  useEffect(() => { configureApi({ onUnauthorized: signedOut }); }, [signedOut]);

  const login = useCallback(async (loginName: string, password: string, altcha?: string | null): Promise<LoginResult> => {
    const r = await api<{ admin?: Admin; mfa_required?: boolean; mfa_token?: string }>('POST', '/api/auth/login', { login: loginName, password, access: ACCESS }, { silent401: true, altcha });
    if (r.mfa_required && r.mfa_token) return { mfa: true, token: r.mfa_token };
    qc.setQueryData(['me'], r.admin ?? null);
    qc.invalidateQueries({ queryKey: ['me'] }); // idle state of the new session
    return { mfa: false };
  }, [qc]);

  const verify2FA = useCallback(async (token: string, code: string) => {
    const r = await api<{ admin: Admin }>('POST', '/api/auth/login/2fa', { mfa_token: token, code }, { silent401: true });
    qc.setQueryData(['me'], r.admin);
  }, [qc]);

  const passkeyLogin = useCallback(async (mfaToken?: string) => {
    const b = await api<{ ceremony: string; options: Record<string, unknown> }>('POST', '/api/auth/passkeys/login/begin',
      { mode: mfaToken ? 'mfa' : 'signin', mfa_token: mfaToken, access: ACCESS }, { silent401: true });
    const credential = await getPasskey(b.options);
    const r = await api<{ admin: Admin }>('POST', '/api/auth/passkeys/login/finish', { ceremony: b.ceremony, credential }, { silent401: true });
    qc.setQueryData(['me'], r.admin);
    qc.invalidateQueries({ queryKey: ['me'] });
  }, [qc]);

  // The other panel is another page: a full load switches to it with a clean cache.
  const impersonate = useCallback(async (id: number) => {
    const r = await api<{ panel: string }>('POST', `/api/admin/accounts/${id}/impersonate`);
    window.location.assign(`${r.panel}/`);
  }, []);
  const endImpersonation = useCallback(async () => {
    const r = await api<{ panel: string }>('POST', '/api/auth/impersonate/end').catch(() => ({ panel: '' }));
    window.location.assign(`${r.panel || PANEL.base}/`);
  }, []);

  const logout = useCallback(async () => {
    if (impersonator) return endImpersonation(); // signing out of someone else's account goes back to the own one
    await api('POST', '/api/auth/logout').catch(() => {});
    signedOut();
  }, [signedOut, impersonator, endImpersonation]);

  // A session of the other panel (team account on the reseller panel or the
  // other way round) does not count here: this panel shows its sign-in.
  const signed = me.data ?? null;
  const staffAccount = !!signed && ['owner', 'admin', 'viewer', 'staff'].includes(signed.role);
  const admin = signed && staffAccount === (PANEL.kind === 'admin') ? signed : null;
  // Sign-in / sign-out changes what the status reveals (the build version is staff-only).
  useEffect(() => { qc.invalidateQueries({ queryKey: ['auth-status'] }); }, [admin?.id, qc]);
  const value = useMemo<AuthValue>(() => ({
    admin,
    status: status.data,
    loading: me.isLoading || status.isLoading,
    // Staff with custom rights: write access depends on the page's area.
    get canWrite() {
      if (!admin || admin.role === 'viewer') return false;
      return admin.role !== 'staff' || allows(admin.permissions, areaOfRoute(location.pathname), 'write');
    },
    isOwner: admin?.role === 'owner',
    isStaff: !!admin && ['owner', 'admin', 'viewer', 'staff'].includes(admin.role),
    can: (area, level) => !!admin && (admin.role !== 'staff' ? (level === 'read' || admin.role !== 'viewer') : allows(admin.permissions, area, level)),
    canSee: (path) => !admin || admin.role !== 'staff' || seesRoute(admin.permissions, path),
    isReseller: isResellerRole(admin?.role),
    // A reseller account that may create sub-resellers (its permission create_subs).
    hasSubs: isResellerRole(admin?.role) && !!admin?.reseller_permissions?.create_subs,
    login, verify2FA, passkeyLogin, logout,
    impersonator: admin ? impersonator ?? null : null, impersonate, endImpersonation,
    idle: admin ? idle ?? null : null,
    refresh: () => Promise.all([qc.invalidateQueries({ queryKey: ['me'] }), qc.invalidateQueries({ queryKey: ['auth-status'] })]),
  }), [admin, status.data, me.isLoading, status.isLoading, login, verify2FA, passkeyLogin, logout, impersonator, impersonate, endImpersonation, idle, qc]);

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth() {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth outside AuthProvider');
  return ctx;
}

/** Content of another area than its page's route (a tab of the shop page that edits the payments):
 *  canWrite inside follows that area's right. */
export function AreaScope({ area, children }: { area: Area; children: ReactNode }) {
  const auth = useAuth();
  const value = useMemo<AuthValue>(() => ({ ...auth, canWrite: auth.can(area, 'write') }), [auth, area]);
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}
