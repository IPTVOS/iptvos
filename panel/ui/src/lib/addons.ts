import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from './api';
import type { Package, User } from './types';

/** An add-on: a package of the kind "add-on" (extra bouquets for a price a month), with the names of its bouquets. */
export type Addon = Package & { bouquets: { id: number; name: string }[] };

/** price_cents, prices, min_prices: a month in the shop, as a package has them (0 = not sold there). */
export type AddonInput = {
  name: string; enabled: boolean; credits: number; bouquet_ids: number[]; fits_package_ids: number[];
  price_cents: number; prices: Record<string, number>; min_prices: Record<string, number>;
};

/** An add-on a line has: ends_at when it was left out of a renewal (else it runs to the line's end); refund: what comes back if it is removed now; fits_package_ids: the packages it is for (empty: every one). */
export interface LineAddon { id: number; name: string; added_at: string; ends_at: string | null; refund: number; fits_package_ids: number[] }

/** An add-on a line can get: the caller's price a month, and for the days the line still runs. */
export interface AddonOffer { id: number; name: string; bouquet_ids: number[]; monthly: number; days: number; credits: number }

/** What a line has and can get (block: why it takes none, a reason of store/addons.go; free: the caller pays nothing). */
export interface LineAddons { block: string; has: LineAddon[]; offers: AddonOffer[]; days: number; free: boolean; refund_off?: boolean }

/** The team: every add-on; a reseller: the ones it may sell, at its price. */
export const useAddons = (enabled = true) =>
  useQuery({ queryKey: ['addons'], queryFn: () => api<Addon[]>('GET', '/api/admin/addons'), enabled });

export function useSaveAddon() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: AddonInput }) => id ? api<Addon>('PATCH', `/api/admin/addons/${id}`, body) : api<Addon>('POST', '/api/admin/addons', body),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['addons'] }),
  });
}

export function useDeleteAddon() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => api('DELETE', `/api/admin/addons/${id}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['addons'] }),
  });
}

export const useLineAddons = (id: number | null, enabled = true) =>
  useQuery({ queryKey: ['line-addons', id], queryFn: () => api<LineAddons>('GET', `/api/admin/lines/${id}/addons`), enabled: enabled && !!id, gcTime: 0 });

/** Adding and removing change the line, the balance and the ledger. */
function useAddonsChanged() {
  const qc = useQueryClient();
  return () => Promise.all(['line-addons', 'users', 'line', 'me', 'credit-log', 'addons', 'accounts'].map((k) => qc.invalidateQueries({ queryKey: [k] })));
}

export function useAddLineAddons() {
  const changed = useAddonsChanged();
  return useMutation({
    mutationFn: ({ id, addon_ids }: { id: number; addon_ids: number[] }) => api<{ line: User; added: { id: number; name: string; days: number; credits: number }[]; charged: number }>('POST', `/api/admin/lines/${id}/addons`, { addon_ids }),
    onSuccess: changed,
  });
}

export function useRemoveLineAddon() {
  const changed = useAddonsChanged();
  return useMutation({
    mutationFn: ({ id, addon }: { id: number; addon: number }) => api<{ line: User; refunded: number }>('DELETE', `/api/admin/lines/${id}/addons/${addon}`),
    onSuccess: changed,
  });
}
