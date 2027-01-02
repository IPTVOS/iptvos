import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, ApiError } from './api';
import { useAuth } from './auth';
import type { StoreModule, StorePageData } from './store';
import type {
  HealthData, ProviderAccountInfo, ShopCategory, StartAttempt, StreamHealthInfo, StreamQuality, LookupHit, MediaRequest, ProblemReport, ProviderAutoResult,
  Health, StreamLive, PlayoutChannel, PlayoutDetail, PlayoutItemInput, PlayoutOptions, PlayoutSources, AuditEntry, AuditSummary, LogStats,
  TMDBHit, VODEpisode, VODFile, VODItem, VODLibrary, VODSeason, LibraryTitle,
  EPGChannel, EPGDecision, EPGMapResult, EPGProgramme, EPGSource, EPGSuggestion, LibraryLogo, LogoAssignResult, LogoStatus,
  Admin, Bouquet, CatalogContent, OwnTemplate, Category, Connection, CreditEntry, ResellerGroup, Dashboard, ImportAction, ImportGroup, ImportResult, ImportSavedMapping, LineAccess, CatalogEntries, Package, ProbeResult, Provider, ProviderEntries, Role, SettingsResponse, SettingsValues, Stats, Stream, SystemSnapshot, User, LineIP, BillingSetup, CreditPack, BillingOffer, Order, Coupon, Currencies, UnlimitedPlan, AccountPlan, ShopText, PlayScheme } from './types';
import type { Denial } from './tickets';

// Live views poll every 5s; management lists refresh on focus and after mutations.
const LIVE = 5000;
/** How often lists refetch: fast (a running job), steady (health, builds), slow (lists that change by hand), idle (rarely). */
const POLL = { fast: 3000, steady: 10000, slow: 15000, idle: 60000 } as const;

export const useStats = (enabled = true) =>
  useQuery({ queryKey: ['stats'], queryFn: () => api<Stats>('GET', '/api/admin/stats'), refetchInterval: LIVE, enabled });

export const useSystem = (enabled = true) =>
  useQuery({ queryKey: ['system'], queryFn: () => api<SystemSnapshot>('GET', '/api/admin/system'), refetchInterval: LIVE, enabled });


/** live = false: the list stays as it is (the page's pause). */
export const useConnections = (live = true) =>
  useQuery({ queryKey: ['connections'], queryFn: () => api<Connection[]>('GET', '/api/admin/connections'), refetchInterval: live ? LIVE : false });

/** Every line of the caller. live = false: read once, for a page that only picks a line. */
export const useUsers = ({ enabled = true, live = true } = {}) =>
  useQuery({ queryKey: ['users'], queryFn: () => api<User[]>('GET', '/api/admin/lines'), refetchInterval: live ? POLL.slow : false, enabled });

/** Lines whose name, notes, customer or MAC holds `q`, the first `n` by name. */
export const searchLines = (q: string, n: number) =>
  api<{ items: User[] }>('GET', `/api/admin/lines?${new URLSearchParams({ page: '1', per_page: String(n), q })}`).then((r) => r.items);

/** One line, read anew each time a page opens it (its form starts from what the line is now). */
export const useLine = (id: string | undefined) =>
  useQuery({ queryKey: ['line', id], queryFn: () => api<User>('GET', `/api/admin/lines/${id}`), enabled: !!id, gcTime: 0, staleTime: Infinity, refetchOnWindowFocus: false, retry: false });

export const useStreams = (enabled = true) =>
  useQuery({ queryKey: ['streams'], queryFn: () => api<Stream[]>('GET', '/api/admin/streams'), enabled });

function useInvalidate(...keys: string[]) {
  const qc = useQueryClient();
  return () => Promise.all(keys.map((k) => qc.invalidateQueries({ queryKey: [k] })));
}

export type UserInput = Partial<{
  kind: 'line' | 'mag';
  macs: string[];
  username: string;
  password: string;
  status: string;
  exp_date: string | null;
  max_connections: number;
  lang_preference: string;
  is_trial: boolean;
  bouquet_ids: number[];
  package_id: number;
  notes: string;
  admin_notes: string; // staff only
  owner_id: number;
  customer_id: number;
  adult_mode: string;
  adult_pin: string; // '' removes the PIN
  allowed_ips: string[];
  allowed_countries: string[];
  allowed_uas: string[];
  isp_lock: boolean;
  reset_isp: boolean;
  allow_vpn: boolean;
  vod_mode: string; // auto | direct | variant (staff)
  vod_language: string; // '' = the bouquets'
  vod_listing: string; // '' = the panel's setting | each | work
  play_scheme: PlayScheme; // #192
  parent_pin: string; // MAG lines, '' = 0000
  prefer_server: number; out_formats: string[]; conn_rule: string; // how the line is served (staff)
}>;

export function useSaveUser() {
  const invalidate = useInvalidate('users', 'stats', 'dashboard', 'me', 'accounts');
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: UserInput }) =>
      id ? api<User>('PATCH', `/api/admin/lines/${id}`, body) : api<User>('POST', '/api/admin/lines', body),
    onSuccess: invalidate,
  });
}

export function useDeleteUser() {
  const invalidate = useInvalidate('users', 'stats', 'dashboard', 'connections');
  const credits = useInvalidate('credit-log', 'me', 'accounts');
  return useMutation({
    mutationFn: (id: number) => api<{ refunded: number } | undefined>('DELETE', `/api/admin/lines/${id}`),
    onSuccess: () => { invalidate(); credits(); },
  });
}

export type StreamInput = Partial<{
  server_ids: number[]; // a new live channel's stream servers (#188: at least one)
  name: string;
  stream_slug: string;
  source_url: string;
  stream_type: 'live' | 'vod';
  enabled: boolean;
  category: string;
  logo_url: string;
  epg_channel_id: string;
  sort_order: number;
  category_id: number;
  category_ids: number[];
  provider_id: number; // 0 = none
  notes: string;
  archive_days: number;
  epg_offset: number;
  epg_language: string;
  radio: boolean;
  delivery: import('./types').StreamDelivery;
  name_sync: boolean;
  restart_schedule: import('./types').RestartSchedule;
  source_user_agent: string;
  source_referer: string;
  source_headers: Record<string, string>;
  source_hls_max_bandwidth: number; // bits/s, 0 = the highest variant
  engine_options: import('./types').ChannelOptions;
  run_mode: import('./runMode').RunMode;
  backup_sources: Omit<StreamSource, 'id' | 'check'>[]; // replaces the backups, in one step with the main source
}>;

export function useSaveStream() {
  const invalidate = useInvalidate('streams', 'stats', 'categories', 'stream-sources');
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: StreamInput }) =>
      id ? api<Stream>('PATCH', `/api/admin/streams/${id}`, body) : api<Stream>('POST', '/api/admin/streams', body),
    onSuccess: invalidate,
  });
}

export function useDeleteStream() {
  const invalidate = useInvalidate('streams', 'stats');
  return useMutation({ mutationFn: (id: number) => api('DELETE', `/api/admin/streams/${id}`), onSuccess: invalidate });
}

export function useKick() {
  const invalidate = useInvalidate('connections', 'stats', 'users');
  return useMutation({
    mutationFn: (id: string) => api('POST', `/api/admin/connections/${encodeURIComponent(id)}/kick`),
    onSuccess: invalidate,
  });
}

// ---- categories ---------------------------------------------------------------

/** Team-only lists (categories, bouquets, providers): reseller panels do not ask for them. */
const useStaff = () => useAuth().isStaff;

export const useCategories = () => {
  const staff = useStaff();
  return useQuery({ queryKey: ['categories'], queryFn: () => api<Category[]>('GET', '/api/admin/categories'), enabled: staff });
};

export function useSaveCategory() {
  const invalidate = useInvalidate('categories', 'streams');
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: Partial<Pick<Category, 'name' | 'category_type' | 'sort_order' | 'is_adult' | 'content_language' | 'epg_language' | 'epg_fill' | 'epg_fill_text'>> }) =>
      id ? api<Category>('PATCH', `/api/admin/categories/${id}`, body) : api<Category>('POST', '/api/admin/categories', body),
    onSuccess: invalidate,
  });
}

export function useDeleteCategory() {
  const invalidate = useInvalidate('categories', 'streams');
  return useMutation({ mutationFn: (id: number) => api('DELETE', `/api/admin/categories/${id}`), onSuccess: invalidate });
}

/** What a bulk delete did: the ids gone and, per id left, why (the server's message). */
export interface BulkDeleteResult { deleted: number[]; failed: { id: number; message: string }[] }

/**
 * Deletes one by one with the single DELETE (its checks stay: an automatic category, a
 * line's only bouquet). In turn, not at once: two bouquets of the same line deleted
 * together would each see the other still there and leave the line with none.
 */
async function deleteEach(ids: number[], path: (id: number) => string): Promise<BulkDeleteResult> {
  const r: BulkDeleteResult = { deleted: [], failed: [] };
  for (const id of ids) {
    try {
      await api('DELETE', path(id));
      r.deleted.push(id);
    } catch (e) {
      r.failed.push({ id, message: e instanceof Error ? e.message : String(e) });
    }
  }
  return r;
}

export function useDeleteCategories() {
  const invalidate = useInvalidate('categories', 'streams');
  return useMutation({ mutationFn: (ids: number[]) => deleteEach(ids, (id) => `/api/admin/categories/${id}`), onSettled: invalidate });
}

export function useReorderCategories() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (ids: number[]) => api('POST', '/api/admin/categories/reorder', { ids }),
    // Optimistic: reorder locally right away, then refetch.
    onMutate: (ids) => {
      qc.setQueryData<Category[]>(['categories'], (old) => old?.map((c) => {
        const i = ids.indexOf(c.id);
        return i >= 0 ? { ...c, sort_order: i + 1 } : c;
      }));
    },
    onSettled: () => qc.invalidateQueries({ queryKey: ['categories'] }),
  });
}

// Manual categories of library titles (series → 'series' categories, movies → 'vod').
export const useCategoryTitles = (id: number | null) =>
  useQuery({ queryKey: ['category-titles', id], queryFn: () => api<LibraryTitle[]>('GET', `/api/admin/categories/${id}/titles`), enabled: !!id });

