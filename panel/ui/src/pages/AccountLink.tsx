import { useState } from 'react';
import { Link } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ExternalLink, Link2, RefreshCw, ShieldCheck, ShoppingBag, Unlink, X } from 'lucide-react';
import { api, ApiError } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtRelative } from '../lib/format';
import { Alert, Badge, Button, Card, CardBody, CardGrid, CardHeader, CopyField, Skeleton, buttonClass, errorMessage, useConfirm, useToast } from '../components/ui';

// Settings › IPTV OS account (internal/hqlink, K-229 / plan 22 WP1): the owner links the panel to an
// IPTV OS account with a code (a device-code flow: the password never passes through the panel),
// sees what a linked panel sends, and unlinks it. A panel that is not linked sends nothing (K-03, K-117);
// reading this page sends nothing either.

export interface HQLinkStatus {
  configured: boolean; hq: string; panel_id?: string; linked: boolean; account?: string;
  linked_at?: string; last_report_at?: string; last_error?: string;
  pending?: { user_code: string; verification_uri: string; verification_uri_complete: string; expires_at: string };
  sends: string[];
}

/** The link's state (the owner only); polled every 3 s while a code waits for its approval. */
export function useHQLink() {
  const { isOwner } = useAuth();
  return useQuery({
    queryKey: ['hq-link'], enabled: isOwner, queryFn: () => api<HQLinkStatus>('GET', '/api/admin/hq-link'),
    refetchInterval: (q) => (q.state.data?.pending ? 3000 : false),
  });
}

const NUDGE_KEY = 'iptvos.hqlink.nudge.hidden';
const ERRORS = ['hq_unreachable', 'denied', 'expired', 'unlinked_remote', 'rate_limited', 'https_required', 'clock_skew', 'key_changed', 'failed'];

