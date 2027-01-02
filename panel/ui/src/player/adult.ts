import { useState } from 'react';
import { accountKey, type UserInfo, type XC } from './api';

/** The adult lock of a line with "Lock with PIN": one unlock for channels, guide, movies and series. */
export interface AdultLock {
  /** the line asks for a PIN at all */
  on: boolean;
  /** adult content is hidden until the PIN is entered */
  locked: boolean;
  pinSet: boolean;
  /** the line has an age lock: titles marked age_lock ask for the same PIN */
  age: boolean;
  /** those titles are still closed */
  ageLocked: boolean;
  unlock(): void;
  relock(): void;
}

/** The unlock lasts for the browser tab (sessionStorage), per account. */
export function useAdultLock(xc: XC, info: UserInfo): AdultLock {
  const key = `iptvos.adult.${accountKey(xc.acc)}`;
  const [open, setOpen] = useState(() => { try { return sessionStorage.getItem(key) === '1'; } catch { return false; } });
  const [pinSet, setPinSet] = useState(!!info.adult_pin_set);
  const on = info.adult_mode === 'pin';
  const age = (info.age_pin ?? 0) > 0;
  return {
    on, locked: on && !open, pinSet, age, ageLocked: age && !open,
    unlock: () => { try { sessionStorage.setItem(key, '1'); } catch { /* private mode */ } setPinSet(true); setOpen(true); },
    relock: () => { try { sessionStorage.removeItem(key); } catch { /* private mode */ } setOpen(false); },
  };
}

/** The title is held by the line's age lock. */
export const isAgeLocked = (x: { age_lock?: string | number }) => String(x.age_lock ?? '') === '1';

export const isAdult = (x: { is_adult?: string | number }) => String(x.is_adult ?? '') === '1';

/** The categories with nothing but adult entries: they show a lock and open with the PIN. */
export function adultCategories<T extends { is_adult?: string | number }>(items: T[], categories: (x: T) => string[]): Set<string> {
  const only = new Map<string, boolean>();
  for (const x of items) for (const c of categories(x)) only.set(c, (only.get(c) ?? true) && isAdult(x));
  return new Set([...only].filter(([, a]) => a).map(([id]) => id));
}
