import { useState, type ReactNode } from 'react';
import { IdleGuard } from '../components/IdleGuard';
import { DeviceLinks } from '../components/DeviceLinks';
import { Link, Navigate, useNavigate, useParams, useSearchParams } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowLeft, LifeBuoy, CalendarClock, Cable, ChevronRight, Download, ExternalLink, Globe, KeyRound, LogOut, MonitorPlay, Play, Minus, Package, Plus, ShoppingCart, Smartphone, Trash2, UserRound, ShieldCheck, RefreshCw, Receipt, ListOrdered } from 'lucide-react';
import { api, ApiError } from '../lib/api';
import { webLink } from '../lib/weblink';
import { withVisitTags } from '../lib/track';
import { useI18n } from '../lib/i18n';
import { itemLabel, type CheckoutPrice, type LineAddonPrice } from './Checkout';
import { LineAddonsCard, RenewLineAddons } from './LineAddons';
import { ManualPayment, PayOptions, type PayChoice } from './PayOptions';
import { fmtDate, fmtRelative } from '../lib/format';
import { fmtMoney } from '../lib/money';
import { closedManual } from '../lib/orders';
import { countryName, flag } from '../lib/countries';
import {
  Alert, Badge, Button, Card, CardBody, CardHeader, CopyField, Modal, EmptyState, Field, Input, QRCode, Segmented, Select, Skeleton, StatCard, Switch, buttonClass, cn, useConfirm, useToast, type Tone,
} from '../components/ui';
import { Shell } from './App';
import { ShopLink, useShop } from './ShopPage';
import { SelfService } from './SelfService';
import { InviteCard, UseRewards } from './Rewards';
import { MonthsPicker, RestreamIPs, periodName } from './Restream';
import { IPStatus, Login } from './Auth';
import { portalKeyOf, type Access, type CustomerOrder, type LineDetail, type LineIP, type LineSummary, type Offer, type Rewards, type Session, type ShopPackage } from './types';
import { LineBouquetOrder } from '../components/LineBouquetOrder';

export const statusTone: Record<LineSummary['status'], Tone> = { active: 'success', expired: 'warning', disabled: 'neutral', banned: 'danger', paused: 'danger' };
const orderTone: Record<CustomerOrder['status'], Tone> = { paid: 'success', pending: 'warning', expired: 'neutral', invalid: 'danger', failed: 'danger' };

export function useSession() {
  return useQuery({
    queryKey: ['account-session'],
    queryFn: () => api<Session>('GET', '/api/account/session', undefined, { silent401: true }),
    retry: (n, e) => !(e instanceof ApiError && e.status === 401) && n < 1,
  });
}

/** Signs out and returns to the sign-in page. */
function useLogout() {
  const qc = useQueryClient();
  return useMutation({ mutationFn: () => api('POST', '/api/account/logout'), onSettled: () => qc.resetQueries() });
}

/** Session gate: the sign-in page when nobody is signed in. */
export function WithSession({ children }: { children: (s: Session) => ReactNode }) {
  const s = useSession();
  if (s.isLoading) return <Shell><div className="space-y-5" aria-busy="true"><Skeleton className="h-10 w-1/2" /><Skeleton className="h-40" /><Skeleton className="h-40" /></div></Shell>;
  if (s.error instanceof ApiError && s.error.status === 401) return <Login />;
  if (!s.data) return <Shell><Alert tone="danger">{(s.error as Error)?.message}</Alert></Shell>;
  return <>{children(s.data)}</>;
}

export function Frame({ s, children }: { s: Session; children: ReactNode }) {
  const { t } = useI18n();
  const logout = useLogout();
  return (
    <Shell name={s.server_name} actions={<>
      <IdleGuard info={s.idle} touchPath="/api/account/touch" storageKey="account" signOut={() => logout.mutate()} />
      <Button variant="ghost" size="sm" icon={<LogOut />} loading={logout.isPending} onClick={() => logout.mutate()}>{t('account.logout')}</Button>
    </>}>
      {s.viewed_by && <Alert tone="warning" className="mb-5">{t('account.viewed_by', { name: s.viewed_by })}</Alert>}
      {children}
    </Shell>
  );
}

// ---- home -------------------------------------------------------------------------------

export function AccountPage() {
  return <WithSession>{(s) => s.type === 'line' ? <Navigate to={`/account/lines/${s.line_id}${location.search}`} replace /> : <CustomerHome s={s} />}</WithSession>;
}