export const useSearchTitles = (kind: 'movie' | 'series', q: string, enabled = true) =>
  useQuery({
    queryKey: ['library-titles', kind, q], enabled,
    queryFn: () => api<LibraryTitle[]>('GET', `/api/admin/vod/titles?${new URLSearchParams({ kind, q })}`),
    placeholderData: (prev) => prev,
  });

export function useSetCategoryTitles() {
  const invalidate = useInvalidate('categories', 'category-titles', 'library-titles', 'vod-item');
  return useMutation({
    mutationFn: ({ id, add, remove }: { id: number; add?: number[]; remove?: number[] }) =>
      api<{ added: number; removed: number }>('PUT', `/api/admin/categories/${id}/titles`, { add: add ?? [], remove: remove ?? [] }),
    onSuccess: invalidate,
  });
}

export function useSetItemCategory() {
  const invalidate = useInvalidate('categories', 'category-titles', 'library-titles', 'vod-item', 'title-detail', 'titles');
  return useMutation({
    mutationFn: ({ id, category_id }: { id: number; category_id: number | null }) =>
      api<{ category_id: number | null }>('PUT', `/api/admin/vod/items/${id}/category`, { category_id }),
    onSuccess: invalidate,
  });
}

/** A title's manual categories, the first one its primary one; from_ids: those shown, so that nobody's change is overwritten unseen. */
export function useSetItemCategories() {
  const invalidate = useInvalidate('categories', 'category-titles', 'library-titles', 'vod-item', 'title-detail', 'titles');
  return useMutation({
    mutationFn: ({ id, category_ids, from_ids }: { id: number; category_ids: number[]; from_ids: number[] }) =>
      api<{ category_ids: number[] }>('PUT', `/api/admin/vod/items/${id}/categories`, { category_ids, main_id: category_ids[0] ?? 0, from_ids }),
    onSettled: invalidate, // refused: somebody else's change is shown
  });
}

// ---- bouquets ------------------------------------------------------------------

/** The global bouquet order (the Bouquets list's drag and drop): optimistic, then refetched. */
export function useReorderBouquets() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (ids: number[]) => api('POST', '/api/admin/bouquets/reorder', { ids, reset_lines: false }),
    onMutate: (ids) => {
      qc.setQueryData<Bouquet[]>(['bouquets'], (old) => old?.map((b) => {
        const i = ids.indexOf(b.id);
        return i >= 0 ? { ...b, sort_order: i + 1 } : b;
      }).sort((a, b) => a.sort_order - b.sort_order || a.name.localeCompare(b.name)));
    },
    onSettled: () => qc.invalidateQueries({ queryKey: ['bouquets'] }),
  });
}

export const useBouquets = () => {
  const staff = useStaff();
  return useQuery({ queryKey: ['bouquets'], queryFn: () => api<Bouquet[]>('GET', '/api/admin/bouquets'), enabled: staff });
};

export const useBouquet = (id: number | null) =>
  useQuery({ queryKey: ['bouquet', id], queryFn: () => api<Bouquet>('GET', `/api/admin/bouquets/${id}`), enabled: !!id });

/** Templates of categories and bouquets: the ready ones in lang, and the operator's own. */
export const useCatalogTemplates = (lang: string) =>
  useQuery({ queryKey: ['catalog-templates', lang], placeholderData: keepPreviousData, queryFn: () => api<{ ready: (CatalogContent & { key: string })[]; own: OwnTemplate[] }>('GET', `/api/admin/catalog/templates?lang=${lang}`) });
export function useSaveTemplate() {
  const invalidate = useInvalidate('catalog-templates');
  return useMutation({ mutationFn: (name: string) => api<OwnTemplate>('POST', '/api/admin/catalog/templates', { name }), onSuccess: invalidate });
}
export function useDeleteTemplate() {
  const invalidate = useInvalidate('catalog-templates');
  return useMutation({ mutationFn: (id: number) => api('DELETE', `/api/admin/catalog/templates/${id}`), onSuccess: invalidate });
}
export function useApplyTemplate() {
  const invalidate = useInvalidate('bouquets', 'categories', 'setup');
  return useMutation({ mutationFn: (body: CatalogContent) => api<{ categories: number; bouquets: number }>('POST', '/api/admin/catalog/templates/apply', body), onSuccess: invalidate });
}

export function useSaveBouquet() {
  const invalidate = useInvalidate('bouquets', 'bouquet', 'users', 'vod-libraries', 'categories', 'packages', 'restream-packages', 'setup'); // categories: their bouquet counts; packages: a new bouquet may go into all
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: { name?: string; stream_ids?: number[]; category_ids?: number[]; library_ids?: number[]; all_packages?: boolean; vod_language?: string } }) =>
      id ? api<Bouquet>('PATCH', `/api/admin/bouquets/${id}`, body) : api<Bouquet>('POST', '/api/admin/bouquets', body),
    onSuccess: invalidate,
  });
}

export function useDeleteBouquet() {
  const invalidate = useInvalidate('bouquets', 'bouquet', 'users', 'vod-libraries', 'categories', 'packages', 'restream-packages', 'setup');
  return useMutation({ mutationFn: (id: number) => api('DELETE', `/api/admin/bouquets/${id}`), onSuccess: invalidate });
}

export function useDeleteBouquets() {
  const invalidate = useInvalidate('bouquets', 'bouquet', 'users', 'vod-libraries', 'categories', 'packages', 'restream-packages', 'setup');
  return useMutation({ mutationFn: (ids: number[]) => deleteEach(ids, (id) => `/api/admin/bouquets/${id}`), onSettled: invalidate });
}

// ---- accounts (staff, resellers, sub-resellers) ----------------------------------------

export const useAccounts = (enabled = true) =>
  useQuery({ queryKey: ['accounts'], queryFn: () => api<Admin[]>('GET', '/api/admin/accounts'), enabled });

export interface AccountInput {
  username: string;
  email: string;
  role: Role;
  password?: string;
  parent_id?: number;
  group_id?: number; // reseller accounts: its group (a reseller: one of the groups it may create)
  company?: string;
  dns?: string;
  notes?: string; // the team's
  parent_notes?: string; // a reseller's own
  permissions?: Record<string, string>;
}

/** The reseller groups the signed-in account may create accounts in (the team: all). */
export function useCreatableGroups(enabled = true) {
  return useQuery({ queryKey: ['reseller-groups', 'creatable'], queryFn: () => api<ResellerGroup[]>('GET', '/api/admin/reseller-groups/creatable'), enabled });
}

export function useCreateAccount() {
  const invalidate = useInvalidate('accounts');
  return useMutation({
    mutationFn: (body: AccountInput) => api<{ admin: Admin; invited: boolean }>('POST', '/api/admin/accounts', body),
    onSuccess: invalidate,
  });
}

export function useAccountAction() {
  const invalidate = useInvalidate('accounts', 'me', 'credit-log', 'users');
  return useMutation({
    mutationFn: ({ id, action, body }: { id: number; action: 'patch' | 'delete' | 'reset-2fa' | 'invite' | 'credits' | 'parent'; body?: unknown }) =>
      action === 'patch' ? api('PATCH', `/api/admin/accounts/${id}`, body)
        : action === 'delete' ? api('DELETE', `/api/admin/accounts/${id}`)
          : api(action === 'parent' ? 'PUT' : 'POST', `/api/admin/accounts/${id}/${action}`, body),
    onSuccess: invalidate,
  });
}

/** Credit history of an account, or of the signed-in account when id is "me". */
export const useCreditLog = (id: number | 'me' | null) =>
  useQuery({
    queryKey: ['credit-log', id],
    queryFn: () => api<{ credits: number; log: CreditEntry[]; currency?: string }>('GET', id === 'me' ? '/api/auth/credits' : `/api/admin/accounts/${id}/credits`),
    enabled: id !== null,
  });

// ---- packages, dashboard, line actions -----------------------------------------------------

export const usePackages = () =>
  useQuery({ queryKey: ['packages'], queryFn: () => api<Package[]>('GET', '/api/admin/packages') });

export type PackageInput = Partial<Omit<Package, 'id' | 'sort_order' | 'line_count'>>;

// ---- billing ----
/** Payments of the operator, or (sell) of a reseller account selling credits to the accounts below it. */
const billingBase = (sell?: boolean) => (sell ? '/api/admin/billing/sell' : '/api/admin/billing');

export const useBillingSetup = (enabled = true, sell = false) =>
  useQuery({ queryKey: ['billing-setup', sell], queryFn: () => api<BillingSetup>('GET', billingBase(sell)), enabled });
export type BillingSetupInput = Omit<BillingSetup, 'pay11' | 'currency' | 'restream_enabled' | 'shop_headline' | 'shop_subline' | 'shop_trust' | 'shop_faq' | 'shop_translations' | 'shop_color' | 'updated_at'> & {
  currency?: string; restream_enabled?: boolean;
  shop_headline?: string; shop_subline?: string; shop_trust?: string; shop_faq?: { q: string; a: string }[];
  shop_translations?: Record<string, ShopText>; shop_color?: string;
};
export function useSaveBillingSetup(sell = false) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: BillingSetupInput) => api<{ setup: BillingSetup }>('PUT', billingBase(sell), body),
    onSuccess: (d) => qc.setQueryData(['billing-setup', sell], d.setup),
  });
}
/** Seller of a reseller account's credits (null = the operator). */
export interface CreditSeller { id: number; name: string; company: string }
export const useCreditPacks = (sell = false) =>
  useQuery({
    queryKey: ['credit-packs', sell],
    queryFn: () => api<{ packs: CreditPack[]; offer: BillingOffer; can_buy?: boolean; seller?: CreditSeller | null }>('GET', `${billingBase(sell)}/packs`),
  });
