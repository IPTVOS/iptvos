import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from './api';
import type { ResellerGroup, ResellerPermissions } from './types';

// Reseller groups, an account's permissions and its prices (K-243 … K-246, plan 23).

/** The permissions of a group (every key) or an account's override (only the keys it sets). */
export interface PermissionValues {
  create_subs: boolean;
  sub_groups: number[];
  /** [] = every package */
  packages: number[];
  /** null = the panel's default (Settings › General) */
  trials_per_day: number | null;
  trials_max_active: number | null;
  brand: boolean;
  api: boolean;
  delete_lines: boolean;
  require_2fa: boolean;
  see_passwords: boolean;
  edit_restrictions: boolean;
  cards: boolean;
  /** credits, 0 = none */
  trial_min_credits: number;
  sub_fee: number;
}
export type PermissionKey = keyof PermissionValues;
export const PERMISSION_KEYS: PermissionKey[] = ['create_subs', 'sub_groups', 'packages', 'trials_per_day', 'trials_max_active', 'trial_min_credits', 'sub_fee', 'brand', 'api', 'delete_lines',
  'see_passwords', 'edit_restrictions', 'cards', 'require_2fa'];

/** A new group's permissions (as the preset Reseller, without sub-groups). */
export const EMPTY_PERMISSIONS: PermissionValues = {
  create_subs: false, sub_groups: [], packages: [], trials_per_day: null, trials_max_active: null, brand: false, api: false, delete_lines: true,
  require_2fa: false, see_passwords: true, edit_restrictions: true, cards: false, trial_min_credits: 0, sub_fee: 0,
};

/** A group's stored permissions, every key filled in. */
export function groupPermissions(raw: Record<string, unknown> | undefined): PermissionValues {
  const r = raw ?? {};
  const ids = (v: unknown) => (Array.isArray(v) ? v.filter((x): x is number => typeof x === 'number') : []);
  const num = (v: unknown) => (typeof v === 'number' ? v : null);
  return {
    create_subs: r.create_subs === true, sub_groups: ids(r.sub_groups), packages: ids(r.packages),
    trials_per_day: num(r.trials_per_day), trials_max_active: num(r.trials_max_active),
    brand: r.brand === true, api: r.api === true, delete_lines: r.delete_lines === true,
    // a group saved before these existed: passwords and restrictions as they were, nothing required
    require_2fa: r.require_2fa === true, see_passwords: r.see_passwords !== false, edit_restrictions: r.edit_restrictions !== false, cards: r.cards === true,
    trial_min_credits: num(r.trial_min_credits) ?? 0, sub_fee: num(r.sub_fee) ?? 0,
  };
}

export interface Named { id: number; name: string; /** an add-on, handed on like a package */ addon?: boolean }

/** GET /api/admin/accounts/{id}/permissions */
export interface AccountPermissions {
  group_id: number | null;
  group_name: string;
  group_permissions: Record<string, unknown>;
  override: Partial<PermissionValues>;
  /** what it may do: override, else group, never more than the account above */
  effective: ResellerPermissions;
  /** what its group and override give it before the account above limits it */
  own: ResellerPermissions;
  /** the account above's effective permissions (null: top level) */
  parent: ResellerPermissions | null;
  can_edit: boolean;
  groups: Named[];
  /** the packages the caller may hand on */
  packages: Named[];
  /** the add-ons it may hand on, with the same permission */
  addons?: Named[];
}

/** A package the account may sell (GET …/prices). */
export interface PriceRow {
  /** an add-on: its price is for a month */
  addon?: boolean;
  id: number;
  name: string;
  duration_days: number;
  list_credits: number;
  /** what the account above pays (top level: the package's credits) */
  parent_credits: number;
  /** the price set for the account (null: the package's credits) */
  credits: number | null;
}
export interface AccountPrices { prices: Record<string, number>; packages: PriceRow[]; addon_prices: Record<string, number>; addons: PriceRow[]; can_edit: boolean }

export const useResellerGroups = (enabled = true) =>
  useQuery({ queryKey: ['reseller-groups'], queryFn: () => api<ResellerGroup[]>('GET', '/api/admin/reseller-groups'), enabled });

/** notice: left out, the group keeps the one it has. */
export interface GroupInput {
  name: string; sort: number; color: string; permissions: PermissionValues;
  notice?: string; notice_until?: string | null; notice_dismissable?: boolean;
}

export function useSaveGroup() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: GroupInput }) =>
      api<ResellerGroup>(id ? 'PUT' : 'POST', id ? `/api/admin/reseller-groups/${id}` : '/api/admin/reseller-groups', body),
    onSuccess: () => Promise.all([qc.invalidateQueries({ queryKey: ['reseller-groups'] }), qc.invalidateQueries({ queryKey: ['account-permissions'] })]),
  });
}

export function useDeleteGroup() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => api('DELETE', `/api/admin/reseller-groups/${id}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['reseller-groups'] }),
  });
}

export const useAccountPermissions = (id: number) =>
  useQuery({ queryKey: ['account-permissions', id], queryFn: () => api<AccountPermissions>('GET', `/api/admin/accounts/${id}/permissions`), enabled: id > 0 });

export const useAccountPrices = (id: number) =>
  useQuery({ queryKey: ['account-prices', id], queryFn: () => api<AccountPrices>('GET', `/api/admin/accounts/${id}/prices`), enabled: id > 0 });

/** Saves an account's group and override and/or its prices; refreshes what depends on them. */
export function useSaveAccountRights(id: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ rights, prices, addon_prices }: { rights?: { group_id?: number; override?: Partial<PermissionValues> }; prices?: Record<string, number>; addon_prices?: Record<string, number> }) => {
      if (rights) await api('PUT', `/api/admin/accounts/${id}/permissions`, rights);
      if (prices) await api('PUT', `/api/admin/accounts/${id}/prices`, { prices, addon_prices: addon_prices ?? {} });
    },
    onSettled: () => Promise.all(['account-permissions', 'account-prices', 'accounts', 'reseller-groups'].map((k) => qc.invalidateQueries({ queryKey: [k] }))),
  });
}
