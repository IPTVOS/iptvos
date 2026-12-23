import { Link } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowRightLeft, Check, ExternalLink, Layers, Link2, PackageCheck, RefreshCw, ShoppingBag, Sparkles } from 'lucide-react';
import { api, ApiError } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtDate, fmtRelative, money } from '../lib/format';
import { actionState, buyURL, liveSub, modulePage, moduleState, moduleText, quotaPairs, reachNotice, runningHere, unlistedPauses, stateBadge, storeSummary, type ModuleState, type StoreModule, type StorePageData, type StoreSub } from '../lib/store';
import { Alert, Badge, Button, Card, CardBody, CardHeader, EmptyState, PageHeader, PageSkeleton, StatCard, StatusDot, buttonClass, errorMessage, useConfirm, useToast } from '../components/ui';

// Settings › IPTV OS store (internal/admin/store.go, K-229 / plan 22 WP4): the paid modules IPTV OS offers this
// panel, what runs here, the free trial and moving a module here. A panel that is not linked asks IPTV OS nothing
// (K-03, K-117): the page then only explains and leads to the link. Buying is on iptv-os.com (K-112): "Buy" opens
// the account's checkout; the panel never takes a payment. Prices and texts are IPTV OS's (K-47); the page writes
// no feature of its own.

const KEY = ['store'];
/** HQ's refusals the page explains in its own words (internal/vendor/modules.go); anything else is "failed". */
const CODES = ['trial_used', 'trial_used_panel', 'unverified', 'already', 'no_trial', 'not_found', 'other_panel', 'moved_recently', 'taken',
  'not_active', 'trial', 'trial_email', 'paused', 'rate_limited', 'hq_unreachable', 'not_linked', 'bad_panel'];

export function StorePage() {
  const { t, lang } = useI18n();
  const { isOwner } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  // one request to IPTV OS per visit (linked panels only); no refetch on focus: the page has its own Refresh
  const q = useQuery({ queryKey: KEY, enabled: isOwner, queryFn: () => api<StorePageData>('GET', '/api/admin/store'), staleTime: 60_000, refetchOnWindowFocus: false });
  const set = (d: StorePageData) => qc.setQueryData(KEY, d);
  const failed = (e: unknown) => toast(e instanceof ApiError && CODES.includes(e.code) ? t(`admin.store_err_${e.code}`) : errorMessage(e), 'error');
  const refresh = useMutation({
    // the report and a new entitlement (hq-link/report), then the store again
    mutationFn: async () => { await api('POST', '/api/admin/hq-link/report'); return api<StorePageData>('GET', '/api/admin/store'); },
    onSuccess: (d) => { set(d); void qc.invalidateQueries({ queryKey: ['hq-link'] }); toast(t('admin.store_refreshed')); },
    // a 409: the panel was unlinked meanwhile (on the site) – the page then says so itself
    onError: (e) => { if (!(e instanceof ApiError && e.status === 409)) failed(e); void qc.invalidateQueries({ queryKey: KEY }); },
  });
  const trial = useMutation({
    mutationFn: (m: StoreModule) => api<StorePageData>('POST', `/api/admin/store/modules/${m.id}/trial`),
    onSuccess: (d) => { set(d); toast(t('admin.store_trial_started')); },
    onError: failed,
  });
  const move = useMutation({
    mutationFn: (x: StoreSub) => api<StorePageData>('POST', `/api/admin/store/subscriptions/${x.id}/move`),
    onSuccess: (d) => { set(d); toast(t('admin.store_moved')); },
    onError: failed,
  });

  if (!isOwner) return (<><PageHeader title={t('admin.store_title')} description={t('admin.store_sub')} /><Alert tone="info">{t('admin.store_owner_only')}</Alert></>);
  // React Query retains the last successful response when the panel request itself fails.
  const d = q.isRefetchError ? { ...q.data, stale: true } : q.data;
  const storeURL = d?.catalogue?.store_url ?? (d ? `${d.link.hq}/marketplace` : '');
  const askTrial = async (m: StoreModule) => {
    const name = moduleText(m, lang).name;
    if (await confirm({ title: t('admin.store_trial_title', { name, n: m.trial_days }), description: t('admin.store_trial_desc', { n: m.trial_days }), confirmLabel: t('admin.store_trial_start'), cancelLabel: t('admin.cancel') })) trial.mutate(m);
  };
  const askMove = async (x: StoreSub, name: string) => {
    if (await confirm({ title: t('admin.store_move_title', { name }), description: t('admin.store_move_desc'), confirmLabel: t('admin.store_move'), cancelLabel: t('admin.cancel') })) move.mutate(x);
  };
  const linked = !!d?.link.linked;
  return (
    <>
      <PageHeader title={t('admin.store_title')} description={t('admin.store_sub')}
        actions={linked && (
          <>
            <a href={storeURL} target="_blank" rel="noopener noreferrer" className={buttonClass({ variant: 'secondary' })}><ExternalLink className="mr-1.5" />{t('admin.store_manage')}</a>
            <Button icon={<RefreshCw />} loading={refresh.isPending} onClick={() => refresh.mutate()}>{t('admin.store_refresh')}</Button>
          </>
        )} />
      {q.isLoading && <PageSkeleton variant="cards" rows={2} />}
      {q.isError && <Alert tone="danger">{errorMessage(q.error)}</Alert>}
      {d && (
        <div className="space-y-5">
          <Notices d={d} />
          {linked && <Summary d={d} />}
          {!linked && <NotLinked d={d} storeURL={storeURL} />}
          {(linked || d.link.entitlement.modules.length > 0) && <OnThisPanel d={d} storeURL={storeURL} />}
          {linked && <Unplaced d={d} busy={move.isPending ? move.variables?.id : undefined} onMove={askMove} />}
          {linked && d.catalogue && <Offers d={d} storeURL={storeURL} busy={trial.isPending ? trial.variables?.id : undefined} onTrial={askTrial} />}
          {linked && (
            <p className="max-w-3xl text-ui text-muted">
              {t('admin.store_rules')}
            </p>
          )}
        </div>
      )}
    </>
  );
}

