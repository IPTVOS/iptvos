import { useMemo, useState, type ReactNode } from 'react';
import { Check, ChevronRight, Minus, Search } from 'lucide-react';
import { cn } from './cn';
import { Input } from './Form';

/** Checkbox with an indeterminate state (for "select all" rows). */
export function Checkbox({ checked, indeterminate, onChange, label, description, disabled }: {
  checked: boolean;
  indeterminate?: boolean;
  onChange: (v: boolean) => void;
  label?: ReactNode;
  description?: ReactNode;
  disabled?: boolean;
}) {
  const box = (
    <span
      role="checkbox"
      aria-checked={indeterminate ? 'mixed' : checked}
      aria-disabled={disabled}
      tabIndex={disabled ? -1 : 0}
      onKeyDown={(e) => { if (e.key === ' ' || e.key === 'Enter') { e.preventDefault(); onChange(!checked); } }}
      className={cn(
        'flex size-4 shrink-0 items-center justify-center rounded-[4px] border transition-colors',
        checked || indeterminate ? 'border-primary bg-primary text-primary-fg' : 'border-border-strong bg-surface',
      )}
    >
      {indeterminate ? <Minus className="size-3" strokeWidth={3} /> : checked && <Check className="size-3" strokeWidth={3} />}
    </span>
  );
  if (!label) return <span onClick={() => !disabled && onChange(!checked)} className="cursor-pointer">{box}</span>;
  return (
    <label className={cn('flex cursor-pointer items-start gap-2.5', disabled && 'cursor-not-allowed opacity-60')}
      onClick={(e) => { e.preventDefault(); if (!disabled) onChange(!checked); }}>
      <span className="mt-0.5">{box}</span>
      <span className="min-w-0">
        <span className="block text-sm text-text">{label}</span>
        {description && <span className="block text-xs text-muted">{description}</span>}
      </span>
    </label>
  );
}

export interface CheckOption {
  id: number;
  label: string;
  hint?: string;
  group?: string;
  icon?: ReactNode;
}

/**
 * Searchable multi-select list with groups and per-group "select all".
 * Used for picking channels for a bouquet and bouquets for a user.
 */
export function CheckList({ options, value, onChange, searchPlaceholder, emptyLabel, maxHeight = 360, allLabel, collapseAbove = 120 }: {
  options: CheckOption[];
  value: number[];
  onChange: (ids: number[]) => void;
  searchPlaceholder?: string;
  emptyLabel?: ReactNode;
  maxHeight?: number;
  allLabel?: string;
  /** Groups start collapsed when there are more options than this. */
  collapseAbove?: number;
}) {
  const [q, setQ] = useState('');
  const [open, setOpen] = useState<Set<string>>(new Set());
  const collapsible = options.length > collapseAbove;
  // options without a group have no header to open them by, so they always show
  const isOpen = (g: string) => !g || !collapsible || !!q || open.has(g);
  const toggleGroup = (g: string) => setOpen((s) => { const n = new Set(s); if (n.has(g)) n.delete(g); else n.add(g); return n; });
  const selected = useMemo(() => new Set(value), [value]);
  const visible = useMemo(() => options.filter((o) => !q || `${o.label} ${o.hint ?? ''} ${o.group ?? ''}`.toLowerCase().includes(q.toLowerCase())), [options, q]);
  const groups = useMemo(() => {
    const m = new Map<string, CheckOption[]>();
    for (const o of visible) {
      const g = o.group ?? '';
      if (!m.has(g)) m.set(g, []);
      m.get(g)!.push(o);
    }
    return [...m.entries()];
  }, [visible]);

  const setMany = (ids: number[], on: boolean) => {
    const next = new Set(selected);
    ids.forEach((id) => (on ? next.add(id) : next.delete(id)));
    onChange([...next]);
  };
  const allIds = visible.map((o) => o.id);
  const allOn = allIds.length > 0 && allIds.every((id) => selected.has(id));
  const someOn = allIds.some((id) => selected.has(id));

  return (
    <div className="overflow-hidden rounded-md border border-border-strong">
      {options.length > 6 && (
        <div className="border-b border-border p-2">
          <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={searchPlaceholder} leading={<Search />} />
        </div>
      )}
      {allLabel && visible.length > 0 && (
        <div className="flex items-center justify-between border-b border-border bg-surface-2 px-3 py-2">
          <Checkbox checked={allOn} indeterminate={!allOn && someOn} onChange={(v) => setMany(allIds, v)} label={<span className="font-medium">{allLabel}</span>} />
          <span className="tabular text-xs text-muted">{value.length} / {options.length}</span>
        </div>
      )}
      <div className="overflow-y-auto" style={{ maxHeight }}>
        {visible.length === 0 && <p className="px-3 py-6 text-center text-sm text-muted">{emptyLabel}</p>}
        {groups.map(([group, items]) => {
          const ids = items.map((i) => i.id);
          const gAll = ids.every((id) => selected.has(id));
          const gSome = ids.some((id) => selected.has(id));
          return (
            <div key={group}>
              {group && (
                <div className="sticky top-0 z-[1] flex items-center gap-2 border-b border-border bg-surface px-3 py-1.5">
                  <Checkbox checked={gAll} indeterminate={!gAll && gSome} onChange={(v) => setMany(ids, v)} />
                  <button type="button" onClick={() => collapsible && toggleGroup(group)}
                    className={cn('flex flex-1 items-center gap-1 text-left text-xs font-semibold tracking-wide text-muted uppercase', collapsible && 'hover:text-text')}>
                    {collapsible && <ChevronRight className={cn('size-3.5 transition-transform', isOpen(group) && 'rotate-90')} />}
                    {group}
                  </button>
                  <span className="tabular text-xs text-muted">{ids.filter((id) => selected.has(id)).length}/{ids.length}</span>
                </div>
              )}
              {isOpen(group) && items.map((o) => (
                <div key={o.id} className="flex items-center gap-2.5 px-3 py-1.5 hover:bg-surface-2">
                  <Checkbox checked={selected.has(o.id)} onChange={(v) => setMany([o.id], v)}
                    label={<span className="inline-flex items-center gap-2">{o.icon}{o.label}{o.hint && <code className="text-xs text-muted">{o.hint}</code>}</span>} />
                </div>
              ))}
            </div>
          );
        })}
      </div>
    </div>
  );
}