export function useSaveCreditPack(sell = false) {
  const invalidate = useInvalidate('credit-packs');
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: Partial<Omit<CreditPack, 'id' | 'sort_order'>> }) =>
      id ? api<CreditPack>('PATCH', `${billingBase(sell)}/packs/${id}`, body) : api<CreditPack>('POST', `${billingBase(sell)}/packs`, body),
    onSuccess: invalidate,
  });
}
export function useDeleteCreditPack(sell = false) {
  const invalidate = useInvalidate('credit-packs');
  return useMutation({ mutationFn: (id: number) => api('DELETE', `${billingBase(sell)}/packs/${id}`), onSuccess: invalidate });
}
export const useOrders = (status = '', sell = false) =>
  useQuery({
    queryKey: ['orders', status, sell],
    queryFn: () => api<Order[]>('GET', `${billingBase(sell)}/orders${status ? `?status=${status}` : ''}`), refetchInterval: 30_000,
  });
/** The order list of the Orders page: newest first, older pages on demand (before = the last order's id). */
const ORDERS_PAGE = 100;
export const useOrderPages = (status = '', sell = false) =>
  useInfiniteQuery({
    queryKey: ['orders', 'pages', status, sell], refetchInterval: 30_000, initialPageParam: 0,
    queryFn: ({ pageParam }) => {
      const q = new URLSearchParams({ limit: String(ORDERS_PAGE), ...(status ? { status } : {}), ...(pageParam ? { before: String(pageParam) } : {}) });
      return api<Order[]>('GET', `${billingBase(sell)}/orders?${q}`);
    },
    getNextPageParam: (last) => (last.length === ORDERS_PAGE ? last[last.length - 1].id : undefined),
  });
export function useBuyCredits() {
  const invalidate = useInvalidate('orders');
  return useMutation({
    mutationFn: (b: { pack_id: number; coupon?: string; method?: string }) => api<Order>('POST', '/api/admin/billing/buy', b),
    onSuccess: invalidate,
  });
}
export function useCheckOrder(sell = false) {
  const invalidate = useInvalidate('orders');
  return useMutation({ mutationFn: (id: number) => api<Order>('POST', `${billingBase(sell)}/orders/${id}/check`), onSuccess: invalidate });
}
/** Coupons of the operator, or (sell) of a reseller account: those work in all of its storefronts. */
export const useCoupons = (sell = false) => useQuery({ queryKey: ['coupons', sell], queryFn: () => api<Coupon[]>('GET', `${billingBase(sell)}/coupons`) });
export function useSaveCoupon(sell = false) {
  const invalidate = useInvalidate('coupons');
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: Partial<Coupon> }) =>
      id ? api<Coupon>('PUT', `${billingBase(sell)}/coupons/${id}`, body) : api<Coupon>('POST', `${billingBase(sell)}/coupons`, body),
    onSuccess: invalidate,
  });
}
export function useDeleteCoupon(sell = false) {
  const invalidate = useInvalidate('coupons');
  return useMutation({ mutationFn: (id: number) => api('DELETE', `${billingBase(sell)}/coupons/${id}`), onSuccess: invalidate });
}

/** The operator's price setup for further currencies: fixed rates and how converted prices are rounded. */
export const useCurrencies = (enabled = true) =>
  useQuery({ queryKey: ['billing-currencies'], queryFn: () => api<Currencies>('GET', '/api/admin/billing/currencies'), enabled });
export function useSaveCurrencies() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { base: string; fx: Record<string, number>; price_round: string; live?: Record<string, { live: boolean; markup_pct: number }>; max_move_pct?: number; every_hours?: number }) =>
      api<Currencies>('PUT', '/api/admin/billing/currencies', body),
    onSuccess: (d) => qc.setQueryData(['billing-currencies'], d),
  });
}
/** Automatic rates: fetch now, or take a held rate; main: another main currency. */
export function useCurrencyAction() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (a: { action: 'refresh' } | { action: 'confirm' | 'main'; currency: string }) =>
      api<Currencies>('POST', `/api/admin/billing/currencies/${a.action}`, a.action === 'refresh' ? undefined : { currency: a.currency }),
    onSuccess: (d, a) => {
      qc.setQueryData(['billing-currencies'], d);
      if (a.action === 'main') void qc.invalidateQueries(); // every price shown is in it
    },
  });
}
export function useOrderAction(sell = false) {
  const invalidate = useInvalidate('orders', 'me', 'credit-log');
  return useMutation({
    mutationFn: ({ id, action }: { id: number; action: 'confirm' | 'cancel' | 'deliver' }) => api('POST', `${billingBase(sell)}/orders/${id}/${action}`),
    onSuccess: invalidate,
  });
}

/** The order after returning from 11Pay; polls until it is no longer pending. */
export const useOrderByRef = (ref: string | null) =>
  useQuery({
    queryKey: ['order', ref], queryFn: () => api<Order>('GET', `/api/admin/billing/orders/${ref}`), enabled: !!ref,
    refetchInterval: (q) => (q.state.data && q.state.data.status !== 'pending' ? false : 5000),
  });

export function useSavePackage() {
  const invalidate = useInvalidate('packages');
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: PackageInput }) =>
      id ? api<Package>('PATCH', `/api/admin/packages/${id}`, body) : api<Package>('POST', '/api/admin/packages', body),
    onSuccess: invalidate,
  });
}

export function useDeletePackage() {
  const invalidate = useInvalidate('packages');
  return useMutation({ mutationFn: (id: number) => api('DELETE', `/api/admin/packages/${id}`), onSuccess: invalidate });
}

export const useDashboard = () =>
  useQuery({ queryKey: ['dashboard'], queryFn: () => api<Dashboard>('GET', '/api/admin/dashboard'), refetchInterval: POLL.slow });

export const useLineAccess = (id: number | null) =>
  useQuery({ queryKey: ['line-access', id], queryFn: () => api<LineAccess>('GET', `/api/admin/lines/${id}/access`), enabled: !!id });

export function useExtendLine() {
  const invalidate = useInvalidate('users', 'dashboard', 'me', 'credit-log', 'accounts');
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: { package_id?: number; days?: number; addon_ids?: number[] } }) => api<User & { charged?: number; addons_charged?: number }>('POST', `/api/admin/lines/${id}/extend`, body),
    onSuccess: invalidate,
  });
}

/** Moves a line to another package; its expiry stays. */
export function useChangePackage() {
  const invalidate = useInvalidate('users', 'dashboard', 'me', 'credit-log');
  return useMutation({
    mutationFn: ({ id, package_id }: { id: number; package_id: number }) => api<{ line: User; charged: number; addons_ended?: { id: number; name: string }[] }>('POST', `/api/admin/lines/${id}/package`, { package_id }),
    onSuccess: invalidate,
  });
}

/** What extending lines with a package, or changing their package, costs now: the numbers the action itself charges. */
/** packageId for extending each line with the package it has. */
export const OWN_PACKAGE = -1;
export type LineQuote = { lines: number; no_package: number; never_expires: number; skipped: number; credits: number; upgrade: number; upgraded: number; free: boolean;
  /** the part of credits that renews the lines' add-ons, and the lines that pay one */
  addons?: number; addon_lines?: number };
/** addonIds: the add-ons a renewal takes along (left out: all the lines have). */
export const useLineQuote = (ids: number[], action: 'extend' | 'package', packageId: number, enabled = true, addonIds?: number[]) =>
  useQuery({
    queryKey: ['line-quote', action, packageId, ids, addonIds ?? null], enabled: enabled && packageId !== 0 && ids.length > 0, gcTime: 0, retry: false,
    queryFn: () => api<LineQuote>('POST', '/api/admin/lines/quote', { ids, action, ...(packageId === OWN_PACKAGE ? { own_package: true } : { package_id: packageId }), ...(addonIds ? { addon_ids: addonIds } : {}) }),
  });

export function useAccount() {
  const invalidate = useInvalidate('me');
  return useMutation({
    mutationFn: ({ path, body, method = 'POST' }: { path: string; body?: unknown; method?: string }) => api<Record<string, unknown>>(method, `/api/auth/${path}`, body),
    onSuccess: invalidate,
  });
}

// ---- M3U import -------------------------------------------------------------------

export type ImportSource = { url: string } | { provider_id: number };

/** What a running import job does: download the playlist, review it, write channels, write series. */
export type ImportPhase = 'download' | 'review' | 'store' | 'series' | 'read' | '';

/** Runs an import step as a background job and polls it: a large playlist takes longer than a request may stay open. */
const importJob = <T,>(kind: 'preview' | 'run' | 'xui-analyze' | 'xui-import', body: unknown, onPhase?: (p: ImportPhase) => void) =>
  followImportJob<T>(`/api/admin/import/jobs/${kind}`, body, onPhase);
async function followImportJob<T>(path: string, body: unknown, onPhase?: (p: ImportPhase) => void): Promise<T> {
  const { id } = await api<{ id: string }>('POST', path, body);
  let failures = 0;
  try {
    for (;;) {
      await new Promise((r) => setTimeout(r, 1000));
      let s: { state: 'running' | 'done'; phase?: ImportPhase; status?: number; result?: { error?: { code?: string; message?: string } } };
      try {
        s = await api('GET', `/api/admin/import/jobs/${id}`);
        failures = 0;
      } catch (e) {
        // a network blip does not end the job; a gone job (404) or a lasting failure does
        if ((e instanceof ApiError && e.status === 404) || ++failures >= 5) throw e;
        continue;
      }
      if (s.state === 'running') { onPhase?.(s.phase ?? ''); continue; }
      const status = s.status ?? 500;
      if (status >= 400) throw new ApiError(status, s.result?.error?.code ?? 'error', s.result?.error?.message || `HTTP ${status}`);
      return s.result as T;
    }
  } finally { onPhase?.(''); }
}

// ---- XUI importer (beta) --------------------------------------------------------------