/** What stands above the page: IPTV OS's reach (grace, day 7, off), the link revoked, no key, IPTV OS not reached. */
function Notices({ d }: { d: StorePageData }) {
  const { t, lang } = useI18n();
  const reach = reachNotice(d);
  const e = d.link.entitlement;
  return (
    <>
      {!d.link.configured && <Alert tone="danger">{t('admin.hql_not_configured')}</Alert>}
      {d.error === 'unlinked_remote' && <Alert tone="warning" action={<Link to="/settings#account" className={buttonClass({ variant: 'secondary', size: 'sm' })}>{t('admin.hql_link')}</Link>}>{t('admin.hql_err_unlinked_remote')}</Alert>}
      {reach?.kind === 'off' && <Alert tone="danger" title={t('admin.store_off_title')}>{t('admin.store_off_text')}</Alert>}
      {reach?.kind === 'warning' && (
        <Alert tone="warning" title={t('admin.store_warn_title', { date: fmtDate(reach.until, lang) })}>
          {t('admin.store_warn_text', { since: reach.since ? fmtDate(reach.since, lang) : '–', date: fmtDate(reach.until, lang) })}
        </Alert>
      )}
      {reach?.kind === 'unreachable' && <Alert tone="warning" title={t('admin.store_grace_title', { date: fmtDate(reach.until, lang) })}>{t('admin.store_grace_text')}</Alert>}
      {!reach && d.error === 'hq_unreachable' && !d.stale && <Alert tone="warning">{t('admin.store_unreachable')}</Alert>}
      {d.error && !['hq_unreachable', 'unlinked_remote'].includes(d.error) && <Alert tone="warning">{t('admin.store_err_failed')}</Alert>}
      {d.stale && d.catalogue && <Alert tone="info">{t('admin.store_stale', { when: fmtRelative(d.catalogue.fetched_at, lang) })}</Alert>}
      {d.link.linked && e.key_missing && <Alert tone="info">{t('admin.store_no_key')}</Alert>}
      {d.link.linked && !e.key_missing && e.last_error === 'clock_skew' && <Alert tone="warning">{t('admin.hql_err_clock_skew')}</Alert>}
    </>
  );
}

