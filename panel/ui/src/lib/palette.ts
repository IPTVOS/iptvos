// The search's (Ctrl/⌘ K) plain logic: the pages opened last, and "restart <channel>".

export interface RecentPage { to: string; label: string }
export const MAX_RECENT = 6;

export function parseRecent(raw: string | null): RecentPage[] {
  if (!raw) return [];
  try {
    const a: unknown = JSON.parse(raw);
    return Array.isArray(a) ? a.filter((r) => r && typeof r.to === 'string' && r.to.startsWith('/') && typeof r.label === 'string' && r.label).map((r) => ({ to: r.to, label: r.label })) : [];
  } catch { return []; }
}

/** The list after opening a page: it comes first, once, and the oldest go (one more than shown: the page itself is left out). */
export const addRecent = (list: RecentPage[], page: RecentPage): RecentPage[] =>
  [page, ...list.filter((r) => r.to !== page.to)].slice(0, MAX_RECENT + 1);

/**
 * "restart demo" asks for the channel "demo" and its restart only: the text after the action's
 * word (its name in the panel's language, or the English one); null when the search is no such request.
 */
export function restartQuery(q: string, word: string): string | null {
  const s = q.trim().toLowerCase();
  for (const w of new Set([word.toLowerCase(), 'restart'])) {
    if (s.startsWith(w + ' ')) return s.slice(w.length).trim();
  }
  return null;
}
