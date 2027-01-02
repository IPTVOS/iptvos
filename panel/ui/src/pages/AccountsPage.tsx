import { useMemo, useState } from 'react';
import { Ban, CheckCircle2, CirclePause, CirclePlay, Coins, FolderTree, LogIn, Mail, Pencil, Plus, ShieldOff, SlidersHorizontal, Trash2, UserCog, UsersRound } from 'lucide-react';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { contains, useListParams } from '../lib/listState';
import { moveTargets, treeLabel, treeOrder } from '../lib/accountChoices';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../lib/api';
import { treeGroups, treePage, type TreeRow } from '../lib/accountTree';
import { BrandingCard } from './BrandingCard';
import { AccountTree } from './AccountTree';
import { InheritedBrand } from './InheritedBrand';
import { AccountPlanSection } from './Plans';
import { Link, useNavigate } from 'react-router';
import { newAccountPath } from './AccountNewPage';
import { accountRightsPath } from './resellers/AccountRightsPage';
import { useResellerGroups } from '../lib/resellers';
import { useAccountAction, useAccounts, useCreditLog } from '../lib/queries';
import { fmtMoney, parseMoney } from '../lib/money';
import { fmtRelative, formatLocale } from '../lib/format';
import { STAFF_ROLES, isResellerRole, type Admin, type Role } from '../lib/types';
import { AREAS, type Permission } from '../lib/permissions';
import {
  Alert, Avatar, Badge, BulkBar, Button, Card, DataTable, actionsColumn, Modal, EmptyState, Field, FormModal, Input, CreditInput, Menu, PageHeader, RefreshButton, SearchInput, Segmented, Select, Skeleton,
  Switch, Toolbar, cn, useConfirm, useNarrow, useToast, type Column, type MenuItem, type Tone,
} from '../components/ui';

/** The list's filter: all, or one reseller group ("g<id>"). */
type Kind = string;
// the list's sort and paging in the URL: by name, 50 rows a page (as the other lists)
const LIST = { sort: 'name', dir: 'asc' as const };
/** Which accounts the page shows: the team (staff roles) or the resellers. */
export type AccountScope = 'team' | 'resellers';

const roleTone = (r: Role): Tone => (r === 'owner' ? 'info' : r === 'reseller' ? 'success' : 'neutral');
/** What the role column shows: a reseller's group, a team member's role. */
const roleLabel = (a: Admin, t: (k: string) => string) => (isResellerRole(a.role) ? a.group_name || t('admin.role_reseller') : t(`admin.role_${a.role}`));

