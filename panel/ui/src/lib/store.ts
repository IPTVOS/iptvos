// The IPTV OS store page's rules without React (scripts/store.test.mjs): what a module's state is on
// this panel, which notice the page shows when IPTV OS cannot be reached, and where "Buy" leads.
// The data comes from GET /api/admin/store (internal/admin/store.go): the link and its signed
// entitlement (what runs here; the panel's own state) and, for a linked panel, IPTV OS's catalogue.

/** until: as long as the last document lets it run; ends: its own end (panels before 2.0.4 do not say it). */
export interface EntitledModule { sub?: number; key: string; until: string; ends?: string; trial: boolean; quota: Record<string, number> }
export interface EntitlementStatus {
  key_missing?: boolean; issued_at?: string; warn_at?: string; expires_at?: string;
  warning: boolean; expired: boolean; fetched_at?: string; last_error?: string; modules: EntitledModule[];
}
export interface StoreText { name: string; tagline?: string; description?: string; features?: string[] }
export interface StoreModule {
  id: number; key: string; texts: Record<string, StoreText>; prices: Record<string, number>; currency: string;
  badge?: string; quota: Record<string, number>; trial_days: number; trial_open: boolean;
}
export interface StoreSub {
  id: number; service_id: number; name: string; module: string; quota: Record<string, number>; here: boolean;
  state: string; paid_until: string | null; trial: boolean; auto_renew: boolean; open_order: boolean;
}
export interface Catalogue { modules: StoreModule[]; subscriptions: StoreSub[]; store_url: string; fetched_at: string }
export interface StoreLink {
  configured: boolean; hq: string; panel_id?: string; linked: boolean; account?: string; last_error?: string;
  pending?: { user_code: string; expires_at: string }; entitlement: EntitlementStatus;
}
export interface StorePageData { link: StoreLink; catalogue: Catalogue | null; stale: boolean; error?: string }

const ms = (iso?: string | null) => (iso ? new Date(iso).getTime() : NaN);

/** A subscription that runs now: active and its paid time (or trial) not over. */
export const liveSub = (x: StoreSub, now = Date.now()) => x.state === 'active' && (!x.paid_until || ms(x.paid_until) > now);

/** The days a trial still runs, a started one counted whole (0 = over). */
export const daysLeft = (until: string, now = Date.now()) => Math.max(0, Math.ceil((ms(until) - now) / 86_400_000));

/** A module's state on this panel, in the words the page uses. */
export type ModuleState = ActionState | { kind: 'paused' };
type ActionState =
  | { kind: 'active'; until: string; renews: boolean } // bought and running (the entitlement says so)
  | { kind: 'trial'; until: string; ordered: boolean } // its free trial runs (ordered: bought during the trial, the payment is not in yet)
  | { kind: 'other_plan'; name: string } // another product of the same module runs here (Apps 1 / 5 / 30): change it in the account
  | { kind: 'switching_on' } // bought or started on IPTV OS, not in the panel's document yet: Refresh
  | { kind: 'no_key' } // bought or started, but this panel version cannot check IPTV OS's document: Refresh does not help
  | { kind: 'waiting_payment' } // ordered for this panel, the payment is not in yet
  | { kind: 'unplaced'; sub: StoreSub } // bought, runs on no panel: it can be moved here
  | { kind: 'available'; ended: boolean; trial: boolean }; // can be bought (ended: it ran here before; trial: its free trial is open)

/**
 * What the catalogue product `m` is on this panel. The entitlement says which module (key) runs; several products can
 * share a key (Apps for 1, 5 or 30 apps), so the subscriptions tell which product it is (their service_id).
 */
export function moduleState(m: StoreModule, d: StorePageData, now = Date.now()): ModuleState {
  const state = actionState(m, d, now);
  const ent = d.link.entitlement.modules.find((x) => x.key === m.key);
  const paused = pausedSubscription(d, m.key, ent, now, m.id);
  if (!paused) return state;
  if (paused.service_id === m.id) return { kind: 'paused' };
  // The cached document belongs to the paused tier, not to every offer sharing its key.
  return ent ? actionState(m, d, now, false) : state;
}

