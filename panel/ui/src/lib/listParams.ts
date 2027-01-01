// A server-paged list's state in the URL – what useListParams (listState.ts) reads and
// writes – as plain functions (no React), so the round trip is tested on its own
// (scripts/listparams.test.mjs). The keys:
//   ?f=        the Segmented filter (one of the list's, none = all)
//   ?q=        the search
//   ?page=     from 1 (1 is left out)          ?per_page= (the default left out)
//   ?sort=&dir= a column key and asc|desc (the default sort left out)
//   ?from=&to= a date range, YYYY-MM-DD
//   ?<key>=    the list's own filters ("More filters")
// The panel's paged list endpoints read the same names.

export type Dir = 'asc' | 'desc';
export interface ListDefaults { sort?: string; dir?: Dir; perPage?: number }
export const PER_PAGE_OPTIONS = [25, 50, 100, 200] as const;
export const DEFAULT_PER_PAGE = 50;

export interface ListParams {
  f: string; q: string; page: number; perPage: number;
  sort?: string; dir: Dir; from: string; to: string;
  /** the list's own filters that are set */
  filters: Record<string, string>;
}

const isDate = (v: string | null) => !!v && /^\d{4}-\d{2}-\d{2}$/.test(v);

/** The URL's list state; an unknown or bad value counts as unset. */
export function readListParams(sp: URLSearchParams, segments: readonly string[], filterKeys: readonly string[] = [], d: ListDefaults = {}): ListParams {
  const raw = sp.get('f') ?? '';
  const page = Number(sp.get('page'));
  const per = Number(sp.get('per_page'));
  const dir = sp.get('dir');
  const filters: Record<string, string> = {};
  for (const k of filterKeys) { const v = sp.get(k); if (v && v !== 'all') filters[k] = v; }
  const sort = sp.get('sort') || d.sort;
  return {
    f: segments.includes(raw) ? raw : 'all',
    q: sp.get('q') ?? '',
    page: Number.isInteger(page) && page > 1 ? page : 1,
    perPage: (PER_PAGE_OPTIONS as readonly number[]).includes(per) ? per : d.perPage ?? DEFAULT_PER_PAGE,
    sort,
    dir: dir === 'asc' || dir === 'desc' ? dir : sp.get('sort') ? 'asc' : d.dir ?? 'asc',
    from: isDate(sp.get('from')) ? sp.get('from')! : '',
    to: isDate(sp.get('to')) ? sp.get('to')! : '',
    filters,
  };
}

/**
 * The URL after setting `key` to `value` ('' or 'all' removes it). Anything but the page
 * itself starts again from page 1; the default per_page and sort are left out.
 */
export function withListParam(sp: URLSearchParams, key: string, value: string, d: ListDefaults = {}): URLSearchParams {
  const n = new URLSearchParams(sp);
  const drop = !value || value === 'all' || (key === 'page' && value === '1') || (key === 'per_page' && Number(value) === (d.perPage ?? DEFAULT_PER_PAGE));
  if (drop) n.delete(key); else n.set(key, value);
  if (key !== 'page') n.delete('page');
  return n;
}

/** The URL after a column sort: the key and the direction, nothing when it is the default (or none). */
export function withListSort(sp: URLSearchParams, sort: { key: string; dir: Dir } | undefined, d: ListDefaults = {}): URLSearchParams {
  const n = new URLSearchParams(sp);
  n.delete('page');
  if (!sort || (sort.key === d.sort && sort.dir === (d.dir ?? 'asc'))) { n.delete('sort'); n.delete('dir'); return n; }
  n.set('sort', sort.key);
  n.set('dir', sort.dir);
  return n;
}

/**
 * The API request of the list: page, per_page, sort, dir always; q, from, to and the
 * filters when set. `extra` maps the page's own names (e.g. the Segmented `f`) to the API's.
 */
export function listApiQuery(p: ListParams, extra: Record<string, string | undefined> = {}): URLSearchParams {
  const n = new URLSearchParams({ page: String(p.page), per_page: String(p.perPage) });
  if (p.sort) { n.set('sort', p.sort); n.set('dir', p.dir); }
  if (p.q.trim()) n.set('q', p.q.trim());
  if (p.from) n.set('from', p.from);
  if (p.to) n.set('to', p.to);
  for (const [k, v] of Object.entries({ ...p.filters, ...extra })) if (v && v !== 'all') n.set(k, v);
  return n;
}

/** What a saved view keeps of the URL: everything but the page, sorted (two equal views compare equal). */
export function viewQuery(sp: URLSearchParams): string {
  const n = new URLSearchParams([...sp].filter(([k]) => k !== 'page').sort(([a], [b]) => a.localeCompare(b)));
  return n.toString();
}

export interface SavedView { name: string; query: string }
export const MAX_VIEWS = 12;

/** The views as the browser stored them; anything else counts as none. */
export function parseViews(raw: string | null): SavedView[] {
  if (!raw) return [];
  try {
    const a: unknown = JSON.parse(raw);
    return Array.isArray(a) ? a.filter((v) => v && typeof v.name === 'string' && v.name && typeof v.query === 'string').map((v) => ({ name: v.name, query: v.query })) : [];
  } catch { return []; }
}

/** The views after renaming one; null when the new name is empty or taken. */
export function renameView(views: SavedView[], from: string, to: string): SavedView[] | null {
  const name = to.trim();
  if (!name || (name !== from && views.some((v) => v.name === name))) return null;
  return views.map((v) => (v.name === from ? { ...v, name } : v));
}

/** The list of views after saving one: a name already there is replaced in its place, at most MAX_VIEWS (the oldest go). */
export function saveView(views: SavedView[], v: SavedView): SavedView[] {
  if (views.some((x) => x.name === v.name)) return views.map((x) => (x.name === v.name ? v : x));
  return [...views, v].slice(-MAX_VIEWS);
}
