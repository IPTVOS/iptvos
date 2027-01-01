import { memo, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { ArrowDown, ArrowUp, ArrowUpDown, ChevronLeft, ChevronRight, ChevronsUpDown, GripVertical } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { cn } from './cn';
import { Skeleton } from './Skeleton';
import { cursorRow, useRowCursor } from './ListKeys';
import { EmptyState } from './Misc';
import { Button } from './Button';
import { formatLocale } from '../../lib/format';

/** A body row's line: drawn by each cell (separate borders), none under the last row. */
const rowLine = 'border-b border-border group-last:border-b-0';

/**
 * The row-actions column every list ends with: a screen-reader-only header, right
 * aligned, narrow (w-12 – wider when the cell holds several buttons), the cell.
 */
export function actionsColumn<T>(label: string, cell: (row: T) => ReactNode, width = 'w-12'): Column<T> {
  return { key: 'actions', header: <span className="sr-only">{label}</span>, align: 'right', className: width, cell, sticky: 'right' };
}

export interface Column<T> {
  key: string;
  header: ReactNode;
  cell: (row: T) => ReactNode;
  /** Enables sorting on this column. */
  sortValue?: (row: T) => string | number;
  /** A server-paged table: the column sorts on the server (its key is the API's sort key). */
  sortable?: boolean;
  align?: 'left' | 'right';
  className?: string;
  /** Hide on narrow screens (on a phone's cards too). */
  hideBelow?: 'sm' | 'md' | 'lg' | 'xl' | '2xl';
  /**
   * On a phone the rows become cards: the first column is the title, the
   * others are label + value, a column with the key "actions" comes last.
   * "title" / "actions" pick other columns for those places, "hide" leaves one out.
   */
  mobile?: 'title' | 'actions' | 'hide';
  /** Width class for the header cell (e.g. "w-12"). */
  width?: string;
  /** Plain-text name for a "Columns" menu / the phone's sort select when the header is a node. */
  title?: string;
  /**
   * Stays visible at the right edge when the table scrolls sideways. A list's last column
   * named `actions` does so by itself – its buttons are never cut off, whatever the page's
   * width; `false` switches that off.
   */
  sticky?: 'right' | false;
}

export type SortState = { key: string; dir: 'asc' | 'desc' } | undefined;

/**
 * A server-paged table (lib/listState usePagedQuery): `rows` are one page as the server
 * sorted it, the pager shows the server's total and changes the page and its size.
 */
export interface ServerPaging {
  page: number; perPage: number; total: number; onPage: (page: number) => void; onPerPage?: (n: number) => void; perPageOptions?: readonly number[];
  /** Pages of unequal length (a list paged by groups, the Resellers tree): the rows shown and the number of pages. */
  range?: { from: number; to: number; pages: number };
}

/** Phone width (below sm): a table's rows are cards, a detail page's action bar docks at the bottom. */
export function useNarrow() {
  const q = '(max-width: 639px)';
  const [narrow, setNarrow] = useState(() => typeof window !== 'undefined' && window.matchMedia(q).matches);
  useEffect(() => {
    const m = window.matchMedia(q);
    const on = () => setNarrow(m.matches);
    m.addEventListener('change', on);
    return () => m.removeEventListener('change', on);
  }, []);
  return narrow;
}

const hide = { sm: 'hidden sm:table-cell', md: 'hidden md:table-cell', lg: 'hidden lg:table-cell', xl: 'hidden xl:table-cell', '2xl': 'hidden 2xl:table-cell' };

/**
 * Generic table: sortable headers, loading skeleton, empty state, clickable rows.
 * Filtering stays with the caller so pages can combine search + segment filters.
 */
/** Optional row selection for bulk actions (keys from rowKey). */
export interface Selection { selected: Set<string | number>; onChange: (next: Set<string | number>) => void }

/** Where a dragged row would land: above or below the row under the pointer. */
type DropSide = 'above' | 'below';

export function DataTable<T>({ rows, columns: allColumns, rowKey, loading, empty, onRowClick, rowHref, defaultSort, pageSize = 50, selection, cards = true, dense, hiddenKeys, sort: sortProp, onSortChange, stickyHeader, reorder, rowClassName, server, busy, keys = true, pinLast, pageSizes, onPageSize, cellPadding = 'normal', fixed, reorderPaused }: {
  rows: T[] | undefined;
  columns: Column<T>[];
  rowKey: (row: T) => string | number;
  loading?: boolean;
  /** Shown when there are no rows: an `EmptyState`, or a plain text that is drawn as one. */
  empty?: ReactNode;
  onRowClick?: (row: T) => void;
  /** The row's page: a middle click (or Ctrl/⌘-click) opens it in a new tab, a click still calls onRowClick. */
  rowHref?: (row: T) => string;
  defaultSort?: { key: string; dir: 'asc' | 'desc' };
  /** Rows per page; 0 disables paging. */
  pageSize?: number;
  /** A client-side list's choice of rows per page (the pager shows it; the caller keeps the choice). */
  pageSizes?: readonly number[];
  onPageSize?: (n: number) => void;
  /**
   * The cells' side padding (docs/design.md › Tables): normal 16 px; tight 12 px for a wide table of figures (the
   * Servers list), the outer columns still on the card's 20 px edge. `dense` rows keep their 8 px.
   */
  cellPadding?: 'normal' | 'tight';
  /** Fixed layout: every column keeps its `width` whatever the rows hold (a live list never moves, docs/design.md › Tables). */
  fixed?: boolean;
  /** The grips stay but do not drag, with this reason on hover (a search or filter narrows the list). */
  reorderPaused?: string;
  selection?: Selection;
  /** Cards on a phone (false: keep the scrolling table, e.g. for number grids). */
  cards?: boolean;
  /** One-line rows: smaller paddings, 13 px text. */
  dense?: boolean;
  /** Columns not rendered (table and phone cards) – a user's column choice. */
  hiddenKeys?: Set<string>;
  /** Controlled sort (e.g. kept in the URL); without it the table keeps its own. */
  sort?: SortState;
  onSortChange?: (s: SortState) => void;
  /** The table scrolls inside the card (as tall as the window allows) with its header stuck to the top. */
  stickyHeader?: boolean;
  /**
   * Rows are dragged into another order (a grip appears in front of every row): called with
   * every row's key in the new order – the one drag-and-drop of all ordered lists. Paused while
   * a column sorts the table; the caller leaves it out while a search filters the rows.
   */
  reorder?: (keys: (string | number)[]) => void;
  /** A row's own classes (e.g. bold while unread, the keyboard's current row). */
  rowClassName?: (row: T) => string | undefined;
  /** Rows that stay at the end whatever the sort (client-side lists only), e.g. an entry of our own among the customers'. */
  pinLast?: (row: T) => boolean;
  /** Paged, sorted and filtered on the server (sort/onSortChange are the server's sort). */
  server?: ServerPaging;
  /** The next page is loading: the current rows are dimmed. */
  busy?: boolean;
  /**
   * j / k / Enter / Escape move a cursor over the rows and open one (with onRowClick, in a shell
   * with ListKeysContext); false: the page has its own keys (the support tickets).
   */
  keys?: boolean;
}) {
  const { t } = useI18n();
  // A plain text becomes the same empty state every list shows (#180).
  const qc = useQueryClient();
  // No rows because they could not be read is no empty list.
  const failed = !rows && !loading ? qc.getQueryCache().getAll().filter((q) => q.isActive() && q.state.status === 'error' && q.state.data === undefined
    && (q.state.error as { status?: number } | null)?.status !== 404) : []; // 404: a part of the panel that is off, the page says so itself
  const emptyNode = failed.length > 0
    ? <EmptyState title={t('ui.list_error')} description={failed.length === 1 ? failed[0].state.error?.message : undefined}
        action={<Button onClick={() => void qc.refetchQueries({ type: 'active', predicate: (q) => q.state.status === 'error' })}>{t('ui.retry')}</Button>} />
    : typeof empty === 'string' || typeof empty === 'number' ? <EmptyState title={empty} /> : empty;
  const narrow = useNarrow() && cards;
  const columns = useMemo(() => {
    const shown = hiddenKeys && hiddenKeys.size ? allColumns.filter((c) => !hiddenKeys.has(c.key)) : allColumns;
    // the row actions stay in view: the last column, when it is the actions column, sticks to the right edge
    const last = shown[shown.length - 1];
    return last && last.key === 'actions' && last.sticky === undefined ? [...shown.slice(0, -1), { ...last, sticky: 'right' as const }] : shown;
  }, [allColumns, hiddenKeys]);
  const [sortState, setSortState] = useState<SortState>(defaultSort);
  const controlled = sortProp !== undefined || !!onSortChange;
  const sort = controlled ? sortProp : sortState;
  const setSort = useCallback((next: SortState | ((s: SortState) => SortState)) => {
    const v = typeof next === 'function' ? next(controlled ? sortProp : sortState) : next;
    if (onSortChange) onSortChange(v);
    if (!controlled) setSortState(v);
  }, [controlled, sortProp, sortState, onSortChange]);
  const [page, setPage] = useState(0);
  // Sticky header: the page scrolls (no box of its own inside the page); the header row stays
  // under the app's top bar. overflow-x: clip keeps the table from being a scroll box, which
  // would pin the header to the box instead of the window.
  const scrollBox = useRef<HTMLDivElement>(null);
  const total = rows?.length ?? 0;

  const sorted = useMemo(() => {
    const last = (list: T[]) => (pinLast && !server ? [...list.filter((r) => !pinLast(r)), ...list.filter(pinLast)] : list);
    if (!rows || !sort || server) return last(rows ?? []);
    const col = allColumns.find((c) => c.key === sort.key); // also by a hidden one
    if (!col?.sortValue) return last(rows);
    const get = col.sortValue;
    return last([...rows].sort((a, b) => {
      const va = get(a), vb = get(b);
      const r = typeof va === 'number' && typeof vb === 'number' ? va - vb : String(va).localeCompare(String(vb), undefined, { numeric: true });
      return sort.dir === 'asc' ? r : -r;
    }));
  }, [rows, sort, allColumns, server, pinLast]);

  const pages = pageSize > 0 ? Math.max(1, Math.ceil(sorted.length / pageSize)) : 1;
  const current = Math.min(page, pages - 1);
  const visible = !server && pageSize > 0 && sorted.length > pageSize ? sorted.slice(current * pageSize, (current + 1) * pageSize) : sorted;
  // Another filter starts at the first page again. A list that only got or lost a row (it reloads
  // while it is open) keeps the page: most of the rows shown are the ones shown before.
  const shownKeys = useRef<Set<string | number>>(new Set());
  const shownTotal = useRef(total);
  useEffect(() => {
    const keys = visible.map(rowKey);
    if (shownTotal.current !== total) {
      shownTotal.current = total;
      if (current > 0 && keys.filter((k) => shownKeys.current.has(k)).length * 2 < Math.max(keys.length, shownKeys.current.size)) setPage(0);
    }
    shownKeys.current = new Set(keys);
  });
  // the keyboard's row cursor (ListKeys): j / k over the shown rows, Enter opens like a click
  const keyBox = useRef<HTMLDivElement>(null);
  const cursor = useRowCursor(keyBox, loading && !rows ? 0 : visible.length, keys && onRowClick ? (i) => { const r = visible[i]; if (r !== undefined) onRowClick(r); } : undefined);
  const sortsBy = (c: Column<T>) => (server ? !!c.sortable : !!c.sortValue);
  const skeletons = server ? Math.min(server.perPage, 8) : 4;
  // a middle click or Ctrl/⌘-click on a row with a page: that page in a new tab
  const hrefRef = useRef(rowHref);
  hrefRef.current = rowHref;
  const openTab = useCallback((row: T) => { const h = hrefRef.current?.(row); if (h) window.open(h, '_blank', 'noopener'); }, []);

  // Header checkbox: all rows of the current filter (not only this page).
  const allKeys = sorted.map(rowKey);
  const selCount = selection ? allKeys.filter((k) => selection.selected.has(k)).length : 0;
  const toggleAll = () => {
    if (!selection) return;
    const next = new Set(selection.selected);
    if (selCount === allKeys.length) allKeys.forEach((k) => next.delete(k));
    else allKeys.forEach((k) => next.add(k));
    selection.onChange(next);
  };
  // Shift-click selects (or clears) the whole range from the last clicked row, in the
  // current sort order and across pages – like a file manager.
  const anchor = useRef<string | number | null>(null);
  const latest = useRef({ selection, allKeys });
  latest.current = { selection, allKeys };
  const toggleRow = useCallback((k: string | number, shift: boolean) => {
    const { selection, allKeys } = latest.current;
    if (!selection) return;
    const next = new Set(selection.selected);
    const on = !next.has(k);
    const from = shift && anchor.current !== null ? allKeys.indexOf(anchor.current) : -1;
    const to = allKeys.indexOf(k);
    if (from >= 0 && to >= 0) {
      for (let i = Math.min(from, to); i <= Math.max(from, to); i++) {
        if (on) next.add(allKeys[i]); else next.delete(allKeys[i]);
      }
    } else if (on) next.add(k); else next.delete(k);
    anchor.current = k;
    selection.onChange(next);
  }, []);
  const box = 'size-4 cursor-pointer rounded border-border-strong accent-[var(--primary)]';

  // Drag and drop of rows (HTML5): the dragged key, the row under the pointer and its side.
  const canDrag = !!reorder && !sort && !reorderPaused;
  const [dragKey, setDragKey] = useState<string | number | null>(null);
  const [over, setOver] = useState<{ k: string | number; side: DropSide } | null>(null);
  const dndState = useRef({ dragKey, over, sorted, rowKey, reorder, canDrag });
  dndState.current = { dragKey, over, sorted, rowKey, reorder, canDrag };
  const dnd = useRef({
    start(k: string | number, e: React.DragEvent) {
      if (!dndState.current.canDrag) { e.preventDefault(); return; }
      e.dataTransfer.effectAllowed = 'move';
      e.dataTransfer.setData('text/plain', String(k));
      setDragKey(k);
    },
    over(k: string | number, e: React.DragEvent) {
      const { dragKey, canDrag } = dndState.current;
      if (dragKey === null || !canDrag) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = 'move';
      const r = e.currentTarget.getBoundingClientRect();
      const side: DropSide = e.clientY > r.top + r.height / 2 ? 'below' : 'above';
      setOver((o) => (o && o.k === k && o.side === side ? o : { k, side }));
    },
    drop(e: React.DragEvent) {
      e.preventDefault();
      const { dragKey, over, sorted, rowKey, reorder } = dndState.current;
      setDragKey(null);
      setOver(null);
      if (dragKey === null || !over || !reorder || over.k === dragKey) return;
      const keys = sorted.map(rowKey).filter((x) => x !== dragKey);
      const at = keys.indexOf(over.k) + (over.side === 'below' ? 1 : 0);
      keys.splice(at, 0, dragKey);
      reorder(keys);
    },
    end() { setDragKey(null); setOver(null); },
  });

  // asc → desc → unsorted; on the server there is always an order (its default), so asc ⇄ desc
  const toggle = (key: string) =>
    setSort((s) => (s?.key === key ? (s.dir === 'asc' ? { key, dir: 'desc' } : server ? { key, dir: 'asc' } : undefined) : { key, dir: 'asc' }));

  const btn = 'flex size-7 items-center justify-center rounded-md border border-border-strong text-text-2 hover:bg-surface-2 disabled:opacity-40';
  const serverPages = server ? server.range?.pages ?? Math.max(1, Math.ceil(server.total / server.perPage)) : 1;
  const pager = server ? (server.total > 0 && (
    <div className="flex flex-wrap items-center justify-end gap-3 border-t border-border px-5 py-2 text-[13px] text-muted">
      {server.onPerPage && (
        <label className="flex items-center gap-1.5">
          <span>{t('ui.rows_per_page')}</span>
          <select value={server.perPage} onChange={(e) => server.onPerPage!(Number(e.target.value))}
            className="h-7 rounded-md border border-border-strong bg-surface px-1.5 text-[13px] text-text">
            {(server.perPageOptions ?? [25, 50, 100, 200]).map((n) => <option key={n} value={n}>{n}</option>)}
          </select>
        </label>
      )}
      <span className="tabular">
        {(server.range?.from ?? (server.page - 1) * server.perPage + 1).toLocaleString(formatLocale())}–{(server.range?.to ?? Math.min(server.total, server.page * server.perPage)).toLocaleString(formatLocale())} / {server.total.toLocaleString(formatLocale())}
      </span>
      <div className="flex gap-1">
        <button type="button" aria-label={t('ui.prev_page')} disabled={server.page <= 1} onClick={() => server.onPage(server.page - 1)} className={btn}><ChevronLeft className="size-4" /></button>
        <button type="button" aria-label={t('ui.next_page')} disabled={server.page >= serverPages} onClick={() => server.onPage(server.page + 1)} className={btn}><ChevronRight className="size-4" /></button>
      </div>
    </div>
  )) : (pages > 1 || (!!pageSizes?.length && !!onPageSize && sorted.length > Math.min(...pageSizes))) && (
    <div className="flex flex-wrap items-center justify-end gap-3 border-t border-border px-5 py-2 text-[13px] text-muted">
      {pageSizes && onPageSize && (
        <label className="flex items-center gap-1.5">
          <span>{t('ui.rows_per_page')}</span>
          <select value={pageSize} onChange={(e) => onPageSize(Number(e.target.value))}
            className="h-7 rounded-md border border-border-strong bg-surface px-1.5 text-[13px] text-text">
            {pageSizes.map((n) => <option key={n} value={n}>{n}</option>)}
          </select>
        </label>
      )}
      <span className="tabular">
        {(current * pageSize + 1).toLocaleString(formatLocale())}–{Math.min(sorted.length, (current + 1) * pageSize).toLocaleString(formatLocale())} / {sorted.length.toLocaleString(formatLocale())}
      </span>
      <div className="flex gap-1">
        <button type="button" aria-label={t('ui.prev_page')} disabled={current === 0} onClick={() => setPage(current - 1)}
          className="flex size-7 items-center justify-center rounded-md border border-border-strong text-text-2 hover:bg-surface-2 disabled:opacity-40"><ChevronLeft className="size-4" /></button>
        <button type="button" aria-label={t('ui.next_page')} disabled={current >= pages - 1} onClick={() => setPage(current + 1)}
          className="flex size-7 items-center justify-center rounded-md border border-border-strong text-text-2 hover:bg-surface-2 disabled:opacity-40"><ChevronRight className="size-4" /></button>
      </div>
    </div>
  );

  if (narrow) {
    const shown = columns.filter((c) => !c.hideBelow && c.mobile !== 'hide');
    const title = shown.find((c) => c.mobile === 'title') ?? shown.find((c) => c.key !== 'actions' && c.mobile !== 'actions');
    const actions = shown.find((c) => c.mobile === 'actions') ?? shown.find((c) => c.key === 'actions');
    const rest = shown.filter((c) => c !== title && c !== actions);
    const sortable = columns.filter(sortsBy);
    return (
      <div ref={keyBox}>
        {(sortable.length > 0 || selection) && (
          <div className="flex items-center gap-2 border-b border-border px-5 py-2 text-[13px] text-muted">
            {selection && (
              <input type="checkbox" className={box} aria-label={t('ui.select_all')}
                checked={allKeys.length > 0 && selCount === allKeys.length}
                ref={(el) => { if (el) el.indeterminate = selCount > 0 && selCount < allKeys.length; }}
                onChange={toggleAll} />
            )}
            <div className="flex-1" />
            {sortable.length > 0 && <>
              <ArrowUpDown className="size-3.5" />
              <select aria-label={t('ui.sort')} value={sort?.key ?? ''} className="h-7 max-w-44 rounded-md border border-border-strong bg-surface px-1.5 text-[13px] text-text"
                onChange={(e) => setSort(e.target.value ? { key: e.target.value, dir: sort?.dir ?? 'asc' } : undefined)}>
                <option value="">–</option>
                {sortable.map((c) => <option key={c.key} value={c.key}>{c.title ?? (typeof c.header === 'string' ? c.header : c.key)}</option>)}
              </select>
              {sort && (
                <button type="button" aria-label={t('ui.sort_direction')} onClick={() => setSort({ ...sort, dir: sort.dir === 'asc' ? 'desc' : 'asc' })}
                  className="flex size-7 items-center justify-center rounded-md border border-border-strong text-text-2">
                  {sort.dir === 'asc' ? <ArrowUp className="size-3.5" /> : <ArrowDown className="size-3.5" />}
                </button>
              )}
            </>}
          </div>
        )}
        <ul className="divide-y divide-border">
          {loading && !rows
            ? Array.from({ length: skeletons }, (_, i) => <li key={i} className="space-y-2 px-5 py-3"><Skeleton className="h-4 w-2/3" /><Skeleton className="h-3 w-1/2" /></li>)
            : visible.map((row, i) => {
                const k = rowKey(row);
                return (
                  <li key={k} data-row="" aria-current={i === cursor || undefined} onClick={onRowClick ? () => onRowClick(row) : undefined}
                    className={cn('scroll-mt-24 scroll-mb-20 px-5 text-sm', busy && 'opacity-60', dense ? 'py-2.5' : 'py-3', onRowClick && 'cursor-pointer active:bg-surface-2', selection?.selected.has(k) && 'bg-primary-soft/60', i === cursor && cursorRow, rowClassName?.(row))}>
                    <div className="flex items-start gap-3">
                      {selection && (
                        <input type="checkbox" className={cn(box, 'mt-0.5 shrink-0')} aria-label={t('ui.select_row')} checked={selection.selected.has(k)}
                          onClick={(e) => e.stopPropagation()}
                          onChange={(e) => toggleRow(k, (e.nativeEvent as MouseEvent).shiftKey === true)} />
                      )}
                      <div className="min-w-0 flex-1 break-words">{title?.cell(row)}</div>
                    </div>
                    {rest.length > 0 && (
                      <dl className={cn('mt-2 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-[13px]', selection && 'pl-7')}>
                        {rest.map((c) => (
                          <div key={c.key} className="contents">
                            <dt className="text-muted">{c.header}</dt>
                            <dd className="min-w-0 break-words text-text">{c.cell(row)}</dd>
                          </div>
                        ))}
                      </dl>
                    )}
                    {/* actions below: next to the title they would squeeze it */}
                    {actions && <div className={cn('mt-2 flex flex-wrap justify-end', selection && 'pl-7')} onClick={(e) => e.stopPropagation()}>{actions.cell(row)}</div>}
                  </li>
                );
              })}
        </ul>
        {!loading && sorted.length === 0 && emptyNode}
        {pager}
      </div>
    );
  }

  return (
    // relative: screen-reader-only labels (absolute) stay inside the scroll box instead of widening the page.
    <div ref={keyBox} className="relative">
      <div ref={scrollBox} className={cn('relative', stickyHeader && !narrow ? 'overflow-x-clip' : 'overflow-x-auto')}>
      {/* separate borders, drawn by the cells: a sticky cell (its own background) then keeps its line – with collapsed
          borders the row's line stopped at the actions column */}
      <table className={cn('w-full border-separate border-spacing-0', fixed && 'table-fixed', dense ? 'text-[13px]' : 'text-sm')}>
        <thead className={cn(stickyHeader && !narrow && 'sticky top-(--th-h,3.5rem) z-10 bg-surface shadow-[0_1px_0_var(--border)]')}>
          <tr>
            {reorder && <th scope="col" className={cn('w-8 border-b border-border', dense ? 'h-9 pl-2' : 'h-10 pl-3')}><span className="sr-only">{t('ui.drag_to_reorder')}</span></th>}
            {selection && (
              <th scope="col" className={cn('w-10 border-b border-border', dense ? 'h-9 pl-3' : 'h-10 pl-5')}>
                <input type="checkbox" className={box} aria-label={t('ui.select_all')}
                  checked={allKeys.length > 0 && selCount === allKeys.length}
                  ref={(el) => { if (el) el.indeterminate = selCount > 0 && selCount < allKeys.length; }}
                  onChange={toggleAll} />
              </th>
            )}
            {columns.map((c) => (
              <th
                key={c.key}
                scope="col"
                aria-sort={sort?.key === c.key ? (sort.dir === 'asc' ? 'ascending' : 'descending') : undefined}
                className={cn(
                  'border-b border-border text-xs font-medium whitespace-nowrap text-muted',
                  dense ? 'h-9 px-2' : cn('h-10 first:pl-5 last:pr-5', cellPadding === 'tight' ? 'px-3' : 'px-4'), // the outer columns on the card's 20 px edge (#149)
                  c.align === 'right' ? 'text-right' : 'text-left',
                  c.hideBelow && hide[c.hideBelow],
                  c.sticky === 'right' && 'sticky right-0 z-20 bg-surface',
                  c.width,
                  c.className,
                )}
              >
                {sortsBy(c) ? (
                  <button
                    type="button"
                    onClick={() => toggle(c.key)}
                    className={cn('inline-flex items-center gap-1 rounded hover:text-text', sort?.key === c.key && 'text-text')}
                  >
                    {c.header}
                    {sort?.key === c.key ? (
                      sort.dir === 'asc' ? <ArrowUp className="size-3.5" /> : <ArrowDown className="size-3.5" />
                    ) : (
                      <ChevronsUpDown className="size-3.5 opacity-40" />
                    )}
                  </button>
                ) : (
                  c.header
                )}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className={cn(busy && 'opacity-60 transition-opacity')}>
          {loading && !rows
            ? Array.from({ length: skeletons }, (_, i) => (
                <tr key={i} className="group">
                  {reorder && <td className={cn('pl-3', rowLine)} />}
                  {selection && <td className={cn('pl-5', rowLine)} />}
                  {columns.map((c) => (
                    <td key={c.key} className={cn(rowLine, dense ? 'px-2 py-2' : cn('py-3 first:pl-5 last:pr-5', cellPadding === 'tight' ? 'px-3' : 'px-4'), c.hideBelow && hide[c.hideBelow])}><Skeleton className="h-4 w-3/4" /></td>
                  ))}
                </tr>
              ))
            : visible.map((row, i) => {
                const k = rowKey(row);
                return (
                  <Row key={k} row={row} k={k} columns={columns} dense={!!dense} tight={cellPadding === 'tight'} onRowClick={onRowClick} openTab={rowHref ? openTab : undefined} className={rowClassName?.(row)} cursor={i === cursor}
                    selectable={!!selection} selected={!!selection?.selected.has(k)} toggleRow={toggleRow} box={box} selectLabel={t('ui.select_row')}
                    grip={reorder ? (canDrag ? 'on' : 'off') : undefined} gripLabel={canDrag ? t('ui.drag_to_reorder') : sort ? t('ui.reorder_sorted') : reorderPaused}
                    dragging={dragKey === k} dropSide={over?.k === k && dragKey !== null ? over.side : undefined} dnd={dnd} />
                );
              })}
        </tbody>
      </table>
      </div>
      {!loading && sorted.length === 0 && emptyNode}
      {pager}
    </div>
  );
}

type Dnd = React.MutableRefObject<{
  start(k: string | number, e: React.DragEvent): void;
  over(k: string | number, e: React.DragEvent): void;
  drop(e: React.DragEvent): void;
  end(): void;
}>;

/**
 * One table row, memoised: with the same row object, columns array and selection it is
 * not rendered again (a page with 500 rows × 15 cells stays fast while stats poll).
 * Pages that want this keep their `columns` in a useMemo whose dependencies are
 * everything the cells read.
 */
function RowInner<T>({ row, k, columns, dense, tight, onRowClick, openTab, className, cursor, selectable, selected, toggleRow, box, selectLabel, grip, gripLabel, dragging, dropSide, dnd }: {
  row: T; k: string | number; columns: Column<T>[]; dense: boolean; tight?: boolean; onRowClick?: (row: T) => void; openTab?: (row: T) => void; className?: string;
  /** the keyboard's current row (ListKeys) */ cursor?: boolean;
  selectable: boolean; selected: boolean; toggleRow: (k: string | number, shift: boolean) => void; box: string; selectLabel: string;
  /** a grip in front of the row: 'on' drags, 'off' shows why not (the table is sorted) */
  grip?: 'on' | 'off'; gripLabel?: string; dragging?: boolean; dropSide?: DropSide; dnd?: Dnd;
}) {
  const draggable = grip === 'on' && !!dnd;
  return (
    <tr
      onClick={openTab ? (e) => {
        if ((e.target as HTMLElement).closest('a,button,input,select,textarea,label')) return; // a link or button inside does its own thing
        if (e.ctrlKey || e.metaKey) openTab(row); else onRowClick?.(row);
      } : onRowClick ? () => onRowClick(row) : undefined}
      onMouseDown={openTab ? (e) => { if (e.button === 1) e.preventDefault(); } : undefined} // no auto-scroll
      onAuxClick={openTab ? (e) => { if (e.button === 1 && !(e.target as HTMLElement).closest('a')) openTab(row); } : undefined}
      data-row=""
      aria-current={cursor || undefined}
      draggable={draggable || undefined}
      onDragStart={draggable ? (e) => dnd!.current.start(k, e) : undefined}
      onDragOver={grip ? (e) => dnd!.current.over(k, e) : undefined}
      onDrop={grip ? (e) => dnd!.current.drop(e) : undefined}
      onDragEnd={grip ? () => dnd!.current.end() : undefined}
      className={cn('group scroll-mt-24 scroll-mb-20 transition-colors hover:bg-surface-2', onRowClick && 'cursor-pointer',
        selected && 'bg-primary-soft/60 hover:bg-primary-soft', dragging && 'opacity-40',
        dropSide === 'above' && 'shadow-[inset_0_2px_0_var(--primary)]', dropSide === 'below' && 'shadow-[inset_0_-2px_0_var(--primary)]', cursor && cursorRow, className)}
    >
      {grip && (
        <td className={cn('w-8', rowLine, dense ? 'pl-2' : 'pl-3')} onClick={(e) => e.stopPropagation()}>
          <span title={gripLabel} className={cn('inline-flex text-muted', grip === 'on' ? 'cursor-grab active:cursor-grabbing' : 'opacity-30')}>
            <GripVertical className="size-4" />
          </span>
        </td>
      )}
      {selectable && (
        <td className={cn('w-10', rowLine, dense ? 'pl-3' : 'pl-5')} onClick={(e) => e.stopPropagation()}>
          <input type="checkbox" className={box} aria-label={selectLabel} checked={selected}
            onMouseDown={(e) => e.shiftKey && e.preventDefault()} // no text selection on shift-click
            onChange={(e) => toggleRow(k, (e.nativeEvent as MouseEvent).shiftKey === true)} />
        </td>
      )}
      {columns.map((c) => (
        <td
          key={c.key}
          className={cn('align-middle whitespace-nowrap', rowLine, dense ? 'px-2 py-1.5' : cn('py-2.5 first:pl-5 last:pr-5', tight ? 'px-3' : 'px-4'), c.align === 'right' && 'text-right tabular', c.hideBelow && hide[c.hideBelow],
            c.sticky === 'right' && 'sticky right-0', c.sticky === 'right' && (selected ? 'bg-primary-soft' : 'bg-surface group-hover:bg-surface-2'), c.className)}
        >
          {c.cell(row)}
        </td>
      ))}
    </tr>
  );
}
const Row = memo(RowInner) as typeof RowInner;
