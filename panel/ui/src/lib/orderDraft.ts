import { useEffect, useRef, useState } from 'react';

export const sameOrder = (a: number[], b: number[]) => a.length === b.length && a.every((x, i) => x === b[i]);

/**
 * The order shown once the saved one was read again: without a change here it is the saved one. An unsaved
 * order stays; what was deleted meanwhile leaves it, what is new comes after its neighbour in the saved order.
 */
export function mergeOrder(order: number[], was: number[], now: number[]): number[] {
  if (sameOrder(order, was)) return now;
  const there = new Set(now);
  const out = order.filter((id) => there.has(id));
  const has = new Set(out);
  now.forEach((id, i) => {
    if (has.has(id)) return;
    out.splice(i === 0 ? 0 : out.indexOf(now[i - 1]) + 1, 0, id);
    has.add(id);
  });
  return out;
}

/** An order being arranged, over the saved one. `list` names what is arranged: another list starts afresh. */
export function useOrderDraft(saved: number[], list: string | number = '') {
  const [order, setOrder] = useState<number[]>(saved);
  const last = useRef({ list, saved });
  useEffect(() => {
    const was = last.current;
    last.current = { list, saved };
    setOrder((o) => (was.list === list ? mergeOrder(o, was.saved, saved) : saved));
  }, [saved, list]);
  return [order, setOrder] as const;
}
