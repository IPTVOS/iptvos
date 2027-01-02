import { useEffect, useState } from 'react';
import type { ImportDelivery, ImportEntryEdit, ImportMapping } from '../../lib/queries';
import type { Bouquet, Category, ImportAction, ImportEntry, ImportGroup } from '../../lib/types';
import type { RunMode } from '../../lib/runMode';
import type { CategoryOption } from './EntryModal';

// Group prefixes that are not ISO country codes in typical XC playlists.
const PREFIX_NAMES: Record<string, string> = {
  UK: 'United Kingdom', EN: 'English 24/7', EVENT: 'Events', LT: 'Latino', M4: '24/7 Cinema',
  X4: 'Adult', PB: 'Adult', HOND: 'Honduras',
};
// Adult groups are not selected by default; when imported, their categories get the adult flag.
export const ADULT = /\b(xxx|porn|adult|18\+)\b|^(x4|pb)\s*\|/i;

export function prefixName(prefix: string): string {
  if (!prefix) return '';
  if (PREFIX_NAMES[prefix]) return PREFIX_NAMES[prefix];
  if (/^[A-Z]{2}$/.test(prefix)) {
    try {
      const name = new Intl.DisplayNames(['en'], { type: 'region' }).of(prefix);
      if (name && name !== prefix) return name;
    } catch { /* not a region code */ }
  }
  return prefix;
}

export type Group = ImportGroup & { entries: ImportEntry[] };

/** Changes of one channel; category: "id:12" (existing) or "name:Foo" (another group's new category). */
export interface Edit { action?: ImportAction; name?: string; logo?: string; tvg_id?: string; category?: string }

/** Review decision for one group. */
export interface Plan {
  include: boolean;
  target: 'new' | 'existing';
  categoryId: number;
  name: string; // new category name
  type: 'live' | 'vod';
  adult: boolean;
  bouquetIds: number[];
  newBouquet: string;
  // where the bouquets come from: the group's name, the last import, the bouquet for unrecognized groups, the admin; '' none
  bouquetBy: 'name' | 'saved' | 'fallback' | 'manual' | '';
  delivery: Delivery | null; // own delivery (null: the import's defaults)
  duplicates: ImportAction | ''; // bulk action for every entry with a match
  asSeries: boolean; // episodes go to a series library (VOD groups with episodes; on for a group of mostly episodes)
  edits: Record<number, Edit>; // by entry index
}

/** Mode and catch-up of imported live channels (the mode counts for new ones only); archiveDays ARCHIVE_FROM_PLAYLIST: each channel's catch-up days from the playlist. */
export interface Delivery { archiveDays: number; runMode: RunMode }

export const ARCHIVE_FROM_PLAYLIST = -1;

export const DEFAULT_DELIVERY: Delivery = { archiveDays: 0, runMode: 'on_demand' };

export const keyOf = (g: { type: string; name: string }) => `${g.type}|${g.name}`;

/** The review's starting point: re-imports land in the category of the same name; the bouquets the server suggests by the group's name. */
export function initialPlan(g: Group, cats: Category[] | undefined): Plan {
  const same = cats?.find((c) => c.category_type === g.type && c.name.toLowerCase() === g.name.toLowerCase());
  return {
    include: !ADULT.test(g.name), target: same ? 'existing' : 'new', categoryId: same?.id ?? 0, name: g.name, type: g.type,
    adult: ADULT.test(g.name), bouquetIds: g.suggest?.bouquet_ids ?? [], newBouquet: g.suggest?.new_bouquet ?? '', bouquetBy: g.suggest ? 'name' : '', delivery: null, duplicates: '', asSeries: g.type === 'vod' && !!g.as_series, edits: {},
  };
}

/** Puts the groups without a bouquet (and those put there before) into the bouquet for unrecognized groups: an existing
 *  one of that name, else a new one; name '' takes them out again. Adult groups never go there (only to an Adult bouquet). */
export function applyFallback(plans: Record<string, Plan>, name: string, bouquets: Bouquet[] | undefined): Record<string, Plan> {
  const n = name.trim();
  const existing = n ? bouquets?.find((b) => b.name.toLowerCase() === n.toLowerCase()) : undefined;
  const out: Record<string, Plan> = {};
  for (const [k, p] of Object.entries(plans)) {
    if (p.bouquetBy !== '' && p.bouquetBy !== 'fallback') out[k] = p;
    else if (!n || p.adult) out[k] = { ...p, bouquetIds: [], newBouquet: '', bouquetBy: '' };
    else out[k] = { ...p, bouquetIds: existing ? [existing.id] : [], newBouquet: existing ? '' : n, bouquetBy: 'fallback' };
  }
  return out;
}

/** The group's category is one that exists already (same name, or chosen). */
export const categoryKnown = (p: Plan) => p.target === 'existing';

/** The group has bouquets, found (by its name or the last import) or chosen, not the bouquet for unrecognized groups. */
export const bouquetKnown = (p: Plan) => (p.bouquetBy === 'name' || p.bouquetBy === 'saved' || p.bouquetBy === 'manual')
  && (p.bouquetIds.length > 0 || p.newBouquet.trim() !== '');

/** Type of the group's target category. */
export function targetType(p: Plan, cats: Category[] | undefined): 'live' | 'vod' {
  if (p.target === 'existing') return (cats?.find((c) => c.id === p.categoryId)?.category_type as 'live' | 'vod' | undefined) ?? p.type;
  return p.type;
}

