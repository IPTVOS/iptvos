import { useState } from 'react';
import { Pencil, Plus, Trash2, UsersRound } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { usePackages } from '../../lib/queries';
import { useAddons } from '../../lib/addons';
import type { ResellerGroup } from '../../lib/types';
import { fromLocalInput, toLocalInput } from '../../lib/statuspage';
import {
  EMPTY_PERMISSIONS, groupPermissions, useDeleteGroup, useResellerGroups, useSaveGroup, type Named, type PermissionKey, type PermissionValues,
} from '../../lib/resellers';
import {
  Alert, Badge, Button, Card, CardHeader, DataTable, EmptyState, Field, Input, Menu, Modal, Switch, Textarea, actionsColumn, useDeleteAction, useToast, type Column,
} from '../../components/ui';
import { PermissionInput, valueText } from './permissionFields';

/**
 * Settings › Reseller groups (team): the groups with their accounts, what each may create, and
 * the permission form; dragged into their order. A group with accounts cannot be deleted.
 */
export function ResellerGroupsSettings() {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const groups = useResellerGroups();
  const pkgs = usePackages();
  const addons = useAddons();
  const save = useSaveGroup();
  const del = useDeleteGroup();
  const remove = useDeleteAction();
  const toast = useToast();
  const [edit, setEdit] = useState<ResellerGroup | 'new' | null>(null);
  const [blocked, setBlocked] = useState<ResellerGroup | null>(null);

  const list = groups.data ?? [];
  const named: Named[] = list.map((g) => ({ id: g.id, name: g.name }));
  const packages: Named[] = [...(pkgs.data ?? []).filter((p) => !p.is_trial).map((p) => ({ id: p.id, name: p.name })),
    ...(addons.data ?? []).map((a) => ({ id: a.id, name: a.name, addon: true }))]; // add-ons are handed on with the same permission
  const ctx = { groups: named, packages };

  const reorder = async (keys: (string | number)[]) => {
    try {
      await Promise.all(keys.map((k, i) => {
        const g = list.find((x) => x.id === Number(k));
        return g && g.sort !== i + 1
          ? save.mutateAsync({ id: g.id, body: { name: g.name, sort: i + 1, color: g.color, permissions: groupPermissions(g.permissions) } })
          : null;
      }));
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  const ask = (g: ResellerGroup) => {
    if ((g.accounts ?? 0) > 0) { setBlocked(g); return; }
    remove({ title: t('admin.rg_delete_title', { name: g.name }), description: t('admin.rg_delete_desc'), action: () => del.mutateAsync(g.id) });
  };

  const columns: Column<ResellerGroup>[] = [
    {
      key: 'name', header: t('admin.rg_col_name'),
      cell: (g) => <span className="font-medium text-text">{g.name}</span>,
    },
    { key: 'accounts', header: t('admin.rg_col_accounts'), align: 'right', className: 'w-28', cell: (g) => <span className="tabular">{g.accounts ?? 0}</span> },
    {
      key: 'creates', header: t('admin.rg_col_creates'), hideBelow: 'md',
      cell: (g) => {
        const p = groupPermissions(g.permissions);
        if (!p.create_subs) return <span className="text-muted">{t('admin.rp_none')}</span>;
        return p.sub_groups.length === 0 ? <span className="text-muted">{t('admin.rp_none')}</span>
          : <div className="flex flex-wrap gap-1">{p.sub_groups.map((id) => <Badge key={id}>{named.find((x) => x.id === id)?.name ?? `#${id}`}</Badge>)}</div>;
      },
    },
    { key: 'packages', header: t('admin.rg_col_packages'), hideBelow: 'lg', cell: (g) => <span className="text-text-2">{valueText('packages', groupPermissions(g.permissions).packages, ctx, t)}</span> },
    {
      key: 'rights', header: t('admin.rg_col_rights'), hideBelow: 'lg',
      cell: (g) => {
        const p = groupPermissions(g.permissions);
        const on = (['brand', 'api', 'delete_lines', 'require_2fa'] as const).filter((k) => p[k]);
        return on.length === 0 ? <span className="text-muted">{t('admin.rp_none')}</span>
          : <div className="flex flex-wrap gap-1">{on.map((k) => <Badge key={k} tone="info">{t(`admin.rp_${k}_short`)}</Badge>)}</div>;
      },
    },
    actionsColumn(t('admin.actions'), (g) => canWrite && (
      <Menu label={t('admin.actions')} items={[
        { label: t('admin.edit'), icon: <Pencil />, onSelect: () => setEdit(g) },
        'separator',
        { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => ask(g) },
      ]} />
    )),
  ];

  return (
    <div className="space-y-5">
      <Card>
        <CardHeader icon={<UsersRound />} title={t('admin.reseller_groups')} description={t('admin.rg_sub')}
          actions={canWrite && <Button size="sm" icon={<Plus />} onClick={() => setEdit('new')}>{t('admin.rg_new')}</Button>} />
        <DataTable rows={groups.data} columns={columns} rowKey={(g) => g.id} loading={groups.isLoading}
          reorder={canWrite ? reorder : undefined} onRowClick={canWrite ? (g) => setEdit(g) : undefined}
          empty={<EmptyState icon={<UsersRound />} title={t('admin.rg_empty')} description={t('admin.rg_empty_desc')} />} />
      </Card>
      {groups.isError && <Alert tone="danger">{(groups.error as Error).message}</Alert>}
      {blocked && (
        <Modal open onClose={() => setBlocked(null)} width={480} title={t('admin.rg_delete_title', { name: blocked.name })}
          footer={<Button variant="primary" onClick={() => setBlocked(null)}>{t('admin.done')}</Button>}>
          <Alert tone="warning">{t('admin.rg_delete_blocked', { name: blocked.name, n: blocked.accounts ?? 0 })}</Alert>
        </Modal>
      )}
      {edit && <GroupDialog group={edit === 'new' ? null : edit} nextSort={list.length + 1} groups={named} packages={packages} onClose={() => setEdit(null)} />}
    </div>
  );
}

function GroupDialog({ group, nextSort, groups, packages, onClose }: { group: ResellerGroup | null; nextSort: number; groups: Named[]; packages: Named[]; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const save = useSaveGroup();
  const [name, setName] = useState(group?.name ?? '');
  const [p, setP] = useState<PermissionValues>(group ? groupPermissions(group.permissions) : EMPTY_PERMISSIONS);
  const [notice, setNotice] = useState(group?.notice ?? '');
  const [until, setUntil] = useState(toLocalInput(group?.notice_until));
  const [dismissable, setDismissable] = useState(group?.notice_dismissable ?? true);
  const [error, setError] = useState('');
  const set = <K extends PermissionKey>(k: K) => (v: PermissionValues[K]) => setP((x) => ({ ...x, [k]: v }));
  // the groups it may create in: never itself
  const others = groups.filter((g) => g.id !== group?.id || p.sub_groups.includes(g.id));

  const submit = async () => {
    setError('');
    try {
      await save.mutateAsync({ id: group?.id, body: { name: name.trim(), sort: group?.sort ?? nextSort, color: group?.color ?? '', permissions: { ...p, sub_groups: p.create_subs ? p.sub_groups : [] },
        notice: notice.trim(), notice_until: notice.trim() ? fromLocalInput(until) : null, notice_dismissable: dismissable,
      } });
      toast(t('admin.saved'));
      onClose();
    } catch (e) { setError((e as Error).message); }
  };
  const row = (k: PermissionKey, control = <PermissionInput k={k} value={p[k]} onChange={set(k)} groups={others} packages={packages} />) => (
    <div className="grid items-start gap-x-4 gap-y-2 py-3 sm:grid-cols-[minmax(0,1fr)_260px]">
      <div className="min-w-0">
        <div className="text-sm font-medium text-text">{t(`admin.rp_${k}`)}</div>
        <div className="mt-0.5 text-xs text-muted">{t(`admin.rp_${k}_desc`)}</div>
      </div>
      <div className="min-w-0">{control}</div>
    </div>
  );
  return (
    <Modal open onClose={onClose} onSubmit={submit} width={680} title={group ? t('admin.rg_edit', { name: group.name }) : t('admin.rg_new')}
      description={t('admin.rg_dialog_sub')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" loading={save.isPending} disabled={!name.trim()}>{t('admin.save')}</Button></>}>
      {error && <Alert tone="danger">{error}</Alert>}
      <Field label={t('admin.rg_col_name')} required>{(id) => <Input id={id} value={name} maxLength={60} onChange={(e) => setName(e.target.value)} />}</Field>
      <div className="divide-y divide-border border-t border-border">
        {row('create_subs')}
        {p.create_subs && row('sub_groups')}
        {row('packages')}
        {row('trials_per_day')}
        {row('trials_max_active')}
        {row('trial_min_credits')}
        {p.create_subs && row('sub_fee')}
        {row('brand')}
        {row('api')}
        {row('delete_lines')}
        {row('see_passwords')}
        {row('edit_restrictions')}
        {row('cards')}
        {row('require_2fa')}
      </div>
      <div className="space-y-4 border-t border-border pt-4">
        <Field label={t('admin.gn_field')} hint={t('admin.gn_field_hint', { n: 1000 - notice.length })}>
          {(id) => <Textarea id={id} rows={3} maxLength={1000} value={notice} onChange={(e) => setNotice(e.target.value)} />}
        </Field>
        {notice.trim() !== '' && (
          <>
            <Field label={t('admin.gn_until')} hint={t('admin.gn_until_hint')}>
              {(id) => <Input id={id} type="datetime-local" className="max-w-64" value={until} onChange={(e) => setUntil(e.target.value)} />}
            </Field>
            <Switch checked={dismissable} onChange={setDismissable} label={t('admin.gn_dismissable')} description={t('admin.gn_dismissable_desc')} />
          </>
        )}
      </div>
    </Modal>
  );
}
