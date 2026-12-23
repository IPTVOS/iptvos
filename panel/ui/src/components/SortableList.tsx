import { useMemo, useRef, useState, type ReactNode } from 'react';
import { ArrowDownAZ, ArrowDownToLine, ArrowDownZA, ArrowUpToLine, ChevronDown, ChevronUp, GripVertical, Hash, ListOrdered } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { Button, Input, SearchInput, cn } from './ui';

export interface SortItem { id: number; label: string; sub?: ReactNode; icon?: ReactNode; muted?: boolean }

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

/**
 * A list to put in order: drag rows (a selection moves as a block), select with
 * click / Shift (range) / Ctrl (single), move to top / bottom / a position,
 * sort A–Z, Z–A or naturally ("MLB 2" before "MLB 10"). Built for long lists
 * (1000+ channels): plain rows the browser skips drawing while off screen.
 */
export function SortableList({ items, order, onChange, numberFrom, disabled, height = 560 }: {
  items: SortItem[]; order: number[]; onChange: (order: number[]) => void;
  numberFrom?: number; // show numbers starting here (channel numbers); unset: positions 1, 2, …
  disabled?: boolean; height?: number;
}) {
  const { t } = useI18n();
  const byId = useMemo(() => new Map(items.map((i) => [i.id, i])), [items]);
  const [sel, setSel] = useState<Set<number>>(new Set());
  const anchor = useRef<number | null>(null);
  const [q, setQ] = useState('');
  const [drag, setDrag] = useState<number[] | null>(null);
  const [over, setOver] = useState<{ id: number; after: boolean } | null>(null);
  const [pos, setPos] = useState('');
  const listRef = useRef<HTMLDivElement>(null);

  const match = (id: number) => !q || (byId.get(id)?.label ?? '').toLowerCase().includes(q.toLowerCase());
  const shown = order.filter(match);
  const selected = order.filter((id) => sel.has(id)); // in list order

  const click = (id: number, e: React.MouseEvent) => {
    if (disabled) return;
    const next = new Set(e.ctrlKey || e.metaKey ? sel : []);
    if (e.shiftKey && anchor.current !== null) {
      const a = shown.indexOf(anchor.current), b = shown.indexOf(id);
      if (a >= 0 && b >= 0) for (let i = Math.min(a, b); i <= Math.max(a, b); i++) next.add(shown[i]);
    } else if ((e.ctrlKey || e.metaKey) && next.has(id)) next.delete(id);
    else next.add(id);
    if (!e.shiftKey) anchor.current = id;
    setSel(next);
  };

  // moves `ids` (kept in their order) so they start at index `at` of the remaining list
  const moveTo = (ids: number[], at: number) => {
    const set = new Set(ids);
    const rest = order.filter((id) => !set.has(id));
    const i = Math.max(0, Math.min(at, rest.length));
    onChange([...rest.slice(0, i), ...ids, ...rest.slice(i)]);
  };
  const step = (dir: -1 | 1) => {
    if (!selected.length) return;
    const next = [...order];
    const idx = selected.map((id) => next.indexOf(id)).sort((a, b) => (dir < 0 ? a - b : b - a));
    for (const i of idx) {
      const j = i + dir;
      if (j < 0 || j >= next.length || sel.has(next[j])) continue;
      [next[i], next[j]] = [next[j], next[i]];
    }
    onChange(next);
  };
  const sortBy = (cmp: (a: SortItem, b: SortItem) => number) => {
    // a selection sorts only itself (in its place), nothing selected: the whole list
    if (selected.length > 1) {
      const slots = selected.map((id) => order.indexOf(id)).sort((a, b) => a - b);
      const sorted = [...selected].sort((a, b) => cmp(byId.get(a)!, byId.get(b)!));
      const next = [...order];
      slots.forEach((s, k) => { next[s] = sorted[k]; });
      onChange(next);
    } else onChange([...order].sort((a, b) => cmp(byId.get(a)!, byId.get(b)!)));
  };

  const onDragStart = (id: number, e: React.DragEvent) => {
    const ids = sel.has(id) ? selected : [id];
    if (!sel.has(id)) setSel(new Set([id]));
    setDrag(ids);
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('text/plain', String(id));
  };
  const onDragOver = (id: number, e: React.DragEvent) => {
    if (!drag) return;
    e.preventDefault();
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
    setOver({ id, after: e.clientY > r.top + r.height / 2 });
    // scroll the list while dragging near its edges
    const box = listRef.current?.getBoundingClientRect();
    if (box && listRef.current) {
      if (e.clientY < box.top + 40) listRef.current.scrollTop -= 18;
      else if (e.clientY > box.bottom - 40) listRef.current.scrollTop += 18;
    }
  };
  const onDrop = () => {
    if (drag && over && !drag.includes(over.id)) {
      const rest = order.filter((id) => !drag.includes(id));
      moveTo(drag, rest.indexOf(over.id) + (over.after ? 1 : 0));
    }
    setDrag(null); setOver(null);
  };

  const num = (id: number) => (numberFrom ?? 1) + order.indexOf(id);
  const goPos = () => {
    const n = Number(pos);
    if (!selected.length || !Number.isFinite(n)) return;
    moveTo(selected, n - (numberFrom ?? 1));
    setPos('');
  };

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-1.5">
        <div className="w-full sm:w-56"><SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} /></div>
        <div className="flex flex-wrap items-center gap-1">
          <Button size="sm" variant="ghost" icon={<ArrowUpToLine />} disabled={disabled || !selected.length} onClick={() => moveTo(selected, 0)} title={t('admin.ord_top')}>{t('admin.ord_top')}</Button>
          <Button size="icon-sm" variant="ghost" icon={<ChevronUp />} disabled={disabled || !selected.length} onClick={() => step(-1)} aria-label={t('admin.move_up')} />
          <Button size="icon-sm" variant="ghost" icon={<ChevronDown />} disabled={disabled || !selected.length} onClick={() => step(1)} aria-label={t('admin.move_down')} />
          <Button size="sm" variant="ghost" icon={<ArrowDownToLine />} disabled={disabled || !selected.length} onClick={() => moveTo(selected, order.length)} title={t('admin.ord_bottom')}>{t('admin.ord_bottom')}</Button>
          <span className="flex items-center gap-1">
            <Input value={pos} onChange={(e) => setPos(e.target.value.replace(/\D/g, ''))} onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); goPos(); } }}
              placeholder={numberFrom ? String(numberFrom) : '1'} disabled={disabled || !selected.length} className="tabular h-8! w-20! text-[13px]" aria-label={t('admin.ord_to_pos')} />
            <Button size="sm" variant="ghost" icon={<Hash />} disabled={disabled || !selected.length || !pos} onClick={goPos}>{t('admin.ord_to_pos')}</Button>
          </span>
        </div>
        <span className="flex-1" />
        <div className="flex items-center gap-1" title={t('admin.ord_sort_hint')}>
          <Button size="sm" variant="ghost" icon={<ArrowDownAZ />} disabled={disabled} onClick={() => sortBy((a, b) => a.label.localeCompare(b.label))}>A–Z</Button>
          <Button size="sm" variant="ghost" icon={<ArrowDownZA />} disabled={disabled} onClick={() => sortBy((a, b) => b.label.localeCompare(a.label))}>Z–A</Button>
          <Button size="sm" variant="ghost" icon={<ListOrdered />} disabled={disabled} onClick={() => sortBy((a, b) => collator.compare(a.label, b.label))}>{t('admin.ord_natural')}</Button>
        </div>
      </div>
      <div className="flex items-center justify-between text-xs text-muted">
        <span>{selected.length ? t('admin.ord_selected', { n: selected.length }) : t('admin.ord_hint')}</span>
        {selected.length > 0 && <button type="button" className="text-primary hover:underline" onClick={() => setSel(new Set())}>{t('admin.bulk_clear')}</button>}
      </div>
      <div ref={listRef} className="scroll-thin overflow-y-auto rounded-lg border border-border select-none" style={{ maxHeight: height }}
        onDragEnd={() => { setDrag(null); setOver(null); }}>
        {shown.map((id) => {
          const it = byId.get(id);
          if (!it) return null;
          const on = sel.has(id);
          const line = over?.id === id && drag && !drag.includes(id);
          return (
            <div key={id} draggable={!disabled} onDragStart={(e) => onDragStart(id, e)} onDragOver={(e) => onDragOver(id, e)} onDrop={onDrop}
              onClick={(e) => click(id, e)}
              className={cn('relative flex h-9 cursor-pointer items-center gap-2 border-b border-border px-2 text-[13px] last:border-0 [content-visibility:auto] [contain-intrinsic-size:auto_36px]',
                on ? 'bg-primary-soft' : 'hover:bg-surface-2', drag?.includes(id) && 'opacity-40', it.muted && 'text-muted')}>
              {line && <span className={cn('pointer-events-none absolute inset-x-0 h-0.5 bg-primary', over!.after ? '-bottom-px' : '-top-px')} />}
              <GripVertical className="size-4 shrink-0 cursor-grab text-muted" />
              <span className="tabular w-12 shrink-0 text-right text-xs text-muted">{num(id)}</span>
              {it.icon}
              <span className="min-w-0 flex-1 truncate">{it.label}</span>
              {it.sub && <span className="shrink-0 text-xs text-muted">{it.sub}</span>}
            </div>
          );
        })}
        {shown.length === 0 && <div className="px-3 py-6 text-center text-sm text-muted">{t('admin.no_results')}</div>}
      </div>
    </div>
  );
}
