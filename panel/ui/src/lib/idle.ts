import { useCallback, useEffect, useRef, useState } from 'react';
import { ACTIVITY_EVENT, api } from './api';

/** When the session ends without activity (seconds; timeout 0 = no idle sign-out). */
export interface IdleInfo { timeout: number; remaining: number }

const PING_EVERY = 30_000; // at most one activity ping per half minute
const WARN_AT = 60; // seconds left when the warning opens

/**
 * Sign-out after inactivity. The server ends the session `timeout` seconds
 * after the last activity it saw; this keeps it informed and counts down.
 * Activity is what the person does on purpose: opening another page (path),
 * loading the page, saving a change (the server counts those itself) and a
 * playing video – not moving the mouse, scrolling or clicking around a page.
 * Tabs of the same panel share the deadline, so working in one keeps all signed in.
 */
export function useIdleTimeout({ info, path, touchPath, storageKey, onExpire }: {
  info: IdleInfo | null | undefined;
  path: string; // the page shown: a new one is activity
  touchPath: string; // POST: activity ping, answers IdleInfo
  storageKey: string;
  onExpire: () => void;
}) {
  const enabled = !!info && info.timeout > 0;
  const key = `iptvos.idle.${storageKey}`;
  const deadline = useRef(0);
  const lastPing = useRef(0);
  const expired = useRef(false);
  const expire = useRef(onExpire);
  expire.current = onExpire;
  const [left, setLeft] = useState<number | null>(null);

  const setDeadline = useCallback((ms: number) => {
    deadline.current = ms;
    try { localStorage.setItem(key, String(ms)); } catch { /* private mode */ }
  }, [key]);

  // The server's word on load (and after each ping).
  useEffect(() => {
    if (!enabled || !info) return;
    expired.current = false;
    setDeadline(Date.now() + Math.max(info.remaining, 1) * 1000);
  }, [enabled, info, setDeadline]);

  const ping = useCallback(() => {
    lastPing.current = Date.now();
    api<IdleInfo>('POST', touchPath, undefined, { silent401: true })
      .then((r) => { if (r.timeout > 0) setDeadline(Date.now() + r.remaining * 1000); })
      .catch(() => {});
  }, [touchPath, setDeadline]);

  const active = useCallback(() => {
    if (!enabled || !info || expired.current) return;
    setDeadline(Date.now() + info.timeout * 1000); // optimistic: the ping confirms it
    if (Date.now() - lastPing.current > PING_EVERY) ping();
  }, [enabled, info, ping, setDeadline]);

  // the page loaded (a reload too) or another page opened
  const started = useRef(false);
  useEffect(() => {
    if (!enabled || !info || expired.current) return;
    if (!started.current) { started.current = true; ping(); return; } // the load: the server only counts changes
    active();
  }, [path, enabled]); // eslint-disable-line react-hooks/exhaustive-deps -- only the page and the switch-on count

  useEffect(() => {
    if (!enabled) { setLeft(null); return; }
    window.addEventListener(ACTIVITY_EVENT, active);
    const onStorage = (e: StorageEvent) => { if (e.key === key && e.newValue) deadline.current = Number(e.newValue); };
    window.addEventListener('storage', onStorage);
    const tick = setInterval(() => {
      // a playing video counts as activity (web player, channel previews)
      if ([...document.querySelectorAll('video, audio')].some((m) => !(m as HTMLMediaElement).paused && !(m as HTMLMediaElement).ended)) active();
      const s = Math.ceil((deadline.current - Date.now()) / 1000);
      setLeft(Math.max(s, 0));
      if (s <= 0 && !expired.current) { expired.current = true; expire.current(); }
    }, 1000);
    return () => {
      window.removeEventListener(ACTIVITY_EVENT, active);
      window.removeEventListener('storage', onStorage);
      clearInterval(tick);
    };
  }, [enabled, active, key]);

  return { left, warn: left !== null && left <= WARN_AT, stay: ping };
}

/** "19:58" */
export const fmtLeft = (s: number) => `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;

/** Set before an idle sign-out so the sign-in page can say why. */
export const IDLE_FLAG = 'iptvos.idleSignedOut';
