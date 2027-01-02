// What the player works out about films, series and channels: no React, no network.
import { newest } from './versions.ts';

/** The speeds to choose from, for films, episodes and catch-up. */
export const SPEEDS = [0.5, 0.75, 1, 1.25, 1.5, 1.75, 2];
/** The next faster (dir 1) or slower (dir -1) speed; the first and the last stay. */
export function stepSpeed(speed: number, dir: 1 | -1): number {
  const i = SPEEDS.indexOf(speed);
  return i < 0 ? 1 : SPEEDS[Math.min(SPEEDS.length - 1, Math.max(0, i + dir))];
}

/** The episode after id: in its season, else the first of the next season that has one. */
export function episodeAfter<E extends { id: string | number }>(episodes: Record<string, E[]> | undefined, id: string | number): E | undefined {
  const all = Object.keys(episodes ?? {}).sort((a, b) => Number(a) - Number(b)).flatMap((s) => episodes![s]);
  const i = all.findIndex((e) => String(e.id) === String(id));
  return i < 0 ? undefined : all[i + 1];
}

interface Title { id: number; title: string; rating: number; year: string; categories: string[]; genres: string[]; is_adult?: string | number }
const adult = (x: Title) => String(x.is_adult ?? '') === '1';

/**
 * Titles like one of the list, best first: those that share its categories and genres (one that few titles
 * have says more than one that nearly all have), then the better rated and those of its time. A title for
 * adults is only ever next to another one; the caller leaves locked titles out of the list.
 */
export function similarTitles<T extends Title>(of: T, list: T[], max = 12): T[] {
  const size = new Map<string, number>();
  const tags = (x: T) => new Set([...x.categories.map((c) => `c${c}`), ...x.genres.map((g) => `g${g.toLowerCase()}`)]);
  const mine = tags(of);
  const seen = new Set([of.id]);
  const near: { x: T; shared: string[] }[] = [];
  for (const x of list) {
    const shared = [...tags(x)].filter((g) => mine.has(g));
    for (const g of shared) size.set(g, (size.get(g) ?? 0) + 1);
    if (!shared.length || seen.has(x.id) || adult(x) !== adult(of)) continue;
    seen.add(x.id);
    near.push({ x, shared });
  }
  const score = ({ x, shared }: { x: T; shared: string[] }) => shared.reduce((n, g) => n + 1 / Math.log2(2 + size.get(g)!), 0)
    + Math.min(x.rating, 10) / 50
    + (Number(x.year) && Number(of.year) ? Math.max(0, 1 - Math.abs(Number(x.year) - Number(of.year)) / 20) / 10 : 0);
  return near.map((n) => ({ x: n.x, s: score(n) })).sort((a, b) => b.s - a.s || a.x.title.localeCompare(b.x.title)).slice(0, max).map((n) => n.x);
}

/** The keys a title's watch position may be kept under: its own id and those of its other versions (ids). */
export const titleKeys = (kind: string, x: { id: number; ids?: number[] }): string[] => (x.ids ?? [x.id]).map((id) => `${kind}:${id}`);

/** The titles begun and not finished, the last watched first, each once: a title watched in another of its versions too. */
export function begunTitles<T extends { id: number; ids?: number[] }>(kind: string, list: T[], resume: Record<string, { at: number }>, max = 20): T[] {
  const byId = new Map(list.map((x) => [x.id, x]));
  const at = (x: T) => newest(resume, titleKeys(kind, x))?.at ?? 0;
  return [...byId.values()].filter((x) => at(x) > 0).sort((a, b) => at(b) - at(a)).slice(0, max);
}

/** The address of a trailer: the panel keeps YouTube's id, an import may bring a whole link. Anything else is no trailer. */
export function trailerURL(v: string | undefined): string | null {
  const s = (v ?? '').trim();
  const id = /^[\w-]{11}$/.exec(s)?.[0] ?? /^https?:\/\/(?:(?:www\.|m\.)?youtube\.com\/(?:watch\?(?:.*&)?v=|embed\/)|youtu\.be\/)([\w-]{11})(?:[?&#/]|$)/.exec(s)?.[1];
  return id ? `https://www.youtube.com/watch?v=${id}` : null;
}

interface Channel { stream_id: number; num: number }
/** The channel with a number; a channel of several categories has one in each. */
export const channelByNumber = <C extends Channel>(list: C[], digits: string): C | undefined => list.find((c) => c.num === Number(digits));
/** The channel watched before the one that plays (recent: the last watched first). */
export function lastChannel<C extends Channel>(recent: number[], current: number | undefined, byId: Map<number, C>): C | undefined {
  const id = recent.find((r) => r !== current && byId.has(r));
  return id === undefined ? undefined : byId.get(id);
}

/** The recently watched channels while their list is open: they keep their places when one of them plays, a new one comes first. */
export const keepPlaces = (open: number[], recent: number[]): number[] => [...recent.filter((id) => !open.includes(id)), ...open];
