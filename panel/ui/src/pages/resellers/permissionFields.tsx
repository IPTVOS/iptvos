import { useI18n } from '../../lib/i18n';
import type { ResellerPermissions } from '../../lib/types';
import type { Named, PermissionKey, PermissionValues } from '../../lib/resellers';
import { Checkbox, CreditInput, Input, MultiSelect, Segmented } from '../../components/ui';

type T = (k: string, v?: Record<string, string | number>) => string;

/** The permissions in the order the forms show them; the yes/no ones as one kind. */
export const BOOL_KEYS = ['create_subs', 'brand', 'api', 'delete_lines', 'require_2fa', 'see_passwords', 'edit_restrictions', 'cards'] as const;
/** Amounts of credits (0 = none). */
export const isCreditKey = (k: PermissionKey): k is 'trial_min_credits' | 'sub_fee' => k === 'trial_min_credits' || k === 'sub_fee';
export const isBoolKey = (k: PermissionKey): k is (typeof BOOL_KEYS)[number] => (BOOL_KEYS as readonly string[]).includes(k);

/** "Alpha, Beta +3 more" for a list of ids. */
function names(ids: number[], all: Named[], t: T): string {
  const by = new Map(all.map((x) => [x.id, x.name]));
  const list = ids.map((id) => by.get(id) ?? `#${id}`);
  if (list.length <= 3) return list.join(', ');
  return `${list.slice(0, 3).join(', ')} ${t('admin.rp_n_more', { n: list.length - 3 })}`;
}

/** A group's or an override's value of one permission, as text. */
export function valueText(k: PermissionKey, v: PermissionValues[PermissionKey] | undefined, ctx: { groups: Named[]; packages: Named[] }, t: T): string {
  if (isBoolKey(k)) return v ? t('admin.rp_yes') : t('admin.rp_no');
  if (isCreditKey(k)) return creditsText((v as number | undefined) ?? 0, t);
  if (k === 'trials_per_day' || k === 'trials_max_active') {
    if (v == null) return t('admin.rp_panel_default');
    return effectiveText(k, { [k]: v } as unknown as ResellerPermissions, ctx, t);
  }
  const ids = (v as number[] | undefined) ?? [];
  if (k === 'packages') return ids.length === 0 ? t('admin.all_packages') : names(ids, ctx.packages, t);
  return ids.length === 0 ? t('admin.rp_none') : names(ids, ctx.groups, t);
}

/** An effective permission (after the panel's default and the account above), as text. */
export function effectiveText(k: PermissionKey, e: ResellerPermissions, ctx: { groups: Named[]; packages: Named[] }, t: T): string {
  switch (k) {
    case 'packages': return e.all_packages ? t('admin.all_packages') : e.packages.length === 0 ? t('admin.rp_none') : names(e.packages, ctx.packages, t);
    case 'sub_groups': return e.sub_groups.length === 0 ? t('admin.rp_none') : names(e.sub_groups, ctx.groups, t);
    case 'trials_per_day': return e.trials_per_day === 0 ? t('admin.rp_trials_off') : String(e.trials_per_day);
    case 'trials_max_active': return e.trials_max_active === 0 ? t('admin.rp_no_cap') : String(e.trials_max_active);
    case 'trial_min_credits': case 'sub_fee': return creditsText(e[k], t);
    default: return e[k] ? t('admin.rp_yes') : t('admin.rp_no');
  }
}

const creditsText = (n: number, t: T) => (n > 0 ? t(n === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n }) : t('admin.rp_none'));

/** Whether an effective permission is the same as another (the account's own before the cap). */
export function sameEffective(k: PermissionKey, a: ResellerPermissions, b: ResellerPermissions): boolean {
  if (k === 'packages') return a.all_packages === b.all_packages && [...a.packages].sort().join() === [...b.packages].sort().join();
  if (k === 'sub_groups') return [...a.sub_groups].sort().join() === [...b.sub_groups].sort().join();
  return a[k] === b[k];
}

/**
 * The control of one permission: yes / no, a list (groups; packages with "All packages"), a
 * test line limit (empty = the panel's default). The same in the group dialog and on an account.
 */
export function PermissionInput<K extends PermissionKey>({ k, value, onChange, groups, packages, id }: {
  k: K;
  value: PermissionValues[K];
  onChange: (v: PermissionValues[K]) => void;
  groups: Named[];
  packages: Named[];
  id?: string;
}) {
  const { t } = useI18n();
  const set = onChange as (v: unknown) => void;
  if (isBoolKey(k)) {
    return (
      <Segmented<'yes' | 'no'> value={value ? 'yes' : 'no'} onChange={(v) => set(v === 'yes')}
        options={[{ value: 'yes', label: t('admin.rp_yes') }, { value: 'no', label: t('admin.rp_no') }]} />
    );
  }
  if (k === 'trials_per_day' || k === 'trials_max_active') {
    const n = value as number | null;
    return (
      <Input id={id} inputMode="numeric" className="tabular" value={n == null ? '' : String(n)} placeholder={t('admin.rp_panel_default')}
        onChange={(e) => {
          const s = e.target.value.replace(/[^0-9]/g, '');
          set(s === '' ? null : Math.min(Number(s), k === 'trials_per_day' ? 1000 : 10000));
        }} />
    );
  }
  if (isCreditKey(k)) {
    const n = value as number;
    return <CreditInput id={id} value={n > 0 ? n : null} min={0} max={1_000_000} placeholder={t('admin.rp_none')} onChange={(v) => set(v)} />;
  }
  const ids = value as number[];
  if (k === 'packages') {
    const all = ids.length === 0;
    return (
      <div className="space-y-2">
        <Checkbox checked={all} label={t('admin.all_packages')}
          onChange={(v) => set(v ? [] : packages.slice(0, 1).map((p) => p.id))} />
        {!all && (
          <MultiSelect options={packages.map((p) => ({ id: p.id, label: p.addon ? `${p.name} · ${t('admin.addon')}` : p.name }))} value={ids} onChange={(v) => set(v)}
            placeholder={t('admin.rp_pick_packages')} emptyLabel={t('admin.no_results')} removeLabel={t('admin.remove')} />
        )}
      </div>
    );
  }
  return (
    <MultiSelect options={groups.map((g) => ({ id: g.id, label: g.name }))} value={ids} onChange={(v) => set(v)}
      placeholder={t('admin.rp_pick_groups')} emptyLabel={t('admin.no_results')} removeLabel={t('admin.remove')} />
  );
}