/** The group adds its matches as backups, but this entry is another country's channel of the same name. */
const leftOut = (e: ImportEntry, p: Plan) => p.duplicates === 'backup' && !!e.match?.other_country && !p.edits[e.i]?.action;

/** Action for an entry: its own choice, the group's bulk action for duplicates, or the default. */
export function actionOf(e: ImportEntry, p: Plan): ImportAction {
  const own = p.edits[e.i]?.action;
  if (own) return own;
  if (e.match && p.duplicates) return leftOut(e, p) ? 'skip' : p.duplicates;
  return e.action;
}

export const edited = (ed: Edit | undefined) => !!ed && (ed.name !== undefined || ed.logo !== undefined || ed.tvg_id !== undefined || ed.category !== undefined);

/** An entry's source can become a backup of the live channel it matches (not when the channel plays it already). */
export const canBackUp = (e: ImportEntry, live: boolean) => live && !!e.match && e.match.by !== 'url';

/** liveAdd and liveUpdate: the live channels among add and update; otherCountry: among skip, left out of the backups. */
export interface Totals { add: number; update: number; backup: number; skip: number; episodes: number; liveAdd: number; liveUpdate: number; otherCountry: number }

/** An entry that goes to the series library (its group is imported as series). */
export const asEpisode = (e: ImportEntry, p: Plan) => p.asSeries && !!e.series && p.edits[e.i]?.action !== 'skip';

/** What the import will do (mirrors the server: a repeated URL is created once, a channel updated once). */
export function totals(groups: Group[], plans: Record<string, Plan>, cats: Category[] | undefined): Totals {
  const out: Totals = { add: 0, update: 0, backup: 0, skip: 0, episodes: 0, liveAdd: 0, liveUpdate: 0, otherCountry: 0 };
  const urls = new Set<string>();
  const updated = new Set<number>();
  for (const g of groups) {
    const p = plans[keyOf(g)];
    if (!p?.include) continue;
    const live = targetType(p, cats) === 'live';
    for (const e of g.entries) {
      if (asEpisode(e, p)) { out.episodes++; continue; }
      let a = actionOf(e, p);
      if (leftOut(e, p)) out.otherCountry++;
      if ((a === 'update' || a === 'backup') && !e.match) a = 'add';
      if (a === 'backup') {
        if (canBackUp(e, live)) out.backup++; else out.skip++;
        continue;
      }
      if (a === 'update') {
        if (updated.has(e.match!.id)) out.skip++;
        else { updated.add(e.match!.id); out.update++; if (live) out.liveUpdate++; }
      } else if (a === 'add') {
        if (urls.has(e.url) && p.edits[e.i]?.action !== 'add') out.skip++;
        else { urls.add(e.url); out.add++; if (live) out.liveAdd++; }
      } else if (e.match) out.skip++;
    }
  }
  return out;
}

const delivery = (d: Delivery): ImportDelivery => ({ archive_days: d.archiveDays, run_mode: d.runMode });

/** Request body: defaults plus one mapping per included group with its own changes only. */
export function buildRequest(groups: Group[], plans: Record<string, Plan>, defaults: Delivery, cats: Category[] | undefined,
  options: CategoryOption[]): ImportDelivery & { mapping: ImportMapping[] } {
  const mapping = groups.filter((g) => plans[keyOf(g)]?.include).map((g): ImportMapping => {
    const p = plans[keyOf(g)];
    const typ = targetType(p, cats);
    // a category chosen before the group's type changed no longer fits
    const fits = (v: string) => options.some((o) => o.value === v && o.type === typ);
    const entries: ImportEntryEdit[] = [];
    for (const e of g.entries) {
      const ed = p.edits[e.i];
      if (!ed) continue;
      const out: ImportEntryEdit = { i: e.i, url: e.url };
      if (ed.action) out.action = ed.action;
      if (ed.name !== undefined) out.name = ed.name.trim();
      if (ed.logo !== undefined) out.logo = ed.logo.trim();
      if (ed.tvg_id !== undefined) out.tvg_id = ed.tvg_id.trim();
      const cat = ed.category && fits(ed.category) ? ed.category : '';
      if (cat.startsWith('id:')) out.category_id = Number(cat.slice(3));
      else if (cat.startsWith('name:')) out.category_name = cat.slice(5);
      if (Object.keys(out).length > 2) entries.push(out);
    }
    return {
      name: g.name, type: g.type, adult: p.adult, bouquet_ids: p.bouquetIds, new_bouquet: p.newBouquet.trim(),
      ...(p.target === 'existing' && p.categoryId ? { target_category_id: p.categoryId } : { target_name: p.name.trim(), target_type: p.type }),
      ...(p.delivery ? delivery(p.delivery) : {}), // catch-up only counts for live channels
      ...(p.duplicates ? { duplicates: p.duplicates } : {}),
      ...(p.asSeries && typ === 'vod' ? { as_series: true } : {}),
      ...(entries.length ? { entries } : {}),
    };
  });
  return { ...delivery(defaults), mapping };
}

/** value, once it has not changed for `ms` (search boxes over large lists). */
export function useDebounced<T>(value: T, ms = 200): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const id = setTimeout(() => setV(value), ms);
    return () => clearTimeout(id);
  }, [value, ms]);
  return v;
}
