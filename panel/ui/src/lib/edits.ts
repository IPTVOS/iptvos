// A settings form keeps only what was changed in it, not a copy of all values: every other field shows what is
// saved now (another admin, another tab, another card) and is never sent back with an old value.

type Vals = Record<string, unknown>;
const same = (a: unknown, b: unknown) => a === b || JSON.stringify(a) === JSON.stringify(b);

/** What the form shows: the saved values with the changes over them. */
export function withEdits<T extends object>(saved: T, edits: Partial<T>): T {
  return { ...saved, ...edits };
}

/** The changes that differ from what is saved: these are sent, nothing else. */
export function changes<T extends object>(saved: T, edits: Partial<T>): Partial<T> {
  return Object.fromEntries(Object.entries(edits as Vals).filter(([k, v]) => !same(v, (saved as Vals)[k]))) as Partial<T>;
}

/** The changes left after sent was saved: what was typed meanwhile stays. */
export function afterSave<T extends object>(edits: Partial<T>, sent: Partial<T>): Partial<T> {
  return Object.fromEntries(Object.entries(edits as Vals).filter(([k, v]) => !(k in sent) || !same(v, (sent as Vals)[k]))) as Partial<T>;
}

/** Sends the changes; without one there is nothing to send (the panel refuses an empty change). */
export async function saveChanges<T extends object>(saved: T, edits: Partial<T>, send: (patch: Partial<T>) => Promise<unknown>): Promise<void> {
  const patch = changes(saved, edits);
  if (Object.keys(patch).length > 0) await send(patch);
}
