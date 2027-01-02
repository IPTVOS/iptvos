import { useQuery } from '@tanstack/react-query';
import type { FunnelStep } from '../../components/analytics/Funnel';
import { ACTIVITY_EVENT, api, ApiError } from '../../lib/api';

// Everything the storefront screens ask the server, in one place: the types
// mirror the Go structs (store/storefronts.go, store/storefront_content.go,
// storefront/sections.go, storefront/themes.go) and every request of the
// screens is a function of `sfApi`.

/** A text per language ({en: "…", de: "…"}). */
export type L = Record<string, string>;

export interface SFReason { code: string; page?: string; section?: string; other?: string; detail?: string; block: boolean }
export interface SFDistinct { score: number; passed: boolean; reasons: SFReason[]; checked_at?: string | null }

export interface SFLegal { terms_url?: string; privacy_url?: string; imprint_url?: string; refund?: L }
export interface SFSupport { email?: string; telegram?: string; whatsapp?: string; hours?: L; text?: string }
export interface SFSEO { title?: L; description?: L }
/** Who the shop is for, and the voice its texts are written in (tone: '' = friendly). */
export interface SFAudience { country?: string; focus?: string; tone?: string }
export type OrderViaMode = '' | 'extra' | 'only' | 'external';
/** Selling through another shop (e.g. WHMCS): its cart instead of the checkout (store.SFExternal). */
/** Selling through another shop: it bills every line of the storefront (no mixed mode). */
export interface SFExternal { url?: string; packages?: Record<string, string>; renew_url?: string; panel_trials?: boolean; panel_login?: 'readonly' | 'off' }
export interface SFOptions {
  hide_stats: boolean; hide_logos: boolean; hide_how: boolean; hide_devices: boolean; hide_payment: boolean; hide_faq: boolean; hide_upsell: boolean; hide_coupon: boolean;
  no_mag: boolean; no_app: boolean;
  announcement: { enabled: boolean; text: L; link: string; tone: string; until: string | null };
  legal: { terms_url: string; privacy_url: string; refund: L };
  success_note: L;
  recovery: { enabled: boolean; hours: number; coupon: string };
  order_via: { mode?: OrderViaMode; whatsapp?: boolean; telegram?: boolean; external?: SFExternal };
  reviews?: boolean;
  trial_popup?: { on?: boolean; delay?: number; title?: L; text?: L };
  /** the free trial's rules: one per IP address within ip_days (0 = 30) */
  trial?: { ip_days?: number };
}
export interface ShopFAQ { q: string; a: string }
export interface ShopText { headline?: string; subline?: string; trust?: string; faq?: ShopFAQ[] }

/** package id -> months ("0" = a line package's own term that is not whole months) -> own price by currency (none = automatic) */
export type SFPeriods = Record<string, Record<string, Record<string, number>>>;
/** The periods each package is sold for here (a package without an entry: its default periods). */
export interface SFOfferPeriods {
  line?: SFPeriods; restream?: SFPeriods;
  /** add-on id -> the storefront's own price for a month by currency (none: the panel's) */
  line_addons?: Record<string, Record<string, number>>;
}

export type SFStatus = 'draft' | 'published' | 'disabled';
export interface Storefront {
  id: number; slug: string; name: string; owner_id: number | null; status: SFStatus; is_default: boolean; is_template: boolean;
  landing: 'spa' | 'ssr'; theme_id: string; tokens: Record<string, string>;
  logo: string; logo_dark: string; favicon: string; og_image: string;
  default_lang: string; langs: string[]; currency: string;
  package_ids: number[]; restream_package_ids: number[]; category_ids: number[]; trial_package_ids: number[];
  price_adjust_pct: number; periods: SFOfferPeriods; pay_methods: string[];
  legal: SFLegal; support: SFSupport; seo: SFSEO; options: SFOptions; translations: Record<string, ShopText>; audience: SFAudience;
  distinct: SFDistinct; copied_from: number | null; disabled_at: string | null; disabled_by: number | null;
  created_at: string; updated_at: string; published_at: string | null;
  owner_name: string; hosts: string[]; primary_host: string;
}
/** The fields `PUT /storefronts/{id}` takes. */
export type StorefrontPatch = Partial<Pick<Storefront, 'name' | 'theme_id' | 'tokens' | 'logo' | 'logo_dark' | 'favicon' | 'og_image' | 'default_lang' | 'langs' | 'currency'
  | 'package_ids' | 'restream_package_ids' | 'category_ids' | 'trial_package_ids' | 'price_adjust_pct' | 'periods' | 'pay_methods' | 'legal' | 'support' | 'seo' | 'options'
  | 'translations' | 'audience' | 'landing' | 'is_template'>>;