/** A finding of the XUI analysis: a code (admin.xui_note_*), how many records, a sum where the code says so. */
export type XuiNote = { code: string; count: number; amount?: number; level: 'info' | 'partial' | 'skipped'; names?: string[] };
export type XuiSection = { key: string; total: number; ready: number; partial: number; skipped: number; notes: XuiNote[] };
/** What an uploaded XUI.one backup holds and how much of it moves; nothing is written. */
/** An XUI server and its live channels: the operator maps it to an IPTV OS server. */
export type XuiServer = { id: number; name: string; main: boolean; channels: number; always_on: number };
export type XuiAnalysis = { schema: string; version: string; size: number; sections: XuiSection[]; other: { name: string; rows: number }[]; servers: XuiServer[]; live_always_on: number; live_on_demand: number };
/** What a catalog import did (or would do, dry_run): section key → count name (created, merged …) → number. */
export type XuiImportResult = { import_id?: number; dry_run: boolean; counts: Record<string, Record<string, number>>; items: XuiReportItem[]; items_cut?: boolean };
/** A record of an import's report: what happened to it (a count key such as username_taken, changed, gone). */
export type XuiReportItem = { section: string; what: string; xui_id: number; name: string; detail?: string };
/** An import run (not a dry run); items only when fetched one by one. */
export type XuiImportRun = { id: number; file_name: string; sections: string[]; created_by: string; created_at: string; counts: Record<string, Record<string, number>>; items?: XuiReportItem[]; items_cut?: boolean };
/** The XUI channels an import takes: all, those always on in XUI, those on demand in XUI. */
export type XuiStartMode = '' | 'on_demand' | 'always_on';
export type XuiPart = 'live' | 'movies' | 'series' | 'packages' | 'resellers' | 'lines';
export type XuiImportInput = {
  id: string; name: string; dry_run: boolean; engine_servers: Record<string, number>; only: XuiStartMode;
  ids: 'keep_free' | 'keep_all' | 'new'; parts: XuiPart[];
  always_on: 'live' | 'on_demand'; // the mode of the channels always on in XUI
};

export const useXuiAnalyze = (onPhase?: (p: ImportPhase) => void) =>
  useMutation({ mutationFn: (id: string) => importJob<XuiAnalysis>('xui-analyze', { id }, onPhase) });
export const useXuiImport = (onPhase?: (p: ImportPhase) => void) => {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (input: XuiImportInput) => importJob<XuiImportResult>('xui-import', input, onPhase),
    onSuccess: (r) => { if (!r.dry_run) void qc.invalidateQueries(); },
  });
};

export const deleteXuiBackup = (id: string) => api('DELETE', `/api/admin/import/xui/${id}`);
export const useXuiRuns = () => useQuery({ queryKey: ['xui-runs'], queryFn: () => api<XuiImportRun[]>('GET', '/api/admin/import/xui/runs') });
export const fetchXuiRun = (id: number) => api<XuiImportRun>('GET', `/api/admin/import/xui/runs/${id}`);

export type ImportPreview = { total: number; groups: ImportGroup[]; mapping?: ImportSavedMapping[]; skipped_lines?: number; rejected?: number; epg_urls?: string[] };

export const useImportPreview = (onPhase?: (p: ImportPhase) => void) =>
  useMutation({
    mutationFn: (src: ImportSource) => importJob<ImportPreview>('preview', { ...src, entries: true }, onPhase),
  });

/** Delivery of imported channels; on a group, unset fields inherit the request's. */
export interface ImportDelivery {
  direct?: boolean; // VOD streams: the player goes to the source itself
  archive_days?: number; // catch-up, 0-30
  run_mode?: import('./runMode').RunMode; // the new live channels' mode
}

/** Change of one channel in the review (identified by i + url); unset fields keep the playlist's. */
export interface ImportEntryEdit {
  i: number;
  url: string;
  action?: ImportAction;
  name?: string;
  logo?: string;
  tvg_id?: string;
  category_id?: number; // existing category of the entry's type
  category_name?: string; // or one by name (created when missing)
}

/** Review decision for one playlist group. */
export interface ImportMapping extends ImportDelivery {
  name: string;
  type: 'live' | 'vod';
  target_category_id?: number;
  target_name?: string;
  target_type?: 'live' | 'vod';
  adult: boolean;
  bouquet_ids: number[];
  new_bouquet: string;
  duplicates?: ImportAction; // for every entry with a match
  as_series?: boolean; // the group's episodes go to the series library (series_library_id)
  entries?: ImportEntryEdit[];
}

export type ImportRequest = ImportSource & ImportDelivery & { mapping: ImportMapping[]; series_library_id?: number; series_library_name?: string; name_sync?: boolean; content_language?: string; server_ids?: number[];
  update_servers?: boolean; update_archive?: boolean; update_epg?: boolean }; // what updated live channels take over (else they keep their own)

export function useImportRun(onPhase?: (p: ImportPhase) => void) {
  const invalidate = useInvalidate('streams', 'categories', 'bouquets', 'stats', 'vod-libraries', 'vod-items', 'titles');
  return useMutation({ mutationFn: (body: ImportRequest) => importJob<ImportResult>('run', body, onPhase), onSuccess: invalidate });
}

// ---- providers --------------------------------------------------------------

export const useProviders = (enabled = true) => {
  const staff = useStaff();
  return useQuery({ queryKey: ['providers'], queryFn: () => api<Provider[]>('GET', '/api/admin/providers'), refetchInterval: LIVE, enabled: enabled && staff });
};

export type ProviderInput = Partial<{
  name: string;
  url: string;
  max_connections: number;
  enforce_limit: boolean;
  user_agent: string;
  proxy: string;
  proxy_id: number; // a proxy entry or a group of them (0: none)
  proxy_group_id: number;
  enabled: boolean;
  notes: string;
  auto_add: boolean;
  auto_add_limit: number;
  auto_add_mode: import('./runMode').RunMode;
}>;

export function useSaveProvider() {
  const invalidate = useInvalidate('providers', 'provider-entries');
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: ProviderInput }) =>
      id ? api<Provider>('PATCH', `/api/admin/providers/${id}`, body) : api<Provider>('POST', '/api/admin/providers', body),
    onSuccess: invalidate,
  });
}

export function useDeleteProvider() {
  const invalidate = useInvalidate('providers', 'streams');
  return useMutation({ mutationFn: (id: number) => api('DELETE', `/api/admin/providers/${id}`), onSuccess: invalidate });
}

export interface EntryQuery { q: string; group: string; filter: string; page: number }

export const useProviderEntries = (id: number, f: EntryQuery) =>
  useQuery({
    queryKey: ['provider-entries', id, f],
    queryFn: () => api<ProviderEntries>('GET', `/api/admin/providers/${id}/entries?${new URLSearchParams({ ...f, page: String(f.page), per_page: '50' })}`),
    placeholderData: (prev) => prev,
    retry: false,
  });

export interface CatalogQuery { q: string; type: 'live' | 'vod' | 'all'; provider: number; filter: 'all' | 'unused' | 'working'; page: number; per_page?: number }

/** Search over the cached playlists of all enabled providers (nothing is downloaded). */
export const useCatalogEntries = (f: CatalogQuery, enabled = true) =>
  useQuery({
    queryKey: ['provider-entries', 'catalog', f],
    queryFn: () => api<CatalogEntries>('GET', `/api/admin/providers/entries?${new URLSearchParams({
      q: f.q, type: f.type, provider: String(f.provider), filter: f.filter, page: String(f.page), per_page: String(f.per_page ?? 50),
    })}`),
    placeholderData: (prev) => prev,
    retry: false,
    enabled,
  });

export function useRefreshProvider() {
  const invalidate = useInvalidate('providers', 'provider-entries', 'streams', 'provider-accounts', 'provider-account');
  return useMutation({ mutationFn: (id: number) => api('POST', `/api/admin/providers/${id}/refresh`), onSuccess: invalidate });
}

/** Looks for new playlist entries now and adds them; approve: also more than the limit. */
export function useProviderAutoAdd(id: number) {
  const invalidate = useInvalidate('providers', 'provider-entries', 'streams', 'categories');
  return useMutation({ mutationFn: (approve: boolean) => followImportJob<ProviderAutoResult>(`/api/admin/providers/${id}/auto-add/run`, { approve }), onSettled: invalidate });
}
export function useSkipAutoAdd(id: number) {
  const invalidate = useInvalidate('providers');
  return useMutation({ mutationFn: () => api('POST', `/api/admin/providers/${id}/auto-add/skip`), onSettled: invalidate });
}

export function useCheckEntry() {
  const invalidate = useInvalidate('provider-entries', 'providers');
  return useMutation({
    mutationFn: ({ id, url }: { id: number; url: string }) => api<ProbeResult>('POST', `/api/admin/providers/${id}/check`, { url }),
    onSettled: invalidate,
  });
}

/** Checks a channel's main source, or with `url` one of its stored sources (main or backup). */
export function useCheckStream() {
  const invalidate = useInvalidate('stream-checks', 'stream-sources');
  return useMutation({
    mutationFn: (a: number | { id: number; url?: string }) =>
      typeof a === 'number' ? api<ProbeResult>('POST', `/api/admin/streams/${a}/check`) : api<ProbeResult>('POST', `/api/admin/streams/${a.id}/check`, a.url ? { url: a.url } : undefined),
    onSettled: invalidate,
  });
}

export interface ApplyInput {
  url: string;
  stream_id?: number;
  create?: { name: string; category_ids: number[]; name_sync?: boolean; server_ids?: number[]; run_mode?: import('./runMode').RunMode };
  take_logo?: boolean;
  restart?: boolean;
}

export function useApplyEntry() {
  const invalidate = useInvalidate('provider-entries', 'providers', 'streams', 'stats');
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: ApplyInput }) =>
      api<{ stream: Stream; restarted: boolean }>('POST', `/api/admin/providers/${id}/apply`, body),
    onSuccess: invalidate,
  });
}

/** Adds several entries of a provider's playlist as channels (the import's rules). */
export function useAddEntries() {
  const invalidate = useInvalidate('provider-entries', 'providers', 'streams', 'stats', 'categories', 'titles', 'vod-libraries');
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: { urls: string[]; name_sync: boolean; category_id?: number; category_name?: string; bouquet_ids?: number[]; server_ids?: number[] } }) =>
      api<ImportResult>('POST', `/api/admin/providers/${id}/add`, body),
    onSuccess: invalidate,
  });
}

// ---- settings ----------------------------------------------------------------