// Only a current catalogue can override the display. Never infer identity from quota or row order.
function pausedSubscription(d: StorePageData, key: string, ent: EntitledModule | undefined, now: number, serviceID?: number) {
  if (!d.link.linked || !d.catalogue || d.stale || d.error || ent?.trial) return;
  const here = d.catalogue.subscriptions.filter((x) => x.here && x.module === key);
  if (here.some((x) => liveSub(x, now))) return;
  return here.find((x) => !x.trial && x.state === 'suspended' && x.id > 0 && (ent ? x.id === ent.sub : x.service_id === serviceID));
}

/** Keep every action tied to the original document and order rules, independent of the badge. */
export function actionState(m: StoreModule, d: StorePageData, now = Date.now(), includeDocument = true): ActionState {
  const subs = d.catalogue?.subscriptions.filter((x) => x.module === m.key) ?? [];
  const mine = subs.filter((x) => x.service_id === m.id);
  const here = mine.filter((x) => x.here);
  const other = subs.find((x) => x.here && x.service_id !== m.id && (liveSub(x, now) || (x.state === 'pending' && x.open_order)));
  const ent = includeDocument && d.link.entitlement.modules.find((x) => x.key === m.key);
  const liveHere = here.filter((x) => liveSub(x, now));
  if (other && !liveHere.length) return { kind: 'other_plan', name: other.name };
  if (ent) {
    const ordered = here.some((x) => x.open_order);
    if (ent.trial) return { kind: 'trial', until: ent.ends ?? ent.until, ordered };
    // the subscription's own end (the document's is the grace period, shown by the notice)
    const paid = liveHere.find((x) => !x.trial);
    return { kind: 'active', until: paid?.paid_until ?? ent.until, renews: !!paid?.auto_renew };
  }
  if (liveHere.length) return d.link.entitlement.key_missing ? { kind: 'no_key' } : { kind: 'switching_on' };
  if (here.some((x) => x.state === 'pending' && x.open_order)) return { kind: 'waiting_payment' };
  const away = mine.find((x) => !x.here && liveSub(x, now) && !x.trial);
  if (away) return { kind: 'unplaced', sub: away };
  const ended = here.some((x) => !x.trial && (x.state === 'expired' || (x.state === 'active' && !liveSub(x, now))));
  return { kind: 'available', ended, trial: m.trial_open && m.trial_days > 0 };
}

/** The state's word (i18n key) and its StatusDot tone (docs/design.md: ok, warn, off, info). */
export function stateBadge(s: ModuleState): { key: string; tone: 'ok' | 'info' | 'warn' | 'off' } {
  switch (s.kind) {
    case 'paused': return { key: 'admin.store_state_paused', tone: 'off' };
    case 'active': return { key: 'admin.store_state_active', tone: 'ok' };
    case 'trial': return { key: 'admin.store_state_trial', tone: 'info' };
    case 'other_plan': return { key: 'admin.store_state_other_plan', tone: 'off' };
    case 'no_key': return { key: 'admin.store_state_no_key', tone: 'warn' };
    case 'switching_on': return { key: 'admin.store_state_switching_on', tone: 'warn' };
    case 'waiting_payment': return { key: 'admin.store_state_waiting_payment', tone: 'warn' };
    case 'unplaced': return { key: 'admin.store_state_unplaced', tone: 'warn' };
    default: return { key: s.ended ? 'admin.store_state_ended' : 'admin.store_state_available', tone: 'off' };
  }
}

/** The tiles above the page (summary before detail): modules running here and how many of them are trials,
 *  bought modules on no panel, and the last document (when it was fetched, until when it holds). */
export function storeSummary(d: StorePageData, now = Date.now()) {
  const e = d.link.entitlement;
  return {
    running: e.modules.filter((m) => !pausedSubscription(d, m.key, m, now)).length,
    trials: e.modules.filter((m) => m.trial).length,
    unplaced: (d.catalogue?.subscriptions ?? []).filter((x) => !x.here && liveSub(x, now) && !x.trial).length,
    checked: e.fetched_at ?? null,
    validUntil: e.expired ? null : e.expires_at ?? null,
  };
}