/** Summary before detail (docs/design.md): what runs here, what waits for a panel, the last check with IPTV OS. */
function Summary({ d }: { d: StorePageData }) {
  const { t, lang } = useI18n();
  const x = storeSummary(d);
  return (
    <div className="grid grid-cols-1 items-stretch gap-4 sm:grid-cols-3">
      <StatCard wrap label={t('admin.store_sum_here')} value={x.running}
        sub={x.running ? t('admin.store_sum_here_sub', { n: x.trials }) : t('admin.store_here_none')} />
      <StatCard wrap label={t('admin.store_unplaced_title')} value={x.unplaced}
        sub={t(x.unplaced ? 'admin.store_sum_unplaced_sub' : 'admin.store_sum_unplaced_none')} />
      <StatCard wrap label={t('admin.store_sum_checked')} value={x.checked ? fmtRelative(x.checked, lang) : t('admin.hql_never')}
        sub={x.validUntil ? t('admin.store_sum_valid', { date: fmtDate(x.validUntil, lang) }) : t('admin.store_sum_no_doc')} />
    </div>
  );
}

/** Not linked: what the store is, and the way to the link. Nothing was asked of IPTV OS. */
function NotLinked({ d, storeURL }: { d: StorePageData; storeURL: string }) {
  const { t } = useI18n();
  return (
    <Card>
      <CardBody>
        <EmptyState icon={<ShoppingBag />} title={t(d.link.pending ? 'admin.store_pending_title' : 'admin.store_link_title')}
          description={<span className="block max-w-xl">{t('admin.store_link_text')}</span>}
          action={
            <div className="flex flex-wrap justify-center gap-2">
              <Link to="/settings#account" className={buttonClass({ variant: 'primary' })}><Link2 className="mr-1.5" />{t(d.link.pending ? 'admin.store_pending_open' : 'admin.hql_link')}</Link>
              {d.link.configured && <a href={storeURL} target="_blank" rel="noopener noreferrer" className={buttonClass({ variant: 'secondary' })}><ExternalLink className="mr-1.5" />{t('admin.store_on_site')}</a>}
            </div>
          } />
        <p className="mx-auto max-w-xl text-center text-ui text-muted">{t('admin.store_link_private')}</p>
      </CardBody>
    </Card>
  );
}

/** The state's line under a module's name. */
function stateLine(t: (k: string, a?: Record<string, string | number>) => string, lang: string, s: ModuleState): string {
  switch (s.kind) {
    case 'paused': return '';
    case 'active': return t(s.renews ? 'admin.store_line_active_renews' : 'admin.store_line_active', { date: fmtDate(s.until, lang) });
    case 'trial': return t(s.ordered ? 'admin.store_line_trial_ordered' : 'admin.store_line_trial', { date: fmtDate(s.until, lang) });
    case 'other_plan': return t('admin.store_line_other_plan', { name: s.name });
    case 'no_key': return t('admin.store_line_no_key');
    case 'switching_on': return t('admin.store_line_switching_on');
    case 'waiting_payment': return t('admin.store_line_waiting_payment');
    case 'unplaced': return t('admin.store_line_unplaced');
    default: return s.ended ? t('admin.store_line_ended') : '';
  }
}