export const useSettings = () =>
  useQuery({ queryKey: ['settings'], queryFn: () => api<SettingsResponse>('GET', '/api/admin/settings') });

export function useSaveSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: Partial<SettingsValues>) => api<SettingsResponse>('PATCH', '/api/admin/settings', body),
    onSuccess: (data) => {
      qc.setQueryData(['settings'], data);
      qc.invalidateQueries({ queryKey: ['auth-status'] });
    },
  });
}

export function useUnban() {
  const invalidate = useInvalidate('settings');
  return useMutation({ mutationFn: (ip: string) => api('DELETE', `/api/admin/settings/bans/${encodeURIComponent(ip)}`), onSuccess: invalidate });
}

// ---- bouquet membership of one channel --------------------------------------

export interface StreamBouquet { id: number; name: string; direct: boolean; via: string[] }

export const useStreamBouquets = (id: number | null) =>
  useQuery({ queryKey: ['stream-bouquets', id], queryFn: () => api<StreamBouquet[]>('GET', `/api/admin/streams/${id}/bouquets`), enabled: !!id });

export interface StreamSource { id?: number; source_url: string; provider_id: number | null; hls_max_bandwidth?: number | null; check?: ProbeResult | null }

export const useStreamSources = (id: number | null) =>
  useQuery({ queryKey: ['stream-sources', id], queryFn: () => api<StreamSource[]>('GET', `/api/admin/streams/${id}/sources`), enabled: !!id });

/** A channel's last start attempts, newest first (IPT-152). */
export const useStreamStarts = (id: number | null) =>
  useQuery({ queryKey: ['stream-starts', id], queryFn: () => api<StartAttempt[]>('GET', `/api/admin/streams/${id}/starts`), enabled: !!id, refetchInterval: 30_000 });

/** Last probe per source URL (main + backups) of a channel. */
export const useStreamChecks = (id: number | null) =>
  useQuery({ queryKey: ['stream-checks', id], queryFn: () => api<Record<string, ProbeResult>>('GET', `/api/admin/streams/${id}/checks`), enabled: !!id });


export function useSetStreamSources() {
  const invalidate = useInvalidate('stream-sources', 'stats');
  return useMutation({
    mutationFn: ({ id, sources }: { id: number; sources: StreamSource[] }) =>
      api<StreamSource[]>('PUT', `/api/admin/streams/${id}/sources`, sources),
    onSuccess: invalidate,
  });
}

export function useSetStreamBouquets() {
  const invalidate = useInvalidate('stream-bouquets', 'bouquets');
  return useMutation({
    mutationFn: ({ id, bouquetIds }: { id: number; bouquetIds: number[] }) =>
      api<StreamBouquet[]>('PUT', `/api/admin/streams/${id}/bouquets`, { bouquet_ids: bouquetIds }),
    onSuccess: invalidate,
  });
}

// ---- logo library --------------------------------------------------------------

export const useLogoStatus = (poll = false) =>
  useQuery({ queryKey: ['logo-status'], queryFn: () => api<LogoStatus>('GET', '/api/admin/logos/status'), refetchInterval: poll ? 2000 : false });

export const useLogoSearch = (q: string, country: string, page: number, enabled = true) =>
  useQuery({
    queryKey: ['logos', q, country, page],
    queryFn: () => api<{ logos: LibraryLogo[]; total: number; per_page: number; countries: { name: string; count: number }[] }>(
      'GET', `/api/admin/logos?${new URLSearchParams({ q, country, page: String(page) })}`),
    placeholderData: (prev) => prev,
    enabled,
  });

export const useLogoSuggest = (name: string) =>
  useQuery({
    queryKey: ['logo-suggest', name],
    queryFn: () => api<LibraryLogo[]>('GET', `/api/admin/logos/suggest?${new URLSearchParams({ name })}`),
    enabled: !!name.trim(),
  });

export function useLogoAction() {
  const invalidate = useInvalidate('logo-status', 'logos');
  return useMutation({ mutationFn: (what: 'sync' | 'download') => api('POST', `/api/admin/logos/${what}`), onSuccess: invalidate });
}

export function useAutoAssignLogos() {
  const invalidate = useInvalidate('streams');
  return useMutation({
    mutationFn: (body: { mode: 'missing' | 'all'; apply: boolean }) => api<LogoAssignResult>('POST', '/api/admin/logos/auto-assign', body),
    onSuccess: (r) => { if (r.applied) invalidate(); },
  });
}

// ---- EPG ------------------------------------------------------------------------------

export const useEPGSources = () =>
  useQuery({
    queryKey: ['epg-sources'],
    queryFn: () => api<{ sources: EPGSource[]; stats: { live_channels: number; with_epg_id: number; with_guide: number } }>('GET', '/api/admin/epg/sources'),
    refetchInterval: POLL.steady,
  });

export type EPGSourceInput = Partial<{ name: string; url: string; enabled: boolean; priority: number; refresh_hours: number; time_offset: number }>;

export function useSaveEPGSource() {
  const invalidate = useInvalidate('epg-sources');
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: EPGSourceInput }) =>
      id ? api<EPGSource>('PATCH', `/api/admin/epg/sources/${id}`, body) : api<EPGSource>('POST', '/api/admin/epg/sources', body),
    onSuccess: invalidate,
  });
}

export function useDeleteEPGSource() {
  const invalidate = useInvalidate('epg-sources');
  return useMutation({ mutationFn: (id: number) => api('DELETE', `/api/admin/epg/sources/${id}`), onSuccess: invalidate });
}

export function useRefreshEPGSource() {
  const invalidate = useInvalidate('epg-sources', 'epg-programmes');
  return useMutation({
    mutationFn: (id: number) => api<{ channels: number; programmes: number }>('POST', `/api/admin/epg/sources/${id}/refresh`),
    onSettled: invalidate,
  });
}

export const useEPGChannels = (q: string, enabled = true) =>
  useQuery({
    queryKey: ['epg-channels', q],
    queryFn: () => api<EPGChannel[]>('GET', `/api/admin/epg/channels?${new URLSearchParams({ q })}`),
    placeholderData: (prev) => prev,
    enabled,
  });

/** The next listings of a guide channel as the channel shows them: offset (minutes) moves the window, the times stay the source's. */
export const useEPGProgrammes = (channelId: string, offset = 0) =>
  useQuery({
    queryKey: ['epg-programmes', channelId, offset],
    queryFn: () => api<EPGProgramme[]>('GET', `/api/admin/epg/programmes?${new URLSearchParams({ channel_id: channelId, offset: String(offset) })}`),
    enabled: !!channelId,
    refetchInterval: POLL.idle,
  });

export function useEPGAutoMap() {
  const invalidate = useInvalidate('streams', 'epg-sources', 'epg-suggestions');
  return useMutation({
    mutationFn: (apply: boolean) => api<EPGMapResult>('POST', '/api/admin/epg/auto-map', { apply }),
    onSuccess: (r) => { if (r.applied) invalidate(); },
  });
}

/** What the guide matcher is not sure of, a page of it. */
export const useEPGSuggestions = (q: string, page: number, perPage: number) =>
  useQuery({
    queryKey: ['epg-suggestions', q, page, perPage], placeholderData: keepPreviousData,
    queryFn: () => api<{ total: number; rows: EPGSuggestion[] }>('GET', `/api/admin/epg/suggestions?${new URLSearchParams({ q, page: String(page), per_page: String(perPage) })}`),
  });

/** The remembered decisions, a page of them. */
export const useEPGDecisions = (q: string, page: number, perPage: number, enabled = true) =>
  useQuery({
    queryKey: ['epg-decisions', q, page, perPage], placeholderData: keepPreviousData, enabled,
    queryFn: () => api<{ total: number; rows: EPGDecision[] }>('GET', `/api/admin/epg/decisions?${new URLSearchParams({ q, page: String(page), per_page: String(perPage) })}`),
  });

/** Looks for suggestions again; nothing is linked. */
export function useEPGSuggest() {
  const invalidate = useInvalidate('epg-suggestions');
  return useMutation({ mutationFn: () => api<{ unsure: number }>('POST', '/api/admin/epg/suggestions/refresh'), onSuccess: invalidate });
}

export function useEPGDecide() {
  const invalidate = useInvalidate('epg-suggestions', 'epg-decisions', 'streams', 'epg-sources');
  return useMutation({
    mutationFn: (body: { ids: number[]; verdict: 'accept' | 'refuse' | 'choose'; channel_id?: string }) => api<{ decided: number }>('POST', '/api/admin/epg/suggestions/decide', body),
    onSuccess: invalidate,
  });
}

export function useEPGForget() {
  const invalidate = useInvalidate('epg-decisions');
  return useMutation({
    mutationFn: (body: { items?: { name_key: string; channel_id: string }[]; all?: boolean }) => api<{ forgotten: number }>('POST', '/api/admin/epg/decisions/forget', body),
    onSuccess: invalidate,
  });
}

// ---- VOD: nodes, libraries, items --------------------------------------------------





/** The libraries of Movies and Series (not the adult libraries Adult Content made). */
export const useLibraries = () =>
  useQuery({ queryKey: ['vod-libraries'], queryFn: () => api<VODLibrary[]>('GET', '/api/admin/vod/libraries'), refetchInterval: POLL.steady, select: (list) => list.filter((l) => !l.adult) });

/** Every library, Adult Content too: where bouquets are put together. */
export const useAllLibraries = () =>
  useQuery({ queryKey: ['vod-libraries'], queryFn: () => api<VODLibrary[]>('GET', '/api/admin/vod/libraries'), refetchInterval: POLL.steady });


export type LibraryInput = Partial<{ name: string; kind: 'movie' | 'series'; source: 'files' | 'remote'; language: string; prefix: string; enabled: boolean; sort_order: number; bouquet_ids: number[]; convert: 'off' | 'keep' | 'replace'; retry_convert: boolean; scan_every: number; scan_hour: number;
  cat_mode: 'genre' | 'years' | 'genre_years' | 'off'; cat_smart: string[]; cat_years: { from: number; to: number; label: string }[]; cat_prefix: boolean; cat_genres: number; cat_min: number }>;

