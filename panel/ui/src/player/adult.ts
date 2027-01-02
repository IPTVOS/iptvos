import { useState } from 'react';
import { accountKey, type UserInfo, type XC } from './api';

export { adultCategories, behindPin, isAdult } from './pin.ts';

/** The adult lock of a line with "Lock with PIN": one unlock for channels, guide, movies and series. */
export interface AdultLock {
  /** the line asks for a PIN at all */
  on: boolean;
  /** adult content is hidden until the PIN is entered */
  locked: boolean;
  pinSet: boolean;
  /** the line has an age lock: titles marked age_lock wait for the same PIN */
  age: boolean;
  /** those titles are hidden until the PIN is entered */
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
    on, locked: on && !open, pinSet: pinSet || age, age, // (an age lock has a PIN, and no player chooses its first one)
    ageLocked: age && !open,
    unlock: () => { try { sessionStorage.setItem(key, '1'); } catch { /* private mode */ } setPinSet(true); setOpen(true); },
    relock: () => { try { sessionStorage.removeItem(key); } catch { /* private mode */ } setOpen(false); },
  };
}