function CustomerHome({ s }: { s: Session }) {
  const { t, lang } = useI18n();
  const [params, setParams] = useSearchParams();
  const lines = useQuery({ queryKey: ['account-lines'], queryFn: () => api<LineSummary[]>('GET', '/api/account/lines') });
  const [adding, setAdding] = useState(false);
  const [profile, setProfile] = useState(false);
  const c = s.customer!;
  const orderRef = params.get('order');
  const shop = useShop().data; // where the plans are: this app's shop, or the storefront's own pricing page
  return (
    <Frame s={s}>
      <div className="flex flex-wrap items-center gap-3">
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-xl font-semibold tracking-tight text-text">{c.name || c.email}</h1>
          <p className="text-sm text-text-2">{t('account.my_lines_sub')}</p>
        </div>
        <Link to="/account/tickets" className={buttonClass()}><LifeBuoy />{t('account.tk_support')}</Link>
        <Button icon={<UserRound />} onClick={() => setProfile(true)}>{t('account.profile')}</Button>
        <Button icon={<Plus />} onClick={() => setAdding(true)}>{t('account.add_line')}</Button>
        {s.offer.shop_enabled && <ShopLink shop={shop} to="plans" className={buttonClass({ variant: 'primary' })}><ShoppingCart />{t('account.buy_line')}</ShopLink>}
      </div>
      {!c.email_verified && <VerifyBanner />}
      {orderRef && <OrderReturn refId={orderRef} onDone={() => setParams({})} />}
      {s.rewards?.enabled && <InviteCard s={s} />}
      {lines.isLoading ? (
        <div className="grid gap-3 sm:grid-cols-2" aria-busy="true"><Skeleton className="h-24" /><Skeleton className="h-24" /></div>
      ) : lines.isError ? (
        <Alert tone="danger">{(lines.error as Error).message}</Alert>
      ) : lines.data && lines.data.length === 0 ? (
        <Card><EmptyState icon={<Cable />} title={t('account.no_lines')} description={t('account.no_lines_desc')}
          action={s.offer.shop_enabled && <ShopLink shop={shop} to="plans" className={buttonClass({ variant: 'primary' })}><ShoppingCart />{t('account.buy_line')}</ShopLink>} /></Card>
      ) : (
        <div className="grid gap-3 sm:grid-cols-2">
          {(lines.data ?? []).map((l) => (
            <Link key={l.id} to={`/account/lines/${l.id}`} className="group rounded-lg border border-border bg-surface p-4 transition-colors hover:border-border-strong">
              <div className="flex items-center gap-2">
                {l.kind === 'mag' ? <MonitorPlay className="size-4 text-muted" /> : <Smartphone className="size-4 text-muted" />}
                <span className="truncate font-medium text-text">{l.kind === 'mag' && l.mac ? l.mac : l.username}</span>
                <Badge tone={statusTone[l.status]} dot>{t(`account.status_${l.status}`)}</Badge>
                <ChevronRight className="ml-auto size-4 text-muted group-hover:text-text" />
              </div>
              <div className="mt-2 text-sm text-text-2">
                {l.package ?? t(l.kind === 'mag' ? 'account.kind_mag' : 'account.kind_line')} · {l.exp_date ? t('account.until', { date: fmtDate(l.exp_date, lang) }) : t('account.unlimited')}
              </div>
              {l.exp_date && <div className="text-xs text-muted">{fmtRelative(l.exp_date, lang)}</div>}
            </Link>
          ))}
        </div>
      )}
      <Orders />
      {adding && <AddLineDrawer onClose={() => setAdding(false)} />}
      {profile && <ProfileDrawer s={s} onClose={() => setProfile(false)} />}
    </Frame>
  );
}

function VerifyBanner() {
  const { t } = useI18n();
  const toast = useToast();
  const resend = useMutation({ mutationFn: () => api('POST', '/api/account/verify/resend'), onSuccess: () => toast(t('account.verify_sent')), onError: (e) => toast((e as Error).message, 'error') });
  return (
    <Alert tone="warning" title={t('account.verify_needed')}>
      {t('account.verify_needed_desc')}{' '}
      <button type="button" className="font-medium text-primary underline" disabled={resend.isPending} onClick={() => resend.mutate()}>{t('account.verify_resend')}</button>
    </Alert>
  );
}

function AddLineDrawer({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const [mode, setMode] = useState<'line' | 'mag'>('line');
  const [f, setF] = useState({ username: '', password: '', mac: '', code: '' });
  const add = useMutation({
    mutationFn: () => api<LineSummary>('POST', '/api/account/lines', mode === 'line' ? { username: f.username, password: f.password } : { mac: f.mac, code: f.code }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['account-lines'] }); toast(t('account.line_added')); onClose(); },
  });
  return (
    <Modal open onClose={onClose} onSubmit={() => add.mutate()} width={440} title={t('account.add_line')} description={t('account.add_line_sub')}
      footer={<><Button onClick={onClose}>{t('account.cancel')}</Button><Button type="submit" variant="primary" loading={add.isPending}>{t('account.add')}</Button></>}>
      {add.error && <Alert tone="danger">{(add.error as Error).message}</Alert>}
      <Segmented<'line' | 'mag'> value={mode} onChange={setMode} options={[{ value: 'line', label: t('account.login_line') }, { value: 'mag', label: t('account.login_mag') }]} />
      {mode === 'line' ? <>
        <Field label={t('account.username')}>{(id) => <Input id={id} value={f.username} onChange={(e) => setF({ ...f, username: e.target.value })} autoFocus />}</Field>
        <Field label={t('account.password')}>{(id) => <Input id={id} type="password" value={f.password} onChange={(e) => setF({ ...f, password: e.target.value })} />}</Field>
      </> : <>
        <Field label={t('account.mac')} hint={t('account.mac_hint')}>{(id) => <Input id={id} value={f.mac} onChange={(e) => setF({ ...f, mac: e.target.value })} className="font-mono" autoFocus />}</Field>
        <Field label={t('account.device_code')} hint={t('account.device_code_hint')}>{(id) => <Input id={id} value={f.code} maxLength={12} autoComplete="off" onChange={(e) => setF({ ...f, code: portalKeyOf(e.target.value) })} className="font-mono tracking-widest" />}</Field>
      </>}
    </Modal>
  );
}