export function useSaveLibrary() {
  const invalidate = useInvalidate('vod-libraries');
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: LibraryInput }) =>
      id ? api<VODLibrary>('PATCH', `/api/admin/vod/libraries/${id}`, body) : api<VODLibrary>('POST', '/api/admin/vod/libraries', body),
    onSuccess: invalidate,
  });
}

export function useLibraryAction() {
  const invalidate = useInvalidate('vod-libraries', 'vod-roots', 'vod-items');
  return useMutation({
    mutationFn: ({ id, action }: { id: number; action: 'scan' | 'refresh-metadata' | 'delete' }) =>
      action === 'delete' ? api('DELETE', `/api/admin/vod/libraries/${id}`) : api<{ started: number | boolean }>('POST', `/api/admin/vod/libraries/${id}/${action}`),
    onSettled: invalidate,
  });
}



/** The titles of a library by name, one page after the other (to pick from). */
export const useVODItemPages = (library: number, q: string) =>
  useInfiniteQuery({
    queryKey: ['vod-items', 'pages', library, q], enabled: library > 0, initialPageParam: 1, placeholderData: keepPreviousData,
    queryFn: ({ pageParam }) => api<{ items: VODItem[]; total: number; per_page: number }>('GET',
      `/api/admin/vod/items?${new URLSearchParams({ library_id: String(library), q, filter: '', sort: 'title', page: String(pageParam) })}`),
    getNextPageParam: (last, _, page) => (page * last.per_page < last.total ? page + 1 : undefined),
  });

/** `poll` false (no TMDB key): metadata will not arrive, so the item is not re-fetched every 5 s. */
export const useVODItem = (id: number, poll = true) =>
  useQuery({
    queryKey: ['vod-item', id],
    queryFn: () => api<{ item: VODItem; files: VODFile[]; episodes: VODEpisode[]; category_id: number | null; category_ids?: number[]; found?: Record<string, unknown>; seasons?: VODSeason[]; language?: string }>('GET', `/api/admin/vod/items/${id}`),
    refetchInterval: (q) => (poll && q.state.data && !q.state.data.item.metadata_at ? 5000 : false),
  });

export function useRefreshItem() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, tmdb_id }: { id: number; tmdb_id?: number }) => api('POST', `/api/admin/vod/items/${id}/refresh`, { tmdb_id: tmdb_id ?? 0 }),
    onSuccess: (_, v) => { qc.invalidateQueries({ queryKey: ['vod-item', v.id] }); qc.invalidateQueries({ queryKey: ['title-detail', v.id] }); qc.invalidateQueries({ queryKey: ['titles'] }); qc.invalidateQueries({ queryKey: ['vod-items'] }); },
  });
}


export const useTMDBStatus = () => useQuery({ queryKey: ['tmdb'], queryFn: () => api<{ configured: boolean }>('GET', '/api/admin/vod/tmdb') });

export function useSetTMDB() {
  const invalidate = useInvalidate('tmdb');
  return useMutation({ mutationFn: (key: string) => api('PUT', '/api/admin/vod/tmdb', { key }), onSuccess: invalidate });
}

export const useTMDBSearch = (q: string, kind: string, language: string) =>
  useQuery({
    queryKey: ['tmdb-search', q, kind, language],
    queryFn: () => api<TMDBHit[]>('GET', `/api/admin/vod/tmdb/search?${new URLSearchParams({ q, kind, language })}`),
    enabled: q.trim().length > 1,
  });

export const useHealth = (enabled = true) =>
  useQuery({ queryKey: ['health'], queryFn: () => api<Health>('GET', '/api/admin/health'), refetchInterval: POLL.steady, enabled });

export const useRecentVOD = () =>
  useQuery({ queryKey: ['vod-recent'], queryFn: () => api<VODItem[]>('GET', '/api/admin/vod/recent'), refetchInterval: POLL.idle });

// ---- title lookup (requests) ----------------------------------------------------------

export const useLookup = (q: string, kind: string, language: string) =>
  useQuery({
    queryKey: ['lookup', q, kind, language],
    queryFn: () => api<LookupHit[]>('GET', `/api/admin/lookup?${new URLSearchParams({ q, kind, language })}`),
    enabled: q.trim().length > 1,
    placeholderData: (prev) => prev,
  });

/** A kind's numbers (Movies / Series): the same as above their lists and on VOD OS. */
export interface TitleTotals { titles: number; in_library: number; files: number }
export const useTitleTotals = (kind: 'movie' | 'series') =>
  useQuery({ queryKey: ['titles-stats', kind, 0, 0], queryFn: () => api<TitleTotals>('GET', `/api/admin/titles/stats?kind=${kind}&library_id=0&node_id=0`), refetchInterval: 60_000 });

export const useInbox = (enabled = true) =>
  useQuery({ queryKey: ['inbox'], queryFn: () => api<{ requests: number; reports: number; nomatch_movies?: number; nomatch_series?: number; nomatch_files?: number; orders?: number; due?: number }>('GET', '/api/admin/inbox'), refetchInterval: POLL.slow, enabled });

// ---- requests & reports ---------------------------------------------------------------

export const useRequests = (status: string) =>
  useQuery({ queryKey: ['requests', status], queryFn: () => api<MediaRequest[]>('GET', `/api/admin/requests?status=${status}`), refetchInterval: POLL.slow });

export function useRequestAction() {
  const invalidate = useInvalidate('requests', 'inbox', 'lookup');
  return useMutation({
    mutationFn: (a: { action: 'create'; body: { kind: string; tmdb_id: number; language: string; note: string } }
      | { action: 'approve'; id: number } | { action: 'decline'; id: number; reply: string } | { action: 'delete'; id: number }) => {
      switch (a.action) {
        case 'create': return api('POST', '/api/admin/requests', a.body);
        case 'approve': return api('POST', `/api/admin/requests/${a.id}/approve`);
        case 'decline': return api('POST', `/api/admin/requests/${a.id}/decline`, { reply: a.reply });
        case 'delete': return api('DELETE', `/api/admin/requests/${a.id}`);
      }
    },
    onSettled: invalidate,
  });
}

export const useReports = (status: string) =>
  useQuery({ queryKey: ['reports', status], queryFn: () => api<ProblemReport[]>('GET', `/api/admin/reports?status=${status}`), refetchInterval: POLL.slow });

export function useReportAction() {
  const invalidate = useInvalidate('reports', 'inbox');
  return useMutation({
    mutationFn: (a: { action: 'create'; body: { target_kind: string; target_id?: number; target_name: string; reason: string; message: string } }
      | { action: 'update'; id: number; body: { status: string; reply: string; all_same: boolean } }) =>
      a.action === 'create' ? api('POST', '/api/admin/reports', a.body) : api('PATCH', `/api/admin/reports/${a.id}`, a.body),
    onSettled: invalidate,
  });
}

// ---- channel preview & live data ---------------------------------------------------

export const usePreviewURL = () =>
  useMutation({ mutationFn: (id: number) => api<{ url: string; expires_in: number; kind?: 'file' }>('POST', `/api/admin/streams/${id}/preview`) });

export const useStreamLive = (id: number | null, enabled = true) =>
  useQuery({ queryKey: ['stream-live', id], queryFn: () => api<StreamLive>('GET', `/api/admin/streams/${id}/live`), enabled: !!id && enabled, refetchInterval: POLL.fast });

// ---- 24/7 channels -----------------------------------------------------------------------

export const usePlayoutList = () =>
  useQuery({ queryKey: ['playout'], queryFn: () => api<PlayoutChannel[]>('GET', '/api/admin/playout'), refetchInterval: POLL.slow });

export const usePlayout = (id: number | null) =>
  useQuery({ queryKey: ['playout', id], queryFn: () => api<PlayoutDetail>('GET', `/api/admin/playout/${id}`), enabled: !!id, refetchInterval: POLL.slow });

export type PlayoutCreate = { name: string; logo_url: string; category_ids: number[]; bouquet_ids: number[]; items: PlayoutItemInput[]; server_ids?: number[] } & Partial<PlayoutOptions>;

/** The Watch Folders and categories a 24/7 channel can take as a whole. */
export const usePlayoutSources = (enabled: boolean) =>
  useQuery({ queryKey: ['playout', 'sources'], queryFn: () => api<PlayoutSources>('GET', '/api/admin/playout/sources'), enabled });

export function useSavePlayout() {
  const invalidate = useInvalidate('playout', 'streams', 'stats');
  return useMutation({
    mutationFn: (a: { id?: number; create?: PlayoutCreate; update?: { items?: PlayoutItemInput[]; edits?: number; restart: boolean } & Partial<PlayoutOptions> }) =>
      a.id ? api<{ restarted?: boolean; stream_id?: number }>('PUT', `/api/admin/playout/${a.id}`, a.update) : api<{ restarted?: boolean; stream_id?: number }>('POST', '/api/admin/playout', a.create),
    onSettled: invalidate,
  });
}


// ---- IPTV OS store (internal/admin/store.go) ----------------------------------------------

/** HQ's refusals the panel explains in its own words (internal/vendor/modules.go); anything else is "failed". */
const STORE_CODES = ['trial_used', 'trial_used_panel', 'unverified', 'already', 'no_trial', 'not_found', 'other_panel', 'moved_recently', 'taken',
  'not_active', 'trial', 'trial_email', 'paused', 'rate_limited', 'hq_unreachable', 'not_linked', 'bad_panel'];
export const storeError = (t: (k: string) => string, e: unknown) =>
  e instanceof ApiError && STORE_CODES.includes(e.code) ? t(`admin.store_err_${e.code}`) : e instanceof Error ? e.message : String(e);

/** One request to IPTV OS per visit (linked panels only); no refetch on focus: the pages have their own refresh. The owner only. */
export const useStore = (enabled: boolean) =>
  useQuery({ queryKey: ['store'], enabled, queryFn: () => api<StorePageData>('GET', '/api/admin/store'), staleTime: 60_000, refetchOnWindowFocus: false });