/**
 * One choice of a radio group, as a card – the plan, the term, the region, the payment,
 * the system: the one picker card of the customer area. Title, a line under it, a price
 * on the right, a tag on the top edge (`corner`: "Save 17 %", "Recommended"); `children`
 * replace the inner layout when a card needs its own.
 */
export function ChoiceCard({ name, on, onPick, title, sub, price, badge, corner, disabled, className, children, check = true }: {
  /** the radio group's name (one per picker) */
  name: string; on: boolean; onPick: () => void;
  title?: ReactNode; sub?: ReactNode; price?: ReactNode; badge?: ReactNode; corner?: ReactNode;
  disabled?: boolean; className?: string; children?: ReactNode;
  /** the tick in the corner when chosen (off when the card has its own corner badge) */
  check?: boolean;
}) {
  return (
    <label className={cn('relative flex cursor-pointer items-start gap-3 rounded-xl border p-3 text-left text-sm transition focus-within:ring-2 focus-within:ring-[var(--ring)]',
      on ? 'border-primary bg-primary-soft/40 ring-1 ring-primary' : 'border-border hover:border-border-strong', disabled && 'cursor-not-allowed opacity-60', className)}>
      {/* Enter on a card picks it, it does not submit the form around (a payment modal); ⌘/Ctrl+Enter still does */}
      <input type="radio" name={name} className="sr-only" checked={on} disabled={disabled} onChange={onPick}
        onKeyDown={(e) => { if (e.key === 'Enter' && !e.metaKey && !e.ctrlKey) { e.preventDefault(); onPick(); } }} />
      {corner && <span className="absolute -top-2.5 right-2 rounded-full bg-success px-2 py-0.5 text-[10px] font-semibold text-white">{corner}</span>}
      {children ?? <>
        <span className="min-w-0 flex-1">
          <span className="flex flex-wrap items-center gap-2 font-semibold text-text">{title}{badge}</span>
          {sub && <span className="mt-0.5 block text-text-2">{sub}</span>}
        </span>
        {price && <span className="shrink-0 font-semibold text-text">{price}</span>}
      </>}
      {on && check && <Check className="absolute top-2 right-2 size-4 text-primary" aria-hidden />}
    </label>
  );
}
