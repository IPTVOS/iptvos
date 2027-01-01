// What a list remembers in this browser (localStorage): a convenience, never needed.

export const readPref = (k: string): string | null => { try { return localStorage.getItem(k); } catch { return null; } };
export const writePref = (k: string, v: string) => { try { localStorage.setItem(k, v); } catch { /* private mode */ } };
export const removePref = (k: string) => { try { localStorage.removeItem(k); } catch { /* private mode */ } };

/** A stored list of texts; null when there is none (or something else). */
export function parseStrings(raw: string | null): string[] | null {
  if (!raw) return null;
  try { const a: unknown = JSON.parse(raw); return Array.isArray(a) ? a.filter((x): x is string => typeof x === 'string') : null; } catch { return null; }
}