/** What runs on this panel (the entitlement), and what is on its way here (bought, ordered). */
function OnThisPanel({ d, storeURL }: { d: StorePageData; storeURL: string }) {
  const { t, lang } = useI18n();
  const running = runningHere(d, lang);
  const keys = new Set(running.map((r) => r.key));
  // bought or ordered for this panel and not in the document yet
  const coming = (d.catalogue?.modules ?? []).map((m) => ({ m, s: moduleState(m, d) })).filter(({ m, s }) => !keys.has(m.key) && (s.kind === 'paused' || s.kind === 'switching_on' || s.kind === 'no_key' || s.kind === 'waiting_payment'));
  const rows = [
    ...running.map((r) => ({ key: r.key, name: r.name, product: r.module, cached: true, s: (r.paused ? { kind: 'paused' } : r.module ? moduleState(r.module, d) : r.m.trial ? { kind: 'trial', until: r.m.until } : { kind: 'active', until: r.m.until, renews: false }) as ModuleState, quota: r.m.quota })),
    ...coming.map(({ m, s }) => ({ key: m.key, name: moduleText(m, lang).name, product: m, cached: false, s, quota: m.quota })),
    ...unlistedPauses(d).map((x) => ({ key: x.module, name: x.name, product: undefined, cached: false, s: { kind: 'paused' } as const, quota: x.quota })),
  ];
  return (
    <Card>
      <CardHeader icon={<PackageCheck />} title={t('admin.store_here_title')} description={t('admin.store_here_sub')} />
      {rows.length ? (
        <ul className="divide-y divide-border">
          {rows.map((r) => {
            const b = stateBadge(r.s);
            const action = r.product ? actionState(r.product, d) : r.s;
            return (
              <li key={r.product?.id ?? r.key} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-3.5">
                <div className="min-w-[min(100%,14rem)] flex-1">
                  <p className="text-sm font-medium text-text">{modulePage(r.key) ? <Link to={modulePage(r.key)!} className="hover:underline">{r.name}</Link> : r.name}</p>
                  <p className="text-ui text-muted">{stateLine(t, lang, r.s)}</p>
                </div>
                {quotaPairs(r.quota).map(([k, n]) => <Badge key={k}>{t('admin.store_quota', { key: k, n })}</Badge>)}
                <StatusDot tone={b.tone} label={t(b.key)} />
                {modulePage(r.key) && ((!r.product && r.cached) || action.kind === 'active' || action.kind === 'trial') && <Link to={modulePage(r.key)!} className={buttonClass({ variant: 'ghost', size: 'sm' })}>{t('admin.store_open_page', { page: t(`admin.store_page_${r.key}`) })}</Link>}
                {action.kind === 'waiting_payment' && <a href={storeURL} target="_blank" rel="noopener noreferrer" className={buttonClass({ variant: 'ghost', size: 'sm' })}><ExternalLink className="mr-1.5" />{t('admin.store_pay')}</a>}
              </li>
            );
          })}
        </ul>
      ) : (
        <CardBody><p className="text-sm text-muted">{t('admin.store_here_none')}</p></CardBody>
      )}
    </Card>
  );
}