export type PatchKey = keyof StorefrontPatch;

export interface Money { cents: number; currency: string }
/** sub: a storefront of an account below the reseller (close, delete and reset only). */
export interface StorefrontRow extends Storefront { visitors_30d: number; orders_30d: number; revenue_30d: Money[] | null; sub?: boolean }

export interface SFSection { type: string; id: string; hidden?: boolean; sample?: boolean; copied?: boolean; data?: Record<string, unknown> }
export interface StorefrontPage {
  id: number; storefront_id: number; path: string; kind: string; title: L; description: L; sections: SFSection[]; enabled: boolean; sort_order: number; updated_at?: string;
}

export interface SFSettings { external_for_resellers: boolean; can_edit: boolean }

export interface Theme { id: string; name: string; tokens: Record<string, string>; thumb?: string }
export interface Template { id: number; name: string; theme_id: string }
export interface ListData {
  storefronts: StorefrontRow[]; can_create: boolean; reseller: boolean; themes: Theme[]; currencies: string[]; base_currency: string; langs: string[];
  templates: Template[] | null;
}

export interface SFDomain { id: number; host: string; primary: boolean; status: string; tls?: boolean | string | null; enabled?: boolean; detail?: string; cert_expires?: string | null }
export interface FreeDomain { id: number; host: string; status?: string }
export interface DomainsData { domains: SFDomain[]; available: FreeDomain[] }

export type HealthLevel = 'ok' | 'warn' | 'error';
/** A one-click fix of a finding (POST /storefronts/{id}/fix). */
export type FixAction = 'relink' | 'drop_asset' | 'hero_gradient' | 'hero_art' | 'add_page' | 'shorten' | 'hide_section' | 'fill' | 'fill_lang' | 'keep_text';
/**
 * One check of the health list, or one finding of a content check: the page it is about
 * (`''` = home; none = the whole storefront), the section, field and languages (comma-separated),
 * the fixes it offers and the one "fix all safe items" applies.
 */
export interface HealthItem {
  code: string; level: HealthLevel; detail?: string;
  page?: string; section?: string; field?: string; lang?: string; fixes?: FixAction[]; safe?: FixAction;
}
export interface Health { ok: boolean; items: HealthItem[] }

export interface Detail { storefront: Storefront; pages: StorefrontPage[]; domains: SFDomain[] | null; health: Health | null; section_types: string[]; icons: string[] }

export interface StorefrontAsset { id: number; storefront_id: number; path: string; kind: string; width: number; height: number; bytes: number; created_at: string }
export type AssetKind = 'logo' | 'hero' | 'section' | 'og' | 'favicon' | 'post';
/** A demo picture of the panel (1600×900), with the themes it is one of the pictures of. */
/** What a demo picture is drawn for: a hero, or a picture of a section (a selling point, devices, an app screen). */
export type DemoPurpose = 'hero' | 'features' | 'devices' | 'app';
export interface DemoImage { name: string; dark: boolean; purpose: DemoPurpose; url: string; themes: string[] }

export type PostKind = 'blog' | 'news' | 'offer' | 'help';
export interface StorefrontPost {
  id: number; storefront_id: number; kind: PostKind; slug: string; lang: string; title: string; summary: string; body: string; cover: string;
  status: 'draft' | 'published'; published_at: string | null; created_at: string; updated_at: string;
  /** a demo post of a new storefront: shown in the preview only until it is rewritten */
  sample?: boolean;
}
export type PostInput = Pick<StorefrontPost, 'kind' | 'slug' | 'lang' | 'title' | 'summary' | 'body' | 'cover' | 'status' | 'published_at'>;

export interface StorefrontReview {
  id: number; storefront_id: number; customer_id: number | null; order_id: number | null; stars: number | null; name: string; body: string; lang: string;
  status: 'invited' | 'pending' | 'published' | 'hidden'; reply: string; invited_at: string; written_at: string | null; email?: string;
  /** a demo review of a new storefront: shown in the preview only, never on the live site */
  sample?: boolean;
}

