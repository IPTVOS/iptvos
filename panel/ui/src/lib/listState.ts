import { useCallback, useEffect, useMemo, useState } from 'react';
import { useLocation, useSearchParams } from 'react-router';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import type { Selection, SortState } from '../components/ui';
import { api } from './api';
import { rememberList } from './backToList';
import { listApiQuery, readListParams, withListParam, withListSort, type ListDefaults } from './listParams';

/**
 * The selection of a list with bulk actions: the set of row keys, the `selection` prop for
 * DataTable, the numeric ids for the bulk endpoints and `clear` for "done".
 */
export function useSelection() {
  const [selected, setSelected] = useState<Set<string | number>>(new Set());
  const clear = useCallback(() => setSelected(new Set()), []);
  const select = useCallback((ids: number[]) => setSelected(new Set(ids)), []);
  const selection = useMemo<Selection>(() => ({ selected, onChange: setSelected }), [selected]);
  const ids = useMemo(() => [...selected].map(Number), [selected]);
  return { selected, setSelected, select, selection, ids, clear, count: selected.size };
}

/** Case-insensitive "hay contains q"; an empty search matches everything – the test behind every search box. */
export const contains = (hay: string, q: string) => !q || hay.toLowerCase().includes(q.trim().toLowerCase());

/** Rows whose text (what `pick` returns) contains the search, case-insensitively; all rows for an empty search. */
export function useTextFilter<T>(rows: T[] | undefined, q: string, pick: (row: T) => string): T[] {
  return useMemo(() => {
    const list = rows ?? [];
    const needle = q.trim().toLowerCase();
    return needle ? list.filter((r) => pick(r).toLowerCase().includes(needle)) : list;
  }, [rows, q, pick]);
}

/**
 * A list's filter and search in the URL – `?f=open&q=smith` – so a link, a reload and
 * "back" keep them. The filter is one of `filters`; anything else (none) is "all", which
 * the URL leaves out. With Toolbar:
 *   const l = useListParams(['all', 'open', 'closed'] as const);
 *   <Segmented value={l.f} onChange={l.setF} options={…} /><SearchInput value={l.q} onChange={l.setQ} />
 *
 * A server-paged list (usePagedQuery) uses the rest too: the page, its size, the sort,
 * a date range and its own filters (`opts.keys`), all in the URL (lib/listParams.ts);
 * changing any of them starts again from page 1, `l.api()` is the request's query.
 * A list inside a page with its own keys (a customer page's ?tab=) names them in
 * `opts.keep` (a stable array): "Clear filters" leaves them.
 */
export function useListParams<F extends string>(filters: readonly F[], opts: ListDefaults & { keys?: readonly string[]; keep?: readonly string[] } = {}) {
  const [sp, setSp] = useSearchParams();
  const { pathname } = useLocation();
  useEffect(() => rememberList(pathname, sp.toString()), [pathname, sp]);
  const { sort: dSort, dir: dDir, perPage: dPer, keys, keep } = opts;
  const p = useMemo(() => readListParams(sp, filters, keys, { sort: dSort, dir: dDir, perPage: dPer }), [sp, filters, keys, dSort, dDir, dPer]);
  const f = p.f as F | 'all';
  const q = p.q;
  const d = useMemo(() => ({ sort: dSort, dir: dDir, perPage: dPer }), [dSort, dDir, dPer]);
  const set = useCallback((key: string, v: string) => setSp((cur) => withListParam(cur, key, v, d), { replace: true }), [setSp, d]);
  const setF = useCallback((v: F | 'all') => set('f', v), [set]);
  const setQ = useCallback((v: string) => set('q', v), [set]);
  // `keep`: the page's own keys a list inside it leaves alone (a customer page's ?tab=)
  const clear = useCallback(() => setSp((cur) => new URLSearchParams([...cur].filter(([k]) => keep?.includes(k))), { replace: true }), [setSp, keep]);
  /** several keys at once (another list's own key and its filter) */
  const replace = useCallback((n: URLSearchParams) => setSp(n, { replace: true }), [setSp]);
  const setPage = useCallback((n: number) => setSp((cur) => withListParam(cur, 'page', String(n), d)), [setSp, d]); // a page is a step "back" returns to
  const setPerPage = useCallback((n: number) => set('per_page', String(n)), [set]);
  const sort: SortState = p.sort ? { key: p.sort, dir: p.dir } : undefined;
  const setSort = useCallback((s: SortState) => setSp((cur) => withListSort(cur, s, d), { replace: true }), [setSp, d]);
  const setRange = useCallback((from: string, to: string) => setSp((cur) => withListParam(withListParam(cur, 'from', from, d), 'to', to, d), { replace: true }), [setSp, d]);
  const api = useCallback((extra?: Record<string, string | undefined>) => listApiQuery(p, extra), [p]);
  const filtered = f !== 'all' || !!q || !!p.from || !!p.to || Object.keys(p.filters).length > 0;
  return { f, setF, q, setQ, set, sp, clear, replace, filtered,
    page: p.page, perPage: p.perPage, setPage, setPerPage, sort, setSort, from: p.from, to: p.to, setRange, filters: p.filters, api };
}

/** A page of a server-paged list. */
export interface Paged<T> { items: T[]; page: number; per_page: number; total: number; counts?: Record<string, number> }

/**
 * Fetches one page of a server-paged list: `GET path?<query>`, again every `every` ms. While the next page loads the
 * current one stays (no blank table); `rows` is undefined only before the first answer, which
 * is when DataTable shows its skeleton.
 *   const l = useListParams(FILTERS, { sort: 'since', dir: 'desc' });
 *   const list = usePagedQuery<Customer>('s-customers', '/api/staff/customers', l.api({ activity: l.f }));
 */
export function usePagedQuery<T>(key: string, path: string, query: URLSearchParams, every?: number) {
  const qs = query.toString();
  const res = useQuery({ queryKey: [key, qs], queryFn: () => api<Paged<T>>('GET', `${path}?${qs}`), placeholderData: keepPreviousData, refetchInterval: every ?? false });
  return { ...res, rows: res.data?.items, total: res.data?.total ?? 0, counts: res.data?.counts, csv: `${path}?${exportQuery(query)}`, busy: res.isFetching && res.isPlaceholderData };
}

/** The CSV export of the same filter: no page, `format=csv` (the server's own limit applies). */
function exportQuery(q: URLSearchParams) {
  const n = new URLSearchParams(q);
  n.delete('page');
  n.delete('per_page');
  n.set('format', 'csv');
  return n.toString();
}
