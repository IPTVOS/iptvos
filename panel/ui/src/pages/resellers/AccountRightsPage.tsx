import { useMemo, useState, type ReactNode } from 'react';
import { MIN_CREDITS, parseCredits, subCredits } from '../../lib/credits';
import { useNavigate, useParams } from 'react-router';
import { AlertTriangle, Coins, ShieldCheck, SlidersHorizontal } from 'lucide-react';
import { useAuth } from '../../lib/auth';
import { useI18n } from '../../lib/i18n';
import { useAccounts, useCreatableGroups } from '../../lib/queries';
import {
  PERMISSION_KEYS, groupPermissions, useAccountPermissions, useAccountPrices, useSaveAccountRights, type AccountPermissions, type PermissionKey, type PermissionValues,
} from '../../lib/resellers';
import {
  Alert, BackLink, Badge, Card, CardBody, CardHeader, DataTable, EmptyState, FormBar, Input, PageHeader, Segmented, Select, Skeleton, useLeaveGuard, useToast, type Column,
} from '../../components/ui';
import { PermissionInput, effectiveText, sameEffective, valueText } from './permissionFields';
import type { PriceRow } from '../../lib/resellers';

const ROWS: PermissionKey[] = PERMISSION_KEYS;

/** Where an account's Permissions & Prices are: /resellers/:id for the team, /accounts/:id for a reseller. */
export const accountRightsPath = (id: number, isStaff: boolean) => (isStaff ? `/resellers/${id}` : `/accounts/${id}`);

/**
 * Permissions & Prices of a reseller account (K-244, K-245): its group, each permission with the
 * group's value, an own value that overrides it and what it ends up with (never more than the
 * account above); the credit price of every package it may sell. The team and the account directly
 * above change them; the accounts further above only look (K-246).
 */