export function AccountsPage({ scope = 'resellers' }: { scope?: AccountScope }) {
  const { t, lang } = useI18n();
  const { admin: me, status, isStaff, isOwner, canWrite, hasSubs, impersonator, impersonate } = useAuth();
  const accounts = useAccounts(true);
  const act = useAccountAction();
  const confirm = useConfirm();
  const toast = useToast();
  // filter, search, sort and page in the URL (?f= ?q= ?sort= ?page= ?per_page=), the Tree view as ?view=tree
  // the reseller groups (a filter each): the team in the groups' order (Settings › Reseller groups),
  // a reseller the groups of the accounts below it
  const groupList = useResellerGroups(isStaff && scope !== 'team');
  const groupKinds = useMemo(() => {
    if (isStaff) return (groupList.data ?? []).map((g): [string, string] => [`g${g.id}`, g.name]);
    const seen = new Map<string, string>();
    for (const a of accounts.data ?? []) if (isResellerRole(a.role) && a.group_id && a.id !== me?.id) seen.set(`g${a.group_id}`, a.group_name ?? '');
    return [...seen].sort((x, y) => x[1].localeCompare(y[1]));
  }, [accounts.data, groupList.data, isStaff, me?.id]);
  const kindKeys = useMemo(() => groupKinds.map(([k]) => k), [groupKinds]);
  const l = useListParams(kindKeys, LIST);
  // the group filter only where its control is shown (a stale ?f= elsewhere would empty the list)
  const kinds = scope !== 'team' || !isStaff ? kindKeys : [];
  const kind: Kind = kinds.includes(l.f) ? l.f : 'all';
  const q = l.q;
  const nav = useNavigate();
  const narrow = useNarrow();
  const [drawer, setDrawer] = useState<Admin | null>(null);
  const team = isStaff && scope === 'team';
  // Reseller accounts: a list, or the tree with traffic lights.
  const view = !team && l.sp.get('view') === 'tree' ? 'tree' : 'list';
  const inScope = (a: Admin) => !isStaff || (team ? STAFF_ROLES.includes(a.role) : !STAFF_ROLES.includes(a.role));
  const [credits, setCredits] = useState<Admin | null>(null);
  const [moving, setMoving] = useState<Admin | null>(null);
  // the team: several reseller accounts ticked in the list, moved at once
  const [picked, setPicked] = useState<Set<string | number>>(new Set());
  const [movingMany, setMovingMany] = useState(false);
  const canPick = isStaff && !team && canWrite;

  const everyone = accounts.data ?? [];
  const byId = useMemo(() => new Map(everyone.map((a) => [a.id, a])), [everyone]);
  const all = useMemo(() => everyone.filter(inScope), [everyone, isStaff, team]); // inScope reads only these
  // The list is the tree (#152): every account under its parent, a match of the search or the filter
  // with the accounts above it, the sort among siblings, pages cut between top-level groups.
  const sortKey = l.sort?.key ?? 'name';
  const dir = l.sort?.dir === 'desc' ? -1 : 1;
  const tree = useMemo(() => {
    const val = (a: Admin): string | number => (sortKey === 'role' ? roleLabel(a, t) : sortKey === 'credits' ? a.credits : sortKey === 'lines' ? a.line_count ?? 0 : a.username);
    const groups = treeGroups(all, {
      match: (a) => (kind === 'all' || `g${a.group_id}` === kind) && contains(`${a.username} ${a.email} ${a.company}`, q),
      compare: (a, b) => {
        const va = val(a), vb = val(b);
        const r = typeof va === 'number' && typeof vb === 'number' ? va - vb : String(va).localeCompare(String(vb), undefined, { numeric: true });
        return (r || a.username.localeCompare(b.username)) * dir;
      },
      // a reseller account: its own row first, the accounts directly below it at the top
      root: (a) => !isStaff && a.parent_id === me?.id,
      pinFirst: (a) => a.id === me?.id,
    });
    return treePage(groups, l.page, l.perPage);
  }, [all, kind, q, sortKey, dir, isStaff, me?.id, l.page, l.perPage]);

  const run = async (a: Admin, action: 'patch' | 'delete' | 'reset-2fa' | 'invite', body?: unknown, success = t('admin.saved')) => {
    try { await act.mutateAsync({ id: a.id, action, body }); toast(success); } catch (e) { toast((e as Error).message, 'error'); }
  };
  const ask = (title: string, description: string, label: string) =>
    confirm({ title, description, confirmLabel: label, cancelLabel: t('admin.cancel'), danger: true });

  // Mirrors the server rules: owner → all; admin → reseller accounts; a reseller account → the tier directly below it.
  const manageable = (a: Admin) => canWrite && a.id !== me?.id && (isOwner || (isStaff && !STAFF_ROLES.includes(a.role)) || a.parent_id === me?.id);

  const menuFor = (a: Admin): (MenuItem | 'separator')[] => {
    const items: (MenuItem | 'separator')[] = [{ label: t('admin.edit'), icon: <Pencil />, onSelect: () => setDrawer(a) }];
    if (isResellerRole(a.role)) items.push({ label: t('admin.ap_title'), icon: <SlidersHorizontal />, onSelect: () => nav(accountRightsPath(a.id, isStaff)) });
    if (!STAFF_ROLES.includes(a.role) && !a.disabled && !impersonator) {
      items.push({ label: t('admin.impersonate', { name: a.username }), icon: <LogIn />, onSelect: () => impersonate(a.id).catch((e) => toast((e as Error).message, 'error')) });
    }
    if (!STAFF_ROLES.includes(a.role)) items.push({ label: isStaff ? t('admin.manage_credits') : t('admin.transfer_credits'), icon: <Coins />, onSelect: () => setCredits(a) });
    if (isStaff && isResellerRole(a.role)) items.push({ label: t('admin.move_account'), icon: <FolderTree />, onSelect: () => setMoving(a) });
    if (isOwner && STAFF_ROLES.includes(a.role)) {
      STAFF_ROLES.filter((r) => r !== a.role).forEach((r) => items.push({ label: t('admin.make_role', { role: t(`admin.role_${r}`) }), icon: <UserCog />, onSelect: () => run(a, 'patch', { role: r }) }));
    }
    if (status?.email_enabled) items.push({ label: t('admin.send_invite'), icon: <Mail />, onSelect: () => run(a, 'invite', undefined, t('admin.invite_sent', { email: a.email })) });
    if (a.totp_enabled) {
      items.push({ label: t('admin.reset_2fa'), icon: <ShieldOff />, onSelect: async () => { if (await ask(t('admin.reset_2fa'), t('admin.reset_2fa_desc', { name: a.username }), t('admin.reset_2fa'))) run(a, 'reset-2fa'); } });
    }
    items.push('separator');
    if (!STAFF_ROLES.includes(a.role) && (isStaff || !a.lines_paused_by_team)) {
      items.push(a.lines_paused
        ? { label: t('admin.resume_lines'), icon: <CirclePlay />, onSelect: () => run(a, 'patch', { lines_paused: false }, t('admin.lines_resumed', { name: a.username })) }
        : { label: t('admin.pause_lines'), icon: <CirclePause />, danger: true, onSelect: async () => { if (await ask(t('admin.pause_lines'), t('admin.pause_lines_desc', { name: a.username }), t('admin.pause_lines'))) run(a, 'patch', { lines_paused: true }, t('admin.lines_paused_done', { name: a.username })); } });
    }
    items.push(a.disabled
      ? { label: t('admin.enable_account'), icon: <CheckCircle2 />, onSelect: () => run(a, 'patch', { disabled: false }) }
      : { label: t('admin.disable_account'), icon: <Ban />, danger: true, onSelect: async () => { if (await ask(t('admin.disable_account'), t('admin.disable_account_desc', { name: a.username }), t('admin.disable_account'))) run(a, 'patch', { disabled: true }); } });
    items.push({ label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: async () => { if (await ask(t('admin.delete_admin_title', { name: a.username }), t('admin.delete_account_desc'), t('admin.delete'))) run(a, 'delete', undefined, t('admin.deleted')); } });
    return items;
  };

  const allColumns: Column<Admin>[] = [
    {
      key: 'name', header: t('admin.col_username'), sortable: true,
      cell: (a) => {
        const r = treeRow.get(a.id);
        return (
          <div className="flex items-center">
            {r && r.depth > 0 && <TreeIndent row={r} narrow={narrow} />}
            <div className="flex min-w-0 items-center gap-3">
              <Avatar name={a.username} />
              <div className="min-w-0">
                <div className={cn('flex items-center gap-2 font-medium', r && !r.match && 'text-muted')}>{a.username}{a.id === me?.id && <Badge>{t('admin.you')}</Badge>}</div>
                <div className="max-w-44 truncate text-xs text-muted">{a.company ? `${a.company} · ` : ''}{a.email}</div>
              </div>
            </div>
          </div>
        );
      },
    },
    { key: 'role', header: team ? t('admin.col_role') : t('admin.reseller_group'), sortable: true, cell: (a) => <Badge tone={roleTone(a.role)}>{roleLabel(a, t)}</Badge> },
    { key: 'credits', header: t('admin.col_credits'), align: 'right', sortable: true, cell: (a) => STAFF_ROLES.includes(a.role) ? <span className="text-muted">–</span> : a.credits.toLocaleString(formatLocale()) },
    { key: 'lines', header: t('admin.nav_lines'), align: 'right', hideBelow: 'sm', sortable: true, cell: (a) => (STAFF_ROLES.includes(a.role) ? <span className="text-muted">–</span> : a.line_count ?? 0) },
    { key: 'dns', header: 'DNS', hideBelow: 'lg', cell: (a) => { const dns = a.dns || (a.parent_id ? byId.get(a.parent_id)?.dns || '–' : '–'); return <span className="block max-w-40 truncate font-mono text-xs text-text-2" title={dns}>{dns}</span>; } },
    {
      key: 'status', header: t('admin.col_status'), hideBelow: 'md',
      cell: (a) => (
        <div className="flex flex-wrap items-center gap-1.5">
          {a.disabled ? <Badge tone="danger">{t('admin.status_disabled')}</Badge>
            : !a.email_verified ? <Badge tone="warning">{t('admin.unverified')}</Badge>
              : <Badge tone="success" dot>{t('admin.status_active')}</Badge>}
          {a.lines_paused && <span title={a.lines_paused_by_team && !isStaff ? t('admin.lines_paused_team') : t('admin.lines_paused_hint')}><Badge tone="warning">{t('admin.lines_paused_badge')}</Badge></span>}
        </div>
      ),
    },
    // the team's 2FA matters at every width; the resellers' list fits at 1440 px without it
    { key: '2fa', header: t('admin.twofa_short'), hideBelow: team ? 'lg' : '2xl', cell: (a) => a.totp_enabled ? <Badge tone="success" dot>{t('admin.enabled')}</Badge> : <Badge>{t('admin.off')}</Badge> },
    { key: 'last', header: t('admin.last_login'), hideBelow: 'lg', cell: (a) => <span className="text-text-2">{a.last_login_at ? fmtRelative(a.last_login_at, lang) : t('admin.never_logged_in')}</span> },
    actionsColumn(t('admin.actions'), (a) => (manageable(a) ? <Menu label={t('admin.actions')} items={menuFor(a)} />
      // an account further below: its permissions and prices to look at (K-246)
      : isResellerRole(a.role) && a.id !== me?.id && <Menu label={t('admin.actions')} items={[{ label: t('admin.ap_title'), icon: <SlidersHorizontal />, onSelect: () => nav(accountRightsPath(a.id, isStaff)) }]} />)),
  ];

  const treeRow = new Map(tree.rows.map((r) => [r.item.id, r]));
  // The team has no credits, lines or DNS.
  const columns = team ? allColumns.filter((c) => !['credits', 'lines', 'dns'].includes(c.key)) : allColumns;
  const count = (k: Kind) => all.filter((a) => k === 'all' || `g${a.group_id}` === k).length;
  return (
    <>
      <PageHeader
        title={team ? t('admin.nav_team') : isStaff ? t('admin.nav_resellers') : t('admin.nav_subresellers')}
        description={team ? t('admin.team_sub') : isStaff ? t('admin.resellers_sub') : t('admin.subresellers_sub')}
        actions={<><RefreshButton keys={['accounts']} />{canWrite && (team ? isOwner : isStaff || hasSubs) && <Button variant="primary" icon={<Plus />} onClick={() => nav(newAccountPath(team, isStaff))}>{team ? t('admin.new_team_member') : isStaff ? t('admin.new_reseller') : t('admin.new_subreseller')}</Button>}</>}
      />
      <Card>
        <Toolbar>
          {view === 'list' && !team && kinds.length > 1 && (
            <Segmented<Kind> value={kind} onChange={l.setF} size="sm" options={[
              { value: 'all', label: t('admin.filter_all'), count: count('all') },
              ...groupKinds.map(([k, name]) => ({ value: k, label: name, count: count(k) })),
            ]} />
          )}
          <div className="flex-1" />
          {!team && <Segmented<'list' | 'tree'> value={view} size="sm" onChange={(v) => l.set('view', v === 'tree' ? 'tree' : '')} options={[
            { value: 'list', label: t('admin.view_list') }, { value: 'tree', label: t('admin.view_tree') },
          ]} />}
          {view === 'list' && <SearchInput value={q} onChange={l.setQ} placeholder={t('admin.search')} />}
        </Toolbar>
        {view === 'tree' ? (
          <AccountTree accounts={all} canManage={manageable} onEdit={(a) => setDrawer(a)} onCredits={(a) => setCredits(a)}
            rootIds={all.filter((a) => isResellerRole(a.role) && (!a.parent_id || !byId.has(a.parent_id) || (!isStaff && a.parent_id === me?.id))).map((a) => a.id)} />
        ) : <DataTable rows={accounts.data ? tree.rows.map((r) => r.item) : undefined} columns={columns} rowKey={(a) => a.id} loading={accounts.isLoading}
          sort={l.sort ?? { key: LIST.sort, dir: LIST.dir }} onSortChange={l.setSort}
          selection={canPick ? { selected: picked, onChange: setPicked } : undefined}
          server={{ page: tree.page, perPage: l.perPage, total: tree.total, onPage: l.setPage, onPerPage: l.setPerPage, range: { from: tree.from, to: tree.to, pages: tree.pages } }}
          onRowClick={(a) => (manageable(a) ? setDrawer(a) : isResellerRole(a.role) && a.id !== me?.id && nav(accountRightsPath(a.id, isStaff)))}
          empty={<EmptyState icon={<UsersRound />} title={q || kind !== 'all' ? t('admin.no_results') : t('admin.empty_accounts')} />} />}
      </Card>
      {isStaff && (
        <div className="mt-4 grid gap-3 text-[13px] text-muted sm:grid-cols-2 lg:grid-cols-3">
          {team
            ? (['owner', 'admin', 'staff', 'viewer'] as Role[]).map((r) => <p key={r}><span className="font-medium text-text-2">{t(`admin.role_${r}`)}:</span> {t(`admin.role_${r}_desc`)}</p>)
            : <p className="sm:col-span-2"><Link to="/settings#reseller-groups" className="font-medium text-text-2 hover:text-text hover:underline">{t('admin.reseller_groups')}:</Link> {t('admin.reseller_groups_desc')}</p>}
        </div>
      )}
      {drawer && <AccountDrawer account={drawer} accounts={everyone} onClose={() => setDrawer(null)} />}
      {moving && <MoveDialog account={moving} everyone={everyone} onClose={() => setMoving(null)} />}
      {canPick && view === 'list' && (
        <BulkBar count={picked.size} label={t('admin.bulk_selected', { n: picked.size })} clearLabel={t('admin.bulk_clear')} onClear={() => setPicked(new Set())}>
          <Button size="sm" icon={<FolderTree />} onClick={() => setMovingMany(true)}>{t('admin.move_many')}</Button>
        </BulkBar>
      )}
      {movingMany && <MoveManyDialog ids={[...picked].map(Number)} everyone={everyone} onClose={() => setMovingMany(false)} onMoved={() => setPicked(new Set())} />}
      {credits && <CreditsDrawer account={credits} onClose={() => setCredits(null)} />}
    </>
  );
}

