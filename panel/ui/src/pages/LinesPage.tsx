import { isResellerRole, PLAY_SCHEMES, type LineAccess, type PlayScheme, type User } from '../lib/types';
import { useEffect, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';
import { ArrowLeft, ChevronDown, CalendarPlus, CirclePause, CirclePlay, Globe, Coins, Download, Eye, EyeOff, History, KeyRound, Link2, Lock, Minus, MonitorCog, MonitorPlay, Package as PackageIcon, Pencil, Plus, Puzzle, RefreshCw, Server, Trash2, Tv, Fingerprint, FlaskConical, Ticket } from 'lucide-react';
import { SavedViews } from '../components/SavedViews';
import { WhitelistEditor } from '../components/WhitelistEditor';
import { DeviceLinks } from '../components/DeviceLinks';
import { TrialDrawer } from './TrialLines';
import { ActivationCodes } from './ActivationCodes';
import { fromFirstUse, waitingDays } from '../lib/lineStart';
import { api, ApiError, openCustomerArea } from '../lib/api';
import { denialTone } from '../lib/tickets';
import { dateField, endOfDay, lineFields, linePatch, ownerInput, ownerKeyOf } from '../lib/linePatch';
import { ChangePackageModal, LinePrice, packageLabel, quoteReady } from './LinePrice';
import { LineAddonsModal, RenewAddons } from './Addons';
import { useI18n } from '../lib/i18n';
import { LineFingerprint } from './Fingerprint';
import { BulkActions } from './BulkActions';
import { useAuth } from '../lib/auth';
import { useBackToList } from '../lib/backToList';
import { useListParams, usePagedQuery, useSelection, type Paged } from '../lib/listState';
import { useDebounced } from './import/plan';
import { MatchBar } from '../components/MatchBar';
import {
  useAccounts, useBouquets, useBulk, useDeleteUser, useMyPlan, useExtendLine, useLineAccess, useLine, useLineQuote, usePackages, useSaveUser, type UserInput, useLineIPs, useLineHistory, useLineDevices, useSetLineDevices, useRotatePortalToken
} from '../lib/queries';
import { dateTime, fmtDate, fmtRelative, formatLocale, isExpired } from '../lib/format';
import { countryName, flag } from '../lib/countries';
import { LANGUAGES } from '../lib/languages';
import { StbDevicesSection, StbDeviceList } from './StbDevices';
import { BoxActionsModal } from './BoxMessages';
import { LineConnections } from './StreamViewers';
import { DeliveryFields, deliveryBody, deliveryOf, deliveryPatch, deliveryRuleNames, sameDelivery } from './LineDelivery';
import { AccessTextBox } from './AccessText';
import { LineBouquetOrder } from '../components/LineBouquetOrder';
import { CountryPicker, sameList } from './LineRules';
import { ConvertLineModal, canConvert } from './LineConvert';
import {
  Alert, Badge, Button, buttonClass, Card, CardBody, CardHeader, CheckList, CopyField, ColumnsMenu, DataTable, useHiddenColumns, actionsColumn, Modal, EmptyState, Field, Input, NumberInput, Menu, Meter, PageHeader, QRCode, RefreshButton,
  SearchInput, Segmented, Select, Skeleton, Switch, Toolbar, useConfirm, useToast, type Column, type Tone, Textarea, cn, ComboBox, FormBar, useLeaveGuard,
} from '../components/ui';
import { bouquetHint } from '../lib/bouquets';

type Filter = 'all' | 'due' | 'unused' | 'active' | 'expired' | 'disabled';
type KindFilter = 'all' | 'line' | 'mag';
const FILTERS = ['all', 'due', 'unused', 'active', 'expired', 'disabled'] as const;
const LIST_KEYS = ['type', 'owner', 'reach'] as const; // reach: the lines of a finding (Monitor › Reach)

function lineState(u: User): { key: Filter; tone: Tone; label: string } {
  if (u.status === 'banned') return { key: 'disabled', tone: 'danger', label: 'admin.status_banned' };
  if (u.status === 'disabled') return { key: 'disabled', tone: 'neutral', label: 'admin.status_disabled' };
  if (isExpired(u.exp_date)) return { key: 'expired', tone: 'warning', label: 'admin.status_expired' };
  if (u.paused) return { key: 'disabled', tone: 'warning', label: 'admin.status_paused' };
  if (u.start_hours) return { key: 'unused', tone: 'info', label: 'admin.status_unused' };
  return { key: 'active', tone: 'success', label: 'admin.status_active' };
}

/** The time of day matters: ended or ends within two days. */
const endsSoon = (iso: string) => Math.abs(new Date(iso).getTime() - Date.now()) < 2 * 86_400_000;

/** The server's rules: a trial changes its package on renewal, a restream line has restream packages, a ban is the team's. */
const canChangePackage = (u: User, staff: boolean) => !u.is_trial && u.kind !== 'restream' && (staff || u.status !== 'banned');

const randomPassword = () => {
  const chars = 'abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789';
  const buf = new Uint32Array(10);
  crypto.getRandomValues(buf);
  return Array.from(buf, (n) => chars[n % chars.length]).join('');
};
// The server picks a free word+digits name ("harbor42"); if it cannot be
// reached a local one of the same shape stands in (a taken one fails at save).
const fallbackWords = ['amber', 'cedar', 'harbor', 'maple', 'meadow', 'pebble', 'pine', 'river', 'willow', 'zephyr'];
const localUsername = () => {
  const buf = new Uint32Array(4);
  crypto.getRandomValues(buf);
  return fallbackWords[buf[0] % fallbackWords.length] + String(1000 + (buf[1] % 9000));
};
const freeUsername = () =>
  api<{ username: string }>('GET', '/api/admin/lines/username').then((r) => r.username, () => localUsername());
const toDateInput = (d: Date) => dateField(d.toISOString());
const addMonths = (n: number) => { const d = new Date(); d.setMonth(d.getMonth() + n); return toDateInput(d); };

export function LinesPage() {
  const { t, lang } = useI18n();
  const { canWrite, isStaff, admin } = useAuth();
  const bouquets = useBouquets();
  const packages = usePackages();
  const accounts = useAccounts(isStaff);
  const del = useDeleteUser();
  const bulk = useBulk('lines');
  const confirm = useConfirm();
  const toast = useToast();
  const [params, setParams] = useSearchParams();
  const nav = useNavigate();
  // in the URL: Back from a line's page finds the list as it was
  const list = useListParams<Filter>(FILTERS, { keys: LIST_KEYS, sort: params.get('f') === 'due' ? 'expires' : 'username' });
  const { f: filter, setF: setFilter, q, setQ } = list;
  const kind: KindFilter = list.filters.type === 'mag' || list.filters.type === 'line' ? list.filters.type : 'all';
  const owner = list.filters.owner ?? 'all';
  const wanted = useDebounced(q.trim(), 250);
  const query = list.api({ state: filter });
  if (wanted) query.set('q', wanted); else query.delete('q');
  const lines = usePagedQuery<User>('users', '/api/admin/lines', query, 15_000);
  const cols = useHiddenColumns('lines.columns');
  const [accessId, setAccessId] = useState<number | null>(null);
  const [connsOf, setConnsOf] = useState<User | null>(null); // the line's connections right now
  const [extending, setExtending] = useState<User | null>(null);
  const [changing, setChanging] = useState<User | null>(null);
  const [addonsOf, setAddonsOf] = useState<User | null>(null);
  const [converting, setConverting] = useState<User | null>(null);
  const [ipsOf, setIpsOf] = useState<User | null>(null);
  const [historyOf, setHistoryOf] = useState<User | null>(null);
  const [fpOf, setFpOf] = useState<User | null>(null);
  const [wlOf, setWlOf] = useState<User | null>(null);
  const [messageTo, setMessageTo] = useState<User | null>(null);
  const [trialOpen, setTrialOpen] = useState(false);
  const [codesOpen, setCodesOpen] = useState(false);

  const bouquetName = useMemo(() => new Map((bouquets.data ?? []).map((b) => [b.id, b.name])), [bouquets.data]);
  const packageName = useMemo(() => new Map((packages.data ?? []).map((p) => [p.id, p.name])), [packages.data]);
  const accountName = useMemo(() => new Map((accounts.data ?? []).map((a) => [a.id, a.username])), [accounts.data]);
  // old links (?edit=5, ?new=1) go to the pages; ?access=5 opens the access details
  const editId = params.get('edit');
  const creating = params.get('new') === '1';
  const accessParam = Number(params.get('access')) || null;
  const extendParam = Number(params.get('extend')) || null; // ?extend=5 opens the extension of a line
  useEffect(() => {
    if (editId) nav(`/lines/${editId}/edit`, { replace: true });
    else if (creating) nav(`/lines/new${params.get('kind') === 'mag' ? '?kind=mag' : ''}`, { replace: true });
    else if (accessParam) { setAccessId(accessParam); setParams((p) => { p.delete('access'); return p; }, { replace: true }); }
  }, [editId, creating, accessParam]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (!extendParam) return;
    // the line may be on another page; one that is gone just opens the list
    if (canWrite) api<User>('GET', `/api/admin/lines/${extendParam}`).then(setExtending, (e) => { if (!(e instanceof ApiError && e.status === 404)) toast((e as Error).message, 'error'); });
    setParams((p) => { p.delete('extend'); if (p.get('filter') === 'due') { p.delete('filter'); p.set('f', 'due'); } return p; }, { replace: true }); // both in one step: a second one would undo the first
  }, [extendParam]); // eslint-disable-line react-hooks/exhaustive-deps

  const dueParam = params.get('filter') === 'due'; // the notification's link, also while this page is open
  useEffect(() => {
    if (!dueParam || extendParam) return;
    setParams((p) => { p.delete('filter'); p.set('f', 'due'); return p; }, { replace: true });
  }, [dueParam, extendParam]); // eslint-disable-line react-hooks/exhaustive-deps

  const counts = lines.counts;
  const { selection, ids: selectedIds, clear: clearSelection, select, count: selectedCount } = useSelection();
  // every line of the filter, also of the pages not shown
  const selectAll = () => api<{ ids: number[] }>('GET', `/api/admin/lines/ids?${query}`).then((r) => select(r.ids), (e) => toast((e as Error).message, 'error'));
  const accessRow = lines.rows?.find((u) => u.id === accessId);
  const accessLine = useLine(accessId && !accessRow ? String(accessId) : undefined);

  const remove = async (u: User) => {
    // Credits of the last minutes (refund window) come back on delete.
    const refund = await api<{ credits: number; minutes: number }>('GET', `/api/admin/lines/${u.id}/refund`).catch(() => null);
    const ok = await confirm({
      title: t('admin.delete_user_title', { name: u.username }),
      description: t('admin.confirm_delete_user', { name: u.username })
        + (refund && refund.credits > 0 ? ' ' + t(refund.credits === 1 ? 'admin.delete_line_refund_one' : 'admin.delete_line_refund', { n: refund.credits, minutes: refund.minutes }) : ''),
      confirmLabel: t('admin.delete'), cancelLabel: t('admin.cancel'), danger: true,
    });
    if (!ok) return;
    try {
      const res = await del.mutateAsync(u.id);
      toast(res?.refunded ? t(res.refunded === 1 ? 'admin.deleted_refunded_one' : 'admin.deleted_refunded', { n: res.refunded }) : t('admin.deleted'));
    } catch (e) { toast((e as Error).message, 'error'); }
  };

  // Deactivate / Activate one line: the bulk action for a single id (same handler, webhooks and cache as an edit).
  const setActive = async (u: User, on: boolean) => {
    if (!on && !(await confirm({ title: t('admin.line_deactivate_title', { name: u.username }), description: t('admin.line_deactivate_desc'),
      confirmLabel: t('admin.bulk_deactivate'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    try {
      const res = await bulk.mutateAsync({ ids: [u.id], action: on ? 'enable' : 'disable' });
      if (res.failed.length > 0) toast(res.failed[0].message, 'error');
      else toast(t(on ? 'admin.line_activated' : 'admin.line_deactivated', { name: u.username }));
    } catch (e) { toast((e as Error).message, 'error'); }
  };

  const columns: Column<User>[] = [
    {
      key: 'username', mobile: 'title', header: t('admin.col_username'), sortable: true,
      cell: (u) => (
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            {u.kind === 'mag' && <Badge tone="info"><MonitorPlay className="size-3" />MAG</Badge>}
            {u.kind === 'restream' && <Badge tone="info">Restream</Badge>}
            <span className="font-medium text-text">{u.username}</span>
            {u.is_trial && <Badge tone="info">{t('admin.trial')}</Badge>}
            {u.sharing && <span title={t('admin.share_badge_title', { ips: u.sharing[0], countries: u.sharing[1] })}><Badge tone="danger">{t('admin.share_badge')}</Badge></span>}
          </div>
          {u.kind === 'mag' && (u.macs ?? []).length > 0 && <div className="max-w-48 truncate font-mono text-xs text-text-2">{u.macs.join(', ')}</div>}
          {u.customer_email && <div className="max-w-48 truncate text-xs text-text-2" title={t('admin.customer')}>{u.customer_email}</div>}
          {u.notes && <div className="max-w-48 truncate text-xs text-muted">{u.notes}</div>}
          {u.admin_notes && <div className="flex max-w-48 items-center gap-1 text-xs text-muted" title={t('admin.admin_notes')}><Lock className="size-3 shrink-0" aria-label={t('admin.admin_notes')} /><span className="truncate">{u.admin_notes}</span></div>}
        </div>
      ),
    },
    { key: 'status', header: t('admin.col_status'), sortable: true, cell: (u) => { const s = lineState(u); return <Badge tone={s.tone} dot>{t(s.label)}</Badge>; } },
    {
      key: 'expires', header: t('admin.col_expires'), sortable: true,
      cell: (u) => u.start_hours && u.exp_date && !isExpired(u.exp_date) ? (
        <div>
          <div className="text-text">{fromFirstUse(waitingDays(u), t)}</div>
          <div className="text-xs text-muted">{t('admin.codes_use_by')} {fmtDate(u.exp_date, lang)}</div>
        </div>
      ) : u.exp_date ? (
        <div>
          <div className="text-text" title={dateTime(u.exp_date)}>{u.is_trial || endsSoon(u.exp_date) ? dateTime(u.exp_date) : fmtDate(u.exp_date, lang)}</div>
          <div className={isExpired(u.exp_date) ? 'text-xs text-warning' : 'text-xs text-muted'}>{fmtRelative(u.exp_date, lang)}</div>
        </div>
      ) : <span className="text-text-2">{t('admin.never')}</span>,
    },
    {
      key: 'conns', header: t('admin.col_connections'), sortable: true,
      // click: what the line watches right now (channel / title, address, app, since)
      cell: (u) => (
        <button type="button" className="block w-full rounded text-left hover:bg-surface-2" title={t('admin.line_conns_open')}
          onClick={(e) => { e.stopPropagation(); setConnsOf(u); }}>
          <Meter value={u.active_connections} max={u.max_connections} label={`${u.active_connections} / ${u.max_connections || '∞'}`} />
        </button>
      ),
    },
    {
      key: 'package', header: t('admin.col_package'), hideBelow: 'md',
      cell: (u) => u.package_id ? <span className="inline-flex items-center gap-1.5 text-text-2">{packageName.get(u.package_id) ?? '–'}{(u.addon_ids ?? []).length > 0 && <span title={t('admin.addons')}><Badge tone="info">{t('admin.addons_badge', { n: (u.addon_ids ?? []).length })}</Badge></span>}</span>
        : u.bouquet_ids.length === 0 ? <span className="text-muted">{t('admin.all_channels')}</span>
          // no package: just how many bouquets, the names on hover
          : <span title={u.bouquet_ids.map((id) => bouquetName.get(id) ?? '#' + id).join(', ')}><Badge tone="info">{t(u.bouquet_ids.length === 1 ? 'admin.pkg_bouquets_count_one' : 'admin.pkg_bouquets_count', { n: u.bouquet_ids.length })}</Badge></span>,
    },
    ...(isStaff ? [{
      key: 'owner', header: t('admin.col_owner'), hideBelow: 'lg' as const, sortable: true,
      cell: (u: User) => u.customer_email
        ? <span className="inline-flex max-w-40 items-center gap-1.5 text-text-2" title={u.customer_email}><Badge tone="info">{t('admin.customer')}</Badge><span className="truncate">{u.customer_email}</span></span>
        : u.owner_id ? <span className="inline-flex max-w-40 items-center gap-1.5 text-text-2"><Badge>{t('admin.reseller')}</Badge><span className="truncate">{accountName.get(u.owner_id) ?? '#' + u.owner_id}</span></span>
        : <span className="text-muted">{t('admin.owner_operator')}</span>,
    }] : []),
    actionsColumn(t('admin.actions'), (u) => (
        <span className="inline-flex items-center gap-1" onClick={(e) => e.stopPropagation()}>
          {canWrite && filter === 'due' && canExtend(u, isStaff) && <Button size="sm" icon={<CalendarPlus />} onClick={() => setExtending(u)}>{t('admin.extend')}</Button>}
          {canWrite && <Link to={`/lines/${u.id}/edit`} title={t('admin.edit')} className="inline-flex h-8 items-center gap-1.5 rounded-md px-2.5 text-[13px] font-medium text-text-2 hover:bg-surface-2 hover:text-text"><Pencil className="size-3.5" /><span className="sr-only 2xl:not-sr-only">{t('admin.edit')}</span></Link>}
          {/* below 2xl the two buttons are icons (named for screen readers, with a tooltip): the list then fits at 1280–1440 px */}
          <Button size="sm" variant="ghost" icon={<Link2 />} title={t('admin.access_short')} onClick={() => setAccessId(u.id)}><span className="sr-only 2xl:not-sr-only">{t('admin.access_short')}</span></Button>
          {canWrite && (
            <Menu label={t('admin.actions')} items={[
              ...(canExtend(u, isStaff) ? [{ label: t('admin.extend'), icon: <CalendarPlus />, onSelect: () => setExtending(u) }] : []),
              ...(canChangePackage(u, isStaff) ? [{ label: `${t('admin.change_package')}…`, icon: <PackageIcon />, onSelect: () => setChanging(u) }] : []),
              ...(u.kind !== 'restream' && u.package_id ? [{ label: `${t('admin.addons')}…`, icon: <Puzzle />, onSelect: () => setAddonsOf(u) }] : []),
              ...(canConvert(u) ? [{ label: `${t(u.kind === 'mag' ? 'admin.convert_to_line' : 'admin.convert_to_mag')}…`, icon: u.kind === 'mag' ? <KeyRound /> : <MonitorPlay />, onSelect: () => setConverting(u) }] : []),
              { label: t('admin.ip_history'), icon: <Globe />, onSelect: () => setIpsOf(u) },
              { label: t('admin.watch_history'), icon: <History />, onSelect: () => setHistoryOf(u) },
              { label: t('admin.view_as_customer'), icon: <Eye />, onSelect: () => { openCustomerArea(`/api/admin/lines/${u.id}/view-as`).catch((e) => toast((e as Error).message, 'error')); } },
              ...(hasBox(u) ? [{ label: `${t('admin.box_actions')}…`, icon: <MonitorCog />, onSelect: () => setMessageTo(u) }] : []),
              ...(u.kind === 'restream' ? [{ label: t('ui.wl_title'), icon: <Server />, onSelect: () => setWlOf(u) }] : []),
              ...(isStaff ? [{ label: t('admin.fp_short'), icon: <Fingerprint />, onSelect: () => setFpOf(u) }] : []),
              'separator',
              ...(u.status === 'active' ? [{ label: t('admin.bulk_deactivate'), icon: <CirclePause />, onSelect: () => { void setActive(u, false); } }]
                : u.status === 'disabled' ? [{ label: t('admin.bulk_activate'), icon: <CirclePlay />, onSelect: () => { void setActive(u, true); } }] : []),
              { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => remove(u) },
            ]} />
          )}
        </span>
      ),
    filter === 'due' ? 'w-64' : 'w-44'),
  ];

  const resellerOptions = (accounts.data ?? []).filter((a) => isResellerRole(a.role));
  return (
    <>
      <PageHeader
        title={t('admin.nav_lines')}
        description={t('admin.lines_sub')}
        actions={<>
          {!isStaff && admin && <Badge tone="info"><Coins className="size-3.5" />{t(admin.credits === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n: admin.credits })}</Badge>}
          <RefreshButton keys={['users', 'connections', 'packages']} />
          {canWrite && <Button icon={<FlaskConical />} onClick={() => setTrialOpen(true)}>{t('admin.trial_new')}</Button>}
          {canWrite && <Button icon={<Ticket />} onClick={() => setCodesOpen(true)}>{t('admin.codes_title')}</Button>}
          {canWrite && <Button icon={<MonitorPlay />} onClick={() => nav('/lines/new?kind=mag')}>{t('admin.new_mag_line')}</Button>}
          {canWrite && <Button variant="primary" icon={<Plus />} onClick={() => nav('/lines/new')}>{t('admin.new_line')}</Button>}
        </>}
      />
      <Card>
        <Toolbar>
          <Segmented<Filter> value={filter} onChange={setFilter} size="sm" options={[
            { value: 'all', label: t('admin.filter_all'), count: counts?.all },
            { value: 'due', label: t('admin.filter_due'), count: counts?.due },
            ...(counts?.unused || filter === 'unused' ? [{ value: 'unused' as const, label: t('admin.status_unused'), count: counts?.unused }] : []),
            { value: 'active', label: t('admin.status_active'), count: counts?.active },
            { value: 'expired', label: t('admin.status_expired'), count: counts?.expired },
            { value: 'disabled', label: t('admin.filter_disabled'), count: counts?.disabled },
          ]} />
          <Segmented<KindFilter> value={kind} onChange={(k) => list.set('type', k)} size="sm" options={[
            { value: 'all', label: t('admin.kind_all') },
            { value: 'line', label: t('admin.kind_line'), count: counts?.line },
            { value: 'mag', label: 'MAG', count: counts?.mag },
          ]} />
          {isStaff && resellerOptions.length > 0 && (
            <div className="w-full sm:w-56">
              <Select value={owner} onChange={(e) => list.set('owner', e.target.value)} aria-label={t('admin.col_owner')}>
                <option value="all">{t('admin.all_owners')}</option>
                <option value="none">{t('admin.owner_operator')}</option>
                {resellerOptions.map((a) => <option key={a.id} value={a.id}>{a.username} · {t(`admin.role_${a.role}`)}</option>)}
              </Select>
            </div>
          )}
          <div className="flex-1" />
          <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} />
          <SavedViews area="lines" />
          <ColumnsMenu columns={columns} state={cols} />
        </Toolbar>
        {list.filters.reach && <Alert tone="info" className="m-4" action={<Button size="sm" onClick={() => list.set('reach', 'all')}>{t('admin.re_lines_all')}</Button>}>{t('admin.re_lines_filter')}</Alert>}
        {lines.isError && <Alert tone="danger" className="m-4">{(lines.error as Error).message}</Alert>}
        {canWrite && selectedCount > 0 && lines.total > (lines.rows?.length ?? 0) && <MatchBar n={lines.total} selected={selectedCount} onAll={selectAll} onNone={clearSelection} />}
        <DataTable
          selection={canWrite ? selection : undefined}
          rows={lines.rows}
          columns={columns}
          hiddenKeys={cols.hidden}
          rowKey={(u) => u.id}
          loading={lines.isLoading}
          busy={lines.busy}
          sort={list.sort} onSortChange={list.setSort}
          server={{ page: lines.data?.page ?? list.page, perPage: list.perPage, total: lines.total, onPage: list.setPage, onPerPage: list.setPerPage }}
          onRowClick={(u) => setAccessId(u.id)}
          empty={
            q || filter !== 'all' || kind !== 'all' || owner !== 'all'
              ? <EmptyState title={t('admin.no_results')} />
              : <EmptyState icon={<Tv />} title={t('admin.empty_lines')} description={t('admin.lines_sub')}
                  action={canWrite && <Button variant="primary" icon={<Plus />} onClick={() => nav('/lines/new')}>{t('admin.new_line')}</Button>} />
          }
        />
      </Card>
      {accessId && <AccessDrawer id={accessId} line={accessRow ?? accessLine.data} onClose={() => setAccessId(null)} />}
      {connsOf && <LineConnections line={connsOf} onClose={() => setConnsOf(null)} />}
      {extending && <ExtendDrawer line={extending} onClose={() => setExtending(null)} />}
      {changing && <ChangePackageModal line={changing} onClose={() => setChanging(null)} />}
      {addonsOf && <LineAddonsModal line={addonsOf} onClose={() => setAddonsOf(null)} />}
      {/* a line that got a user name and a password shows them like a new line does */}
      {converting && <ConvertLineModal line={converting} onClose={() => setConverting(null)}
        onDone={(u) => { setConverting(null); if (u.kind === 'line') setAccessId(u.id); }} />}
      {historyOf && <WatchHistoryModal line={historyOf} onClose={() => setHistoryOf(null)} />}
      {ipsOf && <IPHistoryDrawer line={ipsOf} onClose={() => setIpsOf(null)} />}
      {fpOf && <LineFingerprint lineId={fpOf.id} username={fpOf.username} onClose={() => setFpOf(null)} />}
      {messageTo && <BoxActionsModal line={messageTo} canLock={canWrite} onClose={() => setMessageTo(null)} />}
      {trialOpen && <TrialDrawer onClose={() => setTrialOpen(false)} onCreated={(id) => { setTrialOpen(false); setAccessId(id); }} />}
      {codesOpen && <ActivationCodes onClose={() => setCodesOpen(false)} />}
      {wlOf && (
        <Modal open onClose={() => setWlOf(null)} width={640} title={`${t('ui.wl_title')}: ${wlOf.username}`} description={t('ui.wl_admin_sub')}>
          <WhitelistEditor getPath={`/api/admin/lines/${wlOf.id}/whitelist`} putPath={`/api/admin/lines/${wlOf.id}/whitelist`} readOnly={!canWrite} />
        </Modal>
      )}
      {canWrite && <BulkActions kind="lines" ids={selectedIds} onClear={clearSelection} onSelect={select} />}
    </>
  );
}

// ---- access: M3U / Xtream data ------------------------------------------------------

function AccessDrawer({ id, line, onClose }: { id: number; line?: User; onClose: () => void }) {
  const { t } = useI18n();
  const access = useLineAccess(id);
  const a = access.data;
  const copy = { copyLabel: t('admin.copy'), copiedLabel: t('admin.copied_short') };
  return (
    <Modal open onClose={onClose} width={560} title={line?.username ?? '…'} description={t(line?.kind === 'mag' ? 'admin.mag_line_sub' : 'admin.line_access_sub')}
      footer={<Button variant="primary" onClick={onClose}>{t('admin.done')}</Button>}>
      {access.isLoading && <div className="space-y-3"><Skeleton className="h-4 w-32" /><Skeleton className="h-10" /><Skeleton className="h-10" /><Skeleton className="h-10 w-2/3" /></div>}
      {access.isError && <Alert tone="danger">{access.error.message}</Alert>}
      {a?.text && <AccessTextBox text={a.text} />}
      {a && a.kind === 'mag' && <MagAccess id={id} access={a} />}
      {a && a.kind !== 'mag' && a.password_hidden && <>
        <Alert tone="info" title={t('admin.password_hidden_title')}>{t('admin.password_hidden_desc')}</Alert>
        <CopyField label={t('admin.server_url')} value={a.server} {...copy} />
        <CopyField label={t('admin.f_username')} value={a.username ?? ''} {...copy} />
      </>}
      {a && a.kind !== 'mag' && !a.password && !a.password_hidden && <Alert tone="warning" title={t('admin.no_password_title')}>{t('admin.no_password_desc')}</Alert>}
      {a && a.kind !== 'mag' && a.password && <>
        <section className="space-y-3">
          <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.m3u_playlist')}</h3>
          <CopyField label={t('admin.m3u_plus')} value={a.m3u_plus!} {...copy}
            actions={<a href={a.m3u_plus} download={`${a.username}.m3u`} className="inline-flex items-center gap-1.5 border-l border-border px-3 text-[13px] font-medium text-text-2 hover:bg-surface-3"><Download className="size-4" />{t('admin.download')}</a>} />
          <CopyField label="M3U" value={a.m3u!} {...copy} />
        </section>
        {a.enigma2_script && (
          <section className="space-y-3 border-t border-border pt-5">
            <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">Enigma2 (Dreambox, Vu+, Gigablue)</h3>
            <p className="text-[13px] text-muted">{t('admin.enigma2_hint')}</p>
            <CopyField label={t('admin.enigma2_install')} value={"wget -qO- '" + a.enigma2_script + "' | sh"} {...copy} />
            <CopyField label={t('admin.enigma2_bouquet')} value={a.enigma2!} {...copy} />
          </section>
        )}
        {a.devices && a.devices.length > 0 && (
          <section className="space-y-3 border-t border-border pt-5">
            <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('ui.devices_title')}</h3>
            <p className="text-[13px] text-muted">{t('ui.devices_sub')}</p>
            {a.playlist_enabled === false
              ? <Alert tone="warning">{t('ui.devices_off')}</Alert>
              : <DeviceLinks devices={a.devices} plain={a.links_plain} {...copy} />}
          </section>
        )}
        <section className="space-y-3 border-t border-border pt-5">
          <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.xtream_login')}</h3>
          <p className="text-[13px] text-muted">{t('admin.xtream_hint')}</p>
          <CopyField label={t('admin.server_url')} value={a.server} {...copy} />
          <div className="grid gap-3 sm:grid-cols-2">
            <CopyField label={t('admin.f_username')} value={a.username!} {...copy} />
            <CopyField label={t('admin.f_password')} value={a.password} secret {...copy} />
          </div>
        </section>
        <section className="flex items-center gap-4 border-t border-border pt-5">
          <QRCode value={a.m3u_plus!} size={132} label="M3U QR" />
          <p className="text-[13px] text-muted">{t('admin.qr_hint')}</p>
        </section>
      </>}
    </Modal>
  );
}

/** Access of a MAG line: its own secret portal URL (with "Generate new"), the shared portal while it
 *  still works, and the boxes. */
function MagAccess({ id, access }: { id: number; access: LineAccess }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const confirm = useConfirm();
  const toast = useToast();
  const rotate = useRotatePortalToken();
  const copy = { copyLabel: t('admin.copy'), copiedLabel: t('admin.copied_short') };
  const regenerate = async () => {
    if (!await confirm({ title: t('admin.portal_regenerate'), description: t('admin.portal_regenerate_confirm'), confirmLabel: t('admin.portal_regenerate'), cancelLabel: t('admin.cancel'), danger: true })) return;
    try {
      await rotate.mutateAsync(id);
      toast(t('admin.portal_regenerated'));
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  return <>
    <Alert tone="info" title={t('admin.mag_access_title')}>{t('admin.mag_access_desc')}</Alert>
    <section className="space-y-3">
      {access.portal
        ? <CopyField label={t('admin.portal_url_line')} value={access.portal} {...copy}
            actions={canWrite && <button type="button" onClick={regenerate} disabled={rotate.isPending} className="inline-flex items-center gap-1.5 border-l border-border px-3 text-[13px] font-medium text-text-2 hover:bg-surface-3 disabled:opacity-60"><RefreshCw className={`size-4 ${rotate.isPending ? 'animate-spin' : ''}`} />{t('admin.portal_regenerate')}</button>} />
        : <Alert tone="warning">{t('admin.portal_url_hidden')}</Alert>}
      <p className="text-[13px] text-muted">{t('admin.portal_url_hint')} {t('admin.portal_line_hint')}</p>
      {access.portal_shared && <>
        <CopyField label={t('admin.portal_shared_url')} value={access.portal_shared} {...copy} />
        <p className="text-[13px] text-muted">{t('admin.portal_shared_hint')}</p>
      </>}
    </section>
    <section className="space-y-3 border-t border-border pt-5">
      <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.stb_devices')}</h3>
      <StbDeviceList lineId={id} />
    </section>
  </>;
}

// ---- extend ---------------------------------------------------------------------------

/** Lines with a set-top box can be sent messages and commands. */
const hasBox = (u: User) => u.kind === 'mag' && (u.macs ?? []).length > 0;

/** A reseller cannot extend a line the team banned (it would pay for nothing), nor a restream line, which its packages do not fit. */
const canExtend = (u: User, isStaff: boolean) => isStaff || (u.status !== 'banned' && u.kind !== 'restream');

function ExtendDrawer({ line, onClose }: { line: User; onClose: () => void }) {
  const { t, lang } = useI18n();
  const { isStaff, admin } = useAuth();
  // Unlimited plan: free and of any length.
  const unlimited = useMyPlan(!isStaff).data?.plan?.status === 'active' && !isStaff;
  const packages = usePackages();
  const extend = useExtendLine();
  const toast = useToast();
  const choices = (packages.data ?? []).filter((p) => p.enabled && (isStaff || !p.is_trial));
  const [pkgId, setPkgId] = useState<number>(line.package_id && choices.some((p) => p.id === line.package_id) ? line.package_id : choices[0]?.id ?? 0);
  // Packages usually arrive after the first render: pick the line's package (or the first) once they do.
  useEffect(() => {
    if (!pkgId && choices.length > 0) setPkgId(line.package_id && choices.some((p) => p.id === line.package_id) ? line.package_id : choices[0].id);
  }, [pkgId, choices, line.package_id]);
  const [days, setDays] = useState(30);
  // a restream line has no package of these: only days, and only from the team
  const restream = line.kind === 'restream';
  const [mode, setMode] = useState<'package' | 'days'>(restream ? 'days' : 'package');
  const [error, setError] = useState<string | null>(null);
  const pkg = choices.find((p) => p.id === pkgId);
  const addDays = mode === 'package' ? pkg?.duration_days ?? 0 : days;
  const base = line.exp_date && !isExpired(line.exp_date) ? new Date(line.exp_date) : new Date();
  const newExp = new Date(base.getTime() + addDays * 86400000);
  const never = !line.exp_date; // nothing to extend
  const waits = waitingDays(line); // an activation code nobody has played yet gets more time
  // the line's add-ons are renewed with it; one that is unticked ends with the old end date
  const [addonIds, setAddonIds] = useState<number[] | undefined>(undefined);
  const hasAddons = (line.addon_ids ?? []).length > 0 && !restream;
  const quote = useLineQuote([line.id], 'extend', pkgId, mode === 'package' && !never, addonIds);

  const submit = async () => {
    try {
      const u = await extend.mutateAsync({ id: line.id, body: { ...(mode === 'package' ? { package_id: pkgId } : { days }), ...(addonIds ? { addon_ids: addonIds } : {}) } });
      toast(u.start_hours ? fromFirstUse(waitingDays(u), t) : t('admin.extended', { date: fmtDate(u.exp_date, lang) }));
      onClose();
    } catch (e) { setError((e as Error).message); }
  };
  return (
    <Modal open onClose={onClose} onSubmit={submit} width={480} title={t('admin.extend_title', { name: line.username })} description={t('admin.extend_sub')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" loading={extend.isPending} disabled={never || addDays <= 0 || (mode === 'package' && !quoteReady(quote, admin?.credits ?? 0))}>{t('admin.extend')}</Button></>}>
      {error && <Alert tone="danger">{error}</Alert>}
      {never ? <Alert tone="info">{t('error.line_never_expires')}</Alert> : <>
      {(isStaff || unlimited) && !restream && <Segmented<'package' | 'days'> value={mode} onChange={setMode} options={[{ value: 'package', label: t('admin.col_package') }, { value: 'days', label: t('admin.custom_days') }]} />}
      {mode === 'package' ? (
        <Field label={t('admin.col_package')} hint={pkg && pkg.id !== line.package_id ? t(isStaff ? 'admin.extend_package_staff' : 'admin.extend_other_package') : undefined}>
          {(id) => choices.length === 0 ? <Alert tone="warning">{t('admin.no_packages')}</Alert> : (
            <Select id={id} value={pkgId} onChange={(e) => setPkgId(Number(e.target.value))}>
              {choices.map((p) => <option key={p.id} value={p.id}>{packageLabel(p, t)}</option>)}
            </Select>
          )}
        </Field>
      ) : (
        <Field label={t('admin.days')}>{(id) => <NumberInput id={id} min={1} max={3660} value={days} onChange={(v) => setDays(v)} />}</Field>
      )}
      {hasAddons && <RenewAddons lineId={line.id} packageId={mode === 'package' ? pkgId : line.package_id} value={addonIds} onChange={setAddonIds} />}
      <div className="space-y-2 rounded-md border border-border bg-surface-2 p-4 text-sm">
        <div className="flex justify-between gap-4"><span className="text-muted">{t('admin.current_expiry')}</span><span className="text-right">{waits ? fromFirstUse(waits, t) : dateTime(line.exp_date)}</span></div>
        <div className="flex justify-between gap-4"><span className="text-muted">{t('admin.new_expiry')}</span><span className="text-right font-medium">{waits ? fromFirstUse(waits + addDays, t) : dateTime(newExp.toISOString())}</span></div>
        {mode === 'package' && pkgId > 0 && <LinePrice quote={quote} action="extend" unlimited={unlimited} />}
        {mode === 'days' && !isStaff && <div className="flex justify-between gap-4"><span className="text-muted">{t('admin.cost')}</span><span className="font-medium">{t('admin.plan_free')}</span></div>}
      </div>
      </>}
    </Modal>
  );
}

// ---- create / edit -----------------------------------------------------------------------

// The generated name of a MAG line follows its MAC (mag + MAC without colons), like the
// server renames it on save; a name chosen by hand stays.
function magName(username: string, mac: string): string {
  const hex = mac.replace(/[:-]/g, '').toLowerCase();
  return /^mag[0-9a-f]{12}$/.test(username) && /^[0-9a-f]{12}$/.test(hex) ? `mag${hex}` : username;
}

interface OwnerCustomer { id: number; email: string; name: string }

const searchCustomers = (q: string) =>
  api<Paged<OwnerCustomer>>('GET', `/api/admin/customers?${new URLSearchParams({ page: '1', per_page: '25', sort: 'email', dir: 'asc', q })}`).then((r) => r.items);

/** line: as it was when the page opened; the form is compared with it (lib/linePatch.ts). */
/** A line's password as the page shows it once after saving, to an account that cannot read passwords later. */
interface PasswordOnce { username: string; password: string; done: () => void }

/** How many titles the age lock knows no age of, and where they get one. */
function UnratedTitles({ held }: { held: boolean }) {
  const { t } = useI18n();
  const q = useQuery({ queryKey: ['titles-unrated'], queryFn: () => api<{ titles: number }>('GET', '/api/admin/titles/unrated'), staleTime: 60_000 });
  if (!q.data?.titles) return null;
  return (
    <Alert tone={held ? 'info' : 'warning'}>
      {t(held ? 'admin.age_none_held' : 'admin.age_none_open', { n: q.data.titles.toLocaleString(formatLocale()) })}
      {' '}{t('admin.age_none_how')}{' '}
      <Link to="/movies" className="font-medium text-primary hover:underline">{t('admin.nav_movies')}</Link>,{' '}
      <Link to="/series" className="font-medium text-primary hover:underline">{t('admin.nav_series')}</Link>.
    </Alert>
  );
}

function LineForm({ line, kind, onClose, onCreated, onAccess, onMessage, onPackage, onConvert, onPassword }: { line?: User; kind: 'line' | 'mag'; onClose: () => void; onCreated: (id: number) => void; onAccess?: () => void; onMessage?: () => void; onPackage?: () => void; onConvert?: () => void; onPassword?: (p: PasswordOnce) => void }) {
  const [addonsOpen, setAddonsOpen] = useState(false);
  const { t, lang, supported, languageName } = useI18n();
  const { isStaff, admin } = useAuth();
  const unlimited = useMyPlan(!isStaff).data?.plan?.status === 'active' && !isStaff;
  const [expTouched, setExpTouched] = useState(false);
  const save = useSaveUser();
  const devices = useLineDevices(line?.id ?? null);
  const saveDevices = useSetLineDevices();
  const [macs, setMacs] = useState('');
  const [macsTouched, setMacsTouched] = useState(false);
  const macText = macsTouched ? macs : (devices.data?.[0]?.mac ?? '');
  const bouquets = useBouquets();
  const packages = usePackages();
  const accounts = useAccounts(isStaff);
  const toast = useToast();
  const confirm = useConfirm();
  const edit = !!line;
  const mag = kind === 'mag';
  // a reseller's permissions (its group, its own, every account above): the team always may
  const mayRestrict = isStaff || admin?.reseller_permissions?.edit_restrictions !== false;
  const seesPasswords = isStaff || admin?.reseller_permissions?.see_passwords !== false;
  // a new line: only the packages for its kind (a line keeps the package it has)
  const choices = (packages.data ?? []).filter((p) => p.enabled && (!!line || !p.line_kinds || p.line_kinds === 'all' || p.line_kinds === kind));

  const [username, setUsername] = useState(line?.username ?? '');
  const [genName, setGenName] = useState(false);
  const [generated, setGenerated] = useState('');
  const generateName = (keepTyped: boolean) => {
    setGenName(true);
    void freeUsername().then((n) => {
      setGenerated(n);
      setUsername((cur) => (keepTyped && cur !== '' ? cur : n));
    }).finally(() => setGenName(false));
  };
  // A typed name is checked once typing pauses, not on every key; the line's
  // own name and a freshly generated one are known to be fine.
  const typedName = username.trim();
  const [checkName, setCheckName] = useState('');
  useEffect(() => { const h = setTimeout(() => setCheckName(typedName), 500); return () => clearTimeout(h); }, [typedName]);
  const nameCheck = useQuery({
    queryKey: ['line-username-check', checkName],
    queryFn: () => api<{ valid: boolean; taken: boolean }>('GET', `/api/admin/lines/username?name=${encodeURIComponent(checkName)}`),
    enabled: !mag && checkName !== '' && checkName !== line?.username && checkName !== generated,
    retry: false, staleTime: 10_000,
  });
  const nameState = nameCheck.data && checkName === typedName ? nameCheck.data : null;
  const nameError = nameState && !nameState.valid ? t('admin.username_invalid') : nameState?.taken ? t('admin.username_taken') : null;
  const renamed = edit && typedName !== line!.username;
  // A new line starts with a free generated name (unless one was typed meanwhile).
  useEffect(() => {
    if (!edit && !mag) generateName(true);
  }, [edit, mag]); // eslint-disable-line react-hooks/exhaustive-deps
  const [password, setPassword] = useState(edit ? '' : randomPassword());
  const [showPw, setShowPw] = useState(!edit);
  const [pkgId, setPkgId] = useState<number>(line?.package_id ?? (isStaff ? 0 : choices[0]?.id ?? 0));
  const [pickedPkg, setPickedPkg] = useState(false); // chosen here, not the default
  // Packages usually arrive after the first render: a reseller's new line takes the first one once they do.
  useEffect(() => {
    if (!edit && !isStaff && !pkgId && choices.length > 0) setPkgId(choices[0].id);
  }, [edit, isStaff, pkgId, choices]);
  const [notes, setNotes] = useState(line?.notes ?? '');
  const [adminNotes, setAdminNotes] = useState(line?.admin_notes ?? '');
  const [vodMode, setVodMode] = useState<string>(line?.vod_mode ?? 'auto');
  const [vodLang, setVodLang] = useState<string>(line?.vod_language ?? '');
  const [vodListing, setVodListing] = useState<string>(line?.vod_listing ?? '');
  const [status, setStatus] = useState<string>(line?.status ?? 'active');
  const [userLang, setUserLang] = useState(line?.lang_preference ?? lang);
  // staff-only fields
  const [maxConn, setMaxConn] = useState(line?.max_connections ?? 1);
  const [exp, setExp] = useState(line ? dateField(line.exp_date) : addMonths(1));
  const [trial, setTrial] = useState(line?.is_trial ?? false);
  const [bouquetIds, setBouquetIds] = useState<number[]>(line?.bouquet_ids ?? []);
  // its last bouquet taken away: allowed, but the line then sees everything
  const bouquetsCleared = isStaff && edit && (line?.bouquet_ids?.length ?? 0) > 0 && bouquetIds.length === 0;
  // Owner: a reseller ("r:<id>"), a customer ("c:<id>"; "c:" = not chosen yet) or "" = the operator (the panel owner).
  const [ownerKey, setOwnerKey] = useState<string>(ownerKeyOf(line));
  const [customer, setCustomer] = useState<OwnerCustomer | null>(line?.customer_id ? { id: line.customer_id, email: line.customer_email, name: '' } : null);
  const [adultMode, setAdultMode] = useState<string>(line?.adult_mode ?? '');
  const [adultPin, setAdultPin] = useState('');
  const [agePin, setAgePin] = useState(line?.age_pin ?? 0);
  const [ageUnrated, setAgeUnrated] = useState(line?.age_unrated ?? false);
  const [ageLeaveOut, setAgeLeaveOut] = useState(line?.age_leave_out ?? false);
  const [pinRemoved, setPinRemoved] = useState(false);
  const [parentPin, setParentPin] = useState(line?.parent_pin ?? '');
  const boxPinHidden = !!line?.parent_pin_set && line.parent_pin == null; // one is set, but not for this account to see
  const boxPinOpen = parentPin === '0000' || (!parentPin && !boxPinHidden);
  const [ips, setIps] = useState((line?.allowed_ips ?? []).join('\n'));
  const [countries, setCountries] = useState<string[]>(line?.allowed_countries ?? []);
  const [uas, setUas] = useState((line?.allowed_uas ?? []).join('\n'));
  const [ispLock, setIspLock] = useState(line?.isp_lock ?? false);
  const [resetIsp, setResetIsp] = useState(false);
  const [allowVpn, setAllowVpn] = useState(line?.allow_vpn ?? false);
  const [playScheme, setPlayScheme] = useState<PlayScheme>(line?.play_scheme ?? 'auto');
  const [delivery, setDelivery] = useState(() => deliveryOf(line)); // the team's: how the line is served
  const [showLimits, setShowLimits] = useState(!!(line?.allowed_ips?.length || line?.allowed_countries?.length || line?.allowed_uas?.length));
  const [showOrder, setShowOrder] = useState(false);
  const limitCount = [ips.trim(), countries.length, !mag && uas.trim()].filter(Boolean).length;
  const listOf = (s: string) => s.split(/[\n,]/).map((x) => x.trim()).filter(Boolean);
  const [error, setError] = useState<string | null>(null);
  // the rules the line has from its package (not set on the line itself), by their names in this card
  const fromPackage = (line?.package_rules ?? []).filter((r) => !(mag && r === 'apps') && (isStaff || r !== 'vpn'))
    .filter((r) => !deliveryRuleNames[r])
    .map((r) => t(({ countries: 'admin.restrict_countries', apps: 'admin.restrict_uas', isp_lock: 'admin.isp_lock', vpn: 'admin.allow_vpn' } as Record<string, string>)[r] ?? r));
  const deliveryFromPackage = (line?.package_rules ?? []).filter((r) => deliveryRuleNames[r]).map((r) => t(deliveryRuleNames[r]));

  // the line's own time while its date is not changed, else the end of the chosen day
  const expAt = line && exp === dateField(line.exp_date) ? line.exp_date : exp ? endOfDay(exp) : null;
  // an end set by hand takes the line's add-ons along
  const addonsFollow = !!line && (line.addon_ids ?? []).length > 0 && exp !== dateField(line.exp_date);
  const pkg = choices.find((p) => p.id === pkgId);
  // A new line starts with its package's access rules; they are shown here and can be changed before it is made.
  const pkgUas = useMemo(() => (mag ? [] : pkg?.allowed_uas ?? []), [mag, pkg]); // a MAG line takes no apps: the field is not shown
  const pkgCountries = useMemo(() => pkg?.allowed_countries ?? [], [pkg]);
  const [rulesOf, setRulesOf] = useState(0); // the package whose defaults the form took
  useEffect(() => {
    if (edit || !pkg || rulesOf === pkg.id) return;
    setRulesOf(pkg.id);
    setCountries(pkgCountries);
    setUas(pkgUas.join('\n'));
    setIspLock(pkg.isp_lock ?? false);
    setAllowVpn(pkg.allow_vpn ?? false);
    setDelivery(deliveryOf(pkg));
    if (pkgCountries.length > 0 || pkgUas.length > 0) setShowLimits(true);
  }, [edit, pkg, rulesOf, pkgCountries, pkgUas]);
  const rulesEntered = !sameList(countries, pkgCountries) || (!mag && !sameList(listOf(uas), pkgUas)) || ispLock !== (pkg?.isp_lock ?? false) || (isStaff && allowVpn !== (pkg?.allow_vpn ?? false))
    || (isStaff && !sameDelivery(delivery, deliveryOf(pkg)));
  // A reseller chooses among the bouquets of the line's package (new line: the chosen package; edit: the line's own):
  // all ticked on a new line, the line's own on edit (all when it has none of them, i.e. sees everything).
  const bqPkg = isStaff ? undefined : edit ? (packages.data ?? []).find((p) => p.id === line?.package_id) : pkg;
  const pkgBq = useMemo(() => bqPkg?.bouquets ?? [], [bqPkg]);
  const defaultBq = useMemo(() => {
    const all = pkgBq.map((b) => b.id);
    const own = edit ? all.filter((id) => line?.bouquet_ids?.includes(id)) : [];
    return own.length > 0 ? own : all;
  }, [pkgBq, edit, line?.bouquet_ids]);
  const [pickedBq, setPickedBq] = useState<number[] | null>(null); // null: the default above
  const resellerBq = pickedBq ?? defaultBq;
  // A package fills in duration, connections and bouquets (staff can still change them).
  const choosePackage = (id: number) => {
    setPickedPkg(true);
    setPkgId(id);
    setPickedBq(null); // another package: all of its bouquets
    const p = choices.find((x) => x.id === id);
    if (p && !edit && unlimited && !expTouched) {
      const d = new Date(); d.setDate(d.getDate() + p.duration_days); setExp(toDateInput(d));
    }
    if (p && isStaff && !edit) {
      setMaxConn(p.max_connections);
      const d = new Date(); d.setDate(d.getDate() + p.duration_days); setExp(toDateInput(d));
      setTrial(p.is_trial);
      setBouquetIds(p.bouquet_ids);
    }
  };

  // An edit sends what was changed in the form, nothing else (lib/linePatch.ts).
  const patch: UserInput = {};
  if (line) {
    Object.assign(patch, linePatch(line, {
      ...lineFields(line), username: mag ? line.username : typedName, notes, status, lang_preference: userLang, adult_mode: adultMode, vod_language: vodLang, vod_listing: vodListing,
      allowed_ips: listOf(ips), allowed_countries: countries, allowed_uas: mag ? line.allowed_uas ?? [] : listOf(uas), isp_lock: ispLock, allow_vpn: isStaff ? allowVpn : line.allow_vpn, play_scheme: playScheme, parent_pin: parentPin,
      age_pin: agePin, age_unrated: agePin > 0 && ageUnrated, age_leave_out: agePin > 0 && ageLeaveOut,
      ...(isStaff ? { admin_notes: adminNotes.trim(), vod_mode: vodMode, max_connections: mag ? line.max_connections : maxConn, exp, is_trial: trial, bouquet_ids: bouquetIds, owner: ownerKey } : {}),
    }));
    if (isStaff) Object.assign(patch, deliveryPatch(line, delivery));
    if (password && !mag) patch.password = password;
    if (resetIsp) patch.reset_isp = true;
    if (adultPin) patch.adult_pin = adultPin;
    else if (pinRemoved) patch.adult_pin = '';
    if (!isStaff && pickedBq && (pickedBq.length !== defaultBq.length || pickedBq.some((id) => !defaultBq.includes(id)))) patch.bouquet_ids = pickedBq;
  }
  const dirty = !edit || macsTouched || Object.keys(patch).length > 0;
  // a new line counts as changed once something was entered: not by its generated name and password,
  // its default package and dates
  const entered = (typedName !== '' && typedName !== generated) || !!(notes || adminNotes || macs || adultPin || parentPin || adultMode || ips.trim())
    || rulesEntered || pickedPkg || status !== 'active' || trial || bouquetIds.length > 0 || pickedBq !== null || ownerKey !== ''
    || maxConn !== 1 || exp !== addMonths(1) || vodMode !== 'auto' || playScheme !== 'auto' || vodLang !== '' || vodListing !== '';
  const leave = useLeaveGuard(edit ? dirty : entered);

  const submit = async () => {
    setError(null);
    const macList = macs.trim() ? [macs.trim()] : []; // one box per MAG line
    if (mag && macList.length === 0 && (!edit || macsTouched)) { setError(t('admin.mag_need_mac')); return; }
    if (!mag && nameError) { setError(nameError); return; }
    if (adultPin && !/^[0-9]{4,8}$/.test(adultPin)) { setError(t('error.adult_pin_format')); return; }
    if (parentPin && !/^[0-9]{4}$/.test(parentPin)) { setError(t('admin.parent_pin_format')); return; }
    if (agePin > 0 && !adultPin && !(line?.adult_pin_set && !pinRemoved)) { setError(t('error.age_lock_needs_pin')); return; }
    if (!isStaff && pkgBq.length > 0 && resellerBq.length === 0) { setError(t('error.line_bouquet_required')); return; }
    if (isStaff && ownerKey === 'c:') { setError(t('admin.owner_customer_need')); return; }
    const body: UserInput = edit ? patch : { notes, lang_preference: userLang };
    if (!edit) {
      if (password && !mag) body.password = password;
      if (mag) { body.kind = 'mag'; body.macs = macList; } else body.username = typedName;
      if (pkgId) body.package_id = pkgId;
      if (status !== 'active') body.status = status;
      if (listOf(ips).length > 0) body.allowed_ips = listOf(ips);
      // with a package the rules are sent as the form shows them: what is left out would be the package's default
      if (countries.length > 0 || pkg) body.allowed_countries = countries;
      if (!mag && (listOf(uas).length > 0 || pkg)) body.allowed_uas = listOf(uas);
      if (ispLock || pkg) body.isp_lock = ispLock;
      if (isStaff && (allowVpn || pkg)) body.allow_vpn = allowVpn; // the team's to set
      if (playScheme !== 'auto') body.play_scheme = playScheme;
      if (adultMode) body.adult_mode = adultMode;
      if (vodLang) body.vod_language = vodLang;
      if (vodListing) body.vod_listing = vodListing;
      if (adultPin) body.adult_pin = adultPin;
      if (agePin > 0) Object.assign(body, { age_pin: agePin, age_unrated: ageUnrated, age_leave_out: ageLeaveOut });
      if (mag && parentPin) body.parent_pin = parentPin;
      // Unlimited plan: any expiry (without a change the package's duration).
      if (unlimited && expTouched && exp) body.exp_date = endOfDay(exp);
      if (!isStaff && pkgBq.length > 0) body.bouquet_ids = resellerBq;
      if (isStaff) {
        if (adminNotes.trim()) body.admin_notes = adminNotes.trim();
        if (vodMode !== 'auto') body.vod_mode = vodMode;
        if (pkg || !sameDelivery(delivery, deliveryOf())) Object.assign(body, deliveryBody(delivery)); // with a package as the form shows them, like the access rules
        Object.assign(body, { max_connections: mag ? 1 : maxConn, is_trial: trial, bouquet_ids: bouquetIds, exp_date: exp ? endOfDay(exp) : null }, ownerInput(ownerKey));
      }
    }
    if (bouquetsCleared && !(await confirm({ title: t('admin.line_bouquets_cleared_title'), description: t('admin.line_bouquets_cleared'),
      confirmLabel: t('admin.save'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    try {
      const u = await save.mutateAsync({ id: line?.id, body });
      if (edit && mag && macsTouched) await saveDevices.mutateAsync({ id: u.id, macs: macList });
      toast(edit ? t('admin.saved') : t('admin.line_created', { name: u.username }));
      // without "See line passwords" the password it just set is shown this once
      const done = () => leave(() => (edit ? onClose() : onCreated(u.id))); // saved: back to the list
      if (!seesPasswords && !mag && body.password && onPassword) onPassword({ username: u.username, password: body.password, done });
      else done();
    } catch (e) { setError((e as Error).message); }
  };

  const ownerChoices = (accounts.data ?? []).filter((a) => isResellerRole(a.role));
  const cost = !isStaff && !edit && !unlimited ? pkg?.credits ?? 0 : 0;
  const insufficient = !isStaff && !edit && !unlimited && !!pkg && (admin?.credits ?? 0) < pkg.credits;
  return (
    <form onSubmit={(e) => { e.preventDefault(); submit(); }} noValidate>
      <Link to="/lines" className="mb-3 inline-flex items-center gap-1 text-sm text-muted hover:text-text"><ArrowLeft className="size-3.5" />{t('admin.nav_lines')}</Link>
      <PageHeader icon={edit ? false : undefined}
        title={<span className="flex items-center gap-2">{mag && <Badge tone="info"><MonitorPlay className="size-3" />MAG</Badge>}{edit ? magName(line!.username, macText) : t(mag ? 'admin.new_mag_line' : 'admin.new_line')}</span>}
        description={edit ? t('admin.edit_line') : t(mag ? 'admin.mag_line_sub' : 'admin.lines_sub')}
        actions={edit && <>
          {onConvert && <Button icon={mag ? <KeyRound /> : <MonitorPlay />} onClick={onConvert}>{t(mag ? 'admin.convert_to_line' : 'admin.convert_to_mag')}…</Button>}
          {onMessage && <Button icon={<MonitorCog />} onClick={onMessage}>{t('admin.box_actions')}…</Button>}
          {onAccess && <Button icon={<Link2 />} onClick={onAccess}>{t('admin.access_short')}</Button>}
        </>} />
      {error && <Alert tone="danger" className="mb-4">{error}</Alert>}
      <div className="grid items-start gap-4 lg:grid-cols-2">
      <div className="space-y-4">
      <Card><CardHeader title={t('admin.section_account')} /><CardBody className="space-y-4">
        {mag ? <StbDevicesSection lineId={line?.id} value={macText} onChange={(v) => { setMacs(v); setMacsTouched(true); }} onBox={onMessage} /> : <>
        <Field label={t('admin.f_username')} required error={nameError} hint={renamed && typedName ? t('admin.username_rename_hint') : undefined}>
          {(id) => (
            <div className="flex gap-2">
              <div className="flex-1"><Input id={id} value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off" className="font-mono" aria-invalid={!!nameError} /></div>
              {!edit && <Button icon={<RefreshCw />} onClick={() => generateName(false)} loading={genName} aria-label={t('admin.generate')} />}
            </div>
          )}
        </Field>
        <Field label={t('admin.f_password')} required={!edit} hint={[edit ? t('admin.f_password_keep') : '', seesPasswords ? '' : t('admin.password_once_hint')].filter(Boolean).join(' ') || undefined}>
          {(id) => (
            <div className="flex gap-2">
              <div className="flex-1">
                <Input id={id} type={showPw ? 'text' : 'password'} value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" className="font-mono"
                  trailing={<Button variant="ghost" size="icon-sm" onClick={() => setShowPw((s) => !s)} icon={showPw ? <EyeOff /> : <Eye />} aria-label={t(showPw ? 'admin.hide' : 'admin.show')} />} />
              </div>
              <Button icon={<KeyRound />} onClick={() => { setPassword(randomPassword()); setShowPw(true); }}>{t('admin.generate')}</Button>
            </div>
          )}
        </Field>
        </>}
        <Field label={t('admin.notes')} hint={t(isStaff ? 'admin.line_notes_hint_staff' : 'admin.notes_hint')}>{(id) => <Input id={id} value={notes} onChange={(e) => setNotes(e.target.value)} />}</Field>
        {isStaff && (
          <Field label={t('admin.admin_notes')} hint={t('admin.admin_notes_hint')}>
            {(id) => <Textarea id={id} rows={3} value={adminNotes} onChange={(e) => setAdminNotes(e.target.value)} />}
          </Field>
        )}
      </CardBody></Card>

      {!edit && (
        <Card><CardHeader title={t('admin.col_package')} /><CardBody className="space-y-3">
          {choices.length === 0 && !isStaff ? <Alert tone="warning">{t('admin.no_packages')}</Alert> : (
            <Select value={pkgId} onChange={(e) => choosePackage(Number(e.target.value))} aria-label={t('admin.col_package')}>
              {isStaff && <option value={0}>{t('admin.custom_line')}</option>}
              {choices.map((p) => <option key={p.id} value={p.id}>{packageLabel(p, t)}</option>)}
            </Select>
          )}
          {insufficient && <Alert tone="danger">{t('error.insufficient_credits')}</Alert>}
          {!isStaff && !edit && !unlimited && pkg && pkg.credits === 0 && <p className="text-xs text-muted">{t('admin.pkg_free_hint')}</p>}
          {unlimited && (
            <Field label={t('admin.f_expires')} hint={expTouched && exp ? fmtRelative(endOfDay(exp), lang) : t('admin.plan_expiry_hint')}>
              {(id) => <Input id={id} type="date" value={exp} onChange={(e) => { setExpTouched(true); setExp(e.target.value); }} />}
            </Field>
          )}
        </CardBody></Card>
      )}

      {edit && line && onPackage && (
        <Card><CardHeader title={t('admin.col_package')} /><CardBody className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <span className="min-w-0 truncate font-medium">{(packages.data ?? []).find((p) => p.id === line.package_id)?.name ?? t('admin.change_package_no_package')}</span>
            <Button icon={<PackageIcon />} disabled={dirty} onClick={onPackage}>{t('admin.change_package')}…</Button>
          </div>
          <p className="text-[13px] text-muted">{t(dirty ? 'admin.change_package_save_first' : isStaff ? 'admin.change_package_hint_staff' : 'admin.change_package_hint')}</p>
          {line.package_id != null && (
            <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-3">
              <span className="min-w-0 truncate">{t('admin.addons')}: <span className="font-medium">{(line.addon_ids ?? []).length}</span></span>
              <Button icon={<Puzzle />} disabled={dirty} onClick={() => setAddonsOpen(true)}>{t('admin.addons')}…</Button>
            </div>
          )}
          {addonsOpen && <LineAddonsModal line={line} onClose={() => setAddonsOpen(false)} />}
        </CardBody></Card>
      )}

      <Card><CardHeader title={t('admin.section_subscription')} /><CardBody className="space-y-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('admin.f_status')}>
            {(id) => (
              <Select id={id} value={status} onChange={(e) => setStatus(e.target.value)}>
                {(isStaff ? ['active', 'disabled', 'banned'] : ['active', 'disabled']).map((s) => <option key={s} value={s}>{t(`admin.status_${s}`)}</option>)}
              </Select>
            )}
          </Field>
          <Field label={t('admin.f_language')}>
            {(id) => <Select id={id} value={userLang} onChange={(e) => setUserLang(e.target.value)}>{supported.map((c) => <option key={c} value={c}>{languageName(c)}</option>)}</Select>}
          </Field>
        </div>
        {isStaff && <>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('admin.f_expires')} hint={line?.start_hours ? t('admin.codes_edit_hint', { time: fromFirstUse(waitingDays(line), t) }) : expAt ? `${dateTime(expAt)} · ${fmtRelative(expAt, lang)}` : t('admin.f_expires_hint')}>
              {(id) => <Input id={id} type="date" value={exp} onChange={(e) => setExp(e.target.value)} />}
            </Field>
            {mag ? (
              <Field label={t('admin.f_max_connections')} hint={t('admin.mag_one_connection')}>
                {(id) => <Input id={id} value="1" disabled className="tabular w-16! text-center" />}
              </Field>
            ) : <Field label={t('admin.f_max_connections')} hint={t('admin.f_max_hint')}>
              {(id) => (
                <div className="flex items-center gap-1.5">
                  <Button size="icon" icon={<Minus />} onClick={() => setMaxConn((n) => Math.max(0, n - 1))} aria-label={t('admin.minus_one')} />
                  <NumberInput id={id} min={0} value={maxConn} onChange={(v) => setMaxConn(v)} className="tabular w-16! text-center" />
                  <Button size="icon" icon={<Plus />} onClick={() => setMaxConn((n) => n + 1)} aria-label={t('admin.plus_one')} />
                </div>
              )}
            </Field>}
          </div>
          {addonsFollow && <Alert tone="info">{t(exp ? 'admin.addons_follow_end' : 'admin.addons_follow_no_end')}</Alert>}
          <Switch checked={trial} onChange={setTrial} label={t('admin.f_trial')} description={t('admin.trial_desc')} />
          <Field label={t('admin.col_owner')} hint={t('admin.owner_hint')}>
            {(id) => (
              <Select id={id} value={ownerKey.startsWith('c:') ? 'c:' : ownerKey} onChange={(e) => setOwnerKey(e.target.value === 'c:' && customer ? `c:${customer.id}` : e.target.value)}>
                <option value="">{t('admin.owner_operator')}</option>
                {ownerChoices.length > 0 && (
                  <optgroup label={t('admin.nav_resellers')}>
                    {ownerChoices.map((a) => <option key={a.id} value={`r:${a.id}`}>{a.username} · {t(`admin.role_${a.role}`)}</option>)}
                  </optgroup>
                )}
                <option value="c:">{t('admin.owner_customer')}</option>
              </Select>
            )}
          </Field>
          {ownerKey.startsWith('c:') && (
            <Field label={t('admin.customer')} required>
              {(id) => (
                <ComboBox<OwnerCustomer> id={id} value={customer} onChange={(c) => { setCustomer(c); setOwnerKey(c ? `c:${c.id}` : 'c:'); }} search={searchCustomers}
                  getKey={(c) => c.id} getLabel={(c) => (c.name ? `${c.name} · ${c.email}` : c.email)}
                  placeholder={t('admin.owner_customer_ph')} minCharsLabel={t('admin.tk_channel_min', { n: 2 })} emptyLabel={t('admin.owner_customer_none')}
                  loadingLabel={t('admin.tk_channel_searching')} errorLabel={t('admin.tk_channel_failed')} clearLabel={t('admin.owner_customer_clear')} />
              )}
            </Field>
          )}
          <Field label={t('admin.line_vod_mode')} hint={t(`admin.line_vod_mode_${vodMode}_hint`)}>
            {(id) => (
              <Select id={id} value={vodMode} onChange={(e) => setVodMode(e.target.value)}>
                {['auto', 'direct', 'variant'].map((m) => <option key={m} value={m}>{t(`admin.line_vod_mode_${m}`)}</option>)}
              </Select>
            )}
          </Field>
        </>}
        <Field label={t('admin.vod_language')} hint={t('admin.line_vod_language_hint')}>
          {(id) => (
            <Select id={id} value={vodLang} onChange={(e) => setVodLang(e.target.value)}>
              <option value="">{t('admin.line_vod_language_inherit')}</option>
              {LANGUAGES.map(([code, label]) => <option key={code} value={code}>{label}</option>)}
            </Select>
          )}
        </Field>
        <Field label={t('admin.set_vod_listing')} hint={t(`admin.vod_listing_${vodListing || 'default'}_hint`)}>
          {(id) => (
            <Select id={id} value={vodListing} onChange={(e) => setVodListing(e.target.value)}>
              <option value="">{t('admin.vod_listing_default')}</option>
              {['each', 'work'].map((m) => <option key={m} value={m}>{t(`admin.vod_listing_${m}`)}</option>)}
            </Select>
          )}
        </Field>
      </CardBody></Card>

      <Card><CardHeader title={t('admin.adult_section')} /><CardBody className="space-y-4">
        <Field label={t('admin.adult_mode')} hint={t(`admin.adult_mode_${adultMode || 'default'}_hint`)}>
          {(id) => (
            <Select id={id} value={adultMode} onChange={(e) => setAdultMode(e.target.value)}>
              {!edit && <option value="">{t('admin.adult_mode_default')}</option>}
              {['allow', 'pin', 'hide'].map((m) => <option key={m} value={m}>{t(`admin.adult_mode_${m}`)}</option>)}
            </Select>
          )}
        </Field>
        <Field label={t('admin.age_lock')} hint={t('admin.age_lock_hint')}>
          {(id) => (
            <Select id={id} value={agePin} onChange={(e) => setAgePin(Number(e.target.value))}>
              <option value={0}>{t('admin.age_lock_off')}</option>
              {[...new Set([6, 12, 16, 18, agePin])].filter((n) => n > 0).sort((a, b) => a - b).map((n) => <option key={n} value={n}>{t('admin.age_lock_from', { n })}</option>)}
            </Select>
          )}
        </Field>
        {agePin > 0 && <>
          <Switch checked={ageUnrated} onChange={setAgeUnrated} label={t('admin.age_unrated')} description={t('admin.age_unrated_desc')} />
          <Switch checked={ageLeaveOut} onChange={setAgeLeaveOut} label={t('admin.age_leave_out')} description={t('admin.age_leave_out_desc')} />
          {isStaff && <UnratedTitles held={ageUnrated} />}
        </>}
        {((adultMode !== 'hide' && adultMode !== 'allow') || agePin > 0) && (
          <Field label={t('admin.adult_pin')} hint={line?.adult_pin_set && !pinRemoved ? t('admin.adult_pin_keep') : t(agePin > 0 ? 'admin.age_lock_pin_hint' : 'admin.adult_pin_hint')}>
            {(id) => (
              <div className="flex gap-2">
                <div className="flex-1">
                  <Input id={id} value={adultPin} inputMode="numeric" maxLength={8} autoComplete="off" className="font-mono tracking-widest"
                    placeholder={line?.adult_pin_set && !pinRemoved ? '••••' : ''}
                    onChange={(e) => setAdultPin(e.target.value.replace(/[^0-9]/g, ''))} />
                </div>
                {line?.adult_pin_set && !pinRemoved && !adultPin && (
                  <Button icon={<Trash2 />} onClick={() => setPinRemoved(true)}>{t('admin.adult_pin_remove')}</Button>
                )}
              </div>
            )}
          </Field>
        )}
        {mag && (
          <Field label={t('admin.parent_pin')} hint={t(agePin > 0 && boxPinOpen ? 'admin.parent_pin_age' : 'admin.parent_pin_hint')}>
            {(id) => <Input id={id} value={parentPin} inputMode="numeric" maxLength={4} autoComplete="off" placeholder="0000" className="font-mono tracking-widest"
              onChange={(e) => setParentPin(e.target.value.replace(/[^0-9]/g, ''))} />}
          </Field>
        )}
      </CardBody></Card>

      </div>
      <div className="space-y-4">
      {isStaff && (
        <Card><CardHeader title={t('admin.nav_bouquets')} actions={(bouquets.data ?? []).length > 0 && (
          <span className="flex gap-1">
            <Button size="sm" variant="ghost" disabled={bouquetIds.length === (bouquets.data ?? []).length} onClick={() => setBouquetIds((bouquets.data ?? []).map((b) => b.id))}>{t('admin.select_all')}</Button>
            <Button size="sm" variant="ghost" disabled={bouquetIds.length === 0} onClick={() => setBouquetIds([])}>{t('admin.select_none')}</Button>
          </span>
        )} /><CardBody className="space-y-3">
          {bouquetsCleared ? <Alert tone="warning">{t('admin.line_bouquets_cleared')}</Alert>
            : <p className="text-[13px] text-muted">{bouquetIds.length === 0 ? t('admin.user_bouquets_none') : t(bouquetIds.length === 1 ? 'admin.user_bouquets_some_one' : 'admin.user_bouquets_some', { n: bouquetIds.length })}</p>}
          <CheckList value={bouquetIds} onChange={setBouquetIds} maxHeight={420} emptyLabel={t('admin.no_results')} searchPlaceholder={t('admin.search')} allLabel={t('admin.select_all')}
            options={(bouquets.data ?? []).map((b) => ({ id: b.id, label: b.name, hint: bouquetHint(t, b) }))} />
          {edit && line && <>
            <button type="button" onClick={() => setShowOrder((v) => !v)} className="flex items-center gap-1 text-[13px] font-medium text-primary hover:underline">
              <ChevronDown className={cn('size-4 transition-transform', showOrder && 'rotate-180')} />{t('admin.bq_order_title')}
            </button>
            {showOrder && <LineBouquetOrder base={`/api/admin/lines/${line.id}`} />}
          </>}
        </CardBody></Card>
      )}
      {!isStaff && bqPkg && (
        <Card><CardHeader title={t('admin.nav_bouquets')} /><CardBody className="space-y-3">
          {pkgBq.length === 0 ? <p className="text-[13px] text-muted">{t('admin.line_pkg_no_bouquets')}</p> : <>
            <p className="text-[13px] text-muted">{t('admin.line_pkg_bouquets_hint')}</p>
            {resellerBq.length === 0
              ? <Alert tone="warning">{t('error.line_bouquet_required')}</Alert>
              : <p className="text-[13px] text-muted">{t('admin.line_pkg_bouquets_count', { n: resellerBq.length, total: pkgBq.length })}</p>}
            <CheckList value={resellerBq} onChange={setPickedBq} maxHeight={420} emptyLabel={t('admin.no_results')} searchPlaceholder={t('admin.search')} allLabel={t('admin.select_all')}
              options={pkgBq.map((b) => ({ id: b.id, label: b.name }))} />
          </>}
        </CardBody></Card>
      )}
      <Card><CardHeader title={t('admin.restrict_section')} /><CardBody className="space-y-4">
        {!edit && pkg && <p className="text-[13px] text-muted">{t('admin.line_rules_new')}</p>}
        {edit && !!line?.package_id && fromPackage.length > 0 && <p className="text-[13px] text-muted">{t('admin.line_rules_from_package', { rules: fromPackage.join(', ') })}</p>}
        {!mayRestrict && <Alert tone="info">{t('admin.restrict_off')}</Alert>}
        {mayRestrict && <button type="button" onClick={() => setShowLimits((v) => !v)} className="flex w-full items-center gap-2 rounded-md border border-border bg-surface-2 px-3 py-2 text-left text-[13px] hover:bg-surface-3">
          <span className="min-w-0 flex-1">
            <span className="block font-medium text-text">{t('admin.limits_title')}</span>
            <span className="block text-muted">{limitCount === 0 ? t('admin.limits_none') : t('admin.limits_some', { n: limitCount })}</span>
          </span>
          <ChevronDown className={cn('size-4 shrink-0 text-muted transition-transform', showLimits && 'rotate-180')} />
        </button>}
        {mayRestrict && showLimits && <div className="space-y-4 border-l-2 border-border pl-4">
        <p className="text-[13px] text-muted">{t('admin.restrict_hint')}</p>
        <Field label={t('admin.restrict_ips')} hint={t('admin.restrict_ips_hint')}>
          {(id) => <Textarea id={id} rows={2} value={ips} onChange={(e) => setIps(e.target.value)} placeholder={'203.0.113.7\n198.51.100.0/24'} className="font-mono text-[13px]" />}
        </Field>
        <Field label={t('admin.restrict_countries')} hint={`${t('admin.restrict_countries_hint')} ${t('admin.restrict_countries_own')}`}>
          {() => <CountryPicker value={countries} onChange={setCountries} />}
        </Field>
        {!mag && <Field label={t('admin.restrict_uas')} hint={t('admin.restrict_uas_hint')}>
          {(id) => <Textarea id={id} rows={2} value={uas} onChange={(e) => setUas(e.target.value)} placeholder={'TiviMate\nIPTVSmarters'} className="font-mono text-[13px]" />}
        </Field>}
        </div>}
        <Switch checked={ispLock} onChange={setIspLock} disabled={!mayRestrict} label={t('admin.isp_lock')} description={t('admin.isp_lock_desc')} />
        {mayRestrict && ispLock && line?.isp_lock && (
          <div className="flex items-center gap-3 rounded-md border border-border bg-surface-2 px-3 py-2 text-[13px]">
            <span className="min-w-0 flex-1 truncate">{line.isp_asn && !resetIsp ? <>{t('admin.isp_locked_to')} <b className="font-medium text-text">{line.isp_name || 'AS' + line.isp_asn}</b> <span className="text-muted">AS{line.isp_asn}</span></> : <span className="text-muted">{t('admin.isp_not_yet')}</span>}</span>
            {!!line.isp_asn && !resetIsp && <Button size="sm" variant="ghost" onClick={() => setResetIsp(true)}>{t('admin.isp_reset')}</Button>}
          </div>
        )}
        {isStaff && <Switch checked={allowVpn} onChange={setAllowVpn} label={t('admin.allow_vpn')} description={t('admin.allow_vpn_desc')} />}
        <Field label={t('admin.line_play_scheme')} hint={t(`admin.line_play_scheme_${playScheme}_hint`)}>
          {(id) => (
            <Select id={id} value={playScheme} onChange={(e) => setPlayScheme(e.target.value as PlayScheme)}>
              {PLAY_SCHEMES.map((m) => <option key={m} value={m}>{t(`admin.line_play_scheme_${m}`)}</option>)}
            </Select>
          )}
        </Field>
      </CardBody></Card>
      {isStaff && (
        <Card><CardHeader title={t('admin.ld_title')} description={t('admin.ld_sub')} /><CardBody className="space-y-4">
          {edit && !!line?.package_id && deliveryFromPackage.length > 0 && <p className="text-[13px] text-muted">{t('admin.line_rules_from_package', { rules: deliveryFromPackage.join(', ') })}</p>}
          <DeliveryFields value={delivery} onChange={setDelivery} mag={mag} />
        </CardBody></Card>
      )}

      </div>
      </div>
      <FormBar onCancel={onClose} saveLabel={edit ? t('admin.save') : t('admin.create')} saving={save.isPending} disabled={(!edit && !isStaff && !pkg) || insufficient || !dirty}
        info={!edit && !isStaff && <span>{t('admin.cost')}: {unlimited ? t('admin.plan_free') : `${t(cost === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n: cost })} · ${t('admin.balance_after', { n: (admin?.credits ?? 0) - cost })}`}</span>} />
    </form>
  );
}

/** Create or edit a line on its own page: /lines/new (?kind=mag) and /lines/:id/edit. */
export function LineEditPage() {
  const { t } = useI18n();
  const { isStaff, canWrite } = useAuth();
  const { id } = useParams();
  const [params] = useSearchParams();
  const nav = useNavigate();
  const backToList = useBackToList('/lines', !!id);
  const q = useLine(id);
  const line = id ? q.data : undefined;
  const [access, setAccess] = useState(false);
  const [messaging, setMessaging] = useState(false);
  const [changing, setChanging] = useState(false);
  // held here: saving reloads the line, and with it the form
  const [once, setOnce] = useState<PasswordOnce | null>(null);
  const closeOnce = () => { const o = once; setOnce(null); o?.done(); };
  const [converting, setConverting] = useState(false);
  if (id && q.isLoading) return <Skeleton className="h-96" />;
  if (id && q.isLoadingError && !(q.error instanceof ApiError && q.error.status === 404)) return <EmptyState title={q.error.message} action={<Link to="/lines" className={buttonClass()}>{t('admin.nav_lines')}</Link>} />;
  if (id && !line) return <EmptyState title={t('admin.line_not_found')} action={<Link to="/lines" className={buttonClass()}>{t('admin.nav_lines')}</Link>} />;
  const kind = line ? (line.kind === 'mag' ? 'mag' : 'line') : params.get('kind') === 'mag' ? 'mag' : 'line';
  return (
    <>
      <LineForm key={line ? `${line.id}-${q.dataUpdatedAt}` : 'new-' + kind} line={line} kind={kind} onClose={backToList}
        onCreated={(nid) => nav(`/lines?access=${nid}`, { replace: true })} onAccess={line ? () => setAccess(true) : undefined}
        onMessage={line && canWrite && hasBox(line) ? () => setMessaging(true) : undefined}
        onPackage={line && canChangePackage(line, isStaff) ? () => setChanging(true) : undefined}
        onConvert={line && canWrite && canConvert(line) ? () => setConverting(true) : undefined} onPassword={setOnce} />
      {once && (
        <Modal open width={480} title={t('admin.password_once_title', { name: once.username })} onClose={closeOnce}
          footer={<Button variant="primary" onClick={closeOnce}>{t('admin.done')}</Button>}>
          <Alert tone="warning">{t('admin.password_once_desc')}</Alert>
          <CopyField label={t('admin.f_password')} value={once.password} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied_short')} />
        </Modal>
      )}
      {converting && line && <ConvertLineModal line={line} onClose={() => setConverting(false)}
        onDone={(u) => { setConverting(false); if (u.kind === 'line') nav(`/lines?access=${u.id}`, { replace: true }); else void q.refetch(); }} />}
      {changing && line && <ChangePackageModal line={line} onClose={() => setChanging(false)} onChanged={() => { void q.refetch(); }} />}
      {messaging && line && <BoxActionsModal line={line} canLock={canWrite} onClose={() => { setMessaging(false); void q.refetch(); }} />}
      {access && line && <AccessDrawer id={line.id} line={line} onClose={() => setAccess(false)} />}
    </>
  );
}



/** What the line watched, while the team keeps it (Settings › Data). */
function WatchHistoryModal({ line, onClose }: { line: User; onClose: () => void }) {
  const { t, lang } = useI18n();
  const q = useLineHistory(line.id);
  const d = q.data;
  const long = (m: number) => (m < 60 ? `${m} min` : `${Math.floor(m / 60)} h ${m % 60} min`);
  return (
    <Modal open onClose={onClose} width={720} title={`${t('admin.watch_history')}: ${line.username}`} description={t('admin.watch_history_sub')}
      footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
      {q.isError && <Alert tone="danger">{q.error.message}</Alert>}
      {q.isLoading && <div className="space-y-3"><Skeleton className="h-10" /><Skeleton className="h-6" /><Skeleton className="h-6" /></div>}
      {d && <Alert>{d.on ? t('admin.watch_history_kept', { n: d.days }) : t('admin.watch_history_off')}</Alert>}
      {d && (d.entries.length === 0 ? <EmptyState title={t('admin.watch_history_empty')} /> : (
        <div className="relative overflow-x-auto">
          <table className="w-full text-[13px]">
            <thead><tr className="border-b border-border text-left text-xs text-muted">
              <th className="py-2 pr-3 font-medium">{t('admin.watch_history_what')}</th>
              <th className="py-2 pr-3 font-medium">{t('admin.watch_history_when')}</th>
              <th className="py-2 text-right font-medium">{t('admin.watch_history_long')}</th>
            </tr></thead>
            <tbody>
              {d.entries.map((e, i) => (
                <tr key={i} className="border-b border-border last:border-0">
                  <td className="py-2 pr-3">
                    {e.name || <span className="text-muted">{t('admin.watch_history_gone')}</span>}
                    {!!e.episode && <span className="ml-1.5 text-text-2">S{String(e.season).padStart(2, '0')}E{String(e.episode).padStart(2, '0')}</span>}
                  </td>
                  <td className="py-2 pr-3 whitespace-nowrap text-text-2" title={fmtRelative(e.started_at, lang)}>{dateTime(e.started_at)}</td>
                  <td className="py-2 text-right whitespace-nowrap tabular">{long(e.minutes)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ))}
    </Modal>
  );
}

function IPHistoryDrawer({ line, onClose }: { line: User; onClose: () => void }) {
  const { t, lang } = useI18n();
  const q = useLineIPs(line.id);
  const d = q.data;
  const over = d && ((d.max_ips > 0 && d.day_ips > d.max_ips) || (d.max_countries > 0 && d.day_countries > d.max_countries));
  return (
    <Modal open onClose={onClose} width={720} title={`${t('admin.ip_history')}: ${line.username}`} description={t('admin.ip_history_sub')}
      footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
      {q.isError && <Alert tone="danger">{q.error.message}</Alert>}
      {q.isLoading && <div className="space-y-3"><Skeleton className="h-10" /><Skeleton className="h-6" /><Skeleton className="h-6" /><Skeleton className="h-6" /></div>}
      {d && <>
        <Alert tone={over ? 'danger' : 'info'}>{t('admin.ip_history_day', { ips: d.day_ips, countries: d.day_countries })}{over ? ` – ${t('admin.share_over')}` : ''}</Alert>
        {d.ips.length === 0 ? <EmptyState title={t('admin.ip_history_empty')} /> : (
          <div className="relative overflow-x-auto">
            <table className="w-full text-[13px]">
              <thead><tr className="border-b border-border text-left text-xs text-muted">
                <th className="py-2 pr-3 font-medium">{t('admin.col_ip')}</th>
                <th className="py-2 pr-3 font-medium">{t('admin.col_client')}</th>
                <th className="py-2 pr-3 font-medium">{t('admin.ip_last_seen')}</th>
                <th className="py-2 text-right font-medium">{t('admin.ip_hits')}</th>
              </tr></thead>
              <tbody>
                {d.ips.map((r) => (
                  <tr key={r.ip} className="border-b border-border last:border-0">
                    <td className="py-2 pr-3 font-mono tabular" title={r.country ? countryName(r.country, lang) : ''}>{r.country && <span className="mr-1.5">{flag(r.country)}</span>}{r.ip}</td>
                    <td className="max-w-56 truncate py-2 pr-3 text-text-2" title={r.user_agent}>{r.user_agent || '–'}</td>
                    <td className="py-2 pr-3 text-text-2" title={fmtDate(r.first_seen, lang)}>{fmtRelative(r.last_seen, lang)}</td>
                    <td className="py-2 text-right tabular">{r.hits}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        <section className="space-y-3 border-t border-border pt-5">
          <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.tk_denials')}</h3>
          {d.denials.length === 0 ? <p className="text-[13px] text-muted">{t('admin.ip_refused_empty')}</p> : (
            <div className="relative overflow-x-auto">
              <table className="w-full text-[13px]">
                <thead><tr className="border-b border-border text-left text-xs text-muted">
                  <th className="py-2 pr-3 font-medium">{t('admin.ip_refused_reason')}</th>
                  <th className="py-2 pr-3 font-medium">{t('admin.col_ip')}</th>
                  <th className="py-2 font-medium">{t('admin.ip_refused_when')}</th>
                </tr></thead>
                <tbody>
                  {d.denials.map((x, i) => (
                    <tr key={i} className="border-b border-border last:border-0">
                      <td className="py-2 pr-3"><Badge tone={denialTone(x.reason)}>{t(`admin.tk_deny_${x.reason}`)}</Badge></td>
                      <td className="py-2 pr-3 font-mono tabular">{x.ip || '–'}</td>
                      <td className="py-2 text-text-2" title={dateTime(x.at)}>{fmtRelative(x.at, lang)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>
      </>}
    </Modal>
  );
}
