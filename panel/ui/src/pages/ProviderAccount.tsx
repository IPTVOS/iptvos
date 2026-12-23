import { useQuery, useQueryClient } from '@tanstack/react-query';
import { CircleAlert, RefreshCw, TriangleAlert, UserCheck } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtDate, fmtRelative } from '../lib/format';
import type { ProviderAccount, ProviderAccountInfo } from '../lib/types';
import { Badge, Button, Card, CardBody, CardHeader, Meter, cn } from '../components/ui';

/** State of a provider line as its own Xtream Codes / XUI panel reports it (live check). */


const critical = new Set(['auth_failed', 'expired', 'not_active', 'unreachable']);

/** The stored account (provider row) in the shape of the live check, for the list before the check answered. */
export function storedAccount(a: ProviderAccount | undefined): ProviderAccountInfo | undefined {
  if (!a?.supported || !a.checked_at) return undefined;
  const warnings: string[] = [];
  if (a.error) warnings.push('unreachable');
  else if (!a.auth) warnings.push('auth_failed');
  else {
    if (a.status && a.status.toLowerCase() !== 'active') warnings.push('not_active');
    const d = daysLeft(a.exp_date);
    if (d !== null) { if (d < 0) warnings.push('expired'); else if (d < 1) warnings.push('expires_tomorrow'); else if (d < 7) warnings.push('expires_soon'); }
    if (a.max_connections > 0 && a.active_cons >= a.max_connections) warnings.push('full');
  }
  return {
    supported: true, auth: a.auth, status: a.status, exp_date: a.exp_date, is_trial: a.is_trial,
    active: a.active_cons, max: a.max_connections, running: 0, checked_at: a.checked_at, error: a.error || undefined, warnings,
  };
}

/** Days until the date (fractional; negative when past), null without a date. */
export function daysLeft(iso: string | null | undefined): number | null {
  if (!iso) return null;
  return (new Date(iso).getTime() - Date.now()) / 86_400_000;
}

/** "Unlimited", or the date with "in N days"; amber under 7 days, red once expired. */
export function Expiry({ a, long }: { a: ProviderAccountInfo; long?: boolean }) {
  const { t, lang } = useI18n();
  if (!a.auth) return null;
  const d = daysLeft(a.exp_date);
  if (d === null) return <span className={cn('text-xs', long ? 'font-medium text-text' : 'text-muted')}>{t('admin.pacc_unlimited')}</span>;
  const days = Math.ceil(d);
  const tone = d < 0 ? 'text-danger' : d < 7 ? 'text-warning' : 'text-muted';
  const when = d < 0 ? t('admin.pacc_expired') : days <= 1 ? t('admin.pacc_in_day') : t('admin.pacc_in_days', { n: days });
  return (
    <span className={cn('text-xs', tone, long && 'font-medium')} title={fmtDate(a.exp_date, lang)}>
      {long ? fmtDate(a.exp_date, lang) : t('admin.pacc_until', { date: fmtDate(a.exp_date, lang) })} · {when}
      {a.is_trial && ` · ${t('admin.trial')}`}
    </span>
  );
}