/**
 * The tree line in front of an account below another: a rail for every level above that goes on
 * (├ … │) and the account's own connector (├ or └ for the last child). The columns are as wide as
 * an avatar and its gap, so each line starts under its parent's avatar. A phone's cards only indent.
 */
function TreeIndent({ row, narrow }: { row: TreeRow<Admin>; narrow: boolean }) {
  const line = 'absolute left-[13px] border-l border-border-strong';
  if (narrow) return <span aria-hidden className="shrink-0 text-muted" style={{ width: row.depth * 16 + 8 }}><span className="float-right pr-1.5">└</span></span>;
  return (
    <span aria-hidden className="flex shrink-0 self-stretch">
      {row.rails.map((on, i) => <span key={i} className="relative w-10">{on && <span className={cn(line, '-top-[13px] -bottom-[13px]')} />}</span>)}
      <span className="relative w-10">
        <span className={cn(line, '-top-[13px]', row.last ? 'h-[calc(50%+13px)]' : '-bottom-[13px]')} />
        <span className="absolute top-1/2 left-[13px] w-[27px] border-t border-border-strong" />
      </span>
    </span>
  );
}

// ---- create / edit ------------------------------------------------------------------------

function AccountDrawer({ account, accounts, onClose }: { account: Admin; accounts: Admin[]; onClose: () => void }) {
  const { t } = useI18n();
  const nav = useNavigate();
  const { admin: me, isStaff, isOwner } = useAuth();
  const act = useAccountAction();
  const toast = useToast();
  const role = account.role;
  const [company, setCompany] = useState(account.company ?? '');
  const [dns, setDns] = useState(account.dns ?? '');
  const [notes, setNotes] = useState((isStaff ? account.notes : account.parent_notes) ?? '');
  const [disabled, setDisabled] = useState(account.disabled ?? false);
  const [linesPaused, setLinesPaused] = useState(account.lines_paused ?? false);
  // The permission "brand" (Permissions & Prices) decides whether the account brands itself.
  const mayBrand = !!account.brand_allowed;
  const [perms, setPerms] = useState<Record<string, string>>(account.permissions ?? { lines: 'write', support: 'write', connections: 'read' });
  const [error, setError] = useState<string | null>(null);

  const resellerRole = isResellerRole(role);
  const canSetDNS = isStaff && resellerRole && mayBrand;
  const submit = async () => {
    setError(null);
    try {
      const body: Record<string, unknown> = { company, disabled, ...(isStaff ? { notes } : { parent_notes: notes }) };
      if (canSetDNS) body.dns = dns;
      if (resellerRole && linesPaused !== (account.lines_paused ?? false)) body.lines_paused = linesPaused;
      if (isOwner && role === 'staff') body.permissions = perms;
      await act.mutateAsync({ id: account.id, action: 'patch', body });
      toast(t('admin.saved'));
      onClose();
    } catch (e) { setError((e as Error).message); }
  };

  return (
    <Modal open onClose={onClose} onSubmit={submit} width={520} title={account.username} description={roleLabel(account, t)}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button>
        <Button type="submit" variant="primary" loading={act.isPending}>{t('admin.save')}</Button></>}>
      {error && <Alert tone="danger">{error}</Alert>}
      {resellerRole && <Field label={t('admin.company')}>{(id) => <Input id={id} value={company} onChange={(e) => setCompany(e.target.value)} />}</Field>}
      {canSetDNS && (
        <Field label={t('admin.f_dns')} hint={t('admin.dns_hint')}>{(id) => <Input id={id} type="url" value={dns} onChange={(e) => setDns(e.target.value)} placeholder="http://tv.example.com" className="font-mono text-[13px]" />}</Field>
      )}
      {resellerRole && <AccountPlanSection accountId={account.id} topLevel={!account.parent_id} />}
      {resellerRole && (
        <div className="flex items-center justify-between gap-4 rounded-lg border border-border p-4">
          <div className="min-w-0">
            <div className="text-sm font-medium text-text">{t('admin.ap_title')}</div>
            <div className="mt-0.5 text-xs text-muted">{t('admin.ap_drawer_hint', { group: account.group_name ?? '' })}</div>
          </div>
          <Button icon={<SlidersHorizontal />} onClick={() => { onClose(); nav(accountRightsPath(account.id, isStaff)); }}>{t('admin.ap_open')}</Button>
        </div>
      )}
      {isStaff && resellerRole && mayBrand && <BrandingCard account={account} accountId={account.id} />}
      {resellerRole && !mayBrand && <InheritedBrand accountId={account.id} />}
      {resellerRole && !mayBrand && !!account.parent_id && <Alert>{t('admin.subreseller_dns_note', { name: (isStaff ? accounts.find((a) => a.id === account.parent_id)?.username : me?.username) ?? '' })}</Alert>}
      {isOwner && role === 'staff' && (
        <Field label={t('admin.perm_title')} hint={t('admin.perm_hint')}>
          {() => (
            <div className="divide-y divide-border rounded-md border border-border">
              {AREAS.map((a) => (
                <div key={a} className="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2">
                  <div className="min-w-44 flex-1">
                    <div className="text-[13px] font-medium text-text">{t(`admin.perm_area_${a}`)}</div>
                    <div className="text-xs text-muted sm:truncate">{t(`admin.perm_area_${a}_desc`)}</div>
                  </div>
                  <Segmented size="sm" value={(perms[a] ?? 'none') as Permission} onChange={(v) => setPerms((p) => ({ ...p, [a]: v }))}
                    options={(['none', 'read', 'write'] as const).map((v) => ({ value: v, label: t(`admin.perm_${v}`) }))} />
                </div>
              ))}
            </div>
          )}
        </Field>
      )}
      <Field label={t('admin.notes')} hint={t(isStaff ? 'admin.acct_notes_hint' : 'admin.acct_own_notes_hint')}>{(id) => <Input id={id} value={notes} onChange={(e) => setNotes(e.target.value)} />}</Field>
      {resellerRole && <Switch checked={linesPaused} onChange={setLinesPaused} label={t('admin.pause_lines')}
        disabled={!!account.lines_paused_by_team && !isStaff}
        description={account.lines_paused_by_team && !isStaff ? t('admin.lines_paused_team') : t('admin.pause_lines_desc', { name: account.username })} />}
      <Switch checked={disabled} onChange={setDisabled} label={t('admin.disable_account')} description={t('admin.disable_account_desc', { name: account.username })} />
    </Modal>
  );
}

