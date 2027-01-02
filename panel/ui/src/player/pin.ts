// What waits for the line's PIN: no React, no network.
import type { AdultLock } from './adult';

export const isAdult = (x: { is_adult?: string | number }) => String(x.is_adult ?? '') === '1';

/** What a title or a version of one says about the PIN: it is for adults, the line's age lock holds it. */
export interface Lockable { is_adult?: string | number; age_lock?: string | number }

/**
 * Whether x is kept behind the PIN now: a title of a list, or one of the versions of a title (its languages).
 * The one place that decides it for movies and series: what it holds back is in no list, is no language to
 * choose, plays no episode for another version and continues no position.
 */
export const behindPin = (adult: Pick<AdultLock, 'locked' | 'ageLocked'>, x: Lockable) =>
  (adult.locked && isAdult(x)) || (adult.ageLocked && String(x.age_lock ?? '') === '1');

/** The categories with nothing but adult entries (held: entries behind the PIN): they show a lock and open with the PIN. */
export function adultCategories<T extends Lockable>(items: T[], categories: (x: T) => string[], held: (x: T) => boolean = isAdult): Set<string> {
  const only = new Map<string, boolean>();
  for (const x of items) for (const c of categories(x)) only.set(c, (only.get(c) ?? true) && held(x));
  return new Set([...only].filter(([, a]) => a).map(([id]) => id));
}