/**
 * The notice about IPTV OS's reach (K-112: a panel that cannot reach IPTV OS keeps its modules 14 days):
 *  - off: the last document ran out, every module is off until the next refresh;
 *  - warning: day 7 without a new document – the modules stop on `until`;
 *  - unreachable: IPTV OS did not answer now, the modules run until `until`;
 * null: nothing to say (or no module runs, so there is nothing to keep).
 */
export type Reach = { kind: 'off' } | { kind: 'warning'; until: string; since?: string } | { kind: 'unreachable'; until: string };
export function reachNotice(d: StorePageData): Reach | null {
  const e = d.link.entitlement;
  if (!e.expires_at) return null;
  if (e.expired) return { kind: 'off' };
  if (e.warning) return { kind: 'warning', until: e.expires_at, since: e.fetched_at };
  if ((d.error === 'hq_unreachable' || e.last_error === 'hq_unreachable') && e.modules.length) return { kind: 'unreachable', until: e.expires_at };
  return null;
}

/** A module's text in the page's language: each field from the language, else English, else any. */
export function moduleText(m: StoreModule, lang: string): StoreText {
  const all = [m.texts[lang], m.texts.en, ...Object.values(m.texts)].filter((x): x is StoreText => !!x);
  const pick = <K extends keyof StoreText>(k: K) => all.find((x) => (Array.isArray(x[k]) ? (x[k] as string[]).length > 0 : !!x[k]))?.[k];
  return { name: pick('name') || m.key, tagline: pick('tagline'), description: pick('description'), features: pick('features') ?? [] };
}

/** Buy on the site: the account's Modules page, opening this module's checkout for this panel (K-112). */
export function buyURL(storeURL: string, panelID: string, id: number): string {
  return `${storeURL}?${new URLSearchParams({ panel: panelID, buy: String(id) })}`;
}

/** The modules that run here (the entitlement), each with the catalogue product it is (by the subscription here,
 *  else the first product of its key only when no subscription identifies the tier) and its name in the page's language. */
export function runningHere(d: StorePageData, lang = 'en', now = Date.now()): { key: string; name: string; m: EntitledModule; module?: StoreModule; paused: boolean }[] {
  return d.link.entitlement.modules.map((m) => {
    const subs = d.catalogue?.subscriptions.filter((x) => x.here && x.module === m.key) ?? [];
    const paused = pausedSubscription(d, m.key, m, now);
    const sub = paused ?? subs.find((x) => liveSub(x, now)) ?? subs.find((x) => x.id === m.sub) ?? subs[0];
    // An existing subscription can outlive the offer. Never substitute a different tier for it.
    const module = d.catalogue?.modules.find((x) => x.key === m.key && (!sub || x.id === sub.service_id));
    return { key: m.key, name: module ? moduleText(module, lang).name : sub?.name || m.key, m, module, paused: !!paused };
  });
}

/** A paused subscription with neither a document entry nor an offer still belongs on this panel. */
export function unlistedPauses(d: StorePageData, now = Date.now()): StoreSub[] {
  const c = d.catalogue;
  if (!c) return [];
  return c.subscriptions.filter((x) => x.here && x.state === 'suspended'
    && !d.link.entitlement.modules.some((m) => m.key === x.module)
    && !c.modules.some((m) => m.id === x.service_id)
    && pausedSubscription(d, x.module, undefined, now, x.service_id)?.id === x.id);
}

/** Where a module is used in the panel (IPTV OS EPG: Streams › EPG, internal/hqlink ModuleEPG); null: no page of its own. */
export const MODULE_PAGES: Record<string, string> = { epg: '/epg' };
export const modulePage = (key: string): string | null => MODULE_PAGES[key] ?? null;

/** The module's quota as "apps 5" pairs, sorted by key (nothing for none). */
export const quotaPairs = (q: Record<string, number> | undefined) => Object.entries(q ?? {}).sort(([a], [b]) => a.localeCompare(b));