/** Starts a module's free trial on this panel; everything that depends on the module is read again. */
export function useStartTrial() {
  const qc = useQueryClient();
  const invalidate = useInvalidate('epg-iptvos', 'epg-sources', 'hq-link');
  return useMutation({
    mutationFn: (m: StoreModule) => api<StorePageData>('POST', `/api/admin/store/modules/${m.id}/trial`),
    onSuccess: (d) => { qc.setQueryData(['store'], d); return invalidate(); },
  });
}

// ---- server setup over SSH ---------------------------------------------------------------






// ---- audit log & retention ----------------------------------------------------------------

export type AuditQuery = { q: string; actor: string; type: string; since: string };

export const useAudit = (f: AuditQuery, before: number) =>
  useQuery({
    queryKey: ['audit', f, before],
    queryFn: () => api<AuditEntry[]>('GET', `/api/admin/audit?${new URLSearchParams({ ...f, limit: '100', ...(before ? { before: String(before) } : {}) })}`),
    placeholderData: (prev) => prev,
  });
export const useAuditSummary = (f: AuditQuery, before: number) =>
  useQuery({
    queryKey: ['audit', 'summary', f, before],
    queryFn: () => api<AuditSummary>('GET', `/api/admin/audit/summary?${new URLSearchParams({ ...f, ...(before ? { before: String(before) } : {}) })}`),
    placeholderData: (prev) => prev,
  });
/** Deletes the audit entries older than days (owner); 0 = every entry. */
export function useAuditPrune() {
  const invalidate = useInvalidate('audit', 'audit-facets', 'log-stats');
  return useMutation({ mutationFn: (days: number) => api<{ deleted: number }>('POST', '/api/admin/audit/prune', { days }), onSettled: invalidate });
}
export const useAuditFacets = () => useQuery({ queryKey: ['audit-facets'], queryFn: () => api<{ actors: string[]; types: string[] }>('GET', '/api/admin/audit/facets') });
export const useLogStats = () => useQuery({ queryKey: ['log-stats'], queryFn: () => api<LogStats>('GET', '/api/admin/logs') });
export function useLogAction() {
  const invalidate = useInvalidate('log-stats', 'audit');
  return useMutation({
    mutationFn: (a: { action: 'prune' } | { action: 'clear'; key: string }) =>
      a.action === 'prune' ? api<Record<string, number>>('POST', '/api/admin/logs/prune') : api('DELETE', `/api/admin/logs/${a.key}`),
    onSettled: invalidate,
  });
}

export interface StbDevice { id: number; mac: string; serial: string; model: string; bound_at: string | null; last_seen_at: string | null; last_ip: string }
export const useLineDevices = (id: number | null) =>
  useQuery({ queryKey: ['line-devices', id], queryFn: () => api<StbDevice[]>('GET', `/api/admin/lines/${id}/devices`), enabled: !!id });
export function useSetLineDevices() {
  const invalidate = useInvalidate('line-devices', 'users');
  return useMutation({ mutationFn: ({ id, macs }: { id: number; macs: string[] }) => api<StbDevice[]>('PUT', `/api/admin/lines/${id}/devices`, { macs }), onSuccess: invalidate });
}
export function useResetDevice() {
  const invalidate = useInvalidate('line-devices');
  return useMutation({ mutationFn: ({ line, device }: { line: number; device: number }) => api('POST', `/api/admin/lines/${line}/devices/${device}/reset`), onSuccess: invalidate });
}
/** MAG line: a new portal URL; every box on the old one is signed out. */
export function useRotatePortalToken() {
  const invalidate = useInvalidate('line-access', 'line-devices');
  return useMutation({ mutationFn: (id: number) => api<{ portal: string; token: string }>('POST', `/api/admin/lines/${id}/portal-token/rotate`), onSuccess: invalidate });
}

/** A message on the screen of a line's set-top box. */
export interface BoxMessage { id: number; text: string; sent_by: string; created_at: string; expires_at: string; delivered_at: string | null; state: 'pending' | 'delivered' | 'expired' }
export const useBoxMessages = (id: number) =>
  useQuery({ queryKey: ['box-messages', id], queryFn: () => api<BoxMessage[]>('GET', `/api/admin/lines/${id}/messages`), refetchInterval: 15_000 });
export function useSendBoxMessage() {
  const invalidate = useInvalidate('box-messages', 'audit');
  return useMutation({ mutationFn: ({ id, ...body }: { id: number; text: string; days: number }) => api<BoxMessage>('POST', `/api/admin/lines/${id}/messages`, body), onSuccess: invalidate });
}
/** A command sent to the set-top box of a line; too_old: the box cannot do it, or its portal page knows no commands. */
export interface BoxCommand {
  id: number; kind: 'reload' | 'restart' | 'channel'; stream_id: number | null; label: string; sent_by: string; created_at: string; not_before: string;
  expires_at: string; taken_at: string | null; taken_by: string; done_at: string | null; old_at: string | null; cancelled_at: string | null;
  state: 'waiting' | 'sent' | 'confirmed' | 'offline' | 'too_old' | 'gone' | 'cancelled';
}
/** online: the box gave a sign of life in the last minutes; mode: how it asked last (the panel's portal, or a protocol client's events). */
export const useBoxCommands = (id: number) =>
  useQuery({ queryKey: ['box-commands', id], queryFn: () => api<{ online: boolean; mode: '' | 'portal' | 'events'; commands: BoxCommand[] }>('GET', `/api/admin/lines/${id}/box-commands`), refetchInterval: 15_000 });
/** Withdraws a command no box has taken yet. */
export function useCancelBoxCommand() {
  const invalidate = useInvalidate('box-commands', 'audit');
  return useMutation({ mutationFn: ({ line, id }: { line: number; id: number }) => api<void>('DELETE', `/api/admin/lines/${line}/box-commands/${id}`), onSettled: invalidate });
}
/** How many of the lines have a set-top box. */
export const boxCount = (ids: number[]) => api<{ boxes: number }>('POST', '/api/admin/lines/box-count', { ids });
export function useSendBoxCommand() {
  const invalidate = useInvalidate('box-commands', 'audit');
  return useMutation({
    mutationFn: ({ id, ...body }: { id: number; kind: BoxCommand['kind']; stream_id?: number }) => api<{ online: boolean; command: BoxCommand }>('POST', `/api/admin/lines/${id}/box-commands`, body),
    onSuccess: invalidate,
  });
}
/** A channel the box of a line can be told to open. */
export interface BoxChannel { id: number; name: string }
export const searchBoxChannels = (line: number) => (q: string) =>
  api<BoxChannel[]>('GET', `/api/admin/lines/${line}/box-channels?q=${encodeURIComponent(q)}`);
export const useLineIPs = (id: number | null) =>
  useQuery({ queryKey: ['line-ips', id], queryFn: () => api<{ ips: LineIP[]; denials: Denial[]; day_ips: number; day_countries: number; max_ips: number; max_countries: number }>('GET', `/api/admin/lines/${id}/ips`), enabled: !!id });

/** Something a line watched ("" as the name: deleted since). */
export interface WatchEntry { kind: 'live' | 'movie' | 'episode'; id: number; name: string; season?: number; episode?: number; started_at: string; last_seen: string; minutes: number }
export const useLineHistory = (id: number) =>
  useQuery({ queryKey: ['line-history', id], queryFn: () => api<{ on: boolean; days: number; entries: WatchEntry[] }>('GET', `/api/admin/lines/${id}/history`) });

// ---- statistics ----------------------------------------------------------------------------

export type StatRange = '24h' | '7d' | '30d' | '90d';
export interface StatPoint { t: string; viewers: number; lines: number; vod: number; tx_kbps: number; cpu: number }
export interface StatTotals { peak_viewers: number; peak_at: string | null; avg_viewers: number; peak_lines: number; data_out_gb: number; peak_tx_kbps: number }
export interface Statistics {
  range: StatRange; bucket_sec: number; since: string;
  servers: { id: string; name: string; points: StatPoint[] }[];
  totals: StatTotals;
  /** 24h: the day before; null while it was not counted whole */
  previous: StatTotals | null;
  top_channels: { id: number; name: string; logo_url: string; viewer_minutes: number; peak: number }[];
  days: { day: string; lines: number; credits: number }[];
}
export const useStatistics = (range: StatRange, enabled = true) =>
  useQuery({ queryKey: ['statistics', range], enabled, queryFn: () => api<Statistics>('GET', `/api/admin/statistics?range=${range}`), refetchInterval: POLL.idle, placeholderData: (prev) => prev });

// ---- personal API keys ---------------------------------------------------------------------

export type ApiScope = 'lines:read' | 'lines:write' | 'packages:read' | 'credits:read' | 'account:read' | 'account:admin' | 'storefront:write' | 'panel:login';
export interface ApiKey { id: number; name: string; prefix: string; read_only: boolean; scopes: ApiScope[]; allowed_ips: string[]; created_at: string; last_used_at: string | null; last_ip: string; /** null = never */ expires_at: string | null }
export const useApiKeys = () => useQuery({ queryKey: ['api-keys'], queryFn: () => api<ApiKey[]>('GET', '/api/auth/api-keys') });
/** The WHMCS module of this release (Account › API keys); available: false when the build has none (docker compose), offered: false before the module's release (nothing shown). */
export interface WhmcsModule { available: boolean; offered?: boolean; file?: string; version?: string; size?: number; sha256?: string }
export const useWhmcsModule = () => useQuery({ queryKey: ['whmcs-module'], queryFn: () => api<WhmcsModule>('GET', '/api/admin/whmcs-module'), staleTime: Infinity });
export function useCreateApiKey() {
  const invalidate = useInvalidate('api-keys');
  return useMutation({ mutationFn: (b: { name: string; scopes: ApiScope[]; allowed_ips: string[]; /** 0 = never */ expires_days: number }) => api<{ key: string; api_key: ApiKey }>('POST', '/api/auth/api-keys', b), onSuccess: invalidate });
}
export function useUpdateApiKey() {
  const invalidate = useInvalidate('api-keys');
  return useMutation({ mutationFn: ({ id, ...b }: { id: number; scopes: ApiScope[]; allowed_ips: string[]; /** left out = keep, 0 = never */ expires_days?: number }) => api<ApiKey>('PATCH', `/api/auth/api-keys/${id}`, b), onSuccess: invalidate });
}
export function useDeleteApiKey() {
  const invalidate = useInvalidate('api-keys');
  return useMutation({ mutationFn: (id: number) => api('DELETE', `/api/auth/api-keys/${id}`), onSuccess: invalidate });
}

