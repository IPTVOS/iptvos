import { useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { ArrowLeft, KeyRound, Mail, UserPlus } from 'lucide-react';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { useAccounts, useCreatableGroups, useCreateAccount, type AccountInput } from '../lib/queries';
import { isResellerRole, type Admin, type Role } from '../lib/types';
import { useAccountPermissions } from '../lib/resellers';
import { AREAS, type Permission } from '../lib/permissions';
import {
  Alert, Card, CardBody, CardHeader, Checkbox, Field, FormBar, Input, PageHeader, PasswordInput, Segmented, Select, Skeleton, useToast,
} from '../components/ui';
import type { AccountScope } from './AccountsPage';

type Access = 'invite' | 'password';

/**
 * Create an account on its own page: /resellers/new and /team/new for the staff,
 * /accounts/new for a reseller that adds an account below it (in one of the
 * groups it may create). The list page keeps
 * the edit dialog; a new account needs room for the role, the access and the rest.
 */
export function AccountNewPage({ scope }: { scope: AccountScope }) {
  const { t } = useI18n();
  const nav = useNavigate();
  const toast = useToast();
  const { admin: me, status, isStaff, isOwner, canWrite } = useAuth();
  const accounts = useAccounts(true);
  const create = useCreateAccount();
  const team = isStaff && scope === 'team';
  const listPath = team ? '/team' : isStaff ? '/resellers' : '/accounts';

  const roles: Role[] = team ? ['staff', 'admin', 'viewer', 'owner'] : ['reseller'];
  const groups = useCreatableGroups(!team);
  const [role, setRole] = useState<Role>(roles[0]);
  const [username, setUsername] = useState('');
  const [email, setEmail] = useState('');
  const [company, setCompany] = useState('');
  const [dns, setDns] = useState('');
  const [notes, setNotes] = useState('');
  const [parentId, setParentId] = useState(0); // the team: 0 = a top-level reseller
  const [groupId, setGroupId] = useState(0);
  const [everyGroup, setEveryGroup] = useState(false); // the team: any group, not only those of the account above
  const [access, setAccess] = useState<Access>(status?.email_enabled ? 'invite' : 'password');
  const [password, setPassword] = useState('');
  const [perms, setPerms] = useState<Record<string, string>>({ lines: 'write', support: 'write', connections: 'read' });
  const [error, setError] = useState('');

  const everyone = accounts.data ?? [];
  // every reseller account as a parent, in tree order and indented by its depth
  const parentChoices = treeOrder(everyone.filter((a) => isResellerRole(a.role)));
  const parent = isStaff ? parentId : me?.id ?? 0;
  // the team below an account: the groups that account may create sub-resellers in (all when it has none)
  const parentRights = useAccountPermissions(isStaff && resellerRoleOf(role) ? parent : 0);
  const parentSubs = parent && isStaff ? parentRights.data?.effective.sub_groups ?? [] : [];
  const allGroups = groups.data ?? [];
  // the team may put the account in any group (the server allows it); the form offers those of the account above first
  const groupChoices = parentSubs.length && !everyGroup ? allGroups.filter((g) => parentSubs.includes(g.id)) : allGroups;
  const group = groupChoices.some((g) => g.id === groupId) ? groupId : groupChoices[0]?.id || 0;
  const resellerRole = isResellerRole(role);
  // Staff set a DNS for a top-level reseller account; an account below another runs under the DNS above until it may set its own.
  const canSetDNS = isStaff && resellerRole && !parent;
  const parentName = (isStaff ? everyone.find((a) => a.id === parent)?.username : me?.username) ?? '';
  const invite = access === 'invite';
  const ready = !!username.trim() && !!email.trim() && (invite || password.length >= 10) && (!resellerRole || group > 0);

  if (!canWrite || (team && !isOwner)) return <Alert tone="warning">{t('error.insufficient_role')}</Alert>;
  if (accounts.isLoading || (!team && groups.isLoading)) return <Skeleton className="h-96" />;

  const submit = async () => {
    setError('');
    try {
      const body: AccountInput = { username: username.trim(), email: email.trim(), role, company: company.trim(), ...(isStaff ? { notes: notes.trim() } : { parent_notes: notes.trim() }) };
      if (!invite) body.password = password;
      if (canSetDNS && dns.trim()) body.dns = dns.trim();
      if (resellerRole && isStaff && parent) body.parent_id = parent;
      if (resellerRole && group) body.group_id = group;
      if (role === 'staff') body.permissions = perms;
      const r = await create.mutateAsync(body);
      toast(r.invited ? t('admin.invite_sent', { email: r.admin.email }) : t('admin.saved'));
      nav(listPath);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  const title = team ? t('admin.new_team_member') : isStaff ? t('admin.new_reseller') : t('admin.new_subreseller');
  return (
    <form onSubmit={(e) => { e.preventDefault(); if (ready) submit(); }} noValidate>
      <Link to={listPath} className="mb-3 inline-flex items-center gap-1 text-sm text-muted hover:text-text">
        <ArrowLeft className="size-3.5" />{team ? t('admin.nav_team') : isStaff ? t('admin.nav_resellers') : t('admin.nav_subresellers')}
      </Link>
      <PageHeader icon={<UserPlus />} title={title} description={team ? t('admin.team_sub') : isStaff ? t('admin.resellers_sub') : t('admin.subresellers_sub')} />
      {error && <Alert tone="danger" className="mb-4">{error}</Alert>}
      <div className="grid items-start gap-4 lg:grid-cols-2">
        <div className="space-y-4">
          <Card><CardHeader title={t('admin.acct_section_account')} /><CardBody className="space-y-5">
            {roles.length > 1 && (
              <Field label={t('admin.col_role')} hint={t(`admin.role_${role}_desc`)}>
                {(id) => <Select id={id} value={role} onChange={(e) => { setRole(e.target.value as Role); setParentId(0); }}>{roles.map((r) => <option key={r} value={r}>{t(`admin.role_${r}`)}</option>)}</Select>}
              </Field>
            )}
            {resellerRole && isStaff && (
              <Field label={t('admin.parent_account')} hint={t('admin.parent_account_hint')}>
                {(id) => (
                  <Select id={id} value={parent} onChange={(e) => setParentId(Number(e.target.value))}>
                    <option value={0}>{t('admin.parent_none')}</option>
                    {parentChoices.map(([a, depth]) => <option key={a.id} value={a.id}>{'\u00a0\u00a0'.repeat(depth)}{depth ? '└ ' : ''}{a.username}{a.company ? ` · ${a.company}` : ''}{a.group_name ? ` (${a.group_name})` : ''}</option>)}
                  </Select>
                )}
              </Field>
            )}
            {resellerRole && (
              <Field label={t('admin.reseller_group')} hint={isStaff && parentSubs.length && !everyGroup ? t('admin.reseller_group_parent_hint', { name: parentName }) : t('admin.reseller_group_hint')}>
                {(id) => (
                  <div className="space-y-3">
                    {groupChoices.length === 0
                      ? <Alert tone="warning">{t('admin.no_creatable_groups')}</Alert>
                      : (
                        <Select id={id} value={group} onChange={(e) => setGroupId(Number(e.target.value))}>
                          {groupChoices.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
                        </Select>
                      )}
                    {isStaff && parentSubs.length > 0 && (
                      <Checkbox checked={everyGroup} onChange={setEveryGroup} label={t('admin.ap_all_groups')} description={t('admin.ap_all_groups_desc', { name: parentName })} />
                    )}
                  </div>
                )}
              </Field>
            )}
            <Field label={t('admin.f_username')} required hint={t('admin.acct_username_hint')}>
              {(id) => <Input id={id} value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off" autoFocus />}
            </Field>
            <Field label={t('admin.access')} hint={invite ? t('admin.invite_desc') : t('admin.acct_password_hint')}>
              {(id) => (
                <div className="space-y-3">
                  {status?.email_enabled
                    ? (
                      <Segmented<Access> value={access} onChange={setAccess} options={[
                        { value: 'invite', label: <><Mail className="size-3.5" />{t('admin.send_invite')}</> },
                        { value: 'password', label: <><KeyRound className="size-3.5" />{t('admin.set_password_now')}</> },
                      ]} />
                    )
                    : <Alert tone="info">{t('error.email_disabled')}</Alert>}
                  {!invite && <PasswordInput id={id} value={password} onChange={setPassword} autoComplete="new-password" strength showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
                </div>
              )}
            </Field>
            <Field label={t('admin.f_email')} required hint={invite ? t('admin.acct_email_invite_hint') : t('admin.acct_email_hint')}>
              {(id) => <Input id={id} type="email" value={email} onChange={(e) => setEmail(e.target.value)} autoComplete="off" placeholder="name@example.com" />}
            </Field>
          </CardBody></Card>
        </div>

        <div className="space-y-4">
          {(resellerRole || canSetDNS) && (
            <Card><CardHeader title={t('admin.acct_section_details')} /><CardBody className="space-y-5">
              {resellerRole && <Field label={t('admin.company')}>{(id) => <Input id={id} value={company} onChange={(e) => setCompany(e.target.value)} />}</Field>}
              {canSetDNS && (
                <Field label={t('admin.f_dns')} hint={t('admin.dns_hint')}>{(id) => <Input id={id} type="url" value={dns} onChange={(e) => setDns(e.target.value)} placeholder="http://tv.example.com" className="font-mono text-[13px]" />}</Field>
              )}
              {resellerRole && !!parent && <Alert>{t('admin.subreseller_dns_note', { name: parentName })}</Alert>}
            </CardBody></Card>
          )}
          {isOwner && role === 'staff' && (
            <Card><CardHeader title={t('admin.perm_title')} description={t('admin.perm_hint')} /><CardBody>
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
            </CardBody></Card>
          )}
          <Card><CardHeader title={t('admin.notes')} /><CardBody>
            <Field label={t('admin.notes')} hint={t(isStaff ? 'admin.acct_notes_hint' : 'admin.acct_own_notes_hint')}>{(id) => <Input id={id} value={notes} onChange={(e) => setNotes(e.target.value)} />}</Field>
          </CardBody></Card>
        </div>
      </div>
      <FormBar onCancel={() => nav(listPath)} saving={create.isPending} disabled={!ready}
        saveIcon={invite ? <Mail /> : undefined} saveLabel={invite ? t('admin.send_invite') : t('admin.create')}
        info={<span className="truncate">{username.trim() && email.trim() ? (invite ? t('admin.acct_summary_invite', { name: username.trim(), email: email.trim() }) : t('admin.acct_summary_password', { name: username.trim() })) : t('admin.acct_summary_empty')}</span>} />
    </form>
  );
}

const resellerRoleOf = (r: Role) => isResellerRole(r);

/** Accounts in tree order (each below its parent, siblings by name), with their depth. */
function treeOrder(list: Admin[]): [Admin, number][] {
  const ids = new Set(list.map((a) => a.id));
  const kids = new Map<number, Admin[]>();
  const roots: Admin[] = [];
  for (const a of list) {
    if (a.parent_id && ids.has(a.parent_id)) kids.set(a.parent_id, [...(kids.get(a.parent_id) ?? []), a]);
    else roots.push(a);
  }
  const out: [Admin, number][] = [];
  const walk = (a: Admin, d: number) => {
    out.push([a, d]);
    for (const c of (kids.get(a.id) ?? []).sort((x, y) => x.username.localeCompare(y.username))) walk(c, d + 1);
  };
  for (const a of roots.sort((x, y) => x.username.localeCompare(y.username))) walk(a, 0);
  return out;
}

/** The list pages' “New …” button leads here. */
export const newAccountPath = (team: boolean, isStaff: boolean) => (team ? '/team/new' : isStaff ? '/resellers/new' : '/accounts/new');