/** Bought and running on no panel: placed here with one click (taking one off another panel is the account's). */
function Unplaced({ d, busy, onMove }: { d: StorePageData; busy?: number; onMove: (x: StoreSub, name: string) => void }) {
  const { t, lang } = useI18n();
  const list = (d.catalogue?.subscriptions ?? []).filter((x) => !x.here && liveSub(x) && !x.trial);
  if (!list.length) return null;
  const nameOf = (x: StoreSub) => { const m = d.catalogue?.modules.find((y) => y.id === x.service_id); return m ? moduleText(m, lang).name : x.name; };
  return (
    <Card>
      <CardHeader icon={<ArrowRightLeft />} title={t('admin.store_unplaced_title')} description={t('admin.store_unplaced_sub')} />
      <ul className="divide-y divide-border">
        {list.map((x) => (
          <li key={x.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-3.5">
            <div className="min-w-[min(100%,14rem)] flex-1">
              <p className="text-sm font-medium text-text">{nameOf(x)}</p>
              <p className="text-ui text-muted">{x.paid_until ? t('admin.store_line_paid_until', { date: fmtDate(x.paid_until, lang) }) : ''}</p>
            </div>
            <StatusDot tone="warn" label={t('admin.store_state_unplaced')} />
            <Button variant="primary" icon={<ArrowRightLeft />} loading={busy === x.id} disabled={busy != null && busy !== x.id} onClick={() => onMove(x, nameOf(x))}>{t('admin.store_move')}</Button>
          </li>
        ))}
      </ul>
    </Card>
  );
}

/** The modules IPTV OS offers this panel, with their prices and what can be done. */
function Offers({ d, storeURL, busy, onTrial }: { d: StorePageData; storeURL: string; busy?: number; onTrial: (m: StoreModule) => void }) {
  const { t } = useI18n();
  const mods = d.catalogue?.modules ?? [];
  return (
    <section aria-labelledby="store-offers" className="space-y-3">
      <h2 id="store-offers" className="text-sm font-semibold text-text">{t('admin.store_offers_title')}</h2>
      {mods.length ? (
        <div className="grid items-stretch gap-4 md:grid-cols-2 2xl:grid-cols-3">
          {mods.map((m) => <Offer key={m.id} m={m} d={d} storeURL={storeURL} busy={busy === m.id} onTrial={() => onTrial(m)} />)}
        </div>
      ) : (
        <Card><EmptyState icon={<Layers />} title={t('admin.store_offers_none_title')} description={t('admin.store_offers_none_text')} /></Card>
      )}
    </section>
  );
}

function Offer({ m, d, storeURL, busy, onTrial }: { m: StoreModule; d: StorePageData; storeURL: string; busy: boolean; onTrial: () => void }) {
  const { t, lang } = useI18n();
  const x = moduleText(m, lang);
  const s = actionState(m, d);
  const display = moduleState(m, d);
  const b = stateBadge(display);
  const monthly = m.prices['1'], yearly = m.prices['12'];
  // buying is open while nothing is bought here: also during the trial (the paid time follows the trial's)
  const canBuy = (s.kind === 'available' || (s.kind === 'trial' && !s.ordered)) && (monthly || yearly) && d.link.panel_id;
  return (
    <Card className="h-full">
      <div className="flex flex-1 flex-col gap-3 p-5">
        <div className="flex items-start gap-3">
          <div className="min-w-0 flex-1">
            <h3 className="text-sm font-semibold text-text">{x.name}</h3>
            {x.tagline && <p className="text-ui text-text-2">{x.tagline}</p>}
          </div>
          {m.badge && <Badge tone="info">{m.badge}</Badge>}
          <StatusDot tone={b.tone} label={t(b.key)} />
        </div>
        {x.description && <p className="text-ui text-text-2">{x.description}</p>}
        {!!x.features?.length && (
          <ul className="space-y-1 text-ui text-text">
            {x.features.map((f) => <li key={f} className="flex gap-2"><Check className="mt-0.5 size-4 shrink-0 text-success" aria-hidden />{f}</li>)}
          </ul>
        )}
        <p className="text-sm text-text">
          {monthly ? <span className="font-semibold">{t('admin.store_per_month', { price: money(monthly, m.currency) })}</span> : null}
          {yearly ? <span className="text-text-2">{monthly ? ' · ' : ''}{t('admin.store_per_year', { price: money(yearly, m.currency) })}</span> : null}
        </p>
        {stateLine(t, lang, display) && <p className="text-ui text-muted">{stateLine(t, lang, display)}</p>}
        <div className="mt-auto flex flex-wrap gap-2 pt-1">
          {s.kind === 'available' && s.trial && <Button icon={<Sparkles />} loading={busy} onClick={onTrial}>{t('admin.store_try', { n: m.trial_days })}</Button>}
          {modulePage(m.key) && (s.kind === 'active' || s.kind === 'trial') && <Link to={modulePage(m.key)!} className={buttonClass({ variant: 'secondary' })}>{t('admin.store_open_page', { page: t(`admin.store_page_${m.key}`) })}</Link>}
          {canBuy && <a href={buyURL(storeURL, d.link.panel_id!, m.id)} target="_blank" rel="noopener noreferrer" className={buttonClass({ variant: 'primary' })}><ExternalLink className="mr-1.5" />{t('admin.store_buy')}</a>}
          {(s.kind === 'active' || s.kind === 'waiting_payment' || s.kind === 'switching_on' || s.kind === 'no_key' || s.kind === 'other_plan' || (s.kind === 'trial' && s.ordered)) && <a href={storeURL} target="_blank" rel="noopener noreferrer" className={buttonClass({ variant: 'secondary' })}><ExternalLink className="mr-1.5" />{t('admin.store_manage_one')}</a>}
        </div>
      </div>
    </Card>
  );
}