// ---- support tickets: lib/tickets.ts ---------------------------------------------------------

/** A live channel for the ticket form's picker (GET /api/admin/tickets/channels). */
export interface TicketChannel { id: number; name: string; logo: string; category: string }
/** Channel search for the panel's ticket form: with a line its channels, else the team all and an account its lines' channels. */
export const searchTicketChannels = (q: string, lineId?: number | null) =>
  api<TicketChannel[]>('GET', `/api/admin/tickets/channels?q=${encodeURIComponent(q)}${lineId ? `&line_id=${lineId}` : ''}`);

// ---- notifications -------------------------------------------------------------------------

export type NotifyKind = 'telegram' | 'email' | 'webhook';
export interface NotifyChannel {
  id: number; name: string; kind: NotifyKind; events: string[]; enabled: boolean; last_error: string; last_sent_at: string | null; created_at: string;
  chat_id?: string; has_token?: boolean; to?: string; url?: string; has_secret?: boolean; config_lost?: boolean;
}
export interface StreamDigest { interval: number; threshold: number }
export const useStreamDigest = () =>
  useQuery({ queryKey: ['notify', 'digest'], queryFn: () => api<{ digest: StreamDigest; intervals: number[] }>('GET', '/api/admin/notify/stream-digest') });
export function useSaveStreamDigest() {
  const invalidate = useInvalidate('notify');
  return useMutation({ mutationFn: (d: StreamDigest) => api('PUT', '/api/admin/notify/stream-digest', d), onSuccess: invalidate });
}
export const useNotifyChannels = (enabled = true) =>
  useQuery({ queryKey: ['notify'], queryFn: () => api<{ channels: NotifyChannel[]; types: string[]; email_ready: boolean }>('GET', '/api/admin/notify/channels'), enabled });
export function useSaveNotify() {
  const invalidate = useInvalidate('notify');
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: Record<string, unknown> }) =>
      api<NotifyChannel>(id ? 'PATCH' : 'POST', id ? `/api/admin/notify/channels/${id}` : '/api/admin/notify/channels', body),
    onSuccess: invalidate,
  });
}
export function useDeleteNotify() {
  const invalidate = useInvalidate('notify');
  return useMutation({ mutationFn: (id: number) => api('DELETE', `/api/admin/notify/channels/${id}`), onSuccess: invalidate });
}
export const useSendExpiryMails = () =>
  useMutation({ mutationFn: () => api<{ sent: number }>('POST', '/api/admin/notify/expiry-mails') });

export function useTestNotify() {
  const invalidate = useInvalidate('notify');
  return useMutation({ mutationFn: (id: number) => api<{ ok: boolean; error?: string }>('POST', `/api/admin/notify/channels/${id}/test`), onSettled: invalidate });
}

// ---- mass editing ----------------------------------------------------------------------------

/** restarting: running channels moving to their new servers in the background (server change). */
export type BulkResult = {
  ok: number; failed: { id: number; status: number; message: string }[]; disconnected?: number; restarting?: number;
  /** lines without an end date an extension left as they are */
  never_expires?: number;
  /** lines without a set-top box, which a message or a command passed over */
  no_box?: number;
  /** channels that had the advanced options already */
  unchanged?: number;
  /** changes that broke off without an answer: made or not */
  unclear_ids?: number[];
  /** channels started in the background: GET /api/admin/start-passes/{id} */
  starting?: { id: string; total: number; until: string };
};
/** How a bulk start is going. */
export type StartPassState = { id: string; total: number; done: number; ok: number; failed: StartAttempt[]; until: string };
export function useBulk(kind: 'lines' | 'streams') {
  const invalidate = useInvalidate(kind === 'lines' ? 'users' : 'streams', 'stats', 'me', 'audit');
  return useMutation({
    mutationFn: (body: { ids: number[]; action: string } & Record<string, unknown>) => api<BulkResult>('POST', `/api/admin/${kind}/bulk`, body),
    onSettled: invalidate,
  });
}

/** A mass edit running in the background (POST /api/admin/{kind}/bulk/jobs, any number of ids). */
export type BulkJob = {
  id: string; kind: 'lines' | 'streams'; action: string; key?: string; state: 'running' | 'done';
  total: number; done: number; ok: number; failed_count: number; failed: BulkResult['failed'];
  disconnected?: number; restarting?: number; never_expires?: number; no_box?: number; unchanged?: number; starting?: BulkResult['starting'];
  /** a mass action of box commands that was withdrawn: how many no box had taken */
  withdrawn?: number;
  /** once done: every record it did not change – failed, or not reached when it stopped */
  failed_ids?: number[];
  /** once done: changes that broke off without an answer, made or not – not in failed_ids */
  unclear_ids?: number[];
  /** the answer that stopped the job (an unknown action, a missing value, no permission) */
  status?: number; error?: { code: string; message: string };
  started: string; finished?: string;
};
/** Selections above this run as a background job with a progress window (the server takes up to 5000 at once). */
export const BULK_SYNC_MAX = 1000;
export const startBulkJob = (kind: 'lines' | 'streams', body: { ids: number[]; action: string } & Record<string, unknown>) =>
  api<{ id: string; total: number }>('POST', `/api/admin/${kind}/bulk/jobs`, body);
export const bulkJobStatus = (kind: 'lines' | 'streams', id: string) => api<BulkJob>('GET', `/api/admin/${kind}/bulk/jobs/${id}`);
/** Stops a mass action of box commands and withdraws what no box has taken yet. */
export const withdrawBulkJob = (id: string) => api<BulkJob>('POST', `/api/admin/lines/bulk/jobs/${id}/withdraw`);
/** The caller's jobs of a kind, newest first, read when a page opens: it finds a job still running. */
export const useBulkJobs = (kind: 'lines' | 'streams', enabled = true) =>
  useQuery({ queryKey: ['bulk-jobs', kind], queryFn: () => api<BulkJob[]>('GET', `/api/admin/${kind}/bulk/jobs`), enabled, staleTime: 0, refetchOnWindowFocus: false });
/** What a finished bulk job changed: the lists that show it. */
export function useInvalidateBulk(kind: 'lines' | 'streams') {
  return useInvalidate(kind === 'lines' ? 'users' : 'streams', 'stats', 'me', 'audit', 'bulk-jobs');
}

// ---- unlimited plans ----------------------------------------------------------------------

export const usePlans = () => useQuery({ queryKey: ['plans'], queryFn: () => api<UnlimitedPlan[]>('GET', '/api/admin/plans') });
export function useSavePlan() {
  const invalidate = useInvalidate('plans');
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: Partial<UnlimitedPlan> }) =>
      id ? api<UnlimitedPlan>('PUT', `/api/admin/plans/${id}`, body) : api<UnlimitedPlan>('POST', '/api/admin/plans', body),
    onSuccess: invalidate,
  });
}
export function useDeletePlan() {
  const invalidate = useInvalidate('plans');
  return useMutation({ mutationFn: (id: number) => api('DELETE', `/api/admin/plans/${id}`), onSuccess: invalidate });
}
export const useAccountPlans = () => useQuery({ queryKey: ['account-plans'], queryFn: () => api<AccountPlan[]>('GET', '/api/admin/account-plans') });
export const useAccountPlan = (id: number) =>
  useQuery({ queryKey: ['account-plan', id], queryFn: () => api<{ plan: AccountPlan | null }>('GET', `/api/admin/accounts/${id}/plan`) });
/** The signed-in reseller account's plan (null = credits per line). */
export const useMyPlan = (enabled = true) =>
  useQuery({ queryKey: ['my-plan'], queryFn: () => api<{ plan: AccountPlan | null; can_subscribe: boolean; grace_days: number }>('GET', '/api/admin/my-plan'), enabled });
export function usePlanAction() {
  const invalidate = useInvalidate('my-plan', 'account-plan', 'account-plans', 'plans', 'me', 'accounts', 'account-health', 'credit-log');
  return useMutation({
    mutationFn: ({ method, path, body }: { method: 'POST' | 'DELETE'; path: string; body?: unknown }) => api<{ plan: AccountPlan | null } | undefined>(method, path, body),
    onSuccess: invalidate,
  });
}

// ---- hooks that lived in page files, used from several pages ----



/** Health records plus failures per channel in the last `hours` (0 = the setting);
 * `interval` polls faster than the usual minute (the channel list while a channel starts). */
export const useStreamHealth = (hours = 0, interval = 60_000) => useQuery({
  queryKey: ['stream-health', hours],
  queryFn: () => api<{ records: StreamHealthInfo[]; recent: Record<string, number>; quality?: StreamQuality[]; starts?: StartAttempt[]; hours: number; threshold: number }>('GET', `/api/admin/streams/health${hours ? `?hours=${hours}` : ''}`)
    .then((r): HealthData => {
      const starts = new Map<number, StartAttempt[]>();
      for (const a of r.starts ?? []) starts.set(a.stream_id, [...(starts.get(a.stream_id) ?? []), a]);
      return {
        records: new Map(r.records.map((h) => [h.stream_id, h])),
        recent: new Map(Object.entries(r.recent).map(([k, v]) => [Number(k), v])),
        quality: new Map((r.quality ?? []).map((q) => [q.stream_id, q])),
        starts, hours: r.hours, threshold: r.threshold,
      };
    }),
  refetchInterval: interval,
});


export const useProviderAccounts = () =>
  useQuery({ queryKey: ['provider-accounts'], queryFn: () => api<Record<string, ProviderAccountInfo>>('GET', '/api/admin/providers/accounts'), refetchInterval: 60_000 });

export const useShopCategories = () => useQuery({ queryKey: ['shop-categories'], queryFn: () => api<ShopCategory[]>('GET', '/api/admin/shop/categories') });