export interface Sales { storefront_id: number; orders: number; cents: number; currency: string; customers: number }
export interface ABResult { test: string; variant: string; views: number; clicks: number; orders: number }
/** The way to a sale, the sales and the hero tests of a period (the same query as the traffic report's). */
export interface StatsData { from: string; to: string; funnel: FunnelStep[]; sales: Sales[] | null; ab: ABResult[] | null }

/** A period a package can be sold for in the storefront. */
export interface OfferPeriod {
  months: number; picked: boolean; auto_cents: number; own_cents: number;
  /** a reseller's storefront: the floor for the period and what a line for it costs in credits */
  min_cents: number; credits?: number;
}
export interface OfferPackage {
  id: number; name: string; duration_days: number; max_connections: number; credits: number; in_shop: boolean;
  operator_cents: number; min_cents: number; price_cents: number; sold: boolean;
  /** the package's own term in months (0 = not whole months); every period it can be sold for; custom = picked here */
  own_months: number; periods: OfferPeriod[] | null; custom: boolean;
}
export interface OfferRestream {
  id: number; name: string; kind: 'live' | 'vod'; max_connections: number; in_shop: boolean; operator_cents: number; price_cents: number; sold: boolean;
  trial_days: number; discounts: Record<string, number> | null; periods: OfferPeriod[] | null; custom: boolean;
}
/** An add-on of lines as the storefront prices it, a month: the panel's price, a reseller's cost and floor, the own price, the price without one, what a customer pays here (0 = not sold). */
export interface OfferAddon { id: number; name: string; credits: number; operator_cents: number; min_cents: number; own_cents: number; auto_cents: number; price_cents: number }
export interface OfferData {
  line_addons?: OfferAddon[] | null;
  currency: string; packages: OfferPackage[] | null; restream: OfferRestream[] | null; categories: { id: number; name: string }[] | null; trials: { id: number; name: string }[] | null;
  open_orders?: number; // unpaid orders of the panel's checkout
}

export interface Problem { code: string; detail?: string }
export interface CreateInput {
  name: string; theme_id: string; currency: string; default_lang: string; langs: string[]; primary?: string; audience?: SFAudience; template_id?: number;
}
export interface RenderInput { path: string; lang: string; page: StorefrontPage; tokens?: Record<string, string>; theme_id?: string }

/** An error of the storefront API with the whole answer (`problems`, `need`, `storefronts`, `distinct`). */
export class SfError extends ApiError {
  body: { problems?: Problem[]; distinct?: SFDistinct; need?: number; storefronts?: { id: number; name: string; status: string }[] };
  constructor(status: number, code: string, message: string, body: SfError['body']) {
    super(status, code, message);
    this.body = body;
  }
}

const withLang = (path: string) => `${path}${path.includes('?') ? '&' : '?'}lang=${encodeURIComponent(document.documentElement.lang || 'en')}`;

/** Reads a failed answer: the error is a plain code (`{error: "not_ready"}`) or the panel's `{error: {code, message}}`. */
async function fail(res: Response): Promise<never> {
  const data = await res.json().catch(() => null);
  const e = data?.error;
  const code = typeof e === 'string' ? e : e?.code ?? 'error';
  const message = (typeof e === 'object' && e?.message) || (typeof e === 'string' ? e : '') || res.statusText || `HTTP ${res.status}`;
  throw new SfError(res.status, code, message, data ?? {});
}