// ---- moving an account -----------------------------------------------------------------------

function MoveDialog({ account, everyone, onClose }: { account: Admin; everyone: Admin[]; onClose: () => void }) {
  const { t } = useI18n();
  const act = useAccountAction();
  const [parent, setParent] = useState(account.parent_id ?? 0);
  return (
    <FormModal onClose={onClose} saving={act.isPending} submitDisabled={parent === (account.parent_id ?? 0)} submitLabel={t('admin.move_account')}
      title={t('admin.move_account_title', { name: account.username })} description={t('admin.move_account_sub')} success={t('admin.move_account_done', { name: account.username })}
      onSubmit={() => act.mutateAsync({ id: account.id, action: 'parent', body: { parent_id: parent || null } })}>
      <Field label={t('admin.parent_account')}>
        {(id) => (
          <Select id={id} value={parent} onChange={(e) => setParent(Number(e.target.value))}>
            <option value={0}>{t('admin.parent_none')}</option>
            {moveTargets(everyone, account.id).map(([a, depth]) => <option key={a.id} value={a.id}>{treeLabel(a, depth)}</option>)}
          </Select>
        )}
      </Field>
      <Alert>{t('admin.move_account_note', { name: account.username })}</Alert>
    </FormModal>
  );
}

/** What a move does to one account (POST /api/admin/accounts/move): what goes along, or why it stays. */
interface Moved { id: number; username: string; refused?: 'same_parent' | 'has_plan' | 'below_itself' | 'not_found'; accounts: number; lines: number; credits: number; prices_deleted: number }
interface MoveResult { accounts: Moved[]; moved: number; refused: number }