/** The address without its scheme: what the owner types or sees in the browser. */
const host = (u: string) => u.replace(/^https?:\/\//, '').replace(/\/$/, '');

export function AccountLinkSettings() {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const q = useHQLink();
  const set = (s: HQLinkStatus) => qc.setQueryData(['hq-link'], s);
  // a call to IPTV OS that failed: the status's last_error says why (shown on the card); anything else as a toast
  const fromError = (e: unknown) => { void qc.invalidateQueries({ queryKey: ['hq-link'] }); if (!(e instanceof ApiError && e.code === 'hq_link_failed')) toast(errorMessage(e), 'error'); };
  const start = useMutation({ mutationFn: () => api<HQLinkStatus>('POST', '/api/admin/hq-link/start'), onSuccess: set, onError: fromError });
  const cancel = useMutation({ mutationFn: () => api<HQLinkStatus>('POST', '/api/admin/hq-link/cancel'), onSuccess: set, onError: fromError });
  const report = useMutation({ mutationFn: () => api<HQLinkStatus>('POST', '/api/admin/hq-link/report'), onSuccess: (s) => { set(s); toast(t('admin.hql_reported')); }, onError: fromError });
  const unlink = useMutation({
    mutationFn: () => api<{ status: HQLinkStatus; reached: boolean }>('DELETE', '/api/admin/hq-link'),
    onSuccess: (r) => { set(r.status); toast(t(r.reached ? 'admin.hql_unlinked' : 'admin.hql_unlinked_local'), r.reached ? 'success' : 'error'); },
    onError: fromError,
  });
  const s = q.data;
  if (q.isLoadingError) return <Alert tone="danger">{errorMessage(q.error)}</Alert>;
  if (!s) return <Skeleton className="h-72" />;
  const err = s.last_error && ERRORS.includes(s.last_error) ? t(`admin.hql_err_${s.last_error}`) : s.last_error ? t('admin.hql_err_failed') : '';
  const askUnlink = async () => {
    if (await confirm({ title: t('admin.hql_unlink_title'), description: t('admin.hql_unlink_desc'), confirmLabel: t('admin.hql_unlink'), cancelLabel: t('admin.cancel'), danger: true })) unlink.mutate();
  };
  const minutes = s.pending ? Math.max(1, Math.round((new Date(s.pending.expires_at).getTime() - Date.now()) / 60000)) : 0;
  return (
    <CardGrid>
      <Card>
        <CardHeader icon={<Link2 />} accent="blue" title={t('admin.hql_title')} description={t('admin.hql_sub')}
          actions={s.linked ? <Badge tone="success" dot>{t('admin.hql_linked')}</Badge> : <Badge>{t('admin.hql_not_linked')}</Badge>} />
        <CardBody className="space-y-4 text-[13px]">
          {!s.configured && <Alert tone="danger">{t('admin.hql_not_configured')}</Alert>}
          {err && <Alert tone="warning">{err}</Alert>}
          {s.linked ? (
            <>
              <dl className="grid gap-4 sm:grid-cols-2">
                <div><dt className="font-medium text-text-2">{t('admin.hql_account')}</dt><dd className="mt-1 break-all text-text">{s.account}</dd></div>
                <div><dt className="font-medium text-text-2">{t('admin.hql_linked_since')}</dt><dd className="mt-1 text-text">{fmtRelative(s.linked_at, lang)}</dd></div>
                <div><dt className="font-medium text-text-2">{t('admin.hql_last_report')}</dt><dd className="mt-1 text-text">{s.last_report_at ? fmtRelative(s.last_report_at, lang) : t('admin.hql_never')}</dd></div>
                <div><dt className="font-medium text-text-2">{t('admin.hql_panel_id')}</dt><dd className="mt-1 break-all font-mono text-xs text-text">{s.panel_id}</dd></div>
              </dl>
              <div className="flex flex-wrap gap-2">
                <Button icon={<RefreshCw />} loading={report.isPending} onClick={() => report.mutate()}>{t('admin.hql_report_now')}</Button>
                <Link to="/store" className={buttonClass({ variant: 'secondary' })}><ShoppingBag className="mr-1.5" />{t('admin.nav_store')}</Link>
                <a href={`${s.hq}/marketplace/account`} target="_blank" rel="noopener noreferrer" className={buttonClass({ variant: 'secondary' })}><ExternalLink className="mr-1.5" />{t('admin.hql_open_account')}</a>
                <Button variant="danger" icon={<Unlink />} loading={unlink.isPending} onClick={askUnlink}>{t('admin.hql_unlink')}</Button>
              </div>
            </>
          ) : s.pending ? (
            <>
              <p className="text-text-2">{t('admin.hql_pending_text', { site: host(s.pending.verification_uri), n: minutes })}</p>
              <CopyField label={t('admin.hql_code')} value={s.pending.user_code} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />
              {s.panel_id && <p className="text-muted">{t('admin.hql_compare_id')} <span className="font-mono text-xs text-text">{s.panel_id}</span></p>}
              <div className="flex flex-wrap gap-2">
                <a href={s.pending.verification_uri_complete} target="_blank" rel="noopener noreferrer" className={buttonClass({ variant: 'primary' })}><ExternalLink className="mr-1.5" />{t('admin.hql_open_site')}</a>
                <Button icon={<X />} loading={cancel.isPending} onClick={() => cancel.mutate()}>{t('admin.cancel')}</Button>
              </div>
              <p className="text-muted">{t('admin.hql_waiting')}</p>
            </>
          ) : (
            <>
              <p className="text-text-2">{t('admin.hql_intro')}</p>
              <p className="text-text-2">{t('admin.hql_how')}</p>
              <div>
                <Button variant="primary" icon={<Link2 />} loading={start.isPending} disabled={!s.configured} onClick={() => start.mutate()}>{t('admin.hql_link')}</Button>
              </div>
            </>
          )}
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<ShieldCheck />} accent="green" title={t('admin.hql_sends_title')} description={t('admin.hql_sends_sub')} />
        <CardBody className="space-y-4 text-[13px]">
          <ul className="space-y-2">
            {(['panel_id', 'version', 'modules', 'lines', 'resellers', 'stream_servers', 'viewers'] as const).map((k) => (
              <li key={k} className="flex gap-2"><span className="w-40 shrink-0 font-medium text-text">{t(`admin.hql_f_${k}`)}</span><span className="text-text-2">{t(`admin.hql_f_${k}_desc`)}</span></li>
            ))}
          </ul>
          <p className="border-t border-border pt-4 text-text-2">{t('admin.hql_never_sent')}</p>
          <p className="text-muted">{t('admin.hql_when')}</p>
        </CardBody>
      </Card>
    </CardGrid>
  );
}

/** The dashboard's way to the link right after the installation (K-138): the owner of a panel not linked. */
export function AccountLinkNudge({ className }: { className?: string }) {
  const { t } = useI18n();
  const s = useHQLink().data;
  const [hidden, setHidden] = useState(() => { try { return localStorage.getItem(NUDGE_KEY) === '1'; } catch { return false; } });
  if (!s || s.linked || !s.configured || hidden) return null;
  const hide = () => { try { localStorage.setItem(NUDGE_KEY, '1'); } catch { /* private mode: hidden until the page is loaded again */ } setHidden(true); };
  return (
    <Alert tone="info" className={className} title={t('admin.hql_nudge_title')}
      action={<div className="flex items-center gap-2"><Link to="/settings#account" className={buttonClass({ variant: 'primary', size: 'sm' })}><Link2 className="mr-1.5" />{t('admin.hql_link')}</Link>
        <Button variant="ghost" size="icon-sm" icon={<X />} aria-label={t('admin.hql_nudge_hide')} title={t('admin.hql_nudge_hide')} onClick={hide} /></div>}>
      {t('admin.hql_nudge_text')}
    </Alert>
  );
}