/** Like lib/api, but a failed answer keeps its body (the publish problems). */
async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(withLang(path), {
    method, credentials: 'same-origin',
    headers: { 'X-Requested-With': 'iptvos', ...(body !== undefined ? { 'Content-Type': 'application/json' } : {}) },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  if (!res.ok) return fail(res);
  if (method !== 'GET') window.dispatchEvent(new Event(ACTIVITY_EVENT));
  if (res.status === 204) return undefined as T;
  return (await res.json().catch(() => undefined)) as T;
}

const B = '/api/admin/storefronts';
/** The home page has an empty path; in a URL it is `_home`. */
const pagePath = (path: string) => (path === '' ? '_home' : encodeURIComponent(path));
const domainsOf = (r: DomainsData | SFDomain[] | null | undefined): DomainsData =>
  Array.isArray(r) ? { domains: r, available: [] } : { domains: r?.domains ?? [], available: r?.available ?? [] };

export const sfApi = {
  list: () => api<ListData>('GET', B),
  create: (v: CreateInput) => call<Storefront>('POST', B, v),
  /** A made-up name no storefront of the panel has and a main colour away from its other storefronts of the theme, for the wizard. */
  suggest: (themeID: string) => api<{ name: string; primary: string; primary_fg: string }>('GET', `${B}/suggest?theme_id=${encodeURIComponent(themeID)}`),
  get: (id: number) => api<Detail>('GET', `${B}/${id}`),
  save: (id: number, patch: StorefrontPatch) => call<{ storefront: Storefront; distinct: SFDistinct }>('PUT', `${B}/${id}`, patch),
  /** Deleted at once, open or closed (name: the name typed to confirm, for the audit log). */
  remove: (id: number, name?: string) => api<void>('DELETE', `${B}/${id}`, name ? { name } : undefined),
  publish: (id: number) => call<{ storefront: Storefront }>('POST', `${B}/${id}/publish`),
  unpublish: (id: number) => call<{ storefront: Storefront }>('POST', `${B}/${id}/unpublish`),
  close: (id: number) => call<{ storefront: Storefront }>('POST', `${B}/${id}/close`),
  restore: (id: number) => call<{ storefront: Storefront }>('POST', `${B}/${id}/restore`),
  duplicate: (id: number, name: string) => call<Storefront>('POST', `${B}/${id}/duplicate`, { name }),
  /** Written again from the theme as if it were new (name: the storefront's name typed to confirm). */
  reset: (id: number, themeID: string, name: string) => call<Detail>('POST', `${B}/${id}/reset`, { theme_id: themeID, name }),
  /** Demo content from the theme: the missing pages and what still is sample text (replace: every standard page made again). */
  fill: (id: number, replace: boolean) => call<Detail>('POST', `${B}/${id}/fill`, { replace }),
  /** A finding of the distinctness check rewritten from the copy bank; the storefront is checked again. */
  rewrite: (id: number, r: SFReason) => call<Detail>('POST', `${B}/${id}/rewrite`, r),
  /** A fix of a health finding (or every safe one); the storefront is checked again. */
  fix: (id: number, v: { code: string; page?: string; section?: string; field?: string; lang?: string; action: FixAction } | { all: true }) =>
    call<Detail & { applied: number }>('POST', `${B}/${id}/fix`, v),
  /** A section of the type written for the storefront (its id is the page's to give). */
  sampleSection: async (id: number, type: string) => (await api<{ section: SFSection }>('GET', `${B}/${id}/sections/sample?type=${encodeURIComponent(type)}`)).section,
  /** The section with other words from the copy bank; its images, links and settings stay. */
  shuffleSection: async (id: number, section: SFSection) => (await api<{ section: SFSection }>('POST', `${B}/${id}/sections/shuffle`, { section })).section,
  /** A new page of the kind with its sections, written for the storefront (the path is the editor's to give). */
  samplePage: async (id: number, kind: string) => (await api<{ page: StorefrontPage }>('GET', `${B}/${id}/pages/sample?kind=${encodeURIComponent(kind)}`)).page,

  savePage: (id: number, page: StorefrontPage) => call<{ page: StorefrontPage; distinct: SFDistinct }>('PUT', `${B}/${id}/pages/${pagePath(page.path)}`, page),
  deletePage: (id: number, path: string) => api<void>('DELETE', `${B}/${id}/pages/${pagePath(path)}`),
  orderPages: (id: number, paths: string[]) => api<void>('POST', `${B}/${id}/pages/order`, { paths }),

  assets: (id: number) => api<StorefrontAsset[]>('GET', `${B}/${id}/assets`),
  upload: async (id: number, file: File, kind: AssetKind): Promise<StorefrontAsset> => {
    const body = new FormData();
    body.append('file', file);
    body.append('kind', kind);
    const res = await fetch(withLang(`${B}/${id}/assets`), { method: 'POST', credentials: 'same-origin', headers: { 'X-Requested-With': 'iptvos' }, body });
    if (!res.ok) return fail(res);
    window.dispatchEvent(new Event(ACTIVITY_EVENT));
    return res.json();
  },
  deleteAsset: (id: number, assetID: number) => api<void>('DELETE', `${B}/${id}/assets/${assetID}`),
  /** The panel's demo pictures, for the image library. */
  demoImages: () => api<DemoImage[]>('GET', '/api/admin/storefront-demo-images'),
  /** A demo picture taken into the storefront's images (as an upload of the kind). */
  addDemoImage: (id: number, name: string, kind: AssetKind) => call<StorefrontAsset>('POST', `${B}/${id}/assets/demo`, { name, kind }),

  preview: (id: number) => api<{ token: string; url: string }>('POST', `${B}/${id}/preview`),
  /** The page as HTML with the unsaved edits, for the preview pane. */
  render: async (slug: string, token: string, v: RenderInput, signal?: AbortSignal): Promise<string> => {
    const res = await fetch(`/_sf/${encodeURIComponent(slug)}/render?preview=${encodeURIComponent(token)}`, {
      method: 'POST', credentials: 'same-origin', signal,
      headers: { 'X-Requested-With': 'iptvos', 'Content-Type': 'application/json' }, body: JSON.stringify(v),
    });
    if (!res.ok) return fail(res);
    // an answer without a page comes back empty: the pane shows it as an error
    if ((res.headers.get('Content-Type') ?? '').includes('json')) { const html = (await res.json())?.html; return typeof html === 'string' ? html : ''; }
    return res.text();
  },

  distinct: (id: number) => api<SFDistinct>('GET', `${B}/${id}/distinct`),
  health: (id: number) => api<Health>('GET', `${B}/${id}/health`),
  stats: (id: number, query: string) => api<StatsData>('GET', `${B}/${id}/stats?${query}`),
  /** the storefront's traffic report (components/analytics/Dashboard): its lists at /list, its exports at /export */
  analytics: (id: number) => `${B}/${id}/analytics`,
  offer: (id: number) => api<OfferData>('GET', `${B}/${id}/offer`),

  domains: async (id: number) => domainsOf(await api<DomainsData | SFDomain[]>('GET', `${B}/${id}/domains`)),
  bindDomain: (id: number, v: { host: string; primary?: boolean } | { domain_id: number; primary?: boolean }) => api<unknown>('POST', `${B}/${id}/domains`, v),
  primaryDomain: (id: number, domainID: number) => api<unknown>('PUT', `${B}/${id}/domains/${domainID}`, { primary: true }),
  unbindDomain: (id: number, domainID: number) => api<unknown>('DELETE', `${B}/${id}/domains/${domainID}`),

  posts: (id: number) => api<StorefrontPost[]>('GET', `${B}/${id}/posts`),
  post: (id: number, postID: number) => api<StorefrontPost>('GET', `${B}/${id}/posts/${postID}`),
  createPost: (id: number, v: PostInput) => api<StorefrontPost>('POST', `${B}/${id}/posts`, v),
  /** one more demo post of the post bank, in each language of the storefront */
  samplePost: (id: number) => api<StorefrontPost[]>('POST', `${B}/${id}/posts/sample`),
  savePost: (id: number, postID: number, v: PostInput) => api<StorefrontPost>('PUT', `${B}/${id}/posts/${postID}`, v),
  deletePost: (id: number, postID: number) => api<void>('DELETE', `${B}/${id}/posts/${postID}`),

  reviews: (id: number) => api<StorefrontReview[]>('GET', `${B}/${id}/reviews`),
  moderateReview: (id: number, reviewID: number, v: { status: 'published' | 'hidden'; reply?: string }) => api<unknown>('PUT', `${B}/${id}/reviews/${reviewID}`, v),
  deleteReview: (id: number, reviewID: number) => api<void>('DELETE', `${B}/${id}/reviews/${reviewID}`),

  /** The operator's storefront settings (can_edit: the operator's team). */
  settings: () => api<SFSettings>('GET', '/api/admin/storefront-settings'),
  saveSettings: (v: { external_for_resellers: boolean }) => call<SFSettings>('PUT', '/api/admin/storefront-settings', v),
};

/** The list of storefronts with what the screens need besides (themes, currencies, languages, templates). */
export const useStorefronts = () => useQuery({ queryKey: ['storefronts'], queryFn: sfApi.list });