/**
 * Several reseller accounts under another account at once: the preview says for each what moves along
 * (accounts, lines, credits), which of its prices are deleted and which account stays where it is and
 * why. The move is one step on the server: all that can move, or nothing.
 */
function MoveManyDialog({ ids, everyone, onClose, onMoved }: { ids: number[]; everyone: Admin[]; onClose: () => void; onMoved: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const [parent, setParent] = useState(-1); // -1: not chosen yet, 0: top level
  const body = { ids, parent_id: parent > 0 ? parent : null };
  const preview = useQuery({
    queryKey: ['accounts-move-preview', ids, parent], enabled: parent >= 0, staleTime: 0, gcTime: 0,
    queryFn: () => api<MoveResult>('POST', '/api/admin/accounts/move', { ...body, dry_run: true }),
  });
  const p = parent >= 0 ? preview.data : undefined;
  const submit = async () => {
    const r = await api<MoveResult>('POST', '/api/admin/accounts/move', body);
    await Promise.all(['accounts', 'me', 'credit-log', 'users'].map((k) => qc.invalidateQueries({ queryKey: [k] })));
    toast(r.refused > 0 ? t('admin.move_many_done_some', { n: r.moved, stay: r.refused }) : t('admin.move_many_done', { n: r.moved }));
    onMoved();
  };
  return (
    <FormModal onClose={onClose} width={640} submitDisabled={!p || p.moved === 0} submitLabel={p && p.moved > 0 ? t('admin.move_many_submit', { n: p.moved }) : t('admin.move_account')}
      title={t('admin.move_many_title')} description={t('admin.move_many_sub')} success={false} onSubmit={submit}>
      <div className="space-y-4">
        <Field label={t('admin.parent_account')}>
          {(id) => (
            <Select id={id} value={parent} onChange={(e) => setParent(Number(e.target.value))}>
              <option value={-1} disabled>{t('admin.move_many_choose')}</option>
              <option value={0}>{t('admin.parent_none')}</option>
              {treeOrder(everyone.filter((a) => isResellerRole(a.role))).map(([a, depth]) => <option key={a.id} value={a.id}>{treeLabel(a, depth)}</option>)}
            </Select>
          )}
        </Field>
        {parent >= 0 && preview.isLoading && <Skeleton className="h-24" />}
        {parent >= 0 && preview.isError && <Alert tone="danger">{(preview.error as Error).message}</Alert>}
        {p && (
          <>
            {p.moved === 0 && <Alert tone="warning">{t('admin.move_many_none')}</Alert>}
            <ul className="max-h-80 divide-y divide-border overflow-y-auto rounded-md border border-border">
              {p.accounts.map((m) => (
                <li key={m.id} className="flex flex-wrap items-baseline gap-x-3 gap-y-1 px-3 py-2 text-sm">
                  <span className="min-w-0 truncate font-medium text-text">{m.username || `#${m.id}`}</span>
                  {m.refused
                    ? <Badge tone="warning">{t(`admin.move_refused_${m.refused}`)}</Badge>
                    : <span className="text-text-2 tabular">{t('admin.move_many_row', { accounts: m.accounts, lines: m.lines, credits: m.credits })}{m.prices_deleted > 0 ? ` · ${t('admin.move_many_prices', { n: m.prices_deleted })}` : ''}</span>}
                </li>
              ))}
            </ul>
            {p.moved > 0 && <Alert>{t('admin.move_many_note')}</Alert>}
          </>
        )}
      </div>
    </FormModal>
  );
}

// ---- credits ---------------------------------------------------------------------------------

function CreditsDrawer({ account, onClose }: { account: Admin; onClose: () => void }) {
  const { t, lang } = useI18n();
  const { isStaff, admin: me } = useAuth();
  const log = useCreditLog(account.id);
  const act = useAccountAction();
  const toast = useToast();
  const [amount, setAmount] = useState(isStaff ? 10 : 1);
  // a reseller gives its own credits or takes some of the account's back (at most its balance)
  const [dir, setDir] = useState<'give' | 'take'>('give');
  const take = !isStaff && dir === 'take';
  const [note, setNote] = useState('');
  const [money, setMoney] = useState('');
  const [error, setError] = useState<string | null>(null);
  const currency = log.data?.currency ?? '';
  const valueCents = money.trim() ? parseMoney(money) : null;

  const submit = async () => {
    setError(null);
    if (valueCents !== null && Number.isNaN(valueCents)) { setError(t('admin.price_invalid')); return; }
    try {
      await act.mutateAsync({ id: account.id, action: 'credits', body: { amount: take ? -amount : amount, note, ...(valueCents !== null && amount > 0 && !take ? { value_cents: valueCents } : {}) } });
      toast(t(take ? (amount === 1 ? 'admin.credits_taken_back_one' : 'admin.credits_taken_back') : isStaff ? (amount === 1 ? 'admin.credits_done_one' : 'admin.credits_done') : (amount === 1 ? 'admin.credits_transferred_one' : 'admin.credits_transferred'), { n: amount, name: account.username }));
      setNote('');
      setMoney('');
      log.refetch();
    } catch (e) { setError((e as Error).message); }
  };
  const balance = log.data?.credits ?? account.credits;
  return (
    <Modal open onClose={onClose} onSubmit={submit} width={520} title={t(isStaff ? 'admin.manage_credits' : 'admin.transfer_credits')} description={account.username}
      footer={<><Button onClick={onClose}>{t('admin.done')}</Button><Button type="submit" variant="primary" loading={act.isPending} disabled={!amount || (take && amount > balance)}>{isStaff ? t('admin.book') : take ? t('admin.credits_take_back') : t('admin.transfer')}</Button></>}>
      {error && <Alert tone="danger">{error}</Alert>}
      <div className="grid grid-cols-2 gap-3">
        <div className="rounded-md border border-border bg-surface-2 p-3"><div className="text-xs text-muted">{t('admin.balance_of', { name: account.username })}</div><div className="tabular text-2xl font-semibold">{balance.toLocaleString(formatLocale())}</div></div>
        {!isStaff && <div className="rounded-md border border-border bg-surface-2 p-3"><div className="text-xs text-muted">{t('admin.your_balance')}</div><div className="tabular text-2xl font-semibold">{(me?.credits ?? 0).toLocaleString(formatLocale())}</div></div>}
      </div>
      {!isStaff && (
        <Segmented<'give' | 'take'> value={dir} onChange={setDir}
          options={[{ value: 'give', label: t('admin.credits_give') }, { value: 'take', label: t('admin.credits_take_back') }]} />
      )}
      <div className="grid grid-cols-[140px_1fr] gap-3">
        <Field label={t('admin.amount')} hint={isStaff ? t('admin.amount_hint_staff') : take ? t('admin.take_back_hint', { name: account.username, n: balance }) : undefined}>
          {(id) => <CreditInput id={id} value={amount} min={isStaff ? undefined : 0.1} max={take ? balance : undefined} onChange={(v) => setAmount(v)} className="tabular" />}
        </Field>
        <Field label={t('admin.note')}>{(id) => <Input id={id} value={note} maxLength={500} onChange={(e) => setNote(e.target.value)} placeholder={t('admin.note_placeholder')} />}</Field>
      </div>
      {amount > 0 && !take && (
        <Field label={t('admin.credit_money_received')} hint={t('admin.credit_money_received_hint')}>
          {(id) => (
            <div className="flex max-w-[220px] items-center gap-2">
              <Input id={id} inputMode="decimal" value={money} onChange={(e) => setMoney(e.target.value)} placeholder="0.00" className="tabular" />
              {currency && <span className="text-[13px] text-muted">{currency}</span>}
            </div>
          )}
        </Field>
      )}
      <section className="space-y-2 border-t border-border pt-4">
        <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.credit_history')}</h3>
        {log.isLoading ? <div className="space-y-2">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-8" />)}</div> : <CreditLogList entries={log.data?.log ?? []} lang={lang} />}
      </section>
    </Modal>
  );
}

/** What a booking was, with the line or the other account. */
export function creditReason(t: (k: string, a?: Record<string, string | number>) => string, e: import('../lib/types').CreditEntry): string {
  // Transfers from before the ledger have no other account.
  const anon = (e.reason === 'transfer_in' || e.reason === 'transfer_out') && !e.counterparty_name;
  // Bought from the account above (not from the operator).
  const from = e.reason === 'purchase' && !!e.counterparty_name;
  // A take-back is a transfer the other way, made by the account above: the
  // sub-account's transfer_out was made by the receiver, the reseller's
  // transfer_in by itself (a normal transfer is made by the giver on both rows).
  if (!anon && e.actor_id != null && e.counterparty_id != null) {
    if (e.reason === 'transfer_out' && e.actor_id === e.counterparty_id) return t('admin.credit_reason_taken_back_by', { name: e.counterparty_name });
    if (e.reason === 'transfer_in' && e.actor_id !== e.counterparty_id) return t('admin.credit_reason_taken_back_from', { name: e.counterparty_name });
  }
  return t(`admin.credit_reason_${e.reason}${anon ? '_anon' : from ? '_from' : ''}`, { line: e.line_name || '–', name: e.counterparty_name });
}

export function CreditLogList({ entries, lang }: { entries: import('../lib/types').CreditEntry[]; lang: string }) {
  const { t } = useI18n();
  if (entries.length === 0) return <EmptyState icon={<Coins />} title={t('admin.no_credit_history')} />;
  return (
    <ul className="divide-y divide-border rounded-md border border-border">
      {entries.map((e) => (
        <li key={e.id} className="flex items-start gap-3 px-3 py-2 text-[13px]">
          <span className={`tabular w-14 shrink-0 text-right font-semibold ${e.delta > 0 ? 'text-success' : 'text-danger'}`}>{e.delta > 0 ? '+' : ''}{e.delta}</span>
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-text">
              <span>{creditReason(t, e)}</span>
              {e.value_cents != null && e.value_cents > 0 && <Badge tone="info">{fmtMoney(e.value_cents, e.currency || 'EUR', lang)}</Badge>}
              {e.refunded && <Badge>{t('admin.credit_refunded')}</Badge>}
            </div>
            {e.note && e.note !== e.line_name && <div className="mt-0.5 break-words text-text-2">{e.note}</div>}
            <div className="text-xs text-muted">{fmtRelative(e.created_at, lang)}{e.actor_name ? ` · ${e.actor_name}` : ''}</div>
          </div>
          <span className="tabular shrink-0 text-xs text-muted">= {e.balance}</span>
        </li>
      ))}
    </ul>
  );
}
