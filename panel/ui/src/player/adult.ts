import { useState } from 'react';
import { accountKey, type UserInfo, type XC } from './api';

/** The adult lock of a line with "Lock with PIN": one unlock for channels, guide, movies and series. */
export interface AdultLock {
  /** the line asks for a PIN at all */
  on: boolean;
  /** adult content is hidden until the PIN is entered */
  locked: boolean;
  pinSet: boolean;
  unlock(): void;
  relock(): void;
}

/** The unlock lasts for the browser tab (sessionStorage), per account. */
export function useAdultLock(xc: XC, info: UserInfo): AdultLock {
  const key = `iptvos.adult.${accountKey(xc.acc)}`;
  const [open, setOpen] = useState(() => { try { return sessionStorage.getItem(key) === '1'; } catch { return false; } });
  const [pinSet, setPinSet] = useState(!!info.adult_pin_set);
  const on = info.adult_mode === 'pin';
  return {
    on, locked: on && !open, pinSet,
    unlock: () => { try { sessionStorage.setItem(key, '1'); } catch { /* private mode */ } setPinSet(true); setOpen(true); },
    relock: () => { try { sessionStorage.removeItem(key); } catch { /* private mode */ } setOpen(false); },
  };
}

export const isAdult = (x: { is_adult?: string | number }) => String(x.is_adult ?? '') === '1';

/**
 * Whether x is kept behind the PIN now: a title of a list, or one of the versions of a title (its languages).
 * The one place that decides it for movies and series: what it holds back is in no list, is no language to
 * choose, plays no episode for another version and continues no position.
 */
export const behindPin = (adult: Pick<AdultLock, 'locked'>, x: { is_adult?: string | number }) => adult.locked && isAdult(x);

/** The categories with nothing but adult entries: they show a lock and open with the PIN. */
export function adultCategories<T extends { is_adult?: string | number }>(items: T[], categories: (x: T) => string[]): Set<string> {
  const only = new Map<string, boolean>();
  for (const x of items) for (const c of categories(x)) only.set(c, (only.get(c) ?? true) && isAdult(x));
  return new Set([...only].filter(([, a]) => a).map(([id]) => id));
}