function ProfileDrawer({ s, onClose }: { s: Session; onClose: () => void }) {
  const { t, supported, languageName, setLang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const c = s.customer!;
  const [name, setName] = useState(c.name);
  const [lang, setLangSel] = useState(c.lang || supported[0]);
  const [cur, setCur] = useState('');
  const [pw, setPw] = useState('');
  const [news, setNews] = useState(!!c.news);
  const save = useMutation({
    mutationFn: () => api('PATCH', '/api/account/profile', { name, lang, news, ...(pw ? { current_password: cur, new_password: pw } : {}) }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['account-session'] }); setLang(lang); toast(t('account.saved')); onClose(); },
  });
  return (
    <Modal open onClose={onClose} onSubmit={() => save.mutate()} width={440} title={t('account.profile')} description={c.email}
      footer={<><Button onClick={onClose}>{t('account.cancel')}</Button><Button type="submit" variant="primary" loading={save.isPending}>{t('account.save')}</Button></>}>
      {save.error && <Alert tone="danger">{(save.error as Error).message}</Alert>}
      <Field label={t('account.name')}>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} />}</Field>
      <Field label={t('account.language')}>{(id) => <Select id={id} value={lang} onChange={(e) => setLangSel(e.target.value)}>{supported.map((l) => <option key={l} value={l}>{languageName(l)}</option>)}</Select>}</Field>
      <Switch checked={news} onChange={setNews} label={t('account.news_profile')} description={t('account.news_profile_hint')} />
      <section className="space-y-4 border-t border-border pt-5">
        <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('account.change_password')}</h3>
        <Field label={t('account.current_password')}>{(id) => <Input id={id} type="password" value={cur} autoComplete="current-password" onChange={(e) => setCur(e.target.value)} />}</Field>
        <Field label={t('account.new_password')} hint={t('account.password_rule')}>{(id) => <Input id={id} type="password" value={pw} autoComplete="new-password" onChange={(e) => setPw(e.target.value)} />}</Field>
      </section>
    </Modal>
  );
}

// ---- one line -------------------------------------------------------------------------------

export function LinePage() {
  return <WithSession>{(s) => <LineView s={s} />}</WithSession>;
}

