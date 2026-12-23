import { createContext, useContext, useEffect, useRef, useState, type RefObject } from 'react';

// The keyboard of a list (the vendor panel, ListKeysContext): j / k move a row cursor, Enter
// opens the row, Escape drops the cursor. One table on the page takes the keys – the first
// one in the page that is in sight – and none while a dialog, a drawer or a menu is open
// or the focus is in a field, so typing is never taken.

/** The tables of this shell take j / k / Enter (the vendor panel's shell sets it). */
export const ListKeysContext = createContext(false);

/** Typing in a field (a ticked checkbox is not one); with clickable, a focused button or link too (Enter clicks it). */
export function typing(e: KeyboardEvent, clickable = false) {
  const t = e.target as HTMLElement | null;
  if (!t || !t.tagName) return false;
  if (t instanceof HTMLInputElement && ['checkbox', 'radio'].includes(t.type)) return clickable;
  return t.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(t.tagName) || (clickable && ['BUTTON', 'A', 'SUMMARY'].includes(t.tagName));
}

/** A single-key shortcut may run: no modifier, not typing, no dialog, drawer or menu open. */
export function plainKey(e: KeyboardEvent) {
  return !e.metaKey && !e.ctrlKey && !e.altKey && !e.defaultPrevented && !typing(e) && !document.querySelector('[role="dialog"],[role="menu"]');
}

interface Target { box: RefObject<HTMLElement | null>; key: (e: KeyboardEvent) => void }
const targets: Target[] = [];

/** The table that takes the keys: the first in the page whose box is in sight. */
function active() {
  return targets
    .filter((t) => t.box.current?.isConnected && t.box.current.offsetParent !== null)
    .sort((a, b) => (a.box.current!.compareDocumentPosition(b.box.current!) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1))[0];
}

function onKey(e: KeyboardEvent) {
  if (!['j', 'k', 'Enter', 'Escape'].includes(e.key)) return;
  if (e.key === 'Escape' ? e.defaultPrevented || !!document.querySelector('[role="dialog"]') : !plainKey(e)) return;
  if (e.key === 'Enter' && typing(e, true)) return; // a focused button or link is clicked by Enter itself
  active()?.key(e);
}

/**
 * A table's row cursor: -1 none, else the index of the shown row. `count` rows are shown,
 * `open(i)` opens one (Enter), `box` is the table's element (which table takes the keys,
 * where its rows are: `[data-row]`).
 */
export function useRowCursor(box: RefObject<HTMLElement | null>, count: number, open: ((i: number) => void) | undefined) {
  const on = useContext(ListKeysContext) && !!open;
  const [cursor, setCursor] = useState(-1);
  useEffect(() => setCursor((c) => Math.min(c, count - 1)), [count]);
  const latest = useRef({ cursor, count, open });
  latest.current = { cursor, count, open };
  useEffect(() => {
    if (!on) return;
    const me: Target = {
      box,
      key(e) {
        const { cursor, count, open } = latest.current;
        if (e.key === 'Escape') { if (cursor >= 0) setCursor(-1); return; }
        if (e.key === 'Enter') {
          if (cursor < 0 || cursor >= count) return;
          e.preventDefault();
          open?.(cursor);
          return;
        }
        if (!count) return;
        e.preventDefault();
        const next = e.key === 'j' ? Math.min(count - 1, cursor + 1) : Math.max(0, cursor < 0 ? 0 : cursor - 1);
        setCursor(next);
        box.current?.querySelectorAll('[data-row]')[next]?.scrollIntoView({ block: 'nearest' });
      },
    };
    if (!targets.length) window.addEventListener('keydown', onKey);
    targets.push(me);
    return () => {
      targets.splice(targets.indexOf(me), 1);
      if (!targets.length) window.removeEventListener('keydown', onKey);
    };
  }, [on, box]);
  return on ? cursor : -1;
}

/** The cursor row's look: a tint and a bar at its start. */
export const cursorRow = 'bg-primary-soft/40 shadow-[inset_3px_0_0_var(--primary)]';