/** Compact cell for the providers list: status, expiry and live connections. */
export function AccountCell({ a, stored, noExpiry }: { a?: ProviderAccountInfo; stored?: ProviderAccount; noExpiry?: boolean }) {
  const { t } = useI18n();
  const info = a ?? storedAccount(stored);
  if (!info) {
    if (stored && !stored.supported) return <span className="text-xs text-muted">{t('admin.pacc_not_xc')}</span>;
    return <span className="text-muted">…</span>;
  }
  if (!info.supported) return <span className="text-xs text-muted">{t('admin.pacc_not_xc')}</span>;
  const bad = info.warnings.some((w) => critical.has(w));
  const full = info.warnings.includes('full');
  return (
    <div className="min-w-0 space-y-0.5">
      <div className="flex flex-wrap items-center gap-1.5">
        <Badge tone={bad ? 'danger' : info.warnings.length ? 'warning' : 'success'} dot>
          {info.error ? t('admin.pacc_unreachable') : !info.auth ? t('admin.pacc_auth_failed') : info.status || 'Active'}
        </Badge>
        {info.auth && (
          <span className={cn('tabular flex items-center gap-1 text-xs', full ? 'text-warning' : 'text-text-2')} title={full ? t('admin.pacc_full_hint') : t('admin.pacc_theirs')}>
            {full && <TriangleAlert className="size-3" />}
            {t('admin.pacc_live', { active: info.active, max: info.max || '∞' })}
          </span>
        )}
      </div>
      {!noExpiry && <Expiry a={info} />}
      {info.warnings.filter((w) => !critical.has(w) && w !== 'full' && !w.startsWith('expires')).map((w) => (
        <div key={w} className="flex items-center gap-1 text-xs text-warning"><CircleAlert className="size-3" />{t(`admin.pacc_w_${w}`)}</div>
      ))}
    </div>
  );
}

/** Card on the provider page with the full account state and a refresh. */
export function AccountCard({ providerId, ourLimit, stored }: { providerId: number; ourLimit: number; stored?: ProviderAccount }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const acc = useQuery({
    queryKey: ['provider-account', providerId],
    queryFn: () => api<ProviderAccountInfo>('GET', `/api/admin/providers/${providerId}/account`),
    refetchInterval: 60_000,
  });
  const refresh = async () => {
    const a = await api<ProviderAccountInfo>('GET', `/api/admin/providers/${providerId}/account?refresh=1`);
    qc.setQueryData(['provider-account', providerId], a);
    qc.invalidateQueries({ queryKey: ['provider-accounts'] });
    qc.invalidateQueries({ queryKey: ['providers'] });
  };
  const a = acc.data ?? storedAccount(stored);
  if (!a || !a.supported) return null;
  const full = a.warnings.includes('full');
  return (
    <Card className="mb-4">
      <CardHeader icon={<UserCheck />} title={t('admin.pacc_title')} description={t('admin.pacc_sub')}
        actions={<Button size="sm" variant="ghost" icon={<RefreshCw />} loading={acc.isFetching} onClick={refresh}>{t('admin.pacc_refresh')}</Button>} />
      <CardBody className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <div>
          <div className="text-xs text-muted">{t('admin.col_status')}</div>
          <div className="mt-1"><AccountCell a={{ ...a, warnings: a.warnings.filter((w) => critical.has(w)) }} noExpiry /></div>
        </div>
        <div>
          <div className="text-xs text-muted">{t('admin.col_expires')}</div>
          <div className="mt-1"><Expiry a={a} long /></div>
        </div>
        <div>
          <div className="text-xs text-muted">{t('admin.pacc_connections')}</div>
          <div className="mt-1"><Meter value={a.active} max={a.max} label={`${a.active} / ${a.max || '∞'}`} /></div>
          <div className={cn('flex items-center gap-1 text-xs', full ? 'text-warning' : 'text-muted')}>
            {full && <TriangleAlert className="size-3" />}{full ? t('admin.pacc_full_hint') : t('admin.pacc_ours', { n: a.running })}
          </div>
        </div>
        <div>
          <div className="text-xs text-muted">{t('admin.pacc_checked')}</div>
          <div className="mt-1 text-text-2">{fmtRelative(a.checked_at, lang)}</div>
          <div className="text-xs text-muted">{t('admin.pacc_limit_auto', { n: ourLimit || '∞' })}</div>
        </div>
        {a.warnings.filter((w) => !critical.has(w)).length > 0 && (
          <div className="col-span-full flex flex-wrap gap-2">
            {a.warnings.filter((w) => !critical.has(w)).map((w) => <Badge key={w} tone="warning">{t(`admin.pacc_w_${w}`)}</Badge>)}
          </div>
        )}
      </CardBody>
    </Card>
  );
}
