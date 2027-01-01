import { useEffect, useRef } from 'react';
import { keyIsTaken } from '../lib/keys';

/** Global keyboard shortcuts, ignored while typing in a field. */
export function useShortcuts(map: Record<string, () => void>) {
  const ref = useRef(map);
  ref.current = map;
  useEffect(() => {
    const on = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement;
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      if (keyIsTaken(el)) return;
      if (e.key === ' ' && el.matches?.('button:focus-visible, a:focus-visible, [role=button]:focus-visible')) return; // the key of a button reached by keyboard
      const fn = ref.current[e.key] ?? ref.current[e.key.toLowerCase()];
      if (fn) { e.preventDefault(); fn(); }
    };
    window.addEventListener('keydown', on);
    return () => window.removeEventListener('keydown', on);
  }, []);
}