export function AccountRightsPage() {
  const { t } = useI18n();
  const nav = useNavigate();
  const toast = useToast();
  const { id } = useParams();
  const accountId = Number(id) || 0;
  const { isStaff, admin: me } = useAuth();
  const accounts = useAccounts(true);
  const perms = useAccountPermissions(accountId);
  const prices = useAccountPrices(accountId);
  const creatable = useCreatableGroups(!isStaff);
  const save = useSaveAccountRights(accountId);
  // edits: null = as saved
  const [groupId, setGroupId] = useState<number | null>(null);
  const [override, setOverride] = useState<Partial<PermissionValues> | null>(null);
  const [priceText, setPriceText] = useState<Record<number, string> | null>(null);
  const [error, setError] = useState('');

  const listPath = isStaff ? '/resellers' : '/accounts';
  const account = accounts.data?.find((a) => a.id === accountId);
  // the account above: in the list, or the signed-in reseller itself
  const parent = account?.parent_id ? accounts.data?.find((a) => a.id === account.parent_id) ?? (me?.id === account.parent_id ? me : undefined) : undefined;
  const d = perms.data;

  const savedOverride = d?.override ?? {};
  const cur = override ?? savedOverride;
  const group = groupId ?? d?.group_id ?? 0;
  // packages, then the add-ons (the API keeps them apart)
  const priceRows = useMemo(() => [...(prices.data?.packages ?? []), ...(prices.data?.addons ?? []).map((p) => ({ ...p, addon: true }))], [prices.data]);
  const savedPrices = Object.fromEntries(priceRows.map((p) => [p.id, p.credits == null ? '' : String(p.credits)]));
  const pt = priceText ?? savedPrices;
  const rightsDirty = !!d && (group !== (d.group_id ?? 0) || JSON.stringify(sortKeys(cur)) !== JSON.stringify(sortKeys(savedOverride)));
  const pricesDirty = priceRows.some((p) => (pt[p.id] ?? '') !== savedPrices[p.id]);
  const dirty = rightsDirty || pricesDirty;
  useLeaveGuard(dirty);

  if (perms.isLoadingError || (accounts.data && !account)) {
    return <><BackLink to={listPath} className="mb-3" /><Alert tone="danger">{perms.isLoadingError ? (perms.error as Error).message : t('error.not_found')}</Alert></>;
  }
  if (!d || !account || !prices.data) return <><BackLink to={listPath} className="mb-3" /><Skeleton className="h-96" /></>;

  const canEdit = d.can_edit;
  const parentName = parent?.username ?? (account.parent_id ? t('admin.parent_account') : '');

  const submit = async () => {
    setError('');
    const body: Parameters<typeof save.mutateAsync>[0] = {};
    if (rightsDirty) body.rights = { ...(group !== (d.group_id ?? 0) ? { group_id: group } : {}), override: cur };
    if (pricesDirty) {
      const out: Record<string, number> = {};
      const addons: Record<string, number> = {};
      for (const p of priceRows) if ((pt[p.id] ?? '') !== '') (p.addon ? addons : out)[String(p.id)] = parseCredits(pt[p.id]) ?? NaN;
      if ([...Object.values(out), ...Object.values(addons)].some((v) => Number.isNaN(v) || v < MIN_CREDITS)) { setError(t('admin.ap_price_min')); return; }
      body.prices = out;
      body.addon_prices = addons;
    }
    try {
      await save.mutateAsync(body);
      setGroupId(null); setOverride(null); setPriceText(null);
      toast(t('admin.saved'));
    } catch (e) { setError((e as Error).message); }
  };
  const discard = () => { setGroupId(null); setOverride(null); setPriceText(null); setError(''); };

  // the groups it can be moved to: the team every group, the account above the ones it may create
  const groupChoices = isStaff ? d.groups : (creatable.data ?? []).map((g) => ({ id: g.id, name: g.name }));
  if (d.group_id && !groupChoices.some((g) => g.id === d.group_id)) groupChoices.unshift({ id: d.group_id, name: d.group_name });

  return (
    <form onSubmit={(e) => { e.preventDefault(); if (dirty) submit(); }} noValidate>
      <BackLink to={listPath} className="mb-3">{isStaff ? t('admin.nav_resellers') : t('admin.nav_subresellers')}</BackLink>
      <PageHeader icon={<SlidersHorizontal />} title={account.username}
        description={<span className="flex flex-wrap items-center gap-x-2 gap-y-1">{t('admin.ap_title')}<Badge tone="success">{d.group_name}</Badge>
          <span className="text-muted">{account.parent_id ? t('admin.ap_below', { name: parentName }) : t('admin.parent_none')}</span></span>} />
      <div className="space-y-5">
        {error && <Alert tone="danger">{error}</Alert>}
        {!canEdit && <Alert tone="info">{t('admin.ap_read_only', { name: parentName || t('admin.ap_team') })}</Alert>}
        {canEdit && !isStaff && <Alert tone="info">{t('admin.rp_floor_hint')}</Alert>}
        <Card>
          <CardHeader icon={<ShieldCheck />} title={t('admin.ap_permissions')} description={t('admin.ap_permissions_sub')} />
          <CardBody className="space-y-0 py-0">
            <Row label={t('admin.reseller_group')} desc={t('admin.ap_group_hint')}>
              {canEdit
                ? (
                  <Select aria-label={t('admin.reseller_group')} value={group} onChange={(e) => setGroupId(Number(e.target.value))}>
                    {groupChoices.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
                  </Select>
                )
                : <span className="text-sm font-medium text-text">{d.group_name}</span>}
            </Row>
            {ROWS.map((k) => (
              <PermissionRow key={k} k={k} d={d} cur={cur} canEdit={canEdit} parentName={parentName} changedGroup={group !== (d.group_id ?? 0)}
                onChange={(next) => setOverride(next)} />
            ))}
          </CardBody>
        </Card>
        <PricesCard rows={priceRows} name={account.username} parentName={parentName} canEdit={canEdit} text={pt}
          onChange={(pid, v) => setPriceText({ ...pt, [pid]: v })} />
      </div>
      {canEdit && <FormBar dirty={dirty} onDiscard={discard} onCancel={() => nav(listPath)} saving={save.isPending} disabled={!dirty} />}
    </form>
  );
}

const sortKeys = (o: object) => Object.fromEntries(Object.entries(o).sort(([a], [b]) => a.localeCompare(b)));

/** One line of the permissions card: what it is on the left, its control on the right. */
function Row({ label, desc, meta, children }: { label: ReactNode; desc: ReactNode; meta?: ReactNode; children: ReactNode }) {
  return (
    <div className="grid items-start gap-x-6 gap-y-3 border-b border-border py-4 last:border-b-0 md:grid-cols-[minmax(0,1fr)_minmax(0,340px)]">
      <div className="min-w-0">
        <div className="text-sm font-medium text-text">{label}</div>
        <div className="mt-0.5 text-xs text-muted">{desc}</div>
        {meta && <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-text-2">{meta}</div>}
      </div>
      <div className="min-w-0 space-y-2">{children}</div>
    </div>
  );
}

function PermissionRow({ k, d, cur, canEdit, parentName, changedGroup, onChange }: {
  k: PermissionKey;
  d: AccountPermissions;
  cur: Partial<PermissionValues>;
  canEdit: boolean;
  parentName: string;
  /** another group is picked but not saved: its values are not known here yet */
  changedGroup: boolean;
  onChange: (next: Partial<PermissionValues>) => void;
}) {
  const { t } = useI18n();
  const packages = [...d.packages, ...(d.addons ?? [])];
  const ctx = { groups: d.groups, packages };
  const groupValue = groupPermissions(d.group_permissions)[k];
  const own = k in cur;
  const value = (own ? cur[k] : groupValue) as PermissionValues[typeof k];
  const capped = !sameEffective(k, d.own, d.effective);
  const set = (mode: 'group' | 'own') => {
    const next = { ...cur };
    if (mode === 'group') delete next[k];
    else (next as Record<string, unknown>)[k] = groupValue;
    onChange(next);
  };
  return (
    <Row label={t(`admin.rp_${k}`)} desc={t(`admin.rp_${k}_desc`)}
      meta={<>
        <span>{t('admin.ap_group_value', { v: changedGroup ? '…' : valueText(k, groupValue, ctx, t) })}</span>
        <span className="font-medium text-text">{t('admin.ap_effective', { v: effectiveText(k, d.effective, ctx, t) })}</span>
        {capped && <Badge tone="warning">{t('admin.ap_capped', { name: parentName })}</Badge>}
      </>}>
      {canEdit ? <>
        <div>
          <Segmented<'group' | 'own'> value={own ? 'own' : 'group'} onChange={set} size="sm"
            options={[{ value: 'group', label: t('admin.ap_from_group') }, { value: 'own', label: t('admin.ap_own') }]} />
        </div>
        {own && <div><PermissionInput k={k} value={value} onChange={(v) => onChange({ ...cur, [k]: v })} groups={d.groups} packages={packages} /></div>}
      </> : (
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <Badge>{own ? t('admin.ap_own') : t('admin.ap_from_group')}</Badge>
          {own && <span className="text-text">{valueText(k, value, ctx, t)}</span>}
        </div>
      )}
    </Row>
  );
}

function PricesCard({ rows, name, parentName, canEdit, text, onChange }: {
  rows: PriceRow[]; name: string; parentName: string; canEdit: boolean; text: Record<number, string>; onChange: (id: number, v: string) => void;
}) {
  const { t } = useI18n();
  const columns: Column<PriceRow>[] = useMemo(() => [
    {
      key: 'name', header: t('admin.col_package'),
      cell: (p) => <div className="min-w-0"><div className="font-medium text-text">{p.name}</div><div className="text-xs text-muted">{p.addon ? t('admin.addon_per_month') : t('admin.n_days', { n: p.duration_days })}</div></div>,
    },
    { key: 'list', header: t('admin.ap_col_list'), align: 'right', hideBelow: 'sm', className: 'w-36', cell: (p) => <span className="tabular">{p.list_credits}</span> },
    ...(parentName ? [{ key: 'parent', header: t('admin.ap_col_parent', { name: parentName }), align: 'right' as const, className: 'w-40', cell: (p: PriceRow) => <span className="tabular">{p.parent_credits}</span> }] : []),
    {
      key: 'price', header: t('admin.ap_col_price', { name }), className: 'w-56',
      cell: (p) => {
        // below what the account above pays: allowed (selling at a loss), but said
        const typed = canEdit && (text[p.id] ?? '') !== '' ? parseCredits(text[p.id]) : undefined;
        const price = canEdit ? (typed ?? p.list_credits) : p.credits ?? p.list_credits;
        const loss = parentName ? subCredits(p.parent_credits, price) : 0;
        // at least 0.1 credit, one decimal place (the panel refuses anything else)
        const bad = typed === null || (typed !== undefined && typed < MIN_CREDITS);
        return (
          <div className="space-y-1.5">
            {canEdit
              ? <Input aria-label={t('admin.ap_col_price', { name })} inputMode="decimal" className="tabular" value={text[p.id] ?? ''} placeholder={String(p.list_credits)}
                aria-invalid={bad || undefined} onChange={(e) => onChange(p.id, e.target.value.replace(/[^0-9.,]/g, '').slice(0, 9))} />
              : <span className="tabular">{p.credits ?? <span className="text-muted">{p.list_credits}</span>}</span>}
            {bad && <p className="text-xs text-danger">{t('admin.ap_price_min')}</p>}
            {!bad && loss > 0 && (
              <p className="flex items-start gap-1.5 text-xs text-text-2">
                <AlertTriangle aria-hidden className="mt-0.5 size-3.5 shrink-0 text-warning" />{t('admin.ap_price_below', { name: parentName, n: loss })}
              </p>
            )}
          </div>
        );
      },
    },
  ], [t, parentName, name, canEdit, text, onChange]);
  return (
    <Card>
      <CardHeader icon={<Coins />} title={t('admin.ap_prices')} description={t('admin.ap_prices_sub', { name })} />
      <DataTable rows={rows} columns={columns} rowKey={(p) => p.id} keys={false}
        empty={<EmptyState icon={<Coins />} title={t('admin.ap_prices_empty', { name })} />} />
    </Card>
  );
}