function LineView({ s }: { s: Session }) {
  const { t, lang } = useI18n();
  const { id } = useParams();
  const nav = useNavigate();
  const qc = useQueryClient();
  const confirm = useConfirm();
  const toast = useToast();
  const [params, setParams] = useSearchParams();
  const base = `/api/account/lines/${id}`;
  const line = useQuery({ queryKey: ['account-line', id], queryFn: () => api<LineDetail>('GET', base) });
  const remove = useMutation({
    mutationFn: () => api('DELETE', base),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['account-lines'] }); nav('/account'); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const me = line.data;
  const orderRef = params.get('order');
  return (
    <Frame s={s}>
      {s.type === 'customer' && <Link to="/account" className="inline-flex items-center gap-1.5 text-sm text-text-2 hover:text-text"><ArrowLeft className="size-4" />{t('account.my_lines')}</Link>}
      {line.isLoading && <div className="space-y-5" aria-busy="true"><Skeleton className="h-8 w-1/2" /><div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">{[0, 1, 2, 3].map((i) => <Skeleton key={i} className="h-24" />)}</div><Skeleton className="h-64" /></div>}
      {line.error && <Alert tone="danger">{(line.error as Error).message}</Alert>}
      {me && <>
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-xl font-semibold tracking-tight text-text">{me.kind === 'mag' && me.mac ? me.mac : me.username}</h1>
          <Badge tone={statusTone[me.status]} dot>{t(`account.status_${me.status}`)}</Badge>
          {me.kind === 'mag' && <Badge tone="info"><MonitorPlay className="size-3" />MAG</Badge>}
          {me.kind === 'restream' && <Badge tone="info">Restream</Badge>}
          {me.is_trial && <Badge tone="info">{t('account.trial')}</Badge>}
          <Link to={`/account/tickets?line=${me.id}`} className={buttonClass({ size: 'sm', className: 'ml-auto' })}><LifeBuoy />{t('account.tk_get_help')}</Link>
        </div>
        {orderRef && <OrderReturn refId={orderRef} onDone={() => setParams({})} />}
        {me.status !== 'active' && (
          <Alert tone={me.status === 'expired' ? 'warning' : 'danger'} title={t(`account.status_${me.status}_title`)}>
            {t(me.status === 'expired' && me.can_renew ? 'account.expired_renew' : `account.status_${me.status}_desc`)}
          </Alert>
        )}
        <div className="grid gap-5 sm:grid-cols-2 lg:grid-cols-4">
          <StatCard label={t('account.expires')} icon={<CalendarClock />} accent="orange"
            value={me.exp_date ? fmtDate(me.exp_date, lang) : t('account.unlimited')} sub={me.exp_date ? fmtRelative(me.exp_date, lang) : undefined} />
          <StatCard label={t('account.connections')} icon={<Cable />} accent="blue" value={`${me.active_connections} / ${me.max_connections || '∞'}`} sub={t('account.connections_sub')} />
          <StatCard label={t('account.package')} icon={<Package />} accent="violet" value={me.package ?? '–'} />
          <StatCard label={t('account.since')} icon={<Globe />} accent="teal" value={fmtDate(me.created_at, lang)} />
        </div>
        <div className="grid gap-5 lg:grid-cols-[minmax(0,1fr)_340px]">
          <div className="min-w-0 space-y-5">
            {me.can_renew && <div id="renew"><Renew base={base} line={me} offer={s.offer} rewards={s.rewards} viewOnly={!!s.viewed_by} /></div>}
            {!me.can_renew && me.billed_externally && (
              <div id="renew"><Card>
                <CardHeader icon={<CalendarClock />} title={t('account.billed_ext_title')} description={t(me.renew_url ? 'account.billed_ext_sub' : 'account.billed_ext_nolink')} />
                {me.renew_url && <CardBody><a href={withVisitTags(me.renew_url)} rel="noopener" className={buttonClass({ variant: 'primary' })}><ExternalLink />{t('account.billed_ext_go')}</a></CardBody>}
              </Card></div>
            )}
            {me.kind !== 'restream' && <LineAddonsCard base={base} line={me} offer={s.offer} rewards={s.rewards} viewOnly={!!s.viewed_by} />}
            {me.kind === 'restream' && <RestreamIPs base={base} ips={me.allowed_ips ?? []} />}
            <AccessCard base={base} me={me} />
            {me.status === 'active' && <SelfService base={base} me={me} />}
            {me.kind !== 'restream' && (
              <Card>
                <CardHeader icon={<ListOrdered />} title={t('account.bq_order_title')} description={t('account.bq_order_sub')} />
                <CardBody><LineBouquetOrder base={base} ns="account" /></CardBody>
              </Card>
            )}
          </div>
          <div className="min-w-0 space-y-5">
            <Card>
              <CardHeader icon={<ShieldCheck />} title={t('account.check_title')} description={t('account.check_sub')} />
              <CardBody className="space-y-3">
                <IPStatus ip={me.ip} />
                {me.allowed_countries.length > 0 && (
                  <p className="text-sm text-text-2">{t('account.only_countries')} {me.allowed_countries.map((c) => `${flag(c)} ${countryName(c, lang)}`).join(', ')}</p>
                )}
                {me.ip_restricted && <p className="text-sm text-text-2">{t('account.only_ips')}</p>}
                {!me.can_renew && !me.billed_externally && <p className="text-sm text-muted">{t(!me.exp_date && me.status === 'active' ? 'account.renew_not_needed' : me.status === 'disabled' ? 'error.renew_line_off' : 'account.renew_with_provider')}</p>}
              </CardBody>
            </Card>
            {s.type === 'line' && <Orders />}
            {s.type === 'customer' && (
              <Button variant="ghost" size="sm" icon={<Trash2 />} loading={remove.isPending}
                onClick={async () => {
                  if (await confirm({ title: t('account.remove_line'), description: t('account.remove_line_confirm'), confirmLabel: t('account.remove_line'), cancelLabel: t('account.cancel'), danger: true })) remove.mutate();
                }}>{t('account.remove_line')}</Button>
            )}
          </div>
        </div>
        <IPHistory base={base} />
      </>}
    </Frame>
  );
}

function OrderReturn({ refId, onDone }: { refId: string; onDone: () => void }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const order = useQuery({
    queryKey: ['account-order', refId],
    queryFn: async () => {
      const o = await api<CustomerOrder>('GET', `/api/account/orders/${refId}`);
      if (o.status === 'paid') qc.invalidateQueries({ predicate: (q) => String(q.queryKey[0]).startsWith('account-line') || q.queryKey[0] === 'account-renew-quote' });
      return o;
    },
    refetchInterval: (q) => (q.state.data && q.state.data.status !== 'pending' ? false : 5000),
  });
  const cancel = useCancelOrder();
  const o = order.data;
  if (!o) return null;
  const processing = o.status === 'pending' && o.invoice_status === 'Processing';
  return (
    <Alert tone={o.status === 'paid' ? 'success' : o.status === 'pending' || closedManual(o) ? 'info' : 'danger'}
      title={t(processing ? 'account.order_processing' : orderLabel(o))}>
      <span>{o.description} · {fmtMoney(o.amount_cents, o.currency, lang)}</span>
      {o.status === 'pending' && !processing && webLink(o.checkout_url) && <a href={webLink(o.checkout_url)} className="ml-2 font-medium text-primary underline">{t('account.order_pay_now')}</a>}
      {o.status === 'pending' && o.billed_externally && <span className="ml-2 text-muted">{t('account.order_billed_ext')}</span>}
      {o.status === 'pending' && o.method === 'manual' && !o.billed_externally && <div className="mt-2"><ManualPayment info={o.manual_info} ref8={o.ref.slice(0, 8)} amount={fmtMoney(o.amount_cents, o.currency, lang)} /></div>}
      {canCancel(o) && <div className="mt-2"><Button size="sm" loading={cancel.busy} onClick={() => cancel.run(o)}>{t('account.order_cancel')}</Button></div>}
      {o.status !== 'pending' && <button type="button" className="mt-1 block text-[13px] font-medium text-primary underline" onClick={onDone}>{t('account.close')}</button>}
    </Alert>
  );
}

export const orderLabel = (o: CustomerOrder) => (closedManual(o) ? 'account.order_closed' : `account.order_${o.status}`);

/** An own manual order nobody paid yet can be cancelled; an 11Pay invoice stays payable until it runs out. */
const canCancel = (o: CustomerOrder) => o.status === 'pending' && o.method === 'manual';

function useCancelOrder() {
  const { t } = useI18n();
  const qc = useQueryClient();
  const confirm = useConfirm();
  const toast = useToast();
  const m = useMutation({
    mutationFn: (ref: string) => api('POST', `/api/account/orders/${ref}/cancel`),
    onSuccess: () => toast(t('account.order_cancelled')),
    onError: (e) => toast((e as Error).message, 'error'),
    onSettled: () => { for (const k of ['account-orders', 'account-order', 'account-session', 'account-rewards']) qc.invalidateQueries({ queryKey: [k] }); },
  });
  const run = async (o: CustomerOrder) => {
    if (await confirm({ title: t('account.order_cancel_title'), description: t('account.order_cancel_desc'), confirmLabel: t('account.order_cancel'), cancelLabel: t('account.close'), danger: true })) m.mutate(o.ref);
  };
  return { run, busy: m.isPending };
}

function Renew({ base, line, offer, rewards, viewOnly }: { base: string; line: LineDetail; offer: Offer; rewards?: Rewards; viewOnly: boolean }) {
  // the line's seller takes the payment, whatever address the customer area was opened under
  const methods = line.pay ?? { pay11: offer.pay11, manual: offer.manual, coupons: offer.coupons_active && line.kind !== 'restream', rewards: true };
  const { t, lang } = useI18n();
  const currency = line.currency;
  const restream = line.kind === 'restream';
  const [, setParams] = useSearchParams();
  const packages = useQuery({ queryKey: ['account-line-packages', base], queryFn: () => api<ShopPackage[]>('GET', `${base}/packages`) });
  const [pick, setPick] = useState<string | null>(null);
  const [months, setMonths] = useState(1);
  const [picked, setExtra] = useState<number | null>(null); // extra connections; null: as many as the line has
  const [pay, setPay] = useState<PayChoice>({ method: methods.pay11 ? '11pay' : 'manual', coupon: '' });
  const [useRw, setUseRw] = useState(false);
  // the line's add-ons: all are renewed with it unless one is unticked (the last answer's list stays while the next is priced)
  const [dropped, setDropped] = useState<number[]>([]);
  const [addons, setAddons] = useState<LineAddonPrice[]>([]);
  const renew = useMutation({
    // the add-ons by name: the order is refused, not changed, when one of them is no longer renewed here
    mutationFn: () => api<CustomerOrder>('POST', `${base}/renew`, { ...req, line_addon_ids: price?.line_addons?.filter((a) => a.picked).map((a) => a.id),
      coupon: price?.coupon_valid ? pay.coupon : undefined, method: pay.method }),
    onSuccess: (o) => { const url = webLink(o.checkout_url); if (url) window.location.href = url; else setParams({ order: o.ref }); },
    onError: () => { void quote.refetch(); },
  });
  const list = packages.data ?? [];
  // a line package sold for several periods is one entry per period
  const keyOf = (p: ShopPackage) => `${p.id}:${p.months ?? 0}`;
  const cp: ShopPackage | undefined = list.find((p) => keyOf(p) === pick) ?? list.find((p) => p.name === line.package) ?? list[0];
  const periods = restream ? cp?.periods ?? [] : [];
  const rsMonths = periods.some((p) => p.months === months) ? months : periods[0]?.months ?? 1;
  const extraMax = !restream && cp?.extra_conn_cents ? cp.extra_conn_max ?? 0 : 0;
  const extra = Math.min(picked ?? line.extra_connections ?? 0, extraMax);
  // what the line loses with this choice (0 connections: no limit)
  const fewer = !restream && !line.is_trial && !!cp && cp.max_connections > 0 && (line.max_connections === 0 || cp.max_connections + extra < line.max_connections);
  const req = cp && {
    package_id: cp.id, use_rewards: useRw || undefined,
    ...(restream ? { months: rsMonths } : { ...(cp.months ? { months: cp.months } : {}), ...(extra > 0 ? { extra_connections: extra } : {}) }),
    ...(dropped.length > 0 ? { line_addon_ids: addons.filter((a) => a.sold && !dropped.includes(a.id)).map((a) => a.id) } : {}),
  };
  // The server prices the renewal as it will charge it: the period, the difference of a bigger
  // package for the time left, extra connections, coupon and reward balance.
  const quoteOf = (coupon: string) => api<CheckoutPrice>('POST', `${base}/renew?quote=1`, { ...req, coupon: coupon || undefined });
  const quote = useQuery({ queryKey: ['account-renew-quote', base, req, pay.coupon], queryFn: () => quoteOf(pay.coupon), enabled: !!req && !viewOnly, retry: false, gcTime: 0 });
  const price = quote.isFetching ? undefined : quote.data;
  const listed = quote.data?.line_addons;
  if (quote.data && !quote.isFetching && JSON.stringify(listed ?? []) !== JSON.stringify(addons)) setAddons(listed ?? []);
  if (packages.isLoading) return <Skeleton className="h-48" />;
  if (packages.isLoadingError) return <Alert tone="danger">{(packages.error as Error).message}</Alert>;
  if (!cp) return null;
  const chosen = keyOf(cp);
  return (
    <Card>
      <CardHeader icon={<RefreshCw />} title={t('account.renew_title')} description={t('account.renew_sub')} />
      <CardBody className="space-y-4">
        {renew.error && <Alert tone="danger">{(renew.error as Error).message}</Alert>}
        <div className="grid gap-2 sm:grid-cols-2">
          {list.map((p) => (
            <button key={keyOf(p)} type="button" onClick={() => { setPick(keyOf(p)); setExtra(null); }}
              className={cn('rounded-md border px-3.5 py-3 text-left transition-colors', chosen === keyOf(p) ? 'border-primary bg-primary-soft' : 'border-border hover:bg-surface-3')}>
              <div className="flex items-baseline justify-between gap-2">
                <span className="font-medium text-text">{p.name}{p.months ? ` · ${periodName(t, p.months)}` : ''}</span>
                <span className="tabular font-semibold text-text">{fmtMoney(p.price_cents, currency, lang)}{restream && <span className="text-xs font-normal text-muted"> / {t('account.month')}</span>}</span>
              </div>
              <div className="text-xs text-muted">{restream ? t('account.n_restream_conn', { n: p.max_connections || '∞' }) : `${t('account.n_days', { n: p.duration_days })} · ${t('account.n_conn', { n: p.max_connections || '∞' })}`}</div>
            </button>
          ))}
        </div>
        {restream && (
          <Field label={t('account.restream_period')} hint={t('account.restream_period_hint')}>
            {() => <MonthsPicker monthly={cp.price_cents} periods={periods} value={rsMonths} onChange={setMonths} currency={currency} />}
          </Field>
        )}
        {extraMax > 0 && cp && (
          <Field label={t('account.co_extra')} hint={t('account.co_extra_hint', { price: fmtMoney(cp.extra_conn_cents ?? 0, currency, lang), n: cp.max_connections })}>
            {() => (
              <div className="flex items-center gap-3">
                <Button size="icon-sm" icon={<Minus />} aria-label={t('account.co_less')} disabled={extra <= 0} onClick={() => setExtra(extra - 1)} />
                <span className="w-8 text-center text-lg font-semibold text-text tabular">{extra}</span>
                <Button size="icon-sm" icon={<Plus />} aria-label={t('account.co_more')} disabled={extra >= extraMax} onClick={() => setExtra(extra + 1)} />
                <span className="text-sm text-text-2">{t('account.co_screens_total', { n: cp.max_connections + extra })}</span>
              </div>
            )}
          </Field>
        )}
        {!restream && <RenewLineAddons rows={addons.map((a) => ({ ...a, picked: a.sold && !dropped.includes(a.id) }))} currency={currency} disabled={viewOnly}
          onToggle={(id, on) => setDropped(on ? dropped.filter((x) => x !== id) : [...dropped, id])} />}
        {fewer && cp && <Alert tone="warning">{t('account.renew_fewer', { now: line.max_connections || '∞', n: cp.max_connections + extra })}</Alert>}
        <UseRewards rewards={methods.rewards ? rewards : undefined} currency={currency} value={useRw} onChange={setUseRw} />
        <PayOptions pay11={methods.pay11} manual={methods.manual} coupons={methods.coupons} scope="renew" packageId={cp.id} currency={currency}
          check={async (code) => { const q = await quoteOf(code); return { valid: q.coupon_valid, total_cents: q.total_cents }; }}
          value={{ ...pay, total: pay.coupon && price?.coupon_valid ? price.total_cents : undefined }} onChange={setPay} />
        {pay.coupon && price && !price.coupon_valid && <Alert tone="warning">{t('account.coupon_bad')}</Alert>}
        {quote.error && <Alert tone="danger">{quote.error.message}</Alert>}
        {quote.isFetching && !quote.data && <Skeleton className="h-16" />}
        {price && (
          <dl className="space-y-2 rounded-md border border-border bg-surface-2 p-4 text-sm">
            {price.items.length > 1 && price.items.map((it, i) => (
              <div key={i} className="flex justify-between gap-4"><dt className="text-text-2">{itemLabel(it, t, lang)}</dt><dd className="tabular-nums">{fmtMoney(it.cents, currency, lang)}</dd></div>
            ))}
            <div className="flex justify-between gap-4 font-medium text-text"><dt>{t('account.co_total')}</dt><dd className="tabular-nums">{fmtMoney(price.total_cents, currency, lang)}</dd></div>
          </dl>
        )}
        {line.package && line.package !== cp.name && <p className="text-[13px] text-muted">{t('account.renew_other_package')}</p>}
        <Button variant="primary" icon={<ShoppingCart />} loading={renew.isPending} disabled={!price} onClick={() => renew.mutate()}>
          {price ? t(pay.method === 'manual' ? 'account.order_manual_amount' : 'account.pay_amount', { amount: fmtMoney(price.total_cents, currency, lang) })
            : t(pay.method === 'manual' ? 'account.pay_manual' : 'account.pay11_buy')}
        </Button>
        {pay.method !== 'manual' && <p className="text-xs text-muted">{t('account.pay11_desc')}</p>}
      </CardBody>
    </Card>
  );
}

export function AccessView({ a }: { a: Access }) {
  const { t } = useI18n();
  const copy = { copyLabel: t('account.copy'), copiedLabel: t('account.copied') };
  if (a.kind === 'mag') {
    return (
      <div className="space-y-3">
        {a.portal ? <>
          <CopyField label={t('account.portal_url')} value={a.portal} {...copy} />
          <p className="text-[13px] text-muted">{t('account.portal_hint')}</p>
        </> : <p className="text-sm text-text-2">{t('account.access_portal_hidden')}</p>}
        {a.mac && <div className="grid gap-3 sm:grid-cols-2">
          <CopyField label="MAC" value={a.mac} {...copy} />
          {a.portal_key && <CopyField label={t('account.device_code')} value={a.portal_key} secret {...copy} />}
        </div>}
      </div>
    );
  }
  return (
    <div className="space-y-4">
      <div className="space-y-3">
        <CopyField label={t('account.server_url')} value={a.server} {...copy} />
        <div className="grid gap-3 sm:grid-cols-2">
          <CopyField label={t('account.username')} value={a.username ?? ''} {...copy} />
          {a.password && <CopyField label={t('account.password')} value={a.password} secret {...copy} />}
        </div>
        <p className="text-[13px] text-muted">{t(a.password_hidden ? 'account.password_hidden' : 'account.xtream_hint')}</p>
      </div>
      {a.m3u && (
        <div className="flex flex-col gap-4 border-t border-border pt-4 sm:flex-row sm:items-center">
          <div className="min-w-0 flex-1 space-y-2">
            <CopyField label={t('account.m3u')} value={a.m3u} {...copy}
              actions={<a href={a.m3u} download className="inline-flex items-center gap-1.5 border-l border-border px-3 text-[13px] font-medium text-text-2 hover:bg-surface-3"><Download className="size-4" />{t('account.download')}</a>} />
            <p className="text-[13px] text-muted">{t('account.m3u_hint')}</p>
          </div>
          <QRCode value={a.m3u} size={120} label="M3U QR" />
        </div>
      )}
      {a.devices && a.devices.length > 0 && (
        <div className="space-y-3 border-t border-border pt-4">
          <div className="text-sm font-medium text-text">{t('ui.devices_title')}</div>
          <p className="text-[13px] text-muted">{t('ui.devices_sub')}</p>
          <DeviceLinks devices={a.devices} plain={a.links_plain} {...copy} />
        </div>
      )}
    </div>
  );
}

/** Opens the web player signed in with the line (the session is handed over in this tab only). */
function watchInBrowser(a: Access) {
  try {
    sessionStorage.setItem('iptvos.player.session', JSON.stringify({ server: location.origin, username: a.username, password: a.password }));
  } catch { /* private mode: the player asks for the line's data */ }
  window.location.href = '/account/player';
}

function AccessCard({ base, me }: { base: string; me: LineDetail }) {
  const { t, lang } = useI18n();
  const access = useQuery({ queryKey: ['account-line-access', base], queryFn: () => api<Access>('GET', `${base}/access`) });
  return (
    <Card>
      <CardHeader icon={<KeyRound />} title={t('account.access_title')} description={t(me.kind === 'mag' ? 'account.access_mag_sub' : 'account.access_sub')} />
      <CardBody className="space-y-4">
        {access.data?.kind === 'line' && access.data.username && access.data.password && me.kind === 'line' && me.status === 'active' && (
          <div className="flex flex-wrap items-center gap-3 rounded-lg border border-primary/30 bg-primary-soft px-4 py-3">
            <MonitorPlay className="size-5 shrink-0 text-primary" />
            <p className="min-w-0 flex-1 text-sm text-text">{t('account.watch_desc')}</p>
            <Button variant="primary" icon={<Play />} onClick={() => watchInBrowser(access.data!)}>{t('account.watch')}</Button>
          </div>
        )}
        {access.data && <AccessView a={access.data} />}
        {me.kind === 'mag' && (me.devices ?? []).length > 0 && (
          <ul className="divide-y divide-border rounded-md border border-border text-[13px]">
            {me.devices!.map((d) => (
              <li key={d.mac} className="flex items-center gap-3 px-3 py-2.5">
                <span className="font-mono text-text">{d.mac}</span>
                <Badge tone={d.bound ? 'success' : 'warning'} dot>{t(d.bound ? 'account.device_bound' : 'account.device_new')}</Badge>
                <span className="ml-auto truncate text-xs text-muted">{d.model || '–'} · {d.last_seen_at ? fmtRelative(d.last_seen_at, lang) : t('account.never')}</span>
              </li>
            ))}
          </ul>
        )}
      </CardBody>
    </Card>
  );
}

function Orders() {
  const { t, lang } = useI18n();
  const orders = useQuery({ queryKey: ['account-orders'], queryFn: () => api<CustomerOrder[]>('GET', '/api/account/orders') });
  const list = orders.data ?? [];
  const cancel = useCancelOrder();
  if (orders.isLoading) return <Skeleton className="h-24" />;
  if (orders.isLoadingError) return <Alert tone="danger">{(orders.error as Error).message}</Alert>;
  if (!list.length) return null;
  return (
    <Card>
      <CardHeader icon={<Receipt />} title={t('account.orders')} />
      <ul className="divide-y divide-border text-[13px]">
        {list.slice(0, 20).map((o) => (
          <li key={o.ref} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2.5">
            <div className="min-w-0 flex-1">
              <div className="truncate text-text">{o.description}</div>
              <div className="text-xs text-muted">{fmtDate(o.created_at, lang)}{o.username ? ` · ${o.username}` : ''}</div>
            </div>
            <span className="tabular text-text-2">{fmtMoney(o.amount_cents, o.currency, lang)}</span>
            <Badge tone={closedManual(o) ? 'neutral' : orderTone[o.status]} dot>{t(orderLabel(o))}</Badge>
            {o.status === 'pending' && webLink(o.checkout_url) && <a href={webLink(o.checkout_url)} className="text-xs font-medium text-primary hover:underline">{t('account.order_pay_now')}</a>}
            {o.status === 'pending' && o.billed_externally && <span className="text-xs text-muted">{t('account.order_billed_ext')}</span>}
            {canCancel(o) && <Button size="sm" variant="ghost" disabled={cancel.busy} onClick={() => cancel.run(o)}>{t('account.order_cancel')}</Button>}
          </li>
        ))}
      </ul>
    </Card>
  );
}

function IPHistory({ base }: { base: string }) {
  const { t, lang } = useI18n();
  const ips = useQuery({ queryKey: ['account-line-ips', base], queryFn: () => api<LineIP[]>('GET', `${base}/ips`) });
  const list = ips.data ?? [];
  return (
    <Card>
      <CardHeader icon={<Globe />} title={t('account.ip_history')} description={t('account.ip_history_sub')} />
      {list.length === 0 ? <EmptyState title={t('account.ip_history_empty')} /> : (
        <div className="relative overflow-x-auto">
          <table className="w-full text-[13px]">
            <thead><tr className="border-b border-border text-left text-xs text-muted">
              <th className="px-4 py-2 font-medium">IP</th>
              <th className="px-4 py-2 font-medium">{t('account.device_app')}</th>
              <th className="px-4 py-2 font-medium">{t('account.last_seen')}</th>
            </tr></thead>
            <tbody>
              {list.map((r) => (
                <tr key={r.ip} className="border-b border-border last:border-0">
                  <td className="px-4 py-2 font-mono tabular" title={r.country ? countryName(r.country, lang) : ''}>{r.country && <span className="mr-1.5">{flag(r.country)}</span>}{r.ip}</td>
                  <td className="max-w-64 truncate px-4 py-2 text-text-2" title={r.user_agent}>{r.user_agent || '–'}</td>
                  <td className="px-4 py-2 text-text-2" title={fmtDate(r.first_seen, lang)}>{fmtRelative(r.last_seen, lang)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}
